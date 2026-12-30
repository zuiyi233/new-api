package chatlog

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var _ ext.Module = (*Module)(nil)

type Module struct {
	ext.BaseModule
}

func New() *Module {
	return &Module{}
}

func (Module) Name() string {
	return "chatlog"
}

func (Module) Models() []any {
	return nil
}

func (Module) Migrate(ctx context.Context, tx *gorm.DB) error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return nil
	}
	if model.LOG_DB != nil && model.LOG_DB != model.DB {
		db := model.LOG_DB
		if ctx != nil {
			db = db.WithContext(ctx)
		}
		return db.AutoMigrate(&ChatLog{})
	}
	if tx == nil {
		tx = model.DB
	}
	if tx == nil {
		return errors.New("chatlog migrate: database is not initialized")
	}
	if ctx != nil {
		tx = tx.WithContext(ctx)
	}
	return tx.AutoMigrate(&ChatLog{})
}

func (Module) RegisterEarlyHooks() {
	InitChatLog()
}

func (Module) RegisterAPIRoutes(api *gin.RouterGroup) {
	if api == nil {
		return
	}
	chatLogRoute := api.Group("/chat-log")
	chatLogRoute.Use(middleware.AdminAuth())
	chatLogRoute.Use(middleware.CriticalRateLimit())
	chatLogRoute.GET("/", GetChatLogs)
	chatLogRoute.GET("/config", GetChatLogConfig)
	chatLogRoute.POST("/config", UpdateChatLogConfig)
}
