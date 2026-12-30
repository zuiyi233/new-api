package invite

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	SettleTaskType          = "ext_invite_rebate_settle"
	settleTaskInterval      = time.Minute
	topupScanBatchSize      = 200
	redemptionScanBatchSize = 200
	consumeLogScanBatchSize = 500
)

var _ service.ScheduledSystemTaskHandler = (*settleHandler)(nil)

type SettleResult struct {
	BaselineInitialized  bool `json:"baseline_initialized"`
	Disabled             bool `json:"disabled"`
	TopUpsProcessed      int  `json:"topups_processed"`
	TopUpsSkipped        int  `json:"topups_skipped"`
	RedemptionsProcessed int  `json:"redemptions_processed"`
	RedemptionsSkipped   int  `json:"redemptions_skipped"`
	ConsumeLogsProcessed int  `json:"consume_logs_processed"`
	RewardsCreated       int  `json:"rewards_created"`
}

type settleHandler struct{}

func newSettleHandler() *settleHandler {
	return &settleHandler{}
}

func (*settleHandler) Type() string {
	return SettleTaskType
}

// Enabled always returns true so the watermark keeps advancing while rebates
// are disabled; otherwise re-enabling would backfill the disabled period.
func (*settleHandler) Enabled() bool {
	return true
}

func (*settleHandler) Interval() time.Duration {
	return settleTaskInterval
}

func (*settleHandler) NewPayload() any {
	return nil
}

func (h *settleHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	if ctx == nil {
		ctx = context.Background()
	}
	if task == nil {
		common.SysError(common.LogText("invite rebate settle task is nil"))
		return
	}
	result, err := runIncrementalSettlement(ctx)
	if err != nil {
		common.SysError(common.LogText("invite rebate settle failed: %s", err.Error()))
		if finishErr := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusFailed, nil, err.Error()); finishErr != nil {
			common.SysError(common.LogText("invite rebate settle mark failed error: %s", finishErr.Error()))
		}
		return
	}
	if finishErr := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, result, ""); finishErr != nil {
		common.SysError(common.LogText("invite rebate settle mark succeeded error: %s", finishErr.Error()))
	}
}

func runIncrementalSettlement(ctx context.Context) (SettleResult, error) {
	if err := ctx.Err(); err != nil {
		return SettleResult{}, fmt.Errorf("invite rebate settlement canceled: %w", err)
	}
	if model.DB == nil {
		return SettleResult{}, errors.New("invite rebate settlement: database is not initialized")
	}
	initialized, err := ensureInviteCursorBaseline(ctx)
	if err != nil {
		return SettleResult{}, err
	}
	if initialized {
		return SettleResult{BaselineInitialized: true}, nil
	}

	setting := GetAffiliateRebateSetting()
	if setting == nil || !setting.Enabled {
		if err := fastForwardAllInviteCursors(ctx); err != nil {
			return SettleResult{}, err
		}
		return SettleResult{Disabled: true}, nil
	}

	_, registrationEnabled, err := normalizeAffiliateRebateSetting(setting)
	if err != nil {
		return SettleResult{}, err
	}
	var result SettleResult
	if registrationEnabled {
		if err := processInviteTopUps(ctx, &result); err != nil {
			return result, err
		}
		if err := processInviteRedemptions(ctx, &result); err != nil {
			return result, err
		}
	} else {
		if err := fastForwardRegistrationCursors(ctx); err != nil {
			return result, err
		}
	}
	if err := processInviteConsumeLogs(ctx, &result); err != nil {
		return result, err
	}
	return result, nil
}

func processInviteTopUps(ctx context.Context, result *SettleResult) error {
	db := model.DB.WithContext(ctx)
	completeTime, err := getInviteCursor(db, CursorTopUpCompleteTime, 0)
	if err != nil {
		return fmt.Errorf("invite rebate read topup cursor: %w", err)
	}
	lastID, err := getInviteCursor(db, CursorTopUpLastID, 0)
	if err != nil {
		return fmt.Errorf("invite rebate read topup id cursor: %w", err)
	}
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("invite rebate topup scan canceled: %w", err)
		}
		var topups []model.TopUp
		if err := db.Model(&model.TopUp{}).
			Where("status = ? AND complete_time > 0 AND (complete_time > ? OR (complete_time = ? AND id > ?))",
				common.TopUpStatusSuccess, completeTime, completeTime, lastID).
			Order("complete_time ASC, id ASC").
			Limit(topupScanBatchSize).
			Find(&topups).Error; err != nil {
			return fmt.Errorf("invite rebate query topups: %w", err)
		}
		if len(topups) == 0 {
			return nil
		}
		for i := range topups {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("invite rebate topup scan canceled: %w", err)
			}
			topUp := &topups[i]
			if err := processInviteTopUp(ctx, topUp, result); err != nil {
				return err
			}
			completeTime = topUp.CompleteTime
			lastID = int64(topUp.Id)
		}
	}
}

func processInviteTopUp(ctx context.Context, topUp *model.TopUp, result *SettleResult) error {
	tradeNo := strings.TrimSpace(topUp.TradeNo)
	if tradeNo == "" {
		common.SysError(common.LogText("invite rebate: skip topup %d with empty trade_no", topUp.Id))
		result.TopUpsSkipped++
		return advanceTopUpCursor(ctx, topUp)
	}
	creditedQuota, err := topUpCreditedQuota(topUp)
	if err != nil {
		common.SysError(common.LogText("invite rebate: skip topup %d trade_no=%s invalid credited quota: %v", topUp.Id, tradeNo, err))
		result.TopUpsSkipped++
		return advanceTopUpCursor(ctx, topUp)
	}
	if creditedQuota >= common.MaxQuota {
		common.SysError(common.LogText("invite rebate: skip topup %d trade_no=%s credited quota %d exceeds rebate range", topUp.Id, tradeNo, creditedQuota))
		result.TopUpsSkipped++
		return advanceTopUpCursor(ctx, topUp)
	}

	var rewards []RebateReward
	err = model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var txErr error
		rewards, txErr = RegisterAffiliateRebateTopupTx(tx, topUp.UserId, AffiliateRebateSourceTopUp, tradeNo, creditedQuota)
		if txErr != nil {
			return txErr
		}
		return setTopUpCursorTx(tx, topUp)
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		common.SysError(common.LogText("invite rebate: skip topup %d trade_no=%s invitee user %d not found", topUp.Id, tradeNo, topUp.UserId))
		result.TopUpsSkipped++
		return advanceTopUpCursor(ctx, topUp)
	}
	if err != nil {
		common.SysError(common.LogText("invite rebate: settle topup %d trade_no=%s failed: %v", topUp.Id, tradeNo, err))
		return fmt.Errorf("invite rebate settle topup %d: %w", topUp.Id, err)
	}
	RecordRebateRewards(rewards)
	result.TopUpsProcessed++
	result.RewardsCreated += len(rewards)
	return nil
}

type redemptionExtBenefit struct {
	BenefitType string `gorm:"column:benefit_type"`
}

func redemptionAllowsRebate(ctx context.Context, redemptionID int) (bool, error) {
	var rows []redemptionExtBenefit
	err := model.DB.WithContext(ctx).Table("ext_redemption_ext").
		Select("benefit_type").
		Where("redemption_id = ?", redemptionID).
		Limit(1).
		Find(&rows).Error
	if err != nil {
		return false, err
	}
	if len(rows) == 0 {
		return true, nil
	}
	benefitType := strings.ToLower(strings.TrimSpace(rows[0].BenefitType))
	return benefitType == "" || benefitType == "quota" || benefitType == "mixed", nil
}

func processInviteRedemptions(ctx context.Context, result *SettleResult) error {
	db := model.DB.WithContext(ctx)
	redeemedTime, err := getInviteCursor(db, CursorRedemptionRedeemedTime, 0)
	if err != nil {
		return fmt.Errorf("invite rebate read redemption cursor: %w", err)
	}
	lastID, err := getInviteCursor(db, CursorRedemptionLastID, 0)
	if err != nil {
		return fmt.Errorf("invite rebate read redemption id cursor: %w", err)
	}
	hasExt := model.DB.Migrator().HasTable("ext_redemption_ext")
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("invite rebate redemption scan canceled: %w", err)
		}
		var redemptions []model.Redemption
		if err := db.Unscoped().Model(&model.Redemption{}).
			Where("status = ? AND quota > 0 AND redeemed_time > 0 AND (redeemed_time > ? OR (redeemed_time = ? AND id > ?))",
				common.RedemptionCodeStatusUsed, redeemedTime, redeemedTime, lastID).
			Order("redeemed_time ASC, id ASC").
			Limit(redemptionScanBatchSize).
			Find(&redemptions).Error; err != nil {
			return fmt.Errorf("invite rebate query redemptions: %w", err)
		}
		if len(redemptions) == 0 {
			return nil
		}
		for i := range redemptions {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("invite rebate redemption scan canceled: %w", err)
			}
			redemption := &redemptions[i]
			if err := processInviteRedemption(ctx, hasExt, redemption, result); err != nil {
				return err
			}
			redeemedTime = redemption.RedeemedTime
			lastID = int64(redemption.Id)
		}
	}
}

func processInviteRedemption(ctx context.Context, hasExt bool, redemption *model.Redemption, result *SettleResult) error {
	if hasExt {
		allowed, err := redemptionAllowsRebate(ctx, redemption.Id)
		if err != nil {
			common.SysError(common.LogText("invite rebate: check redemption %d benefit failed: %v", redemption.Id, err))
			return fmt.Errorf("invite rebate check redemption %d benefit: %w", redemption.Id, err)
		}
		if !allowed {
			result.RedemptionsSkipped++
			return advanceRedemptionCursor(ctx, redemption)
		}
	}
	if redemption.Quota >= common.MaxQuota {
		common.SysError(common.LogText("invite rebate: skip redemption %d quota %d exceeds rebate range", redemption.Id, redemption.Quota))
		result.RedemptionsSkipped++
		return advanceRedemptionCursor(ctx, redemption)
	}

	sourceID := fmt.Sprintf("%d", redemption.Id)
	var rewards []RebateReward
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var txErr error
		rewards, txErr = RegisterAffiliateRebateTopupTx(tx, redemption.UsedUserId, AffiliateRebateSourceRedemption, sourceID, redemption.Quota)
		if txErr != nil {
			return txErr
		}
		return setRedemptionCursorTx(tx, redemption)
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		common.SysError(common.LogText("invite rebate: skip redemption %d user %d not found", redemption.Id, redemption.UsedUserId))
		result.RedemptionsSkipped++
		return advanceRedemptionCursor(ctx, redemption)
	}
	if err != nil {
		common.SysError(common.LogText("invite rebate: settle redemption %d failed: %v", redemption.Id, err))
		return fmt.Errorf("invite rebate settle redemption %d: %w", redemption.Id, err)
	}
	RecordRebateRewards(rewards)
	result.RedemptionsProcessed++
	result.RewardsCreated += len(rewards)
	return nil
}

func processInviteConsumeLogs(ctx context.Context, result *SettleResult) error {
	logDB, ok := consumeLogDB()
	if !ok {
		common.SysLog(common.LogText("invite rebate consume log scan skipped: log database is unavailable or ClickHouse"))
		return nil
	}
	lastLogID, err := getInviteCursor(model.DB.WithContext(ctx), CursorConsumeLastLogID, 0)
	if err != nil {
		return fmt.Errorf("invite rebate read consume cursor: %w", err)
	}
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("invite rebate consume log scan canceled: %w", err)
		}
		var logs []model.Log
		if err := logDB.WithContext(ctx).Model(&model.Log{}).
			Where("type = ? AND id > ?", model.LogTypeConsume, lastLogID).
			Order("id ASC").
			Limit(consumeLogScanBatchSize).
			Find(&logs).Error; err != nil {
			return fmt.Errorf("invite rebate query consume logs: %w", err)
		}
		if len(logs) == 0 {
			return nil
		}
		for i := range logs {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("invite rebate consume log scan canceled: %w", err)
			}
			consumeLog := &logs[i]
			if err := processInviteConsumeLog(ctx, consumeLog, result); err != nil {
				return err
			}
			lastLogID = int64(consumeLog.Id)
		}
	}
}

func processInviteConsumeLog(ctx context.Context, consumeLog *model.Log, result *SettleResult) error {
	eventID := strings.TrimSpace(consumeLog.RequestId)
	if eventID == "" {
		eventID = fmt.Sprintf("log:%d", consumeLog.Id)
	}
	var rewards []RebateReward
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing []AffiliateRebateConsumeReceipt
		if err := tx.Where("event_id = ?", eventID).Limit(1).Find(&existing).Error; err != nil {
			return err
		}
		if len(existing) > 0 {
			if existing[0].InviteeId != consumeLog.UserId || existing[0].ConsumeQuota != consumeLog.Quota {
				common.SysError(common.LogText("invite rebate: consume event %q already recorded with different payload; skipping log %d", eventID, consumeLog.Id))
			}
			return upsertInviteCursorTx(tx, CursorConsumeLastLogID, int64(consumeLog.Id))
		}
		var txErr error
		rewards, txErr = SettleAffiliateRebateOnConsumeWithEventTx(tx, eventID, consumeLog.UserId, consumeLog.Quota)
		if txErr != nil {
			return txErr
		}
		return upsertInviteCursorTx(tx, CursorConsumeLastLogID, int64(consumeLog.Id))
	})
	if err != nil {
		common.SysError(common.LogText("invite rebate: settle consume log %d failed: %v", consumeLog.Id, err))
		return fmt.Errorf("invite rebate settle consume log %d: %w", consumeLog.Id, err)
	}
	RecordRebateRewards(rewards)
	result.ConsumeLogsProcessed++
	result.RewardsCreated += len(rewards)
	return nil
}

func consumeLogDB() (*gorm.DB, bool) {
	if model.LOG_DB == nil {
		return nil, false
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return nil, false
	}
	if model.LOG_DB.Dialector != nil && model.LOG_DB.Dialector.Name() == "clickhouse" {
		return nil, false
	}
	return model.LOG_DB, true
}

func maxConsumeLogID(ctx context.Context) (int64, error) {
	logDB, ok := consumeLogDB()
	if !ok {
		return 0, nil
	}
	var maxID int64
	if err := logDB.WithContext(ctx).Model(&model.Log{}).Select("COALESCE(MAX(id), 0)").Scan(&maxID).Error; err != nil {
		return 0, err
	}
	return maxID, nil
}

func ensureInviteCursorBaseline(ctx context.Context) (bool, error) {
	db := model.DB.WithContext(ctx)
	var count int64
	if err := db.Model(&InviteCursor{}).Count(&count).Error; err != nil {
		return false, fmt.Errorf("invite rebate count cursors: %w", err)
	}
	if count > 0 {
		return false, nil
	}
	now := common.GetTimestamp()
	maxLogID, err := maxConsumeLogID(ctx)
	if err != nil {
		return false, fmt.Errorf("invite rebate read max log id: %w", err)
	}
	rows := []InviteCursor{
		{Name: CursorTopUpCompleteTime, Value: now, UpdatedAt: now},
		{Name: CursorTopUpLastID, Value: 0, UpdatedAt: now},
		{Name: CursorRedemptionRedeemedTime, Value: now, UpdatedAt: now},
		{Name: CursorRedemptionLastID, Value: 0, UpdatedAt: now},
		{Name: CursorConsumeLastLogID, Value: maxLogID, UpdatedAt: now},
	}
	if err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
	}); err != nil {
		return false, fmt.Errorf("invite rebate save baseline cursors: %w", err)
	}
	return true, nil
}

func getInviteCursor(db *gorm.DB, name string, fallback int64) (int64, error) {
	var cursors []InviteCursor
	if err := db.Where("name = ?", name).Limit(1).Find(&cursors).Error; err != nil {
		return 0, err
	}
	if len(cursors) == 0 {
		return fallback, nil
	}
	return cursors[0].Value, nil
}

func upsertInviteCursorTx(tx *gorm.DB, name string, value int64) error {
	now := common.GetTimestamp()
	cursor := InviteCursor{Name: name, Value: value, UpdatedAt: now}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "name"}},
		DoUpdates: clause.Assignments(map[string]any{"value": value, "updated_at": now}),
	}).Create(&cursor).Error
}

func setTopUpCursorTx(tx *gorm.DB, topUp *model.TopUp) error {
	if err := upsertInviteCursorTx(tx, CursorTopUpCompleteTime, topUp.CompleteTime); err != nil {
		return err
	}
	return upsertInviteCursorTx(tx, CursorTopUpLastID, int64(topUp.Id))
}

func setRedemptionCursorTx(tx *gorm.DB, redemption *model.Redemption) error {
	if err := upsertInviteCursorTx(tx, CursorRedemptionRedeemedTime, redemption.RedeemedTime); err != nil {
		return err
	}
	return upsertInviteCursorTx(tx, CursorRedemptionLastID, int64(redemption.Id))
}

func advanceTopUpCursor(ctx context.Context, topUp *model.TopUp) error {
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return setTopUpCursorTx(tx, topUp)
	})
}

func advanceRedemptionCursor(ctx context.Context, redemption *model.Redemption) error {
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return setRedemptionCursorTx(tx, redemption)
	})
}

func fastForwardTopUpCursor(ctx context.Context) error {
	db := model.DB.WithContext(ctx)
	currentTime, err := getInviteCursor(db, CursorTopUpCompleteTime, 0)
	if err != nil {
		return err
	}
	currentID, err := getInviteCursor(db, CursorTopUpLastID, 0)
	if err != nil {
		return err
	}
	targetTime := common.GetTimestamp()
	var targetID int64
	var latestRows []model.TopUp
	if err := db.Model(&model.TopUp{}).
		Select("id", "complete_time").
		Where("status = ? AND complete_time > 0", common.TopUpStatusSuccess).
		Order("complete_time DESC, id DESC").
		Limit(1).
		Find(&latestRows).Error; err != nil {
		return err
	}
	if len(latestRows) > 0 {
		targetTime, targetID = latestRows[0].CompleteTime, int64(latestRows[0].Id)
	}
	if targetTime < currentTime || (targetTime == currentTime && targetID <= currentID) {
		return nil
	}
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := upsertInviteCursorTx(tx, CursorTopUpCompleteTime, targetTime); err != nil {
			return err
		}
		return upsertInviteCursorTx(tx, CursorTopUpLastID, targetID)
	})
}

func fastForwardRedemptionCursor(ctx context.Context) error {
	db := model.DB.WithContext(ctx)
	currentTime, err := getInviteCursor(db, CursorRedemptionRedeemedTime, 0)
	if err != nil {
		return err
	}
	currentID, err := getInviteCursor(db, CursorRedemptionLastID, 0)
	if err != nil {
		return err
	}
	targetTime := common.GetTimestamp()
	var targetID int64
	var latestRows []model.Redemption
	if err := db.Unscoped().Model(&model.Redemption{}).
		Select("id", "redeemed_time").
		Where("status = ? AND quota > 0 AND redeemed_time > 0", common.RedemptionCodeStatusUsed).
		Order("redeemed_time DESC, id DESC").
		Limit(1).
		Find(&latestRows).Error; err != nil {
		return err
	}
	if len(latestRows) > 0 {
		targetTime, targetID = latestRows[0].RedeemedTime, int64(latestRows[0].Id)
	}
	if targetTime < currentTime || (targetTime == currentTime && targetID <= currentID) {
		return nil
	}
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := upsertInviteCursorTx(tx, CursorRedemptionRedeemedTime, targetTime); err != nil {
			return err
		}
		return upsertInviteCursorTx(tx, CursorRedemptionLastID, targetID)
	})
}

func fastForwardConsumeCursor(ctx context.Context) error {
	maxID, err := maxConsumeLogID(ctx)
	if err != nil {
		return err
	}
	current, err := getInviteCursor(model.DB.WithContext(ctx), CursorConsumeLastLogID, 0)
	if err != nil {
		return err
	}
	if maxID <= current {
		return nil
	}
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return upsertInviteCursorTx(tx, CursorConsumeLastLogID, maxID)
	})
}

func fastForwardRegistrationCursors(ctx context.Context) error {
	if err := fastForwardTopUpCursor(ctx); err != nil {
		return err
	}
	return fastForwardRedemptionCursor(ctx)
}

func fastForwardAllInviteCursors(ctx context.Context) error {
	if err := fastForwardRegistrationCursors(ctx); err != nil {
		return err
	}
	return fastForwardConsumeCursor(ctx)
}
