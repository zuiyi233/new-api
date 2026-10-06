package model

import (
	"errors"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 本文件覆盖 RebindRelayBillingSettlementToSubscription 的守卫契约：
//   - 仅当行是 wallet + reserved + pending + 各 Done=false + 无活跃 claim +
//     身份匹配 + 无 wallet debit receipt 时才 (true, nil)，且行 BillingSource 变为
//     "subscription"；
//   - 其余一切状态（已重绑/已终结/释放中/已完成预扣/任一 Done/活跃 claim/
//     身份不匹配/存在 wallet debit receipt/无行）一律 (false, nil)，无副作用；
//   - 参数错误与 DB 故障返回 (false, error)，绝不误报成功。

func setupRelayBillingRebindTestDB(t *testing.T) {
	t.Helper()
	truncateTables(t)
	// 测试 Main（task_cas_test.go）的 AutoMigrate 未包含 WalletQuotaAdjustmentReceipt，
	// 此处补迁移（SQLite 下幂等）。
	require.NoError(t, DB.AutoMigrate(&WalletQuotaAdjustmentReceipt{}))
	require.NoError(t, DB.Exec("DELETE FROM wallet_quota_adjustment_receipts").Error)
}

func seedRebindReservation(t *testing.T, requestID string, mutate func(*RelayBillingSettlement)) *RelayBillingSettlement {
	t.Helper()
	now := common.GetTimestamp()
	row := &RelayBillingSettlement{
		EventID:         RelayBillingSettlementEventID(requestID),
		RequestID:       requestID,
		UserID:          8301,
		TokenID:         8301,
		BillingSource:   "wallet",
		PreConsumed:     100,
		PreConsumeState: RelayBillingPreConsumePending,
		TargetState:     RelayBillingTargetReserved,
		Status:          RelayBillingSettlementPending,
		NextAt:          now + 3600,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if mutate != nil {
		mutate(row)
	}
	require.NoError(t, DB.Create(row).Error)
	return row
}

func getRebindRow(t *testing.T, requestID string) *RelayBillingSettlement {
	t.Helper()
	var row RelayBillingSettlement
	require.NoError(t, DB.Where("event_id = ?", RelayBillingSettlementEventID(requestID)).First(&row).Error)
	return &row
}

func TestRebindRelayBillingSettlementToSubscription(t *testing.T) {
	setupRelayBillingRebindTestDB(t)

	const (
		userID  = 8301
		tokenID = 8301
	)

	tests := []struct {
		name                string
		requestID           string
		callUserID          int
		callTokenID         int
		callPre             int
		seed                bool
		mutate              func(*RelayBillingSettlement)
		withDebit           bool
		expectRebound       bool
		expectBillingSource string
		expectErr           bool
	}{
		{name: "success", requestID: "rb-ok", callUserID: userID, callTokenID: tokenID, callPre: 100, seed: true, expectRebound: true, expectBillingSource: "subscription"},
		{name: "no row", requestID: "rb-missing", callUserID: userID, callTokenID: tokenID, callPre: 100, seed: false},
		{name: "already subscription", requestID: "rb-sub", callUserID: userID, callTokenID: tokenID, callPre: 100, seed: true, mutate: func(r *RelayBillingSettlement) { r.BillingSource = "subscription" }, expectBillingSource: "subscription"},
		{name: "finalized", requestID: "rb-finalized", callUserID: userID, callTokenID: tokenID, callPre: 100, seed: true, mutate: func(r *RelayBillingSettlement) {
			r.TargetState = RelayBillingTargetFinalized
			r.ActualQuota = 80
			r.Delta = -20
		}},
		{name: "releasing", requestID: "rb-releasing", callUserID: userID, callTokenID: tokenID, callPre: 100, seed: true, mutate: func(r *RelayBillingSettlement) {
			r.TargetState = RelayBillingTargetReleasing
			r.Status = RelayBillingSettlementFinalizing
			r.ClaimUntil = common.GetTimestamp() + 120
			r.ClaimGeneration = 1
		}},
		{name: "released", requestID: "rb-released", callUserID: userID, callTokenID: tokenID, callPre: 100, seed: true, mutate: func(r *RelayBillingSettlement) {
			r.TargetState = RelayBillingTargetReleased
			r.Status = RelayBillingSettlementReleased
		}},
		{name: "pre consume completed", requestID: "rb-completed", callUserID: userID, callTokenID: tokenID, callPre: 100, seed: true, mutate: func(r *RelayBillingSettlement) {
			r.PreConsumeState = RelayBillingPreConsumeCompleted
		}},
		{name: "funding done", requestID: "rb-funding", callUserID: userID, callTokenID: tokenID, callPre: 100, seed: true, mutate: func(r *RelayBillingSettlement) { r.FundingDone = true }},
		{name: "token done", requestID: "rb-token", callUserID: userID, callTokenID: tokenID, callPre: 100, seed: true, mutate: func(r *RelayBillingSettlement) { r.TokenDone = true }},
		{name: "consume done", requestID: "rb-consume", callUserID: userID, callTokenID: tokenID, callPre: 100, seed: true, mutate: func(r *RelayBillingSettlement) { r.ConsumeDone = true }},
		{name: "log done", requestID: "rb-log", callUserID: userID, callTokenID: tokenID, callPre: 100, seed: true, mutate: func(r *RelayBillingSettlement) { r.LogDone = true }},
		{name: "usage done", requestID: "rb-usage", callUserID: userID, callTokenID: tokenID, callPre: 100, seed: true, mutate: func(r *RelayBillingSettlement) { r.UsageDone = true }},
		{name: "active claim", requestID: "rb-claim", callUserID: userID, callTokenID: tokenID, callPre: 100, seed: true, mutate: func(r *RelayBillingSettlement) { r.ClaimUntil = common.GetTimestamp() + 3600 }},
		{name: "user mismatch", requestID: "rb-user-mm", callUserID: 9999, callTokenID: tokenID, callPre: 100, seed: true},
		{name: "token mismatch", requestID: "rb-token-mm", callUserID: userID, callTokenID: 9999, callPre: 100, seed: true},
		{name: "pre consumed mismatch", requestID: "rb-pre-mm", callUserID: userID, callTokenID: tokenID, callPre: 50, seed: true},
		{name: "wallet debit receipt exists", requestID: "rb-debit", callUserID: userID, callTokenID: tokenID, callPre: 100, seed: true, withDebit: true},
		{name: "empty request id", requestID: "   ", callUserID: userID, callTokenID: tokenID, callPre: 100, seed: false, expectErr: true},
		{name: "invalid user id", requestID: "rb-bad-user", callUserID: 0, callTokenID: tokenID, callPre: 100, seed: false, expectErr: true},
		{name: "pre consumed too large", requestID: "rb-bad-pre", callUserID: userID, callTokenID: tokenID, callPre: common.MaxQuota + 1, seed: false, expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.seed {
				seeded := seedRebindReservation(t, tt.requestID, tt.mutate)
				if tt.withDebit {
					now := common.GetTimestamp()
					require.NoError(t, DB.Create(&WalletQuotaAdjustmentReceipt{
						RequestID: RelayBillingSettlementPreConsumeWalletReceiptID(tt.requestID),
						UserID:    seeded.UserID,
						Delta:     -seeded.PreConsumed,
						Status:    "applied",
						CreatedAt: now,
						UpdatedAt: now,
					}).Error)
				}
			}

			rebound, err := RebindRelayBillingSettlementToSubscription(tt.requestID, tt.callUserID, tt.callTokenID, tt.callPre)
			if tt.expectErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.expectRebound, rebound)

			if tt.seed {
				// 不变量：rebind 只允许 BillingSource wallet→subscription；
				// 任何失败路径不得改变行。
				row := getRebindRow(t, tt.requestID)
				want := tt.expectBillingSource
				if want == "" {
					want = "wallet"
				}
				assert.Equal(t, want, row.BillingSource)
			}
		})
	}
}

func TestRebindRelayBillingSettlementToSubscription_DBFailureIsError(t *testing.T) {
	setupRelayBillingRebindTestDB(t)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	originalDB := DB
	DB = db
	t.Cleanup(func() { DB = originalDB })

	_, err = RebindRelayBillingSettlementToSubscription("rb-db-fail", 8301, 8301, 100)
	require.Error(t, err)
}

// TestRebindRefusesAfterDurableDebitClaim 顺序：durable debit-claim 赢（quota
// 扣减、receipt 恰 1 条 applied、行 completed）→ 再 rebind 必须 (false, nil)，
// 行 source 仍 wallet，余额不再变动。
func TestRebindRefusesAfterDurableDebitClaim(t *testing.T) {
	setupRelayBillingRebindTestDB(t)
	const (
		userID  = 8301
		tokenID = 8301
	)
	seedWalletQuotaUser(t, userID, 500)
	seedRebindReservation(t, "rb-after-debit", nil)

	require.NoError(t, ApplyRelayBillingWalletDebitWithSettlementClaim("rb-after-debit", userID, 100))
	assertWalletQuota(t, userID, 400)
	var receipt WalletQuotaAdjustmentReceipt
	require.NoError(t, DB.Where("request_id = ?", RelayBillingSettlementPreConsumeWalletReceiptID("rb-after-debit")).First(&receipt).Error)
	assert.Equal(t, "applied", receipt.Status)
	assert.Equal(t, -100, receipt.Delta)

	rebound, err := RebindRelayBillingSettlementToSubscription("rb-after-debit", userID, tokenID, 100)
	require.NoError(t, err)
	assert.False(t, rebound, "debit-claim 已赢，禁止重绑")
	row := getRebindRow(t, "rb-after-debit")
	assert.Equal(t, RelayBillingSourceWallet, row.BillingSource)
	assert.Equal(t, RelayBillingPreConsumeCompleted, row.PreConsumeState)
	assertWalletQuota(t, userID, 400)
}

// TestDurableDebitClaimRefusesAfterRebind 顺序：先 rebind 赢 → 再 debit-claim
// 必须 ErrRelayBillingSourceClaimLost，quota 分文不动、receipt 零条。
func TestDurableDebitClaimRefusesAfterRebind(t *testing.T) {
	setupRelayBillingRebindTestDB(t)
	const (
		userID  = 8301
		tokenID = 8301
	)
	seedWalletQuotaUser(t, userID, 500)
	seedRebindReservation(t, "rb-before-debit", nil)

	rebound, err := RebindRelayBillingSettlementToSubscription("rb-before-debit", userID, tokenID, 100)
	require.NoError(t, err)
	assert.True(t, rebound)

	err = ApplyRelayBillingWalletDebitWithSettlementClaim("rb-before-debit", userID, 100)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrRelayBillingSourceClaimLost), "rebind 已赢，debit-claim 必须输，got: %v", err)
	assertWalletQuota(t, userID, 500)
	assertNoWalletAdjustmentReceipts(t)
	row := getRebindRow(t, "rb-before-debit")
	assert.Equal(t, RelayBillingSourceSubscription, row.BillingSource)
	assert.Equal(t, RelayBillingPreConsumePending, row.PreConsumeState)
}

// TestDurableDebitClaimReplayDoesNotDoubleCharge debit-claim 成功后同参重放：
// 返回 ErrRelayBillingSourceClaimLost（completed 行守卫拒绝），quota 只扣一次、
// receipt 仍 1 条、行状态不变。
func TestDurableDebitClaimReplayDoesNotDoubleCharge(t *testing.T) {
	setupRelayBillingRebindTestDB(t)
	const userID = 8301
	seedWalletQuotaUser(t, userID, 500)
	seedRebindReservation(t, "rb-replay-debit", nil)

	require.NoError(t, ApplyRelayBillingWalletDebitWithSettlementClaim("rb-replay-debit", userID, 100))
	assertWalletQuota(t, userID, 400)

	err := ApplyRelayBillingWalletDebitWithSettlementClaim("rb-replay-debit", userID, 100)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrRelayBillingSourceClaimLost), "重放必须 claim-lost，不得双扣，got: %v", err)
	assertWalletQuota(t, userID, 400)
	var count int64
	require.NoError(t, DB.Model(&WalletQuotaAdjustmentReceipt{}).
		Where("request_id = ?", RelayBillingSettlementPreConsumeWalletReceiptID("rb-replay-debit")).Count(&count).Error)
	assert.EqualValues(t, 1, count, "receipt 仍 1 条")
	row := getRebindRow(t, "rb-replay-debit")
	assert.Equal(t, RelayBillingSourceWallet, row.BillingSource)
	assert.Equal(t, RelayBillingPreConsumeCompleted, row.PreConsumeState)
}

// TestRebindRelayBillingSettlementTokenReceiptGuard rebind 还必须检查同一 request
// 的 wallet token pre-consume receipt：settled/consumed 一律禁止（token 仍被扣着，
// 订阅回退会二次扣减）；refunded 或明确不存在时允许；legacy 兜底同规则。
func TestRebindRelayBillingSettlementTokenReceiptGuard(t *testing.T) {
	setupRelayBillingRebindTestDB(t)
	const (
		userID  = 8301
		tokenID = 8301
	)
	seedWalletQuotaUser(t, userID, 500)

	seedTokenReceipt := func(t *testing.T, requestID, family, status string, amount int) {
		t.Helper()
		receiptID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(requestID, family)
		require.NoError(t, DB.Create(&SubscriptionPreConsumeRecord{
			RequestId:        receiptID,
			UserId:           userID,
			TokenId:          tokenID,
			PreConsumed:      0,
			SettlementActual: int64(amount),
			SettlementDelta:  int64(amount),
			Status:           status,
			ReceiptType:      TaskTokenSettlementReceipt,
		}).Error)
	}
	seedLegacyTokenReceipt := func(t *testing.T, requestID, status string, amount int) {
		t.Helper()
		require.NoError(t, DB.Create(&SubscriptionPreConsumeRecord{
			RequestId:        RelayBillingSettlementPreConsumeTokenReceiptID(requestID),
			UserId:           userID,
			TokenId:          tokenID,
			PreConsumed:      0,
			SettlementActual: int64(amount),
			SettlementDelta:  int64(amount),
			Status:           status,
			ReceiptType:      TaskTokenSettlementReceipt,
		}).Error)
	}
	seedTokenRefundReceipt := func(t *testing.T, requestID, family string, amount int) {
		t.Helper()
		refundID := RelayBillingSettlementRefundTokenReceiptIDForSource(requestID, family)
		require.NoError(t, DB.Create(&SubscriptionPreConsumeRecord{
			RequestId:        refundID,
			UserId:           userID,
			TokenId:          tokenID,
			PreConsumed:      int64(amount),
			SettlementActual: 0,
			SettlementDelta:  -int64(amount),
			Status:           "settled",
			ReceiptType:      TaskTokenSettlementReceipt,
		}).Error)
	}
	seedLegacyTokenRefundReceipt := func(t *testing.T, requestID string, amount int) {
		t.Helper()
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

	tests := []struct {
		name          string
		requestID     string
		seed          func(t *testing.T)
		expectRebound bool
	}{
		{name: "no token receipt", requestID: "rb-tok-none", expectRebound: true},
		{name: "wallet receipt settled", requestID: "rb-tok-settled", seed: func(t *testing.T) {
			seedTokenReceipt(t, "rb-tok-settled", RelayBillingSourceWallet, "settled", 100)
		}},
		{name: "wallet receipt consumed", requestID: "rb-tok-consumed", seed: func(t *testing.T) {
			seedTokenReceipt(t, "rb-tok-consumed", RelayBillingSourceWallet, "consumed", 100)
		}},
		{name: "wallet receipt refunded", requestID: "rb-tok-refunded", seed: func(t *testing.T) {
			seedTokenReceipt(t, "rb-tok-refunded", RelayBillingSourceWallet, "refunded", 100)
			seedTokenRefundReceipt(t, "rb-tok-refunded", RelayBillingSourceWallet, 100)
		}, expectRebound: true},
		{name: "legacy receipt settled", requestID: "rb-tok-legacy-settled", seed: func(t *testing.T) {
			seedLegacyTokenReceipt(t, "rb-tok-legacy-settled", "settled", 100)
		}},
		{name: "legacy receipt refunded", requestID: "rb-tok-legacy-refunded", seed: func(t *testing.T) {
			seedLegacyTokenReceipt(t, "rb-tok-legacy-refunded", "refunded", 100)
			seedLegacyTokenRefundReceipt(t, "rb-tok-legacy-refunded", 100)
		}, expectRebound: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seedRebindReservation(t, tt.requestID, nil)
			if tt.seed != nil {
				tt.seed(t)
			}
			rebound, err := RebindRelayBillingSettlementToSubscription(tt.requestID, userID, tokenID, 100)
			require.NoError(t, err)
			assert.Equal(t, tt.expectRebound, rebound)
			row := getRebindRow(t, tt.requestID)
			if tt.expectRebound {
				assert.Equal(t, RelayBillingSourceSubscription, row.BillingSource)
			} else {
				assert.Equal(t, RelayBillingSourceWallet, row.BillingSource)
				assert.Equal(t, RelayBillingPreConsumePending, row.PreConsumeState, "失败路径不得修改 settlement source")
			}
		})
	}
}

// TestRebindRelayBillingSettlementTokenReceiptQueryErrorFailsClosed token receipt
// 查询失败必须返回错误（fail-closed），不得把错误当作"不存在"而继续重绑。
// 构造：settlement 与 wallet receipt 表可用，但 token receipt 表缺失 → 确定性
// 查询失败。
func TestRebindRelayBillingSettlementTokenReceiptQueryErrorFailsClosed(t *testing.T) {
	setupRelayBillingRebindTestDB(t)
	const userID = 8301
	seedWalletQuotaUser(t, userID, 500)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&RelayBillingSettlement{}, &WalletQuotaAdjustmentReceipt{}))
	now := common.GetTimestamp()
	require.NoError(t, db.Create(&RelayBillingSettlement{
		EventID:         RelayBillingSettlementEventID("rb-tok-query-error"),
		RequestID:       "rb-tok-query-error",
		UserID:          userID,
		TokenID:         userID,
		BillingSource:   "wallet",
		PreConsumed:     100,
		PreConsumeState: RelayBillingPreConsumePending,
		TargetState:     RelayBillingTargetReserved,
		Status:          RelayBillingSettlementPending,
		NextAt:          now + 3600,
		CreatedAt:       now,
		UpdatedAt:       now,
	}).Error)

	originalDB := DB
	DB = db
	t.Cleanup(func() { DB = originalDB })

	rebound, err := RebindRelayBillingSettlementToSubscription("rb-tok-query-error", userID, userID, 100)
	require.Error(t, err, "token receipt 查询错误必须上抛，不得当作不存在")
	assert.False(t, rebound)
}

// TestRebindAllowsOnlyAfterTokenDebitRefunded（P1-A 测试 A2 的模型级构造）
// wallet token debit 先成功退款（debit → refunded）后 rebind 才允许；未退款
// （settled）时禁止；wallet quota debit receipt 全程不存在。
func TestRebindAllowsOnlyAfterTokenDebitRefunded(t *testing.T) {
	setupRelayBillingRebindTestDB(t)
	const (
		userID  = 8301
		tokenID = 8301
	)
	seedWalletQuotaUser(t, userID, 500)
	token := seedSourceScopedToken(t, 8301, userID, 1000)
	const requestID = "rb-token-refunded-then-rebind"
	seedRebindReservation(t, requestID, nil)

	debitID := RelayBillingSettlementPreConsumeTokenReceiptIDForSource(requestID, RelayBillingSourceWallet)
	preConsumeTokenDebit(t, userID, token.Id, token.Key, debitID, 100)
	assertTokenQuota(t, token.Id, 900, 100)

	// 未退款：禁止 rebind，行保持 wallet/pending。
	rebound, err := RebindRelayBillingSettlementToSubscription(requestID, userID, tokenID, 100)
	require.NoError(t, err)
	assert.False(t, rebound)
	row := getRebindRow(t, requestID)
	assert.Equal(t, RelayBillingSourceWallet, row.BillingSource)

	// 退款成功（debit → refunded，token 归还）后 rebind 成功。
	require.NoError(t, RefundRelayPreConsumedToken(requestID, RelayBillingSourceWallet, userID, tokenID, token.Key, 100))
	assertTokenQuota(t, token.Id, 1000, 0)
	assertTokenReceiptStatus(t, debitID, "refunded")

	rebound, err = RebindRelayBillingSettlementToSubscription(requestID, userID, tokenID, 100)
	require.NoError(t, err)
	assert.True(t, rebound)
	row = getRebindRow(t, requestID)
	assert.Equal(t, RelayBillingSourceSubscription, row.BillingSource)
	assert.Equal(t, RelayBillingPreConsumePending, row.PreConsumeState)
}

// TestRebindVsDurableDebitConcurrentSingleWinner barrier 并发：一个
// debit-claim、一个 rebind 竞争同一 settlement 行，settlement 行 CAS 是唯一
// 裁决点，结果确定二选一：
//   - debit-claim 赢：source=wallet + completed + receipt=1 + quota 减 amount；
//   - rebind 赢：source=subscription + pending + receipt=0 + quota 不变；
//
// 且绝不出现 receipt≥1 且 source=subscription。测试用包级单连接 SQLite
// （:memory: + MaxOpenConns(1)）——SQLite 单写者串行下两个事务整体排队，胜者
// 由 goroutine 调度决定（shared-cache 多连接下同表 read-read-write-write 会
// 触发 "database is deadlocked" 立即报错而非排队，无法在此驱动上做细粒度交错）。
func TestRebindVsDurableDebitConcurrentSingleWinner(t *testing.T) {
	setupRelayBillingRebindTestDB(t)
	const (
		userID  = 8301
		tokenID = 8301
	)
	seedWalletQuotaUser(t, userID, 1000)
	seedRebindReservation(t, "rb-debit-race", nil)

	start := make(chan struct{})
	var wg sync.WaitGroup
	var debitErr, rebindErr error
	var rebound bool
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		debitErr = ApplyRelayBillingWalletDebitWithSettlementClaim("rb-debit-race", userID, 100)
	}()
	go func() {
		defer wg.Done()
		<-start
		rebound, rebindErr = RebindRelayBillingSettlementToSubscription("rb-debit-race", userID, tokenID, 100)
	}()
	close(start)
	wg.Wait()

	row := getRebindRow(t, "rb-debit-race")
	var receiptCount int64
	require.NoError(t, DB.Model(&WalletQuotaAdjustmentReceipt{}).
		Where("request_id = ?", RelayBillingSettlementPreConsumeWalletReceiptID("rb-debit-race")).Count(&receiptCount).Error)
	// 不变量：receipt 存在时 source 绝不可能是 subscription（CAS 保证单胜者）。
	assert.False(t, receiptCount >= 1 && row.BillingSource == RelayBillingSourceSubscription,
		"receipt≥1 且 source=subscription 是孤儿扣费，绝不允许")

	if debitErr == nil {
		require.NoError(t, rebindErr)
		assert.False(t, rebound, "debit-claim 赢时 rebind 不得成功")
		assert.Equal(t, RelayBillingSourceWallet, row.BillingSource)
		assert.Equal(t, RelayBillingPreConsumeCompleted, row.PreConsumeState)
		assert.EqualValues(t, 1, receiptCount)
		assertWalletQuota(t, userID, 900)
		return
	}
	assert.True(t, errors.Is(debitErr, ErrRelayBillingSourceClaimLost), "debit-claim 败者必须 claim-lost，got: %v", debitErr)
	require.NoError(t, rebindErr)
	assert.True(t, rebound, "rebind 必须赢")
	assert.Equal(t, RelayBillingSourceSubscription, row.BillingSource)
	assert.Equal(t, RelayBillingPreConsumePending, row.PreConsumeState)
	assert.Zero(t, receiptCount)
	assertWalletQuota(t, userID, 1000)
}
