package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 本文件覆盖 SQLite 签到补偿状态机的收口（P2-C）：
//   - persistCheckinCompensationAmount：0→amount 条件写入、RowsAffected 检查、
//     相同金额幂等、不同金额冲突、主记录缺失报错、金额越界报错；
//   - resolveCheckinCompensationAmount：负金额/超界/receipt 归属与状态/delta
//     异常一律 fail-closed，极端负数取反不得溢出；
//   - 补签卡部分成功后只回滚本次创建的 ledger，绝不误删历史同 reason 发放；
//     回滚失败保留主记录并落 cleanup_pending；
//   - reconcile 的 child 清理按 created_at 精确 ownership，历史 child 保留。

// armCheckinUpdateTrigger 让所有 UPDATE checkins 失败（持久化/标记不可写）。
func armCheckinUpdateTrigger(t *testing.T) {
	t.Helper()
	const name = "trg_fail_checkin_update"
	require.NoError(t, DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)).Error)
	require.NoError(t, DB.Exec(fmt.Sprintf(
		"CREATE TRIGGER %s BEFORE UPDATE ON checkins BEGIN SELECT RAISE(ABORT, 'injected'); END;",
		name,
	)).Error)
	t.Cleanup(func() { DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)) })
}

// armCheckinMakeupGrantOverflowTrigger 让 delta>5 的补签卡发放失败（第二条
// 规则失败注入）。
func armCheckinMakeupGrantOverflowTrigger(t *testing.T) {
	t.Helper()
	const name = "trg_fail_checkin_makeup_grant"
	require.NoError(t, DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)).Error)
	require.NoError(t, DB.Exec(fmt.Sprintf(
		"CREATE TRIGGER %s BEFORE INSERT ON checkin_makeup_card_ledgers WHEN NEW.delta > 5 BEGIN SELECT RAISE(ABORT, 'injected'); END;",
		name,
	)).Error)
	t.Cleanup(func() { DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", name)) })
}

func dropCheckinMakeupGrantOverflowTrigger(t *testing.T) {
	t.Helper()
	require.NoError(t, DB.Exec("DROP TRIGGER IF EXISTS trg_fail_checkin_makeup_grant").Error)
}

func dropCheckinUpdateTrigger(t *testing.T) {
	t.Helper()
	require.NoError(t, DB.Exec("DROP TRIGGER IF EXISTS trg_fail_checkin_update").Error)
}

func dropCheckinStateUpdateTrigger(t *testing.T) {
	t.Helper()
	require.NoError(t, DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", checkinStateFailTriggerName)).Error)
}

// TestPersistCheckinCompensationAmount 表驱动覆盖持久化语义。
func TestPersistCheckinCompensationAmount(t *testing.T) {
	user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+10, 100000)
	checkin := &Checkin{
		UserId:       user.Id,
		CheckinDate:  time.Now().Format("2006-01-02"),
		QuotaAwarded: 100,
		CreatedAt:    time.Now().Unix(),
	}
	require.NoError(t, DB.Create(checkin).Error)

	t.Run("parameter errors", func(t *testing.T) {
		require.Error(t, persistCheckinCompensationAmount(0, 100))
		require.Error(t, persistCheckinCompensationAmount(checkin.Id, 0))
		require.Error(t, persistCheckinCompensationAmount(checkin.Id, -100))
		require.Error(t, persistCheckinCompensationAmount(checkin.Id, common.MaxQuota+1))
	})

	t.Run("write from zero succeeds", func(t *testing.T) {
		require.NoError(t, persistCheckinCompensationAmount(checkin.Id, 800))
		var row Checkin
		require.NoError(t, DB.First(&row, checkin.Id).Error)
		assert.Equal(t, 800, row.CompensationAmount)
	})

	t.Run("same amount idempotent", func(t *testing.T) {
		require.NoError(t, persistCheckinCompensationAmount(checkin.Id, 800))
		var row Checkin
		require.NoError(t, DB.First(&row, checkin.Id).Error)
		assert.Equal(t, 800, row.CompensationAmount)
	})

	t.Run("different non-zero amount conflicts", func(t *testing.T) {
		require.Error(t, persistCheckinCompensationAmount(checkin.Id, 900))
		var row Checkin
		require.NoError(t, DB.First(&row, checkin.Id).Error)
		assert.Equal(t, 800, row.CompensationAmount, "冲突时不得覆盖已持久化金额")
	})

	t.Run("missing main record errors", func(t *testing.T) {
		require.Error(t, persistCheckinCompensationAmount(999999, 100))
	})
}

// TestResolveCheckinCompensationAmountValidation 异常数据一律 fail-closed。
// 每个子测试独立 seed 主记录（receipt 按主记录 id 命名，避免串扰）。
func TestResolveCheckinCompensationAmountValidation(t *testing.T) {
	seedCheckin := func(t *testing.T, userID int, date string) *Checkin {
		t.Helper()
		checkin := &Checkin{
			UserId:              userID,
			CheckinDate:         date,
			QuotaAwarded:        500,
			CompensationPending: true,
			CreatedAt:           time.Now().Unix(),
		}
		require.NoError(t, DB.Create(checkin).Error)
		return checkin
	}
	seedReceipt := func(t *testing.T, checkinID, userID, delta int, status string) {
		t.Helper()
		require.NoError(t, DB.Create(&WalletQuotaAdjustmentReceipt{
			RequestID: fmt.Sprintf("checkin-compensate:%d", checkinID),
			UserID:    userID,
			Delta:     delta,
			Status:    status,
			CreatedAt: common.GetTimestamp(),
			UpdatedAt: common.GetTimestamp(),
		}).Error)
	}

	t.Run("nil checkin", func(t *testing.T) {
		_, err := resolveCheckinCompensationAmount(nil)
		require.Error(t, err)
	})

	t.Run("negative persisted amount", func(t *testing.T) {
		user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+30, 100000)
		checkin := seedCheckin(t, user.Id, "2030-01-01")
		require.NoError(t, DB.Model(&Checkin{}).Where("id = ?", checkin.Id).
			Update("compensation_amount", -10).Error)
		_, err := resolveCheckinCompensationAmount(checkin)
		require.Error(t, err, "负金额必须报错")
	})

	t.Run("amount exceeds max quota", func(t *testing.T) {
		user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+31, 100000)
		checkin := seedCheckin(t, user.Id, "2030-01-02")
		require.NoError(t, DB.Model(&Checkin{}).Where("id = ?", checkin.Id).
			Update("compensation_amount", common.MaxQuota+1).Error)
		_, err := resolveCheckinCompensationAmount(checkin)
		require.Error(t, err, "超界金额必须报错")
	})

	t.Run("receipt user mismatch", func(t *testing.T) {
		user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+32, 100000)
		checkin := seedCheckin(t, user.Id, "2030-01-03")
		seedReceipt(t, checkin.Id, user.Id+1, -600, "applied")
		_, err := resolveCheckinCompensationAmount(checkin)
		require.Error(t, err, "receipt 归属用户不匹配必须报错")
	})

	t.Run("receipt not applied", func(t *testing.T) {
		user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+33, 100000)
		checkin := seedCheckin(t, user.Id, "2030-01-04")
		seedReceipt(t, checkin.Id, user.Id, -600, "pending")
		_, err := resolveCheckinCompensationAmount(checkin)
		require.Error(t, err, "receipt 未 applied 必须报错")
	})

	t.Run("receipt non-negative delta", func(t *testing.T) {
		user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+34, 100000)
		checkin := seedCheckin(t, user.Id, "2030-01-05")
		seedReceipt(t, checkin.Id, user.Id, 600, "applied")
		_, err := resolveCheckinCompensationAmount(checkin)
		require.Error(t, err, "receipt delta 非负必须报错")
	})

	t.Run("receipt extreme negative delta rejected before negation", func(t *testing.T) {
		user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+35, 100000)
		checkin := seedCheckin(t, user.Id, "2030-01-06")
		// 极端负数取反会溢出 int：必须在下界（-MaxQuota）处被拒绝。
		seedReceipt(t, checkin.Id, user.Id, -common.MaxQuota-1, "applied")
		_, err := resolveCheckinCompensationAmount(checkin)
		require.Error(t, err, "极端负数必须在下界被拒绝，不得取反溢出")
	})

	t.Run("valid receipt persists amount", func(t *testing.T) {
		user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+36, 100000)
		checkin := seedCheckin(t, user.Id, "2030-01-07")
		seedReceipt(t, checkin.Id, user.Id, -600, "applied")
		amount, err := resolveCheckinCompensationAmount(checkin)
		require.NoError(t, err)
		assert.Equal(t, 600, amount)
		var row Checkin
		require.NoError(t, DB.First(&row, checkin.Id).Error)
		assert.Equal(t, 600, row.CompensationAmount, "receipt 路径必须持久化金额")
	})

	t.Run("negative awarded quota", func(t *testing.T) {
		user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+37, 100000)
		checkin := seedCheckin(t, user.Id, "2030-01-08")
		checkin.QuotaAwarded = -100
		_, err := resolveCheckinCompensationAmount(checkin)
		require.Error(t, err, "负 QuotaAwarded 必须报错")
	})
}

// TestGrantMakeupCardsPartialFailureRollsBackOnlyCreated 单一补签卡规则发放失败
// （真实可达路径：GetNormalizedCheckinSetting 按 Days 去重，同一 Days 只有一条
// 规则，不存在"第一条成功、第二条失败"的生产路径）：本次发放失败即整体失败，
// milestone 与主记录回滚、额度未授信不补偿、无 receipt；历史不同 reason 的
// 旧卡绝不被误删。
func TestGrantMakeupCardsPartialFailureRollsBackOnlyCreated(t *testing.T) {
	user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+12, 100000)
	setCheckinCompensationConfig(t)
	cfg := operation_setting.GetCheckinSetting()
	// 单一规则 Count=10 > 5 触发插入失败（触发器 WHEN NEW.delta > 5）。
	cfg.MakeupGrantRules = []operation_setting.CheckinMakeupGrantRule{
		{Days: 7, Count: 10},
	}
	armCheckinMakeupGrantOverflowTrigger(t)
	seedStreakBase(t, user.Id)
	// 历史旧卡（不同 reason）：绝不允许被回滚误删。
	now := time.Now()
	require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
		UserId:    user.Id,
		Delta:     3,
		Reason:    "streak_milestone_14",
		Date:      now.AddDate(0, 0, -3).Format("2006-01-02"),
		CreatedAt: now.AddDate(0, 0, -3).Unix(),
	}).Error)

	_, err := UserCheckin(user.Id)
	require.Error(t, err)
	require.Contains(t, err.Error(), "发放补签卡出错")

	assertCheckinCompUserQuota(t, user.Id, 100000)
	assertCheckinCompReceipts(t, user.Id, 0)
	var checkins, milestones, makeupCards int64
	require.NoError(t, DB.Model(&Checkin{}).Where("user_id = ?", user.Id).Count(&checkins).Error)
	require.NoError(t, DB.Model(&CheckinMilestoneRewardRecord{}).Where("user_id = ?", user.Id).Count(&milestones).Error)
	require.NoError(t, DB.Model(&CheckinMakeupCardLedger{}).Where("user_id = ?", user.Id).Count(&makeupCards).Error)
	assert.EqualValues(t, 6, checkins, "seed 6 条保留，本次主记录必须回滚")
	assert.Zero(t, milestones, "本次里程碑必须回滚")
	assert.EqualValues(t, 1, makeupCards, "历史旧卡必须保留，本次发放失败未创建新卡")
	var pending int64
	require.NoError(t, DB.Model(&Checkin{}).
		Where("user_id = ? AND (recovery_state = ? OR compensation_pending = ? OR cleanup_pending = ?)", user.Id, CheckinRecoveryPending, true, true).Count(&pending).Error)
	assert.Zero(t, pending, "回滚完整时不得残留 pending 行")
}

// TestGrantMakeupCardsPartialFailureRollbackFailureKeepsCleanupPending
// 单一补签卡规则发放失败 + 主记录回滚删除失败：主记录必须保留并落
// cleanup_pending（durable anchor），金额未持久化（发放早于持久化）；恢复后
// 下次签到入口 reconcile 只清理不补偿，随后正常完成当日签到。
func TestGrantMakeupCardsPartialFailureRollbackFailureKeepsCleanupPending(t *testing.T) {
	user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+13, 100000)
	setCheckinCompensationConfig(t)
	cfg := operation_setting.GetCheckinSetting()
	cfg.MakeupGrantRules = []operation_setting.CheckinMakeupGrantRule{
		{Days: 7, Count: 10},
	}
	armCheckinMakeupGrantOverflowTrigger(t)
	armCheckinDeleteTrigger(t) // 回滚主记录删除失败 → 保留 cleanup-pending anchor
	seedStreakBase(t, user.Id)

	_, err := UserCheckin(user.Id)
	require.Error(t, err)
	require.Contains(t, err.Error(), "发放补签卡出错")

	var pending Checkin
	require.NoError(t, DB.Where("user_id = ? AND cleanup_pending = ?", user.Id, true).First(&pending).Error)
	assert.False(t, pending.CompensationPending, "无授信行不得误标 compensation_pending")
	assert.Zero(t, pending.CompensationAmount, "发放失败早于金额持久化，不得预写金额")
	assert.Equal(t, CheckinRecoveryPending, pending.RecoveryState, "durable anchor 必须存在")
	assertCheckinCompUserQuota(t, user.Id, 100000)
	assertCheckinCompReceipts(t, user.Id, 0)

	// 恢复：下次签到入口 reconcile 只清理不补偿，随后正常完成当日签到
	// （streak 7 → 日常奖励 + 里程碑 = 800）。
	dropCheckinMakeupGrantOverflowTrigger(t)
	dropCheckinDeleteTrigger(t)
	outcome, err := UserCheckin(user.Id)
	require.NoError(t, err)
	require.NotNil(t, outcome)
	assertCheckinCompUserQuota(t, user.Id, 100000+checkinCompTestTotalGrant)
	var cleanupCount int64
	require.NoError(t, DB.Model(&Checkin{}).
		Where("user_id = ? AND cleanup_pending = ?", user.Id, true).Count(&cleanupCount).Error)
	assert.Zero(t, cleanupCount, "恢复后 cleanup-pending 必须清除")
	assertCheckinCompReceipts(t, user.Id, 0)
}

// TestReconcilePreciseChildCleanupOwnership reconcile 的 child 清理只删本次
// 签到创建的里程碑/补签卡（created_at 与主记录一致），历史 child 一律保留。
func TestReconcilePreciseChildCleanupOwnership(t *testing.T) {
	user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+14, 100000)
	now := time.Now()
	ts := now.Unix()
	oldTS := now.AddDate(0, 0, -5).Unix()
	checkin := &Checkin{
		UserId:              user.Id,
		CheckinDate:         now.Format("2006-01-02"),
		QuotaAwarded:        500,
		CompensationPending: true,
		CreatedAt:           ts,
	}
	require.NoError(t, DB.Create(checkin).Error)
	// 本次 child（created_at 与主记录一致）。
	require.NoError(t, DB.Create(&CheckinMilestoneRewardRecord{
		UserId: user.Id, MilestoneDays: 7, PeriodStartDate: now.Format("2006-01-02"),
		PeriodEndDate: now.Format("2006-01-02"), ConsumedQuota: 7000, RewardRatio: 0.1,
		RewardQuota: checkinCompTestMilestone, CreatedAt: ts,
	}).Error)
	require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
		UserId: user.Id, Delta: 1, Reason: "streak_milestone_7",
		Date: now.Format("2006-01-02"), CreatedAt: ts,
	}).Error)
	// 历史 child（同 user/同 reason/同 created_at 第二精度不可行，用不同
	// period_end_date 与 date 区分）：(user_id, milestone_days, period_end_date)
	// 唯一索引要求 period_end_date 不同，保守策略下必须保留，不得被误删。
	require.NoError(t, DB.Create(&CheckinMilestoneRewardRecord{
		UserId: user.Id, MilestoneDays: 7, PeriodStartDate: now.AddDate(0, 0, -7).Format("2006-01-02"),
		PeriodEndDate: now.AddDate(0, 0, -5).Format("2006-01-02"), ConsumedQuota: 7000, RewardRatio: 0.1,
		RewardQuota: checkinCompTestMilestone, CreatedAt: oldTS,
	}).Error)
	require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
		UserId: user.Id, Delta: 2, Reason: "streak_milestone_7",
		Date: now.AddDate(0, 0, -5).Format("2006-01-02"), CreatedAt: oldTS,
	}).Error)

	err := reconcilePendingCheckinCompensation(user.Id)
	require.NoError(t, err)

	var checkins, milestones, makeupCards int64
	require.NoError(t, DB.Model(&Checkin{}).Where("user_id = ?", user.Id).Count(&checkins).Error)
	require.NoError(t, DB.Model(&CheckinMilestoneRewardRecord{}).Where("user_id = ?", user.Id).Count(&milestones).Error)
	require.NoError(t, DB.Model(&CheckinMakeupCardLedger{}).Where("user_id = ?", user.Id).Count(&makeupCards).Error)
	assert.Zero(t, checkins, "主记录清理完成")
	assert.EqualValues(t, 1, milestones, "历史里程碑必须保留")
	assert.EqualValues(t, 1, makeupCards, "历史补签卡必须保留")
	assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone)
}

// TestUserCheckinSQLiteCompensationPersistFailureNoCompensate 授信前金额/ownership
// 持久化失败（数据库不可写）：fail-closed 不执行授信（额度不变、无 receipt），
// 回滚主记录失败时保留 pending 行（RecoveryState=pending 是 durable anchor）；
// 恢复后 reconcile 只清理不补偿，随后可正常完成当日签到。
func TestUserCheckinSQLiteCompensationPersistFailureNoCompensate(t *testing.T) {
	user := setupCheckinCompensationTest(t, checkinCleanupTestUserBase+15, 100000)
	setCheckinCompensationConfig(t)
	armCheckinStateUpdateTrigger(t)
	armCheckinUpdateTrigger(t)
	armCheckinDeleteTrigger(t) // 回滚主记录删除也失败 → 保留 pending anchor
	seedStreakBase(t, user.Id)

	_, err := UserCheckin(user.Id)
	require.Error(t, err)

	// 未授信：额度不变、无任何 receipt；child 已在即时回滚中删除，主记录
	// 删除失败 → 保留（RecoveryState=pending 是 durable anchor）。
	assertCheckinCompUserQuota(t, user.Id, 100000)
	assertCheckinCompReceipts(t, user.Id, 0)
	var checkins, milestones, makeupCards int64
	require.NoError(t, DB.Model(&Checkin{}).Where("user_id = ?", user.Id).Count(&checkins).Error)
	require.NoError(t, DB.Model(&CheckinMilestoneRewardRecord{}).Where("user_id = ?", user.Id).Count(&milestones).Error)
	require.NoError(t, DB.Model(&CheckinMakeupCardLedger{}).Where("user_id = ?", user.Id).Count(&makeupCards).Error)
	assert.EqualValues(t, 7, checkins, "主记录必须保留作为 durable pending anchor")
	assert.Zero(t, milestones, "child 已按本次 ID 精确回滚")
	assert.Zero(t, makeupCards, "child 已按本次 ID 精确回滚")
	var pending Checkin
	require.NoError(t, DB.Where("user_id = ?", user.Id).Order("id DESC").First(&pending).Error)
	assert.Equal(t, CheckinRecoveryPending, pending.RecoveryState, "标记写失败也必须有 recovery 入口")

	// 恢复数据库：reconcile 依据无 credit receipt 只清理不补偿。
	dropCheckinDeleteTrigger(t)
	dropCheckinUpdateTrigger(t)
	dropCheckinStateUpdateTrigger(t)
	require.NoError(t, reconcilePendingCheckinCompensation(user.Id))
	assertCheckinCompUserQuota(t, user.Id, 100000)
	assertCheckinCompReceipts(t, user.Id, 0)
	require.NoError(t, DB.Model(&Checkin{}).Where("user_id = ?", user.Id).Count(&checkins).Error)
	require.NoError(t, DB.Model(&CheckinMilestoneRewardRecord{}).Where("user_id = ?", user.Id).Count(&milestones).Error)
	require.NoError(t, DB.Model(&CheckinMakeupCardLedger{}).Where("user_id = ?", user.Id).Count(&makeupCards).Error)
	assert.EqualValues(t, 6, checkins, "reconcile 已清理残留主记录，6 条 seed 保留")
	assert.Zero(t, milestones)
	assert.Zero(t, makeupCards)

	// 当日可重新签到（未授信未补偿），正常完成（6 天连续 + 里程碑 = 800）。
	outcome, err := UserCheckin(user.Id)
	require.NoError(t, err)
	require.NotNil(t, outcome)
	assertCheckinCompUserQuota(t, user.Id, 100000+checkinCompTestTotalGrant)
}
