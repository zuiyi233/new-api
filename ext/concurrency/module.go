package concurrency

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	CleanupTaskType     = "ext_concurrency_cleanup"
	cleanupTaskInterval = time.Hour
)

var _ ext.Module = (*Module)(nil)

// Module owns user concurrency grants, the per-user override side table and
// the self snapshot API.
type Module struct {
	ext.BaseModule
}

func New() *Module {
	return &Module{}
}

func (*Module) Name() string {
	return "concurrency"
}

func (*Module) Models() []any {
	return []any{&UserConcurrencyGrant{}, &UserConcurrencyOverride{}}
}

func (*Module) Migrate(ctx context.Context, tx *gorm.DB) error {
	return Migrate(ctx, tx)
}

func (*Module) RegisterConfig() {
	RegisterConfig()
}

func (*Module) StartJobs(context.Context) (func(), error) {
	service.RegisterSystemTaskHandler(&concurrencyCleanupHandler{})
	return nil, nil
}

func (*Module) RegisterAPIRoutes(api *gin.RouterGroup) {
	if api == nil {
		return
	}
	userRoute := api.Group("/user")
	selfRoute := userRoute.Group("/")
	selfRoute.Use(middleware.UserAuth())
	selfRoute.GET("/self/concurrency", GetSelfConcurrency)

	adminRoute := api.Group("/ext/concurrency")
	adminRoute.Use(middleware.AdminAuth())
	adminRoute.GET("/grants", ListConcurrencyGrants)
	adminRoute.POST("/grants", CreateConcurrencyGrant)
	adminRoute.POST("/grants/:id/revoke", RevokeConcurrencyGrant)
	adminRoute.PUT("/users/:id/override", UpdateUserConcurrencyOverride)
}

// Migrate creates the concurrency tables when absent and copies legacy
// users.concurrency_override values into ext_user_concurrency rows that do
// not exist yet. Existing rows and the users table are never modified.
func Migrate(ctx context.Context, tx *gorm.DB) error {
	if tx == nil {
		return errors.New("concurrency migrate: database is not initialized")
	}
	if ctx != nil {
		tx = tx.WithContext(ctx)
	}
	if err := tx.AutoMigrate(&UserConcurrencyGrant{}, &UserConcurrencyOverride{}); err != nil {
		return fmt.Errorf("concurrency migrate: %w", err)
	}
	return migrateLegacyConcurrencyOverride(tx)
}

type legacyUserConcurrencyOverride struct {
	Id                  int  `gorm:"column:id"`
	ConcurrencyOverride *int `gorm:"column:concurrency_override"`
}

func migrateLegacyConcurrencyOverride(tx *gorm.DB) error {
	if !tx.Migrator().HasTable("users") || !tx.Migrator().HasColumn("users", "concurrency_override") {
		return nil
	}
	var rows []legacyUserConcurrencyOverride
	if err := tx.Table("users").Select("id, concurrency_override").
		Where("concurrency_override IS NOT NULL").
		Find(&rows).Error; err != nil {
		return fmt.Errorf("read legacy user concurrency overrides: %w", err)
	}
	now := common.GetTimestamp()
	for _, row := range rows {
		if row.Id <= 0 || row.ConcurrencyOverride == nil {
			continue
		}
		value := *row.ConcurrencyOverride
		override := UserConcurrencyOverride{
			UserId:              row.Id,
			ConcurrencyOverride: &value,
			UpdatedAt:           now,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}},
			DoNothing: true,
		}).Create(&override).Error; err != nil {
			return fmt.Errorf("migrate user %d concurrency override: %w", row.Id, err)
		}
	}
	return nil
}

type CleanupResult struct {
	ExpiredCount int64 `json:"expired_count"`
}

var _ service.ScheduledSystemTaskHandler = (*concurrencyCleanupHandler)(nil)

type concurrencyCleanupHandler struct{}

func (*concurrencyCleanupHandler) Type() string {
	return CleanupTaskType
}

func (*concurrencyCleanupHandler) Enabled() bool {
	return true
}

func (*concurrencyCleanupHandler) Interval() time.Duration {
	return cleanupTaskInterval
}

func (*concurrencyCleanupHandler) NewPayload() any {
	return nil
}

func (*concurrencyCleanupHandler) Run(_ context.Context, task *model.SystemTask, runnerID string) {
	expired, err := ExpireUserConcurrencyGrants(common.GetTimestamp())
	status := model.SystemTaskStatusSucceeded
	errorMessage := ""
	if err != nil {
		status = model.SystemTaskStatusFailed
		errorMessage = err.Error()
	}
	result := CleanupResult{ExpiredCount: expired}
	if finishErr := model.FinishSystemTask(task.TaskID, runnerID, status, result, errorMessage); finishErr != nil {
		common.SysError(common.LogText("concurrency cleanup failed to persist task result: %s", finishErr.Error()))
	}
}
