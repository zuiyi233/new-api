// LOCAL-ONLY: task 任务用量收据幂等（2026-09-10)
package model

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TaskUsageAdjustmentReceipt records one idempotent task usage (used_quota)
// adjustment for a user and, optionally, a channel. It is separate from
// WalletRefundRecord / WalletQuotaAdjustmentReceipt because usage counters are
// not wallet balances: reusing a wallet receipt namespace would let a usage
// replay masquerade as a wallet refund (or vice versa) after a retry.
type TaskUsageAdjustmentReceipt struct {
	ID        int64  `json:"id" gorm:"primaryKey"`
	RequestID string `json:"request_id" gorm:"type:varchar(64);uniqueIndex;not null"`
	UserID    int    `json:"user_id" gorm:"index;not null"`
	ChannelID int    `json:"channel_id" gorm:"not null;default:0"`
	Delta     int    `json:"delta" gorm:"not null"`
	Status    string `json:"status" gorm:"type:varchar(16);not null;default:'applied'"`
	CreatedAt int64  `json:"created_at" gorm:"bigint;not null"`
	UpdatedAt int64  `json:"updated_at" gorm:"bigint;not null"`
}

func (TaskUsageAdjustmentReceipt) TableName() string {
	return "task_usage_adjustment_receipts"
}

// ApplyTaskUsageAdjustmentOnce applies a signed used_quota delta (user and,
// when channelId > 0, channel) and its receipt in one database transaction.
// A retry with the same payload is a no-op; a different owner or delta is a
// hard conflict (fail-closed). Positive deltas are additional usage (debit
// direction), negative deltas are usage refunds (credit direction); they never
// share a receipt namespace with wallet balances.
//
// applied=true means this call created and applied the receipt; a replay of an
// already-applied receipt returns applied=false, nil.
func ApplyTaskUsageAdjustmentOnce(requestID string, userId, channelId, delta int) (applied bool, err error) {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return false, errors.New("task usage adjustment request_id is empty")
	}
	if len(requestID) > 64 {
		return false, errors.New("task usage adjustment request_id is too long")
	}
	if userId <= 0 {
		return false, errors.New("task usage adjustment user_id is invalid")
	}
	if delta == 0 || delta > common.MaxQuota || delta < -common.MaxQuota {
		return false, errors.New("task usage adjustment delta is outside billing bounds")
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		txApplied, txErr := applyTaskUsageAdjustmentTx(tx, requestID, userId, channelId, delta)
		if txErr != nil {
			return txErr
		}
		applied = txApplied
		return nil
	})
	return applied, err
}

// applyTaskUsageAdjustmentTx executes the transaction body of
// ApplyTaskUsageAdjustmentOnce against the caller's transaction. The receipt
// row is read FOR UPDATE first (a no-op on SQLite), then inserted with
// OnConflict DoNothing, then the usage counters are conditionally updated and
// the receipt is marked applied in the same transaction.
func applyTaskUsageAdjustmentTx(tx *gorm.DB, requestID string, userId, channelId, delta int) (applied bool, err error) {
	var receipt TaskUsageAdjustmentReceipt
	query := lockForUpdate(tx).Where("request_id = ?", requestID).First(&receipt)
	if errors.Is(query.Error, gorm.ErrRecordNotFound) {
		receipt = TaskUsageAdjustmentReceipt{
			RequestID: requestID,
			UserID:    userId,
			ChannelID: channelId,
			Delta:     delta,
			Status:    "pending",
			CreatedAt: common.GetTimestamp(),
			UpdatedAt: common.GetTimestamp(),
		}
		result := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "request_id"}},
			DoNothing: true,
		}).Create(&receipt)
		if result.Error != nil {
			return false, result.Error
		}
		if result.RowsAffected == 0 {
			if err := lockForUpdate(tx).Where("request_id = ?", requestID).First(&receipt).Error; err != nil {
				return false, err
			}
		}
	} else if query.Error != nil {
		return false, query.Error
	}
	if receipt.UserID != userId || receipt.Delta != delta {
		return false, fmt.Errorf("task usage adjustment receipt %q conflicts with existing payload", requestID)
	}
	if receipt.Status == "applied" {
		return false, nil
	}
	if receipt.Status != "pending" {
		return false, fmt.Errorf("task usage adjustment receipt %q has invalid status %q", requestID, receipt.Status)
	}

	amount := delta
	if amount < 0 {
		amount = -amount
	}
	userQuery := tx.Model(&User{}).Where("id = ?", userId)
	if delta > 0 {
		userQuery = userQuery.Where("used_quota <= ?", common.MaxQuota-delta)
	} else {
		userQuery = userQuery.Where("used_quota >= ?", amount)
	}
	userResult := userQuery.Update("used_quota", gorm.Expr("used_quota + ?", delta))
	if userResult.Error != nil {
		return false, userResult.Error
	}
	if userResult.RowsAffected != 1 {
		return false, errors.New("task usage adjustment user row was not affected")
	}

	if channelId > 0 {
		channelQuery := tx.Model(&Channel{}).Where("id = ?", channelId)
		if delta > 0 {
			channelQuery = channelQuery.Where("used_quota <= ?", math.MaxInt64-int64(delta))
		} else {
			channelQuery = channelQuery.Where("used_quota >= ?", int64(amount))
		}
		channelResult := channelQuery.Update("used_quota", gorm.Expr("used_quota + ?", delta))
		if channelResult.Error != nil {
			return false, channelResult.Error
		}
		if channelResult.RowsAffected != 1 {
			return false, errors.New("task usage adjustment channel row was not affected")
		}
	}

	receipt.Status = "applied"
	receipt.UpdatedAt = common.GetTimestamp()
	if err := tx.Save(&receipt).Error; err != nil {
		return false, err
	}
	return true, nil
}
