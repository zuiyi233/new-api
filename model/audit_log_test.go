package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAuditLogTableAndFingerprint covers the upstream d8cb17744 contract:
// independent audit_logs table migration, token_ref fingerprint normalization
// (PostgreSQL CHAR(32) padding), and filter validators.
func TestAuditLogTableAndFingerprint(t *testing.T) {
	setupOAuthIdentityTestDB(t)
	require.NoError(t, MigrateAuditLogs())
	require.True(t, LOG_DB.Migrator().HasTable(&AuditLog{}))

	assert.Equal(t, AccessTokenFingerprint("abc "), AccessTokenFingerprint("abc"))
	assert.Len(t, AccessTokenFingerprint("abc"), 64)
	assert.Equal(t, "", AccessTokenFingerprint("   "))
	assert.True(t, ValidAuditCategory(AuditCategorySecurity))
	assert.True(t, ValidAuditCategory(""))
	assert.False(t, ValidAuditCategory("nope"))
	assert.True(t, ValidTokenFingerprint(AccessTokenFingerprint("x")))
	assert.True(t, ValidTokenFingerprint(""))
	assert.False(t, ValidTokenFingerprint("zzz"))
}

// TestAuditAdminExtraFieldsPreservesOpsKeys covers M-4: non-identity
// operational keys (e.g. option_key) must survive in root_info instead of
// being silently dropped by the typed AdminInfo projection.
func TestAuditAdminExtraFieldsPreservesOpsKeys(t *testing.T) {
	extra := auditAdminExtraFields(map[string]interface{}{
		"admin_id": 1, "admin_username": "root", "admin_role": 100, "auth_method": "session",
		"option_key": "checkin_setting.foo", "option_value_display": "1",
	})
	require.NotNil(t, extra)
	assert.Equal(t, "checkin_setting.foo", extra["option_key"])
	assert.Equal(t, "1", extra["option_value_display"])
	assert.NotContains(t, extra, "admin_id")
	assert.Nil(t, auditAdminExtraFields(map[string]interface{}{
		"admin_id": 1, "auth_method": "session",
	}))
	assert.Nil(t, auditAdminExtraFields(nil))
}

// TestToAuditRequestInfoCoercesGenericParams covers M-4: route params passed
// as map[string]interface{} must be coerced, not dropped.
func TestToAuditRequestInfoCoercesGenericParams(t *testing.T) {
	info := toAuditRequestInfo(map[string]interface{}{
		"method": "POST", "route": "/api/x", "status": 200, "success": true,
		"params": map[string]interface{}{"id": 42},
	})
	require.NotNil(t, info)
	assert.Equal(t, map[string]string{"id": "42"}, info.Params)
	typed := toAuditRequestInfo(map[string]interface{}{
		"params": map[string]string{"id": "7"},
	})
	require.NotNil(t, typed)
	assert.Equal(t, map[string]string{"id": "7"}, typed.Params)
}

// TestInitLogDBSingleDBMigratesAuditLogs guards the single-DB deployment
// (no LOG_SQL_DSN, LOG_DB=DB): InitLogDB must still create audit_logs on the
// primary database on the master node, otherwise /api/audit fails with
// "Table 'audit_logs' doesn't exist" (1146). Multi-DB deployments go through
// migrateLOGDB; ClickHouse is LOG_SQL_DSN-only and unaffected.
func TestInitLogDBSingleDBMigratesAuditLogs(t *testing.T) {
	db := setupOAuthIdentityTestDB(t)

	prevLogDB := LOG_DB
	prevMaster := common.IsMasterNode
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode = true
	defer func() {
		LOG_DB = prevLogDB
		common.IsMasterNode = prevMaster
	}()

	require.NoError(t, InitLogDB())
	require.Same(t, db, LOG_DB)
	require.True(t, LOG_DB.Migrator().HasTable(&AuditLog{}), "single-DB master must auto-migrate audit_logs")
}
