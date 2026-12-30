package codecenter

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type GiftQuotaResult struct {
	BaselineInitialized bool  `json:"baseline_initialized"`
	Scanned             int   `json:"scanned"`
	Applied             int   `json:"applied"`
	Skipped             int   `json:"skipped"`
	GiftQuotaTotal      int64 `json:"gift_quota_total"`
}

var _ service.ScheduledSystemTaskHandler = (*giftQuotaHandler)(nil)

type giftQuotaHandler struct{}

func (*giftQuotaHandler) Type() string {
	return GiftQuotaTaskType
}

func (*giftQuotaHandler) Enabled() bool {
	return true
}

func (*giftQuotaHandler) Interval() time.Duration {
	return time.Duration(GetSetting().GiftQuotaScanIntervalSeconds) * time.Second
}

func (*giftQuotaHandler) NewPayload() any {
	return nil
}

func (h *giftQuotaHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	if ctx == nil {
		ctx = context.Background()
	}
	if task == nil {
		common.SysError(common.LogText("codecenter gift quota task is nil"))
		return
	}
	result, err := runGiftQuotaJob(ctx)
	if err != nil {
		common.SysError(common.LogText("codecenter gift quota task failed: %s", err.Error()))
		if finishErr := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusFailed, result, err.Error()); finishErr != nil {
			common.SysError(common.LogText("codecenter gift quota mark failed error: %s", finishErr.Error()))
		}
		return
	}
	if finishErr := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, result, ""); finishErr != nil {
		common.SysError(common.LogText("codecenter gift quota mark succeeded error: %s", finishErr.Error()))
	}
}

func ensureGiftQuotaBaseline(ctx context.Context, db *gorm.DB) (bool, int64, error) {
	initialized := false
	var cursorValue int64
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cursor ExtCursor
		err := tx.Where("name = ?", CursorSubscriptionGiftLastID).First(&cursor).Error
		if err == nil {
			cursorValue = cursor.Value
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var maxID int64
		if err := tx.Model(&model.UserSubscription{}).Select("COALESCE(MAX(id), 0)").Scan(&maxID).Error; err != nil {
			return err
		}
		now := common.GetTimestamp()
		row := ExtCursor{Name: CursorSubscriptionGiftLastID, Value: maxID, UpdatedAt: now}
		result := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "name"}},
			DoNothing: true,
		}).Create(&row)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected > 0 {
			initialized = true
			cursorValue = maxID
			return nil
		}
		if err := tx.Where("name = ?", CursorSubscriptionGiftLastID).First(&cursor).Error; err != nil {
			return err
		}
		cursorValue = cursor.Value
		return nil
	})
	return initialized, cursorValue, err
}

func saveGiftQuotaCursor(ctx context.Context, db *gorm.DB, value int64) error {
	now := common.GetTimestamp()
	cursor := ExtCursor{Name: CursorSubscriptionGiftLastID, Value: value, UpdatedAt: now}
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "name"}},
		DoUpdates: clause.Assignments(map[string]any{"value": value, "updated_at": now}),
	}).Create(&cursor).Error
}

func runGiftQuotaJob(ctx context.Context) (GiftQuotaResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var result GiftQuotaResult
	if err := ctx.Err(); err != nil {
		return result, err
	}
	db, err := requireDB()
	if err != nil {
		return result, err
	}
	initialized, cursor, err := ensureGiftQuotaBaseline(ctx, db)
	if err != nil {
		return result, fmt.Errorf("codecenter gift quota baseline: %w", err)
	}
	if initialized {
		result.BaselineInitialized = true
		return result, nil
	}
	currentSetting := GetSetting()
	for {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		var subs []model.UserSubscription
		if err := db.WithContext(ctx).Where("id > ?", cursor).Order("id ASC").
			Limit(currentSetting.GiftQuotaScanBatchSize).Find(&subs).Error; err != nil {
			return result, fmt.Errorf("codecenter gift quota query subscriptions: %w", err)
		}
		if len(subs) == 0 {
			return result, nil
		}
		lastID := cursor
		for i := range subs {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			sub := &subs[i]
			applied, giftQuota, err := processSubscriptionGiftQuota(ctx, sub)
			if err != nil {
				return result, fmt.Errorf("codecenter gift quota subscription %d: %w", sub.Id, err)
			}
			result.Scanned++
			if applied {
				result.Applied++
				result.GiftQuotaTotal += int64(giftQuota)
			} else {
				result.Skipped++
			}
			lastID = int64(sub.Id)
		}
		if err := saveGiftQuotaCursor(ctx, db, lastID); err != nil {
			return result, fmt.Errorf("codecenter gift quota advance cursor: %w", err)
		}
		cursor = lastID
		if len(subs) < currentSetting.GiftQuotaScanBatchSize {
			return result, nil
		}
	}
}

func calculateSubscriptionGiftQuota(amount float64) (int, error) {
	if math.IsNaN(amount) || math.IsInf(amount, 0) {
		return 0, errors.New("gift quota amount must be a finite number")
	}
	if amount < 0 {
		return 0, errors.New("gift quota amount cannot be negative")
	}
	if amount == 0 {
		return 0, nil
	}
	if math.IsNaN(common.QuotaPerUnit) || math.IsInf(common.QuotaPerUnit, 0) || common.QuotaPerUnit <= 0 {
		return 0, errors.New("quota per unit is invalid")
	}
	quotaDecimal := decimal.NewFromFloat(amount).
		Mul(decimal.NewFromFloat(common.QuotaPerUnit)).
		Truncate(0)
	quota, clamp := common.QuotaFromDecimalChecked(quotaDecimal)
	if clamp != nil {
		return 0, fmt.Errorf("subscription gift quota out of range: %w", clamp)
	}
	if quota <= 0 {
		return 0, nil
	}
	return quota, nil
}

func markGiftLedgerFailed(sub *model.UserSubscription, giftQuota int, cause error) {
	if model.DB == nil || sub == nil || cause == nil {
		return
	}
	now := common.GetTimestamp()
	row := SubscriptionGiftLedger{
		UserSubscriptionId: sub.Id,
		UserId:             sub.UserId,
		PlanId:             sub.PlanId,
		GiftQuota:          giftQuota,
		Status:             GiftLedgerStatusFailed,
		LastError:          cause.Error(),
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	err := model.DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_subscription_id"}},
		DoUpdates: clause.Assignments(map[string]any{
			"status":     GiftLedgerStatusFailed,
			"last_error": cause.Error(),
			"updated_at": now,
		}),
	}).Create(&row).Error
	if err != nil {
		common.SysError(common.LogText("codecenter gift quota mark ledger failed error: %s", err.Error()))
	}
}

func applySubscriptionGiftQuotaTx(tx *gorm.DB, sub *model.UserSubscription, giftQuota int) (bool, error) {
	now := common.GetTimestamp()
	ledger := SubscriptionGiftLedger{
		UserSubscriptionId: sub.Id,
		UserId:             sub.UserId,
		PlanId:             sub.PlanId,
		GiftQuota:          giftQuota,
		Status:             GiftLedgerStatusPending,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_subscription_id"}},
		DoNothing: true,
	}).Create(&ledger).Error; err != nil {
		return false, err
	}
	var row SubscriptionGiftLedger
	if err := tx.Where("user_subscription_id = ?", sub.Id).First(&row).Error; err != nil {
		return false, err
	}
	if row.Status == GiftLedgerStatusApplied {
		return false, nil
	}
	maxCurrent := common.MaxWalletQuota - giftQuota
	result := tx.Model(&model.User{}).
		Where("id = ? AND quota <= ?", sub.UserId, maxCurrent).
		Update("quota", gorm.Expr("quota + ?", giftQuota))
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		return false, errors.New("subscription gift quota would exceed wallet limit or user does not exist")
	}
	if err := tx.Model(&SubscriptionGiftLedger{}).Where("id = ?", row.Id).Updates(map[string]any{
		"status":     GiftLedgerStatusApplied,
		"applied_at": now,
		"last_error": "",
		"updated_at": now,
	}).Error; err != nil {
		return false, err
	}
	return true, nil
}

func processSubscriptionGiftQuota(ctx context.Context, sub *model.UserSubscription) (bool, int, error) {
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	var planExt ExtSubscriptionPlan
	err := modelDB().Where("plan_id = ?", sub.PlanId).First(&planExt).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, 0, nil
	}
	if err != nil {
		return false, 0, err
	}
	if planExt.GiftQuotaAmount == 0 {
		return false, 0, nil
	}
	giftQuota, err := calculateSubscriptionGiftQuota(planExt.GiftQuotaAmount)
	if err != nil {
		common.SysError(common.LogText("codecenter gift quota skip subscription %d invalid plan %d gift amount: %s", sub.Id, sub.PlanId, err.Error()))
		return false, 0, nil
	}
	if giftQuota <= 0 {
		return false, 0, nil
	}
	applied := false
	err = modelDB().Transaction(func(tx *gorm.DB) error {
		var txErr error
		applied, txErr = applySubscriptionGiftQuotaTx(tx, sub, giftQuota)
		return txErr
	})
	if err != nil {
		markGiftLedgerFailed(sub, giftQuota, err)
		return false, 0, err
	}
	if !applied {
		return false, giftQuota, nil
	}
	invalidateUserCache(sub.UserId)
	model.RecordLog(sub.UserId, model.LogTypeSystem, common.NewMessage(
		"Subscription gift quota credited: {{quota}} (subscription #{{subscription_id}})",
		map[string]any{"quota": giftQuota, "subscription_id": sub.Id},
	))
	return true, giftQuota, nil
}
