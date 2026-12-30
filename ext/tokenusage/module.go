package tokenusage

import (
	"context"
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	tokenUsageTokenIndexName = "idx_logs_token_usage"
	tokenUsageUserIndexName  = "idx_logs_user_usage"
)

var _ ext.Module = (*Module)(nil)

// Module owns the token usage report API and the logs covering indexes.
type Module struct {
	ext.BaseModule
}

func New() *Module {
	return &Module{}
}

func (*Module) Name() string {
	return "tokenusage"
}

func (*Module) Models() []any {
	return nil
}

// tokenUsageLogIndex mirrors the indexed columns of the logs table so GORM
// can build the covering indexes with a stable column order on every dialect.
type tokenUsageLogIndex struct {
	Type             int    `gorm:"column:type;index:idx_logs_token_usage,priority:1;index:idx_logs_user_usage,priority:1"`
	CreatedAt        int64  `gorm:"column:created_at;index:idx_logs_token_usage,priority:2;index:idx_logs_user_usage,priority:3"`
	ChannelId        int    `gorm:"column:channel_id;index:idx_logs_token_usage,priority:3"`
	ModelName        string `gorm:"column:model_name;index:idx_logs_token_usage,priority:4;index:idx_logs_user_usage,priority:4"`
	UserId           int    `gorm:"column:user_id;index:idx_logs_token_usage,priority:5;index:idx_logs_user_usage,priority:2"`
	PromptTokens     int    `gorm:"column:prompt_tokens;index:idx_logs_token_usage,priority:6;index:idx_logs_user_usage,priority:5"`
	CompletionTokens int    `gorm:"column:completion_tokens;index:idx_logs_token_usage,priority:7;index:idx_logs_user_usage,priority:6"`
	Quota            int    `gorm:"column:quota;index:idx_logs_token_usage,priority:8;index:idx_logs_user_usage,priority:7"`
}

func (tokenUsageLogIndex) TableName() string {
	return "logs"
}

func (m *Module) Migrate(ctx context.Context, tx *gorm.DB) error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) ||
		(model.LOG_DB != nil && model.LOG_DB.Dialector != nil && model.LOG_DB.Dialector.Name() == "clickhouse") {
		return nil
	}
	db := tx
	if model.LOG_DB != nil && model.LOG_DB != model.DB {
		db = model.LOG_DB
	}
	if db == nil {
		return errors.New("token usage migration requires a log database")
	}
	if ctx != nil {
		db = db.WithContext(ctx)
	}
	migrator := db.Migrator()
	for _, indexName := range []string{tokenUsageTokenIndexName, tokenUsageUserIndexName} {
		if migrator.HasIndex(&tokenUsageLogIndex{}, indexName) {
			continue
		}
		if err := migrator.CreateIndex(&tokenUsageLogIndex{}, indexName); err != nil {
			return fmt.Errorf("create logs index %s: %w", indexName, err)
		}
	}
	return nil
}

func (m *Module) RegisterAPIRoutes(api *gin.RouterGroup) {
	logRoute := api.Group("/log")
	logRoute.GET("/token-usage", middleware.AdminAuth(), GetLogsTokenUsage)
	logRoute.GET("/self/token-usage", middleware.UserAuth(), GetLogsSelfTokenUsage)
}
