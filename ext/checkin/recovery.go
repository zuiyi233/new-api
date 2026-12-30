package checkin

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

const legacyQuotaReceiptTable = "wallet_quota_adjustment_receipts"

type legacyQuotaReceiptRow struct {
	UserID int    `gorm:"column:user_id"`
	Delta  int    `gorm:"column:delta"`
	Status string `gorm:"column:status"`
}

func reconcilePendingForUser(userId int) error {
	rows, err := listPendingCheckinExtRows(model.DB, userId, 0)
	if err != nil {
		return err
	}
	for i := range rows {
		if err := reconcileCheckinExtRow(rows[i].CheckinId); err != nil {
			return err
		}
	}
	return nil
}

func listPendingCheckinExtRows(db *gorm.DB, userId int, limit int) ([]CheckinExt, error) {
	if db == nil {
		return nil, errors.New("database is not initialized")
	}
	query := db.Where("recovery_state IN ? OR compensation_pending = ? OR cleanup_pending = ?",
		[]string{CheckinRecoveryPending, CheckinRecoveryCredited, CheckinRecoveryCompensated}, true, true)
	if userId > 0 {
		query = query.Where("user_id = ?", userId)
	}
	if limit > 0 {
		query = query.Limit(limit)
	}
	var rows []CheckinExt
	err := query.Order("checkin_id ASC").Find(&rows).Error
	return rows, err
}

func reconcileCheckinExtRow(checkinId int) error {
	if model.DB == nil {
		return errors.New("database is not initialized")
	}
	var ext CheckinExt
	if err := model.DB.Where("checkin_id = ?", checkinId).First(&ext).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	var checkin *model.Checkin
	var row model.Checkin
	if err := model.DB.Where("id = ?", ext.CheckinId).First(&row).Error; err == nil {
		checkin = &row
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	credited, err := resolveCheckinCredited(ext)
	if err != nil {
		return err
	}
	if credited && ext.RecoveryState != CheckinRecoveryCompensated {
		amount, err := resolveCheckinCompensationAmount(&ext, checkin)
		if err != nil {
			return err
		}
		if err := compensateCheckinQuota(&ext, amount); err != nil {
			return err
		}
	}
	return cleanupCheckinRecoveryChildren(ext, checkin)
}

func resolveCheckinCredited(ext CheckinExt) (bool, error) {
	switch ext.RecoveryState {
	case "":
		return ext.CompensationPending, nil
	case CheckinRecoveryCredited, CheckinRecoveryCompensated:
		return true, nil
	case CheckinRecoveryPending:
		if legacyQuotaReceiptExists(model.DB) {
			return checkinCreditReceiptApplied(ext)
		}
		return ext.CompensationPending, nil
	default:
		return false, fmt.Errorf("checkin recovery state is invalid: %q", ext.RecoveryState)
	}
}

func legacyQuotaReceiptExists(db *gorm.DB) bool {
	return db != nil && db.Migrator().HasTable(legacyQuotaReceiptTable)
}

func lookupLegacyQuotaReceipt(db *gorm.DB, requestID string) (legacyQuotaReceiptRow, bool, error) {
	if !legacyQuotaReceiptExists(db) {
		return legacyQuotaReceiptRow{}, false, nil
	}
	var receipt legacyQuotaReceiptRow
	err := db.Table(legacyQuotaReceiptTable).
		Select("user_id, delta, status").
		Where("request_id = ?", requestID).
		Take(&receipt).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return legacyQuotaReceiptRow{}, false, nil
	}
	if err != nil {
		return legacyQuotaReceiptRow{}, false, err
	}
	return receipt, true, nil
}

func checkinCreditReceiptApplied(ext CheckinExt) (bool, error) {
	receipt, found, err := lookupLegacyQuotaReceipt(model.DB, fmt.Sprintf("checkin-credit:%d", ext.CheckinId))
	if err != nil || !found {
		return false, err
	}
	if receipt.UserID != ext.UserId {
		return false, errors.New("checkin credit receipt user mismatch")
	}
	if receipt.Status != "applied" {
		return false, errors.New("checkin credit receipt is not applied")
	}
	if receipt.Delta <= 0 {
		return false, errors.New("checkin credit receipt delta is invalid")
	}
	if ext.CompensationAmount > 0 && receipt.Delta != ext.CompensationAmount {
		return false, errors.New("checkin credit receipt amount mismatches persisted compensation amount")
	}
	return true, nil
}

func resolveCheckinCompensationAmount(ext *CheckinExt, checkin *model.Checkin) (int, error) {
	if ext == nil {
		return 0, errors.New("checkin extension is nil")
	}
	if ext.CompensationAmount < 0 {
		return 0, errors.New("checkin compensation amount is negative")
	}
	if ext.CompensationAmount > 0 {
		if ext.CompensationAmount > common.MaxQuota {
			return 0, errors.New("checkin compensation amount exceeds max quota")
		}
		return ext.CompensationAmount, nil
	}
	receipt, found, err := lookupLegacyQuotaReceipt(model.DB, fmt.Sprintf("checkin-compensate:%d", ext.CheckinId))
	if err != nil {
		return 0, err
	}
	if found {
		if receipt.UserID != ext.UserId {
			return 0, errors.New("checkin compensation receipt user mismatch")
		}
		if receipt.Status != "applied" {
			return 0, errors.New("checkin compensation receipt is not applied")
		}
		if receipt.Delta >= 0 || receipt.Delta < -common.MaxQuota {
			return 0, errors.New("checkin compensation receipt delta is invalid")
		}
		amount := -receipt.Delta
		if err := persistCheckinCompensationAmount(ext, amount); err != nil {
			return 0, err
		}
		return amount, nil
	}
	if checkin == nil {
		return 0, errors.New("checkin record not found for compensation amount")
	}
	if checkin.QuotaAwarded < 0 {
		return 0, errors.New("checkin awarded quota is negative")
	}
	var milestoneQuota int64
	if err := model.DB.Model(&CheckinMilestoneRewardRecord{}).
		Where("user_id = ? AND period_end_date = ?", ext.UserId, ext.CheckinDate).
		Select("COALESCE(SUM(reward_quota), 0)").Scan(&milestoneQuota).Error; err != nil {
		return 0, err
	}
	if milestoneQuota < 0 || milestoneQuota > int64(common.MaxQuota)-int64(checkin.QuotaAwarded) {
		return 0, errors.New("checkin milestone compensation amount exceeds max quota")
	}
	amount := checkin.QuotaAwarded + int(milestoneQuota)
	if amount <= 0 {
		return 0, errors.New("checkin compensation amount is not positive")
	}
	if err := persistCheckinCompensationAmount(ext, amount); err != nil {
		return 0, err
	}
	return amount, nil
}

func persistCheckinCompensationAmount(ext *CheckinExt, amount int) error {
	if ext == nil || ext.CheckinId <= 0 {
		return errors.New("checkin id is invalid")
	}
	if amount <= 0 || amount > common.MaxQuota {
		return errors.New("checkin compensation amount is outside billing bounds")
	}
	result := model.DB.Model(&CheckinExt{}).
		Where("checkin_id = ? AND compensation_amount = ?", ext.CheckinId, 0).
		Update("compensation_amount", amount)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		ext.CompensationAmount = amount
		return nil
	}
	var existing CheckinExt
	if err := model.DB.Where("checkin_id = ?", ext.CheckinId).First(&existing).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("checkin record not found for compensation amount")
		}
		return err
	}
	if existing.CompensationAmount == amount {
		ext.CompensationAmount = amount
		return nil
	}
	if existing.CompensationAmount != 0 {
		return errors.New("checkin compensation amount conflicts with persisted value")
	}
	return errors.New("checkin compensation amount persist did not affect a row")
}

func compensateCheckinQuota(ext *CheckinExt, amount int) error {
	if ext == nil {
		return errors.New("checkin extension is nil")
	}
	if amount <= 0 {
		return nil
	}
	if amount > common.MaxQuota {
		return errors.New("checkin compensation amount exceeds max quota")
	}
	receipt, found, err := lookupLegacyQuotaReceipt(model.DB, fmt.Sprintf("checkin-compensate:%d", ext.CheckinId))
	if err != nil {
		return err
	}
	if found {
		if receipt.UserID != ext.UserId || receipt.Status != "applied" || receipt.Delta != -amount {
			return errors.New("checkin compensation receipt conflicts with recovery payload")
		}
		return markCheckinCompensated(ext.CheckinId)
	}
	err = model.DB.Transaction(func(tx *gorm.DB) error {
		var current CheckinExt
		if err := lockForUpdateTx(tx.Where("checkin_id = ?", ext.CheckinId)).First(&current).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("checkin extension row not found during compensation")
			}
			return err
		}
		if current.RecoveryState == CheckinRecoveryCompensated {
			return nil
		}
		allowed := current.RecoveryState == CheckinRecoveryCredited ||
			current.RecoveryState == CheckinRecoveryPending ||
			(current.RecoveryState == "" && current.CompensationPending)
		if !allowed {
			return fmt.Errorf("checkin recovery state changed before compensation: %q", current.RecoveryState)
		}
		result := tx.Model(&CheckinExt{}).
			Where("checkin_id = ?", ext.CheckinId).
			Updates(map[string]any{
				"recovery_state":       CheckinRecoveryCompensated,
				"compensation_pending": false,
				"updated_at":           checkinNow().Unix(),
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("checkin compensation state transition failed")
		}
		result = tx.Model(&model.User{}).
			Where("id = ? AND quota >= ?", ext.UserId, amount).
			Update("quota", gorm.Expr("quota - ?", amount))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("checkin compensation failed: insufficient balance or user not found")
		}
		return nil
	})
	if err != nil {
		return errors.New("checkin compensation retry failed, please try again later")
	}
	ext.RecoveryState = CheckinRecoveryCompensated
	ext.CompensationPending = false
	invalidateUserQuotaCacheBestEffort(ext.UserId)
	return nil
}

func markCheckinCompensated(checkinId int) error {
	return model.DB.Model(&CheckinExt{}).
		Where("checkin_id = ? AND recovery_state <> ?", checkinId, CheckinRecoveryCompensated).
		Updates(map[string]any{
			"recovery_state":       CheckinRecoveryCompensated,
			"compensation_pending": false,
			"updated_at":           checkinNow().Unix(),
		}).Error
}

func parseCheckinMakeupLedgerIDs(encoded string) ([]int64, bool) {
	if strings.TrimSpace(encoded) == "" {
		return nil, false
	}
	var ids []int64
	if err := common.UnmarshalJsonStr(encoded, &ids); err != nil || len(ids) == 0 {
		return nil, false
	}
	for _, id := range ids {
		if id <= 0 {
			return nil, false
		}
	}
	return ids, true
}

func validateCheckinMilestoneOwnership(db *gorm.DB, milestoneID, userId int) error {
	if milestoneID <= 0 {
		return nil
	}
	var record CheckinMilestoneRewardRecord
	if err := db.First(&record, milestoneID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return fmt.Errorf("checkin milestone rollback lookup failed: id=%d: %w", milestoneID, err)
	}
	if record.UserId != userId {
		return fmt.Errorf("checkin milestone rollback ownership mismatch: id=%d belongs to user %d, expected user %d",
			milestoneID, record.UserId, userId)
	}
	return nil
}

func rollbackCheckinMilestoneRewardByID(db *gorm.DB, milestoneID, userId int) error {
	if milestoneID <= 0 {
		return nil
	}
	if err := validateCheckinMilestoneOwnership(db, milestoneID, userId); err != nil {
		return err
	}
	if err := db.Where("id = ? AND user_id = ?", milestoneID, userId).
		Delete(&CheckinMilestoneRewardRecord{}).Error; err != nil {
		return fmt.Errorf("checkin milestone rollback failed: id=%d: %w", milestoneID, err)
	}
	return nil
}

func rollbackCheckinMilestoneRewardAt(db *gorm.DB, userId int, createdAt int64, periodEndDate string) error {
	if periodEndDate == "" {
		return errors.New("checkin milestone rollback period end date is empty")
	}
	var candidates []CheckinMilestoneRewardRecord
	if err := db.Where("user_id = ? AND created_at = ? AND period_end_date = ?", userId, createdAt, periodEndDate).
		Find(&candidates).Error; err != nil {
		return fmt.Errorf("checkin milestone rollback at failed: userId=%d, createdAt=%d, periodEndDate=%s: %w",
			userId, createdAt, periodEndDate, err)
	}
	switch len(candidates) {
	case 0:
		return nil
	case 1:
		return rollbackCheckinMilestoneRewardByID(db, candidates[0].Id, userId)
	default:
		return fmt.Errorf("checkin milestone rollback at found %d candidates for userId=%d, createdAt=%d, periodEndDate=%s; refusing to delete",
			len(candidates), userId, createdAt, periodEndDate)
	}
}

func rollbackCheckinMakeupCardsAt(db *gorm.DB, userId int, createdAt int64, date string) error {
	if date == "" {
		return errors.New("checkin makeup rollback date is empty")
	}
	var candidates []CheckinMakeupCardLedger
	if err := db.Where("user_id = ? AND created_at = ? AND date = ? AND reason LIKE 'streak_milestone_%'",
		userId, createdAt, date).Find(&candidates).Error; err != nil {
		return fmt.Errorf("checkin makeup card rollback at failed: userId=%d, createdAt=%d, date=%s: %w",
			userId, createdAt, date, err)
	}
	switch len(candidates) {
	case 0:
		return nil
	case 1:
		return rollbackCheckinMakeupCardLedgers(db, []int64{int64(candidates[0].Id)}, userId)
	default:
		return fmt.Errorf("checkin makeup card rollback at found %d candidates for userId=%d, createdAt=%d, date=%s; refusing to delete",
			len(candidates), userId, createdAt, date)
	}
}

func cleanupCheckinRecoveryChildren(ext CheckinExt, checkin *model.Checkin) error {
	createdAt := ext.CreatedAt
	if checkin != nil && checkin.CreatedAt != 0 {
		createdAt = checkin.CreatedAt
	}
	ledgerIDs, hasLedgerOwnership := parseCheckinMakeupLedgerIDs(ext.MakeupLedgerIDs)
	if ext.MilestoneID > 0 {
		if err := validateCheckinMilestoneOwnership(model.DB, ext.MilestoneID, ext.UserId); err != nil {
			return err
		}
	}
	if hasLedgerOwnership {
		if err := validateCheckinMakeupLedgersOwnership(model.DB, ledgerIDs, ext.UserId); err != nil {
			return err
		}
	}
	if ext.MilestoneID > 0 {
		if err := rollbackCheckinMilestoneRewardByID(model.DB, ext.MilestoneID, ext.UserId); err != nil {
			return err
		}
	} else if err := rollbackCheckinMilestoneRewardAt(model.DB, ext.UserId, createdAt, ext.CheckinDate); err != nil {
		return fmt.Errorf("checkin compensation cleanup failed (milestone reward): %w", err)
	}
	if hasLedgerOwnership {
		if err := rollbackCheckinMakeupCardLedgers(model.DB, ledgerIDs, ext.UserId); err != nil {
			return fmt.Errorf("checkin compensation cleanup failed (makeup card): %w", err)
		}
	} else if err := rollbackCheckinMakeupCardsAt(model.DB, ext.UserId, createdAt, ext.CheckinDate); err != nil {
		return fmt.Errorf("checkin compensation cleanup failed (makeup card): %w", err)
	}
	if err := model.DB.Where("id = ? AND user_id = ?", ext.CheckinId, ext.UserId).Delete(&model.Checkin{}).Error; err != nil {
		return fmt.Errorf("checkin compensation cleanup failed (checkin record): %w", err)
	}
	if err := model.DB.Where("checkin_id = ?", ext.CheckinId).Delete(&CheckinExt{}).Error; err != nil {
		return fmt.Errorf("checkin compensation cleanup failed (checkin extension): %w", err)
	}
	return nil
}
