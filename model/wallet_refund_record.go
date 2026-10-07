// LOCAL-ONLY: wallet 钱包退款记录持久化（2026-09-10)
package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type WalletRefundRecord struct {
	Id        int            `json:"id" gorm:"primaryKey"`
	RequestId string         `json:"request_id" gorm:"type:varchar(64);uniqueIndex"`
	UserId    int            `json:"user_id" gorm:"index"`
	Amount    int            `json:"amount"`
	CreatedAt int64          `json:"created_at" gorm:"bigint"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`
}

func (WalletRefundRecord) TableName() string {
	return "wallet_refund_records"
}

func CreateWalletRefundRecordTx(tx *gorm.DB, requestId string, userId int, amount int) (bool, error) {
	if tx == nil {
		return false, errors.New("wallet refund transaction is nil")
	}
	requestId = strings.TrimSpace(requestId)
	if requestId == "" {
		return false, errors.New("wallet refund request_id is empty")
	}
	if userId <= 0 {
		return false, errors.New("wallet refund user_id is invalid")
	}
	if amount <= 0 || amount > common.MaxQuota {
		return false, errors.New("wallet refund amount is outside billing bounds")
	}
	record := &WalletRefundRecord{
		RequestId: requestId,
		UserId:    userId,
		Amount:    amount,
		CreatedAt: common.GetTimestamp(),
	}
	result := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "request_id"}},
		DoNothing: true,
	}).Create(record)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}

func HasWalletRefundRecord(requestId string) (bool, error) {
	requestId = strings.TrimSpace(requestId)
	if requestId == "" {
		return false, nil
	}
	var count int64
	if err := DB.Model(&WalletRefundRecord{}).Where("request_id = ?", requestId).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func IdempotentIncreaseUserQuota(requestId string, userId int, amount int) error {
	if amount <= 0 {
		return nil
	}
	if DB == nil {
		return errors.New("wallet refund database is unavailable")
	}
	if amount > common.MaxQuota {
		return errors.New("wallet refund amount is outside billing bounds")
	}

	requestId = strings.TrimSpace(requestId)
	if requestId == "" {
		return errors.New("wallet refund request_id is empty")
	}
	if userId <= 0 {
		return errors.New("wallet refund user_id is invalid")
	}

	// Always apply refund + quota increase in one transaction (no process-local batch).
	// Multi-instance safe: request_id unique index provides idempotency.
	inserted := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		inserted, err = CreateWalletRefundRecordTx(tx, requestId, userId, amount)
		if err != nil {
			return err
		}
		if !inserted {
			return nil
		}
		result := tx.Model(&User{}).
			Where("id = ? AND quota <= ?", userId, common.MaxWalletQuota-amount).
			Update("quota", gorm.Expr("quota + ?", amount))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("wallet refund user quota update affected unexpected rows")
		}
		return nil
	})
	if err != nil {
		return err
	}
	// 退款授信已 commit：不做 cache delta（无 CAS 基准的增量会把过期值发布进
	// 活跃 hash）。失效重建——缓存冷掉后由下一次读取从 DB 完整水合。
	if inserted {
		invalidateUserCacheBestEffort(userId)
	}
	return nil
}
