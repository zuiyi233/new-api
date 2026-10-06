package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 本文件覆盖 token receipt 状态闭合（P1-C / P2-C）：
//   - RebindRelayBillingSettlementToSubscription 对 refunded debit 做完整
//     payload 校验，并验证对应 refund receipt 存在且 payload 完整匹配；
//     refund receipt 缺失/冲突或 debit payload 不匹配一律 fail-closed 报错，
//     绝不 rebind；settled/consumed 仍 (false, nil)；pending/未知状态报错。
//   - RefundRelayPreConsumedToken 的 refunded 幂等门禁：refund receipt 缺失/
//     不匹配报错且不再增加 token；settled/consumed 正常退款；pending/未知
//     状态报错且不改动 debit。
//   - token refund receipt 的合法终态只有 "settled"；status 为 refunded 的
//     refund receipt 是数据损坏（refunded 只属于 debit receipt），幂等门禁与
//     rebind 门禁一律 fail-closed 拒绝。
//   - 所有异常路径都不 rebind、不增加 token、不创建第二笔退款。

// seedRefundedScopedDebit 构造 scoped wallet 族 refunded debit + 可选的完整
// refund receipt，供 rebind/refund 门禁测试复用。
func seedRefundedScopedDebit(t *testing.T, requestID string, userID, tokenID, amount int, withRefundReceipt bool) {
	t.Helper()
	debitID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(requestID, RelayBillingSourceWallet)
	require.NoError(t, DB.Create(&SubscriptionPreConsumeRecord{
		RequestId:        debitID,
		UserId:           userID,
		TokenId:          tokenID,
		PreConsumed:      0,
		SettlementActual: int64(amount),
		SettlementDelta:  int64(amount),
		Status:           "refunded",
		ReceiptType:      TaskTokenSettlementReceipt,
	}).Error)
	if withRefundReceipt {
		require.NoError(t, DB.Create(&SubscriptionPreConsumeRecord{
			RequestId:        RelayBillingSettlementRefundTokenReceiptIDForSource(requestID, RelayBillingSourceWallet),
			UserId:           userID,
			TokenId:          tokenID,
			PreConsumed:      int64(amount),
			SettlementActual: 0,
			SettlementDelta:  -int64(amount),
			Status:           "settled",
			ReceiptType:      TaskTokenSettlementReceipt,
		}).Error)
	}
}

func seedLegacyRefundedDebit(t *testing.T, requestID string, userID, tokenID, amount int, withRefundReceipt bool) {
	t.Helper()
	require.NoError(t, DB.Create(&SubscriptionPreConsumeRecord{
		RequestId:        RelayBillingSettlementPreConsumeTokenReceiptID(requestID),
		UserId:           userID,
		TokenId:          tokenID,
		PreConsumed:      0,
		SettlementActual: int64(amount),
		SettlementDelta:  int64(amount),
		Status:           "refunded",
		ReceiptType:      TaskTokenSettlementReceipt,
	}).Error)
	if withRefundReceipt {
		require.NoError(t, DB.Create(&SubscriptionPreConsumeRecord{
			RequestId:        RelayBillingSettlementRefundTokenReceiptID(requestID),
			UserId:           userID,
			TokenId:          tokenID,
			PreConsumed:      int64(amount),
			SettlementActual: 0,
			SettlementDelta:  -int64(amount),
			Status:           "settled",
			ReceiptType:      TaskTokenSettlementReceipt,
		}).Error)
	}
}

func assertRebindBlockedWithErr(t *testing.T, requestID string, userID, tokenID, amount int) {
	t.Helper()
	rebound, err := RebindRelayBillingSettlementToSubscription(requestID, userID, tokenID, amount)
	require.Error(t, err, "fail-closed 门禁必须报错，不得静默放行")
	assert.False(t, rebound, "fail-closed 门禁不得 rebind")
	row := getRebindRow(t, requestID)
	assert.Equal(t, RelayBillingSourceWallet, row.BillingSource, "失败路径不得修改 settlement source")
	assert.Equal(t, RelayBillingPreConsumePending, row.PreConsumeState)
}

// TestRebindRefundedDebitPayloadMismatchFailsClosed scoped refunded debit 的
// payload 任一字段不匹配（user/token/amount/delta/type）→ fail-closed 错误，
// 不 rebind。
func TestRebindRefundedDebitPayloadMismatchFailsClosed(t *testing.T) {
	setupRelayBillingRebindTestDB(t)
	const (
		userID  = 8301
		tokenID = 8301
		amount  = 100
	)
	tests := []struct {
		name      string
		requestID string
		mutate    func(*SubscriptionPreConsumeRecord)
	}{
		{name: "user mismatch", requestID: "rb-pm-user", mutate: func(r *SubscriptionPreConsumeRecord) { r.UserId = userID + 1 }},
		{name: "token mismatch", requestID: "rb-pm-token", mutate: func(r *SubscriptionPreConsumeRecord) { r.TokenId = tokenID + 1 }},
		{name: "amount mismatch", requestID: "rb-pm-amount", mutate: func(r *SubscriptionPreConsumeRecord) { r.SettlementActual = amount - 1 }},
		{name: "delta mismatch", requestID: "rb-pm-delta", mutate: func(r *SubscriptionPreConsumeRecord) { r.SettlementDelta = amount + 1 }},
		{name: "type mismatch", requestID: "rb-pm-type", mutate: func(r *SubscriptionPreConsumeRecord) { r.ReceiptType = RelayBillingSettlementReceipt }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seedRebindReservation(t, tt.requestID, nil)
			seedRefundedScopedDebit(t, tt.requestID, userID, tokenID, amount, true)
			var debit SubscriptionPreConsumeRecord
			debitID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(tt.requestID, RelayBillingSourceWallet)
			require.NoError(t, DB.Where("request_id = ?", debitID).First(&debit).Error)
			tt.mutate(&debit)
			require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).Where("id = ?", debit.Id).Updates(map[string]interface{}{
				"user_id": debit.UserId, "token_id": debit.TokenId,
				"settlement_actual": debit.SettlementActual, "settlement_delta": debit.SettlementDelta,
				"receipt_type": debit.ReceiptType,
			}).Error)
			assertRebindBlockedWithErr(t, tt.requestID, userID, tokenID, amount)
		})
	}
}

// TestRebindLegacyRefundedDebitPayloadMismatchFailsClosed legacy refunded debit
// payload 不匹配 → fail-closed 错误，不 rebind。
func TestRebindLegacyRefundedDebitPayloadMismatchFailsClosed(t *testing.T) {
	setupRelayBillingRebindTestDB(t)
	const (
		userID  = 8301
		tokenID = 8301
		amount  = 100
	)
	const requestID = "rb-legacy-pm"
	seedRebindReservation(t, requestID, nil)
	seedLegacyRefundedDebit(t, requestID, userID, tokenID, amount, true)
	var debit SubscriptionPreConsumeRecord
	require.NoError(t, DB.Where("request_id = ?", RelayBillingSettlementPreConsumeTokenReceiptID(requestID)).First(&debit).Error)
	debit.SettlementActual = amount - 1
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).Where("id = ?", debit.Id).
		Update("settlement_actual", amount-1).Error)

	assertRebindBlockedWithErr(t, requestID, userID, tokenID, amount)
}

// TestRebindRefundedDebitMissingRefundReceiptFailsClosed refunded debit 但对应
// refund receipt 缺失 → fail-closed 错误，不 rebind。
func TestRebindRefundedDebitMissingRefundReceiptFailsClosed(t *testing.T) {
	setupRelayBillingRebindTestDB(t)
	const (
		userID  = 8301
		tokenID = 8301
		amount  = 100
	)
	const requestID = "rb-no-refund-receipt"
	seedRebindReservation(t, requestID, nil)
	seedRefundedScopedDebit(t, requestID, userID, tokenID, amount, false)

	assertRebindBlockedWithErr(t, requestID, userID, tokenID, amount)
}

// TestRebindRefundedDebitRefundReceiptPayloadMismatchFailsClosed refund receipt
// payload 任一字段不匹配（user/token/preConsumed/actual/delta/type/status）→
// fail-closed 错误，不 rebind。
func TestRebindRefundedDebitRefundReceiptPayloadMismatchFailsClosed(t *testing.T) {
	setupRelayBillingRebindTestDB(t)
	const (
		userID  = 8301
		tokenID = 8301
		amount  = 100
	)
	tests := []struct {
		name      string
		requestID string
		mutate    func(*SubscriptionPreConsumeRecord)
	}{
		{name: "refund user mismatch", requestID: "rb-rr-user", mutate: func(r *SubscriptionPreConsumeRecord) { r.UserId = userID + 1 }},
		{name: "refund token mismatch", requestID: "rb-rr-token", mutate: func(r *SubscriptionPreConsumeRecord) { r.TokenId = tokenID + 1 }},
		{name: "refund preConsumed mismatch", requestID: "rb-rr-pre", mutate: func(r *SubscriptionPreConsumeRecord) { r.PreConsumed = amount - 1 }},
		{name: "refund actual mismatch", requestID: "rb-rr-actual", mutate: func(r *SubscriptionPreConsumeRecord) { r.SettlementActual = amount - 1 }},
		{name: "refund delta mismatch", requestID: "rb-rr-delta", mutate: func(r *SubscriptionPreConsumeRecord) { r.SettlementDelta = -(amount - 1) }},
		{name: "refund type mismatch", requestID: "rb-rr-type", mutate: func(r *SubscriptionPreConsumeRecord) { r.ReceiptType = RelayBillingSettlementReceipt }},
		{name: "refund not applied", requestID: "rb-rr-pending", mutate: func(r *SubscriptionPreConsumeRecord) { r.Status = "pending" }},
		{name: "refund status refunded rejected", requestID: "rb-rr-status-refunded", mutate: func(r *SubscriptionPreConsumeRecord) { r.Status = "refunded" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seedRebindReservation(t, tt.requestID, nil)
			seedRefundedScopedDebit(t, tt.requestID, userID, tokenID, amount, true)
			var refund SubscriptionPreConsumeRecord
			refundID := RelayBillingSettlementRefundTokenReceiptIDForSource(tt.requestID, RelayBillingSourceWallet)
			require.NoError(t, DB.Where("request_id = ?", refundID).First(&refund).Error)
			tt.mutate(&refund)
			require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).Where("id = ?", refund.Id).Updates(map[string]interface{}{
				"user_id": refund.UserId, "token_id": refund.TokenId, "pre_consumed": refund.PreConsumed,
				"settlement_actual": refund.SettlementActual, "settlement_delta": refund.SettlementDelta,
				"receipt_type": refund.ReceiptType, "status": refund.Status,
			}).Error)
			assertRebindBlockedWithErr(t, tt.requestID, userID, tokenID, amount)
		})
	}
}

// TestRebindUnknownDebitStatusFailsClosed pending/空/未知 debit 状态（无退款
// 事实）→ fail-closed 错误，不 rebind。
func TestRebindUnknownDebitStatusFailsClosed(t *testing.T) {
	setupRelayBillingRebindTestDB(t)
	const (
		userID  = 8301
		tokenID = 8301
		amount  = 100
	)
	for _, status := range []string{"pending", "", "unknown"} {
		t.Run("status="+status, func(t *testing.T) {
			requestID := "rb-unknown-" + status
			if status == "" {
				requestID = "rb-unknown-empty"
			}
			seedRebindReservation(t, requestID, nil)
			require.NoError(t, DB.Create(&SubscriptionPreConsumeRecord{
				RequestId:        RelayBillingSettlementPreConsumeTokenReceiptIDForSource(requestID, RelayBillingSourceWallet),
				UserId:           userID,
				TokenId:          tokenID,
				PreConsumed:      0,
				SettlementActual: amount,
				SettlementDelta:  amount,
				Status:           status,
				ReceiptType:      TaskTokenSettlementReceipt,
			}).Error)
			assertRebindBlockedWithErr(t, requestID, userID, tokenID, amount)
		})
	}
}

// TestRefundRelayPreConsumedTokenRefundedDebitMissingRefundReceiptFailsClosed
// refunded debit 但 refund receipt 缺失 → 报错且 token 不再增加。
func TestRefundRelayPreConsumedTokenRefundedDebitMissingRefundReceiptFailsClosed(t *testing.T) {
	truncateTables(t)
	user := seedSourceScopedTokenUser(t, 8421, 1000)
	token := seedSourceScopedToken(t, 8421, user.Id, 1000)
	const rid = "refund-missing-rr"
	walletDebitID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(rid, RelayBillingSourceWallet)
	preConsumeTokenDebit(t, user.Id, token.Id, token.Key, walletDebitID, 100)
	// 模拟已退款但 refund receipt 缺失（数据丢失）。
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).
		Where("request_id = ?", walletDebitID).Update("status", "refunded").Error)
	assertTokenQuota(t, token.Id, 900, 100)

	err := RefundRelayPreConsumedToken(rid, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100)
	require.Error(t, err, "refund receipt 缺失必须 fail-closed 报错")
	assertTokenQuota(t, token.Id, 900, 100, "不得再次增加 token")
}

// TestRefundRelayPreConsumedTokenRefundedDebitRefundReceiptPayloadMismatch
// refunded debit + refund receipt payload 任一不匹配 → 报错且 token 不再增加、
// 不创建第二笔退款。
func TestRefundRelayPreConsumedTokenRefundedDebitRefundReceiptPayloadMismatch(t *testing.T) {
	truncateTables(t)
	user := seedSourceScopedTokenUser(t, 8422, 1000)
	token := seedSourceScopedToken(t, 8422, user.Id, 1000)
	const rid = "refund-pm-rr"
	walletDebitID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(rid, RelayBillingSourceWallet)
	preConsumeTokenDebit(t, user.Id, token.Id, token.Key, walletDebitID, 100)
	// 构造一条不匹配的 refund receipt（delta 不同）并把 debit 标记 refunded。
	require.NoError(t, DB.Create(&SubscriptionPreConsumeRecord{
		RequestId:        RelayBillingSettlementRefundTokenReceiptIDForSource(rid, RelayBillingSourceWallet),
		UserId:           user.Id,
		TokenId:          token.Id,
		PreConsumed:      100,
		SettlementActual: 0,
		SettlementDelta:  -50,
		Status:           "settled",
		ReceiptType:      TaskTokenSettlementReceipt,
	}).Error)
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).
		Where("request_id = ?", walletDebitID).Update("status", "refunded").Error)
	assertTokenQuota(t, token.Id, 900, 100)

	err := RefundRelayPreConsumedToken(rid, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100)
	require.Error(t, err, "refund receipt payload 冲突必须 fail-closed 报错")
	assertTokenQuota(t, token.Id, 900, 100, "不得再次增加 token")
	var count int64
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).
		Where("request_id = ?", RelayBillingSettlementRefundTokenReceiptIDForSource(rid, RelayBillingSourceWallet)).Count(&count).Error)
	assert.EqualValues(t, 1, count, "不得创建第二笔退款 receipt")
}

// TestRefundRelayPreConsumedTokenRefundedDebitIdempotentWhenRefundReceiptMatches
// refunded debit + refund receipt 完整匹配 → 幂等成功，不增加 token、不新增 receipt。
func TestRefundRelayPreConsumedTokenRefundedDebitIdempotentWhenRefundReceiptMatches(t *testing.T) {
	truncateTables(t)
	user := seedSourceScopedTokenUser(t, 8423, 1000)
	token := seedSourceScopedToken(t, 8423, user.Id, 1000)
	const rid = "refund-idem-rr"
	walletDebitID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(rid, RelayBillingSourceWallet)
	preConsumeTokenDebit(t, user.Id, token.Id, token.Key, walletDebitID, 100)
	// 真实退款路径：debit → refunded + refund receipt applied。
	require.NoError(t, RefundRelayPreConsumedToken(rid, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100))
	assertTokenQuota(t, token.Id, 1000, 0)
	assertTokenReceiptStatus(t, walletDebitID, "refunded")

	require.NoError(t, RefundRelayPreConsumedToken(rid, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100))
	assertTokenQuota(t, token.Id, 1000, 0, "幂等重放不得再次增加 token")
	var count int64
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).
		Where("request_id = ?", RelayBillingSettlementRefundTokenReceiptIDForSource(rid, RelayBillingSourceWallet)).Count(&count).Error)
	assert.EqualValues(t, 1, count, "幂等重放不得创建第二笔退款 receipt")
}

// TestRefundRelayPreConsumedTokenRefundedDebitRefundReceiptRefundedStatusRejected
// refunded debit + refund receipt 的 status 为 refunded（数据损坏：token refund
// receipt 合法终态只有 settled，refunded 只属于 debit receipt）→ 报错且 token
// 不再增加、不创建第二笔退款。
func TestRefundRelayPreConsumedTokenRefundedDebitRefundReceiptRefundedStatusRejected(t *testing.T) {
	truncateTables(t)
	user := seedSourceScopedTokenUser(t, 8425, 1000)
	token := seedSourceScopedToken(t, 8425, user.Id, 1000)
	const rid = "refund-rr-status-refunded"
	walletDebitID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(rid, RelayBillingSourceWallet)
	preConsumeTokenDebit(t, user.Id, token.Id, token.Key, walletDebitID, 100)
	// 构造一条 payload 完全匹配但 status 为 refunded 的 refund receipt（损坏数据），
	// 并把 debit 标记 refunded。
	require.NoError(t, DB.Create(&SubscriptionPreConsumeRecord{
		RequestId:        RelayBillingSettlementRefundTokenReceiptIDForSource(rid, RelayBillingSourceWallet),
		UserId:           user.Id,
		TokenId:          token.Id,
		PreConsumed:      100,
		SettlementActual: 0,
		SettlementDelta:  -100,
		Status:           "refunded",
		ReceiptType:      TaskTokenSettlementReceipt,
	}).Error)
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).
		Where("request_id = ?", walletDebitID).Update("status", "refunded").Error)
	assertTokenQuota(t, token.Id, 900, 100)

	err := RefundRelayPreConsumedToken(rid, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100)
	require.Error(t, err, "refund receipt 状态为 refunded 必须 fail-closed 报错")
	assertTokenQuota(t, token.Id, 900, 100, "不得再次增加 token")
	var count int64
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).
		Where("request_id = ?", RelayBillingSettlementRefundTokenReceiptIDForSource(rid, RelayBillingSourceWallet)).Count(&count).Error)
	assert.EqualValues(t, 1, count, "不得创建第二笔退款 receipt")
}

// TestRefundRelayPreConsumedTokenPendingAndUnknownStatusRejected pending/空/未知
// debit 状态 → 报错，不退款、不改动 debit 状态。
func TestRefundRelayPreConsumedTokenPendingAndUnknownStatusRejected(t *testing.T) {
	for _, status := range []string{"pending", "", "unknown"} {
		t.Run("status="+status, func(t *testing.T) {
			truncateTables(t)
			user := seedSourceScopedTokenUser(t, 8424, 1000)
			token := seedSourceScopedToken(t, 8424, user.Id, 1000)
			rid := "refund-status-" + status
			if status == "" {
				rid = "refund-status-empty"
			}
			walletDebitID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(rid, RelayBillingSourceWallet)
			preConsumeTokenDebit(t, user.Id, token.Id, token.Key, walletDebitID, 100)
			require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).
				Where("request_id = ?", walletDebitID).Update("status", status).Error)
			assertTokenQuota(t, token.Id, 900, 100)

			err := RefundRelayPreConsumedToken(rid, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100)
			require.Error(t, err, "pending/空/未知 debit 状态必须报错")
			assertTokenQuota(t, token.Id, 900, 100, "不得退款")
			assertTokenReceiptStatus(t, walletDebitID, status)
			var refundCount int64
			require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).
				Where("request_id = ?", RelayBillingSettlementRefundTokenReceiptIDForSource(rid, RelayBillingSourceWallet)).Count(&refundCount).Error)
			assert.Zero(t, refundCount, "不得创建 refund receipt")
		})
	}
}

// TestRefundRelayPreConsumedTokenDebitPayloadMismatch settled debit 的 payload
// 任一字段不匹配 → 报错，不退款、不改动 debit。
func TestRefundRelayPreConsumedTokenDebitPayloadMismatch(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*SubscriptionPreConsumeRecord)
	}{
		{name: "user mismatch", mutate: func(r *SubscriptionPreConsumeRecord) { r.UserId = r.UserId + 1 }},
		{name: "token mismatch", mutate: func(r *SubscriptionPreConsumeRecord) { r.TokenId = r.TokenId + 1 }},
		{name: "amount mismatch", mutate: func(r *SubscriptionPreConsumeRecord) { r.SettlementActual = r.SettlementActual - 1 }},
		{name: "type mismatch", mutate: func(r *SubscriptionPreConsumeRecord) { r.ReceiptType = RelayBillingSettlementReceipt }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			truncateTables(t)
			user := seedSourceScopedTokenUser(t, 8426, 1000)
			token := seedSourceScopedToken(t, 8426, user.Id, 1000)
			rid := "refund-debit-pm-" + tt.name
			walletDebitID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(rid, RelayBillingSourceWallet)
			preConsumeTokenDebit(t, user.Id, token.Id, token.Key, walletDebitID, 100)
			var debit SubscriptionPreConsumeRecord
			require.NoError(t, DB.Where("request_id = ?", walletDebitID).First(&debit).Error)
			tt.mutate(&debit)
			require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).Where("id = ?", debit.Id).Updates(map[string]interface{}{
				"user_id": debit.UserId, "token_id": debit.TokenId,
				"settlement_actual": debit.SettlementActual, "receipt_type": debit.ReceiptType,
			}).Error)

			err := RefundRelayPreConsumedToken(rid, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100)
			require.Error(t, err, "debit payload 冲突必须报错")
			assertTokenQuota(t, token.Id, 900, 100, "不得退款")
			assertTokenReceiptStatus(t, walletDebitID, "settled")
		})
	}
}
