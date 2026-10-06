// LOCAL-ONLY: 本地 durable 预扣费事件表（PreConsume 幂等/对账）。
package model

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// WalletQuotaAdjustmentReceipt records one idempotent wallet delta. It is
// separate from WalletRefundRecord because a pre-consume is a debit while a
// refund is a credit; sharing the receipt namespace would make a retry of one
// direction look like success for the other.
type WalletQuotaAdjustmentReceipt struct {
	ID        int64  `json:"id" gorm:"primaryKey"`
	RequestID string `json:"request_id" gorm:"type:varchar(64);uniqueIndex;not null"`
	UserID    int    `json:"user_id" gorm:"index;not null"`
	Delta     int    `json:"delta" gorm:"not null"`
	Status    string `json:"status" gorm:"type:varchar(16);not null;default:'applied'"`
	CreatedAt int64  `json:"created_at" gorm:"bigint;not null"`
	UpdatedAt int64  `json:"updated_at" gorm:"bigint;not null"`
}

func (WalletQuotaAdjustmentReceipt) TableName() string {
	return "wallet_quota_adjustment_receipts"
}

// ApplyWalletQuotaDeltaWithReceipt applies a bounded wallet delta and its
// receipt in one database transaction. A retry with the same payload is a
// no-op; a different owner or delta is a hard conflict.
//
// Sentinel contract: only a failed debit (delta < 0) whose conditional
// balance update matched no row — insufficient quota or a missing user — is
// reported as fmt.Errorf("%w", ErrUserQuotaInsufficient) and is errors.Is
// transparent. Everything else keeps its own error and is never wrapped in
// ErrUserQuotaInsufficient: payload conflicts, invalid receipt status,
// credit (delta > 0) overflows, DB errors and connection errors. Callers
// must use errors.Is(err, ErrUserQuotaInsufficient) to detect insufficient
// balance; text matching on the message is forbidden.
func ApplyWalletQuotaDeltaWithReceipt(requestID string, userID, delta int) error {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return errors.New("wallet quota adjustment request_id is empty")
	}
	if userID <= 0 {
		return errors.New("wallet quota adjustment user_id is invalid")
	}
	if delta == 0 || delta > common.MaxQuota || delta < -common.MaxQuota {
		return errors.New("wallet quota adjustment delta is outside billing bounds")
	}
	if len(requestID) > 64 {
		return errors.New("wallet quota adjustment request_id is too long")
	}

	applied := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		txApplied, txErr := applyWalletQuotaDeltaTx(tx, requestID, userID, delta)
		if txErr != nil {
			return txErr
		}
		applied = txApplied
		return nil
	})
	if err != nil {
		return err
	}
	if applied {
		// commit 后不再做任何 cache delta：缓存由下一次读取从 DB 完整水合。
		invalidateUserCacheBestEffort(userID)
	}
	return nil
}

// applyWalletQuotaDeltaTx executes the transaction body of
// ApplyWalletQuotaDeltaWithReceipt against the caller's transaction. The
// receipt row is read FOR UPDATE first (a no-op on SQLite), then inserted
// with OnConflict DoNothing, then the user balance is conditionally updated.
// applied=true means this call created or applied the receipt; a replay of an
// already-applied receipt returns applied=false, nil. The sentinel contract
// is identical to ApplyWalletQuotaDeltaWithReceipt.
func applyWalletQuotaDeltaTx(tx *gorm.DB, requestID string, userID, delta int) (applied bool, err error) {
	var receipt WalletQuotaAdjustmentReceipt
	query := lockForUpdate(tx).Where("request_id = ?", requestID).First(&receipt)
	if errors.Is(query.Error, gorm.ErrRecordNotFound) {
		receipt = WalletQuotaAdjustmentReceipt{
			RequestID: requestID,
			UserID:    userID,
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
	if receipt.UserID != userID || receipt.Delta != delta {
		return false, fmt.Errorf("wallet quota adjustment receipt %q conflicts with existing payload", requestID)
	}
	if receipt.Status == "applied" {
		return false, nil
	}
	if receipt.Status != "pending" {
		return false, fmt.Errorf("wallet quota adjustment receipt %q has invalid status %q", requestID, receipt.Status)
	}

	amount := delta
	quotaQuery := tx.Model(&User{}).Where("id = ?", userID)
	if delta > 0 {
		quotaQuery = quotaQuery.Where("quota <= ?", common.MaxQuota-delta)
	} else {
		amount = -delta
		quotaQuery = quotaQuery.Where("quota >= ?", amount)
	}
	result := quotaQuery.Update("quota", gorm.Expr("quota + ?", delta))
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected != 1 {
		if delta < 0 {
			// 条件余额更新未命中行 = 余额不足或用户不存在，与
			// TryReserveUserQuota 的 (false, nil) 语义一致；事务已回滚。
			return false, fmt.Errorf("wallet quota adjustment debit failed: %w", ErrUserQuotaInsufficient)
		}
		// credit 越界（quota 将超过 MaxQuota）或用户不存在：不是余额不足，
		// 不得冒充 ErrUserQuotaInsufficient。
		return false, errors.New("wallet quota adjustment credit exceeds max quota or user does not exist")
	}
	receipt.Status = "applied"
	receipt.UpdatedAt = common.GetTimestamp()
	if err := tx.Save(&receipt).Error; err != nil {
		return false, err
	}
	return true, nil
}

// ApplyRelayBillingWalletDebitWithSettlementClaim performs the durable wallet
// debit inside the settlement row state-machine CAS: the settlement row is
// locked first and its guard checked, then the receipt + balance debit run in
// the same transaction, then pre_consume_state is advanced to completed. It
// shares the single adjudication point with
// RebindRelayBillingSettlementToSubscription, so for one request only one
// funding source can win under any interleaving.
//
// Lock order: relay_billing_settlements(event_id) →
// wallet_quota_adjustment_receipts(request_id) → users(id).
//
// Errors:
//   - ErrRelayBillingSourceClaimLost when the row is missing or any guard
//     condition fails (fail-closed, no side effects) or the state CAS misses
//     (the transaction rolls back the receipt and debit);
//   - ErrUserQuotaInsufficient (wrapped) when the balance update misses;
//   - parameter and DB errors are returned unwrapped.
func ApplyRelayBillingWalletDebitWithSettlementClaim(requestID string, userID, amount int) error {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return errors.New("relay billing wallet debit request_id is empty")
	}
	if userID <= 0 {
		return errors.New("relay billing wallet debit user_id is invalid")
	}
	if amount <= 0 || amount > common.MaxQuota {
		return errors.New("relay billing wallet debit amount is outside billing bounds")
	}
	if len(requestID) > 64 {
		return errors.New("relay billing wallet debit request_id is too long")
	}
	eventID := RelayBillingSettlementEventID(requestID)
	receiptID := RelayBillingSettlementPreConsumeWalletReceiptID(requestID)
	now := common.GetTimestamp()
	applied := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		var row RelayBillingSettlement
		query := lockForUpdate(tx).Where("event_id = ?", eventID).First(&row)
		if errors.Is(query.Error, gorm.ErrRecordNotFound) {
			// 无行可 claim：fail-closed，无副作用。
			return ErrRelayBillingSourceClaimLost
		}
		if query.Error != nil {
			return query.Error
		}
		if err := validateRelayBillingSettlement(&row); err != nil {
			return err
		}
		// 守卫：镜像 rebind（model/relay_billing_settlement.go）。任一条件不满足
		// → claim 已输（rebind/释放/他方 debit 占用）。
		if row.BillingSource != RelayBillingSourceWallet ||
			row.TargetState != RelayBillingTargetReserved ||
			row.PreConsumeState != RelayBillingPreConsumePending ||
			row.FundingDone || row.TokenDone || row.ConsumeDone || row.LogDone || row.UsageDone ||
			(row.ClaimUntil != 0 && row.ClaimUntil > now) ||
			row.UserID != userID {
			return ErrRelayBillingSourceClaimLost
		}
		if _, err := applyWalletQuotaDeltaTx(tx, receiptID, userID, -amount); err != nil {
			return err
		}
		result := tx.Model(&RelayBillingSettlement{}).
			Where("event_id = ? AND billing_source = ? AND target_state = ? AND pre_consume_state = ?",
				eventID, RelayBillingSourceWallet, RelayBillingTargetReserved, RelayBillingPreConsumePending).
			Update("pre_consume_state", RelayBillingPreConsumeCompleted)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			// 行状态被并发改写：事务回滚，receipt/扣减一并回滚——无副作用。
			return ErrRelayBillingSourceClaimLost
		}
		applied = true
		return nil
	})
	if err != nil {
		return err
	}
	if applied {
		invalidateUserCacheBestEffort(userID)
	}
	return nil
}

func walletQuotaAdjustmentApplied(requestID string, userID, delta int) (bool, error) {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" || userID <= 0 || delta == 0 {
		return false, nil
	}
	var receipt WalletQuotaAdjustmentReceipt
	if err := DB.Where("request_id = ?", requestID).First(&receipt).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	if receipt.UserID != userID || receipt.Delta != delta {
		return false, fmt.Errorf("wallet quota adjustment receipt %q conflicts with requested payload", requestID)
	}
	return receipt.Status == "applied", nil
}

// RefundRelayPreConsumedWallet refunds only when the corresponding durable
// debit receipt exists. This prevents a worker from crediting quota when it
// observes an intent that was created just before the debit began.
func RefundRelayPreConsumedWallet(requestID string, userID, amount int) error {
	if amount <= 0 {
		return nil
	}
	debitID := RelayBillingSettlementPreConsumeWalletReceiptID(requestID)
	applied, err := walletQuotaAdjustmentApplied(debitID, userID, -amount)
	if err != nil || !applied {
		return err
	}
	return IdempotentIncreaseUserQuota(RelayBillingSettlementRefundWalletReceiptID(requestID), userID, amount)
}

// RefundRelayPreConsumedSubscription is the subscription equivalent of the
// wallet guard. The original subscription receipt and AmountUsed update are
// atomic, so a missing receipt means there was no subscription side effect.
func RefundRelayPreConsumedSubscription(requestID string) error {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return errors.New("requestId is empty")
	}
	var count int64
	if err := DB.Model(&SubscriptionPreConsumeRecord{}).Where("request_id = ?", requestID).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	return RefundSubscriptionPreConsume(requestID)
}

// validateRelayTokenPreConsumeReceiptPayload 校验 token pre-consume debit
// receipt 的 payload 与请求完全一致（归属用户/令牌、预扣语义、金额与类型）。
// 这是 relay token receipt 的统一校验点：refund、rolled-back 标记与 rebind
// 门禁共用同一判定，避免各处内联校验漂移。
func validateRelayTokenPreConsumeReceiptPayload(record *SubscriptionPreConsumeRecord, userID, tokenID, amount int) error {
	if record == nil {
		return errors.New("relay pre-consume token receipt is nil")
	}
	if record.UserId != userID || record.TokenId != tokenID || record.PreConsumed != 0 ||
		record.SettlementActual != int64(amount) || record.SettlementDelta != int64(amount) ||
		record.ReceiptType != TaskTokenSettlementReceipt {
		return fmt.Errorf("relay pre-consume token receipt %q conflicts with requested payload", record.RequestId)
	}
	return nil
}

// validateRelayTokenRefundReceiptPayload 校验 token refund receipt 的 payload
// 与请求完全一致：归属用户/令牌、退款金额（preConsumed=amount → actual=0 →
// delta=-amount）、receipt 类型以及 settled 终态语义。token refund receipt 的
// 合法终态只有 "settled"（由 ApplyTaskTokenDeltaWithReceipt 推进）；"refunded"
// 状态的 refund receipt 不是任何生产路径的产物，视为数据损坏。任何不匹配或
// 非 settled 状态都 fail-closed 拒绝。
func validateRelayTokenRefundReceiptPayload(record *SubscriptionPreConsumeRecord, userID, tokenID, amount int) error {
	if record == nil {
		return errors.New("relay token refund receipt is nil")
	}
	if record.UserId != userID || record.TokenId != tokenID || record.PreConsumed != int64(amount) ||
		record.SettlementActual != 0 || record.SettlementDelta != -int64(amount) ||
		record.ReceiptType != TaskTokenSettlementReceipt {
		return fmt.Errorf("relay token refund receipt %q conflicts with requested payload", record.RequestId)
	}
	if record.Status != "settled" {
		return fmt.Errorf("relay token refund receipt %q is in state %q and is not applied", record.RequestId, record.Status)
	}
	return nil
}

// RefundRelayPreConsumedToken compensates only a token debit whose durable
// receipt exists. The debit and its receipt are committed together, so a
// missing debit receipt means the token side effect never committed.
//
// The source scopes the receipt namespace (see
// RelayBillingSettlementPreConsumeTokenReceiptIDForSource): a refund issued
// for one funding attempt never shadows a debit from another attempt that
// shares the same requestID. When no source-scoped debit exists, the legacy
// unscoped receipt is consulted so in-flight rows written before the
// namespace split still refund correctly; the refund receipt then follows the
// family of the debit that was actually found.
//
// Debit state machine (fail-closed):
//   - settled/consumed: the debit is still outstanding — apply the refund and
//     mark the debit refunded;
//   - refunded: the debit was already returned — the corresponding refund
//     receipt must exist and its payload must fully match (user/token/amount/
//     delta/type/applied), otherwise the refund facts are lost or corrupted
//     and refunding again would mint free quota, so a hard error is returned;
//   - pending/empty/unknown: no side effect is allowed on an ambiguous debit.
func RefundRelayPreConsumedToken(requestID string, source string, userID, tokenID int, tokenKey string, amount int) error {
	if amount <= 0 {
		return nil
	}
	debitID, refundID, legacyDebitID := tokenPreConsumeReceiptIDsForSource(requestID, source)
	var receipt SubscriptionPreConsumeRecord
	found, err := loadTokenPreConsumeDebitReceipt(debitID, legacyDebitID, &receipt)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	if receipt.RequestId == legacyDebitID && debitID != legacyDebitID {
		// legacy 兜底命中：退款 receipt 跟随 legacy 族，保持存量行的幂等语义。
		refundID = RelayBillingSettlementRefundTokenReceiptID(requestID)
	}
	if err := validateRelayTokenPreConsumeReceiptPayload(&receipt, userID, tokenID, amount); err != nil {
		return err
	}
	switch receipt.Status {
	case "refunded":
		// 幂等重放门禁：refund receipt 缺失或 payload 不匹配 = 退款事实丢失/损坏，
		// 再次退款会凭空增加 token，必须 fail-closed。
		var refundReceipt SubscriptionPreConsumeRecord
		if err := DB.Where("request_id = ?", refundID).First(&refundReceipt).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("relay token refund receipt %q is missing for refunded debit %q", refundID, receipt.RequestId)
			}
			return err
		}
		if err := validateRelayTokenRefundReceiptPayload(&refundReceipt, userID, tokenID, amount); err != nil {
			return err
		}
		return nil
	case "settled", "consumed":
		// 正常退款路径。
	default:
		return fmt.Errorf("relay pre-consume token receipt %q is in state %q and cannot be refunded", receipt.RequestId, receipt.Status)
	}
	if err := ApplyTaskTokenDeltaWithReceipt(
		refundID,
		userID,
		tokenID,
		tokenKey,
		int64(amount),
		0,
		-amount,
	); err != nil {
		return err
	}
	// 退款提交后把 pre-consume receipt 推进为 refunded：否则 wallet_first 回退
	// 重试会对同一 debit receipt 二次扣减 token。标记失败必须上抛——退款本身
	// 幂等可重试，但残留的 consumed 状态会让订阅回退重试再扣一次，重试本函数
	// 最终会收敛（退款 no-op + 标记重试）。
	return MarkRelayTokenPreConsumeRolledBack(requestID, source, userID, tokenID, amount)
}

// MarkRelayTokenPreConsumeRolledBack marks the initial token pre-consume
// receipt as refunded so a later subscription fallback retry cannot apply the
// same debit twice (ApplyTaskTokenDeltaWithReceipt treats settled/refunded
// receipts with a matching payload as a no-op, but a still-consumed receipt
// would debit the token again). It is idempotent: a missing receipt or an
// already refunded receipt is a no-op; a receipt whose payload differs is a
// conflict. Both "consumed" and "settled" states are accepted because
// ApplyTaskTokenDeltaWithReceipt applies the delta and settles the receipt in
// one transaction — a durable pre-consume receipt is normally "settled".
//
// The source scopes the receipt lookup (see
// RelayBillingSettlementPreConsumeTokenReceiptIDForSource); when the
// source-scoped receipt does not exist, the legacy unscoped receipt is marked
// instead so pre-split in-flight rows converge.
func MarkRelayTokenPreConsumeRolledBack(requestID string, source string, userID, tokenID, amount int) error {
	if amount <= 0 {
		return nil
	}
	debitID, _, legacyDebitID := tokenPreConsumeReceiptIDsForSource(requestID, source)
	if debitID == "" {
		return errors.New("relay pre-consume token receipt request id is empty")
	}
	var record SubscriptionPreConsumeRecord
	found, err := loadTokenPreConsumeDebitReceipt(debitID, legacyDebitID, &record)
	if err != nil {
		return err
	}
	if !found {
		// 无 debit receipt：无需标记。
		return nil
	}
	if err := validateRelayTokenPreConsumeReceiptPayload(&record, userID, tokenID, amount); err != nil {
		return err
	}
	if record.Status == "refunded" {
		// 已被标记（幂等重放）。
		return nil
	}
	if record.Status != "consumed" && record.Status != "settled" {
		return fmt.Errorf("relay pre-consume token receipt %q is in state %q and cannot be marked rolled back", record.RequestId, record.Status)
	}
	result := DB.Model(&SubscriptionPreConsumeRecord{}).
		Where("request_id = ? AND user_id = ? AND token_id = ? AND pre_consumed = ? AND settlement_actual = ? AND settlement_delta = ? AND receipt_type = ? AND status = ?",
			record.RequestId, userID, tokenID, 0, int64(amount), int64(amount), TaskTokenSettlementReceipt, record.Status).
		Update("status", "refunded")
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}
	// 条件更新未命中（并发推进）：重读确认是否已被标记为 refunded。
	if err := DB.Where("request_id = ?", record.RequestId).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if record.Status == "refunded" {
		return nil
	}
	return fmt.Errorf("relay pre-consume token receipt %q is in state %q and cannot be marked rolled back", record.RequestId, record.Status)
}

// tokenPreConsumeReceiptIDsForSource resolves the source-scoped debit and
// refund receipt IDs plus the legacy unscoped debit ID (fallback for rows
// written before the namespace split). When the source has no scoped
// namespace, all three resolve to the legacy IDs.
func tokenPreConsumeReceiptIDsForSource(requestID, source string) (debitID, refundID, legacyDebitID string) {
	debitID = RelayBillingSettlementPreConsumeTokenReceiptIDForSource(requestID, source)
	legacyDebitID = RelayBillingSettlementPreConsumeTokenReceiptID(requestID)
	if debitID == legacyDebitID {
		refundID = RelayBillingSettlementRefundTokenReceiptID(requestID)
	} else {
		refundID = RelayBillingSettlementRefundTokenReceiptIDForSource(requestID, source)
	}
	return debitID, refundID, legacyDebitID
}

// loadTokenPreConsumeDebitReceipt loads the source-scoped debit receipt,
// falling back to the legacy unscoped receipt for rows written before the
// namespace split. found=false means neither receipt exists (no debit).
func loadTokenPreConsumeDebitReceipt(debitID, legacyDebitID string, receipt *SubscriptionPreConsumeRecord) (bool, error) {
	if err := DB.Where("request_id = ?", debitID).First(receipt).Error; err == nil {
		return true, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, err
	}
	if debitID != legacyDebitID {
		if err := DB.Where("request_id = ?", legacyDebitID).First(receipt).Error; err == nil {
			return true, nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return false, err
		}
	}
	return false, nil
}
