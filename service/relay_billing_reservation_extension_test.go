package service

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/desktopgrant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedRelayBillingReservationParent(t *testing.T, requestID string, userID, preConsumed int, source string) {
	t.Helper()
	_, err := model.CreateRelayBillingSettlement(&model.RelayBillingSettlement{
		EventID:       model.RelayBillingSettlementEventID(requestID),
		RequestID:     requestID,
		UserID:        userID,
		BillingSource: source,
		PreConsumed:   preConsumed,
		TargetState:   model.RelayBillingTargetReserved,
		Status:        model.RelayBillingSettlementPending,
		NextAt:        time.Now().Unix() + 3600,
	})
	require.NoError(t, err)
}

func newRelayBillingReservationExtensionRow(requestID string, userID, tokenID, subscriptionID, baseQuota, targetQuota int, source string) *model.RelayBillingReservationExtension {
	return &model.RelayBillingReservationExtension{
		ExtensionID:    model.RelayBillingReservationExtensionID(requestID, baseQuota, targetQuota),
		RequestID:      requestID,
		UserID:         userID,
		TokenID:        tokenID,
		SubscriptionID: subscriptionID,
		BillingSource:  source,
		BaseQuota:      baseQuota,
		TargetQuota:    targetQuota,
		Delta:          targetQuota - baseQuota,
	}
}

func TestRelayBillingReservationExtensionWalletIsIdempotentAndRefundable(t *testing.T) {
	truncate(t)
	const (
		userID    = 9301
		requestID = "relay-extension-wallet"
	)
	seedUser(t, userID, 1000)
	seedRelayBillingReservationParent(t, requestID, userID, 100, BillingSourceWallet)

	row, err := model.CreateRelayBillingReservationExtension(newRelayBillingReservationExtensionRow(
		requestID, userID, 0, 0, 100, 150, BillingSourceWallet,
	))
	require.NoError(t, err)
	require.NoError(t, advanceRelayBillingReservationExtension(context.Background(), row, nil))
	assert.Equal(t, 950, getUserQuota(t, userID))

	parent, err := model.GetRelayBillingSettlementByEventID(model.RelayBillingSettlementEventID(requestID))
	require.NoError(t, err)
	assert.Equal(t, 150, parent.PreConsumed)

	replayed, err := model.GetRelayBillingReservationExtension(row.ExtensionID)
	require.NoError(t, err)
	require.NoError(t, advanceRelayBillingReservationExtension(context.Background(), replayed, nil))
	assert.Equal(t, 950, getUserQuota(t, userID), "replaying a completed extension must not debit the wallet twice")

	require.NoError(t, rollbackRelayBillingReservationExtension(context.Background(), replayed))
	assert.Equal(t, 1000, getUserQuota(t, userID))
	parent, err = model.GetRelayBillingSettlementByEventID(model.RelayBillingSettlementEventID(requestID))
	require.NoError(t, err)
	assert.Equal(t, 100, parent.PreConsumed)
	require.NoError(t, rollbackRelayBillingReservationExtension(context.Background(), replayed))
	assert.Equal(t, 1000, getUserQuota(t, userID), "replaying a released extension must not refund twice")
}

func TestRelayBillingReservationExtensionSubscriptionUpdatesAndRefundsAmountUsed(t *testing.T) {
	truncate(t)
	const (
		userID         = 9302
		subscriptionID = 9302
		requestID      = "relay-extension-subscription"
	)
	seedUser(t, userID, 1000)
	seedSubscription(t, subscriptionID, userID, 1000, 0)
	seedRelayBillingReservationParent(t, requestID, userID, 100, BillingSourceSubscription)

	row, err := model.CreateRelayBillingReservationExtension(newRelayBillingReservationExtensionRow(
		requestID, userID, 0, subscriptionID, 100, 150, BillingSourceSubscription,
	))
	require.NoError(t, err)
	require.NoError(t, advanceRelayBillingReservationExtension(context.Background(), row, nil))

	var subscription model.UserSubscription
	require.NoError(t, model.DB.First(&subscription, subscriptionID).Error)
	assert.EqualValues(t, 50, subscription.AmountUsed)

	require.NoError(t, rollbackRelayBillingReservationExtension(context.Background(), row))
	require.NoError(t, model.DB.First(&subscription, subscriptionID).Error)
	assert.Zero(t, subscription.AmountUsed)

	require.NoError(t, rollbackRelayBillingReservationExtension(context.Background(), row))
	require.NoError(t, model.DB.First(&subscription, subscriptionID).Error)
	assert.Zero(t, subscription.AmountUsed, "subscription extension refund must be idempotent")
}

func TestRelayBillingReservationExtensionTokenReceiptIsReplayedWithoutDoubleCharge(t *testing.T) {
	truncate(t)
	const (
		userID    = 9303
		tokenID   = 9303
		requestID = "relay-extension-token"
	)
	seedUser(t, userID, 1000)
	seedToken(t, tokenID, userID, "token-extension-key", 1000)
	seedRelayBillingReservationParent(t, requestID, userID, 100, BillingSourceWallet)

	row, err := model.CreateRelayBillingReservationExtension(newRelayBillingReservationExtensionRow(
		requestID, userID, tokenID, 0, 100, 150, BillingSourceWallet,
	))
	require.NoError(t, err)
	require.NoError(t, advanceRelayBillingReservationExtension(context.Background(), row, nil))

	var token model.Token
	require.NoError(t, model.DB.First(&token, tokenID).Error)
	assert.Equal(t, 950, token.RemainQuota)
	assert.Equal(t, 50, token.UsedQuota)

	replayed, err := model.GetRelayBillingReservationExtension(row.ExtensionID)
	require.NoError(t, err)
	require.NoError(t, advanceRelayBillingReservationExtension(context.Background(), replayed, nil))
	require.NoError(t, model.DB.First(&token, tokenID).Error)
	assert.Equal(t, 950, token.RemainQuota)
	assert.Equal(t, 50, token.UsedQuota)

	require.NoError(t, rollbackRelayBillingReservationExtension(context.Background(), replayed))
	require.NoError(t, model.DB.First(&token, tokenID).Error)
	assert.Equal(t, 1000, token.RemainQuota)
	assert.Zero(t, token.UsedQuota)
}

func TestRelayBillingReservationExtensionRecoversAfterFundingReceiptCommit(t *testing.T) {
	truncate(t)
	const (
		userID    = 9304
		requestID = "relay-extension-recovery"
	)
	seedUser(t, userID, 1000)
	seedRelayBillingReservationParent(t, requestID, userID, 100, BillingSourceWallet)

	row, err := model.CreateRelayBillingReservationExtension(newRelayBillingReservationExtensionRow(
		requestID, userID, 0, 0, 100, 150, BillingSourceWallet,
	))
	require.NoError(t, err)
	require.NoError(t, model.ApplyWalletQuotaDeltaWithReceipt(
		model.RelayBillingReservationExtensionWalletReceiptID(row.ExtensionID),
		userID,
		-row.Delta,
	))
	assert.Equal(t, 950, getUserQuota(t, userID))

	recovered, err := model.GetRelayBillingReservationExtension(row.ExtensionID)
	require.NoError(t, err)
	require.NoError(t, advanceRelayBillingReservationExtension(context.Background(), recovered, nil))
	assert.Equal(t, 950, getUserQuota(t, userID), "recovery must reuse the committed funding receipt")
	parent, err := model.GetRelayBillingSettlementByEventID(model.RelayBillingSettlementEventID(requestID))
	require.NoError(t, err)
	assert.Equal(t, 150, parent.PreConsumed)
}

func TestRelayBillingReservationExtensionsRollbackLargestTargetFirst(t *testing.T) {
	truncate(t)
	const (
		userID    = 9305
		requestID = "relay-extension-order"
	)
	seedUser(t, userID, 1000)
	seedRelayBillingReservationParent(t, requestID, userID, 100, BillingSourceWallet)

	first, err := model.CreateRelayBillingReservationExtension(newRelayBillingReservationExtensionRow(
		requestID, userID, 0, 0, 100, 150, BillingSourceWallet,
	))
	require.NoError(t, err)
	second, err := model.CreateRelayBillingReservationExtension(newRelayBillingReservationExtensionRow(
		requestID, userID, 0, 0, 150, 200, BillingSourceWallet,
	))
	require.NoError(t, err)
	require.NoError(t, advanceRelayBillingReservationExtension(context.Background(), first, nil))
	require.NoError(t, advanceRelayBillingReservationExtension(context.Background(), second, nil))
	assert.Equal(t, 900, getUserQuota(t, userID))

	require.NoError(t, rollbackRelayBillingReservationExtensionsForRelease(context.Background(), requestID))
	assert.Equal(t, 1000, getUserQuota(t, userID))
	parent, err := model.GetRelayBillingSettlementByEventID(model.RelayBillingSettlementEventID(requestID))
	require.NoError(t, err)
	assert.Equal(t, 100, parent.PreConsumed)

	first, err = model.GetRelayBillingReservationExtension(first.ExtensionID)
	require.NoError(t, err)
	second, err = model.GetRelayBillingReservationExtension(second.ExtensionID)
	require.NoError(t, err)
	assert.Equal(t, model.RelayBillingReservationExtensionReleased, first.Status)
	assert.Equal(t, model.RelayBillingReservationExtensionReleased, second.Status)
}

func TestRelayBillingReservationExtensionLeaseIsCreatedAndRenewed(t *testing.T) {
	truncate(t)
	const (
		userID    = 9306
		requestID = "relay-extension-lease"
	)
	seedUser(t, userID, 1000)
	seedRelayBillingReservationParent(t, requestID, userID, 100, BillingSourceWallet)

	now := time.Now().Unix()
	row, err := model.CreateRelayBillingReservationExtension(newRelayBillingReservationExtensionRow(
		requestID, userID, 0, 0, 100, 150, BillingSourceWallet,
	))
	require.NoError(t, err)
	assert.Greater(t, row.NextAt, now)

	updated, err := model.TouchRelayBillingReservationExtensions(requestID, now+7200)
	require.NoError(t, err)
	assert.True(t, updated)
	refreshed, err := model.GetRelayBillingReservationExtension(row.ExtensionID)
	require.NoError(t, err)
	assert.Equal(t, now+7200, refreshed.NextAt)

	require.NoError(t, model.MarkRelayBillingReservationExtensionParentProjected(refreshed.ID))
	updated, err = model.TouchRelayBillingReservationExtensions(requestID, now+10800)
	require.NoError(t, err)
	assert.False(t, updated, "completed extensions must not be renewed")
}

func TestReconcileDesktopExtensionKeepsReservationAtLeastActual(t *testing.T) {
	truncate(t)
	const (
		userID      = 9307
		requestID   = "relay-extension-desktop-partial"
		operationID = "relay-extension-desktop-operation"
	)
	seedUser(t, userID, 1000)
	ledger := desktopgrant.DatabaseQuotaLedger{}
	reservation, err := ledger.ReserveWithIdentity(
		context.Background(),
		"9307",
		"relay-extension-grant",
		operationID,
		"relay-extension-device",
		"relay-extension-installation",
		desktopgrant.DefaultClientType,
		100,
	)
	require.NoError(t, err)
	reservation, err = ledger.ReserveWithIdentity(
		context.Background(),
		"9307",
		"relay-extension-grant",
		operationID,
		"relay-extension-device",
		"relay-extension-installation",
		desktopgrant.DefaultClientType,
		200,
	)
	require.NoError(t, err)

	_, err = model.CreateRelayBillingSettlement(&model.RelayBillingSettlement{
		EventID:       model.RelayBillingSettlementEventID(requestID),
		RequestID:     requestID,
		UserID:        userID,
		BillingSource: BillingSourceWallet,
		IsDesktop:     true,
		DesktopOpID:   operationID,
		PreConsumed:   200,
		TargetState:   model.RelayBillingTargetReserved,
		Status:        model.RelayBillingSettlementPending,
		NextAt:        time.Now().Unix() + 3600,
	})
	require.NoError(t, err)
	extension := newRelayBillingReservationExtensionRow(requestID, userID, 0, 0, 100, 200, BillingSourceWallet)
	extension.IsDesktop = true
	extension.DesktopGrantJTI = "relay-extension-grant"
	extension.DesktopOperationID = operationID
	extension.DesktopDeviceID = "relay-extension-device"
	extension.DesktopInstallationID = "relay-extension-installation"
	extension.DesktopClientType = desktopgrant.DefaultClientType
	extension.Status = model.RelayBillingReservationExtensionCompleted
	extension.FundingDone = true
	extension.TokenDone = true
	extension.ParentProjected = true
	extension.NextAt = 0
	_, err = model.CreateRelayBillingReservationExtension(extension)
	require.NoError(t, err)

	info := &relaycommon.RelayInfo{RequestId: requestID, RelayBillingSettlementPrepared: true}
	require.NoError(t, ReconcileRelayBillingReservationExtensionsForSettlement(context.Background(), info, 150))

	parent, err := model.GetRelayBillingSettlementByEventID(model.RelayBillingSettlementEventID(requestID))
	require.NoError(t, err)
	assert.Equal(t, 200, parent.PreConsumed)
	require.NoError(t, ledger.Settle(context.Background(), reservation, 150))

	var charge model.DesktopAICharge
	require.NoError(t, model.DB.Where("user_id = ? AND operation_id = ?", userID, operationID).First(&charge).Error)
	assert.Equal(t, "settled", charge.Status)
	assert.EqualValues(t, 150, charge.Actual)
	assert.Equal(t, 850, getUserQuota(t, userID))
}

func TestRelayBillingSettlementClaimLossTreatsTerminalRowsAsSuccess(t *testing.T) {
	for _, row := range []*model.RelayBillingSettlement{
		{Status: model.RelayBillingSettlementDone, TargetState: model.RelayBillingTargetFinalized},
		{Status: model.RelayBillingSettlementReleased, TargetState: model.RelayBillingTargetReleasing},
		{Status: model.RelayBillingSettlementPending, TargetState: model.RelayBillingTargetReleased},
	} {
		assert.NoError(t, relayBillingSettlementClaimLossResult(row))
	}

	err := relayBillingSettlementClaimLossResult(&model.RelayBillingSettlement{
		Status:      model.RelayBillingSettlementPending,
		TargetState: model.RelayBillingTargetFinalized,
	})
	require.ErrorIs(t, err, model.ErrRelayBillingSettlementClaimLost)
}
