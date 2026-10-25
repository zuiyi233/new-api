package model

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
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

// LOCAL-ADAPT: upstream 058c8231b — 移植上游排序复合索引矩阵测试。
// 本地无 TEST_MYSQL_DSN / TEST_POSTGRES_DSN，mysql/postgres 分支实际执行会被跳过
// (未实测，避免伪造通过)；SQLite 分支真实运行并经 PRAGMA 校验索引真实建立。
func TestAuditLogSortIndexDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.Open(dsn)
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "audit_sort_test_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			previousType := common.LogDatabaseType()
			common.SetLogDatabaseType(common.DatabaseType(dialect))
			t.Cleanup(func() {
				common.SetLogDatabaseType(previousType)
				assert.NoError(t, sqlDB.Close())
			})
			versionSQL := "SELECT version()"
			if dialect == "sqlite" {
				versionSQL = "SELECT sqlite_version()"
			}
			var version string
			require.NoError(t, db.Raw(versionSQL).Scan(&version).Error)
			t.Logf("database version: %s", version)
			for _, upgrade := range []bool{false, true} {
				t.Run(fmt.Sprintf("upgrade=%v", upgrade), func(t *testing.T) {
					db := db
					if dialect == "postgres" {
						db = db.Begin()
						require.NoError(t, db.Error)
						t.Cleanup(func() { assert.NoError(t, db.Rollback().Error) })
						schemaName := fmt.Sprintf("audit_sort_test_%d", time.Now().UnixNano())
						require.NoError(t, db.Exec("CREATE SCHEMA ?", clause.Table{Name: schemaName}).Error)
						require.NoError(t, db.Exec("SET LOCAL search_path TO ?", clause.Table{Name: schemaName}).Error)
					} else {
						t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(&AuditLog{})) })
					}
					previousLogDB := LOG_DB
					LOG_DB = db
					t.Cleanup(func() { LOG_DB = previousLogDB })
					require.NoError(t, MigrateAuditLogs())
					if upgrade {
						require.NoError(t, db.Migrator().DropIndex(&AuditLog{}, "idx_audit_time_event"))
					}
					entries := []AuditLog{
						{EventId: "event-older", CreatedAt: 100, UserId: 1, ActorRole: common.RoleCommonUser},
						{EventId: "event-a", CreatedAt: 200, UserId: 1, ActorRole: common.RoleCommonUser},
						{EventId: "event-z", CreatedAt: 200, UserId: 1, ActorRole: common.RoleCommonUser},
					}
					require.NoError(t, db.Create(&entries).Error)
					originalIndexes, err := db.Migrator().GetIndexes(&AuditLog{})
					require.NoError(t, err)
					for range 2 {
						require.NoError(t, MigrateAuditLogs())
					}
					indexes, err := db.Migrator().GetIndexes(&AuditLog{})
					require.NoError(t, err)
					byName := make(map[string]gorm.Index, len(indexes))
					for _, index := range indexes {
						byName[index.Name()] = index
					}
					index, ok := byName["idx_audit_time_event"]
					require.True(t, ok, "migration must create the audit ordering index")
					var columns []string
					if dialect == "postgres" {
						// GORM's PostgreSQL GetIndexes does not preserve index key order.
						require.NoError(t, db.Raw(`
SELECT attribute.attname
FROM pg_catalog.pg_index AS index_meta
CROSS JOIN LATERAL unnest(index_meta.indkey) WITH ORDINALITY AS index_column(attnum, ordinal_position)
JOIN pg_catalog.pg_attribute AS attribute
  ON attribute.attrelid = index_meta.indrelid AND attribute.attnum = index_column.attnum
WHERE index_meta.indexrelid = to_regclass(?)
ORDER BY index_column.ordinal_position
`, index.Name()).Scan(&columns).Error)
					} else {
						columns = index.Columns()
					}
					assert.Equal(t, []string{"created_at", "event_id"}, columns)
					for _, original := range originalIndexes {
						preserved, ok := byName[original.Name()]
						require.True(t, ok, "existing index %s must remain", original.Name())
						assert.Equal(t, original.Columns(), preserved.Columns(), original.Name())
						originalUnique, originalKnown := original.Unique()
						preservedUnique, preservedKnown := preserved.Unique()
						assert.Equal(t, originalKnown, preservedKnown, original.Name())
						assert.Equal(t, originalUnique, preservedUnique, original.Name())
					}
					if dialect == "sqlite" {
						// 直接经 PRAGMA 校验复合索引在 SQLite 中真实建立(列序 created_at, event_id)
						var indexList []struct {
							Seq    int
							Name   string
							Unique int
						}
						require.NoError(t, db.Raw("PRAGMA index_list(audit_sort_test_audit_logs)").Scan(&indexList).Error)
						var timeEventIndex bool
						for _, idx := range indexList {
							if idx.Name != "idx_audit_time_event" {
								continue
							}
							timeEventIndex = true
							var columns []struct{ Name string }
							require.NoError(t, db.Raw("PRAGMA index_info(idx_audit_time_event)").Scan(&columns).Error)
							assert.Len(t, columns, 2)
							assert.Equal(t, []string{"created_at", "event_id"}, []string{columns[0].Name, columns[1].Name})
						}
						require.True(t, timeEventIndex, "sqlite must create the idx_audit_time_event composite index")
					}
					var stored []AuditLog
					require.NoError(t, db.Order("id").Find(&stored).Error)
					assert.Equal(t, entries, stored, "migration must preserve existing audit records")
					logs, total, err := GetAuditLogs(AuditLogFilter{}, 0, 2, common.RoleRootUser)
					require.NoError(t, err)
					assert.EqualValues(t, 3, total)
					require.Len(t, logs, 2)
					assert.Equal(t, []string{"event-z", "event-a"}, []string{logs[0].EventId, logs[1].EventId})
					logs, total, err = GetAuditLogs(AuditLogFilter{}, 2, 2, common.RoleRootUser)
					require.NoError(t, err)
					assert.EqualValues(t, 3, total)
					require.Len(t, logs, 1)
					assert.Equal(t, "event-older", logs[0].EventId)
					assert.Error(t, db.Create(&AuditLog{EventId: "event-a"}).Error, "event IDs must remain unique")
				})
			}
		})
	}
}
