package model

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreateRelayBillingSettlementIsIdempotentAndRejectsPayloadConflict(t *testing.T) {
	truncateTables(t)

	row := &RelayBillingSettlement{
		EventID:       "relay:receipt-idempotent",
		RequestID:     "receipt-idempotent",
		UserID:        31,
		BillingSource: "wallet",
		PreConsumed:   100,
		ActualQuota:   80,
		Delta:         -20,
		Status:        RelayBillingSettlementPending,
		UsageNeeded:   true,
		LogPayload:    `{"quota":80}`,
	}
	created, err := CreateRelayBillingSettlement(row)
	require.NoError(t, err)

	replayed, err := CreateRelayBillingSettlement(&RelayBillingSettlement{
		EventID:       row.EventID,
		RequestID:     row.RequestID,
		UserID:        row.UserID,
		BillingSource: row.BillingSource,
		PreConsumed:   row.PreConsumed,
		ActualQuota:   row.ActualQuota,
		Delta:         row.Delta,
		Status:        RelayBillingSettlementPending,
		UsageNeeded:   row.UsageNeeded,
		LogPayload:    row.LogPayload,
	})
	require.NoError(t, err)
	assert.Equal(t, created.ID, replayed.ID)

	conflict := *row
	conflict.ID = 0
	conflict.ActualQuota = 70
	conflict.Delta = -30
	_, err = CreateRelayBillingSettlement(&conflict)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "conflicts with existing payload")

	var count int64
	require.NoError(t, DB.Model(&RelayBillingSettlement{}).Where("event_id = ?", row.EventID).Count(&count).Error)
	assert.EqualValues(t, 1, count)
}

func TestClaimRelayBillingSettlementHonorsLeaseAndExpiry(t *testing.T) {
	truncateTables(t)
	row, err := CreateRelayBillingSettlement(&RelayBillingSettlement{
		EventID:       "relay:claim-lease",
		RequestID:     "claim-lease",
		UserID:        32,
		BillingSource: "wallet",
		PreConsumed:   10,
		ActualQuota:   10,
		Delta:         0,
		Status:        RelayBillingSettlementPending,
	})
	require.NoError(t, err)

	won, err := ClaimRelayBillingSettlement(row.ID, 200, 100)
	require.NoError(t, err)
	assert.True(t, won)
	won, err = ClaimRelayBillingSettlement(row.ID, 300, 100)
	require.NoError(t, err)
	assert.False(t, won)
	won, err = ClaimRelayBillingSettlement(row.ID, 300, 200)
	require.NoError(t, err)
	assert.True(t, won)
}

func TestClaimRelayBillingSettlementRequeuesHistoricalAbandonedRows(t *testing.T) {
	truncateTables(t)
	row, err := CreateRelayBillingSettlement(&RelayBillingSettlement{
		EventID:       "relay:claim-abandoned",
		RequestID:     "claim-abandoned",
		UserID:        33,
		BillingSource: "wallet",
		PreConsumed:   10,
		ActualQuota:   10,
		Delta:         0,
		Status:        RelayBillingSettlementAbandoned,
	})
	require.NoError(t, err)

	generation, won, err := ClaimRelayBillingSettlementWithGeneration(row.ID, 200, 100)
	require.NoError(t, err)
	require.True(t, won)
	assert.Equal(t, int64(1), generation)

	claimed, err := GetRelayBillingSettlementClaimed(row.ID, generation, 100)
	require.NoError(t, err)
	assert.Equal(t, RelayBillingSettlementAbandoned, claimed.Status)
}

func TestClaimRelayBillingSettlementFencesStaleGenerationWriter(t *testing.T) {
	truncateTables(t)
	row, err := CreateRelayBillingSettlement(&RelayBillingSettlement{
		EventID:       "relay:claim-fence",
		RequestID:     "claim-fence",
		UserID:        34,
		BillingSource: "wallet",
		PreConsumed:   10,
		ActualQuota:   10,
		Delta:         0,
		Status:        RelayBillingSettlementPending,
	})
	require.NoError(t, err)

	now := time.Now().Unix()
	generationOne, won, err := ClaimRelayBillingSettlementWithGeneration(row.ID, now+1, now)
	require.NoError(t, err)
	require.True(t, won)
	claimed, err := GetRelayBillingSettlementClaimed(row.ID, generationOne, now)
	require.NoError(t, err)

	generationTwo, won, err := ClaimRelayBillingSettlementWithGeneration(row.ID, now+120, now+1)
	require.NoError(t, err)
	require.True(t, won)
	assert.Greater(t, generationTwo, generationOne)

	claimed.Status = RelayBillingSettlementDone
	claimed.ClaimUntil = now + 1
	updated, err := SaveRelayBillingSettlementClaimed(claimed, generationOne)
	require.NoError(t, err)
	assert.False(t, updated, "a stale worker must not overwrite the newer claim")

	current, err := GetRelayBillingSettlement(row.ID)
	require.NoError(t, err)
	assert.Equal(t, generationTwo, current.ClaimGeneration)
	assert.Equal(t, RelayBillingSettlementPending, current.Status)
}

func TestFinalizeRelayBillingSettlementRequiresUnclaimedReservationAndFreezesTarget(t *testing.T) {
	truncateTables(t)
	row, err := CreateRelayBillingSettlement(&RelayBillingSettlement{
		EventID:       "relay:finalize-reservation",
		RequestID:     "finalize-reservation",
		UserID:        35,
		BillingSource: "wallet",
		PreConsumed:   100,
		TargetState:   RelayBillingTargetReserved,
		Status:        RelayBillingSettlementPending,
	})
	require.NoError(t, err)
	now := time.Now().Unix()
	_, won, err := ClaimRelayBillingSettlementWithGeneration(row.ID, now+120, now)
	require.NoError(t, err)
	require.True(t, won)

	final := *row
	final.ActualQuota = 80
	final.Delta = -20
	final.UsageNeeded = true
	final.LogPayload = `{"quota":80}`
	_, err = FinalizeRelayBillingSettlement(&final)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrRelayBillingSettlementClaimLost), "an active recovery claim must fence finalization")

	require.NoError(t, DB.Model(&RelayBillingSettlement{}).Where("id = ?", row.ID).Updates(map[string]interface{}{
		"claim_until": 0,
	}).Error)
	finalized, err := FinalizeRelayBillingSettlement(&final)
	require.NoError(t, err)
	assert.Equal(t, RelayBillingTargetFinalized, finalized.TargetState)
	assert.Equal(t, 80, finalized.ActualQuota)
	assert.Equal(t, -20, finalized.Delta)

	conflict := final
	conflict.ActualQuota = 70
	conflict.Delta = -30
	_, err = FinalizeRelayBillingSettlement(&conflict)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "conflicts with existing payload")
}

func TestRelayBillingSettlementReleaseRequiresActiveGenerationLease(t *testing.T) {
	truncateTables(t)
	row, err := CreateRelayBillingSettlement(&RelayBillingSettlement{
		EventID:       "relay:release-lease",
		RequestID:     "release-lease",
		UserID:        36,
		BillingSource: "wallet",
		PreConsumed:   10,
		TargetState:   RelayBillingTargetReserved,
		Status:        RelayBillingSettlementPending,
	})
	require.NoError(t, err)

	now := time.Now().Unix()
	generation, started, err := BeginRelayBillingSettlementRelease(row.RequestID, now+120)
	require.NoError(t, err)
	require.True(t, started)
	assert.Equal(t, int64(1), generation)

	resumed, err := ResumeRelayBillingSettlementRelease(row.RequestID, generation, now+240)
	require.NoError(t, err)
	assert.True(t, resumed)

	require.NoError(t, DB.Model(&RelayBillingSettlement{}).Where("id = ?", row.ID).
		Update("claim_until", now-1).Error)
	released, err := CompleteRelayBillingSettlementRelease(row.RequestID, generation)
	require.NoError(t, err)
	assert.False(t, released, "an expired request-side owner must not complete release")

	current, err := GetRelayBillingSettlement(row.ID)
	require.NoError(t, err)
	assert.Equal(t, RelayBillingTargetReleasing, current.TargetState)
	assert.Equal(t, generation, current.ClaimGeneration)
}

func TestTouchRelayBillingSettlementReservationRenewsOnlyOpenLease(t *testing.T) {
	truncateTables(t)
	now := time.Now().Unix()
	row, err := CreateRelayBillingSettlement(&RelayBillingSettlement{
		EventID:       "relay:reservation-heartbeat",
		RequestID:     "reservation-heartbeat",
		UserID:        37,
		BillingSource: "wallet",
		PreConsumed:   10,
		TargetState:   RelayBillingTargetReserved,
		Status:        RelayBillingSettlementPending,
		NextAt:        now - 1,
	})
	require.NoError(t, err)

	updated, err := TouchRelayBillingSettlementReservation(row.RequestID, now+120)
	require.NoError(t, err)
	assert.True(t, updated)
	current, err := GetRelayBillingSettlement(row.ID)
	require.NoError(t, err)
	assert.Equal(t, now+120, current.NextAt)

	require.NoError(t, DB.Model(&RelayBillingSettlement{}).Where("id = ?", row.ID).
		Update("claim_until", now+60).Error)
	updated, err = TouchRelayBillingSettlementReservation(row.RequestID, now+240)
	require.NoError(t, err)
	assert.False(t, updated, "heartbeat must not overwrite an active recovery claim")
}

func TestApplyRelayBillingUsageOnceIsIdempotentForZeroQuota(t *testing.T) {
	truncateTables(t)
	require.NoError(t, DB.Create(&User{Id: 33, Username: "usage-receipt", Quota: 1000}).Error)
	require.NoError(t, DB.Create(&Channel{Id: 33, Name: "usage-receipt-channel"}).Error)
	row, err := CreateRelayBillingSettlement(&RelayBillingSettlement{
		EventID:       "relay:usage-receipt",
		RequestID:     "usage-receipt",
		UserID:        33,
		ChannelID:     33,
		BillingSource: "wallet",
		PreConsumed:   0,
		ActualQuota:   0,
		Delta:         0,
		Status:        RelayBillingSettlementFinalizing,
		UsageNeeded:   true,
	})
	require.NoError(t, err)

	require.NoError(t, ApplyRelayBillingUsageOnce(row.ID, 0, true))
	require.NoError(t, ApplyRelayBillingUsageOnce(row.ID, 0, true))

	var user User
	require.NoError(t, DB.First(&user, 33).Error)
	assert.Zero(t, user.UsedQuota)
	assert.Equal(t, 1, user.RequestCount)
	var saved RelayBillingSettlement
	require.NoError(t, DB.First(&saved, row.ID).Error)
	assert.True(t, saved.UsageDone)
}

func TestRelayBillingSettlementReceiptIDsStayWithinDatabaseLimit(t *testing.T) {
	requestID := strings.Repeat("request-id-", 12)
	shortRequestID := "short-request"

	tests := []struct {
		name string
		got  func(string) string
	}{
		{name: "token settlement", got: RelayBillingSettlementTokenReceiptID},
		{name: "token refund", got: RelayBillingSettlementRefundTokenReceiptID},
		{name: "token refund source wallet", got: func(id string) string {
			return RelayBillingSettlementRefundTokenReceiptIDForSource(id, RelayBillingSourceWallet)
		}},
		{name: "token refund source subscription", got: func(id string) string {
			return RelayBillingSettlementRefundTokenReceiptIDForSource(id, RelayBillingSourceSubscription)
		}},
		{name: "token refund source legacy fallback", got: func(id string) string {
			return RelayBillingSettlementRefundTokenReceiptIDForSource(id, "desktop")
		}},
		{name: "token pre-consume source wallet", got: func(id string) string {
			return RelayBillingSettlementPreConsumeTokenReceiptIDForSource(id, RelayBillingSourceWallet)
		}},
		{name: "token pre-consume source subscription", got: func(id string) string {
			return RelayBillingSettlementPreConsumeTokenReceiptIDForSource(id, RelayBillingSourceSubscription)
		}},
		{name: "token pre-consume source legacy fallback", got: func(id string) string {
			return RelayBillingSettlementPreConsumeTokenReceiptIDForSource(id, "desktop")
		}},
		{name: "funding rollback", got: func(id string) string {
			return RelayBillingSettlementReservationRollbackReceiptID(id, 100)
		}},
		{name: "token rollback", got: func(id string) string {
			return RelayBillingSettlementReservationRollbackTokenReceiptID(id, 100)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.got(requestID)
			require.LessOrEqual(t, len(got), 64)
			require.NotEmpty(t, got)
			assert.Equal(t, got, tt.got(requestID), "receipt IDs must be deterministic")
			assert.NotEqual(t, got, tt.got(shortRequestID), "long IDs must not collapse to the short-ID result")
		})
	}

	assert.Equal(t,
		"relay-token:"+shortRequestID,
		RelayBillingSettlementTokenReceiptID(shortRequestID),
		"short request IDs must retain the existing readable format",
	)
	assert.NotEqual(t,
		RelayBillingSettlementReservationRollbackReceiptID(requestID, 100),
		RelayBillingSettlementReservationRollbackTokenReceiptID(requestID, 100),
		"funding and token rollback receipts must use separate namespaces",
	)
	// source 分族：同一 rid 下 wallet 与 subscription 的 pre-consume/refund
	// receipt 互不相同，且均不同于 legacy 无族 receipt。
	assert.NotEqual(t,
		RelayBillingSettlementPreConsumeTokenReceiptIDForSource(shortRequestID, RelayBillingSourceWallet),
		RelayBillingSettlementPreConsumeTokenReceiptIDForSource(shortRequestID, RelayBillingSourceSubscription),
		"wallet and subscription pre-consume receipts must use separate namespaces",
	)
	assert.NotEqual(t,
		RelayBillingSettlementPreConsumeTokenReceiptIDForSource(shortRequestID, RelayBillingSourceWallet),
		RelayBillingSettlementPreConsumeTokenReceiptID(shortRequestID),
		"source-scoped pre-consume receipts must differ from the legacy receipt",
	)
	assert.NotEqual(t,
		RelayBillingSettlementPreConsumeTokenReceiptIDForSource(shortRequestID, RelayBillingSourceSubscription),
		RelayBillingSettlementPreConsumeTokenReceiptID(shortRequestID),
		"source-scoped pre-consume receipts must differ from the legacy receipt",
	)
	assert.NotEqual(t,
		RelayBillingSettlementRefundTokenReceiptIDForSource(shortRequestID, RelayBillingSourceWallet),
		RelayBillingSettlementRefundTokenReceiptIDForSource(shortRequestID, RelayBillingSourceSubscription),
		"wallet and subscription refund receipts must use separate namespaces",
	)
	assert.NotEqual(t,
		RelayBillingSettlementRefundTokenReceiptIDForSource(shortRequestID, RelayBillingSourceWallet),
		RelayBillingSettlementRefundTokenReceiptID(shortRequestID),
		"source-scoped refund receipts must differ from the legacy receipt",
	)
	assert.Equal(t,
		RelayBillingSettlementPreConsumeTokenReceiptID(shortRequestID),
		RelayBillingSettlementPreConsumeTokenReceiptIDForSource(shortRequestID, ""),
		"unknown source must fall back to the legacy pre-consume receipt",
	)
	assert.Equal(t,
		RelayBillingSettlementRefundTokenReceiptID(shortRequestID),
		RelayBillingSettlementRefundTokenReceiptIDForSource(shortRequestID, "unknown"),
		"unknown source must fall back to the legacy refund receipt",
	)
}

// 回归：钱包信任旁路（额度充足跳过预扣）会让实际预扣为 0，与预留行冻结的
// 计划值不一致；渠道也在预留后才绑定。finalize 必须接受这种合法漂移并把
// pre_consumed 以实际值落库（行级校验 Delta == Actual - PreConsumed 依赖它），
// 同时仍要拒绝不同请求身份复用同一 event。
func TestFinalizeRelayBillingSettlementAcceptsActualPreConsumedFromTrustBypass(t *testing.T) {
	truncateTables(t)

	reserved := func(eventID, requestID string, tokenID int) *RelayBillingSettlement {
		row, err := CreateRelayBillingSettlement(&RelayBillingSettlement{
			EventID:         eventID,
			RequestID:       requestID,
			UserID:          38,
			ChannelID:       0,
			TokenID:         tokenID,
			BillingSource:   "wallet",
			PreConsumed:     100,
			PreConsumeState: RelayBillingPreConsumeCompleted,
			TargetState:     RelayBillingTargetReserved,
			Status:          RelayBillingSettlementPending,
		})
		require.NoError(t, err)
		return row
	}

	row := reserved("relay:finalize-trust-bypass", "finalize-trust-bypass", 38)
	finalized, err := FinalizeRelayBillingSettlement(&RelayBillingSettlement{
		EventID:         row.EventID,
		RequestID:       row.RequestID,
		UserID:          row.UserID,
		ChannelID:       251,
		TokenID:         row.TokenID,
		BillingSource:   row.BillingSource,
		PreConsumed:     0,
		ActualQuota:     120,
		Delta:           120,
		PreConsumeState: RelayBillingPreConsumeCompleted,
		TargetState:     RelayBillingTargetFinalized,
		Status:          RelayBillingSettlementPending,
		UsageNeeded:     true,
		LogPayload:      `{"quota":120}`,
	})
	require.NoError(t, err)
	assert.Equal(t, RelayBillingTargetFinalized, finalized.TargetState)
	assert.Equal(t, 0, finalized.PreConsumed, "finalize must persist the actual pre-consumed quota")
	assert.Equal(t, 120, finalized.Delta)

	reread, err := GetRelayBillingSettlement(row.ID)
	require.NoError(t, err)
	assert.Equal(t, 0, reread.PreConsumed)
	assert.Equal(t, 120, reread.ActualQuota)
	assert.Equal(t, 120, reread.Delta, "row must satisfy Delta == ActualQuota - PreConsumed after re-read validation")

	// 不同令牌复用同一 event 仍是身份冲突（稳定字段比对保留）。
	hijacked := reserved("relay:finalize-hijack", "finalize-hijack", 39)
	_, err = FinalizeRelayBillingSettlement(&RelayBillingSettlement{
		EventID:         hijacked.EventID,
		RequestID:       hijacked.RequestID,
		UserID:          hijacked.UserID,
		TokenID:         9999,
		BillingSource:   hijacked.BillingSource,
		PreConsumed:     0,
		ActualQuota:     120,
		Delta:           120,
		PreConsumeState: RelayBillingPreConsumeCompleted,
		TargetState:     RelayBillingTargetFinalized,
		Status:          RelayBillingSettlementPending,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "conflicts with existing reservation")
}
