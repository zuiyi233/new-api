package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

func insertConsecutiveCheckinsEndingAt(t *testing.T, userId int, count int, endDate time.Time) {
	t.Helper()
	base := getDateOnly(endDate).AddDate(0, 0, -(count - 1))
	for i := 0; i < count; i++ {
		checkinTime := base.AddDate(0, 0, i)
		record := Checkin{
			UserId:       userId,
			CheckinDate:  checkinTime.Format("2006-01-02"),
			QuotaAwarded: 1,
			CheckinTier:  "basic",
			CreatedAt:    checkinTime.Unix(),
		}
		require.NoError(t, DB.Create(&record).Error)
	}
}

func insertConsumeLogAt(t *testing.T, userId int, quota int, ts time.Time) {
	t.Helper()
	require.NoError(t, LOG_DB.Create(&Log{
		UserId:    userId,
		Type:      LogTypeConsume,
		Quota:     quota,
		CreatedAt: ts.Unix(),
	}).Error)
}

func insertRefundLogAt(t *testing.T, userId int, quota int, ts time.Time) {
	t.Helper()
	require.NoError(t, LOG_DB.Create(&Log{
		UserId:    userId,
		Type:      LogTypeRefund,
		Quota:     quota,
		CreatedAt: ts.Unix(),
	}).Error)
}

func insertCheckinRecordAt(t *testing.T, userId int, quotaAwarded int, tier string, ts time.Time) {
	t.Helper()
	require.NoError(t, DB.Create(&Checkin{
		UserId:       userId,
		CheckinDate:  getDateOnly(ts).Format("2006-01-02"),
		QuotaAwarded: quotaAwarded,
		CheckinTier:  tier,
		CreatedAt:    ts.Unix(),
	}).Error)
}

func insertCheckinStateAt(t *testing.T, userId int, streakDays int, lastCheckinDate time.Time, pityMissCount int, wheelUnlocked bool) {
	t.Helper()
	nowTs := lastCheckinDate.Unix()
	require.NoError(t, DB.Create(&CheckinState{
		UserId:            userId,
		LastCheckinDate:   getDateOnly(lastCheckinDate).Format("2006-01-02"),
		CurrentStreakDays: streakDays,
		MaxStreakDays:     streakDays,
		PityMissCount:     pityMissCount,
		WheelUnlocked:     wheelUnlocked,
		CreatedAt:         nowTs,
		UpdatedAt:         nowTs,
	}).Error)
}

func TestResolveEffectiveCurrentStreak(t *testing.T) {
	now := time.Date(2026, 5, 18, 12, 0, 0, 0, time.Local)
	require.Equal(t, 5, resolveEffectiveCurrentStreak("2026-05-18", 5, now))
	require.Equal(t, 5, resolveEffectiveCurrentStreak("2026-05-17", 5, now))
	require.Equal(t, 0, resolveEffectiveCurrentStreak("2026-05-16", 5, now))
	require.Equal(t, 0, resolveEffectiveCurrentStreak("", 5, now))
}

func TestDeriveCheckinStateFromHistoryUnlocksWheelAtThirtyDayStreak(t *testing.T) {
	truncateTables(t)

	user := &User{
		Id:       21001,
		Username: "checkin_state_user",
		Password: "Passw0rd!",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		AffCode:  "checkin_state_user_aff",
	}
	require.NoError(t, DB.Create(user).Error)

	now := time.Now()
	insertConsecutiveCheckinsEndingAt(t, user.Id, 30, now.AddDate(0, 0, -1))

	state, err := deriveCheckinStateFromHistory(DB, user.Id, now)
	require.NoError(t, err)
	require.Equal(t, 30, state.CurrentStreakDays)
	require.Equal(t, 30, state.MaxStreakDays)
	require.True(t, state.WheelUnlocked)
}

func TestGetUserCheckinProgressReturnsNextMilestoneEstimate(t *testing.T) {
	truncateTables(t)

	user := &User{
		Id:       21002,
		Username: "checkin_progress_user",
		Password: "Passw0rd!",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		AffCode:  "checkin_progress_user_aff",
	}
	require.NoError(t, DB.Create(user).Error)

	now := time.Now()
	insertConsecutiveCheckinsEndingAt(t, user.Id, 6, now.AddDate(0, 0, -1))
	for i := 0; i < 6; i++ {
		logTime := getDateOnly(now).AddDate(0, 0, -(6 - i)).Add(2 * time.Hour)
		insertConsumeLogAt(t, user.Id, 1000, logTime)
	}

	progress, err := GetUserCheckinProgress(user.Id)
	require.NoError(t, err)
	require.Equal(t, 6, progress.CurrentStreakDays)
	require.Equal(t, 7, progress.NextMilestoneDays)
	require.Equal(t, 6000, progress.NextMilestoneConsumedQuota)
	require.Positive(t, progress.NextMilestoneEstimatedReward)
}

func TestPrepareCheckinOutcomeKeepsMilestoneRewardSeparateFromWeeklyCap(t *testing.T) {
	truncateTables(t)

	user := &User{
		Id:       21003,
		Username: "checkin_weekly_cap_user",
		Password: "Passw0rd!",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		AffCode:  "checkin_weekly_cap_user_aff",
		Quota:    0,
	}
	require.NoError(t, DB.Create(user).Error)

	now := time.Date(2026, 5, 24, 12, 0, 0, 0, time.Local)
	start := getDateOnly(now).AddDate(0, 0, -6)
	weeklyAwards := []int{100, 100, 100, 100, 200, 200}
	for i := 0; i < 6; i++ {
		day := start.AddDate(0, 0, i)
		insertCheckinRecordAt(t, user.Id, weeklyAwards[i], operation_setting.CheckinTierMedium, day.Add(10*time.Hour))
	}
	for i := 0; i < 7; i++ {
		day := start.AddDate(0, 0, i)
		insertConsumeLogAt(t, user.Id, 1000, day.Add(2*time.Hour))
	}
	insertCheckinStateAt(t, user.Id, 6, now.AddDate(0, 0, -1), 0, false)

	setting := newTestCheckinSetting()
	setting.EntryMinConsumeQuota = int(10000 * common.QuotaPerUnit)
	setting.EntryMaxConsumeQuota = 0
	setting.AdvancedEnabled = false
	setting.BasicMinConsumeQuota = 1000
	setting.BasicMaxConsumeQuota = 0
	setting.MinQuota = 100
	setting.MaxQuota = 500
	setting.BasicRewardBands = []operation_setting.CheckinRewardBand{
		{MinQuota: 100, MaxQuota: 500, Weight: 1},
	}
	setting.WeeklyRewardCapQuota = 1000
	setting.SoftPityProbabilities = []float64{1}
	setting.MilestoneRewards = []operation_setting.CheckinMilestoneReward{
		{Days: 7, RewardRatio: 0.1, RewardCapQuota: 300},
	}

	outcome, _, totalGranted, err := prepareCheckinOutcome(DB, user.Id, setting, now, false)
	require.NoError(t, err)
	require.NotNil(t, outcome)
	require.NotNil(t, outcome.MilestoneReward)
	require.Equal(t, 7, outcome.CurrentStreakDays)
	require.Equal(t, 200, outcome.Checkin.QuotaAwarded)
	require.Equal(t, 7000, outcome.MilestoneReward.ConsumedQuota)
	require.Equal(t, 300, outcome.MilestoneReward.RewardQuota)
	require.Equal(t, 500, totalGranted)
}

func TestPrepareCheckinOutcomeAppliesDailyRewardBudget(t *testing.T) {
	truncateTables(t)

	user := &User{
		Id:       21005,
		Username: "checkin_daily_budget_user",
		Password: "Passw0rd!",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		AffCode:  "checkin_daily_budget_user_aff",
		Quota:    0,
	}
	require.NoError(t, DB.Create(user).Error)

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.Local)
	insertConsumeLogAt(t, user.Id, 1000, now.Add(-2*time.Hour))
	insertConsumeLogAt(t, 99901, 9000, now.Add(-1*time.Hour))
	insertCheckinRecordAt(t, 99902, 1500, operation_setting.CheckinTierMedium, now.Add(-30*time.Minute))

	setting := newTestCheckinSetting()
	setting.EntryMinConsumeQuota = int(10000 * common.QuotaPerUnit)
	setting.EntryMaxConsumeQuota = 0
	setting.AdvancedEnabled = false
	setting.BasicMinConsumeQuota = 1000
	setting.BasicMaxConsumeQuota = 0
	setting.MinQuota = 100
	setting.MaxQuota = 1000
	setting.BasicRewardBands = []operation_setting.CheckinRewardBand{
		{MinQuota: 100, MaxQuota: 1000, Weight: 1},
	}
	setting.WeeklyRewardCapQuota = 0
	setting.DailyRewardBudgetRatio = 0.2
	setting.SoftPityProbabilities = []float64{1}
	setting.MilestoneRewards = []operation_setting.CheckinMilestoneReward{
		{Days: 30, RewardRatio: 0.1, RewardCapQuota: 1000},
	}

	outcome, _, totalGranted, err := prepareCheckinOutcome(DB, user.Id, setting, now, false)
	require.NoError(t, err)
	require.NotNil(t, outcome)
	require.Equal(t, 500, outcome.Checkin.QuotaAwarded)
	require.Equal(t, 500, totalGranted)
}

func TestPrepareCheckinOutcomeAppliesDailyRewardBudgetToConsumeRateTier(t *testing.T) {
	truncateTables(t)

	user := &User{
		Id:       21007,
		Username: "checkin_daily_budget_rate_user",
		Password: "Passw0rd!",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		AffCode:  "checkin_daily_budget_rate_user_aff",
		Quota:    0,
	}
	require.NoError(t, DB.Create(user).Error)

	now := time.Date(2026, 6, 3, 12, 0, 0, 0, time.Local)
	insertConsumeLogAt(t, user.Id, 1000, now.Add(-2*time.Hour))
	insertConsumeLogAt(t, 99905, 9000, now.Add(-1*time.Hour))
	insertCheckinRecordAt(t, 99906, 1500, operation_setting.CheckinTierBasic, now.Add(-30*time.Minute))

	setting := newTestCheckinSetting()
	setting.Tiers = []operation_setting.CheckinTierConfig{
		{
			Tier:            operation_setting.CheckinTierBasic,
			TierName:        "基础签到",
			Enabled:         true,
			MinConsumeQuota: 1000,
			MaxConsumeQuota: 0,
			RewardMode:      operation_setting.CheckinRewardModeConsumeRate,
			RewardMinQuota:  100,
			RewardMaxQuota:  1000,
			RewardMinRatio:  1,
			RewardMaxRatio:  1,
			RewardCapQuota:  1000,
		},
	}
	setting.WeeklyRewardCapQuota = 0
	setting.DailyRewardBudgetRatio = 0.2
	setting.SoftPityProbabilities = []float64{1}
	setting.MilestoneRewards = nil

	outcome, _, totalGranted, err := prepareCheckinOutcome(DB, user.Id, setting, now, false)
	require.NoError(t, err)
	require.NotNil(t, outcome)
	require.Equal(t, 500, outcome.Checkin.QuotaAwarded)
	require.Equal(t, 500, totalGranted)
}

func TestPrepareCheckinOutcomeBlocksWhenDailyRewardBudgetExhausted(t *testing.T) {
	truncateTables(t)

	user := &User{
		Id:       21006,
		Username: "checkin_daily_budget_block_user",
		Password: "Passw0rd!",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		AffCode:  "checkin_daily_budget_block_user_aff",
		Quota:    0,
	}
	require.NoError(t, DB.Create(user).Error)

	now := time.Date(2026, 6, 2, 12, 0, 0, 0, time.Local)
	insertConsumeLogAt(t, user.Id, 1000, now.Add(-2*time.Hour))
	insertConsumeLogAt(t, 99903, 9000, now.Add(-1*time.Hour))
	insertCheckinRecordAt(t, 99904, 2000, operation_setting.CheckinTierMedium, now.Add(-30*time.Minute))

	setting := newTestCheckinSetting()
	setting.EntryMinConsumeQuota = int(10000 * common.QuotaPerUnit)
	setting.EntryMaxConsumeQuota = 0
	setting.AdvancedEnabled = false
	setting.BasicMinConsumeQuota = 1000
	setting.BasicMaxConsumeQuota = 0
	setting.MinQuota = 100
	setting.MaxQuota = 1000
	setting.BasicRewardBands = []operation_setting.CheckinRewardBand{
		{MinQuota: 100, MaxQuota: 1000, Weight: 1},
	}
	setting.WeeklyRewardCapQuota = 0
	setting.DailyRewardBudgetRatio = 0.2
	setting.SoftPityProbabilities = []float64{1}

	_, _, _, err := prepareCheckinOutcome(DB, user.Id, setting, now, false)
	require.Error(t, err)
	require.Contains(t, err.Error(), "今日全站签到奖励预算已达上限")
}

func TestPrepareCheckinOutcomeUsesNetConsumedQuotaForMilestoneReward(t *testing.T) {
	truncateTables(t)

	user := &User{
		Id:       21004,
		Username: "checkin_refund_net_user",
		Password: "Passw0rd!",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		AffCode:  "checkin_refund_net_user_aff",
		Quota:    0,
	}
	require.NoError(t, DB.Create(user).Error)

	now := time.Date(2026, 5, 31, 12, 0, 0, 0, time.Local)
	start := getDateOnly(now).AddDate(0, 0, -6)
	for i := 0; i < 6; i++ {
		day := start.AddDate(0, 0, i)
		insertCheckinRecordAt(t, user.Id, 100, operation_setting.CheckinTierMedium, day.Add(10*time.Hour))
	}
	for i := 0; i < 7; i++ {
		day := start.AddDate(0, 0, i)
		insertConsumeLogAt(t, user.Id, 1000, day.Add(2*time.Hour))
	}
	insertRefundLogAt(t, user.Id, 250, start.AddDate(0, 0, 2).Add(6*time.Hour))
	insertRefundLogAt(t, user.Id, 999, start.AddDate(0, 0, -1).Add(6*time.Hour))
	insertCheckinStateAt(t, user.Id, 6, now.AddDate(0, 0, -1), 0, false)

	setting := newTestCheckinSetting()
	setting.EntryMinConsumeQuota = int(10000 * common.QuotaPerUnit)
	setting.EntryMaxConsumeQuota = 0
	setting.AdvancedEnabled = false
	setting.BasicMinConsumeQuota = 1000
	setting.BasicMaxConsumeQuota = 0
	setting.MinQuota = 100
	setting.MaxQuota = 100
	setting.BasicRewardBands = []operation_setting.CheckinRewardBand{
		{MinQuota: 100, MaxQuota: 100, Weight: 1},
	}
	setting.WeeklyRewardCapQuota = 0
	setting.SoftPityProbabilities = []float64{1}
	setting.MilestoneRewards = []operation_setting.CheckinMilestoneReward{
		{Days: 7, RewardRatio: 0.1, RewardCapQuota: 1000},
	}

	outcome, _, totalGranted, err := prepareCheckinOutcome(DB, user.Id, setting, now, false)
	require.NoError(t, err)
	require.NotNil(t, outcome)
	require.NotNil(t, outcome.MilestoneReward)
	require.Equal(t, 6750, outcome.MilestoneReward.ConsumedQuota)
	require.Equal(t, 675, outcome.MilestoneReward.RewardQuota)
	require.Equal(t, 775, totalGranted)
}
