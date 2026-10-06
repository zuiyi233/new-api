package model

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	AffiliateRebateSourceRedemption    = "redemption"
	AffiliateRebateSourceTopUp         = "topup"
	AffiliateRebateSourceAdminAddQuota = "admin_add_quota"
)

type AffiliateRebateLedger struct {
	Id            int     `json:"id"`
	InviterId     int     `json:"inviter_id" gorm:"index"`
	InviteeId     int     `json:"invitee_id" gorm:"index"`
	SourceType    string  `json:"source_type" gorm:"type:varchar(32);uniqueIndex:idx_affiliate_rebate_source"`
	SourceId      string  `json:"source_id" gorm:"type:varchar(128);uniqueIndex:idx_affiliate_rebate_source"`
	SourceQuota   int     `json:"source_quota"`
	RewardQuota   int     `json:"reward_quota"`
	RatioSnapshot float64 `json:"ratio_snapshot"`
	CreatedAt     int64   `json:"created_at" gorm:"autoCreateTime;column:created_at"`
}

type AffiliateRebatePendingTopup struct {
	Id                      int     `json:"id"`
	InviterId               int     `json:"inviter_id" gorm:"index"`
	InviteeId               int     `json:"invitee_id" gorm:"index"`
	SourceType              string  `json:"source_type" gorm:"type:varchar(32);uniqueIndex:idx_affiliate_rebate_pending_source"`
	SourceId                string  `json:"source_id" gorm:"type:varchar(128);uniqueIndex:idx_affiliate_rebate_pending_source"`
	SourceQuota             int     `json:"source_quota"`
	ConsumedQuota           int     `json:"consumed_quota" gorm:"default:0"`
	RequiredConsumeQuota    int     `json:"required_consume_quota"`
	RewardQuota             int     `json:"reward_quota"`
	RatioSnapshot           float64 `json:"ratio_snapshot"`
	RequiredConsumeSnapshot float64 `json:"required_consume_snapshot"`
	Settled                 bool    `json:"settled" gorm:"index;default:false"`
	CreatedAt               int64   `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	SettledAt               int64   `json:"settled_at" gorm:"default:0"`
}

// AffiliateRebateConsumeReceipt records the durable idempotency boundary for
// wallet consumption. The event is created in the same transaction as the
// wallet quota delta and the affiliate settlement, so a retry can safely
// distinguish an already-applied consume from a failed one.
type AffiliateRebateConsumeReceipt struct {
	Id           int    `json:"id"`
	EventId      string `json:"event_id" gorm:"type:varchar(191);uniqueIndex"`
	InviteeId    int    `json:"invitee_id" gorm:"index"`
	ConsumeQuota int    `json:"consume_quota"`
	CreatedAt    int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
}

func SettleAffiliateRebateTx(tx *gorm.DB, inviteeId int, sourceType string, sourceId string, topupQuota int) error {
	return RegisterAffiliateRebateTopupTx(tx, inviteeId, sourceType, sourceId, topupQuota)
}

func RegisterAffiliateRebateTopupTx(tx *gorm.DB, inviteeId int, sourceType string, sourceId string, topupQuota int) error {
	if tx == nil {
		return errors.New("affiliate rebate transaction is nil")
	}
	if inviteeId <= 0 || topupQuota <= 0 {
		return nil
	}
	sourceType = strings.TrimSpace(sourceType)
	sourceId = strings.TrimSpace(sourceId)
	if sourceType == "" || sourceId == "" {
		return errors.New("affiliate rebate source is empty")
	}

	setting := operation_setting.GetAffiliateRebateSetting()
	if !setting.Enabled || setting.Ratio <= 0 || math.IsNaN(setting.Ratio) || math.IsInf(setting.Ratio, 0) {
		return nil
	}
	if topupQuota >= common.MaxQuota {
		return fmt.Errorf("affiliate rebate source quota is out of range: %d", topupQuota)
	}
	if setting.MinTopupQuota > 0 && topupQuota < setting.MinTopupQuota {
		return nil
	}
	requiredConsumeRatio := setting.RequiredConsumeRatio
	if math.IsNaN(requiredConsumeRatio) || math.IsInf(requiredConsumeRatio, 0) {
		return errors.New("affiliate rebate consume ratio is invalid")
	}
	if requiredConsumeRatio <= 0 {
		requiredConsumeRatio = 0
	}
	if requiredConsumeRatio > 1 {
		requiredConsumeRatio = 1
	}

	var invitee User
	if err := tx.Select("id", "inviter_id").First(&invitee, "id = ?", inviteeId).Error; err != nil {
		return err
	}
	if invitee.InviterId <= 0 || invitee.InviterId == inviteeId {
		return nil
	}

	var existing int64
	if err := tx.Model(&AffiliateRebatePendingTopup{}).
		Where("source_type = ? AND source_id = ?", sourceType, sourceId).
		Count(&existing).Error; err != nil {
		return err
	}
	if existing > 0 {
		return nil
	}

	rewardQuota, rewardClamp := common.QuotaFromFloatChecked(math.Floor(float64(topupQuota) * setting.Ratio))
	if rewardClamp != nil {
		return fmt.Errorf("affiliate rebate reward quota is out of range: %w", rewardClamp)
	}
	if rewardQuota <= 0 {
		return nil
	}
	requiredConsumeQuota, requiredClamp := common.QuotaFromFloatChecked(math.Ceil(float64(topupQuota) * requiredConsumeRatio))
	if requiredClamp != nil {
		return fmt.Errorf("affiliate rebate required consume quota is out of range: %w", requiredClamp)
	}
	if requiredConsumeRatio <= 0 {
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
		RatioSnapshot:           setting.Ratio,
		RequiredConsumeSnapshot: requiredConsumeRatio,
		CreatedAt:               common.GetTimestamp(),
	}
	if err := tx.Create(pending).Error; err != nil {
		return err
	}
	if requiredConsumeQuota == 0 {
		allowed, err := affiliateRebateAllowedByCapsTx(tx, pending.InviterId, pending.InviteeId, setting)
		if err != nil {
			return err
		}
		if allowed {
			if err := createAffiliateRebateLedgerTx(tx, pending); err != nil {
				return err
			}
		}
		return tx.Model(&AffiliateRebatePendingTopup{}).Where("id = ?", pending.Id).Updates(map[string]interface{}{
			"consumed_quota": 0,
			"settled":        true,
			"settled_at":     common.GetTimestamp(),
		}).Error
	}
	return nil
}

func SettleAffiliateRebateOnConsume(inviteeId int, consumeQuota int) error {
	if inviteeId <= 0 || consumeQuota <= 0 {
		return nil
	}
	if !operation_setting.GetAffiliateRebateSetting().Enabled {
		return nil
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		return SettleAffiliateRebateOnConsumeTx(tx, inviteeId, consumeQuota)
	})
}

// SettleAffiliateRebateOnConsumeWithEvent is the durable, idempotent consume
// entrypoint. The event ID must be stable across retries and must not be
// reused for a different invitee or quota amount.
func SettleAffiliateRebateOnConsumeWithEvent(eventId string, inviteeId int, consumeQuota int) error {
	if inviteeId <= 0 || consumeQuota <= 0 {
		return nil
	}
	if !operation_setting.GetAffiliateRebateSetting().Enabled {
		return nil
	}
	eventId = strings.TrimSpace(eventId)
	// LOCAL-ADAPT: 空 eventId 表示调用方无幂等事件上下文(上游简化结算路径/
	// Playground),此时跳过 rebate 并记日志——不阻断主结算(消费扣费与 rebate
	// 结算是两件事);有 eventId 时的重复/异常仍 fail explicit。
	if eventId == "" {
		common.SysLog(fmt.Sprintf("affiliate rebate skipped: consume event id is empty (invitee=%d, quota=%d)", inviteeId, consumeQuota))
		return nil
	}
	if len(eventId) > 191 {
		return errors.New("affiliate rebate consume event is too long")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		return SettleAffiliateRebateOnConsumeWithEventTx(tx, eventId, inviteeId, consumeQuota)
	})
}

// SettleAffiliateRebateOnConsumeWithEventTx is the transaction-aware form
// used when wallet settlement and affiliate bookkeeping must commit together.
func SettleAffiliateRebateOnConsumeWithEventTx(tx *gorm.DB, eventId string, inviteeId int, consumeQuota int) error {
	shouldSettle, alreadyApplied, err := prepareAffiliateRebateConsumeReceiptTx(tx, eventId, inviteeId, consumeQuota)
	if err != nil || !shouldSettle || alreadyApplied {
		return err
	}
	return SettleAffiliateRebateOnConsumeTx(tx, inviteeId, consumeQuota)
}

// prepareAffiliateRebateConsumeReceiptTx claims the event before any wallet
// delta is applied. The receipt is recorded even when affiliate rebates are
// disabled or actualQuota is zero: the same event still needs to protect the
// wallet delta from being applied twice after a retry or configuration change.
// The bool pair means (affiliate enabled, event already applied).
func prepareAffiliateRebateConsumeReceiptTx(tx *gorm.DB, eventId string, inviteeId int, consumeQuota int) (bool, bool, error) {
	if tx == nil {
		return false, false, errors.New("affiliate rebate consume transaction is nil")
	}
	if inviteeId <= 0 || consumeQuota < 0 {
		return false, false, nil
	}
	eventId = strings.TrimSpace(eventId)
	// LOCAL-ADAPT: 同 SettleAffiliateRebateOnConsumeWithEvent——无事件上下文则跳过。
	if eventId == "" {
		return false, false, nil
	}
	if len(eventId) > 191 {
		return false, false, errors.New("affiliate rebate consume event is too long")
	}
	affiliateEnabled := operation_setting.GetAffiliateRebateSetting().Enabled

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
		return false, false, result.Error
	}
	if result.RowsAffected == 0 {
		var existing AffiliateRebateConsumeReceipt
		if err := tx.Where("event_id = ?", eventId).First(&existing).Error; err != nil {
			return false, false, err
		}
		if existing.InviteeId != inviteeId || existing.ConsumeQuota != consumeQuota {
			return false, false, fmt.Errorf("affiliate rebate consume event %q conflicts with existing payload", eventId)
		}
		return affiliateEnabled, true, nil
	}
	return affiliateEnabled, false, nil
}

// SettleWalletQuotaAndAffiliate atomically applies a wallet delta and records
// the affiliate consume event. Cache updates happen only after the DB
// transaction commits, so a failed affiliate write cannot leave a charged
// wallet without a compensatable consume event.
func SettleWalletQuotaAndAffiliate(userId int, delta int, actualQuota int, eventId string) error {
	if userId <= 0 {
		return errors.New("invalid wallet user id")
	}
	if actualQuota < 0 || actualQuota > common.MaxQuota {
		return errors.New("actual quota is outside billing bounds")
	}
	// Settlement delta is the difference between two non-negative int32 quota
	// values, so [-MaxQuota, MaxQuota] is the complete valid range. Keeping
	// MinInt out also makes the later absolute-value/cache conversion safe.
	if delta < -common.MaxQuota || delta > common.MaxQuota {
		return errors.New("wallet settlement delta is outside billing bounds")
	}
	applied := false
	if err := DB.Transaction(func(tx *gorm.DB) error {
		affiliateEnabled, alreadyApplied, err := prepareAffiliateRebateConsumeReceiptTx(tx, eventId, userId, actualQuota)
		if err != nil {
			return err
		}
		if alreadyApplied {
			return nil
		}
		if delta > 0 {
			result := tx.Model(&User{}).
				Where("id = ? AND quota >= ?", userId, delta).
				Update("quota", gorm.Expr("quota - ?", delta))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return errors.New("用户额度不足")
			}
			applied = true
		} else if delta < 0 {
			result := tx.Model(&User{}).
				Where("id = ? AND quota <= ?", userId, common.MaxQuota+delta).
				Update("quota", gorm.Expr("quota + ?", -delta))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return errors.New("用户不存在或额度超出范围")
			}
			applied = true
		}
		if affiliateEnabled {
			return SettleAffiliateRebateOnConsumeTx(tx, userId, actualQuota)
		}
		return nil
	}); err != nil {
		return err
	}

	// wallet delta 已 commit：不做 cache delta（无 CAS 基准的增量会把过期值发布进活跃
	// hash）。失效重建——缓存冷掉后由下一次读取从 DB 完整水合。
	if !applied {
		return nil
	}
	InvalidateUserQuotaCacheBestEffort(userId)
	return nil
}

func SettleAffiliateRebateOnConsumeTx(tx *gorm.DB, inviteeId int, consumeQuota int) error {
	if tx == nil {
		return errors.New("affiliate rebate consume transaction is nil")
	}
	if inviteeId <= 0 || consumeQuota <= 0 {
		return nil
	}
	setting := operation_setting.GetAffiliateRebateSetting()
	if !setting.Enabled {
		return nil
	}
	var pendingTopups []AffiliateRebatePendingTopup
	if err := lockForUpdate(tx).
		Where("invitee_id = ? AND settled = ?", inviteeId, false).
		Order("id ASC").
		Find(&pendingTopups).Error; err != nil {
		return err
	}
	remaining := consumeQuota
	for i := range pendingTopups {
		if remaining <= 0 {
			break
		}
		pending := pendingTopups[i]
		unconsumed := pending.SourceQuota - pending.ConsumedQuota
		if unconsumed <= 0 {
			continue
		}
		applyQuota := remaining
		if applyQuota > unconsumed {
			applyQuota = unconsumed
		}
		remaining -= applyQuota
		updatedConsumed := pending.ConsumedQuota + applyQuota
		updates := map[string]interface{}{
			"consumed_quota": updatedConsumed,
		}
		shouldSettle := updatedConsumed >= pending.RequiredConsumeQuota
		if shouldSettle {
			allowed, err := affiliateRebateAllowedByCapsTx(tx, pending.InviterId, pending.InviteeId, setting)
			if err != nil {
				return err
			}
			if allowed {
				if err := createAffiliateRebateLedgerTx(tx, &pending); err != nil {
					return err
				}
			}
			updates["settled"] = true
			updates["settled_at"] = common.GetTimestamp()
		}
		if err := tx.Model(&AffiliateRebatePendingTopup{}).
			Where("id = ?", pending.Id).
			Updates(updates).Error; err != nil {
			return err
		}
	}
	return nil
}

func affiliateRebateAllowedByCapsTx(tx *gorm.DB, inviterId int, inviteeId int, setting *operation_setting.AffiliateRebateSetting) (bool, error) {
	if setting.MaxRewardCountPerInvitee > 0 {
		var inviteeRewardCount int64
		if err := tx.Model(&AffiliateRebateLedger{}).
			Where("invitee_id = ?", inviteeId).
			Count(&inviteeRewardCount).Error; err != nil {
			return false, err
		}
		if inviteeRewardCount >= int64(setting.MaxRewardCountPerInvitee) {
			return false, nil
		}
	}

	if setting.MaxRewardedInviteesPerInviter > 0 {
		var rewardedInvitees int64
		if err := tx.Model(&AffiliateRebateLedger{}).
			Where("inviter_id = ?", inviterId).
			Distinct("invitee_id").
			Count(&rewardedInvitees).Error; err != nil {
			return false, err
		}
		if rewardedInvitees >= int64(setting.MaxRewardedInviteesPerInviter) {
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

func createAffiliateRebateLedgerTx(tx *gorm.DB, pending *AffiliateRebatePendingTopup) error {
	var existing int64
	if err := tx.Model(&AffiliateRebateLedger{}).
		Where("source_type = ? AND source_id = ?", pending.SourceType, pending.SourceId).
		Count(&existing).Error; err != nil {
		return err
	}
	if existing > 0 {
		return nil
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
		return err
	}
	// aff_quota/aff_history 增加已有边界保护（保持不动）：WHERE aff_quota<=MaxQuota-
	// RewardQuota AND aff_history<=MaxQuota-RewardQuota 条件更新 + RowsAffected 检查，
	// 失败由调用方回滚整个事务（防 int32 列溢出）。
	result := tx.Model(&User{}).
		Where("id = ?", pending.InviterId).
		Where("aff_quota <= ? AND aff_history <= ?", common.MaxQuota-pending.RewardQuota, common.MaxQuota-pending.RewardQuota).
		Updates(map[string]interface{}{
			"aff_quota":   gorm.Expr("aff_quota + ?", pending.RewardQuota),
			"aff_history": gorm.Expr("aff_history + ?", pending.RewardQuota),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errors.New("affiliate rebate reward exceeds quota range or inviter does not exist")
	}
	RecordLog(pending.InviterId, LogTypeSystem, fmt.Sprintf(
		"邀请用户充值返利 %s，来源 %s:%s，被邀请用户ID %d，充值额度 %s",
		logger.LogQuota(pending.RewardQuota), pending.SourceType, pending.SourceId, pending.InviteeId, logger.LogQuota(pending.SourceQuota),
	))
	return nil
}
