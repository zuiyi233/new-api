package model

import (
	"bytes"
	"fmt"
	"log"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSanitizedLogWriterRedactsKnownDriverErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		want   string
		secret string
	}{
		{
			name:   "mysql duplicate entry",
			err:    &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'secret-value' for key 'users.idx'"},
			want:   "mysql error 1062",
			secret: "secret-value",
		},
		{
			name:   "postgres unique violation",
			err:    &pgconn.PgError{Code: "23505", Message: "duplicate key value", Detail: "Key (k)=(secret-value) already exists."},
			want:   "postgres error SQLSTATE 23505",
			secret: "secret-value",
		},
		{
			name:   "postgres pooler prepared statement conflict gets remediation hint",
			err:    &pgconn.PgError{Severity: "FATAL", Code: "08P01", Message: "prepared statement name is already in use: stmt_secret-value"},
			want:   "postgres error SQLSTATE 08P01: prepared statement conflict with a transaction-pooling proxy (PgBouncer/Neon/Supabase); other clients sharing this database must disable prepared statements, or upgrade PgBouncer to >=1.21 with max_prepared_statements enabled",
			secret: "secret-value",
		},
		{
			name:   "postgres duplicate prepared statement gets remediation hint",
			err:    &pgconn.PgError{Severity: "ERROR", Code: "42P05", Message: "prepared statement \"stmt_secret-value\" already exists"},
			want:   "postgres error SQLSTATE 42P05: prepared statement conflict with a transaction-pooling proxy (PgBouncer/Neon/Supabase); other clients sharing this database must disable prepared statements, or upgrade PgBouncer to >=1.21 with max_prepared_statements enabled",
			secret: "secret-value",
		},
		{
			name:   "wrapped mysql error",
			err:    fmt.Errorf("exec failed: %w", &mysql.MySQLError{Number: 1064, Message: "syntax error near 'secret-value'"}),
			want:   "mysql error 1064",
			secret: "secret-value",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			writer := &sanitizedLogWriter{delegate: log.New(&buf, "", 0)}
			writer.Printf("database error: %v", tc.err)

			assert.Contains(t, buf.String(), tc.want)
			assert.NotContains(t, buf.String(), tc.secret)
		})
	}
}

func TestGormLoggerRedactsSQLiteSQLParametersOutsideDebug(t *testing.T) {
	previousDebug := common.DebugEnabled
	t.Cleanup(func() { common.DebugEnabled = previousDebug })

	query := "SELECT * FROM missing_table WHERE secret = ?"
	secret := "secret-value"

	logQuery := func(debug bool) string {
		common.DebugEnabled = debug
		var buf bytes.Buffer
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: newGormLogger(&buf)})
		require.NoError(t, err)
		require.Error(t, db.Exec(query, secret).Error)
		return buf.String()
	}

	productionLog := logQuery(false)
	assert.Contains(t, productionLog, "WHERE secret = ?")
	assert.NotContains(t, productionLog, secret)
	assert.Contains(t, productionLog, "sqlite error")

	debugLog := logQuery(true)
	assert.NotContains(t, debugLog, secret)
	assert.Contains(t, debugLog, "sqlite error")
}

func TestGormDebugLoggerKeepsSQLParametersParameterized(t *testing.T) {
	var buf bytes.Buffer
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: newGormLogger(&buf)})
	require.NoError(t, err)
	db = db.Debug()
	require.Error(t, db.Exec("SELECT * FROM missing_table WHERE secret = ?", "secret-value").Error)

	assert.NotContains(t, buf.String(), "secret-value")
	assert.Contains(t, buf.String(), "WHERE secret = ?")
}

func TestGormLoggerRedactsSQLiteDriverError(t *testing.T) {
	previousDebug := common.DebugEnabled
	common.DebugEnabled = false
	t.Cleanup(func() { common.DebugEnabled = previousDebug })

	var buf bytes.Buffer
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: newGormLogger(&buf)})
	require.NoError(t, err)

	require.Error(t, db.Exec("INSERT INTO missing_table (secret) VALUES (?)", "secret-value").Error)

	assert.Contains(t, buf.String(), "sqlite error")
	assert.NotContains(t, buf.String(), "secret-value")
}

func TestGormLoggerSlowThresholdConfiguration(t *testing.T) {
	previousDebug := common.DebugEnabled
	common.DebugEnabled = false
	t.Cleanup(func() {
		common.DebugEnabled = previousDebug
	})

	trace := func() string {
		var buf bytes.Buffer
		gormLogger := newGormLogger(&buf)
		gormLogger.Trace(nil, time.Now().Add(-time.Second), func() (string, int64) {
			return "SELECT 1", 1
		}, nil)
		return buf.String()
	}

	t.Run("zero disables slow query logging", func(t *testing.T) {
		t.Setenv("SQL_SLOW_THRESHOLD_MS", "0")
		assert.Empty(t, trace())
	})

	for _, value := range []string{"-1", "3600001", "not-a-number"} {
		t.Run("out of range falls back to default: "+value, func(t *testing.T) {
			t.Setenv("SQL_SLOW_THRESHOLD_MS", value)
			assert.Contains(t, trace(), "SLOW SQL >= 200ms")
		})
	}
}
