package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 本文件覆盖 RefundRelayPreConsumedToken / MarkRelayTokenPreConsumeRolledBack
// 的 source 分族语义：token pre-consume/refund receipt 按资金来源分命名空间，
// 同一 requestID 的 wallet 与 subscription attempt 互不吞并（各自真实扣减/退款）；
// 存量 legacy 无族 receipt 由 legacy 兜底兼容，任 source 退款仍只退一次。

func seedSourceScopedTokenUser(t *testing.T, id, quota int) *User {
	t.Helper()
	user := &User{
		Id:       id,
		Username: fmt.Sprintf("token-source-%d", id),
		Password: "password123",
		Email:    fmt.Sprintf("token-source-%d@test.com", id),
		Quota:    quota,
	}
	require.NoError(t, DB.Create(user).Error)
	return user
}

func seedSourceScopedToken(t *testing.T, id, userID, remain int) *Token {
	t.Helper()
	token := &Token{
		Id:          id,
		UserId:      userID,
		Key:         fmt.Sprintf("token-source-%d", id),
		Name:        "token-source-test",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: remain,
		UsedQuota:   0,
	}
	require.NoError(t, DB.Create(token).Error)
	return token
}

func assertTokenQuota(t *testing.T, tokenID, wantRemain, wantUsed int, msgAndArgs ...interface{}) {
	t.Helper()
	var token Token
	require.NoError(t, DB.First(&token, tokenID).Error)
	assert.Equal(t, wantRemain, token.RemainQuota, msgAndArgs...)
	assert.Equal(t, wantUsed, token.UsedQuota, msgAndArgs...)
}

func preConsumeTokenDebit(t *testing.T, userID, tokenID int, tokenKey, receiptID string, amount int) {
	t.Helper()
	require.NoError(t, ApplyTaskTokenDeltaWithReceipt(receiptID, userID, tokenID, tokenKey, 0, int64(amount), amount))
}

func assertTokenReceiptStatus(t *testing.T, requestID, wantStatus string) {
	t.Helper()
	var record SubscriptionPreConsumeRecord
	require.NoError(t, DB.Where("request_id = ?", requestID).First(&record).Error)
	assert.Equal(t, wantStatus, record.Status)
}

func assertTokenRefundReceiptExists(t *testing.T, requestID string) {
	t.Helper()
	var record SubscriptionPreConsumeRecord
	require.NoError(t, DB.Where("request_id = ?", requestID).First(&record).Error)
	assert.Equal(t, TaskTokenSettlementReceipt, record.ReceiptType)
	assert.Equal(t, "settled", record.Status)
}

// TestRefundRelayPreConsumedTokenSourceScoped 同一 requestID 下 wallet 与
// subscription attempt 各自真实扣/退：wallet 族退款只动 wallet 族 debit，
// subscription 族退款只动 subscription 族 debit，总额守恒，重复退款幂等，
// legacy 无族 receipt 不得出现。
func TestRefundRelayPreConsumedTokenSourceScoped(t *testing.T) {
	truncateTables(t)
	user := seedSourceScopedTokenUser(t, 8401, 1000)
	token := seedSourceScopedToken(t, 8401, user.Id, 1000)

	const rid = "src-scoped-race"
	walletDebitID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(rid, RelayBillingSourceWallet)
	subDebitID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(rid, RelayBillingSourceSubscription)

	preConsumeTokenDebit(t, user.Id, token.Id, token.Key, walletDebitID, 100)
	preConsumeTokenDebit(t, user.Id, token.Id, token.Key, subDebitID, 100)
	assertTokenQuota(t, token.Id, 800, 200)

	require.NoError(t, RefundRelayPreConsumedToken(rid, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100))
	assertTokenQuota(t, token.Id, 900, 100)
	require.NoError(t, RefundRelayPreConsumedToken(rid, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100))
	assertTokenQuota(t, token.Id, 900, 100, "wallet 族重复退款必须幂等")

	require.NoError(t, RefundRelayPreConsumedToken(rid, RelayBillingSourceSubscription, user.Id, token.Id, token.Key, 100))
	assertTokenQuota(t, token.Id, 1000, 0)
	require.NoError(t, RefundRelayPreConsumedToken(rid, RelayBillingSourceSubscription, user.Id, token.Id, token.Key, 100))
	assertTokenQuota(t, token.Id, 1000, 0, "subscription 族重复退款必须幂等")

	assertTokenReceiptStatus(t, walletDebitID, "refunded")
	assertTokenReceiptStatus(t, subDebitID, "refunded")
	assertTokenRefundReceiptExists(t, RelayBillingSettlementRefundTokenReceiptIDForSource(rid, RelayBillingSourceWallet))
	assertTokenRefundReceiptExists(t, RelayBillingSettlementRefundTokenReceiptIDForSource(rid, RelayBillingSourceSubscription))

	var legacyCount int64
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).
		Where("request_id IN ?", []string{
			RelayBillingSettlementPreConsumeTokenReceiptID(rid),
			RelayBillingSettlementRefundTokenReceiptID(rid),
		}).Count(&legacyCount).Error)
	assert.Zero(t, legacyCount, "分族流程不得产生 legacy 无族 receipt")
}

// TestRefundRelayPreConsumedTokenLegacyFallback 只有 legacy `relay-pre-token:{rid}`
// debit 时，任一 source 退款都命中 legacy 族（兼容存量行），退款 receipt 同族，
// 换 source 重放幂等。
func TestRefundRelayPreConsumedTokenLegacyFallback(t *testing.T) {
	truncateTables(t)
	user := seedSourceScopedTokenUser(t, 8402, 1000)
	token := seedSourceScopedToken(t, 8402, user.Id, 1000)

	const rid = "legacy-inflight"
	legacyDebitID := RelayBillingSettlementPreConsumeTokenReceiptID(rid)
	preConsumeTokenDebit(t, user.Id, token.Id, token.Key, legacyDebitID, 100)
	assertTokenQuota(t, token.Id, 900, 100)

	require.NoError(t, RefundRelayPreConsumedToken(rid, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100))
	assertTokenQuota(t, token.Id, 1000, 0)
	assertTokenReceiptStatus(t, legacyDebitID, "refunded")
	assertTokenRefundReceiptExists(t, RelayBillingSettlementRefundTokenReceiptID(rid))

	require.NoError(t, RefundRelayPreConsumedToken(rid, RelayBillingSourceSubscription, user.Id, token.Id, token.Key, 100))
	assertTokenQuota(t, token.Id, 1000, 0, "换 source 重放必须幂等")
	require.NoError(t, RefundRelayPreConsumedToken(rid, "desktop", user.Id, token.Id, token.Key, 100))
	assertTokenQuota(t, token.Id, 1000, 0)

	var scopedCount int64
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).
		Where("request_id IN ?", []string{
			RelayBillingSettlementPreConsumeTokenReceiptIDForSource(rid, RelayBillingSourceWallet),
			RelayBillingSettlementPreConsumeTokenReceiptIDForSource(rid, RelayBillingSourceSubscription),
			RelayBillingSettlementRefundTokenReceiptIDForSource(rid, RelayBillingSourceWallet),
			RelayBillingSettlementRefundTokenReceiptIDForSource(rid, RelayBillingSourceSubscription),
		}).Count(&scopedCount).Error)
	assert.Zero(t, scopedCount, "legacy 兜底流程不得产生 source 分族 receipt")
}

// TestRefundRelayPreConsumedTokenScopedQueryDBErrorNoLegacyRefund（P1-B 测试 B1）
// source-scoped debit 查询 DB 失败时：返回错误、不创建任何 refund receipt、
// token 余额不变、原 debit 状态不被错误修改；DB 恢复后重试成功。
func TestRefundRelayPreConsumedTokenScopedQueryDBErrorNoLegacyRefund(t *testing.T) {
	truncateTables(t)
	user := seedSourceScopedTokenUser(t, 8410, 1000)
	token := seedSourceScopedToken(t, 8410, user.Id, 1000)

	const rid = "scoped-db-error"
	walletDebitID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(rid, RelayBillingSourceWallet)
	preConsumeTokenDebit(t, user.Id, token.Id, token.Key, walletDebitID, 100)
	assertTokenQuota(t, token.Id, 900, 100)

	// 构造"settlement 读取可用但 token receipt 表缺失"的确定性查询失败。
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&User{}, &Token{}))
	originalDB := DB
	DB = db
	t.Cleanup(func() { DB = originalDB })

	err = RefundRelayPreConsumedToken(rid, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100)
	require.Error(t, err, "scoped debit 查询失败必须返回错误，不得静默回退 legacy")

	DB = originalDB
	var refundCount int64
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).
		Where("request_id IN ?", []string{
			RelayBillingSettlementRefundTokenReceiptIDForSource(rid, RelayBillingSourceWallet),
			RelayBillingSettlementRefundTokenReceiptID(rid),
		}).Count(&refundCount).Error)
	assert.Zero(t, refundCount, "查询失败不得创建 legacy 或 source refund receipt")
	assertTokenQuota(t, token.Id, 900, 100, "查询失败不得改变 token 余额")
	assertTokenReceiptStatus(t, walletDebitID, "settled") // 原 debit 状态未被错误修改

	// DB 恢复后可以正常重试（退款恰好一次）。
	require.NoError(t, RefundRelayPreConsumedToken(rid, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100))
	assertTokenQuota(t, token.Id, 1000, 0)
	assertTokenReceiptStatus(t, walletDebitID, "refunded")
}

// TestRefundRelayPreConsumedTokenFamilySelection（P1-B 测试 B2）
// receipt 族选择严格按设计：无 debit → 不退款；只有 legacy debit → legacy 退款族；
// 只有 source-scoped debit → source 退款族；scoped 查询明确 not found 时允许
// legacy 兜底（由"只有 legacy debit"覆盖）。
func TestRefundRelayPreConsumedTokenFamilySelection(t *testing.T) {
	truncateTables(t)
	user := seedSourceScopedTokenUser(t, 8411, 1000)
	token := seedSourceScopedToken(t, 8411, user.Id, 1000)

	// 两者都不存在：退款 no-op，不产生任何 receipt。
	const ridNone = "family-none"
	require.NoError(t, RefundRelayPreConsumedToken(ridNone, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100))
	assertTokenQuota(t, token.Id, 1000, 0)
	var count int64
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).
		Where("request_id LIKE ?", "family-none%").
		Count(&count).Error)
	assert.Zero(t, count, "无 debit 时不得产生任何 refund receipt")

	// 只有 legacy debit（scoped 明确 not found）→ legacy 退款族。
	const ridLegacy = "family-legacy"
	legacyDebitID := RelayBillingSettlementPreConsumeTokenReceiptID(ridLegacy)
	preConsumeTokenDebit(t, user.Id, token.Id, token.Key, legacyDebitID, 100)
	require.NoError(t, RefundRelayPreConsumedToken(ridLegacy, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100))
	assertTokenQuota(t, token.Id, 1000, 0)
	assertTokenReceiptStatus(t, legacyDebitID, "refunded")
	assertTokenRefundReceiptExists(t, RelayBillingSettlementRefundTokenReceiptID(ridLegacy))
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).
		Where("request_id = ?", RelayBillingSettlementRefundTokenReceiptIDForSource(ridLegacy, RelayBillingSourceWallet)).
		Count(&count).Error)
	assert.Zero(t, count, "legacy 兜底流程不得产生 source 分族 refund receipt")

	// 只有 source-scoped debit → source 退款族。
	const ridScoped = "family-scoped"
	walletDebitID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(ridScoped, RelayBillingSourceWallet)
	preConsumeTokenDebit(t, user.Id, token.Id, token.Key, walletDebitID, 100)
	require.NoError(t, RefundRelayPreConsumedToken(ridScoped, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100))
	assertTokenQuota(t, token.Id, 1000, 0)
	assertTokenReceiptStatus(t, walletDebitID, "refunded")
	assertTokenRefundReceiptExists(t, RelayBillingSettlementRefundTokenReceiptIDForSource(ridScoped, RelayBillingSourceWallet))
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).
		Where("request_id = ?", RelayBillingSettlementRefundTokenReceiptID(ridScoped)).
		Count(&count).Error)
	assert.Zero(t, count, "source 分族流程不得产生 legacy refund receipt")
}

// TestRefundRelayPreConsumedTokenSessionThenRecoveryOnce（P1-B 测试 B3）
// session refund 与 recovery retry 共用同一 source-aware helper：token 至多归还
// 一次，debit 最终 refunded，不并存 legacy 与 source 两组有效 refund。
func TestRefundRelayPreConsumedTokenSessionThenRecoveryOnce(t *testing.T) {
	truncateTables(t)
	user := seedSourceScopedTokenUser(t, 8412, 1000)
	token := seedSourceScopedToken(t, 8412, user.Id, 1000)

	const rid = "session-then-recovery"
	walletDebitID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(rid, RelayBillingSourceWallet)
	preConsumeTokenDebit(t, user.Id, token.Id, token.Key, walletDebitID, 100)
	assertTokenQuota(t, token.Id, 900, 100)

	// session refund。
	require.NoError(t, RefundRelayPreConsumedToken(rid, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100))
	assertTokenQuota(t, token.Id, 1000, 0)
	assertTokenReceiptStatus(t, walletDebitID, "refunded")

	// recovery retry：幂等，不二次退款。
	require.NoError(t, RefundRelayPreConsumedToken(rid, RelayBillingSourceWallet, user.Id, token.Id, token.Key, 100))
	assertTokenQuota(t, token.Id, 1000, 0, "recovery 重试不得二次退款")
	assertTokenReceiptStatus(t, walletDebitID, "refunded")

	var refundCount int64
	require.NoError(t, DB.Model(&SubscriptionPreConsumeRecord{}).
		Where("request_id IN ?", []string{
			RelayBillingSettlementRefundTokenReceiptIDForSource(rid, RelayBillingSourceWallet),
			RelayBillingSettlementRefundTokenReceiptID(rid),
		}).Count(&refundCount).Error)
	assert.EqualValues(t, 1, refundCount, "两个 receipt family 不得各自产生一次 refund")
}

// TestApplyTaskTokenDeltaUnlimitedOverMaxInt32NotExhausted unlimited 令牌
// used_quota 越过 int32 边界后,守卫条件 used_quota <= MaxQuota-amount 恒假,
// 不得掉入 fail-closed 兜底被错误置为 exhausted(2026-11-28 生产故障 token
// id=22: used_quota=2147543117,启用后一次结算即被置耗尽);unlimited 结算
// 只累计 used_quota,不动 remain/status。
func TestApplyTaskTokenDeltaUnlimitedOverMaxInt32NotExhausted(t *testing.T) {
	truncateTables(t)
	user := seedSourceScopedTokenUser(t, 8420, 1000)
	token := seedSourceScopedToken(t, 8420, user.Id, 0)
	seedUsed := int64(common.MaxQuota) + 59470 // 生产实况 used_quota=2147543117
	require.NoError(t, DB.Model(&Token{}).Where("id = ?", token.Id).
		Updates(map[string]interface{}{"unlimited_quota": true, "used_quota": seedUsed}).Error)

	const amount = 500
	preConsumeTokenDebit(t, user.Id, token.Id, token.Key, "unlimited-over-max-debit", amount)

	var fresh Token
	require.NoError(t, DB.First(&fresh, token.Id).Error)
	assert.Equal(t, common.TokenStatusEnabled, fresh.Status, "unlimited 令牌结算不得被置为 exhausted")
	assert.Equal(t, seedUsed+amount, int64(fresh.UsedQuota))
	assert.Equal(t, 0, fresh.RemainQuota, "unlimited 结算只累计 used,不动 remain")
	assertTokenReceiptStatus(t, "unlimited-over-max-debit", "settled")
}

// TestApplyTaskTokenDeltaNonUnlimitedInsufficientRemainExhausted 非 unlimited
// 令牌余额不足以覆盖实际消费时,仍按 fail-closed 语义置 exhausted:
// remain 归零、used 记实际消费、receipt 推进为 settled。
func TestApplyTaskTokenDeltaNonUnlimitedInsufficientRemainExhausted(t *testing.T) {
	truncateTables(t)
	user := seedSourceScopedTokenUser(t, 8421, 1000)
	token := seedSourceScopedToken(t, 8421, user.Id, 10)

	const amount = 100
	preConsumeTokenDebit(t, user.Id, token.Id, token.Key, "insufficient-remain-debit", amount)

	var fresh Token
	require.NoError(t, DB.First(&fresh, token.Id).Error)
	assert.Equal(t, common.TokenStatusExhausted, fresh.Status)
	assert.Equal(t, 0, fresh.RemainQuota)
	assert.Equal(t, amount, fresh.UsedQuota)
	assertTokenReceiptStatus(t, "insufficient-remain-debit", "settled")
}

// TestTryReserveTokenQuotaUnlimitedOverMaxInt32NotRejected unlimited 令牌在
// 预扣阶段（BATCH_UPDATE 关闭时走 decreaseTokenQuota）不得因累计 used 越过
// int32 边界被判定"额度不足"；限额令牌的 int32 守卫保持不变。
func TestTryReserveTokenQuotaUnlimitedOverMaxInt32NotRejected(t *testing.T) {
	truncateTables(t)
	user := seedSourceScopedTokenUser(t, 8422, 1000)
	token := seedSourceScopedToken(t, 8422, user.Id, 0)
	seedUsed := int64(common.MaxQuota) + 59470 // 生产实况 used_quota=2147543117
	require.NoError(t, DB.Model(&Token{}).Where("id = ?", token.Id).
		Updates(map[string]interface{}{"unlimited_quota": true, "used_quota": seedUsed}).Error)

	const amount = 500
	reserved, err := TryReserveTokenQuota(token.Id, token.Key, amount, true)
	require.NoError(t, err)
	assert.True(t, reserved)

	var fresh Token
	require.NoError(t, DB.First(&fresh, token.Id).Error)
	assert.Equal(t, common.TokenStatusEnabled, fresh.Status, "unlimited 预扣不得改动 status")
	assert.Equal(t, -amount, fresh.RemainQuota, "unlimited 预扣仍按历史语义扣 remain")
	assert.Equal(t, seedUsed+int64(amount), int64(fresh.UsedQuota))
}
