package model

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 本文件覆盖 ApplyWalletQuotaDeltaWithReceipt 的哨兵契约：
//   - 仅 debit（delta < 0）条件余额更新未命中行（余额不足/用户不存在）才
//     errors.Is(err, ErrUserQuotaInsufficient)，且事务整体回滚（无扣减、无残留 receipt）；
//   - payload 冲突、receipt 状态异常、参数错误、credit 越界、DB 故障一律
//     NOT errors.Is(ErrUserQuotaInsufficient)，绝不冒充余额不足。
//
// 所有 insufficient 断言必须且只能用 errors.Is，禁止文本匹配。

func setupWalletQuotaAdjustmentTestDB(t *testing.T) {
	t.Helper()
	truncateTables(t)
	// 测试 Main（task_cas_test.go）的 AutoMigrate 未包含 WalletQuotaAdjustmentReceipt，
	// 此处补迁移（SQLite 下幂等）。
	require.NoError(t, DB.AutoMigrate(&WalletQuotaAdjustmentReceipt{}))
	require.NoError(t, DB.Exec("DELETE FROM wallet_quota_adjustment_receipts").Error)
}

func seedWalletQuotaUser(t *testing.T, id, quota int) *User {
	t.Helper()
	user := &User{
		Id:       id,
		Username: fmt.Sprintf("wallet-delta-%d", id),
		Password: "password123",
		Email:    fmt.Sprintf("wallet-delta-%d@test.com", id),
		Quota:    quota,
	}
	require.NoError(t, DB.Create(user).Error)
	return user
}

func assertWalletQuota(t *testing.T, userID, want int) {
	t.Helper()
	var user User
	require.NoError(t, DB.First(&user, userID).Error)
	assert.Equal(t, want, user.Quota)
}

func assertNoWalletAdjustmentReceipts(t *testing.T) {
	t.Helper()
	var count int64
	require.NoError(t, DB.Model(&WalletQuotaAdjustmentReceipt{}).Count(&count).Error)
	assert.Zero(t, count, "失败事务必须整体回滚，不得残留 receipt")
}

// TestApplyWalletQuotaDeltaWithReceipt_DebitInsufficientSentinelAndRollback
// 余额不足 debit：返回 ErrUserQuotaInsufficient 哨兵，quota 不变，receipt 无残留。
func TestApplyWalletQuotaDeltaWithReceipt_DebitInsufficientSentinelAndRollback(t *testing.T) {
	setupWalletQuotaAdjustmentTestDB(t)
	user := seedWalletQuotaUser(t, 8101, 30)

	err := ApplyWalletQuotaDeltaWithReceipt("delta-insufficient", user.Id, -40)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrUserQuotaInsufficient), "余额不足必须 errors.Is 哨兵，got: %v", err)
	assertWalletQuota(t, user.Id, 30)
	assertNoWalletAdjustmentReceipts(t)
}

// TestApplyWalletQuotaDeltaWithReceipt_DebitMissingUserSentinelAndRollback
// 用户不存在 debit：与余额不足同义（rows affected = 0），返回哨兵且无副作用。
func TestApplyWalletQuotaDeltaWithReceipt_DebitMissingUserSentinelAndRollback(t *testing.T) {
	setupWalletQuotaAdjustmentTestDB(t)

	err := ApplyWalletQuotaDeltaWithReceipt("delta-missing-user", 99999, -10)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrUserQuotaInsufficient), "用户不存在必须 errors.Is 哨兵，got: %v", err)
	assertNoWalletAdjustmentReceipts(t)
}

// TestApplyWalletQuotaDeltaWithReceipt_CreditOverflowNotInsufficient
// credit 越界（quota=MaxQuota, delta=+1）：错误但 NOT insufficient，quota 不变，
// receipt 无残留。
func TestApplyWalletQuotaDeltaWithReceipt_CreditOverflowNotInsufficient(t *testing.T) {
	setupWalletQuotaAdjustmentTestDB(t)
	user := seedWalletQuotaUser(t, 8102, common.MaxQuota)

	err := ApplyWalletQuotaDeltaWithReceipt("delta-credit-overflow", user.Id, 1)
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrUserQuotaInsufficient), "credit 越界不得冒充余额不足，got: %v", err)
	assertWalletQuota(t, user.Id, common.MaxQuota)
	assertNoWalletAdjustmentReceipts(t)
}

// TestApplyWalletQuotaDeltaWithReceipt_CreditMissingUserNotInsufficient
// credit 用户不存在：DB 错误语义（非余额不足），NOT insufficient。
func TestApplyWalletQuotaDeltaWithReceipt_CreditMissingUserNotInsufficient(t *testing.T) {
	setupWalletQuotaAdjustmentTestDB(t)

	err := ApplyWalletQuotaDeltaWithReceipt("delta-credit-missing-user", 99998, 10)
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrUserQuotaInsufficient), "credit 未命中用户不得冒充余额不足，got: %v", err)
	assertNoWalletAdjustmentReceipts(t)
}

// TestApplyWalletQuotaDeltaWithReceipt_PayloadConflictNotInsufficient
// payload 冲突：同一 requestID 换 delta 或换 userID → 冲突错误且含 conflict 语义，
// NOT insufficient；首次成功扣减保持生效。
func TestApplyWalletQuotaDeltaWithReceipt_PayloadConflictNotInsufficient(t *testing.T) {
	setupWalletQuotaAdjustmentTestDB(t)
	user := seedWalletQuotaUser(t, 8103, 100)

	require.NoError(t, ApplyWalletQuotaDeltaWithReceipt("delta-conflict", user.Id, -30))
	assertWalletQuota(t, user.Id, 70)

	err := ApplyWalletQuotaDeltaWithReceipt("delta-conflict", user.Id, 30)
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrUserQuotaInsufficient), "delta 冲突不得冒充余额不足，got: %v", err)
	assert.Contains(t, err.Error(), "conflict")

	err = ApplyWalletQuotaDeltaWithReceipt("delta-conflict", 99997, -30)
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrUserQuotaInsufficient), "userID 冲突不得冒充余额不足，got: %v", err)
	assert.Contains(t, err.Error(), "conflict")

	assertWalletQuota(t, user.Id, 70)
	var count int64
	require.NoError(t, DB.Model(&WalletQuotaAdjustmentReceipt{}).Count(&count).Error)
	assert.EqualValues(t, 1, count)
}

// TestApplyWalletQuotaDeltaWithReceipt_InvalidReceiptStatusNotInsufficient
// receipt 状态异常（手工改为非法值）：重放报 invalid status，NOT insufficient，
// quota 不变。
func TestApplyWalletQuotaDeltaWithReceipt_InvalidReceiptStatusNotInsufficient(t *testing.T) {
	setupWalletQuotaAdjustmentTestDB(t)
	user := seedWalletQuotaUser(t, 8104, 100)
	require.NoError(t, ApplyWalletQuotaDeltaWithReceipt("delta-status", user.Id, -30))
	assertWalletQuota(t, user.Id, 70)

	require.NoError(t, DB.Model(&WalletQuotaAdjustmentReceipt{}).
		Where("request_id = ?", "delta-status").
		Update("status", "weird").Error)

	err := ApplyWalletQuotaDeltaWithReceipt("delta-status", user.Id, -30)
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrUserQuotaInsufficient), "receipt 状态异常不得冒充余额不足，got: %v", err)
	assert.Contains(t, err.Error(), "invalid status")
	assertWalletQuota(t, user.Id, 70)
}

// TestApplyWalletQuotaDeltaWithReceipt_InvalidArgumentsNotInsufficient
// 参数错误（空 requestID / userID<=0 / delta=0 / delta 越界）：错误且 NOT insufficient。
func TestApplyWalletQuotaDeltaWithReceipt_InvalidArgumentsNotInsufficient(t *testing.T) {
	setupWalletQuotaAdjustmentTestDB(t)

	tests := []struct {
		name      string
		requestID string
		userID    int
		delta     int
	}{
		{name: "empty request id", requestID: "   ", userID: 8105, delta: -10},
		{name: "request id too long", requestID: strings.Repeat("x", 65), userID: 8105, delta: -10},
		{name: "zero user id", requestID: "arg-zero-user", userID: 0, delta: -10},
		{name: "negative user id", requestID: "arg-neg-user", userID: -1, delta: -10},
		{name: "zero delta", requestID: "arg-zero-delta", userID: 8105, delta: 0},
		{name: "delta above max", requestID: "arg-delta-max", userID: 8105, delta: common.MaxQuota + 1},
		{name: "delta below min", requestID: "arg-delta-min", userID: 8105, delta: -common.MaxQuota - 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ApplyWalletQuotaDeltaWithReceipt(tt.requestID, tt.userID, tt.delta)
			require.Error(t, err)
			assert.False(t, errors.Is(err, ErrUserQuotaInsufficient), "参数错误不得冒充余额不足，got: %v", err)
		})
	}
}

// TestApplyWalletQuotaDeltaWithReceipt_DBFailureNotInsufficient
// DB 故障（已关闭的 sqlite）：错误且 NOT insufficient，绝不冒充余额不足。
func TestApplyWalletQuotaDeltaWithReceipt_DBFailureNotInsufficient(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	originalDB := DB
	DB = db
	t.Cleanup(func() { DB = originalDB })

	err = ApplyWalletQuotaDeltaWithReceipt("delta-db-fail", 8106, -10)
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrUserQuotaInsufficient), "DB 故障不得冒充余额不足，got: %v", err)
}

// TestApplyRelayBillingWalletDebitWithSettlementClaimClaimLostNoSideEffects
// debit-claim 输掉 claim 的一切路径：无行（fail-closed）/ 已 rebind / releasing /
// 身份不匹配 / 已 completed → ErrRelayBillingSourceClaimLost，且 quota 不变、
// receipt 零条、行状态不变。
func TestApplyRelayBillingWalletDebitWithSettlementClaimClaimLostNoSideEffects(t *testing.T) {
	setupWalletQuotaAdjustmentTestDB(t)
	const (
		userID  = 8301
		tokenID = 8301
	)
	seedWalletQuotaUser(t, userID, 500)

	tests := []struct {
		name      string
		requestID string
		caller    int
		mutate    func(*RelayBillingSettlement)
	}{
		{name: "already rebound", requestID: "claim-sub", caller: userID, mutate: func(r *RelayBillingSettlement) {
			r.BillingSource = RelayBillingSourceSubscription
		}},
		{name: "releasing", requestID: "claim-releasing", caller: userID, mutate: func(r *RelayBillingSettlement) {
			r.TargetState = RelayBillingTargetReleasing
			r.Status = RelayBillingSettlementFinalizing
			r.ClaimUntil = common.GetTimestamp() + 120
			r.ClaimGeneration = 1
		}},
		{name: "user mismatch", requestID: "claim-user-mm", caller: 8302},
		{name: "pre consume completed", requestID: "claim-completed", caller: userID, mutate: func(r *RelayBillingSettlement) {
			r.PreConsumeState = RelayBillingPreConsumeCompleted
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seeded := seedRebindReservation(t, tt.requestID, tt.mutate)
			err := ApplyRelayBillingWalletDebitWithSettlementClaim(tt.requestID, tt.caller, 100)
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrRelayBillingSourceClaimLost), "%s 必须 claim-lost，got: %v", tt.name, err)
			assertWalletQuota(t, userID, 500)
			assertNoWalletAdjustmentReceipts(t)
			row := getRebindRow(t, tt.requestID)
			assert.Equal(t, seeded.BillingSource, row.BillingSource, "行 source 不得被改动")
			assert.Equal(t, seeded.TargetState, row.TargetState, "行 target 不得被改动")
			assert.Equal(t, seeded.PreConsumeState, row.PreConsumeState, "行 pre_consume_state 不得被改动")
			assert.Equal(t, seeded.ClaimGeneration, row.ClaimGeneration, "行 generation 不得被改动")
		})
	}

	t.Run("no row", func(t *testing.T) {
		err := ApplyRelayBillingWalletDebitWithSettlementClaim("claim-missing", userID, 100)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrRelayBillingSourceClaimLost), "无行必须 fail-closed，got: %v", err)
		assertWalletQuota(t, userID, 500)
		assertNoWalletAdjustmentReceipts(t)
	})
}

// TestApplyRelayBillingWalletDebitWithSettlementClaimInsufficientQuota
// 余额不足：errors.Is(ErrUserQuotaInsufficient)，事务回滚——无 receipt 残留、
// 行仍 pending。
func TestApplyRelayBillingWalletDebitWithSettlementClaimInsufficientQuota(t *testing.T) {
	setupWalletQuotaAdjustmentTestDB(t)
	const userID = 8301
	seedWalletQuotaUser(t, userID, 30)
	seedRebindReservation(t, "claim-insufficient", nil)

	err := ApplyRelayBillingWalletDebitWithSettlementClaim("claim-insufficient", userID, 40)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrUserQuotaInsufficient), "余额不足必须 errors.Is 哨兵，got: %v", err)
	assertWalletQuota(t, userID, 30)
	assertNoWalletAdjustmentReceipts(t)
	row := getRebindRow(t, "claim-insufficient")
	assert.Equal(t, RelayBillingPreConsumePending, row.PreConsumeState, "失败事务不得推进行状态")
	assert.Equal(t, RelayBillingTargetReserved, row.TargetState)
	assert.Equal(t, RelayBillingSourceWallet, row.BillingSource)
}
