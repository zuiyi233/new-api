package billingguard

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	SettingName = "billing_guard"

	DefaultAuditIntervalSeconds = 60
	MinAuditIntervalSeconds     = 10
	DefaultLookbackSeconds      = 3600
	DefaultScanBatchSize        = 200
)

// Setting is the layered billing guard configuration registered under
// "billing_guard". Production options do not carry billing_guard.* yet, so
// the defaults keep the audit job enabled every 60s over the last hour.
type Setting struct {
	Enabled              bool `json:"enabled"`
	AuditIntervalSeconds int  `json:"audit_interval_seconds"`
	LookbackSeconds      int  `json:"lookback_seconds"`
	ScanBatchSize        int  `json:"scan_batch_size"`
}

var setting = Setting{
	Enabled:              true,
	AuditIntervalSeconds: DefaultAuditIntervalSeconds,
	LookbackSeconds:      DefaultLookbackSeconds,
	ScanBatchSize:        DefaultScanBatchSize,
}

func RegisterConfig() {
	config.GlobalConfig.Register(SettingName, &setting)
}

func GetSetting() Setting {
	common.OptionMapRWMutex.RLock()
	current := setting
	common.OptionMapRWMutex.RUnlock()
	return NormalizeSetting(current)
}

func NormalizeSetting(raw Setting) Setting {
	normalized := raw
	if normalized.AuditIntervalSeconds <= 0 {
		normalized.AuditIntervalSeconds = DefaultAuditIntervalSeconds
	} else if normalized.AuditIntervalSeconds < MinAuditIntervalSeconds {
		normalized.AuditIntervalSeconds = MinAuditIntervalSeconds
	}
	if normalized.LookbackSeconds <= 0 {
		normalized.LookbackSeconds = DefaultLookbackSeconds
	}
	if normalized.ScanBatchSize <= 0 {
		normalized.ScanBatchSize = DefaultScanBatchSize
	}
	return normalized
}

var _ ext.Module = (*Module)(nil)

// Module owns subscription chain downgrade resolution (H8) and the failed
// request audit plus administrator-confirmed compensation guardrail.
type Module struct {
	ext.BaseModule
}

func New() *Module {
	return &Module{}
}

func (*Module) Name() string {
	return "billingguard"
}

func (*Module) Models() []any {
	return []any{&BillingCompensationTask{}}
}

func (*Module) Migrate(ctx context.Context, tx *gorm.DB) error {
	if tx == nil {
		return errors.New("billingguard migrate: database is not initialized")
	}
	if ctx != nil {
		tx = tx.WithContext(ctx)
	}
	return tx.AutoMigrate(&BillingCompensationTask{})
}

func (*Module) RegisterConfig() {
	RegisterConfig()
}

func (*Module) RegisterEarlyHooks() {
	model.LocalSubscriptionDowngradeTarget = ResolveSubscriptionDowngradeTarget
}

func (*Module) StartJobs(context.Context) (func(), error) {
	service.RegisterSystemTaskHandler(newAuditHandler())
	return nil, nil
}

func (*Module) RegisterAPIRoutes(api *gin.RouterGroup) {
	if api == nil {
		return
	}
	group := api.Group("/ext/billingguard")
	group.Use(middleware.AdminAuth())
	group.GET("/compensation-tasks", HandleListCompensationTasks)
	group.GET("/compensation-tasks/:id", HandleGetCompensationTask)
	group.POST("/compensation-tasks/:id/confirm", HandleConfirmCompensationTask)
	group.POST("/compensation-tasks/:id/dismiss", HandleDismissCompensationTask)
	group.POST("/compensation-tasks/:id/execute", HandleExecuteCompensationTask)
	group.POST("/audit/run", HandleRunAudit)
}
