package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 本文件覆盖 P2 签到补偿清理的可恢复状态机：
//   - CompensationAmount 持久化原始补偿总额（首次补偿前写入，恢复时不再动态重算）；
//   - 补偿成功后清理里程碑/补签卡/主记录任一步失败 → 保留 pending 主记录，
//     reconcile 重试只清理不重复扣额（receipt 幂等）；
//   - child 清理全部成功后才删除主记录（防"父已删、child 残留"）；
//   - 无授信失败路径（IncreaseUserQuotaTx 失败 + 清理失败）落 cleanup_pending
//     独立状态：只清理、绝不补偿。
//
// 故障注入沿用 SQLite 触发器（glebarez/sqlite）：BEFORE DELETE / BEFORE UPDATE
// + RAISE(ABORT) 确定性失败，DROP 后恢复。

const (
	checkinCleanupTestUserBase = 7801
)

func armCheckinMilestoneDeleteTrigger(t *testing.T) {
	t.Helper()
	const name = "trg_fail_checkin_milestone_del"
	require.NoError(t, DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)).Error)
	require.NoError(t, DB.Exec(fmt.Sprintf("CREATE TRIGGER %s BEFORE DELETE ON checkin_milestone_rewards BEGIN SELECT RAISE(ABORT, 'injected'); END;", name)).Error)
	t.Cleanup(func() { DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)) })
}

func dropCheckinMilestoneDeleteTrigger(t *testing.T) {
	t.Helper()
	require.NoError(t, DB.Exec("DROP TRIGGER IF EXISTS trg_fail_checkin_milestone_del").Error)
}

func armCheckinMakeupDeleteTrigger(t *testing.T) {
	t.Helper()
	const name = "trg_fail_checkin_makeup_del"
	require.NoError(t, DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)).Error)
	require.NoError(t, DB.Exec(fmt.Sprintf("CREATE TRIGGER %s BEFORE DELETE ON checkin_makeup_card_ledgers BEGIN SELECT RAISE(ABORT, 'injected'); END;", name)).Error)
	t.Cleanup(func() { DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)) })
}

func dropCheckinMakeupDeleteTrigger(t *testing.T) {
	t.Helper()
	require.NoError(t, DB.Exec("DROP TRIGGER IF EXISTS trg_fail_checkin_makeup_del").Error)
}

func armCheckinDeleteTrigger(t *testing.T) {
	t.Helper()
	const name = "trg_fail_checkin_del"
	require.NoError(t, DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)).Error)
	require.NoError(t, DB.Exec(fmt.Sprintf("CREATE TRIGGER %s BEFORE DELETE ON checkins BEGIN SELECT RAISE(ABORT, 'injected'); END;", name)).Error)
	t.Cleanup(func() { DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)) })
}

func dropCheckinDeleteTrigger(t *testing.T) {
	t.Helper()
	require.NoError(t, DB.Exec("DROP TRIGGER IF EXISTS trg_fail_checkin_del").Error)
}

func armCheckinUserQuotaUpdateTrigger(t *testing.T) {
	t.Helper()
	const name = "trg_fail_checkin_user_quota"
	require.NoError(t, DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)).Error)
	require.NoError(t, DB.Exec(fmt.Sprintf("CREATE TRIGGER %s BEFORE UPDATE ON users BEGIN SELECT RAISE(ABORT, 'injected'); END;", name)).Error)
	t.Cleanup(func() { DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)) })
}

func dropCheckinUserQuotaUpdateTrigger(t *testing.T) {
	t.Helper()
	require.NoError(t, DB.Exec("DROP TRIGGER IF EXISTS trg_fail_checkin_user_quota").Error)
}

func assertCheckinPendingState(t *testing.T, checkinId, wantAmount int, wantCompensation, wantCleanup bool) {
	t.Helper()
	var pending Checkin
	require.NoError(t, DB.First(&pending, checkinId).Error)
	assert.Equal(t, wantAmount, pending.CompensationAmount)
	assert.Equal(t, wantCompensation, pending.CompensationPending)
	assert.Equal(t, wantCleanup, pending.CleanupPending)
}

// TestCheckinCleanupStateMachineMilestoneCleanupFailure（P2 测试 C1）
// 补偿成功 + milestone 清理失败：quota 只补偿一次、receipt applied、主记录保留、
// compensation_pending 保持、当日不可重签；重试不重复扣额；恢复后清理完成。
func TestCheckinCleanupStateMachineMilestoneCleanupFailure(t *testing.T) {
	user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+0, 100000)
	checkin := seedPendingCheckinWithSideEffects(t, user.Id)
	armCheckinMilestoneDeleteTrigger(t)

	err := reconcilePendingCheckinCompensation(user.Id)
	require.Error(t, err)
	require.Contains(t, err.Error(), "里程碑")

	// quota 只补偿一次（receipt 幂等），金额持久化。
	assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone)
	assertCheckinCompReceipts(t, user.Id, 1)
	assertCheckinPendingState(t, checkin.Id, 500+checkinCompTestMilestone, true, false)
	var milestones, makeupCards int64
	require.NoError(t, DB.Model(&CheckinMilestoneRewardRecord{}).Where("user_id = ?", user.Id).Count(&milestones).Error)
	require.NoError(t, DB.Model(&CheckinMakeupCardLedger{}).Where("user_id = ?", user.Id).Count(&makeupCards).Error)
	assert.EqualValues(t, 1, milestones, "milestone 删除失败必须残留（可恢复）")
	assert.EqualValues(t, 1, makeupCards, "milestone 失败时不得继续清理后续步骤")

	// 当日不可重复签到（reconcile 失败先于频率校验）。
	_, err = UserCheckin(user.Id)
	require.Error(t, err)

	// 重试：receipt 幂等，不重复扣额，仍因 milestone 失败。
	err = reconcilePendingCheckinCompensation(user.Id)
	require.Error(t, err)
	assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone)
	assertCheckinCompReceipts(t, user.Id, 1)

	// 恢复后清理完成（主记录最后删除）。
	dropCheckinMilestoneDeleteTrigger(t)
	require.NoError(t, reconcilePendingCheckinCompensation(user.Id))
	assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone)
	checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
	assert.Zero(t, checkins)
	assert.Zero(t, milestones)
	assert.Zero(t, makeupCards)
}

// TestCheckinCleanupStateMachineMakeupCleanupFailure（P2 测试 C2/C4）
// 补偿成功 + milestone 已删 + makeup 清理失败（部分清理状态）：
// 重试按持久化金额处理（milestone 已删不把金额算小、不重复扣额），
// 恢复后完成清理并删除主记录。
func TestCheckinCleanupStateMachineMakeupCleanupFailure(t *testing.T) {
	user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+1, 100000)
	checkin := seedPendingCheckinWithSideEffects(t, user.Id)
	armCheckinMakeupDeleteTrigger(t)

	err := reconcilePendingCheckinCompensation(user.Id)
	require.Error(t, err)
	require.Contains(t, err.Error(), "补签卡")

	assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone)
	assertCheckinCompReceipts(t, user.Id, 1)
	assertCheckinPendingState(t, checkin.Id, 500+checkinCompTestMilestone, true, false)
	var milestones, makeupCards int64
	require.NoError(t, DB.Model(&CheckinMilestoneRewardRecord{}).Where("user_id = ?", user.Id).Count(&milestones).Error)
	require.NoError(t, DB.Model(&CheckinMakeupCardLedger{}).Where("user_id = ?", user.Id).Count(&makeupCards).Error)
	assert.Zero(t, milestones, "milestone 必须先清理成功")
	assert.EqualValues(t, 1, makeupCards, "makeup 删除失败必须残留")

	// 重试：milestone 已删，但金额按持久化 CompensationAmount=1200 处理，
	// 不退回动态计算（否则会算成 500 且与 receipt payload 冲突），不重复扣额。
	err = reconcilePendingCheckinCompensation(user.Id)
	require.Error(t, err)
	assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone)
	assertCheckinCompReceipts(t, user.Id, 1)
	assertCheckinPendingState(t, checkin.Id, 500+checkinCompTestMilestone, true, false)

	dropCheckinMakeupDeleteTrigger(t)
	require.NoError(t, reconcilePendingCheckinCompensation(user.Id))
	assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone)
	checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
	assert.Zero(t, checkins)
	assert.Zero(t, milestones)
	assert.Zero(t, makeupCards)
}

// TestCheckinCleanupStateMachineMainRecordDeleteFailure（P2 测试 C3）
// 补偿成功 + child 已清理 + 主记录删除失败：主记录保留作为 recovery anchor，
// 重试不重复补偿，恢复后清理完成才结束 pending。
func TestCheckinCleanupStateMachineMainRecordDeleteFailure(t *testing.T) {
	user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+2, 100000)
	checkin := seedPendingCheckinWithSideEffects(t, user.Id)
	armCheckinDeleteTrigger(t)

	err := reconcilePendingCheckinCompensation(user.Id)
	require.Error(t, err)
	require.Contains(t, err.Error(), "主记录")

	assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone)
	assertCheckinCompReceipts(t, user.Id, 1)
	assertCheckinPendingState(t, checkin.Id, 500+checkinCompTestMilestone, true, false)
	checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
	assert.EqualValues(t, 1, checkins, "主记录必须保留作为 recovery anchor")
	assert.Zero(t, milestones)
	assert.Zero(t, makeupCards)

	// 重试不重复补偿。
	err = reconcilePendingCheckinCompensation(user.Id)
	require.Error(t, err)
	assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone)
	assertCheckinCompReceipts(t, user.Id, 1)

	dropCheckinDeleteTrigger(t)
	require.NoError(t, reconcilePendingCheckinCompensation(user.Id))
	assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone)
	checkins, _, _ = countCheckinCompRows(t, user.Id)
	assert.Zero(t, checkins)
}

// TestCheckinCleanupStateMachinePartialCleanupRetryUsesPersistedAmount（P2 测试 C4）
// 直接 seed 部分清理状态（金额已持久化 + receipt 已 applied + milestone 已删 +
// makeup 残留）：重试按持久化金额幂等处理，恢复后完成清理。
func TestCheckinCleanupStateMachinePartialCleanupRetryUsesPersistedAmount(t *testing.T) {
	user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+3, 100000)
	checkin := seedPendingCheckinWithSideEffects(t, user.Id)
	// 模拟第一次 reconcile 已补偿 + 已删 milestone + 已持久化金额。
	require.NoError(t, checkinCompensateQuota(DB, checkin.Id, user.Id, 500+checkinCompTestMilestone))
	require.NoError(t, rollbackCheckinMilestoneRewardAt(user.Id, checkin.CreatedAt, checkin.CheckinDate))
	require.NoError(t, DB.Model(&Checkin{}).Where("id = ?", checkin.Id).
		Updates(map[string]interface{}{"compensation_amount": 500 + checkinCompTestMilestone}).Error)
	armCheckinMakeupDeleteTrigger(t)

	err := reconcilePendingCheckinCompensation(user.Id)
	require.Error(t, err)
	require.Contains(t, err.Error(), "补签卡")

	// receipt 已 applied 且金额一致 → 幂等 no-op，不重复扣额。
	assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone)
	assertCheckinCompReceipts(t, user.Id, 1)

	dropCheckinMakeupDeleteTrigger(t)
	require.NoError(t, reconcilePendingCheckinCompensation(user.Id))
	assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone)
	checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
	assert.Zero(t, checkins)
	assert.Zero(t, milestones)
	assert.Zero(t, makeupCards)
}

// TestCheckinCleanupStateMachineQuotaFailRollbackCleanupPending（P2 测试 C5）
// IncreaseUserQuotaTx 失败（无授信）且回滚清理失败：不得静默留下阻塞当日重签的
// 签到行，落独立 cleanup_pending 状态；恢复后下次签到入口只清理不补偿，正常完成
// 当日签到。
func TestCheckinCleanupStateMachineQuotaFailRollbackCleanupPending(t *testing.T) {
	user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+4, 100000)
	setCheckinCompensationConfig(t)
	insertConsumeLogAt(t, user.Id, checkinCompTestDailyQuota, time.Now())
	armCheckinUserQuotaUpdateTrigger(t)
	armCheckinDeleteTrigger(t)

	_, err := UserCheckin(user.Id)
	require.Error(t, err)
	require.Contains(t, err.Error(), "更新额度出错")

	// 无授信：不补偿、无补偿 receipt；清理失败 → cleanup_pending（绝非
	// compensation_pending）。补偿金额在授信前预持久化（意图记录，非补偿事实），
	// recovery 以 credit receipt 判定授信，绝不以金额>0 判定补偿。
	assertCheckinCompUserQuota(t, user.Id, 100000)
	assertCheckinCompReceipts(t, user.Id, 0)
	var pending Checkin
	require.NoError(t, DB.Where("user_id = ? AND cleanup_pending = ?", user.Id, true).First(&pending).Error)
	assert.False(t, pending.CompensationPending, "无授信行不得误标 compensation_pending")
	assert.Equal(t, checkinCompTestDailyReward, pending.CompensationAmount, "金额为授信前预持久化的意图记录")

	// 恢复：下一次签到入口 reconcile 只清理不补偿，随后正常完成当日签到。
	dropCheckinUserQuotaUpdateTrigger(t)
	dropCheckinDeleteTrigger(t)
	outcome, err := UserCheckin(user.Id)
	require.NoError(t, err)
	require.NotNil(t, outcome)
	assertCheckinCompUserQuota(t, user.Id, 100000+checkinCompTestDailyReward)
	var cleanupCount int64
	require.NoError(t, DB.Model(&Checkin{}).
		Where("user_id = ? AND cleanup_pending = ?", user.Id, true).Count(&cleanupCount).Error)
	assert.Zero(t, cleanupCount, "恢复后 cleanup-pending 必须清除")
	assertCheckinCompReceipts(t, user.Id, 0)
}
