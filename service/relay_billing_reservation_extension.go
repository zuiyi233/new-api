// LOCAL-ONLY: wallet 本地durable realtime计费扩展 (2026-09-10)
package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/desktopgrant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"gorm.io/gorm"
)

const relayBillingReservationExtensionLimit = 200

func durableRealtimeReservationEnabled(session *BillingSession) bool {
	if session == nil || session.relayInfo == nil || session.funding == nil {
		return false
	}
	return session.relayInfo.RelayBillingSettlementPrepared &&
		strings.TrimSpace(session.relayInfo.RequestId) != ""
}

func newRelayBillingReservationExtension(info *relaycommon.RelayInfo, funding FundingSource, baseQuota, targetQuota int) (*model.RelayBillingReservationExtension, error) {
	if info == nil || funding == nil {
		return nil, errors.New("relay billing reservation extension context is incomplete")
	}
	requestID := strings.TrimSpace(info.RequestId)
	extensionID := model.RelayBillingReservationExtensionID(requestID, baseQuota, targetQuota)
	if extensionID == "" {
		return nil, errors.New("relay billing reservation extension identity is invalid")
	}
	row := &model.RelayBillingReservationExtension{
		ExtensionID:           extensionID,
		RequestID:             requestID,
		UserID:                info.UserId,
		TokenID:               info.TokenId,
		BillingSource:         funding.Source(),
		IsPlayground:          info.IsPlayground,
		IsDesktop:             info.IsDesktopDirect,
		DesktopGrantJTI:       strings.TrimSpace(info.DesktopGrantJTI),
		DesktopOperationID:    strings.TrimSpace(info.DesktopOperationID),
		DesktopDeviceID:       strings.TrimSpace(info.DesktopDeviceID),
		DesktopInstallationID: strings.TrimSpace(info.DesktopInstallationID),
		DesktopClientType:     strings.TrimSpace(info.DesktopClientType),
		BaseQuota:             baseQuota,
		TargetQuota:           targetQuota,
		Delta:                 targetQuota - baseQuota,
	}
	if subscription, ok := funding.(*SubscriptionFunding); ok {
		row.SubscriptionID = subscription.subscriptionId
	}
	return row, nil
}

// reserveDurableRelayBillingExtension persists and executes one cumulative
// realtime extension. It is called while BillingSession.mu is held.
func (s *BillingSession) reserveDurableRelayBillingExtension(targetQuota, delta int) error {
	if !durableRealtimeReservationEnabled(s) {
		return nil
	}
	baseQuota := s.preConsumedQuota
	row, err := newRelayBillingReservationExtension(s.relayInfo, s.funding, baseQuota, targetQuota)
	if err != nil {
		return err
	}
	row, err = model.CreateRelayBillingReservationExtension(row)
	if err != nil {
		return err
	}
	if row.Status == model.RelayBillingReservationExtensionReleased {
		return fmt.Errorf("relay billing reservation extension %q was released", row.ExtensionID)
	}
	if err := advanceRelayBillingReservationExtension(context.Background(), row, s); err != nil {
		rollbackErr := rollbackRelayBillingReservationExtension(context.Background(), row)
		if rollbackErr != nil {
			return errors.Join(err, fmt.Errorf("rollback realtime reservation extension: %w", rollbackErr))
		}
		if desktop, ok := fundingDesktopSession(s); ok {
			desktop.reservation.Units = int64(baseQuota)
			desktop.reservation.AlreadyDone = false
		}
		return err
	}
	_ = delta // delta is part of row.TargetQuota-row.BaseQuota; retain the caller contract.
	return nil
}

func extensionTokenKey(row *model.RelayBillingReservationExtension) (string, error) {
	if row == nil || row.IsPlayground || row.TokenID <= 0 {
		return "", nil
	}
	token, err := model.GetTokenById(row.TokenID)
	if err != nil {
		return "", err
	}
	if token == nil || strings.TrimSpace(token.Key) == "" {
		return "", errors.New("relay billing reservation extension token key is unavailable")
	}
	return token.Key, nil
}

func applyRelayBillingReservationExtensionFunding(ctx context.Context, row *model.RelayBillingReservationExtension, session *BillingSession) error {
	if row == nil {
		return errors.New("relay billing reservation extension is nil")
	}
	if row.IsDesktop {
		if row.DesktopOperationID == "" || row.DesktopGrantJTI == "" || row.DesktopDeviceID == "" || row.DesktopInstallationID == "" || row.DesktopClientType == "" {
			return errors.New("relay desktop reservation extension identity is incomplete")
		}
		var reservation desktopgrant.QuotaReservation
		var err error
		if desktop, ok := fundingDesktopSession(session); ok {
			reservation, err = desktop.reserve(ctx, int64(row.TargetQuota))
			if err == nil {
				desktop.reservation = reservation
			}
		} else {
			reservation, err = (desktopgrant.DatabaseQuotaLedger{}).ReserveWithIdentity(
				ctx,
				fmt.Sprintf("%d", row.UserID),
				row.DesktopGrantJTI,
				row.DesktopOperationID,
				row.DesktopDeviceID,
				row.DesktopInstallationID,
				row.DesktopClientType,
				int64(row.TargetQuota),
			)
		}
		if err != nil {
			return err
		}
		if reservation.Units != int64(row.TargetQuota) {
			return errors.New("relay desktop reservation extension target mismatch")
		}
		return nil
	}
	switch row.BillingSource {
	case BillingSourceWallet:
		return model.ApplyWalletQuotaDeltaWithReceipt(
			model.RelayBillingReservationExtensionWalletReceiptID(row.ExtensionID),
			row.UserID,
			-row.Delta,
		)
	case BillingSourceSubscription:
		return model.ApplySubscriptionReservationExtensionWithReceipt(
			model.RelayBillingReservationExtensionSubscriptionReceiptID(row.ExtensionID),
			row.UserID,
			row.SubscriptionID,
			row.Delta,
		)
	default:
		return fmt.Errorf("unsupported relay billing reservation extension source: %s", row.BillingSource)
	}
}

func applyRelayBillingReservationExtensionToken(row *model.RelayBillingReservationExtension) error {
	if row == nil || row.IsPlayground || row.TokenID <= 0 {
		return nil
	}
	tokenKey, err := extensionTokenKey(row)
	if err != nil {
		return err
	}
	return model.ApplyTaskTokenDeltaWithReceipt(
		model.RelayBillingReservationExtensionTokenReceiptID(row.ExtensionID),
		row.UserID,
		row.TokenID,
		tokenKey,
		0,
		int64(row.Delta),
		row.Delta,
	)
}

func fundingDesktopSession(session *BillingSession) (*DesktopFunding, bool) {
	if session == nil {
		return nil, false
	}
	desktop, ok := session.funding.(*DesktopFunding)
	return desktop, ok
}

func advanceRelayBillingReservationExtension(ctx context.Context, row *model.RelayBillingReservationExtension, session *BillingSession) error {
	if row == nil {
		return errors.New("relay billing reservation extension is nil")
	}
	if row.Status == model.RelayBillingReservationExtensionReleased {
		return errors.New("relay billing reservation extension is released")
	}
	if !row.FundingDone {
		if err := applyRelayBillingReservationExtensionFunding(ctx, row, session); err != nil {
			return err
		}
		row.FundingDone = true
		if err := model.MarkRelayBillingReservationExtensionFundingDone(row.ID); err != nil {
			return err
		}
		row.Status = model.RelayBillingReservationExtensionFundingDone
	}
	if !row.TokenDone {
		if err := applyRelayBillingReservationExtensionToken(row); err != nil {
			return err
		}
		row.TokenDone = true
		if err := model.MarkRelayBillingReservationExtensionTokenDone(row.ID); err != nil {
			return err
		}
		row.Status = model.RelayBillingReservationExtensionTokenDone
	}
	projected, err := model.ProjectRelayBillingReservationExtension(row.RequestID, row.BaseQuota, row.TargetQuota)
	if err != nil {
		return err
	}
	if !projected {
		return errors.New("relay billing reservation extension parent projection was not applied")
	}
	row.ParentProjected = true
	if err := model.MarkRelayBillingReservationExtensionParentProjected(row.ID); err != nil {
		return err
	}
	row.Status = model.RelayBillingReservationExtensionCompleted
	row.NextAt = 0
	return nil
}

func rollbackRelayBillingReservationExtension(ctx context.Context, row *model.RelayBillingReservationExtension) error {
	if row == nil {
		return errors.New("relay billing reservation extension is nil")
	}
	if row.Status == model.RelayBillingReservationExtensionReleased {
		row.Status = model.RelayBillingReservationExtensionReleased
		return nil
	}
	parent, err := model.GetRelayBillingSettlementByEventID(model.RelayBillingSettlementEventID(row.RequestID))
	if err != nil {
		return fmt.Errorf("load relay billing reservation extension parent: %w", err)
	}
	switch parent.TargetState {
	case model.RelayBillingTargetFinalized:
		if parent.PreConsumed >= row.TargetQuota {
			return fmt.Errorf("relay billing reservation extension %q is included in finalized parent", row.ExtensionID)
		}
	case model.RelayBillingTargetReserved, model.RelayBillingTargetReleasing:
		if parent.PreConsumed > row.BaseQuota && parent.PreConsumed != row.TargetQuota {
			return fmt.Errorf("relay billing reservation extension %q parent target %d conflicts with base=%d target=%d", row.ExtensionID, parent.PreConsumed, row.BaseQuota, row.TargetQuota)
		}
	case model.RelayBillingTargetReleased:
		// The parent has already completed its release. Receipt guards below
		// make a late extension retry a no-op when no side effect committed.
	default:
		return fmt.Errorf("relay billing reservation extension %q parent target state is invalid: %s", row.ExtensionID, parent.TargetState)
	}
	var errs []error
	if !row.IsPlayground && row.TokenID > 0 {
		tokenKey, err := extensionTokenKey(row)
		if err != nil {
			errs = append(errs, err)
		} else if err := model.RefundTaskTokenDeltaWithReceipt(
			model.RelayBillingReservationExtensionTokenReceiptID(row.ExtensionID),
			model.RelayBillingReservationExtensionTokenRefundReceiptID(row.ExtensionID),
			row.UserID,
			row.TokenID,
			tokenKey,
			row.Delta,
		); err != nil {
			errs = append(errs, fmt.Errorf("token extension refund: %w", err))
		}
	}
	if row.IsDesktop {
		if err := rollbackDesktopRelayBillingReservationExtension(ctx, row); err != nil {
			errs = append(errs, fmt.Errorf("desktop extension refund: %w", err))
		}
	} else {
		switch row.BillingSource {
		case BillingSourceWallet:
			if err := model.RefundWalletQuotaDeltaWithReceipt(
				model.RelayBillingReservationExtensionWalletReceiptID(row.ExtensionID),
				model.RelayBillingReservationExtensionWalletRefundReceiptID(row.ExtensionID),
				row.UserID,
				row.Delta,
			); err != nil {
				errs = append(errs, fmt.Errorf("wallet extension refund: %w", err))
			}
		case BillingSourceSubscription:
			if err := model.RefundSubscriptionReservationExtensionWithReceipt(
				model.RelayBillingReservationExtensionSubscriptionReceiptID(row.ExtensionID),
				model.RelayBillingReservationExtensionSubscriptionRefundReceiptID(row.ExtensionID),
				row.UserID,
				row.SubscriptionID,
				row.Delta,
			); err != nil {
				errs = append(errs, fmt.Errorf("subscription extension refund: %w", err))
			}
		default:
			errs = append(errs, fmt.Errorf("unsupported relay billing reservation extension source: %s", row.BillingSource))
		}
	}
	if len(errs) > 0 {
		_ = model.MarkRelayBillingReservationExtensionRollbackRequested(row.ID, errors.Join(errs...))
		return errors.Join(errs...)
	}
	restored, err := model.RestoreRelayBillingSettlementReservation(row.RequestID, row.TargetQuota, row.BaseQuota)
	if err != nil {
		return err
	}
	if !restored {
		parent, err = model.GetRelayBillingSettlementByEventID(model.RelayBillingSettlementEventID(row.RequestID))
		if err != nil {
			return fmt.Errorf("reload relay billing reservation extension parent: %w", err)
		}
		if parent.TargetState == model.RelayBillingTargetFinalized && parent.PreConsumed >= row.TargetQuota {
			return fmt.Errorf("relay billing reservation extension %q became part of finalized parent during rollback", row.ExtensionID)
		}
		if (parent.TargetState == model.RelayBillingTargetReserved || parent.TargetState == model.RelayBillingTargetReleasing) &&
			parent.PreConsumed > row.BaseQuota {
			return fmt.Errorf("relay billing reservation extension %q parent restore was not applied", row.ExtensionID)
		}
	}
	if err := model.MarkRelayBillingReservationExtensionReleased(row.ID); err != nil {
		return err
	}
	row.Status = model.RelayBillingReservationExtensionReleased
	row.NextAt = 0
	return nil
}

// rollbackDesktopRelayBillingReservationExtension uses the durable desktop
// charge as the extension receipt. Re-reserving blindly is unsafe after the
// parent has already settled: a missing extension funding step must be a
// no-op, not a new charge followed by a best-effort rollback.
func rollbackDesktopRelayBillingReservationExtension(ctx context.Context, row *model.RelayBillingReservationExtension) error {
	if row == nil || !row.IsDesktop {
		return nil
	}
	var charge model.DesktopAICharge
	err := model.DB.Where("user_id = ? AND operation_id = ?", row.UserID, row.DesktopOperationID).First(&charge).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if charge.Status != "reserved" || charge.Reserved == int64(row.BaseQuota) {
		return nil
	}
	if charge.Reserved != int64(row.TargetQuota) {
		return fmt.Errorf("desktop extension charge target %d conflicts with target %d", charge.Reserved, row.TargetQuota)
	}
	reservation := desktopgrant.QuotaReservation{
		UserID:      fmt.Sprintf("%d", row.UserID),
		OperationID: row.DesktopOperationID,
		Units:       int64(row.TargetQuota),
	}
	_, err = (desktopgrant.DatabaseQuotaLedger{}).RollbackReserve(ctx, reservation, int64(row.BaseQuota))
	return err
}

func rollbackRelayBillingReservationExtensionsForRelease(ctx context.Context, requestID string) error {
	rows, err := model.ListRelayBillingReservationExtensionsForRollback(requestID)
	if err != nil {
		return err
	}
	// Rows are ordered by cumulative target descending. Releasing the largest
	// target first restores each prior cumulative target before the next row.
	for _, row := range rows {
		if row.Status == model.RelayBillingReservationExtensionReleased {
			continue
		}
		if err := rollbackRelayBillingReservationExtension(ctx, row); err != nil {
			return err
		}
	}
	return nil
}

// ReconcileRelayBillingReservationExtensionsForSettlement completes or rolls
// back any extension left behind before finalizing the parent settlement.
func ReconcileRelayBillingReservationExtensionsForSettlement(ctx context.Context, info *relaycommon.RelayInfo, actualQuota int) error {
	if info == nil || !info.RelayBillingSettlementPrepared || strings.TrimSpace(info.RequestId) == "" {
		return nil
	}
	rows, err := model.ListRelayBillingReservationExtensionsForRollback(info.RequestId)
	if err != nil {
		return err
	}
	session, _ := info.Billing.(*BillingSession)
	// Complete surviving cumulative targets from the smallest target upward.
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i]
		if row.Status == model.RelayBillingReservationExtensionReleased ||
			(row.Status == model.RelayBillingReservationExtensionCompleted && row.TargetQuota <= actualQuota) {
			continue
		}
		if row.TargetQuota <= actualQuota {
			if err := advanceRelayBillingReservationExtension(ctx, row, session); err != nil {
				return err
			}
		}
	}
	// Roll back abandoned higher targets from the largest target downward so
	// each restore observes the cumulative target it supersedes. A completed
	// extension is intentionally retained when its target is above actual: the
	// final settlement owns the target-to-actual refund. Rolling it back to the
	// extension base would leave Desktop reservations below actual and make the
	// final ledger settlement fail closed.
	rolledBack := 0
	for _, row := range rows {
		if row.Status == model.RelayBillingReservationExtensionReleased || row.TargetQuota <= actualQuota {
			continue
		}
		if row.Status == model.RelayBillingReservationExtensionCompleted && row.ParentProjected {
			continue
		}
		if err := rollbackRelayBillingReservationExtension(ctx, row); err != nil {
			return err
		}
		rolledBack += row.Delta
	}
	if session, ok := info.Billing.(*BillingSession); ok {
		session.mu.Lock()
		if rolledBack > 0 {
			session.preConsumedQuota -= rolledBack
			if session.preConsumedQuota < 0 {
				session.preConsumedQuota = 0
			}
			session.tokenConsumed -= rolledBack
			session.extraReserved -= rolledBack
			if session.tokenConsumed < 0 {
				session.tokenConsumed = 0
			}
			if session.extraReserved < 0 {
				session.extraReserved = 0
			}
			if desktop, ok := fundingDesktopSession(session); ok {
				desktop.reservation.Units = int64(session.preConsumedQuota)
				desktop.reservation.AlreadyDone = false
			}
		}
		session.syncRelayInfo()
		session.mu.Unlock()
	}
	return nil
}

// ProcessPendingRelayBillingReservationExtensions recovers extensions before
// the parent settlement worker can release a stale reservation.
func ProcessPendingRelayBillingReservationExtensions(ctx context.Context) {
	rows, err := model.ListPendingRelayBillingReservationExtensions(relayBillingReservationExtensionLimit)
	if err != nil {
		common.SysError("list relay billing reservation extensions: " + err.Error())
		return
	}
	for _, row := range rows {
		parent, parentErr := model.GetRelayBillingSettlementByEventID(model.RelayBillingSettlementEventID(row.RequestID))
		if parentErr != nil {
			_ = model.MarkRelayBillingReservationExtensionRollbackRequested(row.ID, parentErr)
			continue
		}
		now := common.GetTimestamp()
		switch parent.TargetState {
		case model.RelayBillingTargetReserved:
			if parent.NextAt > now {
				// The websocket still owns the parent reservation. A missing
				// phase marker may be a process exit between two receipt commits;
				// wait for the request heartbeat/next retry.
				continue
			}
			if parent.PreConsumed >= row.TargetQuota {
				if err := advanceRelayBillingReservationExtension(ctx, row, nil); err != nil {
					_ = model.MarkRelayBillingReservationExtensionRollbackRequested(row.ID, err)
				}
				continue
			}
		case model.RelayBillingTargetFinalized:
			if parent.PreConsumed >= row.TargetQuota {
				if err := advanceRelayBillingReservationExtension(ctx, row, nil); err != nil {
					_ = model.MarkRelayBillingReservationExtensionRollbackRequested(row.ID, err)
				}
				continue
			}
		case model.RelayBillingTargetReleasing, model.RelayBillingTargetReleased:
			// The parent release owns all remaining extension side effects. Do
			// not race its base refund from this worker.
			continue
		default:
			_ = model.MarkRelayBillingReservationExtensionRollbackRequested(row.ID, fmt.Errorf("parent target state is invalid: %s", parent.TargetState))
			continue
		}
		if err := rollbackRelayBillingReservationExtension(ctx, row); err != nil {
			common.SysError(fmt.Sprintf("rollback relay billing reservation extension %s: %s", row.ExtensionID, err.Error()))
		}
	}
}
