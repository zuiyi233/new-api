package channelpolicy

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	policyRefreshInterval  = 8 * time.Second
	ChannelPolicySyncTopic = "ext_channel_policy"
)

var _ ext.Module = (*Module)(nil)

// Module owns channel policies, the peak window config and short cooldowns.
type Module struct {
	ext.BaseModule
}

func New() *Module {
	return &Module{}
}

func (*Module) Name() string {
	return "channelpolicy"
}

func Models() []any {
	return []any{&ChannelPolicy{}}
}

func (*Module) Models() []any {
	return Models()
}

func (*Module) Migrate(ctx context.Context, tx *gorm.DB) error {
	return Migrate(ctx, tx)
}

func (*Module) RegisterConfig() {
	RegisterConfig()
}

func (*Module) RegisterEarlyHooks() {
	model.LocalCandidateFilter = LocalCandidateFilter
	service.LocalChannelErrorHook = LocalChannelErrorHook
	service.RegisterSyncTopic(ChannelPolicySyncTopic, reloadChannelPolicySync)
	ReloadPeakSetting()
	if err := RefreshPolicyCache(context.Background()); err != nil {
		policyCache.Store(emptyPolicySnapshot)
		common.SysError(common.LogText("channelpolicy: initial policy cache load failed: %s", err.Error()))
	}
}

func (*Module) StartJobs(ctx context.Context) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	jobCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	if err := RefreshPolicyCache(jobCtx); err != nil {
		common.SysError(common.LogText("channelpolicy: initial policy cache load failed: %s", err.Error()))
	}
	go func() {
		defer close(done)
		ticker := time.NewTicker(policyRefreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-ticker.C:
				if err := reloadChannelPolicySync(jobCtx); err != nil && jobCtx.Err() == nil {
					common.SysError(common.LogText("channelpolicy: policy cache refresh failed: %s", err.Error()))
				}
			}
		}
	}()
	stop := func() {
		cancel()
		<-done
	}
	return stop, nil
}

func (*Module) RegisterAPIRoutes(api *gin.RouterGroup) {
	if api == nil {
		return
	}
	group := api.Group("/ext/channel-policy")
	group.Use(middleware.AdminAuth())
	group.GET("", ListChannelPolicies)
	group.GET("/", ListChannelPolicies)
	group.GET("/peak-setting", GetPeakSetting)
	group.PUT("/peak-setting", UpdatePeakSetting)
	group.GET("/:channel_id", GetChannelPolicy)
	group.PUT("/:channel_id", UpdateChannelPolicy)
	group.POST("/:channel_id/cooldown/clear", ClearChannelPolicyCooldown)
}
