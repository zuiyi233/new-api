package service

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/desktopgrant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type releaseOrderFunding struct {
	requestID   string
	refundCalls int
	seenState   string
}

func (f *releaseOrderFunding) Source() string { return BillingSourceWallet }

func (*releaseOrderFunding) PreConsume(int) error { return nil }

func (*releaseOrderFunding) Settle(int) error { return nil }

func (f *releaseOrderFunding) Refund() error {
	f.refundCalls++
	row, err := model.GetRelayBillingSettlementByEventID(model.RelayBillingSettlementEventID(f.requestID))
	if err != nil {
		return err
	}
	f.seenState = row.TargetState
	return nil
}

func newBillingSessionTestContext() *gin.Context {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	return ctx
}

func TestBillingSessionSettleRetriesOnlyFailedTokenStep(t *testing.T) {
	truncate(t)

	const (
		userID       = 1001
		tokenID      = 1001
		preConsumed  = 100
		actualQuota  = 120
		initialQuota = 900
	)
	seedUser(t, userID, initialQuota)
	// Model the state after the initial pre-consume: the token has no room for
	// the settlement delta yet, so the first token adjustment fails.
	seedToken(t, tokenID, userID, "billing-settle-retry-token", 0)
	require.NoError(t, model.DB.Model(&model.Token{}).
		Where("id = ?", tokenID).
		Update("used_quota", preConsumed).Error)

	session := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{
			UserId:         userID,
			TokenId:        tokenID,
			TokenKey:       "billing-settle-retry-token",
			IsPlayground:   false,
			TokenUnlimited: false,
			BillingSource:  BillingSourceWallet,
		},
		funding:          &WalletFunding{userId: userID, requestId: "billing-settle-retry"},
		preConsumedQuota: preConsumed,
		tokenConsumed:    preConsumed,
	}
	session.relayInfo.Billing = session
	session.relayInfo.FinalPreConsumedQuota = preConsumed

	// Wallet settlement succeeds before token settlement fails. SettleBilling
	// retries the failed token step without repeating the wallet charge.
	ctx := newBillingSessionTestContext()
	firstErr := SettleBilling(ctx, session.relayInfo, actualQuota)
	require.Error(t, firstErr)
	assert.True(t, session.fundingSettled)
	assert.False(t, session.tokenSettled)
	assert.False(t, session.settled)
	assert.Equal(t, actualQuota, session.settleActual)
	assert.Equal(t, actualQuota-preConsumed, session.settleDelta)
	assert.EqualError(t, session.Settle(actualQuota+1), "billing settle target changed from 120 to 121 after settlement started")

	var user model.User
	require.NoError(t, model.DB.First(&user, userID).Error)
	assert.Equal(t, initialQuota-(actualQuota-preConsumed), user.Quota, "funding must be applied once")

	// Make only the previously failed token step succeed, then retry the same
	// frozen target. The wallet must not be charged a second time.
	require.NoError(t, model.DB.Model(&model.Token{}).
		Where("id = ?", tokenID).
		Update("remain_quota", actualQuota-preConsumed).Error)
	require.NoError(t, SettleBilling(ctx, session.relayInfo, actualQuota))
	require.True(t, session.settled)
	require.True(t, session.tokenSettled)

	require.NoError(t, model.DB.First(&user, userID).Error)
	assert.Equal(t, initialQuota-(actualQuota-preConsumed), user.Quota)
	var token model.Token
	require.NoError(t, model.DB.First(&token, tokenID).Error)
	assert.Equal(t, 0, token.RemainQuota)
	assert.Equal(t, preConsumed+(actualQuota-preConsumed), token.UsedQuota)

	// A completed session is idempotent, including when a caller supplies a
	// stale/different usage value after completion.
	require.NoError(t, session.Settle(actualQuota+1))
	require.NoError(t, model.DB.First(&user, userID).Error)
	assert.Equal(t, initialQuota-(actualQuota-preConsumed), user.Quota)
}

func TestBillingSessionRefundFailureDoesNotPoisonRetry(t *testing.T) {
	truncate(t)
	require.NoError(t, model.DB.AutoMigrate(&model.WalletRefundRecord{}))
	seedUser(t, 1002, 900)
	seedToken(t, 1002, 1002, "billing-refund-retry-token", 0)
	require.NoError(t, model.DB.Model(&model.Token{}).
		Where("id = ?", 1002).
		Update("used_quota", 100).Error)

	funding := &WalletFunding{userId: 1002, consumed: 100}
	session := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{
			UserId:   1002,
			TokenId:  1002,
			TokenKey: "billing-refund-retry-token",
		},
		funding:          funding,
		preConsumedQuota: 100,
		tokenConsumed:    100,
	}

	ctx := newBillingSessionTestContext()
	session.Refund(ctx)
	assert.False(t, session.refunded, "a failed funding step must remain retryable")
	assert.False(t, session.fundingRefunded)
	assert.True(t, session.tokenRefunded, "the successful token step must not be repeated")
	assert.True(t, session.NeedsRefund())

	funding.requestId = "billing-refund-retry"
	session.Refund(ctx)
	assert.True(t, session.refunded)
	assert.True(t, session.fundingRefunded)
	assert.True(t, session.extraRefunded)
	assert.True(t, session.tokenRefunded)
	assert.False(t, session.NeedsRefund())

	var user model.User
	require.NoError(t, model.DB.First(&user, 1002).Error)
	assert.Equal(t, 1000, user.Quota, "wallet refund must be applied exactly once")
	var token model.Token
	require.NoError(t, model.DB.First(&token, 1002).Error)
	assert.Equal(t, 100, token.RemainQuota)
	assert.Equal(t, 0, token.UsedQuota)
	var refundCount int64
	require.NoError(t, model.DB.Model(&model.WalletRefundRecord{}).
		Where("request_id = ?", "billing-refund-retry").Count(&refundCount).Error)
	assert.Equal(t, int64(1), refundCount)

	// Once every step succeeded, repeated calls must not change either balance.
	session.Refund(ctx)
	require.NoError(t, model.DB.First(&user, 1002).Error)
	assert.Equal(t, 1000, user.Quota)
	require.NoError(t, model.DB.First(&token, 1002).Error)
	assert.Equal(t, 100, token.RemainQuota)
}

func TestBillingSessionRefundWalletIsIdempotent(t *testing.T) {
	truncate(t)
	require.NoError(t, model.DB.AutoMigrate(&model.WalletRefundRecord{}))

	const (
		userID  = 1003
		tokenID = 1003
		amount  = 100
	)
	seedUser(t, userID, 900)
	seedToken(t, tokenID, userID, "billing-refund-wallet-token", 0)
	require.NoError(t, model.DB.Model(&model.Token{}).
		Where("id = ?", tokenID).
		Update("used_quota", amount).Error)

	session := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{
			UserId:       userID,
			TokenId:      tokenID,
			TokenKey:     "billing-refund-wallet-token",
			IsPlayground: false,
		},
		funding:          &WalletFunding{userId: userID, requestId: "billing-refund-wallet", consumed: amount},
		preConsumedQuota: amount,
		tokenConsumed:    amount,
	}

	ctx := newBillingSessionTestContext()
	session.Refund(ctx)
	session.Refund(ctx)

	var user model.User
	require.NoError(t, model.DB.First(&user, userID).Error)
	assert.Equal(t, 1000, user.Quota, "wallet refund must be applied exactly once")
	var token model.Token
	require.NoError(t, model.DB.First(&token, tokenID).Error)
	assert.Equal(t, amount, token.RemainQuota)
	assert.Equal(t, 0, token.UsedQuota)
	assert.True(t, session.refunded)

	var refundCount int64
	require.NoError(t, model.DB.Model(&model.WalletRefundRecord{}).
		Where("request_id = ?", "billing-refund-wallet").Count(&refundCount).Error)
	assert.Equal(t, int64(1), refundCount)
}

func TestBillingSessionRefundClaimsDurableReleaseBeforeSideEffects(t *testing.T) {
	truncate(t)

	const (
		userID    = 1005
		tokenID   = 1005
		requestID = "billing-refund-release-order"
		reserved  = 100
	)
	seedUser(t, userID, 900)
	seedToken(t, tokenID, userID, "billing-release-order-token", 0)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", tokenID).
		Update("used_quota", reserved).Error)
	_, err := model.CreateRelayBillingSettlement(&model.RelayBillingSettlement{
		EventID:       model.RelayBillingSettlementEventID(requestID),
		RequestID:     requestID,
		UserID:        userID,
		TokenID:       tokenID,
		BillingSource: BillingSourceWallet,
		PreConsumed:   reserved,
		TargetState:   model.RelayBillingTargetReserved,
		Status:        model.RelayBillingSettlementPending,
	})
	require.NoError(t, err)

	funding := &releaseOrderFunding{requestID: requestID}
	info := &relaycommon.RelayInfo{
		RequestId:                      requestID,
		UserId:                         userID,
		TokenId:                        tokenID,
		TokenKey:                       "billing-release-order-token",
		RelayBillingSettlementPrepared: true,
	}
	session := &BillingSession{
		relayInfo:        info,
		funding:          funding,
		preConsumedQuota: reserved,
		tokenConsumed:    reserved,
	}
	info.Billing = session

	session.Refund(newBillingSessionTestContext())

	assert.Equal(t, 1, funding.refundCalls)
	assert.Equal(t, model.RelayBillingTargetReleasing, funding.seenState)
	assert.True(t, session.refunded)
	row, err := model.GetRelayBillingSettlementByEventID(model.RelayBillingSettlementEventID(requestID))
	require.NoError(t, err)
	assert.Equal(t, model.RelayBillingTargetReleased, row.TargetState)
}

func TestBillingSessionRefundDoesNotTouchFinalizedDurableSettlement(t *testing.T) {
	truncate(t)

	const (
		userID    = 1006
		tokenID   = 1006
		requestID = "billing-refund-finalized-noop"
		reserved  = 100
	)
	seedUser(t, userID, 900)
	seedToken(t, tokenID, userID, "billing-finalized-noop-token", 0)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", tokenID).
		Update("used_quota", reserved).Error)
	_, err := model.CreateRelayBillingSettlement(&model.RelayBillingSettlement{
		EventID:       model.RelayBillingSettlementEventID(requestID),
		RequestID:     requestID,
		UserID:        userID,
		TokenID:       tokenID,
		BillingSource: BillingSourceWallet,
		PreConsumed:   reserved,
		ActualQuota:   reserved,
		TargetState:   model.RelayBillingTargetFinalized,
		Status:        model.RelayBillingSettlementPending,
	})
	require.NoError(t, err)

	funding := &releaseOrderFunding{requestID: requestID}
	info := &relaycommon.RelayInfo{
		RequestId:                      requestID,
		UserId:                         userID,
		TokenId:                        tokenID,
		TokenKey:                       "billing-finalized-noop-token",
		RelayBillingSettlementPrepared: true,
	}
	session := &BillingSession{
		relayInfo:        info,
		funding:          funding,
		preConsumedQuota: reserved,
		tokenConsumed:    reserved,
	}
	info.Billing = session

	session.Refund(newBillingSessionTestContext())

	assert.Zero(t, funding.refundCalls, "finalized durable settlement must remain owned by recovery")
	assert.False(t, session.refunded)
	var user model.User
	require.NoError(t, model.DB.First(&user, userID).Error)
	assert.Equal(t, 900, user.Quota)
	var token model.Token
	require.NoError(t, model.DB.First(&token, tokenID).Error)
	assert.Zero(t, token.RemainQuota)
	assert.Equal(t, reserved, token.UsedQuota)
}

func TestBillingSessionRefundSubscriptionUsesRequestIdempotency(t *testing.T) {
	truncate(t)

	const (
		userID         = 1004
		planID         = 1004
		subscriptionID = 1004
		preConsumed    = int64(100)
		requestID      = "billing-refund-subscription"
	)
	seedUser(t, userID, 0)
	plan := &model.SubscriptionPlan{
		Id:               planID,
		Title:            "Billing session test plan",
		TotalAmount:      1000,
		DurationUnit:     model.SubscriptionDurationDay,
		DurationValue:    30,
		Enabled:          true,
		QuotaResetPeriod: model.SubscriptionResetNever,
	}
	require.NoError(t, model.DB.Create(plan).Error)
	require.NoError(t, model.DB.Create(&model.UserSubscription{
		Id:          subscriptionID,
		UserId:      userID,
		PlanId:      planID,
		AmountTotal: 1000,
		AmountUsed:  200,
		Status:      "active",
		StartTime:   time.Now().Unix(),
		EndTime:     time.Now().Add(30 * 24 * time.Hour).Unix(),
	}).Error)

	preConsumeResult, err := model.PreConsumeUserSubscription(requestID, userID, "test-model", 0, preConsumed)
	require.NoError(t, err)
	require.Equal(t, subscriptionID, preConsumeResult.UserSubscriptionId)

	session := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{
			UserId:         userID,
			SubscriptionId: subscriptionID,
			IsPlayground:   true,
		},
		funding: &SubscriptionFunding{
			requestId:      requestID,
			userId:         userID,
			modelName:      "test-model",
			subscriptionId: subscriptionID,
			preConsumed:    preConsumeResult.PreConsumed,
		},
		preConsumedQuota: int(preConsumed),
	}

	ctx := newBillingSessionTestContext()
	session.Refund(ctx)
	session.Refund(ctx)

	var subscription model.UserSubscription
	require.NoError(t, model.DB.First(&subscription, subscriptionID).Error)
	assert.Equal(t, int64(200), subscription.AmountUsed, "subscription refund must be applied exactly once")
	var record model.SubscriptionPreConsumeRecord
	require.NoError(t, model.DB.Where("request_id = ?", requestID).First(&record).Error)
	assert.Equal(t, "refunded", record.Status)
	assert.True(t, session.refunded)
}

func TestBillingSessionRollbackSubscriptionAndTokenUseSeparateReceipts(t *testing.T) {
	truncate(t)

	const (
		userID         = 1007
		tokenID        = 1007
		subscriptionID = 1007
		requestID      = "billing-subscription-extension-rollback"
		originalTarget = 100
		expandedTarget = 150
	)
	seedUser(t, userID, 0)
	seedToken(t, tokenID, userID, "billing-subscription-rollback-token", 850)
	require.NoError(t, model.DB.Model(&model.Token{}).
		Where("id = ?", tokenID).
		Update("used_quota", expandedTarget).Error)
	seedSubscription(t, subscriptionID, userID, 1000, expandedTarget)

	info := &relaycommon.RelayInfo{
		RequestId:     requestID,
		UserId:        userID,
		TokenId:       tokenID,
		TokenKey:      "billing-subscription-rollback-token",
		IsPlayground:  false,
		BillingSource: BillingSourceSubscription,
	}
	session := &BillingSession{
		relayInfo:        info,
		funding:          &SubscriptionFunding{requestId: requestID, userId: userID, subscriptionId: subscriptionID, preConsumed: originalTarget},
		preConsumedQuota: expandedTarget,
		tokenConsumed:    expandedTarget,
		extraReserved:    expandedTarget - originalTarget,
	}
	info.Billing = session

	require.NoError(t, session.RollbackReserveTo(originalTarget))
	require.NoError(t, session.RollbackReserveTo(originalTarget), "a completed rollback must be idempotent")

	var subscription model.UserSubscription
	require.NoError(t, model.DB.First(&subscription, subscriptionID).Error)
	assert.EqualValues(t, originalTarget, subscription.AmountUsed)
	var token model.Token
	require.NoError(t, model.DB.First(&token, tokenID).Error)
	assert.Equal(t, originalTarget, token.UsedQuota)
	assert.Equal(t, 1000-originalTarget, token.RemainQuota)
	assert.Equal(t, originalTarget, session.preConsumedQuota)
	assert.Equal(t, originalTarget, session.tokenConsumed)
	assert.Zero(t, session.extraReserved)

	fundingReceiptID := model.RelayBillingSettlementReservationRollbackReceiptID(requestID, originalTarget)
	tokenReceiptID := model.RelayBillingSettlementReservationRollbackTokenReceiptID(requestID, originalTarget)
	assert.NotEqual(t, fundingReceiptID, tokenReceiptID)
	var fundingReceipt, tokenReceipt model.SubscriptionPreConsumeRecord
	require.NoError(t, model.DB.Where("request_id = ?", fundingReceiptID).First(&fundingReceipt).Error)
	require.NoError(t, model.DB.Where("request_id = ?", tokenReceiptID).First(&tokenReceipt).Error)
	assert.Equal(t, model.RelayBillingReservationRollbackReceipt, fundingReceipt.ReceiptType)
	assert.Equal(t, model.TaskTokenSettlementReceipt, tokenReceipt.ReceiptType)
	assert.Equal(t, "settled", fundingReceipt.Status)
	assert.Equal(t, "settled", tokenReceipt.Status)
}

func TestBillingSessionDesktopFundingRemainsIdempotentAfterSessionRetry(t *testing.T) {
	ledger := desktopgrant.NewMemoryQuotaLedger(map[string]int64{"1005": 100})
	funding := NewDesktopFunding(1005, "billing-desktop-grant", "billing-desktop-operation", "device", "installation", desktopgrant.DefaultClientType)
	funding.ledger = ledger
	require.NoError(t, funding.PreConsume(40))

	session := &BillingSession{
		relayInfo: &relaycommon.RelayInfo{
			UserId:          1005,
			IsDesktopDirect: true,
			IsPlayground:    true,
		},
		funding:          funding,
		preConsumedQuota: 40,
	}

	require.NoError(t, session.Settle(40))
	require.NoError(t, session.Settle(40))
	again, err := ledger.ReserveWithIdentity(nil, "1005", "billing-desktop-grant", "billing-desktop-operation", "device", "installation", desktopgrant.DefaultClientType, 40)
	require.NoError(t, err)
	assert.True(t, again.AlreadyDone)
}

func TestPostConsumeQuotaRefundsPreConsumedWalletWithZeroActualUsage(t *testing.T) {
	truncate(t)

	const userID, tokenID = 1006, 1006
	seedUser(t, userID, 900)
	seedToken(t, tokenID, userID, "pre-consume-refund-token", 0)
	require.NoError(t, model.DB.Model(&model.Token{}).
		Where("id = ?", tokenID).
		Update("used_quota", 100).Error)

	info := &relaycommon.RelayInfo{
		UserId:         userID,
		RequestId:      "pre-consume-refund",
		BillingSource:  BillingSourceWallet,
		TokenId:        tokenID,
		TokenKey:       "pre-consume-refund-token",
		IsPlayground:   false,
		TokenUnlimited: false,
	}

	// quota is the settlement delta, while preConsumedQuota is the original
	// reservation. Returning the full reservation means actual usage is zero.
	require.NoError(t, PostConsumeQuota(info, -100, 100, false))
	assert.Equal(t, 1000, getUserQuota(t, userID))
	assert.Equal(t, 100, getTokenRemainQuota(t, tokenID))
	assert.Equal(t, 0, getTokenUsedQuota(t, tokenID))
}
