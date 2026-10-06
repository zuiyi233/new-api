package model

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 本文件覆盖 SQLite 签到路径 saveCheckinState 失败后的补偿/回滚/durable 重试：
//   - 补偿走 ApplyWalletQuotaDeltaWithReceipt（余额条件 + RowsAffected 检查 +
//     receipt 幂等），补偿成功才清理签到/里程碑/补签卡记录；
//   - 补偿失败必须保留记录并落 compensation_pending 标记（fail-closed，
//     当日不可重签，防双重发放）；
//   - 下次签到入口先 reconcile pending（早于频率校验）。
//
// 故障注入：
//   - saveCheckinState 失败用 SQLite 触发器（glebarez/sqlite 支持 CREATE TRIGGER
//     + RAISE(ABORT)，已验证：UPDATE 失败、INSERT 不受影响、DROP 后恢复）；
//   - 补偿失败用 checkinCompensateQuota 函数变量 swap。
//
// 确定性：SoftPityProbabilities=[1]（必中）→ quotaAwarded=RewardMaxQuota=100；
// 里程碑奖励 = 7 天 × 1000 消费 × 0.1 = 700 → totalGranted=800。

const checkinStateFailTriggerName = "trg_fail_checkin_state"

const (
	checkinCompTestUserBase    = 7501
	checkinCompTestDailyQuota  = 1000
	checkinCompTestDailyReward = 100
	checkinCompTestMilestone   = 700
	checkinCompTestTotalGrant  = checkinCompTestDailyReward + checkinCompTestMilestone
)

func setupCheckinCompensationTest(t *testing.T, userId, quota int) *User {
	t.Helper()
	truncateTables(t)
	require.NoError(t, DB.AutoMigrate(&WalletQuotaAdjustmentReceipt{}))
	require.NoError(t, DB.Exec("DELETE FROM wallet_quota_adjustment_receipts").Error)
	user := &User{
		Id:       userId,
		Username: fmt.Sprintf("checkin-comp-%d", userId),
		Password: "Passw0rd!",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		AffCode:  fmt.Sprintf("checkin_comp_%d", userId),
		Quota:    quota,
	}
	require.NoError(t, DB.Create(user).Error)
	return user
}

// setCheckinCompensationConfig 写入确定性签到配置并注册还原。
func setCheckinCompensationConfig(t *testing.T) {
	t.Helper()
	original := *operation_setting.GetCheckinSetting()
	t.Cleanup(func() {
		*operation_setting.GetCheckinSetting() = original
	})
	cfg := operation_setting.GetCheckinSetting()
	cfg.Enabled = true
	cfg.Tiers = []operation_setting.CheckinTierConfig{
		{
			Tier:            operation_setting.CheckinTierBasic,
			TierName:        "基础签到",
			Enabled:         true,
			MinConsumeQuota: checkinCompTestDailyQuota,
			MaxConsumeQuota: 0,
			RewardMode:      operation_setting.CheckinRewardModeFixedQuota,
			RewardMinQuota:  checkinCompTestDailyReward,
			RewardMaxQuota:  checkinCompTestDailyReward,
			RewardBands: []operation_setting.CheckinRewardBand{
				{MinQuota: checkinCompTestDailyReward, MaxQuota: checkinCompTestDailyReward, Weight: 1},
			},
		},
	}
	cfg.MinIntervalHours = 24
	cfg.WeeklyRewardCapQuota = 0
	cfg.DailyRewardBudgetRatio = 0
	cfg.SoftPityProbabilities = []float64{1}
	cfg.MilestoneRewards = []operation_setting.CheckinMilestoneReward{
		{Days: 7, RewardRatio: 0.1, RewardCapQuota: 1000},
	}
	cfg.MakeupEnabled = true
	cfg.MakeupGrantRules = []operation_setting.CheckinMakeupGrantRule{
		{Days: 7, Count: 1},
	}
	cfg.MakeupMaxBackfillDays = 30
}

func armCheckinStateUpdateTrigger(t *testing.T) {
	t.Helper()
	require.NoError(t, DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", checkinStateFailTriggerName)).Error)
	require.NoError(t, DB.Exec(fmt.Sprintf(
		"CREATE TRIGGER %s BEFORE UPDATE ON checkin_states BEGIN SELECT RAISE(ABORT, 'injected'); END;",
		checkinStateFailTriggerName,
	)).Error)
	t.Cleanup(func() {
		DB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s", checkinStateFailTriggerName))
	})
}

// failCheckinCompensation 注入补偿函数失败并注册还原。
func failCheckinCompensation(t *testing.T) {
	t.Helper()
	original := checkinCompensateQuota
	checkinCompensateQuota = func(db *gorm.DB, checkinId, userId, amount int) error {
		return errors.New("injected compensation failure")
	}
	t.Cleanup(func() {
		checkinCompensateQuota = original
	})
}

func assertCheckinCompUserQuota(t *testing.T, userId, want int) {
	t.Helper()
	var user User
	require.NoError(t, DB.First(&user, userId).Error)
	assert.Equal(t, want, user.Quota)
}

func countCheckinCompRows(t *testing.T, userId int) (checkins, milestones, makeupCards int64) {
	t.Helper()
	require.NoError(t, DB.Model(&Checkin{}).Where("user_id = ?", userId).Count(&checkins).Error)
	require.NoError(t, DB.Model(&CheckinMilestoneRewardRecord{}).Where("user_id = ?", userId).Count(&milestones).Error)
	require.NoError(t, DB.Model(&CheckinMakeupCardLedger{}).Where("user_id = ?", userId).Count(&makeupCards).Error)
	return checkins, milestones, makeupCards
}

// assertCheckinCompReceipts 统计用户的补偿 receipt 数量（request_id 前缀
// checkin-compensate:）。授信路径会新增 checkin-credit: 的 credit receipt
// （非补偿语义），不计入补偿断言。
func assertCheckinCompReceipts(t *testing.T, userId int, wantCount int64) {
	t.Helper()
	var count int64
	require.NoError(t, DB.Model(&WalletQuotaAdjustmentReceipt{}).
		Where("user_id = ? AND request_id LIKE 'checkin-compensate:%'", userId).Count(&count).Error)
	assert.EqualValues(t, wantCount, count)
}

// seedStreakBase 6 天连续签到（止于昨天）+ 状态 + 7 天消费日志：供
// prepareCheckinOutcome 计算 7 天里程碑（奖励 700）与今日消费（1000）。
func seedStreakBase(t *testing.T, userId int) {
	t.Helper()
	now := time.Now()
	insertConsecutiveCheckinsEndingAt(t, userId, 6, now.AddDate(0, 0, -1))
	insertCheckinStateAt(t, userId, 6, now.AddDate(0, 0, -1), 0, false)
	for i := 0; i < 7; i++ {
		logTime := getDateOnly(now).AddDate(0, 0, -(6 - i)).Add(2 * time.Hour)
		insertConsumeLogAt(t, userId, checkinCompTestDailyQuota, logTime)
	}
}

// seedPendingCheckinWithSideEffects 手工 seed 一条 compensation_pending 签到 +
// 对应里程碑行 + 里程碑补签卡行（created_at 与签到行一致）。
func seedPendingCheckinWithSideEffects(t *testing.T, userId int) *Checkin {
	t.Helper()
	now := time.Now()
	today := now.Format("2006-01-02")
	ts := now.Unix()
	checkin := &Checkin{
		UserId:              userId,
		CheckinDate:         today,
		QuotaAwarded:        500,
		CheckinTier:         "basic",
		CreatedAt:           ts,
		CompensationPending: true,
	}
	require.NoError(t, DB.Create(checkin).Error)
	require.NoError(t, DB.Create(&CheckinMilestoneRewardRecord{
		UserId:          userId,
		MilestoneDays:   7,
		PeriodStartDate: today,
		PeriodEndDate:   today,
		ConsumedQuota:   7000,
		RewardRatio:     0.1,
		RewardQuota:     checkinCompTestMilestone,
		CreatedAt:       ts,
	}).Error)
	require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
		UserId:    userId,
		Delta:     1,
		Reason:    "streak_milestone_7",
		Date:      today,
		CreatedAt: ts,
	}).Error)
	return checkin
}

// TestUserCheckinSQLiteFinalizeFailureStateSaveKeepsCreditedPending
// finalization 的 state 保存失败（触发器注入 BEFORE UPDATE ON checkin_states）
// 时，state 保存与 recovery 收口必须在同一事务内整体回滚：
//   - 返回错误；额度已授信（credit receipt applied）但保持未补偿；
//   - 主记录保持 pending；CheckinState 没有推进到今天；
//   - 恢复后 reconcile 恰好补偿一次、三类记录清理、额度回到初始值、
//     CheckinState 仍保持失败前的状态（不是"今天已签到"）。
func TestUserCheckinSQLiteFinalizeFailureStateSaveKeepsCreditedPending(t *testing.T) {
	user := setupCheckinCompensationTest(t, checkinCompTestUserBase+0, 100000)
	setCheckinCompensationConfig(t)
	armCheckinStateUpdateTrigger(t)
	seedStreakBase(t, user.Id)
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")

	_, err := UserCheckin(user.Id)
	require.Error(t, err)
	require.Contains(t, err.Error(), "更新签到状态出错")

	// 已授信未收口：额度包含本次 credit，主记录 pending，CheckinState 未推进。
	assertCheckinCompUserQuota(t, user.Id, 100000+checkinCompTestTotalGrant)
	checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
	assert.EqualValues(t, 7, checkins, "6 条 seed + 1 条 pending 主记录必须保留")
	assert.EqualValues(t, 1, milestones)
	assert.EqualValues(t, 1, makeupCards)
	assertCheckinCompReceipts(t, user.Id, 0)
	var checkin Checkin
	require.NoError(t, DB.Where("user_id = ?", user.Id).Order("id DESC").First(&checkin).Error)
	assert.Equal(t, CheckinRecoveryPending, checkin.RecoveryState, "finalize 失败必须保持 pending")
	assert.Equal(t, checkinCompTestTotalGrant, checkin.CompensationAmount)
	var state CheckinState
	require.NoError(t, DB.Where("user_id = ?", user.Id).First(&state).Error)
	assert.Equal(t, yesterday, state.LastCheckinDate, "CheckinState 不得推进到今天")
	assert.Equal(t, 6, state.CurrentStreakDays)

	// 恢复数据库：reconcile 依据 credit receipt 只补偿一次并清理。
	dropCheckinStateUpdateTrigger(t)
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

// TestReconcilePendingCheckinCompensationCompletesAndCleansUp
// 手工 seed pending：重试补偿成功后 quota 扣减、三类记录清理、pending 消失。
func TestReconcilePendingCheckinCompensationCompletesAndCleansUp(t *testing.T) {
	user := setupCheckinCompensationTest(t, checkinCompTestUserBase+2, 100000)
	checkin := seedPendingCheckinWithSideEffects(t, user.Id)

	err := reconcilePendingCheckinCompensation(user.Id)
	require.NoError(t, err)

	assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone)
	checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
	assert.Zero(t, checkins, "补偿成功后签到记录必须清理")
	assert.Zero(t, milestones, "补偿成功后里程碑记录必须清理")
	assert.Zero(t, makeupCards, "补偿成功后补签卡必须清理")

	var receipts []WalletQuotaAdjustmentReceipt
	require.NoError(t, DB.Where("user_id = ?", user.Id).Find(&receipts).Error)
	require.Len(t, receipts, 1)
	assert.Equal(t, fmt.Sprintf("checkin-compensate:%d", checkin.Id), receipts[0].RequestID)
	assert.Equal(t, "applied", receipts[0].Status)
	assert.Equal(t, -500-checkinCompTestMilestone, receipts[0].Delta)
}

// TestReconcilePendingCheckinCompensationRetryFailureKeepsState
// 重试补偿失败：记录保留、pending 标记保持、quota 不变、无 receipt。
func TestReconcilePendingCheckinCompensationRetryFailureKeepsState(t *testing.T) {
	user := setupCheckinCompensationTest(t, checkinCompTestUserBase+3, 100000)
	seedPendingCheckinWithSideEffects(t, user.Id)
	failCheckinCompensation(t)

	err := reconcilePendingCheckinCompensation(user.Id)
	require.Error(t, err)

	var checkin Checkin
	require.NoError(t, DB.Where("user_id = ?", user.Id).First(&checkin).Error)
	assert.True(t, checkin.CompensationPending, "重试失败必须保持 pending 标记")
	checkins, milestones, makeupCards := countCheckinCompRows(t, user.Id)
	assert.EqualValues(t, 1, checkins)
	assert.EqualValues(t, 1, milestones)
	assert.EqualValues(t, 1, makeupCards)
	assertCheckinCompUserQuota(t, user.Id, 100000)
	assertCheckinCompReceipts(t, user.Id, 0)
}

// TestCheckinCompensateQuotaBalanceGuardNoNegative
// 默认补偿函数余额守卫：quota 不足必须 errors.Is(ErrUserQuotaInsufficient)、
// quota 不变、receipt 无残留（事务回滚）。
func TestCheckinCompensateQuotaBalanceGuardNoNegative(t *testing.T) {
	user := setupCheckinCompensationTest(t, checkinCompTestUserBase+4, 100)

	err := checkinCompensateQuota(DB, 999001, user.Id, 150)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrUserQuotaInsufficient), "余额不足必须 errors.Is 哨兵，got: %v", err)
	assertCheckinCompUserQuota(t, user.Id, 100)
	assertCheckinCompReceipts(t, user.Id, 0)
}

// TestUserCheckinSQLitePendingRecoveryAllowsSameDayRecheckin
// 当日 pending 签到在下次签到入口被 reconcile（早于频率校验）：pending 清理后
// 可正常完成当日签到，quota = 原额度 - 补偿 + 新奖励。
func TestUserCheckinSQLitePendingRecoveryAllowsSameDayRecheckin(t *testing.T) {
	user := setupCheckinCompensationTest(t, checkinCompTestUserBase+5, 100000)
	setCheckinCompensationConfig(t)
	seedPendingCheckinWithSideEffects(t, user.Id)
	insertConsumeLogAt(t, user.Id, checkinCompTestDailyQuota, time.Now())

	outcome, err := UserCheckin(user.Id)
	require.NoError(t, err)
	require.NotNil(t, outcome)

	assertCheckinCompUserQuota(t, user.Id, 100000-500-checkinCompTestMilestone+checkinCompTestDailyReward)
	var pendingCount int64
	require.NoError(t, DB.Model(&Checkin{}).
		Where("user_id = ? AND compensation_pending = ?", user.Id, true).Count(&pendingCount).Error)
	assert.Zero(t, pendingCount, "重试成功后 pending 标记必须清除")
	// SQLite INTEGER PRIMARY KEY 复用被删 rowid：新签到行可能复用 pending 的 id，
	// 因此按 user 精确取唯一剩余行断言，而不是按 id <> pending.Id 排除。
	var checkins int64
	require.NoError(t, DB.Model(&Checkin{}).Where("user_id = ?", user.Id).Count(&checkins).Error)
	assert.EqualValues(t, 1, checkins, "pending 行清理后仅剩新签到记录")
	var newCheckin Checkin
	require.NoError(t, DB.Where("user_id = ?", user.Id).First(&newCheckin).Error)
	assert.False(t, newCheckin.CompensationPending)
	assert.Equal(t, checkinCompTestDailyReward, newCheckin.QuotaAwarded)
	assert.Equal(t, time.Now().Format("2006-01-02"), newCheckin.CheckinDate)
}
