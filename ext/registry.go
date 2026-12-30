package ext

import (
	"context"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var (
	modules []Module
	stopFns []func()
)

// RegisterModules appends modules in deterministic order. ext/all calls this
// from its init so main.go only needs the five aggregate entry points.
func RegisterModules(ms ...Module) {
	for _, m := range ms {
		if m != nil {
			modules = append(modules, m)
		}
	}
}

func RegisteredModules() []Module {
	return append([]Module(nil), modules...)
}

func RegisterConfig() {
	for _, m := range modules {
		m.RegisterConfig()
	}
}

// Migrate creates ext tables and runs module migrations on the master node
// only, mirroring upstream model.InitDB's master-only AutoMigrate semantics.
func Migrate(ctx context.Context) error {
	if !common.IsMasterNode || model.DB == nil {
		return nil
	}
	for _, m := range modules {
		if models := m.Models(); len(models) > 0 {
			if err := model.DB.AutoMigrate(models...); err != nil {
				return fmt.Errorf("ext %s automigrate: %w", m.Name(), err)
			}
		}
		if err := model.DB.Transaction(func(tx *gorm.DB) error {
			return m.Migrate(ctx, tx)
		}); err != nil {
			return fmt.Errorf("ext %s migrate: %w", m.Name(), err)
		}
	}
	return nil
}

func RegisterEarlyHooks() {
	for _, m := range modules {
		m.RegisterEarlyHooks()
	}
}

func StartJobs(ctx context.Context) error {
	for _, m := range modules {
		stop, err := m.StartJobs(ctx)
		if err != nil {
			return fmt.Errorf("ext %s start jobs: %w", m.Name(), err)
		}
		if stop != nil {
			stopFns = append(stopFns, stop)
		}
	}
	return nil
}

func StopJobs() {
	for i := len(stopFns) - 1; i >= 0; i-- {
		stopFns[i]()
	}
	stopFns = nil
}

func RegisterAPIRoutes(api *gin.RouterGroup) {
	for _, m := range modules {
		m.RegisterAPIRoutes(api)
	}
}

func RegisterTopLevelRoutes(r *gin.Engine) {
	for _, m := range modules {
		m.RegisterTopLevelRoutes(r)
	}
}
