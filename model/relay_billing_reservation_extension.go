// LOCAL-ONLY: 本地 durable 预扣租约扩展（realtime 增量预留）。
package model

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RelayBillingReservationExtension records one cumulative realtime reservation
// extension. It is intentionally separate from the parent settlement because
// an extension can commit a wallet/token side effect before the parent row is
// projected to the new cumulative target.
type RelayBillingReservationExtension struct {
	ID                    int64  `json:"id" gorm:"primaryKey"`
	ExtensionID           string `json:"extension_id" gorm:"type:varchar(64);uniqueIndex;not null"`
	RequestID             string `json:"request_id" gorm:"type:varchar(191);index;not null"`
	UserID                int    `json:"user_id" gorm:"index;not null"`
	TokenID               int    `json:"token_id" gorm:"index;default:0"`
	SubscriptionID        int    `json:"subscription_id" gorm:"index;default:0"`
	BillingSource         string `json:"billing_source" gorm:"type:varchar(32);index;not null"`
	IsPlayground          bool   `json:"is_playground" gorm:"default:false"`
	IsDesktop             bool   `json:"is_desktop" gorm:"default:false"`
	DesktopGrantJTI       string `json:"desktop_grant_jti,omitempty" gorm:"type:varchar(160)"`
	DesktopOperationID    string `json:"desktop_operation_id,omitempty" gorm:"type:varchar(160)"`
	DesktopDeviceID       string `json:"desktop_device_id,omitempty" gorm:"type:varchar(160)"`
	DesktopInstallationID string `json:"desktop_installation_id,omitempty" gorm:"type:varchar(160)"`
	DesktopClientType     string `json:"desktop_client_type,omitempty" gorm:"type:varchar(32)"`

	BaseQuota   int `json:"base_quota" gorm:"not null"`
	TargetQuota int `json:"target_quota" gorm:"not null"`
	Delta       int `json:"delta" gorm:"not null"`

	Status          string `json:"status" gorm:"type:varchar(24);index;not null"`
	FundingDone     bool   `json:"funding_done" gorm:"default:false"`
	TokenDone       bool   `json:"token_done" gorm:"default:false"`
	ParentProjected bool   `json:"parent_projected" gorm:"default:false"`
	Attempts        int    `json:"attempts" gorm:"not null;default:0"`
	NextAt          int64  `json:"next_at" gorm:"bigint;index;not null;default:0"`
	LastError       string `json:"last_error,omitempty" gorm:"type:text"`
	CreatedAt       int64  `json:"created_at" gorm:"bigint;index;not null"`
	UpdatedAt       int64  `json:"updated_at" gorm:"bigint;index;not null"`
}

const (
	RelayBillingReservationExtensionPending           = "pending"
	RelayBillingReservationExtensionFundingDone       = "funding_done"
	RelayBillingReservationExtensionTokenDone         = "token_done"
	RelayBillingReservationExtensionCompleted         = "completed"
	RelayBillingReservationExtensionRollbackRequested = "rollback_requested"
	RelayBillingReservationExtensionReleased          = "released"
	relayBillingReservationExtensionLeaseSeconds      = int64(30 * 60)
)

func (RelayBillingReservationExtension) TableName() string {
	return "relay_billing_reservation_extensions"
}

// RelayBillingReservationExtensionID is stable across retries and distinct
// for each cumulative target. Bounded IDs remain safe for every supported DB.
func RelayBillingReservationExtensionID(requestID string, baseQuota, targetQuota int) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" || baseQuota < 0 || targetQuota <= baseQuota {
		return ""
	}
	return boundedRelayBillingID("relay-ext:", fmt.Sprintf("%s:%d:%d", requestID, baseQuota, targetQuota))
}

func relayBillingReservationExtensionReceiptID(prefix, extensionID string) string {
	extensionID = strings.TrimSpace(extensionID)
	if extensionID == "" {
		return ""
	}
	return boundedRelayBillingID(prefix, extensionID)
}

func RelayBillingReservationExtensionWalletReceiptID(extensionID string) string {
	return relayBillingReservationExtensionReceiptID("relay-ext-wallet:", extensionID)
}

func RelayBillingReservationExtensionWalletRefundReceiptID(extensionID string) string {
	return relayBillingReservationExtensionReceiptID("relay-ext-wallet-refund:", extensionID)
}

func RelayBillingReservationExtensionTokenReceiptID(extensionID string) string {
	return relayBillingReservationExtensionReceiptID("relay-ext-token:", extensionID)
}

func RelayBillingReservationExtensionTokenRefundReceiptID(extensionID string) string {
	return relayBillingReservationExtensionReceiptID("relay-ext-token-refund:", extensionID)
}

func RelayBillingReservationExtensionSubscriptionReceiptID(extensionID string) string {
	return relayBillingReservationExtensionReceiptID("relay-ext-sub:", extensionID)
}

func RelayBillingReservationExtensionSubscriptionRefundReceiptID(extensionID string) string {
	return relayBillingReservationExtensionReceiptID("relay-ext-sub-refund:", extensionID)
}

func validateRelayBillingReservationExtension(row *RelayBillingReservationExtension) error {
	if row == nil {
		return errors.New("relay billing reservation extension is nil")
	}
	if strings.TrimSpace(row.ExtensionID) == "" || len(row.ExtensionID) > 64 || strings.TrimSpace(row.RequestID) == "" {
		return errors.New("relay billing reservation extension identity is invalid")
	}
	if row.UserID <= 0 || row.BaseQuota < 0 || row.BaseQuota > common.MaxQuota ||
		row.TargetQuota <= row.BaseQuota || row.TargetQuota > common.MaxQuota ||
		row.Delta != row.TargetQuota-row.BaseQuota || row.Delta <= 0 {
		return errors.New("relay billing reservation extension quota is invalid")
	}
	if row.BillingSource != "wallet" && row.BillingSource != "subscription" {
		return fmt.Errorf("relay billing reservation extension source is invalid: %s", row.BillingSource)
	}
	if row.BillingSource == "subscription" && row.SubscriptionID <= 0 {
		return errors.New("relay billing reservation extension subscription id is invalid")
	}
	if row.IsDesktop && strings.TrimSpace(row.DesktopOperationID) == "" {
		return errors.New("relay billing reservation extension desktop operation id is invalid")
	}
	if row.Attempts < 0 {
		return errors.New("relay billing reservation extension attempts are invalid")
	}
	switch row.Status {
	case RelayBillingReservationExtensionPending,
		RelayBillingReservationExtensionFundingDone,
		RelayBillingReservationExtensionTokenDone,
		RelayBillingReservationExtensionCompleted,
		RelayBillingReservationExtensionRollbackRequested,
		RelayBillingReservationExtensionReleased:
	default:
		return fmt.Errorf("relay billing reservation extension status is invalid: %s", row.Status)
	}
	return nil
}

func validateRelayBillingReservationExtensionPayload(existing, incoming *RelayBillingReservationExtension) error {
	if err := validateRelayBillingReservationExtension(existing); err != nil {
		return err
	}
	if err := validateRelayBillingReservationExtension(incoming); err != nil {
		return err
	}
	if existing.ExtensionID != incoming.ExtensionID || existing.RequestID != incoming.RequestID ||
		existing.UserID != incoming.UserID || existing.TokenID != incoming.TokenID ||
		existing.SubscriptionID != incoming.SubscriptionID || existing.BillingSource != incoming.BillingSource ||
		existing.IsPlayground != incoming.IsPlayground || existing.IsDesktop != incoming.IsDesktop || existing.DesktopGrantJTI != incoming.DesktopGrantJTI ||
		existing.DesktopOperationID != incoming.DesktopOperationID || existing.DesktopDeviceID != incoming.DesktopDeviceID ||
		existing.DesktopInstallationID != incoming.DesktopInstallationID || existing.DesktopClientType != incoming.DesktopClientType ||
		existing.BaseQuota != incoming.BaseQuota || existing.TargetQuota != incoming.TargetQuota || existing.Delta != incoming.Delta {
		return fmt.Errorf("relay billing reservation extension %q conflicts with existing payload", incoming.ExtensionID)
	}
	return nil
}

// CreateRelayBillingReservationExtension inserts or reloads an immutable
// extension intent. Replaying the same payload is a no-op; changing any
// ownership or quota field fails closed.
func CreateRelayBillingReservationExtension(row *RelayBillingReservationExtension) (*RelayBillingReservationExtension, error) {
	if row == nil {
		return nil, errors.New("relay billing reservation extension is nil")
	}
	if row.Status == "" {
		row.Status = RelayBillingReservationExtensionPending
	}
	if err := validateRelayBillingReservationExtension(row); err != nil {
		return nil, err
	}
	now := common.GetTimestamp()
	if row.NextAt <= now {
		row.NextAt = now + relayBillingReservationExtensionLeaseSeconds
	}
	row.CreatedAt = now
	row.UpdatedAt = now
	result := &RelayBillingReservationExtension{}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var existing RelayBillingReservationExtension
		query := lockForUpdate(tx).Where("extension_id = ?", row.ExtensionID).First(&existing)
		if errors.Is(query.Error, gorm.ErrRecordNotFound) {
			created := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(row)
			if created.Error != nil {
				return created.Error
			}
			if created.RowsAffected == 0 {
				if err := lockForUpdate(tx).Where("extension_id = ?", row.ExtensionID).First(&existing).Error; err != nil {
					return err
				}
				if err := validateRelayBillingReservationExtensionPayload(&existing, row); err != nil {
					return err
				}
				*result = existing
				return nil
			}
			*result = *row
			return nil
		}
		if query.Error != nil {
			return query.Error
		}
		if err := validateRelayBillingReservationExtensionPayload(&existing, row); err != nil {
			return err
		}
		*result = existing
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func GetRelayBillingReservationExtension(extensionID string) (*RelayBillingReservationExtension, error) {
	extensionID = strings.TrimSpace(extensionID)
	if extensionID == "" {
		return nil, errors.New("relay billing reservation extension id is empty")
	}
	var row RelayBillingReservationExtension
	if err := DB.Where("extension_id = ?", extensionID).First(&row).Error; err != nil {
		return nil, err
	}
	if err := validateRelayBillingReservationExtension(&row); err != nil {
		return nil, err
	}
	return &row, nil
}

func ListRelayBillingReservationExtensions(requestID string, limit int) ([]*RelayBillingReservationExtension, error) {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return nil, errors.New("relay billing reservation extension request id is empty")
	}
	if limit <= 0 {
		limit = 100
	}
	var rows []*RelayBillingReservationExtension
	if err := DB.Where("request_id = ? AND status IN ? AND (next_at = 0 OR next_at <= ?)", requestID, []string{
		RelayBillingReservationExtensionPending,
		RelayBillingReservationExtensionFundingDone,
		RelayBillingReservationExtensionTokenDone,
		RelayBillingReservationExtensionRollbackRequested,
	}, common.GetTimestamp()).Order("target_quota desc, id desc").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		if err := validateRelayBillingReservationExtension(row); err != nil {
			return nil, err
		}
	}
	return rows, nil
}

func ListPendingRelayBillingReservationExtensions(limit int) ([]*RelayBillingReservationExtension, error) {
	if limit <= 0 {
		limit = 100
	}
	var rows []*RelayBillingReservationExtension
	if err := DB.Where("status IN ? AND (next_at = 0 OR next_at <= ?)", []string{
		RelayBillingReservationExtensionPending,
		RelayBillingReservationExtensionFundingDone,
		RelayBillingReservationExtensionTokenDone,
		RelayBillingReservationExtensionRollbackRequested,
	}, common.GetTimestamp()).Order("id asc").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		if err := validateRelayBillingReservationExtension(row); err != nil {
			return nil, err
		}
	}
	return rows, nil
}

// TouchRelayBillingReservationExtensions renews only extension phases that
// still belong to an active request. Completed rows have no recovery work;
// rollback_requested rows must remain visible to the recovery worker.
func TouchRelayBillingReservationExtensions(requestID string, nextAt int64) (bool, error) {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return false, errors.New("relay billing reservation extension request id is empty")
	}
	now := common.GetTimestamp()
	if nextAt <= now {
		return false, errors.New("relay billing reservation extension lease is invalid")
	}
	result := DB.Model(&RelayBillingReservationExtension{}).
		Where("request_id = ? AND status IN ? AND (next_at = 0 OR next_at < ?)", requestID, []string{
			RelayBillingReservationExtensionPending,
			RelayBillingReservationExtensionFundingDone,
			RelayBillingReservationExtensionTokenDone,
		}, nextAt).
		Updates(map[string]interface{}{
			"next_at":    nextAt,
			"updated_at": now,
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func ListRelayBillingReservationExtensionsForRollback(requestID string) ([]*RelayBillingReservationExtension, error) {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return nil, errors.New("relay billing reservation extension request id is empty")
	}
	var rows []*RelayBillingReservationExtension
	if err := DB.Where("request_id = ? AND status <> ?", requestID, RelayBillingReservationExtensionReleased).
		Order("target_quota desc, id desc").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		if err := validateRelayBillingReservationExtension(row); err != nil {
			return nil, err
		}
	}
	return rows, nil
}

func HasActiveRelayBillingReservationExtension(requestID string, targetQuota int) (bool, error) {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" || targetQuota < 0 || targetQuota > common.MaxQuota {
		return false, errors.New("relay billing reservation extension lookup is invalid")
	}
	var count int64
	if err := DB.Model(&RelayBillingReservationExtension{}).
		Where("request_id = ? AND status = ? AND target_quota <= ?", requestID, RelayBillingReservationExtensionCompleted, targetQuota).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// ApplyRelayBillingFinalSubscriptionDeltaWithReceipt applies only the final
// delta after realtime extensions have already moved AmountUsed to the
// cumulative target. It has a dedicated receipt namespace and therefore never
// conflicts with the original pre-consume receipt.
func ApplyRelayBillingFinalSubscriptionDeltaWithReceipt(requestID string, userID, subscriptionID, delta int) error {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" || len(requestID) > 64 || userID <= 0 || subscriptionID <= 0 || delta < -common.MaxQuota || delta > common.MaxQuota {
		return errors.New("relay final subscription delta payload is invalid")
	}
	if delta == 0 {
		return nil
	}
	receiptID := RelayBillingSettlementFinalFundingReceiptID(requestID)
	return DB.Transaction(func(tx *gorm.DB) error {
		var record SubscriptionPreConsumeRecord
		queryErr := lockForUpdate(tx).Where("request_id = ?", receiptID).First(&record).Error
		if errors.Is(queryErr, gorm.ErrRecordNotFound) {
			record = SubscriptionPreConsumeRecord{
				RequestId:          receiptID,
				UserId:             userID,
				UserSubscriptionId: subscriptionID,
				PreConsumed:        0,
				Status:             "consumed",
				ReceiptType:        RelayBillingFinalDeltaReceipt,
				SettlementDelta:    int64(delta),
				SettlementActual:   int64(delta),
			}
			created := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "request_id"}}, DoNothing: true}).Create(&record)
			if created.Error != nil {
				return created.Error
			}
			if created.RowsAffected == 0 {
				if err := lockForUpdate(tx).Where("request_id = ?", receiptID).First(&record).Error; err != nil {
					return err
				}
			}
		} else if queryErr != nil {
			return queryErr
		}
		if record.UserId != userID || record.UserSubscriptionId != subscriptionID || record.PreConsumed != 0 || record.ReceiptType != RelayBillingFinalDeltaReceipt {
			return fmt.Errorf("relay final subscription delta receipt %q conflicts with existing payload", receiptID)
		}
		if record.Status == "settled" || record.Status == "refunded" {
			if record.SettlementDelta != int64(delta) || record.SettlementActual != int64(delta) {
				return fmt.Errorf("relay final subscription delta receipt %q conflicts with settled payload", receiptID)
			}
			return nil
		}
		if err := postConsumeUserSubscriptionDeltaTx(tx, subscriptionID, int64(delta)); err != nil {
			return err
		}
		record.Status = "settled"
		record.SettlementDelta = int64(delta)
		record.SettlementActual = int64(delta)
		return tx.Save(&record).Error
	})
}

// ProjectRelayBillingReservationExtension advances the parent reservation
// only after the extension's side effects are complete. A parent target that
// already includes the extension is also treated as projected, making replay
// after a process exit harmless.
func ProjectRelayBillingReservationExtension(requestID string, baseQuota, targetQuota int) (bool, error) {
	eventID := RelayBillingSettlementEventID(requestID)
	if eventID == "" || baseQuota < 0 || targetQuota <= baseQuota || targetQuota > common.MaxQuota {
		return false, errors.New("relay billing reservation extension projection is invalid")
	}
	var row RelayBillingSettlement
	if err := DB.Where("event_id = ?", eventID).First(&row).Error; err != nil {
		return false, err
	}
	if err := validateRelayBillingSettlement(&row); err != nil {
		return false, err
	}
	if row.PreConsumed >= targetQuota {
		return true, nil
	}
	if row.PreConsumed != baseQuota || row.TargetState != RelayBillingTargetReserved {
		return false, nil
	}
	now := common.GetTimestamp()
	result := DB.Model(&RelayBillingSettlement{}).
		Where("id = ? AND target_state = ? AND pre_consumed = ?", row.ID, RelayBillingTargetReserved, baseQuota).
		Updates(map[string]interface{}{
			"pre_consumed": targetQuota,
			"next_at":      now + 1800,
			"updated_at":   now,
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}

func updateRelayBillingReservationExtension(id int64, updates map[string]interface{}, allowed ...string) error {
	if id <= 0 {
		return errors.New("relay billing reservation extension id is invalid")
	}
	query := DB.Model(&RelayBillingReservationExtension{}).Where("id = ?", id)
	if len(allowed) > 0 {
		query = query.Where("status IN ?", allowed)
	}
	updates["updated_at"] = common.GetTimestamp()
	result := query.Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		return nil
	}
	row := &RelayBillingReservationExtension{}
	if err := DB.First(row, id).Error; err != nil {
		return err
	}
	if err := validateRelayBillingReservationExtension(row); err != nil {
		return err
	}
	if len(allowed) > 0 {
		allowedStatus := false
		for _, status := range allowed {
			if row.Status == status {
				allowedStatus = true
				break
			}
		}
		if !allowedStatus {
			return fmt.Errorf("relay billing reservation extension %d has status %q; transition is not allowed", id, row.Status)
		}
	}
	return nil
}

func MarkRelayBillingReservationExtensionTokenDone(id int64) error {
	return updateRelayBillingReservationExtension(id, map[string]interface{}{
		"token_done": true,
		"status":     RelayBillingReservationExtensionTokenDone,
		"last_error": "",
	}, RelayBillingReservationExtensionPending, RelayBillingReservationExtensionTokenDone, RelayBillingReservationExtensionFundingDone, RelayBillingReservationExtensionRollbackRequested)
}

func MarkRelayBillingReservationExtensionFundingDone(id int64) error {
	return updateRelayBillingReservationExtension(id, map[string]interface{}{
		"funding_done": true,
		"status":       RelayBillingReservationExtensionFundingDone,
		"last_error":   "",
	}, RelayBillingReservationExtensionPending, RelayBillingReservationExtensionTokenDone, RelayBillingReservationExtensionFundingDone, RelayBillingReservationExtensionRollbackRequested)
}

func MarkRelayBillingReservationExtensionParentProjected(id int64) error {
	return updateRelayBillingReservationExtension(id, map[string]interface{}{
		"parent_projected": true,
		"status":           RelayBillingReservationExtensionCompleted,
		"last_error":       "",
		"next_at":          0,
	}, RelayBillingReservationExtensionPending, RelayBillingReservationExtensionTokenDone, RelayBillingReservationExtensionFundingDone, RelayBillingReservationExtensionCompleted, RelayBillingReservationExtensionRollbackRequested)
}

func MarkRelayBillingReservationExtensionRollbackRequested(id int64, err error) error {
	message := "rollback requested"
	if err != nil {
		message = err.Error()
	}
	return updateRelayBillingReservationExtension(id, map[string]interface{}{
		"status":     RelayBillingReservationExtensionRollbackRequested,
		"last_error": message,
		"next_at":    0,
	}, RelayBillingReservationExtensionPending, RelayBillingReservationExtensionTokenDone, RelayBillingReservationExtensionFundingDone, RelayBillingReservationExtensionRollbackRequested)
}

func MarkRelayBillingReservationExtensionReleased(id int64) error {
	return updateRelayBillingReservationExtension(id, map[string]interface{}{
		"status":     RelayBillingReservationExtensionReleased,
		"last_error": "",
		"next_at":    0,
	}, RelayBillingReservationExtensionPending, RelayBillingReservationExtensionFundingDone, RelayBillingReservationExtensionTokenDone, RelayBillingReservationExtensionCompleted, RelayBillingReservationExtensionRollbackRequested, RelayBillingReservationExtensionReleased)
}

// RestoreRelayBillingSettlementReservation moves the parent projection back
// to the extension's base only while the parent is still reserved/releasing.
// It prevents a stale extension rollback from changing a finalized charge.
func RestoreRelayBillingSettlementReservation(requestID string, currentTarget, restoreTarget int) (bool, error) {
	eventID := RelayBillingSettlementEventID(requestID)
	if eventID == "" || currentTarget <= restoreTarget || restoreTarget < 0 || currentTarget > common.MaxQuota {
		return false, errors.New("relay billing reservation restore payload is invalid")
	}
	result := DB.Model(&RelayBillingSettlement{}).
		Where("event_id = ? AND target_state IN ? AND pre_consumed = ?", eventID,
			[]string{RelayBillingTargetReserved, RelayBillingTargetReleasing}, currentTarget).
		Updates(map[string]interface{}{
			"pre_consumed": restoreTarget,
			"updated_at":   common.GetTimestamp(),
		})
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected > 0 {
		return true, nil
	}
	row, err := GetRelayBillingSettlementByEventID(eventID)
	if err != nil {
		return false, err
	}
	if row.PreConsumed == restoreTarget && (row.TargetState == RelayBillingTargetReserved || row.TargetState == RelayBillingTargetReleasing) {
		return true, nil
	}
	return false, nil
}

// RefundWalletQuotaDeltaWithReceipt only credits a wallet when the matching
// negative extension receipt committed. This prevents a crash before debit
// commit from becoming an unbacked credit during recovery.
func RefundWalletQuotaDeltaWithReceipt(debitID, refundID string, userID, amount int) error {
	if amount <= 0 {
		return nil
	}
	applied, err := walletQuotaAdjustmentApplied(debitID, userID, -amount)
	if err != nil || !applied {
		return err
	}
	return ApplyWalletQuotaDeltaWithReceipt(refundID, userID, amount)
}

// RefundTaskTokenDeltaWithReceipt only credits a token after the matching
// positive extension receipt is visible. The final refund itself is guarded by
// its own receipt and can therefore be replayed safely.
func RefundTaskTokenDeltaWithReceipt(debitID, refundID string, userID, tokenID int, tokenKey string, amount int) error {
	if amount <= 0 {
		return nil
	}
	var receipt SubscriptionPreConsumeRecord
	if err := DB.Where("request_id = ?", debitID).First(&receipt).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if receipt.UserId != userID || receipt.TokenId != tokenID || receipt.PreConsumed != 0 ||
		receipt.SettlementActual != int64(amount) || receipt.SettlementDelta != int64(amount) ||
		receipt.ReceiptType != TaskTokenSettlementReceipt || receipt.Status != "settled" {
		return fmt.Errorf("task token extension receipt %q conflicts with refund payload", debitID)
	}
	return ApplyTaskTokenDeltaWithReceipt(refundID, userID, tokenID, tokenKey, int64(amount), 0, -amount)
}

// ApplySubscriptionReservationExtensionWithReceipt atomically records a
// positive extension and the subscription AmountUsed increase.
func ApplySubscriptionReservationExtensionWithReceipt(requestID string, userID, subscriptionID, amount int) error {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" || len(requestID) > 64 || userID <= 0 || subscriptionID <= 0 || amount <= 0 || amount > common.MaxQuota {
		return errors.New("subscription reservation extension payload is invalid")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var record SubscriptionPreConsumeRecord
		queryErr := lockForUpdate(tx).Where("request_id = ?", requestID).First(&record).Error
		if errors.Is(queryErr, gorm.ErrRecordNotFound) {
			record = SubscriptionPreConsumeRecord{
				RequestId:          requestID,
				UserId:             userID,
				UserSubscriptionId: subscriptionID,
				PreConsumed:        int64(amount),
				Status:             "consumed",
				ReceiptType:        RelayBillingReservationExtensionReceipt,
				SettlementDelta:    int64(amount),
				SettlementActual:   int64(amount),
			}
			created := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "request_id"}}, DoNothing: true}).Create(&record)
			if created.Error != nil {
				return created.Error
			}
			if created.RowsAffected == 0 {
				if err := lockForUpdate(tx).Where("request_id = ?", requestID).First(&record).Error; err != nil {
					return err
				}
			}
		} else if queryErr != nil {
			return queryErr
		}
		if record.UserId != userID || record.UserSubscriptionId != subscriptionID || record.PreConsumed != int64(amount) || record.ReceiptType != RelayBillingReservationExtensionReceipt {
			return fmt.Errorf("subscription reservation extension receipt %q conflicts with existing payload", requestID)
		}
		if record.Status == "settled" || record.Status == "refunded" {
			if record.SettlementDelta != int64(amount) || record.SettlementActual != int64(amount) {
				return fmt.Errorf("subscription reservation extension receipt %q conflicts with settled payload", requestID)
			}
			return nil
		}
		if err := postConsumeUserSubscriptionDeltaTx(tx, subscriptionID, int64(amount)); err != nil {
			return err
		}
		record.Status = "settled"
		record.SettlementDelta = int64(amount)
		record.SettlementActual = int64(amount)
		return tx.Save(&record).Error
	})
}

// RefundSubscriptionReservationExtensionWithReceipt compensates only a
// committed extension. The debit and refund records remain distinct so a
// failed extension cannot be mistaken for a successful refund.
func RefundSubscriptionReservationExtensionWithReceipt(debitID, refundID string, userID, subscriptionID, amount int) error {
	debitID = strings.TrimSpace(debitID)
	refundID = strings.TrimSpace(refundID)
	if debitID == "" || refundID == "" || len(refundID) > 64 || userID <= 0 || subscriptionID <= 0 || amount <= 0 || amount > common.MaxQuota {
		return errors.New("subscription reservation extension refund payload is invalid")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var debit SubscriptionPreConsumeRecord
		if err := lockForUpdate(tx).Where("request_id = ?", debitID).First(&debit).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if debit.UserId != userID || debit.UserSubscriptionId != subscriptionID || debit.PreConsumed != int64(amount) || debit.ReceiptType != RelayBillingReservationExtensionReceipt || debit.Status != "settled" {
			return fmt.Errorf("subscription reservation extension receipt %q conflicts with refund payload", debitID)
		}
		var refund SubscriptionPreConsumeRecord
		queryErr := lockForUpdate(tx).Where("request_id = ?", refundID).First(&refund).Error
		if errors.Is(queryErr, gorm.ErrRecordNotFound) {
			refund = SubscriptionPreConsumeRecord{
				RequestId:          refundID,
				UserId:             userID,
				UserSubscriptionId: subscriptionID,
				PreConsumed:        int64(amount),
				Status:             "consumed",
				ReceiptType:        RelayBillingReservationRefundReceipt,
				SettlementDelta:    -int64(amount),
				SettlementActual:   0,
			}
			created := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "request_id"}}, DoNothing: true}).Create(&refund)
			if created.Error != nil {
				return created.Error
			}
			if created.RowsAffected == 0 {
				if err := lockForUpdate(tx).Where("request_id = ?", refundID).First(&refund).Error; err != nil {
					return err
				}
			}
		} else if queryErr != nil {
			return queryErr
		}
		if refund.UserId != userID || refund.UserSubscriptionId != subscriptionID || refund.PreConsumed != int64(amount) || refund.ReceiptType != RelayBillingReservationRefundReceipt {
			return fmt.Errorf("subscription reservation extension refund receipt %q conflicts with existing payload", refundID)
		}
		if refund.Status == "settled" || refund.Status == "refunded" {
			if refund.SettlementDelta != -int64(amount) || refund.SettlementActual != 0 {
				return fmt.Errorf("subscription reservation extension refund receipt %q conflicts with settled payload", refundID)
			}
			return nil
		}
		if err := postConsumeUserSubscriptionDeltaTx(tx, subscriptionID, -int64(amount)); err != nil {
			return err
		}
		refund.Status = "settled"
		refund.SettlementDelta = -int64(amount)
		refund.SettlementActual = 0
		return tx.Save(&refund).Error
	})
}
