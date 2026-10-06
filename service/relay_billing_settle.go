// LOCAL-ONLY: wallet 本地durable计费结算 (2026-09-10)
package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/desktopgrant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
)

const (
	relayBillingSettleMaxAttempts    = 12
	relayBillingSettleBaseDelay      = 30 * time.Second
	relayBillingSettleMaxDelay       = 15 * time.Minute
	relayBillingSettleScanLimit      = 200
	relayBillingSettleClaimLease     = 2 * time.Minute
	relayBillingReservationGrace     = 30 * time.Minute
	relayBillingReservationHeartbeat = 1 * time.Minute
	relayBillingSettleLoopPeriod     = 15 * time.Second
)

var relayBillingSettlementLoopOnce sync.Once

// CanUseRelayBillingSettlement reports whether a request has enough stable
// identity to be recovered after its HTTP process exits. Test doubles and
// legacy direct callers without RequestId retain the old in-request path.
func CanUseRelayBillingSettlement(info *relaycommon.RelayInfo) bool {
	requestID := ""
	if info != nil {
		requestID = strings.TrimSpace(info.RequestId)
	}
	// The request id is reused by the subscription receipt and consume-log
	// receipt, both of which are varchar(64). Refuse oversized identities here
	// instead of creating a row that the recovery worker can never finalize.
	return info != nil && info.Billing != nil && !info.ForcePreConsume && info.UserId > 0 &&
		requestID != "" && len(requestID) <= 64
}

func relayBillingChannelID(info *relaycommon.RelayInfo) int {
	if info == nil || info.ChannelMeta == nil {
		return 0
	}
	return info.ChannelMeta.ChannelId
}

func relayBillingSource(info *relaycommon.RelayInfo) string {
	if info == nil || strings.TrimSpace(info.BillingSource) == "" {
		return BillingSourceWallet
	}
	return info.BillingSource
}

func relayBillingInfoForLog(info *relaycommon.RelayInfo, actualQuota int) *relaycommon.RelayInfo {
	if info == nil || info.Billing == nil || relayBillingSource(info) != BillingSourceSubscription {
		return info
	}
	// Generate*OtherInfo normally sees SubscriptionPostDelta after Settle.
	// Build a shallow copy with the immutable final delta so the recovery
	// payload is complete before any funding mutation starts.
	copyInfo := *info
	copyInfo.SubscriptionPostDelta += int64(actualQuota - info.Billing.GetPreConsumedQuota())
	return &copyInfo
}

// RelayBillingInfoForLog returns the pre-settlement view used to build a
// durable log payload. Subscription logs need the final delta even though the
// funding mutation has not run yet.
func RelayBillingInfoForLog(info *relaycommon.RelayInfo, actualQuota int) *relaycommon.RelayInfo {
	return relayBillingInfoForLog(info, actualQuota)
}

// ensureRelayBillingReservation persists the pre-consume obligation before
// PreConsumeBilling returns. Actual usage is intentionally unknown here.
func ensureRelayBillingReservation(info *relaycommon.RelayInfo) (*model.RelayBillingSettlement, error) {
	if !CanUseRelayBillingSettlement(info) {
		return nil, errors.New("relay billing settlement context is not durable")
	}
	return createRelayBillingReservation(info, info.Billing.GetPreConsumedQuota(), relayBillingSource(info), info.SubscriptionId)
}

// ensureRelayBillingReservationForSession creates the durable intent after
// funding selection but before BillingSession.preConsume performs any token or
// funding mutation. SubscriptionID may be zero at this point: the subscription
// pre-consume receipt is itself the atomic source of truth and is bound later by
// finalization once the selected subscription is known.
func ensureRelayBillingReservationForSession(info *relaycommon.RelayInfo, session *BillingSession, plannedQuota int) (*model.RelayBillingSettlement, error) {
	if info == nil || session == nil || session.funding == nil {
		return nil, errors.New("relay billing session is incomplete")
	}
	if !CanUseRelayBillingSettlement(info) {
		return nil, errors.New("relay billing settlement context is not durable")
	}
	subscriptionID := info.SubscriptionId
	if subscription, ok := session.funding.(*SubscriptionFunding); ok {
		subscriptionID = subscription.subscriptionId
	}
	return createRelayBillingReservation(info, plannedQuota, session.funding.Source(), subscriptionID)
}

func createRelayBillingReservation(info *relaycommon.RelayInfo, preConsumed int, billingSource string, subscriptionID int) (*model.RelayBillingSettlement, error) {
	if info == nil || strings.TrimSpace(info.RequestId) == "" {
		return nil, errors.New("relay billing settlement context is not durable")
	}
	if preConsumed < 0 || preConsumed > common.MaxQuota {
		return nil, fmt.Errorf("relay billing pre-consumed quota is outside billing bounds: %d", preConsumed)
	}
	if strings.TrimSpace(billingSource) == "" {
		return nil, errors.New("relay billing source is empty")
	}
	now := time.Now().Unix()
	return model.CreateRelayBillingSettlement(&model.RelayBillingSettlement{
		EventID:         model.RelayBillingSettlementEventID(info.RequestId),
		RequestID:       strings.TrimSpace(info.RequestId),
		UserID:          info.UserId,
		ChannelID:       relayBillingChannelID(info),
		TokenID:         info.TokenId,
		SubscriptionID:  subscriptionID,
		BillingSource:   billingSource,
		IsPlayground:    info.IsPlayground,
		IsDesktop:       info.IsDesktopDirect,
		DesktopOpID:     strings.TrimSpace(info.DesktopOperationID),
		PreConsumed:     preConsumed,
		ActualQuota:     0,
		Delta:           0,
		PreConsumeState: model.RelayBillingPreConsumePending,
		TargetState:     model.RelayBillingTargetReserved,
		Status:          model.RelayBillingSettlementPending,
		NextAt:          now + int64(relayBillingReservationGrace/time.Second),
	})
}

func prepareRelayBillingSettlement(info *relaycommon.RelayInfo, actualQuota int, usageNeeded bool, params model.RecordConsumeLogParams) (*model.RelayBillingSettlement, error) {
	if !CanUseRelayBillingSettlement(info) {
		return nil, errors.New("relay billing settlement context is not durable")
	}
	if actualQuota < 0 || actualQuota > common.MaxQuota {
		return nil, fmt.Errorf("relay billing actual quota is outside bounds: %d", actualQuota)
	}
	preConsumed := info.Billing.GetPreConsumedQuota()
	if preConsumed < 0 || preConsumed > common.MaxQuota {
		return nil, fmt.Errorf("relay billing pre-consumed quota is outside bounds: %d", preConsumed)
	}
	payload, err := common.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("marshal relay billing log payload: %w", err)
	}
	preConsumeState := ""
	if info.RelayBillingSettlementPrepared {
		preConsumeState = model.RelayBillingPreConsumeCompleted
	}
	row := &model.RelayBillingSettlement{
		EventID:         model.RelayBillingSettlementEventID(info.RequestId),
		RequestID:       strings.TrimSpace(info.RequestId),
		UserID:          info.UserId,
		ChannelID:       relayBillingChannelID(info),
		TokenID:         info.TokenId,
		SubscriptionID:  info.SubscriptionId,
		BillingSource:   relayBillingSource(info),
		IsPlayground:    info.IsPlayground,
		IsDesktop:       info.IsDesktopDirect,
		DesktopOpID:     strings.TrimSpace(info.DesktopOperationID),
		PreConsumed:     preConsumed,
		ActualQuota:     actualQuota,
		Delta:           actualQuota - preConsumed,
		PreConsumeState: preConsumeState,
		TargetState:     model.RelayBillingTargetFinalized,
		Status:          model.RelayBillingSettlementPending,
		UsageNeeded:     usageNeeded,
		LogPayload:      string(payload),
	}
	return model.FinalizeRelayBillingSettlement(row)
}

// SettleRelayBilling wraps the in-request settlement with a durable
// coordinator. The fast BillingSession retry is retained, while every
// irreversible step also has an event receipt that a later worker can replay.
func SettleRelayBilling(ctx *gin.Context, info *relaycommon.RelayInfo, actualQuota int, usageNeeded bool, params model.RecordConsumeLogParams) error {
	if !CanUseRelayBillingSettlement(info) {
		return SettleBilling(ctx, info, actualQuota)
	}
	params.RequestId = strings.TrimSpace(info.RequestId)
	if err := ReconcileRelayBillingReservationExtensionsForSettlement(ctx, info, actualQuota); err != nil {
		return err
	}
	row, err := prepareRelayBillingSettlement(info, actualQuota, usageNeeded, params)
	if err != nil {
		return err
	}
	info.RelayBillingSettlementPrepared = true
	if row.Status == model.RelayBillingSettlementDone {
		return nil
	}
	settleErr := SettleBilling(ctx, info, actualQuota)
	processErr := processRelayBillingSettlement(context.Background(), row.ID)
	if settleErr != nil {
		if processErr != nil && !errors.Is(processErr, model.ErrRelayBillingSettlementClaimLost) {
			common.SysError(fmt.Sprintf("persist relay billing failure event=%s: %s", row.EventID, processErr.Error()))
		}
		return settleErr
	}
	if processErr != nil {
		return processErr
	}
	return nil
}

// ReleaseUnfinalizedRelayBillingReservation closes a prepared intent only when
// it is still reserved. A finalized row belongs to the durable settlement
// worker, even if the request-side BillingSession later reports a failure.
func ReleaseUnfinalizedRelayBillingReservation(info *relaycommon.RelayInfo) error {
	if info == nil || !info.RelayBillingSettlementPrepared {
		return nil
	}
	requestID := strings.TrimSpace(info.RequestId)
	if requestID == "" {
		return nil
	}
	released, err := model.ReleaseRelayBillingSettlementReservation(requestID)
	if err != nil {
		return err
	}
	if released {
		return nil
	}
	row, err := model.GetRelayBillingSettlementByEventID(model.RelayBillingSettlementEventID(requestID))
	if err != nil {
		return err
	}
	switch row.TargetState {
	case model.RelayBillingTargetFinalized, model.RelayBillingTargetReleasing, model.RelayBillingTargetReleased:
		return nil
	case model.RelayBillingTargetReserved:
		return fmt.Errorf("relay billing reservation is still owned by another worker")
	default:
		return fmt.Errorf("relay billing reservation has invalid target state: %s", row.TargetState)
	}
}

// RelayBillingReservationIsReserved reports whether a prepared intent still
// owns a refundable reservation. Once the target is finalized, the durable
// coordinator owns the obligation even if the in-request session has not yet
// committed its first funding step.
func RelayBillingReservationIsReserved(info *relaycommon.RelayInfo) (bool, error) {
	if info == nil || !info.RelayBillingSettlementPrepared {
		return true, nil
	}
	requestID := strings.TrimSpace(info.RequestId)
	if requestID == "" {
		return true, nil
	}
	row, err := model.GetRelayBillingSettlementByEventID(model.RelayBillingSettlementEventID(requestID))
	if err != nil {
		return false, err
	}
	return row.TargetState == model.RelayBillingTargetReserved, nil
}

// ExtendRelayBillingReservation persists an incremental pre-consume target
// while the durable intent is still refundable. It is a no-op for legacy or
// non-prepared test callers.
func ExtendRelayBillingReservation(info *relaycommon.RelayInfo) error {
	if info == nil || !info.RelayBillingSettlementPrepared || info.Billing == nil {
		return nil
	}
	requestID := strings.TrimSpace(info.RequestId)
	if requestID == "" {
		return nil
	}
	preConsumed := info.Billing.GetPreConsumedQuota()
	if preConsumed < 0 || preConsumed > common.MaxQuota {
		return fmt.Errorf("relay billing reservation quota is outside bounds: %d", preConsumed)
	}
	updated, err := model.ExtendRelayBillingSettlementReservation(
		requestID,
		preConsumed,
		time.Now().Add(relayBillingReservationGrace).Unix(),
	)
	if err != nil {
		return err
	}
	if updated {
		return nil
	}
	row, err := model.GetRelayBillingSettlementByEventID(model.RelayBillingSettlementEventID(requestID))
	if err != nil {
		return err
	}
	if row.TargetState == model.RelayBillingTargetReserved && row.PreConsumed >= preConsumed {
		return nil
	}
	return fmt.Errorf("relay billing reservation cannot be extended in target state %s", row.TargetState)
}

// ProcessPendingRelayBillingSettlements is independent from task billing: a
// normal completion/chat request has no Task row and must not be synthesized
// merely to obtain a retry candidate.
func ProcessPendingRelayBillingSettlements(ctx context.Context) {
	ProcessPendingRelayBillingReservationExtensions(ctx)
	// Pending rows are durable accounting obligations. Do not age them out of
	// the scan: an outage longer than the normal retention window must not turn
	// a reserved charge into an unrecoverable orphan.
	rows, err := model.ListRelayBillingSettlements(relayBillingSettleScanLimit, 0)
	if err != nil {
		logger.LogError(ctx, "list relay billing settlements: "+err.Error())
		return
	}
	for _, row := range rows {
		if row == nil {
			continue
		}
		now := time.Now().Unix()
		generation, won, claimErr := model.ClaimRelayBillingSettlementWithGeneration(row.ID, now+int64(relayBillingSettleClaimLease/time.Second), now)
		if claimErr != nil {
			logger.LogWarn(ctx, fmt.Sprintf("claim relay billing settlement id=%d: %s", row.ID, claimErr.Error()))
			continue
		}
		if !won {
			continue
		}
		if err := processRelayBillingSettlement(ctx, row.ID, generation); err != nil {
			logger.LogWarn(ctx, fmt.Sprintf("relay billing settlement retry id=%d: %s", row.ID, err.Error()))
		}
	}
}

// StartRelayBillingSettlementLoop runs independently of task polling and
// UPDATE_TASK/master election. Every node that accepts normal relay traffic
// therefore has a local recovery worker; claim fencing makes duplicates safe.
func StartRelayBillingSettlementLoop() {
	relayBillingSettlementLoopOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(relayBillingSettleLoopPeriod)
			defer ticker.Stop()
			for range ticker.C {
				ProcessPendingRelayBillingSettlements(context.Background())
			}
		}()
	})
}

// RelayBillingReservationHeartbeatInterval is the interval used by active
// Realtime connections to renew their durable reservation lease.
func RelayBillingReservationHeartbeatInterval() time.Duration {
	return relayBillingReservationHeartbeat
}

// TouchRelayBillingReservation renews an active request's reservation lease.
// A finalized/releasing/released row is an ownership change, not a transient
// heartbeat miss, and is returned to the caller so it cannot reserve more
// quota against a row the recovery worker now owns.
func TouchRelayBillingReservation(info *relaycommon.RelayInfo) error {
	if info == nil || !info.RelayBillingSettlementPrepared {
		return nil
	}
	requestID := strings.TrimSpace(info.RequestId)
	if requestID == "" {
		return nil
	}
	nextAt := time.Now().Add(relayBillingReservationGrace).Unix()
	updated, err := model.TouchRelayBillingSettlementReservation(requestID, nextAt)
	if err != nil {
		return err
	}
	if updated {
		if _, err := model.TouchRelayBillingReservationExtensions(requestID, nextAt); err != nil {
			return err
		}
		return nil
	}
	row, err := model.GetRelayBillingSettlementByEventID(model.RelayBillingSettlementEventID(requestID))
	if err != nil {
		return err
	}
	if row.TargetState == model.RelayBillingTargetReserved && row.NextAt >= nextAt {
		if _, err := model.TouchRelayBillingReservationExtensions(requestID, nextAt); err != nil {
			return err
		}
		return nil
	}
	return fmt.Errorf("relay billing reservation is no longer active: target=%s status=%s", row.TargetState, row.Status)
}

func processRelayBillingSettlement(ctx context.Context, id int64, claimedGeneration ...int64) error {
	generation := int64(0)
	if len(claimedGeneration) > 0 {
		generation = claimedGeneration[0]
	}
	if generation <= 0 {
		current, readErr := model.GetRelayBillingSettlement(id)
		if readErr == nil && (current.Status == model.RelayBillingSettlementDone || current.Status == model.RelayBillingSettlementReleased || current.TargetState == model.RelayBillingTargetReleased) {
			return nil
		}
		now := time.Now().Unix()
		var won bool
		var err error
		generation, won, err = model.ClaimRelayBillingSettlementWithGeneration(id, now+int64(relayBillingSettleClaimLease/time.Second), now)
		if err != nil {
			return err
		}
		if !won {
			current, readErr := model.GetRelayBillingSettlement(id)
			if readErr != nil {
				return fmt.Errorf("relay billing settlement claim lost: %w", model.ErrRelayBillingSettlementClaimLost)
			}
			return relayBillingSettlementClaimLossResult(current)
		}
	}

	row, err := model.GetRelayBillingSettlementClaimed(id, generation, time.Now().Unix())
	if err != nil {
		return err
	}
	if row.Status == model.RelayBillingSettlementDone || row.Status == model.RelayBillingSettlementReleased || row.TargetState == model.RelayBillingTargetReleased {
		return nil
	}
	if row.TargetState == model.RelayBillingTargetReserved {
		releaseUntil := time.Now().Add(relayBillingSettleClaimLease).Unix()
		started, err := model.BeginRelayBillingSettlementReleaseClaimed(row.ID, generation, releaseUntil)
		if err != nil {
			return err
		}
		if !started {
			return model.ErrRelayBillingSettlementClaimLost
		}
		row.TargetState = model.RelayBillingTargetReleasing
	}
	if row.TargetState == model.RelayBillingTargetReleasing {
		if err := releaseRelayBillingReservation(ctx, row); err != nil {
			return scheduleRelayBillingRetry(row, model.RelayBillingSettlementFinalizing, err, generation)
		}
		released, err := model.CompleteRelayBillingSettlementRelease(row.RequestID, generation)
		if err != nil {
			return err
		}
		if !released {
			return model.ErrRelayBillingSettlementClaimLost
		}
		return nil
	}
	if row.TargetState != model.RelayBillingTargetFinalized {
		return fmt.Errorf("relay billing settlement target is not finalized: %s", row.TargetState)
	}

	if !row.FundingDone {
		if err := applyRelayBillingFunding(ctx, row); err != nil {
			return scheduleRelayBillingRetry(row, model.RelayBillingSettlementPending, err, generation)
		}
		row.FundingDone = true
		row.ConsumeDone = true
		row.Status = model.RelayBillingSettlementFundingDone
		row.LastError = ""
		won, err := model.SaveRelayBillingSettlementClaimed(row, generation)
		if err != nil {
			return err
		}
		if !won {
			return fmt.Errorf("relay billing token phase fenced: %w", model.ErrRelayBillingSettlementClaimLost)
		}
	}

	if !row.TokenDone {
		if err := applyRelayBillingToken(ctx, row); err != nil {
			return scheduleRelayBillingRetry(row, model.RelayBillingSettlementFundingDone, err, generation)
		}
		row.TokenDone = true
		row.Status = model.RelayBillingSettlementFinalizing
		row.LastError = ""
		won, err := model.SaveRelayBillingSettlementClaimed(row, generation)
		if err != nil {
			return err
		}
		if !won {
			return fmt.Errorf("relay billing log phase fenced: %w", model.ErrRelayBillingSettlementClaimLost)
		}
	}

	if !row.LogDone {
		if err := recordRelayBillingLog(row); err != nil {
			return scheduleRelayBillingRetry(row, model.RelayBillingSettlementFinalizing, err, generation)
		}
		row.LogDone = true
		row.Status = model.RelayBillingSettlementFinalizing
		row.LastError = ""
		won, err := model.SaveRelayBillingSettlementClaimed(row, generation)
		if err != nil {
			return err
		}
		if !won {
			return model.ErrRelayBillingSettlementClaimLost
		}
	}

	if !row.UsageDone {
		if err := model.ApplyRelayBillingUsageOnceClaimed(row.ID, row.ActualQuota, row.UsageNeeded, generation); err != nil {
			return scheduleRelayBillingRetry(row, model.RelayBillingSettlementFinalizing, err, generation)
		}
		row.UsageDone = true
	}

	row.Status = model.RelayBillingSettlementDone
	row.LastError = ""
	row.NextAt = 0
	row.ClaimUntil = 0
	won, err := model.SaveRelayBillingSettlementClaimed(row, generation)
	if err != nil {
		return err
	}
	if !won {
		return fmt.Errorf("relay billing done phase fenced: %w", model.ErrRelayBillingSettlementClaimLost)
	}
	return nil
}

// relayBillingSettlementClaimLossResult closes the request-side race where a
// recovery worker completes the durable row after the initial read but before
// the request thread can claim it. A terminal row is already accounted for;
// only a still-open row should surface a claim-lost error to the caller.
func relayBillingSettlementClaimLossResult(row *model.RelayBillingSettlement) error {
	if row == nil {
		return fmt.Errorf("relay billing settlement claim lost: %w", model.ErrRelayBillingSettlementClaimLost)
	}
	if row.Status == model.RelayBillingSettlementDone ||
		row.Status == model.RelayBillingSettlementReleased ||
		row.TargetState == model.RelayBillingTargetReleased {
		return nil
	}
	return fmt.Errorf("relay billing settlement claim unavailable status=%s target=%s next_at=%d claim_until=%d generation=%d: %w", row.Status, row.TargetState, row.NextAt, row.ClaimUntil, row.ClaimGeneration, model.ErrRelayBillingSettlementClaimLost)
}

func releaseRelayBillingReservation(ctx context.Context, row *model.RelayBillingSettlement) error {
	if row == nil {
		return errors.New("relay billing settlement row is nil")
	}
	if row.PreConsumed < 0 || row.PreConsumed > common.MaxQuota {
		return fmt.Errorf("relay billing reservation quota is outside bounds: %d", row.PreConsumed)
	}
	var releaseErrs []error
	if err := rollbackRelayBillingReservationExtensionsForRelease(ctx, row.RequestID); err != nil {
		return err
	}
	refreshed, err := model.GetRelayBillingSettlementByEventID(model.RelayBillingSettlementEventID(row.RequestID))
	if err != nil {
		return err
	}
	*row = *refreshed
	if row.PreConsumed > 0 {
		legacy := row.PreConsumeState == ""
		switch row.BillingSource {
		case BillingSourceSubscription:
			var err error
			if legacy {
				err = model.RefundSubscriptionPreConsume(row.RequestID)
			} else {
				err = model.RefundRelayPreConsumedSubscription(row.RequestID)
			}
			if err != nil {
				releaseErrs = append(releaseErrs, err)
			}
		case BillingSourceWallet, "":
			if row.IsDesktop {
				reservation := desktopgrant.QuotaReservation{
					UserID:      strconv.Itoa(row.UserID),
					OperationID: row.DesktopOpID,
					Units:       int64(row.PreConsumed),
				}
				if err := (desktopgrant.DatabaseQuotaLedger{}).Refund(ctx, reservation); err != nil {
					releaseErrs = append(releaseErrs, err)
				}
			} else if legacy {
				if err := model.IdempotentIncreaseUserQuota(
					model.RelayBillingSettlementRefundWalletReceiptID(row.RequestID),
					row.UserID,
					row.PreConsumed,
				); err != nil {
					releaseErrs = append(releaseErrs, err)
				}
			} else if err := model.RefundRelayPreConsumedWallet(row.RequestID, row.UserID, row.PreConsumed); err != nil {
				releaseErrs = append(releaseErrs, err)
			}
		default:
			releaseErrs = append(releaseErrs, fmt.Errorf("unsupported relay billing source: %s", row.BillingSource))
		}
	}
	if row.PreConsumed > 0 && row.TokenID > 0 && !row.IsPlayground {
		token, err := model.GetTokenById(row.TokenID)
		if err != nil {
			releaseErrs = append(releaseErrs, err)
		} else if token == nil || strings.TrimSpace(token.Key) == "" {
			releaseErrs = append(releaseErrs, errors.New("relay token key is unavailable for reservation release"))
		} else if row.PreConsumeState == "" {
			if err := model.ApplyTaskTokenDeltaWithReceipt(
				model.RelayBillingSettlementRefundTokenReceiptID(row.RequestID),
				row.UserID,
				row.TokenID,
				token.Key,
				int64(row.PreConsumed),
				0,
				-row.PreConsumed,
			); err != nil {
				releaseErrs = append(releaseErrs, err)
			}
		} else if err := model.RefundRelayPreConsumedToken(
			row.RequestID,
			row.BillingSource,
			row.UserID,
			row.TokenID,
			token.Key,
			row.PreConsumed,
		); err != nil {
			releaseErrs = append(releaseErrs, err)
		}
	}
	return errors.Join(releaseErrs...)
}

func applyRelayBillingFunding(ctx context.Context, row *model.RelayBillingSettlement) error {
	if row == nil {
		return errors.New("relay billing settlement row is nil")
	}
	switch row.BillingSource {
	case BillingSourceSubscription:
		if row.SubscriptionID <= 0 {
			return errors.New("relay subscription settlement id is missing")
		}
		hasExtension, err := model.HasActiveRelayBillingReservationExtension(row.RequestID, row.PreConsumed)
		if err != nil {
			return err
		}
		if hasExtension {
			return model.ApplyRelayBillingFinalSubscriptionDeltaWithReceipt(
				row.RequestID,
				row.UserID,
				row.SubscriptionID,
				row.ActualQuota-row.PreConsumed,
			)
		}
		return model.SettleSubscriptionWithReceipt(row.RequestID, row.UserID, row.SubscriptionID, int64(row.PreConsumed), int64(row.ActualQuota))
	case BillingSourceWallet, "":
		if row.IsDesktop {
			if row.PreConsumed <= 0 {
				return nil
			}
			if strings.TrimSpace(row.DesktopOpID) == "" {
				return errors.New("relay desktop settlement operation id is missing")
			}
			reservation := desktopgrant.QuotaReservation{
				UserID:      strconv.Itoa(row.UserID),
				OperationID: row.DesktopOpID,
				Units:       int64(row.PreConsumed),
			}
			return (desktopgrant.DatabaseQuotaLedger{}).Settle(ctx, reservation, int64(row.ActualQuota))
		}
		return model.SettleWalletQuotaAndAffiliate(
			row.UserID,
			row.Delta,
			row.ActualQuota,
			walletConsumeEventID(row.RequestID),
		)
	default:
		return fmt.Errorf("unsupported relay billing source: %s", row.BillingSource)
	}
}

func applyRelayBillingToken(ctx context.Context, row *model.RelayBillingSettlement) error {
	if row == nil || row.TokenID <= 0 || row.IsPlayground {
		return nil
	}
	receiptID := model.RelayBillingSettlementTokenReceiptID(row.RequestID)
	if receiptID == "" {
		return errors.New("relay token settlement receipt id is empty")
	}
	tokenKey := ""
	if row.Delta != 0 {
		token, err := model.GetTokenById(row.TokenID)
		if err != nil {
			return err
		}
		if token == nil || token.Key == "" {
			return errors.New("relay token key is unavailable")
		}
		tokenKey = token.Key
	}
	return model.ApplyTaskTokenDeltaWithReceipt(
		receiptID,
		row.UserID,
		row.TokenID,
		tokenKey,
		int64(row.PreConsumed),
		int64(row.ActualQuota),
		row.Delta,
	)
}

func recordRelayBillingLog(row *model.RelayBillingSettlement) error {
	if row == nil || strings.TrimSpace(row.LogPayload) == "" {
		return errors.New("relay billing log payload is empty")
	}
	var payload model.RecordConsumeLogParams
	if err := common.Unmarshal([]byte(row.LogPayload), &payload); err != nil {
		return fmt.Errorf("decode relay billing log payload: %w", err)
	}
	payload.RequestId = row.RequestID
	return model.RecordTaskBillingLogSync(model.RecordTaskBillingLogParams{
		UserId:            row.UserID,
		LogType:           model.LogTypeConsume,
		Content:           payload.Content,
		ChannelId:         payload.ChannelId,
		ModelName:         payload.ModelName,
		Quota:             payload.Quota,
		TokenId:           payload.TokenId,
		Group:             payload.Group,
		Other:             payload.Other,
		PromptTokens:      payload.PromptTokens,
		CompletionTokens:  payload.CompletionTokens,
		UseTimeSeconds:    payload.UseTimeSeconds,
		IsStream:          payload.IsStream,
		UpstreamRequestId: payload.UpstreamRequestId,
		RequestId:         payload.RequestId,
	})
}

func scheduleRelayBillingRetry(row *model.RelayBillingSettlement, phase string, cause error, generation int64) error {
	if row == nil || cause == nil {
		return cause
	}
	if row.Attempts < relayBillingSettleMaxAttempts {
		row.Attempts++
	}
	row.LastError = cause.Error()
	row.ClaimUntil = 0
	if row.FundingDone || phase == model.RelayBillingSettlementFundingDone || phase == model.RelayBillingSettlementFinalizing {
		if row.FundingDone {
			row.Status = model.RelayBillingSettlementFundingDone
		} else {
			row.Status = phase
		}
	} else {
		row.Status = model.RelayBillingSettlementPending
	}
	delay := relayBillingSettleBaseDelay * time.Duration(1<<minRelayBillingShift(row.Attempts-1))
	if delay > relayBillingSettleMaxDelay {
		delay = relayBillingSettleMaxDelay
	}
	if row.Attempts >= relayBillingSettleMaxAttempts {
		// Keep the obligation in the normal scan set after the alert threshold.
		// A transient outage must not turn a committed charge into an orphan.
		delay = relayBillingSettleMaxDelay
		common.SysError(fmt.Sprintf("CRITICAL: relay billing settlement retry threshold reached event=%s attempts=%d last_err=%s; requeued", row.EventID, row.Attempts, row.LastError))
	}
	row.NextAt = time.Now().Add(delay).Unix()
	won, err := model.SaveRelayBillingSettlementClaimed(row, generation)
	if err != nil {
		return err
	}
	if !won {
		return model.ErrRelayBillingSettlementClaimLost
	}
	return cause
}

func minRelayBillingShift(value int) int {
	if value < 0 {
		return 0
	}
	if value > 10 {
		return 10
	}
	return value
}
