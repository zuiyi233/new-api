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
// "billing_guard". The audit job is opt-in and defaults to disabled until an
// operator explicitly enables it.
type Setting struct {
	Enabled              bool `json:"enabled"`
	AuditIntervalSeconds int  `json:"audit_interval_seconds"`
	LookbackSeconds      int  `json:"lookback_seconds"`
	ScanBatchSize        int  `json:"scan_batch_size"`
}

var setting = Setting{
	Enabled:              false,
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
	if err := tx.AutoMigrate(&BillingCompensationTask{}); err != nil {
		return err
	}
	return tx.Model(&BillingCompensationTask{}).
		Where("status = ?", legacyCompensationStatusPending).
		Update("status", CompensationStatusUnverifiedCandidate).Error
}

func (*Module) RegisterConfig() {
	RegisterConfig()
}

func (*Module) RegisterEarlyHooks() {
	model.LocalSubscriptionExpiryDowngrade = ResolveExpiredSubscriptionDowngrade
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
	group.POST("/compensation-tasks/:id/confirm", middleware.RootAuth(), HandleConfirmCompensationTask)
	group.POST("/compensation-tasks/:id/dismiss", middleware.RootAuth(), HandleDismissCompensationTask)
	group.POST("/compensation-tasks/:id/execute", middleware.RootAuth(), HandleExecuteCompensationTask)
	group.POST("/audit/run", middleware.RootAuth(), HandleRunAudit)
}
