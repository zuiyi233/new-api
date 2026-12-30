package invite

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type RebateReward struct {
	InviterId   int
	InviteeId   int
	SourceType  string
	SourceId    string
	SourceQuota int
	RewardQuota int
}

// RecordRebateRewards writes the audit log entries after the accounting
// transaction commits, because RecordLog targets the log database (which may
// be separate from the main database).
func RecordRebateRewards(rewards []RebateReward) {
	if len(rewards) == 0 {
		return
	}
	if model.DB == nil || model.LOG_DB == nil {
		common.SysError(common.LogText("invite rebate reward log skipped: database is not initialized"))
		return
	}
	for _, reward := range rewards {
		model.RecordLog(reward.InviterId, model.LogTypeSystem, common.NewMessage(
			"Affiliate rebate {{reward}} from {{sourceType}} {{sourceId}} for invitee {{inviteeId}} (source quota {{sourceQuota}})",
			map[string]any{
				"reward":      logger.FormatQuota(reward.RewardQuota),
				"sourceType":  reward.SourceType,
				"sourceId":    reward.SourceId,
				"inviteeId":   reward.InviteeId,
				"sourceQuota": logger.FormatQuota(reward.SourceQuota),
			},
		))
	}
}

// RegisterAffiliateRebateTopupTx records a rebate-eligible topup or redemption
// inside the caller's transaction. It returns the rewards created by this call;
// the caller must call RecordRebateRewards after the transaction commits.
func RegisterAffiliateRebateTopupTx(tx *gorm.DB, inviteeId int, sourceType string, sourceId string, topupQuota int) ([]RebateReward, error) {
	if tx == nil {
		return nil, errors.New("affiliate rebate transaction is nil")
	}
	if inviteeId <= 0 || topupQuota <= 0 {
		return nil, nil
	}
	sourceType = strings.TrimSpace(sourceType)
	sourceId = strings.TrimSpace(sourceId)
	if sourceType == "" || sourceId == "" {
		return nil, errors.New("affiliate rebate source is empty")
	}

	cfg, enabled, err := normalizeAffiliateRebateSetting(GetAffiliateRebateSetting())
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, nil
	}
	if topupQuota >= common.MaxQuota {
		return nil, fmt.Errorf("affiliate rebate source quota is out of range: %d", topupQuota)
	}
	if cfg.minTopupQuota > 0 && topupQuota < cfg.minTopupQuota {
		return nil, nil
	}

	var invitee model.User
	if err := tx.Select("id", "inviter_id").First(&invitee, "id = ?", inviteeId).Error; err != nil {
		return nil, err
	}
	if invitee.InviterId <= 0 || invitee.InviterId == inviteeId {
		return nil, nil
	}

	var existing int64
	if err := tx.Model(&AffiliateRebatePendingTopup{}).
		Where("source_type = ? AND source_id = ?", sourceType, sourceId).
		Count(&existing).Error; err != nil {
		return nil, err
	}
	if existing > 0 {
		return nil, nil
	}

	rewardQuota, rewardClamp := common.QuotaFromFloatChecked(math.Floor(float64(topupQuota) * cfg.ratio))
	if rewardClamp != nil {
		return nil, fmt.Errorf("affiliate rebate reward quota is out of range: %w", rewardClamp)
	}
	if rewardQuota <= 0 {
		return nil, nil
	}
	requiredConsumeQuota, requiredClamp := common.QuotaFromFloatChecked(math.Ceil(float64(topupQuota) * cfg.requiredConsumeRatio))
	if requiredClamp != nil {
		return nil, fmt.Errorf("affiliate rebate required consume quota is out of range: %w", requiredClamp)
	}
	if cfg.requiredConsumeRatio <= 0 {
		requiredConsumeQuota = 0
	} else if requiredConsumeQuota <= 0 {
		requiredConsumeQuota = topupQuota
	}

	pending := &AffiliateRebatePendingTopup{
		InviterId:               invitee.InviterId,
		InviteeId:               inviteeId,
		SourceType:              sourceType,
		SourceId:                sourceId,
		SourceQuota:             topupQuota,
		RequiredConsumeQuota:    requiredConsumeQuota,
		RewardQuota:             rewardQuota,
		RatioSnapshot:           cfg.ratio,
		RequiredConsumeSnapshot: cfg.requiredConsumeRatio,
		CreatedAt:               common.GetTimestamp(),
	}
	if err := tx.Create(pending).Error; err != nil {
		return nil, err
	}
	if requiredConsumeQuota != 0 {
		return nil, nil
	}

	allowed, err := affiliateRebateAllowedByCapsTx(tx, pending.InviterId, pending.InviteeId, cfg.caps)
	if err != nil {
		return nil, err
	}
	var rewards []RebateReward
	if allowed {
		reward, created, err := createAffiliateRebateLedgerTx(tx, pending)
		if err != nil {
			return nil, err
		}
		if created {
			rewards = append(rewards, reward)
		}
	}
	if err := tx.Model(&AffiliateRebatePendingTopup{}).Where("id = ?", pending.Id).Updates(map[string]any{
		"consumed_quota": 0,
		"settled":        true,
		"settled_at":     common.GetTimestamp(),
	}).Error; err != nil {
		return nil, err
	}
	return rewards, nil
}

func RegisterAffiliateRebateTopup(inviteeId int, sourceType string, sourceId string, topupQuota int) error {
	if model.DB == nil {
		return errors.New("invite rebate database is not initialized")
	}
	var rewards []RebateReward
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var txErr error
		rewards, txErr = RegisterAffiliateRebateTopupTx(tx, inviteeId, sourceType, sourceId, topupQuota)
		return txErr
	})
	if err != nil {
		return err
	}
	RecordRebateRewards(rewards)
	return nil
}

// SettleAffiliateRebateOnConsumeTx advances unsettled pending topups for the
// invitee in FIFO order inside the caller's transaction and returns rewards
// created by this call.
func SettleAffiliateRebateOnConsumeTx(tx *gorm.DB, inviteeId int, consumeQuota int) ([]RebateReward, error) {
	if tx == nil {
		return nil, errors.New("affiliate rebate consume transaction is nil")
	}
	if inviteeId <= 0 || consumeQuota <= 0 {
		return nil, nil
	}
	setting := GetAffiliateRebateSetting()
	if setting == nil || !setting.Enabled {
		return nil, nil
	}
	caps := capsFromSetting(setting)

	query := tx.Model(&AffiliateRebatePendingTopup{}).
		Where("invitee_id = ? AND settled = ?", inviteeId, false).
		Order("id ASC")
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var pendingTopups []AffiliateRebatePendingTopup
	if err := query.Find(&pendingTopups).Error; err != nil {
		return nil, err
	}

	remaining := consumeQuota
	var rewards []RebateReward
	for i := range pendingTopups {
		if remaining <= 0 {
			break
		}
		pending := pendingTopups[i]
		unconsumed := pending.SourceQuota - pending.ConsumedQuota
		if unconsumed <= 0 {
			continue
		}
		applyQuota := min(remaining, unconsumed)
		remaining -= applyQuota
		updatedConsumed := pending.ConsumedQuota + applyQuota
		updates := map[string]any{
			"consumed_quota": updatedConsumed,
		}
		if updatedConsumed >= pending.RequiredConsumeQuota {
			allowed, err := affiliateRebateAllowedByCapsTx(tx, pending.InviterId, pending.InviteeId, caps)
			if err != nil {
				return nil, err
			}
			if allowed {
				reward, created, err := createAffiliateRebateLedgerTx(tx, &pending)
				if err != nil {
					return nil, err
				}
				if created {
					rewards = append(rewards, reward)
				}
			}
			updates["settled"] = true
			updates["settled_at"] = common.GetTimestamp()
		}
		if err := tx.Model(&AffiliateRebatePendingTopup{}).
			Where("id = ?", pending.Id).
			Updates(updates).Error; err != nil {
			return nil, err
		}
	}
	return rewards, nil
}

func SettleAffiliateRebateOnConsume(inviteeId int, consumeQuota int) error {
	if model.DB == nil {
		return errors.New("invite rebate database is not initialized")
	}
	var rewards []RebateReward
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var txErr error
		rewards, txErr = SettleAffiliateRebateOnConsumeTx(tx, inviteeId, consumeQuota)
		return txErr
	})
	if err != nil {
		return err
	}
	RecordRebateRewards(rewards)
	return nil
}

// SettleAffiliateRebateOnConsumeWithEventTx claims the consume event receipt
// and advances pending topups in one transaction. Duplicate events with the
// same payload are skipped; a conflicting payload is rejected.
func SettleAffiliateRebateOnConsumeWithEventTx(tx *gorm.DB, eventId string, inviteeId int, consumeQuota int) ([]RebateReward, error) {
	if tx == nil {
		return nil, errors.New("affiliate rebate consume transaction is nil")
	}
	if inviteeId <= 0 || consumeQuota < 0 {
		return nil, nil
	}
	eventId = strings.TrimSpace(eventId)
	if eventId == "" {
		return nil, nil
	}
	if len(eventId) > 191 {
		return nil, errors.New("affiliate rebate consume event is too long")
	}
	setting := GetAffiliateRebateSetting()
	affiliateEnabled := setting != nil && setting.Enabled

	receipt := &AffiliateRebateConsumeReceipt{
		EventId:      eventId,
		InviteeId:    inviteeId,
		ConsumeQuota: consumeQuota,
		CreatedAt:    common.GetTimestamp(),
	}
	result := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "event_id"}},
		DoNothing: true,
	}).Create(receipt)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		var existing AffiliateRebateConsumeReceipt
		if err := tx.Where("event_id = ?", eventId).First(&existing).Error; err != nil {
			return nil, err
		}
		if existing.InviteeId != inviteeId || existing.ConsumeQuota != consumeQuota {
			return nil, fmt.Errorf("affiliate rebate consume event %q conflicts with existing payload", eventId)
		}
		return nil, nil
	}
	if !affiliateEnabled || consumeQuota == 0 {
		return nil, nil
	}
	return SettleAffiliateRebateOnConsumeTx(tx, inviteeId, consumeQuota)
}

func SettleAffiliateRebateOnConsumeWithEvent(eventId string, inviteeId int, consumeQuota int) error {
	if inviteeId <= 0 || consumeQuota <= 0 {
		return nil
	}
	setting := GetAffiliateRebateSetting()
	if setting == nil || !setting.Enabled {
		return nil
	}
	if model.DB == nil {
		return errors.New("invite rebate database is not initialized")
	}
	eventId = strings.TrimSpace(eventId)
	if eventId == "" {
		common.SysLog(common.LogText("affiliate rebate skipped: consume event id is empty (invitee=%d, quota=%d)", inviteeId, consumeQuota))
		return nil
	}
	if len(eventId) > 191 {
		return errors.New("affiliate rebate consume event is too long")
	}
	var rewards []RebateReward
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var txErr error
		rewards, txErr = SettleAffiliateRebateOnConsumeWithEventTx(tx, eventId, inviteeId, consumeQuota)
		return txErr
	})
	if err != nil {
		return err
	}
	RecordRebateRewards(rewards)
	return nil
}

func affiliateRebateAllowedByCapsTx(tx *gorm.DB, inviterId int, inviteeId int, caps rebateCaps) (bool, error) {
	if caps.maxRewardCountPerInvitee > 0 {
		var inviteeRewardCount int64
		if err := tx.Model(&AffiliateRebateLedger{}).
			Where("invitee_id = ?", inviteeId).
			Count(&inviteeRewardCount).Error; err != nil {
			return false, err
		}
		if inviteeRewardCount >= int64(caps.maxRewardCountPerInvitee) {
			return false, nil
		}
	}
	if caps.maxRewardedInviteesPerInviter > 0 {
		var rewardedInvitees int64
		if err := tx.Model(&AffiliateRebateLedger{}).
			Where("inviter_id = ?", inviterId).
			Distinct("invitee_id").
			Count(&rewardedInvitees).Error; err != nil {
			return false, err
		}
		if rewardedInvitees >= int64(caps.maxRewardedInviteesPerInviter) {
			var currentInviteeRewards int64
			if err := tx.Model(&AffiliateRebateLedger{}).
				Where("inviter_id = ? AND invitee_id = ?", inviterId, inviteeId).
				Count(&currentInviteeRewards).Error; err != nil {
				return false, err
			}
			if currentInviteeRewards == 0 {
				return false, nil
			}
		}
	}
	return true, nil
}

func createAffiliateRebateLedgerTx(tx *gorm.DB, pending *AffiliateRebatePendingTopup) (RebateReward, bool, error) {
	var existing int64
	if err := tx.Model(&AffiliateRebateLedger{}).
		Where("source_type = ? AND source_id = ?", pending.SourceType, pending.SourceId).
		Count(&existing).Error; err != nil {
		return RebateReward{}, false, err
	}
	if existing > 0 {
		return RebateReward{}, false, nil
	}
	ledger := &AffiliateRebateLedger{
		InviterId:     pending.InviterId,
		InviteeId:     pending.InviteeId,
		SourceType:    pending.SourceType,
		SourceId:      pending.SourceId,
		SourceQuota:   pending.SourceQuota,
		RewardQuota:   pending.RewardQuota,
		RatioSnapshot: pending.RatioSnapshot,
		CreatedAt:     common.GetTimestamp(),
	}
	if err := tx.Create(ledger).Error; err != nil {
		return RebateReward{}, false, err
	}
	maxBeforeReward := common.MaxQuota - pending.RewardQuota
	result := tx.Model(&model.User{}).
		Where("id = ? AND aff_quota <= ? AND aff_history <= ?", pending.InviterId, maxBeforeReward, maxBeforeReward).
		Updates(map[string]any{
			"aff_quota":   gorm.Expr("aff_quota + ?", pending.RewardQuota),
			"aff_history": gorm.Expr("aff_history + ?", pending.RewardQuota),
		})
	if result.Error != nil {
		return RebateReward{}, false, result.Error
	}
	if result.RowsAffected == 0 {
		return RebateReward{}, false, errors.New("affiliate rebate reward exceeds quota range or inviter does not exist")
	}
	return RebateReward{
		InviterId:   pending.InviterId,
		InviteeId:   pending.InviteeId,
		SourceType:  pending.SourceType,
		SourceId:    pending.SourceId,
		SourceQuota: pending.SourceQuota,
		RewardQuota: pending.RewardQuota,
	}, true, nil
}

// topUpCreditedQuota mirrors model.TopUp.creditedQuota (unexported in the
// upstream model package) so the polling task credits the same quota that the
// topup fulfillment path credited.
func topUpCreditedQuota(topUp *model.TopUp) (int, error) {
	if topUp == nil {
		return 0, model.ErrInvalidTopUpQuota
	}
	if topUp.CreditQuota != nil {
		if *topUp.CreditQuota <= 0 || *topUp.CreditQuota > common.MaxWalletQuota {
			return 0, model.ErrInvalidTopUpQuota
		}
		return *topUp.CreditQuota, nil
	}
	provider := topUp.PaymentProvider
	if provider == "" && strings.HasPrefix(topUp.TradeNo, "ref_") {
		if topUp.PaymentMethod != model.PaymentMethodCreem && topUp.PaymentMethod != model.PaymentMethodStripe {
			return 0, model.ErrInvalidTopUpQuota
		}
		provider = topUp.PaymentMethod
	}

	quotaPerUnit := common.QuotaPerUnit
	quotaPerUnitValid := quotaPerUnit > 0 && !math.IsInf(quotaPerUnit, 0)
	var amount decimal.Decimal
	switch provider {
	case model.PaymentProviderCreem:
		if topUp.Amount <= 0 {
			return 0, model.ErrInvalidTopUpQuota
		}
		amount = decimal.NewFromInt(topUp.Amount)
	case model.PaymentProviderStripe:
		if !quotaPerUnitValid || !(topUp.Money > 0) || math.IsInf(topUp.Money, 0) {
			return 0, model.ErrInvalidTopUpQuota
		}
		amount = decimal.NewFromFloat(topUp.Money).Mul(decimal.NewFromFloat(quotaPerUnit))
	default:
		if !quotaPerUnitValid || topUp.Amount <= 0 {
			return 0, model.ErrInvalidTopUpQuota
		}
		amount = decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromFloat(quotaPerUnit))
	}
	quota, err := common.WalletQuotaFromDecimalStrict(amount)
	if err != nil || quota <= 0 {
		return 0, model.ErrInvalidTopUpQuota
	}
	return quota, nil
}
