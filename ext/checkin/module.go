package checkin

import (
	"context"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext"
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

func (*Module) Name() string {
	return "checkin"
}

func (*Module) Models() []any {
	return []any{
		&CheckinState{},
		&CheckinMilestoneRewardRecord{},
		&CheckinMakeupCardLedger{},
		&CheckinExt{},
		&CheckinDailyBudget{},
	}
}

func (*Module) Migrate(ctx context.Context, tx *gorm.DB) error {
	return migrateCheckin(ctx, tx)
}

func (*Module) RegisterConfig() {
	RegisterConfig()
}

func (*Module) RegisterEarlyHooks() {
	RegisterEarlyHooks()
}

func (*Module) StartJobs(ctx context.Context) (func(), error) {
	return StartJobs(ctx)
}

func (*Module) RegisterAPIRoutes(api *gin.RouterGroup) {
	RegisterAPIRoutes(api)
}

func RegisterEarlyHooks() {
	if err := RefreshCheckinSetting(); err != nil {
		common.SysError(common.LogText("checkin: initial checkin_setting load failed: %s", err.Error()))
	}
	model.LocalCheckinHook = handleLocalCheckin
}
