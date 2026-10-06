// LOCAL-ONLY: 本地 durable 结算差额对账表（RelayBillingSettlement）。
package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RelayBillingSettlement tracks the durable settlement lifecycle for a normal
// relay request. It belongs to the primary database because it coordinates
// wallet/subscription, token, and visible usage changes; consume logs remain
// in LOG_DB and are retried from LogPayload.
type RelayBillingSettlement struct {
	ID             int64  `json:"id" gorm:"primaryKey"`
	EventID        string `json:"event_id" gorm:"type:varchar(191);uniqueIndex;not null"`
	RequestID      string `json:"request_id" gorm:"type:varchar(191);index;not null"`
	UserID         int    `json:"user_id" gorm:"index;not null"`
	ChannelID      int    `json:"channel_id" gorm:"index;default:0"`
	TokenID        int    `json:"token_id" gorm:"index;default:0"`
	SubscriptionID int    `json:"subscription_id" gorm:"index;default:0"`
	BillingSource  string `json:"billing_source" gorm:"type:varchar(32);index;not null"`
	IsPlayground   bool   `json:"is_playground" gorm:"default:false"`
	IsDesktop      bool   `json:"is_desktop" gorm:"default:false"`
	DesktopOpID    string `json:"desktop_operation_id,omitempty" gorm:"type:varchar(160);index"`

	PreConsumed int `json:"pre_consumed" gorm:"not null"`
	ActualQuota int `json:"actual_quota" gorm:"not null"`
	Delta       int `json:"delta" gorm:"not null"`
	// PreConsumeState distinguishes new intents (whose side effects are
	// guarded by receipts) from historical rows created after pre-consume.
	PreConsumeState string `json:"pre_consume_state,omitempty" gorm:"type:varchar(16);index"`
	// TargetState separates a durable pre-consume reservation from a final
	// settlement target. A reserved row must never be processed as actual=0.
	TargetState string `json:"target_state" gorm:"type:varchar(16);index;not null;default:'finalized'"`

	Status     string `json:"status" gorm:"type:varchar(32);index;not null"`
	Attempts   int    `json:"attempts" gorm:"not null;default:0"`
	NextAt     int64  `json:"next_at" gorm:"bigint;index;not null;default:0"`
	ClaimUntil int64  `json:"claim_until" gorm:"bigint;index;not null;default:0"`
	// ClaimGeneration is a fencing token. Every successful claim increments it;
	// phase writers must include the generation in their conditional update.
	ClaimGeneration int64  `json:"claim_generation" gorm:"bigint;index;not null;default:0"`
	LastError       string `json:"last_error,omitempty" gorm:"type:text"`
	FundingDone     bool   `json:"funding_done" gorm:"default:false"`
	TokenDone       bool   `json:"token_done" gorm:"default:false"`
	ConsumeDone     bool   `json:"consume_done" gorm:"default:false"`
	LogDone         bool   `json:"log_done" gorm:"default:false"`
	UsageDone       bool   `json:"usage_done" gorm:"default:false"`
	UsageNeeded     bool   `json:"usage_needed" gorm:"default:false"`

	// LogPayload is a JSON-encoded model.RecordConsumeLogParams. It contains
	// billing metadata only and never contains a token key or request body.
	// L-8: 本行故意无 billing_unit 列——金额（PreConsumed/ActualQuota/Delta）
	// 为权威结算依据，unit 仅为可观测性维度，经 LogPayload.Other 的
	// billing_unit/fixed_price 透出（见 InjectTieredBillingInfo）。加列需三库
	// 迁移，成本高收益低，不加列。
	LogPayload string `json:"-" gorm:"type:text"`
	CreatedAt  int64  `json:"created_at" gorm:"bigint;index;not null"`
	UpdatedAt  int64  `json:"updated_at" gorm:"bigint;index;not null"`
}

const (
	RelayBillingSettlementPending     = "pending"
	RelayBillingSettlementFundingDone = "funding_done"
	RelayBillingSettlementFinalizing  = "finalizing"
	RelayBillingSettlementDone        = "done"
	RelayBillingSettlementAbandoned   = "abandoned"
	RelayBillingSettlementReleased    = "released"

	RelayBillingTargetReserved  = "reserved"
	RelayBillingTargetFinalized = "finalized"
	RelayBillingTargetReleasing = "releasing"
	RelayBillingTargetReleased  = "released"

	RelayBillingPreConsumePending   = "pending"
	RelayBillingPreConsumeCompleted = "completed"
)

// ErrRelayBillingSettlementClaimLost means that another worker fenced this
// worker out, or that its lease expired before a phase update committed.
var ErrRelayBillingSettlementClaimLost = errors.New("relay billing settlement claim lost")

// ErrRelayBillingRebindNotAllowed identifies a reservation that cannot be
// rebound to a subscription. The rebind guard deliberately returns (false,
// nil) for every ineligible state so callers keep their plain
// insufficient-quota error; this sentinel exists for programmatic misuse
// detection and is never wrapped by the normal guard path.
var ErrRelayBillingRebindNotAllowed = errors.New("relay billing reservation cannot be rebound to subscription")

func (RelayBillingSettlement) TableName() string {
	return "relay_billing_settlements"
}

func RelayBillingSettlementEventID(requestID string) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return ""
	}
	return "relay:" + requestID
}

func RelayBillingSettlementTokenReceiptID(requestID string) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return ""
	}
	return boundedRelayBillingID("relay-token:", requestID)
}

func RelayBillingSettlementRefundTokenReceiptID(requestID string) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return ""
	}
	return boundedRelayBillingID("relay-refund-token:", requestID)
}

// RelayBillingSourceWallet and RelayBillingSourceSubscription mirror the
// service-layer billing source constants (service/billing.go). The service
// package imports model, so the model package cannot reference the service
// constants; keep these literals in lockstep with them.
const (
	RelayBillingSourceWallet       = "wallet"
	RelayBillingSourceSubscription = "subscription"
)

// RelayBillingSettlementPreConsumeTokenReceiptIDForSource scopes the initial
// token pre-consume receipt by billing source so a failed wallet attempt's
// rolled-back receipt can never suppress the subscription fallback debit:
// wallet-first retries share one requestID but must not share one receipt
// (ApplyTaskTokenDeltaWithReceipt treats a settled/refunded receipt with a
// matching payload as a no-op). An unrecognized or empty source falls back to
// the legacy unscoped receipt so pre-split rows keep their identity.
func RelayBillingSettlementPreConsumeTokenReceiptIDForSource(requestID, source string) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return ""
	}
	switch strings.TrimSpace(source) {
	case RelayBillingSourceWallet:
		return boundedRelayBillingID("relay-pre-token-wallet:", requestID)
	case RelayBillingSourceSubscription:
		return boundedRelayBillingID("relay-pre-token-sub:", requestID)
	}
	return RelayBillingSettlementPreConsumeTokenReceiptID(requestID)
}

// RelayBillingSettlementRefundTokenReceiptIDForSource scopes the token refund
// receipt by billing source, mirroring the pre-consume namespace split so the
// refund side stays in the same family as its debit. An unrecognized or empty
// source falls back to the legacy unscoped receipt.
func RelayBillingSettlementRefundTokenReceiptIDForSource(requestID, source string) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return ""
	}
	switch strings.TrimSpace(source) {
	case RelayBillingSourceWallet:
		return boundedRelayBillingID("relay-refund-token-wallet:", requestID)
	case RelayBillingSourceSubscription:
		return boundedRelayBillingID("relay-refund-token-sub:", requestID)
	}
	return RelayBillingSettlementRefundTokenReceiptID(requestID)
}

// RelayBillingSettlementPreConsumeTokenReceiptID is the durable receipt for
// the initial token debit. It is intentionally distinct from final settlement
// and refund receipts so an intent created before side effects cannot be
// mistaken for a completed debit.
func RelayBillingSettlementPreConsumeTokenReceiptID(requestID string) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return ""
	}
	return boundedRelayBillingID("relay-pre-token:", requestID)
}

func RelayBillingSettlementPreConsumeWalletReceiptID(requestID string) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return ""
	}
	return boundedRelayBillingID("relay-pre-wallet:", requestID)
}

func RelayBillingSettlementRefundWalletReceiptID(requestID string) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return ""
	}
	return boundedRelayBillingID("relay-refund-wallet:", requestID)
}

func RelayBillingSettlementFinalFundingReceiptID(requestID string) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return ""
	}
	return boundedRelayBillingID("relay-final-funding:", requestID)
}

// RelayBillingSettlementReservationRollbackReceiptID identifies one
// incremental reservation compensation. Include the restored target so two
// different failed extensions cannot share a receipt with different amounts.
func RelayBillingSettlementReservationRollbackReceiptID(requestID string, target int) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" || target < 0 {
		return ""
	}
	return boundedRelayBillingID("relay-reserve-rb:", fmt.Sprintf("%s:%d", requestID, target))
}

// RelayBillingSettlementReservationRollbackTokenReceiptID identifies the
// token-side compensation for one incremental reservation. Keep it separate
// from the funding-side receipt because both receipts share the
// SubscriptionPreConsumeRecord table but have different receipt types.
func RelayBillingSettlementReservationRollbackTokenReceiptID(requestID string, target int) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" || target < 0 {
		return ""
	}
	return boundedRelayBillingID("relay-reserve-rb-token:", fmt.Sprintf("%s:%d", requestID, target))
}

func boundedRelayBillingID(prefix, value string) string {
	result := prefix + strings.TrimSpace(value)
	if len(result) <= 64 {
		return result
	}
	// Request IDs are normally short, but keep the receipt key bounded without
	// persisting another copy of the request ID or silently truncating identity.
	hash := sha256.Sum256([]byte(value))
	available := 64 - len(prefix)
	if available <= 0 {
		return prefix[:64]
	}
	return prefix + hex.EncodeToString(hash[:])[:available]
}

func validateRelayBillingSettlement(row *RelayBillingSettlement) error {
	if row == nil {
		return errors.New("relay billing settlement is nil")
	}
	if strings.TrimSpace(row.EventID) == "" || strings.TrimSpace(row.RequestID) == "" {
		return errors.New("relay billing settlement event/request id is empty")
	}
	if row.UserID <= 0 {
		return errors.New("relay billing settlement user id is invalid")
	}
	if row.PreConsumed < 0 || row.PreConsumed > common.MaxQuota || row.ActualQuota < 0 || row.ActualQuota > common.MaxQuota {
		return errors.New("relay billing settlement quota is outside bounds")
	}
	if row.PreConsumeState != "" && row.PreConsumeState != RelayBillingPreConsumePending && row.PreConsumeState != RelayBillingPreConsumeCompleted {
		return fmt.Errorf("relay billing pre-consume state is invalid: %s", row.PreConsumeState)
	}
	if row.ClaimGeneration < 0 || row.Attempts < 0 {
		return errors.New("relay billing settlement claim or attempts is invalid")
	}
	if strings.TrimSpace(row.TargetState) == "" {
		// Rows written before TargetState was introduced had a concrete actual
		// target. Treat those rows as finalized for backward compatibility.
		row.TargetState = RelayBillingTargetFinalized
	}
	switch row.TargetState {
	case RelayBillingTargetReserved, RelayBillingTargetReleasing, RelayBillingTargetReleased:
		if row.ActualQuota != 0 || row.Delta != 0 {
			return errors.New("relay billing settlement reserved target must not have actual quota")
		}
	case RelayBillingTargetFinalized:
		if int64(row.Delta) != int64(row.ActualQuota)-int64(row.PreConsumed) {
			return errors.New("relay billing settlement delta does not match quota")
		}
	default:
		return fmt.Errorf("relay billing settlement target state is invalid: %s", row.TargetState)
	}
	if row.Status == "" {
		row.Status = RelayBillingSettlementPending
	}
	return nil
}

// CreateRelayBillingSettlement inserts or loads an immutable settlement
// intent. The same event may be replayed only with the same accounting
// payload; a different payload is a hard conflict.
func CreateRelayBillingSettlement(row *RelayBillingSettlement) (*RelayBillingSettlement, error) {
	if err := validateRelayBillingSettlement(row); err != nil {
		return nil, err
	}
	now := common.GetTimestamp()
	row.CreatedAt = now
	row.UpdatedAt = now
	returnValue := &RelayBillingSettlement{}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var existing RelayBillingSettlement
		query := tx.Where("event_id = ?", row.EventID).First(&existing)
		if errors.Is(query.Error, gorm.ErrRecordNotFound) {
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(row).Error; err != nil {
				return err
			}
			if row.ID == 0 {
				if err := tx.Where("event_id = ?", row.EventID).First(row).Error; err != nil {
					return err
				}
			}
			*returnValue = *row
			return nil
		}
		if query.Error != nil {
			return query.Error
		}
		if err := validateRelayBillingSettlementPayload(&existing, row); err != nil {
			return err
		}
		if existing.LogPayload == "" && row.LogPayload != "" && existing.Status != RelayBillingSettlementDone {
			existing.LogPayload = row.LogPayload
			existing.UsageNeeded = row.UsageNeeded
			existing.UpdatedAt = now
			if err := tx.Save(&existing).Error; err != nil {
				return err
			}
		}
		*returnValue = existing
		return nil
	})
	if err != nil {
		return nil, err
	}
	return returnValue, nil
}

func validateRelayBillingSettlementPayload(existing, incoming *RelayBillingSettlement) error {
	existingCopy := *existing
	incomingCopy := *incoming
	if err := validateRelayBillingSettlement(&existingCopy); err != nil {
		return err
	}
	if err := validateRelayBillingSettlement(&incomingCopy); err != nil {
		return err
	}
	if existingCopy.EventID != incomingCopy.EventID || existingCopy.RequestID != incomingCopy.RequestID ||
		existingCopy.UserID != incomingCopy.UserID || existingCopy.ChannelID != incomingCopy.ChannelID ||
		existingCopy.TokenID != incomingCopy.TokenID ||
		existingCopy.BillingSource != incomingCopy.BillingSource || existingCopy.IsPlayground != incomingCopy.IsPlayground ||
		existingCopy.IsDesktop != incomingCopy.IsDesktop || existingCopy.DesktopOpID != incomingCopy.DesktopOpID ||
		existingCopy.PreConsumed != incomingCopy.PreConsumed || existingCopy.ActualQuota != incomingCopy.ActualQuota ||
		existingCopy.Delta != incomingCopy.Delta || existingCopy.UsageNeeded != incomingCopy.UsageNeeded ||
		existingCopy.TargetState != incomingCopy.TargetState ||
		(existingCopy.LogPayload != "" && incomingCopy.LogPayload != "" && existingCopy.LogPayload != incomingCopy.LogPayload) {
		return fmt.Errorf("relay billing settlement event %q conflicts with existing payload", incoming.EventID)
	}
	// A subscription ID is not known until the subscription pre-consume
	// transaction selects a concrete subscription. Treat zero as an unknown
	// value during intent replay; a non-zero mismatch remains a conflict.
	if existingCopy.SubscriptionID != incomingCopy.SubscriptionID &&
		existingCopy.SubscriptionID != 0 && incomingCopy.SubscriptionID != 0 {
		return fmt.Errorf("relay billing settlement event %q conflicts with existing payload", incoming.EventID)
	}
	if existingCopy.PreConsumeState != "" && incomingCopy.PreConsumeState != "" &&
		existingCopy.PreConsumeState != incomingCopy.PreConsumeState {
		return fmt.Errorf("relay billing settlement event %q conflicts with pre-consume state", incoming.EventID)
	}
	return nil
}

func validateRelayBillingSettlementIdentity(existing, incoming *RelayBillingSettlement) error {
	// ChannelID and PreConsumed are deliberately excluded from the identity
	// comparison. The reservation row freezes the PLANNED pre-consume quota and
	// is created before the channel is bound (ChannelID=0), while the finalize
	// payload carries the ACTUAL pre-consumed quota: the wallet trust bypass
	// settles with zero pre-consume and streaming extensions raise the session
	// value mid-request. Both fields are persisted from the finalize payload by
	// FinalizeRelayBillingSettlement so the row-level invariant
	// Delta == ActualQuota - PreConsumed keeps holding. Identity therefore only
	// covers fields that cannot drift between the same request's reservation
	// and settlement, so a different request can never adopt an existing event.
	if existing.EventID != incoming.EventID || existing.RequestID != incoming.RequestID ||
		existing.UserID != incoming.UserID ||
		existing.TokenID != incoming.TokenID ||
		existing.BillingSource != incoming.BillingSource || existing.IsPlayground != incoming.IsPlayground ||
		existing.IsDesktop != incoming.IsDesktop || existing.DesktopOpID != incoming.DesktopOpID {
		return fmt.Errorf("relay billing settlement event %q conflicts with existing reservation", incoming.EventID)
	}
	if existing.SubscriptionID != incoming.SubscriptionID && existing.SubscriptionID != 0 && incoming.SubscriptionID != 0 {
		return fmt.Errorf("relay billing settlement event %q conflicts with existing subscription", incoming.EventID)
	}
	return nil
}

func GetRelayBillingSettlement(id int64) (*RelayBillingSettlement, error) {
	if id <= 0 {
		return nil, errors.New("relay billing settlement id is invalid")
	}
	var row RelayBillingSettlement
	if err := DB.First(&row, id).Error; err != nil {
		return nil, err
	}
	if err := validateRelayBillingSettlement(&row); err != nil {
		return nil, err
	}
	return &row, nil
}

func GetRelayBillingSettlementByEventID(eventID string) (*RelayBillingSettlement, error) {
	eventID = strings.TrimSpace(eventID)
	if eventID == "" {
		return nil, errors.New("relay billing settlement event id is empty")
	}
	var row RelayBillingSettlement
	if err := DB.Where("event_id = ?", eventID).First(&row).Error; err != nil {
		return nil, err
	}
	if err := validateRelayBillingSettlement(&row); err != nil {
		return nil, err
	}
	return &row, nil
}

func SaveRelayBillingSettlement(row *RelayBillingSettlement) error {
	if err := validateRelayBillingSettlement(row); err != nil {
		return err
	}
	row.UpdatedAt = common.GetTimestamp()
	return DB.Save(row).Error
}

func relayBillingSettlementMutableUpdates(row *RelayBillingSettlement, now int64) map[string]interface{} {
	return map[string]interface{}{
		"target_state":      row.TargetState,
		"status":            row.Status,
		"attempts":          row.Attempts,
		"next_at":           row.NextAt,
		"claim_until":       row.ClaimUntil,
		"last_error":        row.LastError,
		"funding_done":      row.FundingDone,
		"token_done":        row.TokenDone,
		"consume_done":      row.ConsumeDone,
		"log_done":          row.LogDone,
		"usage_done":        row.UsageDone,
		"usage_needed":      row.UsageNeeded,
		"actual_quota":      row.ActualQuota,
		"delta":             row.Delta,
		"pre_consume_state": row.PreConsumeState,
		"log_payload":       row.LogPayload,
		"updated_at":        now,
	}
}

// SaveRelayBillingSettlementClaimed is the only mutable row writer used by
// the recovery worker. A stale worker cannot overwrite a newer generation.
func SaveRelayBillingSettlementClaimed(row *RelayBillingSettlement, generation int64) (bool, error) {
	if generation <= 0 {
		return false, errors.New("relay billing settlement claim generation is invalid")
	}
	if err := validateRelayBillingSettlement(row); err != nil {
		return false, err
	}
	now := common.GetTimestamp()
	result := DB.Model(&RelayBillingSettlement{}).
		Where("id = ? AND claim_generation = ? AND claim_until > ?", row.ID, generation, now).
		Updates(relayBillingSettlementMutableUpdates(row, now))
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func ListRelayBillingSettlements(limit int, createdAfter int64) ([]*RelayBillingSettlement, error) {
	if limit <= 0 {
		limit = 100
	}
	query := DB.Where("status IN ?", relayBillingSettlementRetryableStatuses()).Where("next_at = 0 OR next_at <= ?", time.Now().Unix())
	if createdAfter > 0 {
		query = query.Where("created_at >= ?", createdAfter)
	}
	var rows []*RelayBillingSettlement
	if err := query.Order("id asc").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		if err := validateRelayBillingSettlement(row); err != nil {
			return nil, err
		}
	}
	return rows, nil
}

func ClaimRelayBillingSettlementWithGeneration(id int64, claimUntil int64, now int64) (int64, bool, error) {
	if id <= 0 {
		return 0, false, errors.New("relay billing settlement id is invalid")
	}
	if claimUntil <= now {
		return 0, false, errors.New("relay billing settlement claim lease is invalid")
	}
	var current RelayBillingSettlement
	if err := DB.Select("id, claim_generation").Where("id = ?", id).First(&current).Error; err != nil {
		return 0, false, err
	}
	expectedGeneration := current.ClaimGeneration
	result := DB.Model(&RelayBillingSettlement{}).
		Where("id = ? AND claim_generation = ? AND status IN ? AND (next_at = 0 OR next_at <= ?) AND (claim_until = 0 OR claim_until <= ?)",
			id,
			expectedGeneration,
			relayBillingSettlementRetryableStatuses(),
			now,
			now,
		).
		Updates(map[string]interface{}{
			"claim_until":      claimUntil,
			"claim_generation": gorm.Expr("claim_generation + ?", 1),
			"updated_at":       now,
		})
	if result.Error != nil {
		return 0, false, result.Error
	}
	if result.RowsAffected == 0 {
		return 0, false, nil
	}
	// The conditional update above is the CAS. Since it increments by one,
	// expectedGeneration+1 is this worker's fencing token; an unconditional
	// read here could observe a later worker's generation after lease expiry.
	return expectedGeneration + 1, true, nil
}

func relayBillingSettlementRetryableStatuses() []string {
	return []string{
		RelayBillingSettlementPending,
		RelayBillingSettlementFundingDone,
		RelayBillingSettlementFinalizing,
		RelayBillingSettlementAbandoned,
	}
}

func ClaimRelayBillingSettlement(id int64, claimUntil int64, now int64) (bool, error) {
	_, won, err := ClaimRelayBillingSettlementWithGeneration(id, claimUntil, now)
	return won, err
}

func GetRelayBillingSettlementClaimed(id, generation, now int64) (*RelayBillingSettlement, error) {
	if id <= 0 || generation <= 0 {
		return nil, errors.New("relay billing settlement claim is invalid")
	}
	var row RelayBillingSettlement
	if err := DB.Where("id = ? AND claim_generation = ? AND claim_until > ?", id, generation, now).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrRelayBillingSettlementClaimLost
		}
		return nil, err
	}
	if err := validateRelayBillingSettlement(&row); err != nil {
		return nil, err
	}
	return &row, nil
}

// FinalizeRelayBillingSettlement atomically turns a reservation into an
// immutable actual target. It also supports legacy direct callers that did
// not create a reservation first by inserting an already-finalized row.
func FinalizeRelayBillingSettlement(row *RelayBillingSettlement) (*RelayBillingSettlement, error) {
	if row == nil {
		return nil, errors.New("relay billing settlement is nil")
	}
	rowCopy := *row
	rowCopy.TargetState = RelayBillingTargetFinalized
	if err := validateRelayBillingSettlement(&rowCopy); err != nil {
		return nil, err
	}
	if rowCopy.Status == "" {
		rowCopy.Status = RelayBillingSettlementPending
	}
	now := common.GetTimestamp()
	result := &RelayBillingSettlement{}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var existing RelayBillingSettlement
		query := lockForUpdate(tx).Where("event_id = ?", rowCopy.EventID).First(&existing)
		if errors.Is(query.Error, gorm.ErrRecordNotFound) {
			rowCopy.CreatedAt = now
			rowCopy.UpdatedAt = now
			if err := tx.Create(&rowCopy).Error; err != nil {
				return err
			}
			*result = rowCopy
			return nil
		}
		if query.Error != nil {
			return query.Error
		}
		if err := validateRelayBillingSettlement(&existing); err != nil {
			return err
		}
		if err := validateRelayBillingSettlementIdentity(&existing, &rowCopy); err != nil {
			return err
		}
		switch existing.TargetState {
		case RelayBillingTargetReleased:
			return fmt.Errorf("relay billing settlement event %q was already released", rowCopy.EventID)
		case RelayBillingTargetFinalized:
			if err := validateRelayBillingSettlementPayload(&existing, &rowCopy); err != nil {
				return err
			}
			*result = existing
			return nil
		case RelayBillingTargetReserved:
			if existing.ClaimUntil > now {
				return ErrRelayBillingSettlementClaimLost
			}
		case RelayBillingTargetReleasing:
			// Release has already acquired the durable intent. The release
			// owner, or its recovery worker, must finish the refund before a
			// finalized target can be accepted.
			return ErrRelayBillingSettlementClaimLost
		default:
			return fmt.Errorf("relay billing settlement target state is invalid: %s", existing.TargetState)
		}
		updates := map[string]interface{}{
			"target_state":      RelayBillingTargetFinalized,
			"pre_consumed":      rowCopy.PreConsumed,
			"actual_quota":      rowCopy.ActualQuota,
			"delta":             rowCopy.Delta,
			"usage_needed":      rowCopy.UsageNeeded,
			"log_payload":       rowCopy.LogPayload,
			"subscription_id":   rowCopy.SubscriptionID,
			"pre_consume_state": rowCopy.PreConsumeState,
			"status":            RelayBillingSettlementPending,
			"next_at":           0,
			"claim_until":       0,
			"last_error":        "",
			"updated_at":        now,
		}
		updated := tx.Model(&RelayBillingSettlement{}).
			Where("id = ? AND target_state = ? AND (claim_until = 0 OR claim_until <= ?)", existing.ID, RelayBillingTargetReserved, now).
			Updates(updates)
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected == 0 {
			return ErrRelayBillingSettlementClaimLost
		}
		if err := tx.First(result, existing.ID).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// validateRebindWalletTokenReceipt 是 rebind 前 wallet token debit receipt 的
// 统一门禁（fail-closed）：
//   - found=false：该族 receipt 不存在，允许继续（调用方决定是否 legacy 兜底）；
//   - allowed=true：debit 已 refunded 且完整 payload 校验通过，且对应 refund
//     receipt 存在并 payload 完整匹配（user/token/amount/delta/type/applied）；
//   - allowed=false：settled/consumed（token 仍扣着），保持 (false, nil) 语义；
//   - 其余（pending/空/未知状态、payload 冲突、refund receipt 缺失/冲突、
//     DB 错误）一律返回 error：rebind 会让订阅回退二次扣减 token 或丢失退款
//     事实，禁止在证据不完整时继续。
func validateRebindWalletTokenReceipt(tx *gorm.DB, requestID string, userID, tokenID, amount int, debitQueryID, refundQueryID string) (found, allowed bool, err error) {
	var tokenReceipt SubscriptionPreConsumeRecord
	if err := lockForUpdate(tx).Where("request_id = ?", debitQueryID).First(&tokenReceipt).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, true, nil
		}
		return false, false, err
	}
	switch tokenReceipt.Status {
	case "settled", "consumed":
		// 同一 request 的 wallet token debit 仍扣着：rebind 会让订阅回退把同一笔
		// token 再扣一次，禁止。
		return true, false, nil
	case "refunded":
		if err := validateRelayTokenPreConsumeReceiptPayload(&tokenReceipt, userID, tokenID, amount); err != nil {
			return true, false, err
		}
		var refundReceipt SubscriptionPreConsumeRecord
		if err := lockForUpdate(tx).Where("request_id = ?", refundQueryID).First(&refundReceipt).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return true, false, fmt.Errorf("relay token refund receipt %q is missing for refunded wallet debit %q", refundQueryID, tokenReceipt.RequestId)
			}
			return true, false, err
		}
		if err := validateRelayTokenRefundReceiptPayload(&refundReceipt, userID, tokenID, amount); err != nil {
			return true, false, err
		}
		return true, true, nil
	default:
		return true, false, fmt.Errorf("relay token pre-consume receipt %q is in state %q and cannot be rebound", tokenReceipt.RequestId, tokenReceipt.Status)
	}
}

// RebindRelayBillingSettlementToSubscription atomically rebinds a wallet
// reservation to a subscription reservation. All of the following must hold,
// otherwise (false, nil) is returned and no side effect happens:
//   - same event identity: request_id/user_id/token_id/pre_consumed match;
//   - BillingSource == "wallet";
//   - TargetState == "reserved";
//   - PreConsumeState == "pending";
//   - FundingDone/TokenDone/ConsumeDone/LogDone/UsageDone are all false;
//   - no wallet debit receipt exists (wallet_quota_adjustment_receipts has no
//     row for RelayBillingSettlementPreConsumeWalletReceiptID(requestID));
//   - the wallet token pre-consume receipt for the same request is absent or
//     already refunded with a fully matching payload AND its refund receipt
//     exists with a fully matching payload: a still-settled/consumed token
//     debit means the wallet attempt's token side was never rolled back, and
//     rebinding would let the subscription fallback debit the token a second
//     time; a refunded debit whose refund facts are missing or corrupted
//     fails closed with a hard error (never rebound). A missing
//     source-scoped receipt falls back to the legacy unscoped receipt for
//     rows written before the namespace split; a DB read failure is a hard
//     error (fail closed), never treated as "no receipt";
//   - no release claim is active (claim_until == 0 or claim_until <= now).
//
// The claim adjudication is the settlement row state-machine CAS: this
// function locks the settlement row, reads the wallet debit receipt FOR
// UPDATE (a concurrent durable debit's receipt INSERT serializes against the
// InnoDB next-key lock on the gap, so an uncommitted debit is visible here),
// reads the wallet token pre-consume receipt FOR UPDATE, and only then runs
// the conditional UPDATE with the same guards and RowsAffected==1. Lock
// order: relay_billing_settlements(event_id) →
// wallet_quota_adjustment_receipts(request_id) →
// subscription_pre_consume_records(token debit request_id) → the same table
// (token refund request_id) → the CAS update, the same order as
// ApplyRelayBillingWalletDebitWithSettlementClaim plus the read-only token
// receipt locks; no writer of the token receipt holds the settlement row
// lock, so there is no lock cycle. Two concurrent rebind attempts cannot both
// win; a second rebind of an already rebound row returns (false, nil) because
// BillingSource is no longer wallet.
func RebindRelayBillingSettlementToSubscription(requestID string, userID, tokenID, preConsumed int) (bool, error) {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return false, errors.New("relay billing settlement request id is empty")
	}
	if userID <= 0 {
		return false, errors.New("relay billing rebind user id is invalid")
	}
	if preConsumed < 0 || preConsumed > common.MaxQuota {
		return false, errors.New("relay billing rebind quota is outside bounds")
	}
	eventID := RelayBillingSettlementEventID(requestID)
	now := common.GetTimestamp()
	rebound := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		var row RelayBillingSettlement
		query := lockForUpdate(tx).Where("event_id = ?", eventID).First(&row)
		if errors.Is(query.Error, gorm.ErrRecordNotFound) {
			// 没有行可重绑：调用方按 403 处理。
			return nil
		}
		if query.Error != nil {
			return query.Error
		}
		if err := validateRelayBillingSettlement(&row); err != nil {
			return err
		}
		// 守卫：任一条件不满足 → (false, nil)，不是错误。BillingSource 字面量
		// "wallet"/"subscription" 与 service 层 BillingSourceWallet/Subscription
		// 保持一致（model 层不能引用 service 包，relay_billing_settle.go 同款先例）。
		if row.BillingSource != "wallet" ||
			row.TargetState != RelayBillingTargetReserved ||
			row.PreConsumeState != RelayBillingPreConsumePending ||
			row.FundingDone || row.TokenDone || row.ConsumeDone || row.LogDone || row.UsageDone ||
			(row.ClaimUntil != 0 && row.ClaimUntil > now) ||
			row.UserID != userID || row.TokenID != tokenID || row.PreConsumed != preConsumed {
			return nil
		}
		var debitReceipt WalletQuotaAdjustmentReceipt
		queryErr := lockForUpdate(tx).Where("request_id = ?", RelayBillingSettlementPreConsumeWalletReceiptID(requestID)).First(&debitReceipt).Error
		if queryErr == nil {
			// 已有 wallet debit receipt（含未提交事务）：wallet 预扣真实发生或
			// 正在进行，不得重绑。
			return nil
		}
		if !errors.Is(queryErr, gorm.ErrRecordNotFound) {
			return queryErr
		}
		// 同一 request 的 wallet token pre-consume receipt 也必须已归还或不存在，
		// 否则订阅回退会把同一笔 token 再扣一次。refunded debit 必须通过完整
		// payload 校验且对应 refund receipt 存在并完整匹配，任一失败 fail-closed
		// 返回错误；settled/consumed 仍扣着 → (false, nil)。source-scoped 查询
		// 明确 not found 时按 legacy 兜底兼容命名空间拆分前的行；查询错误不得
		// 当作"不存在"（fail closed）。
		tokenDebitID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(requestID, RelayBillingSourceWallet)
		legacyTokenDebitID := RelayBillingSettlementPreConsumeTokenReceiptID(requestID)
		tokenRefundID := RelayBillingSettlementRefundTokenReceiptIDForSource(requestID, RelayBillingSourceWallet)
		if tokenDebitID == legacyTokenDebitID {
			tokenRefundID = RelayBillingSettlementRefundTokenReceiptID(requestID)
		}
		found, allowed, err := validateRebindWalletTokenReceipt(tx, requestID, userID, tokenID, preConsumed, tokenDebitID, tokenRefundID)
		if err != nil {
			return err
		}
		if !allowed {
			return nil
		}
		if !found && tokenDebitID != legacyTokenDebitID {
			found, allowed, err = validateRebindWalletTokenReceipt(tx, requestID, userID, tokenID, preConsumed, legacyTokenDebitID, RelayBillingSettlementRefundTokenReceiptID(requestID))
			if err != nil {
				return err
			}
			if !allowed {
				return nil
			}
		}
		result := tx.Model(&RelayBillingSettlement{}).
			Where("id = ? AND billing_source = ? AND target_state = ? AND pre_consume_state = ? AND funding_done = ? AND token_done = ? AND consume_done = ? AND log_done = ? AND usage_done = ? AND (claim_until = 0 OR claim_until <= ?)",
				row.ID, "wallet", RelayBillingTargetReserved, RelayBillingPreConsumePending,
				false, false, false, false, false, now).
			Updates(map[string]interface{}{
				"billing_source": "subscription",
				"updated_at":     now,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			// 条件更新未命中：行在守卫后被并发改动，视为未重绑。
			return nil
		}
		rebound = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return rebound, nil
}

// BeginRelayBillingSettlementRelease claims a reserved request for the
// request-side refund path before any wallet/subscription/token side effect is
// executed. The returned generation fences the completion write.
func BeginRelayBillingSettlementRelease(requestID string, releaseUntil int64) (int64, bool, error) {
	eventID := RelayBillingSettlementEventID(requestID)
	if eventID == "" {
		return 0, false, errors.New("relay billing settlement request id is empty")
	}
	now := common.GetTimestamp()
	if releaseUntil <= now {
		return 0, false, errors.New("relay billing release lease is invalid")
	}
	var generation int64
	err := DB.Transaction(func(tx *gorm.DB) error {
		var row RelayBillingSettlement
		if err := lockForUpdate(tx).Where("event_id = ?", eventID).First(&row).Error; err != nil {
			return err
		}
		if err := validateRelayBillingSettlement(&row); err != nil {
			return err
		}
		switch row.TargetState {
		case RelayBillingTargetReleased:
			return nil
		case RelayBillingTargetFinalized, RelayBillingTargetReleasing:
			return nil
		case RelayBillingTargetReserved:
			if row.ClaimUntil > now {
				return ErrRelayBillingSettlementClaimLost
			}
			generation = row.ClaimGeneration + 1
			result := tx.Model(&RelayBillingSettlement{}).
				Where("id = ? AND target_state = ? AND (claim_until = 0 OR claim_until <= ?)", row.ID, RelayBillingTargetReserved, now).
				Updates(map[string]interface{}{
					"target_state":     RelayBillingTargetReleasing,
					"status":           RelayBillingSettlementFinalizing,
					"next_at":          releaseUntil,
					"claim_until":      releaseUntil,
					"claim_generation": generation,
					"last_error":       "",
					"updated_at":       now,
				})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return ErrRelayBillingSettlementClaimLost
			}
			return nil
		default:
			return fmt.Errorf("relay billing settlement target state is invalid: %s", row.TargetState)
		}
	})
	if err != nil {
		return 0, false, err
	}
	return generation, generation > 0, nil
}

// BeginRelayBillingSettlementReleaseClaimed transitions a recovery worker's
// active reserved claim into the releasing state before external refunds.
func BeginRelayBillingSettlementReleaseClaimed(id, generation, releaseUntil int64) (bool, error) {
	if id <= 0 || generation <= 0 {
		return false, errors.New("relay billing release claim is invalid")
	}
	now := common.GetTimestamp()
	if releaseUntil <= now {
		return false, errors.New("relay billing release lease is invalid")
	}
	result := DB.Model(&RelayBillingSettlement{}).
		Where("id = ? AND target_state = ? AND claim_generation = ? AND claim_until > ?", id, RelayBillingTargetReserved, generation, now).
		Updates(map[string]interface{}{
			"target_state": RelayBillingTargetReleasing,
			"status":       RelayBillingSettlementFinalizing,
			"next_at":      releaseUntil,
			"claim_until":  releaseUntil,
			"last_error":   "",
			"updated_at":   now,
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// ResumeRelayBillingSettlementRelease renews a request-side release that
// already owns the durable generation. A request cannot resume a release
// claimed by another worker or a different request-side session.
func ResumeRelayBillingSettlementRelease(requestID string, generation, releaseUntil int64) (bool, error) {
	eventID := RelayBillingSettlementEventID(requestID)
	if eventID == "" || generation <= 0 {
		return false, errors.New("relay billing release resume is invalid")
	}
	now := common.GetTimestamp()
	if releaseUntil <= now {
		return false, errors.New("relay billing release lease is invalid")
	}
	result := DB.Model(&RelayBillingSettlement{}).
		Where("event_id = ? AND target_state = ? AND claim_generation = ? AND claim_until > ?",
			eventID, RelayBillingTargetReleasing, generation, now).
		Updates(map[string]interface{}{
			"next_at":     releaseUntil,
			"claim_until": releaseUntil,
			"updated_at":  now,
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// CompleteRelayBillingSettlementRelease marks a releasing intent as
// released. The generation check prevents a stale request-side owner from
// overwriting a worker that has already taken over after the release lease.
func CompleteRelayBillingSettlementRelease(requestID string, generation int64) (bool, error) {
	eventID := RelayBillingSettlementEventID(requestID)
	if eventID == "" || generation <= 0 {
		return false, errors.New("relay billing release completion is invalid")
	}
	now := common.GetTimestamp()
	result := DB.Model(&RelayBillingSettlement{}).
		Where("event_id = ? AND target_state = ? AND claim_generation = ? AND claim_until > ?",
			eventID, RelayBillingTargetReleasing, generation, now).
		Updates(map[string]interface{}{
			"target_state": RelayBillingTargetReleased,
			"status":       RelayBillingSettlementReleased,
			"next_at":      0,
			"claim_until":  0,
			"last_error":   "",
			"updated_at":   now,
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// ReleaseRelayBillingSettlementReservation is kept for legacy callers that
// already completed their external refund side effects. New callers must use
// Begin... before side effects and Complete... afterwards.
func ReleaseRelayBillingSettlementReservation(requestID string) (bool, error) {
	generation, started, err := BeginRelayBillingSettlementRelease(requestID, common.GetTimestamp()+120)
	if err != nil || !started {
		return started, err
	}
	return CompleteRelayBillingSettlementRelease(requestID, generation)
}

// ExtendRelayBillingSettlementReservation updates the pre-consumed amount of
// an open reservation after an incremental protocol (for example Realtime)
// reserves additional quota. The amount is monotonic so a stale caller cannot
// move the durable release target backwards.
func ExtendRelayBillingSettlementReservation(requestID string, preConsumed int, nextAt int64) (bool, error) {
	eventID := RelayBillingSettlementEventID(requestID)
	if eventID == "" {
		return false, errors.New("relay billing settlement request id is empty")
	}
	if preConsumed < 0 || preConsumed > common.MaxQuota {
		return false, errors.New("relay billing reservation quota is outside bounds")
	}
	now := common.GetTimestamp()
	if nextAt < now {
		nextAt = now
	}
	result := DB.Model(&RelayBillingSettlement{}).
		Where("event_id = ? AND target_state = ? AND pre_consumed <= ? AND (claim_until = 0 OR claim_until <= ?)",
			eventID, RelayBillingTargetReserved, preConsumed, now).
		Updates(map[string]interface{}{
			"pre_consumed": preConsumed,
			"next_at":      nextAt,
			"updated_at":   now,
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// MarkRelayBillingPreConsumeCompleted records that the initial token/funding
// side effects have committed. The receipt rows remain the source of truth for
// recovery; this state only tells release whether a legacy row needs the old
// unconditional compensation path.
func MarkRelayBillingPreConsumeCompleted(requestID string, subscriptionID int) (bool, error) {
	eventID := RelayBillingSettlementEventID(requestID)
	if eventID == "" {
		return false, errors.New("relay billing settlement request id is empty")
	}
	if subscriptionID < 0 {
		return false, errors.New("relay billing subscription id is invalid")
	}
	now := common.GetTimestamp()
	var marked bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		var row RelayBillingSettlement
		if err := lockForUpdate(tx).Where("event_id = ?", eventID).First(&row).Error; err != nil {
			return err
		}
		if err := validateRelayBillingSettlement(&row); err != nil {
			return err
		}
		if row.PreConsumeState == RelayBillingPreConsumeCompleted {
			if row.SubscriptionID != 0 && subscriptionID != 0 && row.SubscriptionID != subscriptionID {
				return fmt.Errorf("relay billing settlement event %q conflicts with subscription", eventID)
			}
			marked = true
			return nil
		}
		if row.PreConsumeState != RelayBillingPreConsumePending || row.TargetState != RelayBillingTargetReserved {
			return fmt.Errorf("relay billing settlement event %q is not a pending reservation", eventID)
		}
		updates := map[string]interface{}{
			"pre_consume_state": RelayBillingPreConsumeCompleted,
			"updated_at":        now,
		}
		if subscriptionID > 0 {
			if row.SubscriptionID != 0 && row.SubscriptionID != subscriptionID {
				return fmt.Errorf("relay billing settlement event %q conflicts with subscription", eventID)
			}
			updates["subscription_id"] = subscriptionID
		}
		result := tx.Model(&RelayBillingSettlement{}).
			Where("id = ? AND target_state = ? AND pre_consume_state = ?", row.ID, RelayBillingTargetReserved, RelayBillingPreConsumePending).
			Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrRelayBillingSettlementClaimLost
		}
		marked = true
		return nil
	})
	return marked, err
}

// TouchRelayBillingSettlementReservation keeps an active normal-relay
// request out of the recovery scan while its websocket is still running.
// next_at is used as the request lease because a reserved row has no phase
// work for the coordinator to execute until it is finalized or released.
func TouchRelayBillingSettlementReservation(requestID string, nextAt int64) (bool, error) {
	eventID := RelayBillingSettlementEventID(requestID)
	if eventID == "" {
		return false, errors.New("relay billing settlement request id is empty")
	}
	now := common.GetTimestamp()
	if nextAt <= now {
		return false, errors.New("relay billing reservation lease is invalid")
	}
	result := DB.Model(&RelayBillingSettlement{}).
		Where("event_id = ? AND target_state = ? AND (claim_until = 0 OR claim_until <= ?) AND (next_at = 0 OR next_at < ?)",
			eventID, RelayBillingTargetReserved, now, nextAt).
		Updates(map[string]interface{}{
			"next_at":    nextAt,
			"updated_at": now,
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// ApplyRelayBillingUsageOnce updates visible usage counters and marks the
// receipt in the same transaction. A zero-quota request still increments the
// request count when UsageNeeded is true, matching the normal relay contract.
func ApplyRelayBillingUsageOnce(id int64, quota int, needed bool) error {
	return applyRelayBillingUsageOnceClaimed(id, quota, needed, 0)
}

// ApplyRelayBillingUsageOnceClaimed updates usage counters only while the
// supplied claim generation is still active. All balance/counter writes and
// the row receipt are in one transaction; a stale writer rolls back them all.
func ApplyRelayBillingUsageOnceClaimed(id int64, quota int, needed bool, generation int64) error {
	return applyRelayBillingUsageOnceClaimed(id, quota, needed, generation)
}

func applyRelayBillingUsageOnceClaimed(id int64, quota int, needed bool, generation int64) error {
	if id <= 0 {
		return errors.New("relay billing settlement id is invalid")
	}
	if quota < 0 || quota > common.MaxQuota {
		return errors.New("relay billing usage quota is outside bounds")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var row RelayBillingSettlement
		if err := lockForUpdate(tx).First(&row, id).Error; err != nil {
			return err
		}
		if err := validateRelayBillingSettlement(&row); err != nil {
			return err
		}
		if generation > 0 && (row.ClaimGeneration != generation || row.ClaimUntil <= common.GetTimestamp()) {
			return ErrRelayBillingSettlementClaimLost
		}
		if row.UsageDone {
			return nil
		}
		if needed {
			var user User
			if err := lockForUpdate(tx).Where("id = ?", row.UserID).First(&user).Error; err != nil {
				return fmt.Errorf("load relay billing usage user: %w", err)
			}
			if user.UsedQuota < 0 || user.UsedQuota > common.MaxQuota-quota || user.RequestCount < 0 || user.RequestCount >= common.MaxQuota {
				return fmt.Errorf("relay billing usage would exceed user bounds")
			}
			if err := tx.Model(&User{}).Where("id = ?", user.Id).Updates(map[string]interface{}{
				"used_quota":    user.UsedQuota + quota,
				"request_count": user.RequestCount + 1,
			}).Error; err != nil {
				return fmt.Errorf("update relay billing user usage: %w", err)
			}
			if quota > 0 && row.ChannelID > 0 {
				var channel Channel
				if err := lockForUpdate(tx).Where("id = ?", row.ChannelID).First(&channel).Error; err != nil {
					return fmt.Errorf("load relay billing channel usage: %w", err)
				}
				if channel.UsedQuota < 0 || channel.UsedQuota > int64(^uint64(0)>>1)-int64(quota) {
					return errors.New("relay billing channel usage is outside bounds")
				}
				if err := tx.Model(&Channel{}).Where("id = ?", channel.Id).
					Update("used_quota", channel.UsedQuota+int64(quota)).Error; err != nil {
					return fmt.Errorf("update relay billing channel usage: %w", err)
				}
			}
		}
		query := tx.Model(&RelayBillingSettlement{}).Where("id = ?", id)
		if generation > 0 {
			query = query.Where("claim_generation = ? AND claim_until > ?", generation, common.GetTimestamp())
		}
		result := query.Updates(map[string]interface{}{
			"usage_done": true,
			"updated_at": common.GetTimestamp(),
		})
		if result.Error != nil {
			return result.Error
		}
		if generation > 0 && result.RowsAffected == 0 {
			return ErrRelayBillingSettlementClaimLost
		}
		return nil
	})
}
