package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 本文件覆盖 SQLite 签到 durable recovery anchor（P1-A）与 child ownership
// 精确化（P1-B）：
//   - 主记录创建时即写入 RecoveryState=pending（先于任何外部副作用），任何
//     后续失败（含 compensation_pending / cleanup_pending 标记自身写入失败）
//     都不会让残留记录脱离 reconcile 扫描；
//   - 授信通过 checkin-credit:{id} receipt 原子化，credit receipt 是 recovery
//     判定"是否已授信"的 durable 事实：无 receipt = 未授信 = 只清理不补偿；
//     有 receipt = 已授信 = 幂等补偿（最多一次）；
//   - recovery 按持久化 MilestoneID / MakeupLedgerIDs 精确删除 child；旧数据
//     或 ownership 未持久化时用 user+created_at+period_end_date/date 保守
//     精确匹配，同一用户同一秒的其他 child 绝不被误删；
//   - 正常完成的签到（RecoveryState=""）永远不被 reconcile 处理。

const checkinRecoveryTestUserBase = 7901

func seedCheckinRecoveryUser(t *testing.T, userId, quota int) *User {
	t.Helper()
	return setupCheckinCompensationTest(t, userId, quota)
}

func seedCheckinCreditReceipt(t *testing.T, checkinID, userID, amount int) {
	t.Helper()
	require.NoError(t, DB.Create(&WalletQuotaAdjustmentReceipt{
		RequestID: fmt.Sprintf("checkin-credit:%d", checkinID),
		UserID:    userID,
		Delta:     amount,
		Status:    "applied",
		CreatedAt: common.GetTimestamp(),
		UpdatedAt: common.GetTimestamp(),
	}).Error)
}

func seedCheckinCompensationReceipt(t *testing.T, checkinID, userID, amount int) {
	t.Helper()
	require.NoError(t, DB.Create(&WalletQuotaAdjustmentReceipt{
		RequestID: fmt.Sprintf("checkin-compensate:%d", checkinID),
		UserID:    userID,
		Delta:     -amount,
		Status:    "applied",
		CreatedAt: common.GetTimestamp(),
		UpdatedAt: common.GetTimestamp(),
	}).Error)
}

// seedPendingRecoveryCheckin 手工 seed 一条 pending recovery 签到行 + 按 ID
// 持久化的 child ownership + 对应 child（created_at 与主记录一致）。
func seedPendingRecoveryCheckin(t *testing.T, userID int, amount int) *Checkin {
	t.Helper()
	now := time.Now()
	today := now.Format("2006-01-02")
	ts := now.Unix()
	checkin := &Checkin{
		UserId:             userID,
		CheckinDate:        today,
		QuotaAwarded:       500,
		CheckinTier:        "basic",
		CreatedAt:          ts,
		RecoveryState:      CheckinRecoveryPending,
		CompensationAmount: amount,
		MilestoneID:        90100 + userID,
		MakeupLedgerIDs:    `[90200]`,
	}
	require.NoError(t, DB.Create(checkin).Error)
	require.NoError(t, DB.Create(&CheckinMilestoneRewardRecord{
		Id: 90100 + userID, UserId: userID, MilestoneDays: 7, PeriodStartDate: today,
		PeriodEndDate: today, ConsumedQuota: 7000, RewardRatio: 0.1,
		RewardQuota: checkinCompTestMilestone, CreatedAt: ts,
	}).Error)
	require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
		Id: 90200, UserId: userID, Delta: 1, Reason: "streak_milestone_7",
		Date: today, CreatedAt: ts,
	}).Error)
	return checkin
}

// armCheckinCleanupPendingMarkTrigger 只让 cleanup_pending 标记写入失败。
func armCheckinCleanupPendingMarkTrigger(t *testing.T) {
	t.Helper()
	const name = "trg_fail_checkin_cleanup_mark"
	require.NoError(t, DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)).Error)
	require.NoError(t, DB.Exec(fmt.Sprintf(
		"CREATE TRIGGER %s BEFORE UPDATE ON checkins WHEN NEW.cleanup_pending = 1 BEGIN SELECT RAISE(ABORT, 'injected'); END;",
		name,
	)).Error)
	t.Cleanup(func() { DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)) })
}

// armCheckinRecoveryCommitTrigger 只让 recovery_state: pending -> "" 的收口
// UPDATE 失败（其余 checkins UPDATE 正常），用于证明 finalization 原子性。
func armCheckinRecoveryCommitTrigger(t *testing.T) {
	t.Helper()
	const name = "trg_fail_checkin_recovery_commit"
	require.NoError(t, DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)).Error)
	require.NoError(t, DB.Exec(fmt.Sprintf(
		"CREATE TRIGGER %s BEFORE UPDATE ON checkins WHEN OLD.recovery_state = 'pending' AND NEW.recovery_state = '' BEGIN SELECT RAISE(ABORT, 'injected'); END;",
		name,
	)).Error)
	t.Cleanup(func() { DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)) })
}

func dropCheckinCleanupPendingMarkTrigger(t *testing.T) {
	t.Helper()
	require.NoError(t, DB.Exec("DROP TRIGGER IF EXISTS trg_fail_checkin_cleanup_mark").Error)
}

// TestCheckinRecoveryAnchorSuccessCommitted 成功路径：主记录收口为正常状态
// （不参与 recovery 扫描），ownership 与 credit receipt 持久化，child 保留。
func TestCheckinRecoveryAnchorSuccessCommitted(t *testing.T) {
	user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+0, 100000)
	setCheckinCompensationConfig(t)
	seedStreakBase(t, user.Id)

	outcome, err := UserCheckin(user.Id)
	require.NoError(t, err)
	require.NotNil(t, outcome)
	assertCheckinCompUserQuota(t, user.Id, 100000+checkinCompTestTotalGrant)

	var checkin Checkin
	require.NoError(t, DB.Where("user_id = ?", user.Id).Order("id DESC").First(&checkin).Error)
	assert.Empty(t, checkin.RecoveryState, "成功签到必须退出 recovery 状态")
	assert.False(t, checkin.CompensationPending)
	assert.False(t, checkin.CleanupPending)
	assert.Equal(t, checkinCompTestTotalGrant, checkin.CompensationAmount, "授信前必须已持久化补偿金额")
	assert.Greater(t, checkin.MilestoneID, 0, "里程碑 ownership 必须持久化")
	assert.NotEmpty(t, checkin.MakeupLedgerIDs, "补签卡 ownership 必须持久化")

	var credit WalletQuotaAdjustmentReceipt
	require.NoError(t, DB.Where("request_id = ?", fmt.Sprintf("checkin-credit:%d", checkin.Id)).First(&credit).Error)
	assert.Equal(t, "applied", credit.Status)
	assert.Equal(t, checkinCompTestTotalGrant, credit.Delta)

	var state CheckinState
	require.NoError(t, DB.Where("user_id = ?", user.Id).First(&state).Error)
	assert.Equal(t, time.Now().Format("2006-01-02"), state.LastCheckinDate, "成功签到必须推进签到状态")
	assert.Equal(t, 7, state.CurrentStreakDays, "成功签到必须推进连续天数")

	var milestones, makeupCards int64
	require.NoError(t, DB.Model(&CheckinMilestoneRewardRecord{}).Where("user_id = ?", user.Id).Count(&milestones).Error)
	require.NoError(t, DB.Model(&CheckinMakeupCardLedger{}).Where("user_id = ?", user.Id).Count(&makeupCards).Error)
	assert.EqualValues(t, 1, milestones, "成功签到的里程碑必须保留")
	assert.EqualValues(t, 1, makeupCards, "成功签到的补签卡必须保留")

	// reconcile 不得触碰正常签到行。
	require.NoError(t, reconcilePendingCheckinCompensation(user.Id))
	assertCheckinCompUserQuota(t, user.Id, 100000+checkinCompTestTotalGrant)
	require.NoError(t, DB.Where("user_id = ?", user.Id).Order("id DESC").First(&checkin).Error)
	assert.Empty(t, checkin.RecoveryState, "正常签到行必须原样保留")
	assertCheckinCompReceipts(t, user.Id, 0)
}

// TestCheckinRecoveryAnchorNormalCheckinUntouched 正常签到（含 child 与
// credit receipt）即使被 reconcile 扫描也不得有任何改动。
func TestCheckinRecoveryAnchorNormalCheckinUntouched(t *testing.T) {
	user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+1, 100000)
	now := time.Now()
	today := now.Format("2006-01-02")
	checkin := &Checkin{
		UserId:       user.Id,
		CheckinDate:  today,
		QuotaAwarded: 500,
		CheckinTier:  "basic",
		CreatedAt:    now.Unix(),
	}
	require.NoError(t, DB.Create(checkin).Error)
	require.NoError(t, DB.Create(&CheckinMilestoneRewardRecord{
		UserId: user.Id, MilestoneDays: 7, PeriodStartDate: today,
		PeriodEndDate: today, ConsumedQuota: 7000, RewardRatio: 0.1,
		RewardQuota: checkinCompTestMilestone, CreatedAt: now.Unix(),
	}).Error)
	require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
		UserId: user.Id, Delta: 1, Reason: "streak_milestone_7",
		Date: today, CreatedAt: now.Unix(),
	}).Error)
	seedCheckinCreditReceipt(t, checkin.Id, user.Id, 1200)

	require.NoError(t, reconcilePendingCheckinCompensation(user.Id))

	assertCheckinCompUserQuota(t, user.Id, 100000)
	var count int64
	require.NoError(t, DB.Model(&Checkin{}).Where("user_id = ?", user.Id).Count(&count).Error)
	assert.EqualValues(t, 1, count, "正常签到行不得被删除")
	require.NoError(t, DB.Model(&CheckinMilestoneRewardRecord{}).Where("user_id = ?", user.Id).Count(&count).Error)
	assert.EqualValues(t, 1, count, "正常签到 milestone 不得被删除")
	require.NoError(t, DB.Model(&CheckinMakeupCardLedger{}).Where("user_id = ?", user.Id).Count(&count).Error)
	assert.EqualValues(t, 1, count, "正常签到补签卡不得被删除")
	assertCheckinCompReceipts(t, user.Id, 0)
}

// TestCheckinRecoveryFinalizeRecoveryCommitFailureAtomic（Stage A 核心故障注入）
// saveCheckinState 可以成功，但只让 recovery_state: pending -> "" 的收口
// UPDATE 失败：finalizeCheckinRecovery 事务必须整体回滚——CheckinState 未推进、
// 主记录保持 pending、额度已授信（credit receipt applied）。恢复后 reconcile
// 依据 credit receipt 只补偿一次、额度恢复初始值、child 与主记录最终清理，
// CheckinState 仍保持失败前状态。绝不出现"CheckinState 已推进、recovery_state
// 仍 pending、随后额度被补偿"的组合。
func TestCheckinRecoveryFinalizeRecoveryCommitFailureAtomic(t *testing.T) {
	user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+2, 100000)
	setCheckinCompensationConfig(t)
	seedStreakBase(t, user.Id)
	armCheckinRecoveryCommitTrigger(t)
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")

	_, err := UserCheckin(user.Id)
	require.Error(t, err)
	require.Contains(t, err.Error(), "更新签到状态出错")

	// 已授信未收口：额度包含本次 credit；Checkin 仍 pending；CheckinState 未推进。
	assertCheckinCompUserQuota(t, user.Id, 100000+checkinCompTestTotalGrant)
	checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
	assert.EqualValues(t, 7, checkins, "6 条 seed + 1 条 pending 主记录必须保留")
	assert.EqualValues(t, 1, milestones)
	assert.EqualValues(t, 1, makeupCards)
	assertCheckinCompReceipts(t, user.Id, 0)
	var checkin Checkin
	require.NoError(t, DB.Where("user_id = ?", user.Id).Order("id DESC").First(&checkin).Error)
	assert.Equal(t, CheckinRecoveryPending, checkin.RecoveryState)
	assert.Equal(t, checkinCompTestTotalGrant, checkin.CompensationAmount)
	var state CheckinState
	require.NoError(t, DB.Where("user_id = ?", user.Id).First(&state).Error)
	assert.Equal(t, yesterday, state.LastCheckinDate, "recovery 收口失败必须连同 state 保存一起回滚")
	assert.Equal(t, 6, state.CurrentStreakDays)

	// 删除故障注入后 reconcile：只补偿一次、额度回到初始、child 与主记录清理、
	// CheckinState 仍保持失败前状态。
	require.NoError(t, reconcilePendingCheckinCompensation(user.Id))
	assertCheckinCompUserQuota(t, user.Id, 100000)
	assertCheckinCompReceipts(t, user.Id, 1)
	checkins, milestones, makeupCards = countCheckinCompRows(t, user.Id)
	assert.EqualValues(t, 6, checkins, "6 条 seed 签到保留，pending 主记录已清理")
	assert.Zero(t, milestones)
	assert.Zero(t, makeupCards)
	require.NoError(t, DB.Where("user_id = ?", user.Id).First(&state).Error)
	assert.Equal(t, yesterday, state.LastCheckinDate, "reconcile 不得推进 CheckinState")
	assert.Equal(t, 6, state.CurrentStreakDays)
}

// TestCheckinRecoveryCleanupPendingMarkerWriteFailure 无授信路径清理失败 +
// cleanup_pending 标记写入失败：记录靠 recovery_state=pending 仍可被发现；
// 恢复后 reconcile 只清理不补偿（无 credit receipt），额度不变。
func TestCheckinRecoveryCleanupPendingMarkerWriteFailure(t *testing.T) {
	user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+3, 100000)
	setCheckinCompensationConfig(t)
	insertConsumeLogAt(t, user.Id, checkinCompTestDailyQuota, time.Now())
	armCheckinUserQuotaUpdateTrigger(t) // 授信失败（无 credit receipt）
	armCheckinDeleteTrigger(t)          // 回滚主记录删除失败
	armCheckinCleanupPendingMarkTrigger(t)

	_, err := UserCheckin(user.Id)
	require.Error(t, err)
	require.Contains(t, err.Error(), "更新额度出错")

	assertCheckinCompUserQuota(t, user.Id, 100000)
	assertCheckinCompReceipts(t, user.Id, 0)
	var checkin Checkin
	require.NoError(t, DB.Where("user_id = ?", user.Id).Order("id DESC").First(&checkin).Error)
	assert.Equal(t, CheckinRecoveryPending, checkin.RecoveryState)
	assert.False(t, checkin.CleanupPending, "标记写入失败，但 recovery_state 必须仍在")
	checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
	assert.EqualValues(t, 1, checkins, "主记录必须保留（child 已在即时回滚中删除）")
	assert.Zero(t, milestones, "即时回滚已删除 milestone")
	assert.Zero(t, makeupCards, "即时回滚已删除补签卡")

	// 恢复数据库后 reconcile 只清理：child 按持久化 ID 删除幂等，主记录被删，
	// 额度不变。
	dropCheckinUserQuotaUpdateTrigger(t)
	dropCheckinDeleteTrigger(t)
	dropCheckinCleanupPendingMarkTrigger(t)
	require.NoError(t, reconcilePendingCheckinCompensation(user.Id))
	assertCheckinCompUserQuota(t, user.Id, 100000)
	checkins, milestones, makeupCards = countCheckinCompRows(t, user.Id)
	assert.Zero(t, checkins)
	assert.Zero(t, milestones)
	assert.Zero(t, makeupCards)
	assertCheckinCompReceipts(t, user.Id, 0)
}

// TestCheckinRecoveryUncreditedRowCleanedWithoutCompensation 已持久化金额但无
// credit receipt 的 pending 行（授信前崩溃/失败）：只清理，绝不补偿。
func TestCheckinRecoveryUncreditedRowCleanedWithoutCompensation(t *testing.T) {
	user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+4, 100000)
	checkin := seedPendingRecoveryCheckin(t, user.Id, 800)

	require.NoError(t, reconcilePendingCheckinCompensation(user.Id))

	assertCheckinCompUserQuota(t, user.Id, 100000)
	assertCheckinCompReceipts(t, user.Id, 0)
	checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
	assert.Zero(t, checkins)
	assert.Zero(t, milestones)
	assert.Zero(t, makeupCards)
	_ = checkin
}

// TestCheckinRecoveryCreditedRowCompensatesOnce 有 credit receipt 的 pending 行：
// 恰好补偿一次并清理；已存在补偿 receipt 时重放不二次扣额。
func TestCheckinRecoveryCreditedRowCompensatesOnce(t *testing.T) {
	t.Run("first compensation applies exactly once", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+5, 100000)
		checkin := seedPendingRecoveryCheckin(t, user.Id, 800)
		seedCheckinCreditReceipt(t, checkin.Id, user.Id, 800)

		require.NoError(t, reconcilePendingCheckinCompensation(user.Id))

		assertCheckinCompUserQuota(t, user.Id, 100000-800)
		assertCheckinCompReceipts(t, user.Id, 1)
		checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
		assert.Zero(t, checkins)
		assert.Zero(t, milestones)
		assert.Zero(t, makeupCards)
	})

	t.Run("replay with applied compensation receipt does not debit twice", func(t *testing.T) {
		// 初始额度模拟"第一次补偿已实际扣减"后的余额。
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+6, 100000-800)
		checkin := seedPendingRecoveryCheckin(t, user.Id, 800)
		seedCheckinCreditReceipt(t, checkin.Id, user.Id, 800)
		seedCheckinCompensationReceipt(t, checkin.Id, user.Id, 800)

		require.NoError(t, reconcilePendingCheckinCompensation(user.Id))

		assertCheckinCompUserQuota(t, user.Id, 100000-800)
		assertCheckinCompReceipts(t, user.Id, 1)
		checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
		assert.Zero(t, checkins)
		assert.Zero(t, milestones)
		assert.Zero(t, makeupCards)
	})
}

// TestCheckinRecoveryCreditReceiptAmountBinding（Stage B）新 recovery 行在授信
// 前已持久化 CompensationAmount：credit receipt 金额必须与持久化金额一致。
// 不匹配 fail-closed——不补偿、不清理 child、不删除主记录；旧数据
// （CompensationAmount=0）保持兼容语义。
func TestCheckinRecoveryCreditReceiptAmountBinding(t *testing.T) {
	t.Run("matching amount compensates and cleans up", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+10, 100000)
		checkin := seedPendingRecoveryCheckin(t, user.Id, 800)
		seedCheckinCreditReceipt(t, checkin.Id, user.Id, 800)

		require.NoError(t, reconcilePendingCheckinCompensation(user.Id))

		assertCheckinCompUserQuota(t, user.Id, 100000-800)
		assertCheckinCompReceipts(t, user.Id, 1)
		checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
		assert.Zero(t, checkins)
		assert.Zero(t, milestones)
		assert.Zero(t, makeupCards)
	})

	t.Run("amount mismatch fails closed without any side effect", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+11, 100000)
		checkin := seedPendingRecoveryCheckin(t, user.Id, 800)
		seedCheckinCreditReceipt(t, checkin.Id, user.Id, 100)

		err := reconcilePendingCheckinCompensation(user.Id)
		require.Error(t, err)

		assertCheckinCompUserQuota(t, user.Id, 100000)
		assertCheckinCompReceipts(t, user.Id, 0)
		checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
		assert.EqualValues(t, 1, checkins, "金额不匹配必须保留主记录")
		assert.EqualValues(t, 1, milestones, "金额不匹配不得删除 child")
		assert.EqualValues(t, 1, makeupCards, "金额不匹配不得删除 child")
	})

	t.Run("mismatch with existing compensation receipt still fails closed", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+15, 100000)
		checkin := seedPendingRecoveryCheckin(t, user.Id, 800)
		seedCheckinCreditReceipt(t, checkin.Id, user.Id, 100)
		seedCheckinCompensationReceipt(t, checkin.Id, user.Id, 800)

		err := reconcilePendingCheckinCompensation(user.Id)
		require.Error(t, err, "已有补偿 receipt 也不得把金额不匹配误判为成功")

		assertCheckinCompUserQuota(t, user.Id, 100000)
		checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
		assert.EqualValues(t, 1, checkins)
		assert.EqualValues(t, 1, milestones)
		assert.EqualValues(t, 1, makeupCards)
	})

	t.Run("credit receipt user mismatch fails closed", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+12, 100000)
		checkin := seedPendingRecoveryCheckin(t, user.Id, 800)
		seedCheckinCreditReceipt(t, checkin.Id, user.Id+1, 800)

		err := reconcilePendingCheckinCompensation(user.Id)
		require.Error(t, err)

		assertCheckinCompUserQuota(t, user.Id, 100000)
		assertCheckinCompReceipts(t, user.Id, 0)
		checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
		assert.EqualValues(t, 1, checkins)
		assert.EqualValues(t, 1, milestones)
		assert.EqualValues(t, 1, makeupCards)
	})

	t.Run("credit receipt not applied fails closed", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+13, 100000)
		checkin := seedPendingRecoveryCheckin(t, user.Id, 800)
		require.NoError(t, DB.Create(&WalletQuotaAdjustmentReceipt{
			RequestID: fmt.Sprintf("checkin-credit:%d", checkin.Id),
			UserID:    user.Id,
			Delta:     800,
			Status:    "pending",
			CreatedAt: common.GetTimestamp(),
			UpdatedAt: common.GetTimestamp(),
		}).Error)

		err := reconcilePendingCheckinCompensation(user.Id)
		require.Error(t, err)

		assertCheckinCompUserQuota(t, user.Id, 100000)
		assertCheckinCompReceipts(t, user.Id, 0)
		checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
		assert.EqualValues(t, 1, checkins)
		assert.EqualValues(t, 1, milestones)
		assert.EqualValues(t, 1, makeupCards)
	})

	t.Run("credit receipt non-positive delta fails closed", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+14, 100000)
		checkin := seedPendingRecoveryCheckin(t, user.Id, 800)
		seedCheckinCreditReceipt(t, checkin.Id, user.Id, 0)

		err := reconcilePendingCheckinCompensation(user.Id)
		require.Error(t, err)

		assertCheckinCompUserQuota(t, user.Id, 100000)
		assertCheckinCompReceipts(t, user.Id, 0)
		checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
		assert.EqualValues(t, 1, checkins)
		assert.EqualValues(t, 1, milestones)
		assert.EqualValues(t, 1, makeupCards)
	})

	t.Run("legacy row without persisted amount keeps legacy semantics", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+16, 100000)
		checkin := seedPendingRecoveryCheckin(t, user.Id, 0)
		seedCheckinCreditReceipt(t, checkin.Id, user.Id, 800)
		seedCheckinCompensationReceipt(t, checkin.Id, user.Id, 800)

		require.NoError(t, reconcilePendingCheckinCompensation(user.Id))

		assertCheckinCompUserQuota(t, user.Id, 100000)
		assertCheckinCompReceipts(t, user.Id, 1)
		checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
		assert.Zero(t, checkins)
		assert.Zero(t, milestones)
		assert.Zero(t, makeupCards)
	})
}

// TestCheckinRecoveryChildOwnershipValidation（Stage C）按持久化 child ID 清理
// 前必须验证用户归属：
//   - MilestoneID / MakeupLedgerIDs 指向其他用户的 child：fail-closed 报错，
//     不删除任何 child、保留主记录；
//   - 混合自有/他人 ID 列表：任何删除前先失败，两边 child 都保留；
//   - ID 已不存在：幂等完成；
//   - 正常同用户 ID 清理路径继续通过（TestCheckinRecoveryCreditedRowCompensatesOnce）。
func TestCheckinRecoveryChildOwnershipValidation(t *testing.T) {
	t.Run("milestone id of another user fails closed", func(t *testing.T) {
		userA := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+40, 100000)
		userB := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+41, 100000)
		now := time.Now()
		ts := now.Unix()
		today := now.Format("2006-01-02")
		require.NoError(t, DB.Create(&CheckinMilestoneRewardRecord{
			Id: 90300, UserId: userB.Id, MilestoneDays: 7, PeriodStartDate: today,
			PeriodEndDate: today, ConsumedQuota: 7000, RewardRatio: 0.1,
			RewardQuota: checkinCompTestMilestone, CreatedAt: ts,
		}).Error)
		checkin := seedPendingRecoveryCheckin(t, userA.Id, 500)
		require.NoError(t, DB.Model(&Checkin{}).Where("id = ?", checkin.Id).
			Update("milestone_id", 90300).Error)
		seedCheckinCreditReceipt(t, checkin.Id, userA.Id, 500)

		err := reconcilePendingCheckinCompensation(userA.Id)
		require.Error(t, err)

		var bMilestone CheckinMilestoneRewardRecord
		require.NoError(t, DB.First(&bMilestone, 90300).Error)
		assert.Equal(t, userB.Id, bMilestone.UserId, "B 的里程碑不得删除")
		var aCheckin Checkin
		require.NoError(t, DB.First(&aCheckin, checkin.Id).Error)
		assert.Equal(t, checkin.Id, aCheckin.Id, "A 的主记录必须保留")
		var aMakeup CheckinMakeupCardLedger
		require.NoError(t, DB.First(&aMakeup, 90200).Error)
		assert.Equal(t, userA.Id, aMakeup.UserId, "A 的补签卡必须保留")
		// 补偿先于 child 清理执行（credit receipt applied 是授信事实，归还授信
		// 幂等可重试）；child 校验失败保留主记录与全部 child。
		assertCheckinCompUserQuota(t, userA.Id, 100000-500)
		assertCheckinCompReceipts(t, userA.Id, 1)
	})

	t.Run("makeup ledger id of another user fails closed before any delete", func(t *testing.T) {
		userA := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+42, 100000)
		userB := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+43, 100000)
		now := time.Now()
		ts := now.Unix()
		today := now.Format("2006-01-02")
		require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
			Id: 90310, UserId: userB.Id, Delta: 1, Reason: "streak_milestone_7",
			Date: today, CreatedAt: ts,
		}).Error)
		checkin := seedPendingRecoveryCheckin(t, userA.Id, 500)
		require.NoError(t, DB.Model(&Checkin{}).Where("id = ?", checkin.Id).
			Update("makeup_ledger_ids", "[90310]").Error)
		seedCheckinCreditReceipt(t, checkin.Id, userA.Id, 500)

		err := reconcilePendingCheckinCompensation(userA.Id)
		require.Error(t, err)

		var bLedger CheckinMakeupCardLedger
		require.NoError(t, DB.First(&bLedger, 90310).Error)
		assert.Equal(t, userB.Id, bLedger.UserId, "B 的 ledger 不得删除")
		var aCheckin Checkin
		require.NoError(t, DB.First(&aCheckin, checkin.Id).Error)
		assert.Equal(t, checkin.Id, aCheckin.Id, "A 的主记录必须保留")
		var aMilestone CheckinMilestoneRewardRecord
		require.NoError(t, DB.First(&aMilestone, 90100+userA.Id).Error)
		assert.Equal(t, userA.Id, aMilestone.UserId, "校验未全量通过前 A 的里程碑也不得删除")
	})

	t.Run("mixed own and other ids fail closed without partial delete", func(t *testing.T) {
		userA := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+44, 100000)
		userB := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+45, 100000)
		now := time.Now()
		ts := now.Unix()
		today := now.Format("2006-01-02")
		require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
			Id: 90320, UserId: userB.Id, Delta: 1, Reason: "streak_milestone_7",
			Date: today, CreatedAt: ts,
		}).Error)
		checkin := seedPendingRecoveryCheckin(t, userA.Id, 500)
		require.NoError(t, DB.Model(&Checkin{}).Where("id = ?", checkin.Id).
			Update("makeup_ledger_ids", "[90200,90320]").Error)
		seedCheckinCreditReceipt(t, checkin.Id, userA.Id, 500)

		err := reconcilePendingCheckinCompensation(userA.Id)
		require.Error(t, err)

		var aLedger CheckinMakeupCardLedger
		require.NoError(t, DB.First(&aLedger, 90200).Error)
		assert.Equal(t, userA.Id, aLedger.UserId, "A 自己的 ledger 也不得在部分删除中被删")
		var bLedger CheckinMakeupCardLedger
		require.NoError(t, DB.First(&bLedger, 90320).Error)
		assert.Equal(t, userB.Id, bLedger.UserId, "B 的 ledger 必须保留")
		var aMilestone CheckinMilestoneRewardRecord
		require.NoError(t, DB.First(&aMilestone, 90100+userA.Id).Error)
		assert.Equal(t, userA.Id, aMilestone.UserId, "混合列表校验失败时 A 的里程碑必须保留")
		var aCheckin Checkin
		require.NoError(t, DB.First(&aCheckin, checkin.Id).Error)
		assert.Equal(t, checkin.Id, aCheckin.Id, "A 的主记录必须保留")
		assertCheckinCompUserQuota(t, userA.Id, 100000-500)
		assertCheckinCompReceipts(t, userA.Id, 1)
	})

	t.Run("already removed ids are idempotent", func(t *testing.T) {
		userA := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+46, 100000)
		checkin := seedPendingRecoveryCheckin(t, userA.Id, 500)
		require.NoError(t, DB.Model(&Checkin{}).Where("id = ?", checkin.Id).
			Update("makeup_ledger_ids", "[999999]").Error)
		seedCheckinCreditReceipt(t, checkin.Id, userA.Id, 500)

		require.NoError(t, reconcilePendingCheckinCompensation(userA.Id))

		assertCheckinCompUserQuota(t, userA.Id, 100000-500)
		assertCheckinCompReceipts(t, userA.Id, 1)
		checkins, milestones, makeupCards := countCheckinCompRows(t, userA.Id)
		assert.Zero(t, checkins)
		assert.Zero(t, milestones)
		// 90200 不在改写后的 ownership 列表中：reconcile 绝不按列表外猜测删除
		// （保守语义：宁可残留自己的 child，也不误删任何人的记录）。
		assert.EqualValues(t, 1, makeupCards)
	})
}

// TestCheckinRecoveryChildOwnershipPreciseIDs 按持久化 ID 精确清理：同一用户
// 同一秒创建的其他 milestone / makeup ledger（不同 period_end_date/date）
// 绝不被误删。
func TestCheckinRecoveryChildOwnershipPreciseIDs(t *testing.T) {
	user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+7, 100000)
	now := time.Now()
	ts := now.Unix()
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	checkin := seedPendingRecoveryCheckin(t, user.Id, 500)
	seedCheckinCreditReceipt(t, checkin.Id, user.Id, 500)
	// 同秒无关 child：不同 period_end_date / date，必须保留。
	require.NoError(t, DB.Create(&CheckinMilestoneRewardRecord{
		UserId: user.Id, MilestoneDays: 14, PeriodStartDate: now.AddDate(0, 0, -13).Format("2006-01-02"),
		PeriodEndDate: yesterday, ConsumedQuota: 7000, RewardRatio: 0.1,
		RewardQuota: checkinCompTestMilestone, CreatedAt: ts,
	}).Error)
	require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
		UserId: user.Id, Delta: 3, Reason: "streak_milestone_14",
		Date: yesterday, CreatedAt: ts,
	}).Error)

	require.NoError(t, reconcilePendingCheckinCompensation(user.Id))

	assertCheckinCompUserQuota(t, user.Id, 100000-500)
	checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
	assert.Zero(t, checkins, "主记录必须清理")
	assert.EqualValues(t, 1, milestones, "同秒不同 period_end_date 的里程碑必须保留")
	assert.EqualValues(t, 1, makeupCards, "同秒不同 date 的补签卡必须保留")
	assertCheckinCompReceipts(t, user.Id, 1)
}

// TestCheckinRecoveryMaxQuotaBoundary P2-A：补偿闭区间契约与生产入口统一——
// delta == -MaxQuota 合法（恢复为 amount == MaxQuota），delta < -MaxQuota 拒绝。
func TestCheckinRecoveryMaxQuotaBoundary(t *testing.T) {
	t.Run("exact boundary receipt resolves to max quota", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+20, common.MaxQuota)
		checkin := &Checkin{
			UserId:             user.Id,
			CheckinDate:        "2031-01-01",
			QuotaAwarded:       common.MaxQuota,
			CheckinTier:        "basic",
			CreatedAt:          time.Now().Unix(),
			RecoveryState:      CheckinRecoveryPending,
			CompensationAmount: 0,
		}
		require.NoError(t, DB.Create(checkin).Error)
		// 生产补偿路径产生的精确边界 receipt：delta == -MaxQuota。
		require.NoError(t, DB.Create(&WalletQuotaAdjustmentReceipt{
			RequestID: fmt.Sprintf("checkin-compensate:%d", checkin.Id),
			UserID:    user.Id,
			Delta:     -common.MaxQuota,
			Status:    "applied",
			CreatedAt: common.GetTimestamp(),
			UpdatedAt: common.GetTimestamp(),
		}).Error)

		amount, err := resolveCheckinCompensationAmount(checkin)
		require.NoError(t, err)
		assert.Equal(t, common.MaxQuota, amount)
		var row Checkin
		require.NoError(t, DB.First(&row, checkin.Id).Error)
		assert.Equal(t, common.MaxQuota, row.CompensationAmount, "receipt 路径必须持久化精确边界金额")
	})

	t.Run("exact boundary debit applies through full reconcile chain", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+22, common.MaxQuota)
		checkin := seedPendingRecoveryCheckin(t, user.Id, common.MaxQuota)
		seedCheckinCreditReceipt(t, checkin.Id, user.Id, common.MaxQuota)
		// 不预置补偿 receipt：reconcile 必须实际执行一次精确边界扣减。
		require.NoError(t, reconcilePendingCheckinCompensation(user.Id))
		assertCheckinCompUserQuota(t, user.Id, 0)
		assertCheckinCompReceipts(t, user.Id, 1)
		checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
		assert.Zero(t, checkins)
		assert.Zero(t, milestones)
		assert.Zero(t, makeupCards)
	})

	t.Run("delta below max quota rejected without side effects", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+21, 100000)
		checkin := &Checkin{
			UserId:             user.Id,
			CheckinDate:        "2031-01-02",
			QuotaAwarded:       500,
			CheckinTier:        "basic",
			CreatedAt:          time.Now().Unix(),
			RecoveryState:      CheckinRecoveryPending,
			CompensationAmount: 0,
		}
		require.NoError(t, DB.Create(checkin).Error)
		seedCheckinCreditReceipt(t, checkin.Id, user.Id, common.MaxQuota)
		// 越界 receipt（极端负数，取反必溢出）。
		require.NoError(t, DB.Create(&WalletQuotaAdjustmentReceipt{
			RequestID: fmt.Sprintf("checkin-compensate:%d", checkin.Id),
			UserID:    user.Id,
			Delta:     -common.MaxQuota - 1,
			Status:    "applied",
			CreatedAt: common.GetTimestamp(),
			UpdatedAt: common.GetTimestamp(),
		}).Error)

		err := reconcilePendingCheckinCompensation(user.Id)
		require.Error(t, err, "越界 delta 必须 fail-closed")

		// 拒绝路径：不删除主记录、不改额度、不产生新补偿 receipt（预置的
		// 越界 receipt 保持原样）。
		assertCheckinCompUserQuota(t, user.Id, 100000)
		var checkins int64
		require.NoError(t, DB.Model(&Checkin{}).Where("user_id = ?", user.Id).Count(&checkins).Error)
		assert.EqualValues(t, 1, checkins, "主记录不得删除")
		assertCheckinCompReceipts(t, user.Id, 1)
		var receipt WalletQuotaAdjustmentReceipt
		require.NoError(t, DB.Where("request_id = ?", fmt.Sprintf("checkin-compensate:%d", checkin.Id)).First(&receipt).Error)
		assert.Equal(t, -common.MaxQuota-1, receipt.Delta, "越界 receipt 不得被改写")
	})
}

// TestCheckinRecoveryLegacyFallbackCandidateGate（Stage D）旧数据（无 MilestoneID
// / MakeupLedgerIDs ownership）fallback 必须先查询候选再按明确 ID 删除：
//   - 候选 0：幂等成功；
//   - 候选 1：正确清理；
//   - 候选 >1：fail-closed 报错，不删除任何候选、不删除主记录；
//   - milestone 已清理但 makeup 多候选：主记录保留，不误删。
func TestCheckinRecoveryLegacyFallbackCandidateGate(t *testing.T) {
	seedLegacyCheckin := func(t *testing.T, userId int) *Checkin {
		t.Helper()
		now := time.Now()
		checkin := &Checkin{
			UserId:              userId,
			CheckinDate:         now.Format("2006-01-02"),
			QuotaAwarded:        500,
			CheckinTier:         "basic",
			CreatedAt:           now.Unix(),
			CompensationPending: true,
		}
		require.NoError(t, DB.Create(checkin).Error)
		return checkin
	}

	t.Run("multiple milestone candidates fail closed", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+50, 100000)
		now := time.Now()
		ts := now.Unix()
		today := now.Format("2006-01-02")
		seedLegacyCheckin(t, user.Id)
		// 同 user/created_at/period_end_date、不同 milestone_days 的两条候选：
		// (user_id, milestone_days, period_end_date) 唯一索引允许共存。
		require.NoError(t, DB.Create(&CheckinMilestoneRewardRecord{
			UserId: user.Id, MilestoneDays: 7, PeriodStartDate: today,
			PeriodEndDate: today, ConsumedQuota: 7000, RewardRatio: 0.1,
			RewardQuota: checkinCompTestMilestone, CreatedAt: ts,
		}).Error)
		require.NoError(t, DB.Create(&CheckinMilestoneRewardRecord{
			UserId: user.Id, MilestoneDays: 14, PeriodStartDate: now.AddDate(0, 0, -13).Format("2006-01-02"),
			PeriodEndDate: today, ConsumedQuota: 7000, RewardRatio: 0.1,
			RewardQuota: checkinCompTestMilestone, CreatedAt: ts,
		}).Error)

		err := reconcilePendingCheckinCompensation(user.Id)
		require.Error(t, err)
		require.Contains(t, err.Error(), "refusing to delete")

		var milestones int64
		require.NoError(t, DB.Model(&CheckinMilestoneRewardRecord{}).Where("user_id = ?", user.Id).Count(&milestones).Error)
		assert.EqualValues(t, 2, milestones, "多候选必须全部保留")
		var checkins int64
		require.NoError(t, DB.Model(&Checkin{}).Where("user_id = ?", user.Id).Count(&checkins).Error)
		assert.EqualValues(t, 1, checkins, "主记录必须保留")
	})

	t.Run("multiple makeup candidates fail closed", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+51, 100000)
		now := time.Now()
		ts := now.Unix()
		today := now.Format("2006-01-02")
		seedLegacyCheckin(t, user.Id)
		require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
			UserId: user.Id, Delta: 1, Reason: "streak_milestone_7",
			Date: today, CreatedAt: ts,
		}).Error)
		require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
			UserId: user.Id, Delta: 1, Reason: "streak_milestone_14",
			Date: today, CreatedAt: ts,
		}).Error)

		err := reconcilePendingCheckinCompensation(user.Id)
		require.Error(t, err)
		require.Contains(t, err.Error(), "refusing to delete")

		var makeups int64
		require.NoError(t, DB.Model(&CheckinMakeupCardLedger{}).Where("user_id = ?", user.Id).Count(&makeups).Error)
		assert.EqualValues(t, 2, makeups, "多候选必须全部保留")
		var checkins int64
		require.NoError(t, DB.Model(&Checkin{}).Where("user_id = ?", user.Id).Count(&checkins).Error)
		assert.EqualValues(t, 1, checkins, "主记录必须保留")
	})

	t.Run("zero candidates is idempotent", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+52, 100000)
		seedLegacyCheckin(t, user.Id)

		require.NoError(t, reconcilePendingCheckinCompensation(user.Id))

		assertCheckinCompUserQuota(t, user.Id, 100000-500)
		assertCheckinCompReceipts(t, user.Id, 1)
		checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
		assert.Zero(t, checkins)
		assert.Zero(t, milestones)
		assert.Zero(t, makeupCards)
	})

	t.Run("single candidate cleans up correctly", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+53, 100000)
		now := time.Now()
		ts := now.Unix()
		today := now.Format("2006-01-02")
		seedLegacyCheckin(t, user.Id)
		require.NoError(t, DB.Create(&CheckinMilestoneRewardRecord{
			UserId: user.Id, MilestoneDays: 7, PeriodStartDate: today,
			PeriodEndDate: today, ConsumedQuota: 7000, RewardRatio: 0.1,
			RewardQuota: checkinCompTestMilestone, CreatedAt: ts,
		}).Error)
		require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
			UserId: user.Id, Delta: 1, Reason: "streak_milestone_7",
			Date: today, CreatedAt: ts,
		}).Error)

		require.NoError(t, reconcilePendingCheckinCompensation(user.Id))

		// 动态金额：500 + 700 = 1200（旧数据无持久化金额）。
		assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone)
		assertCheckinCompReceipts(t, user.Id, 1)
		checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
		assert.Zero(t, checkins)
		assert.Zero(t, milestones)
		assert.Zero(t, makeupCards)
	})

	t.Run("milestone cleaned but makeup multi-candidate keeps main record", func(t *testing.T) {
		user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+54, 100000)
		now := time.Now()
		ts := now.Unix()
		today := now.Format("2006-01-02")
		seedLegacyCheckin(t, user.Id)
		require.NoError(t, DB.Create(&CheckinMilestoneRewardRecord{
			UserId: user.Id, MilestoneDays: 7, PeriodStartDate: today,
			PeriodEndDate: today, ConsumedQuota: 7000, RewardRatio: 0.1,
			RewardQuota: checkinCompTestMilestone, CreatedAt: ts,
		}).Error)
		require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
			UserId: user.Id, Delta: 1, Reason: "streak_milestone_7",
			Date: today, CreatedAt: ts,
		}).Error)
		require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
			UserId: user.Id, Delta: 1, Reason: "streak_milestone_14",
			Date: today, CreatedAt: ts,
		}).Error)

		err := reconcilePendingCheckinCompensation(user.Id)
		require.Error(t, err)
		require.Contains(t, err.Error(), "refusing to delete")

		var milestones int64
		require.NoError(t, DB.Model(&CheckinMilestoneRewardRecord{}).Where("user_id = ?", user.Id).Count(&milestones).Error)
		assert.Zero(t, milestones, "唯一 milestone 候选已清理")
		var makeups int64
		require.NoError(t, DB.Model(&CheckinMakeupCardLedger{}).Where("user_id = ?", user.Id).Count(&makeups).Error)
		assert.EqualValues(t, 2, makeups, "makeup 多候选必须全部保留")
		var checkins int64
		require.NoError(t, DB.Model(&Checkin{}).Where("user_id = ?", user.Id).Count(&checkins).Error)
		assert.EqualValues(t, 1, checkins, "makeup 多候选时主记录不得删除")
	})
}

// TestCheckinRecoveryLegacySameSecondDistinctChildrenPreserved 旧数据（仅标记、
// 无 ownership）按 user+created_at+period_end_date/date 保守精确匹配：同秒但
// period_end_date/date 不同的历史 child 保留；动态金额只计入本次 child。
func TestCheckinRecoveryLegacySameSecondDistinctChildrenPreserved(t *testing.T) {
	user := seedCheckinRecoveryUser(t, checkinRecoveryTestUserBase+8, 100000)
	now := time.Now()
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	ts := now.Unix()
	checkin := &Checkin{
		UserId:              user.Id,
		CheckinDate:         today,
		QuotaAwarded:        500,
		CheckinTier:         "basic",
		CreatedAt:           ts,
		CompensationPending: true,
	}
	require.NoError(t, DB.Create(checkin).Error)
	// 本次 child。
	require.NoError(t, DB.Create(&CheckinMilestoneRewardRecord{
		UserId: user.Id, MilestoneDays: 7, PeriodStartDate: today,
		PeriodEndDate: today, ConsumedQuota: 7000, RewardRatio: 0.1,
		RewardQuota: checkinCompTestMilestone, CreatedAt: ts,
	}).Error)
	require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
		UserId: user.Id, Delta: 1, Reason: "streak_milestone_7",
		Date: today, CreatedAt: ts,
	}).Error)
	// 同秒无关 child（不同 period_end_date / date）：保守匹配不得误删。
	require.NoError(t, DB.Create(&CheckinMilestoneRewardRecord{
		UserId: user.Id, MilestoneDays: 14, PeriodStartDate: now.AddDate(0, 0, -13).Format("2006-01-02"),
		PeriodEndDate: yesterday, ConsumedQuota: 7000, RewardRatio: 0.1,
		RewardQuota: checkinCompTestMilestone, CreatedAt: ts,
	}).Error)
	require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
		UserId: user.Id, Delta: 3, Reason: "streak_milestone_14",
		Date: yesterday, CreatedAt: ts,
	}).Error)

	require.NoError(t, reconcilePendingCheckinCompensation(user.Id))

	// 动态金额只计入本次 milestone（period_end_date=today）：500 + 700 = 1200。
	assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone)
	checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
	assert.Zero(t, checkins)
	assert.EqualValues(t, 1, milestones, "同秒不同 period_end_date 的里程碑必须保留")
	assert.EqualValues(t, 1, makeupCards, "同秒不同 date 的补签卡必须保留")
	assertCheckinCompReceipts(t, user.Id, 1)
}
