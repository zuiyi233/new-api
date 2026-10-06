package model

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/proto"
	"github.com/QuantumNous/new-api/common"
	sqlitedriver "github.com/glebarez/go-sqlite"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	defaultSlowThresholdMs = 200
	maxSlowThresholdMs     = 60 * 60 * 1000
)

func newGormConfig(prepareStmt bool) *gorm.Config {
	return &gorm.Config{
		PrepareStmt: prepareStmt,
		Logger:      newGormLogger(os.Stdout),
	}
}

// LOCAL-ADAPT: upstream 2035a82ae — 融合上游新增的 ClickHouse proto.Exception
// 错误收敛。参数化与脱敏保持本地语义:无论 DEBUG 与否 SQL 都不展开绑定值,
// 驱动错误一律收敛为稳定错误码,防止查询数据渗入日志(见 gorm_logger_test.go)。
func newGormLogger(w io.Writer) logger.Interface {
	slowThresholdMs := common.GetEnvOrDefault("SQL_SLOW_THRESHOLD_MS", defaultSlowThresholdMs)
	if slowThresholdMs < 0 || slowThresholdMs > maxSlowThresholdMs {
		common.SysError(fmt.Sprintf("invalid SQL_SLOW_THRESHOLD_MS %d (allowed 0-%d, 0 disables slow query log), using default %d", slowThresholdMs, maxSlowThresholdMs, defaultSlowThresholdMs))
		slowThresholdMs = defaultSlowThresholdMs
	}

	// Keep the writer seam so GORM retains the original SQL call site and its
	// ParamsFilter type assertion while database driver errors are sanitized.
	return logger.New(&sanitizedLogWriter{
		delegate: log.New(w, "\r\n", log.LstdFlags),
	}, logger.Config{
		SlowThreshold:             time.Duration(slowThresholdMs) * time.Millisecond,
		LogLevel:                  logger.Warn,
		IgnoreRecordNotFoundError: true,
		// db.Debug() may raise verbosity to Info, but must not disable query
		// parameterization and leak secrets into SQL logs.
		ParameterizedQueries: true,
		Colorful:             true,
	})
}

// ParameterizedQueries prevents GORM from expanding bound values into SQL.
// Driver errors are sanitized separately because server messages can inline
// values even when the SQL trace itself is parameterized.
type sanitizedLogWriter struct {
	delegate *log.Logger
}

func (s *sanitizedLogWriter) Printf(format string, args ...interface{}) {
	for i, arg := range args {
		if err, ok := arg.(error); ok {
			args[i] = sanitizeDBError(err)
		}
	}
	s.delegate.Printf(format, args...)
}

// Only database server errors are reduced to stable codes. Network and
// context errors are kept intact because they do not contain SQL values.
func sanitizeDBError(err error) error {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) && mysqlErr != nil {
		return fmt.Errorf("mysql error %d", mysqlErr.Number)
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr != nil {
		// 08P01 是 PgBouncer 对同连接重名 Parse 的 FATAL，42P05 是原生 PostgreSQL 的
		// duplicate_prepared_statement；都指向预处理语句与事务池代理不兼容。
		if pgErr.Code == "08P01" || pgErr.Code == "42P05" {
			return fmt.Errorf("postgres error SQLSTATE %s: prepared statement conflict with a transaction-pooling proxy (PgBouncer/Neon/Supabase); other clients sharing this database must disable prepared statements, or upgrade PgBouncer to >=1.21 with max_prepared_statements enabled", pgErr.Code)
		}
		return fmt.Errorf("postgres error SQLSTATE %s", pgErr.Code)
	}

	var chErr *proto.Exception
	if errors.As(err, &chErr) && chErr != nil {
		return fmt.Errorf("clickhouse error %d", chErr.Code)
	}

	var sqliteErr *sqlitedriver.Error
	if errors.As(err, &sqliteErr) && sqliteErr != nil {
		return fmt.Errorf("sqlite error %d", sqliteErr.Code())
	}

	return err
}
