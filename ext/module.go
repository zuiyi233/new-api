package ext

import (
	"context"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Module is the lifecycle contract for local ext modules. Implementations must
// be idempotent and concurrency-safe and must not touch the database or start
// goroutines in constructors or init().
type Module interface {
	Name() string
	Models() []any
	Migrate(ctx context.Context, tx *gorm.DB) error
	RegisterConfig()
	RegisterEarlyHooks()
	StartJobs(ctx context.Context) (stop func(), err error)
	RegisterAPIRoutes(api *gin.RouterGroup)
	RegisterTopLevelRoutes(r *gin.Engine)
}

// BaseModule provides empty defaults so modules only override what they need.
type BaseModule struct{}

func (BaseModule) Models() []any                             { return nil }
func (BaseModule) Migrate(context.Context, *gorm.DB) error   { return nil }
func (BaseModule) RegisterConfig()                           {}
func (BaseModule) RegisterEarlyHooks()                       {}
func (BaseModule) StartJobs(context.Context) (func(), error) { return nil, nil }
func (BaseModule) RegisterAPIRoutes(*gin.RouterGroup)        {}
func (BaseModule) RegisterTopLevelRoutes(*gin.Engine)        {}
