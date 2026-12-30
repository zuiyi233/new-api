package checkin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/lottery"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func fixedCheckinNow() time.Time { return time.Date(2026, 6, 15, 12, 0, 0, 0, time.Local) }

func setupCheckinTest(t *testing.T) *gorm.DB {
	t.Helper()
	return setupCheckinTestDB(t, filepath.Join(t.TempDir(), "checkin.db"), 1)
}

func setupConcurrentCheckinTest(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "checkin-concurrent.db") + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	return setupCheckinTestDB(t, dsn, 8)
}

func setupCheckinTestDB(t *testing.T, dsn string, maxOpenConns int) *gorm.DB {
	t.Helper()
	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevMainType, prevLogType := common.MainDatabaseType(), common.LogDatabaseType()
	prevUpstream, prevHook, prevNow := *operation_setting.GetCheckinSetting(), model.LocalCheckinHook, checkinNow
	prevRedis, prevLogConsume, prevSetting := common.RedisEnabled, common.LogConsumeEnabled, GetCheckinSetting()
	prevErrorWriter, prevMode := gin.DefaultErrorWriter, gin.Mode()
	gin.SetMode(gin.TestMode)
	gin.DefaultErrorWriter = io.Discard
	common.RedisEnabled, common.LogConsumeEnabled = false, true
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(maxOpenConns)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Checkin{}, &model.Log{}, &model.Option{},
		&model.SystemTask{}, &model.SystemTaskLock{}, &CheckinState{}, &CheckinMilestoneRewardRecord{},
		&CheckinMakeupCardLedger{}, &CheckinExt{}, &CheckinDailyBudget{}))
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	RegisterConfig()
	checkinNow = fixedCheckinNow
	t.Cleanup(func() {
		model.DB, model.LOG_DB = prevDB, prevLogDB
		common.SetDatabaseTypes(prevMainType, prevLogType)
		*operation_setting.GetCheckinSetting() = prevUpstream
		model.LocalCheckinHook, checkinNow = prevHook, prevNow
		common.RedisEnabled, common.LogConsumeEnabled = prevRedis, prevLogConsume
		checkinSettingMu.Lock()
		checkinSetting = *prevSetting
		checkinSettingMu.Unlock()
		gin.DefaultErrorWriter = prevErrorWriter
		gin.SetMode(prevMode)
		_ = sqlDB.Close()
	})
	return db
}

func setCheckinTestSetting(t *testing.T, cfg CheckinSetting) {
	t.Helper()
	checkinSettingMu.Lock()
	checkinSetting = cfg
	checkinSettingMu.Unlock()
}

func createCheckinTestUser(t *testing.T, db *gorm.DB, name string, quota int) model.User {
	t.Helper()
	user := model.User{Username: name, Password: "password123", AffCode: name, Group: "default", Quota: quota, Status: common.UserStatusEnabled, Role: common.RoleCommonUser}
	require.NoError(t, db.Create(&user).Error)
	return user
}

func insertCheckinTestLog(t *testing.T, db *gorm.DB, userId, quota, logType int, at time.Time) {
	t.Helper()
	require.NoError(t, db.Create(&model.Log{UserId: userId, Type: logType, Quota: quota, CreatedAt: at.Unix()}).Error)
}

func insertCheckinTestRecord(t *testing.T, db *gorm.DB, userId int, date string, quota int, createdAt int64) model.Checkin {
	t.Helper()
	checkin := model.Checkin{UserId: userId, CheckinDate: date, QuotaAwarded: quota, CreatedAt: createdAt}
	require.NoError(t, db.Create(&checkin).Error)
	return checkin
}

func setCheckinOptions(t *testing.T, db *gorm.DB, values map[string]string) {
	t.Helper()
	for key, value := range values {
		require.NoError(t, db.Save(&model.Option{Key: key, Value: value}).Error)
	}
	require.NoError(t, RefreshCheckinSettingForTest())
}

func testUserQuota(t *testing.T, db *gorm.DB, userId int) int {
	t.Helper()
	var user model.User
	require.NoError(t, db.Select("id", "quota").First(&user, userId).Error)
	return user.Quota
}

func countCheckinTestRows(t *testing.T, db *gorm.DB, userId int) (checkins, exts, milestones, makeup int64) {
	t.Helper()
	require.NoError(t, db.Model(&model.Checkin{}).Where("user_id = ?", userId).Count(&checkins).Error)
	require.NoError(t, db.Model(&CheckinExt{}).Where("user_id = ?", userId).Count(&exts).Error)
	require.NoError(t, db.Model(&CheckinMilestoneRewardRecord{}).Where("user_id = ?", userId).Count(&milestones).Error)
	require.NoError(t, db.Model(&CheckinMakeupCardLedger{}).Where("user_id = ?", userId).Count(&makeup).Error)
	return
}

func simpleCheckinTestSetting() CheckinSetting {
	return CheckinSetting{Enabled: true, MinIntervalHours: 24, RewardRule: CheckinRewardRuleHighestEligible,
		Tiers: []CheckinTierConfig{{Tier: CheckinTierBasic, TierName: "基础签到", Enabled: true, MinConsumeQuota: 1000,
			RewardMode: CheckinRewardModeFixedQuota, RewardMinQuota: 100, RewardMaxQuota: 100,
			RewardBands: []CheckinRewardBand{{MinQuota: 100, MaxQuota: 100, Weight: 1}}}},
		SoftPityProbabilities: []float64{1}, MilestoneRewards: []CheckinMilestoneReward{{Days: 999}},
		MakeupEnabled: true, MakeupGrantRules: []CheckinMakeupGrantRule{{Days: 999, Count: 1}}, MakeupMaxBackfillDays: 30}
}

func TestCheckinSettingDefaultsNormalizeAndValidate(t *testing.T) {
	setupCheckinTest(t)
	defaults := GetNormalizedCheckinSetting()
	assert.False(t, defaults.Enabled)
	assert.Len(t, defaults.Tiers, 4)
	assert.Equal(t, quotaUnits(3), defaults.WeeklyRewardCapQuota)
	assert.Equal(t, 24, defaults.MinIntervalHours)
	assert.True(t, defaults.MakeupEnabled)
	assert.Equal(t, []CheckinMakeupGrantRule{{Days: 20, Count: 1}, {Days: 30, Count: 2}}, defaults.MakeupGrantRules)
	assert.Len(t, defaults.SoftPityProbabilities, 10)
	assert.Equal(t, 1.0, defaults.SoftPityProbabilities[9])
	assert.Len(t, defaults.MilestoneRewards, 4)
	cfg := CheckinSetting{
		EntryMinBalanceQuota: 100, EntryMaxBalanceQuota: 50, EntryMinQuota: 300, EntryMaxQuota: 100,
		BasicMinBalanceQuota: 10, BasicMaxBalanceQuota: 20, MinQuota: -5, MaxQuota: -1,
		AdvancedMinBalanceQuota: 5, AdvancedMaxBalanceQuota: 1, AdvancedMinQuota: 200, AdvancedMaxQuota: 100,
		DailyRewardBudgetRatio: math.NaN(), RewardRule: "bad-rule", SoftPityProbabilities: []float64{math.NaN(), 2, -1, 0.5},
		MilestoneRewards: []CheckinMilestoneReward{{Days: 14, RewardRatio: 0.5, RewardCapQuota: -1},
			{Days: 7, RewardRatio: 0.1, RewardCapQuota: 10}, {Days: 7, RewardRatio: 0.9, RewardCapQuota: 99},
			{Days: 0, RewardRatio: 0.2}, {Days: 21, RewardRatio: math.NaN()}},
		MakeupGrantRules: []CheckinMakeupGrantRule{{Days: 30, Count: 2}, {Days: 10, Count: 1}, {Days: 10, Count: 3}, {Days: 0, Count: 1}},
		Tiers: []CheckinTierConfig{
			{Tier: CheckinTierMedium, TierName: "中级签到", Enabled: true, MinConsumeQuota: 20, RewardMode: "bad", RewardMinQuota: 10, RewardMaxQuota: 5, RewardBands: []CheckinRewardBand{{MinQuota: 10, MaxQuota: 5, Weight: 1}, {MinQuota: 5, MaxQuota: 10, Weight: 1}}},
			{Tier: CheckinTierBasic, TierName: "åŸºç¡€ç­¾åˆ°", Enabled: true, MinConsumeQuota: 5, RewardMode: CheckinRewardModeFixedQuota, RewardMinQuota: 1, RewardMaxQuota: 2, RewardBands: []CheckinRewardBand{{MinQuota: 1, MaxQuota: 2, Weight: 0}}},
		},
	}
	normalized := normalizeCheckinSetting(&cfg)
	assert.Equal(t, 100, normalized.EntryMaxBalanceQuota)
	assert.Equal(t, 0, normalized.MinQuota)
	assert.Equal(t, 200, normalized.AdvancedMaxQuota)
	assert.Equal(t, 0.0, normalized.DailyRewardBudgetRatio)
	assert.Equal(t, CheckinRewardRuleHighestEligible, normalized.RewardRule)
	assert.Equal(t, []float64{1, 0, 1}, normalized.SoftPityProbabilities)
	require.Len(t, normalized.MilestoneRewards, 2)
	assert.Equal(t, 7, normalized.MilestoneRewards[0].Days)
	assert.Equal(t, 10, normalized.MilestoneRewards[0].RewardCapQuota)
	assert.Equal(t, []CheckinMakeupGrantRule{{Days: 10, Count: 3}, {Days: 30, Count: 2}}, normalized.MakeupGrantRules)
	require.Len(t, normalized.Tiers, 2)
	assert.Equal(t, "基础签到", normalized.Tiers[0].TierName)
	assert.Equal(t, CheckinRewardModeFixedQuota, normalized.Tiers[0].RewardMode)
	assert.Equal(t, 10, normalized.Tiers[1].RewardMaxQuota)
}

func TestCheckinSettingOptionsLoadRefreshAndEarlyHooks(t *testing.T) {
	db := setupCheckinTest(t)
	tiers := `[{"tier":"basic","tier_name":"基础签到","enabled":true,"min_consume_quota":1,"reward_mode":"fixed_quota","reward_min_quota":10,"reward_max_quota":20,"reward_bands":[{"min_quota":10,"max_quota":20,"weight":1}]}]`
	setCheckinOptions(t, db, map[string]string{
		"checkin_setting.enabled": "true", "checkin_setting.daily_reward_budget_ratio": "0.25",
		"checkin_setting.min_interval_hours": "6", "checkin_setting.reward_rule": "lowest_eligible",
		"checkin_setting.tiers": tiers, "checkin_setting.makeup_enabled": "false",
		"checkin_setting.milestone_rewards": `[{"days":3,"reward_ratio":0.1,"reward_cap_quota":50}]`,
	})
	raw := GetCheckinSetting()
	require.NotNil(t, raw)
	assert.True(t, raw.Enabled)
	assert.Equal(t, 0.25, raw.DailyRewardBudgetRatio)
	assert.False(t, raw.MakeupEnabled)
	assert.True(t, operation_setting.GetCheckinSetting().Enabled)
	normalized := GetNormalizedCheckinSetting()
	assert.Equal(t, "lowest_eligible", normalized.RewardRule)
	require.Len(t, normalized.Tiers, 1)
	assert.Equal(t, 20, normalized.Tiers[0].RewardMaxQuota)
	setCheckinOptions(t, db, map[string]string{
		"checkin_setting.tiers": "{garbled", "checkin_setting.basic_reward_bands": "not-json",
		"checkin_setting.min_interval_hours": "not-int", "checkin_setting.daily_reward_budget_ratio": "bad-float",
		"checkin_setting.enabled": "false",
	})
	fallback := GetNormalizedCheckinSetting()
	assert.False(t, fallback.Enabled)
	assert.False(t, operation_setting.GetCheckinSetting().Enabled)
	assert.Len(t, fallback.Tiers, 4)
	assert.NotEmpty(t, fallback.BasicRewardBands)
	RegisterEarlyHooks()
	require.NotNil(t, model.LocalCheckinHook)
	user := createCheckinTestUser(t, db, "hook-disabled", 1000)
	_, handled, err := handleLocalCheckin(user.Id)
	assert.True(t, handled)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Check-in feature is not enabled")
	setCheckinOptions(t, db, map[string]string{"checkin_setting.enabled": "true"})
	RegisterEarlyHooks()
	_, handled, err = handleLocalCheckin(user.Id)
	assert.True(t, handled)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "not enabled")
	upstream := operation_setting.GetCheckinSetting()
	RegisterConfig()
	assert.Same(t, upstream, config.GlobalConfig.Get("checkin_setting"))
}

func TestCheckinMigrateFreshAndLegacyBackfill(t *testing.T) {
	db := setupCheckinTest(t)
	mod := New()
	hasDailyBudgetModel := false
	for _, model := range mod.Models() {
		if _, ok := model.(*CheckinDailyBudget); ok {
			hasDailyBudgetModel = true
		}
	}
	require.True(t, hasDailyBudgetModel, "module models must include the daily budget table")
	require.NoError(t, db.AutoMigrate(mod.Models()...))
	require.NoError(t, db.AutoMigrate(mod.Models()...))
	assert.True(t, db.Migrator().HasTable(CheckinDailyBudgetTableName))
	require.NoError(t, mod.Migrate(context.Background(), db))
	require.NoError(t, mod.Migrate(context.Background(), db))
	var extCount int64
	require.NoError(t, db.Model(&CheckinExt{}).Count(&extCount).Error)
	assert.Zero(t, extCount)
	for _, col := range []string{
		"checkin_tier varchar(32) DEFAULT 'basic'", "today_consumed_quota integer DEFAULT 0", "is_makeup boolean DEFAULT false", "soft_pity_hit boolean DEFAULT false",
		"soft_pity_miss_count_before integer DEFAULT 0", "soft_pity_probability_bps integer DEFAULT 0", "recovery_state varchar(16) DEFAULT ''", "milestone_id integer DEFAULT 0",
		"makeup_ledger_ids varchar(255) DEFAULT ''", "compensation_pending boolean DEFAULT false", "compensation_amount integer DEFAULT 0", "cleanup_pending boolean DEFAULT false",
	} {
		require.NoError(t, db.Exec("ALTER TABLE checkins ADD COLUMN "+col).Error)
	}
	require.NoError(t, db.Exec(`INSERT INTO checkins
		(id,user_id,checkin_date,quota_awarded,created_at,checkin_tier,today_consumed_quota,is_makeup,soft_pity_hit,soft_pity_miss_count_before,soft_pity_probability_bps,recovery_state,milestone_id,makeup_ledger_ids,compensation_pending,compensation_amount,cleanup_pending)
		VALUES (501,1,'2026-06-10',500,1000,'medium',3000,1,1,4,2500,'pending',77,'[88,89]',1,999,0),
		       (502,2,'2026-06-11',700,1100,'basic',0,0,0,0,0,'',0,'',0,0,0)`).Error)
	require.NoError(t, db.Create(&CheckinExt{CheckinId: 502, UserId: 2, CheckinDate: "2026-06-11", CheckinTier: "advanced", CreatedAt: 1100, UpdatedAt: 1100}).Error)
	require.NoError(t, mod.Migrate(context.Background(), db))
	require.NoError(t, mod.Migrate(context.Background(), db))
	var ext501 CheckinExt
	require.NoError(t, db.Where("checkin_id = ?", 501).First(&ext501).Error)
	assert.Equal(t, "medium", ext501.CheckinTier)
	assert.Equal(t, 3000, ext501.TodayConsumedQuota)
	assert.Equal(t, CheckinRecoveryPending, ext501.RecoveryState)
	assert.Equal(t, 77, ext501.MilestoneID)
	assert.Equal(t, "[88,89]", ext501.MakeupLedgerIDs)
	assert.Equal(t, 999, ext501.CompensationAmount)
	var ext502 CheckinExt
	require.NoError(t, db.Where("checkin_id = ?", 502).First(&ext502).Error)
	assert.Equal(t, "advanced", ext502.CheckinTier)
	var legacyTier string
	require.NoError(t, db.Raw("SELECT checkin_tier FROM checkins WHERE id = 501").Scan(&legacyTier).Error)
	assert.Equal(t, "medium", legacyTier)
	assert.True(t, db.Migrator().HasColumn(&model.Checkin{}, "checkin_tier"))
	require.NoError(t, db.Model(&CheckinExt{}).Count(&extCount).Error)
	assert.EqualValues(t, 2, extCount)
}

func TestCheckinEligibilityAndRewardBoundaries(t *testing.T) {
	setupCheckinTest(t)
	makeTier := func(tier string, minConsume, maxConsume, minBalance, maxBalance int) CheckinTierConfig {
		return CheckinTierConfig{Tier: tier, TierName: tier, Enabled: true, MinConsumeQuota: minConsume,
			MaxConsumeQuota: maxConsume, MinBalanceQuota: minBalance, MaxBalanceQuota: maxBalance,
			RewardMode: CheckinRewardModeFixedQuota, RewardMinQuota: 100, RewardMaxQuota: 200,
			RewardBands: []CheckinRewardBand{{MinQuota: 100, MaxQuota: 200, Weight: 1}}}
	}
	setting := normalizeCheckinSetting(&CheckinSetting{RewardRule: CheckinRewardRuleHighestEligible, Tiers: []CheckinTierConfig{
		makeTier(CheckinTierBasic, quotaUnits(5), quotaUnits(19), quotaUnits(10), quotaUnits(49)),
		makeTier(CheckinTierMedium, quotaUnits(20), quotaUnits(49), quotaUnits(50), quotaUnits(85)),
		makeTier(CheckinTierAdvanced, quotaUnits(50), quotaUnits(60), quotaUnits(100), quotaUnits(150)),
	}})
	_, locked := buildUserCheckinEligibility(quotaUnits(4), setting)
	assert.False(t, locked.CanCheckin)
	assert.Equal(t, CheckinTierBasic, locked.NextTier)
	assert.Equal(t, quotaUnits(5), locked.NextTierMinConsumeQuota)
	assert.Contains(t, locked.LockReason, "今日消费不足")
	for _, tc := range []struct {
		quota int
		tier  string
	}{{quotaUnits(5), CheckinTierBasic}, {quotaUnits(20), CheckinTierMedium}, {quotaUnits(50), CheckinTierAdvanced}} {
		_, eligibility := buildUserCheckinEligibility(tc.quota, setting)
		assert.True(t, eligibility.CanCheckin)
		assert.Equal(t, tc.tier, eligibility.CurrentTier)
	}
	overlap := setting
	overlap.Tiers = append([]CheckinTierConfig(nil), setting.Tiers...)
	overlap.Tiers[0].MaxConsumeQuota, overlap.Tiers[1].MaxConsumeQuota = quotaUnits(50), quotaUnits(50)
	_, highest := buildUserCheckinEligibility(quotaUnits(50), overlap)
	assert.Equal(t, CheckinTierAdvanced, highest.CurrentTier)
	overlap.RewardRule = CheckinRewardRuleLowestEligible
	_, lowest := buildUserCheckinEligibility(quotaUnits(50), overlap)
	assert.Equal(t, CheckinTierBasic, lowest.CurrentTier)
	_, tooHigh := buildUserCheckinEligibility(quotaUnits(70), setting)
	assert.False(t, tooHigh.CanCheckin)
	assert.Contains(t, tooHigh.LockReason, "已超过签到消费上限")
	policy := CheckinTierPolicy{RewardMode: CheckinRewardModeConsumeRate, RewardMinRatio: 0.05,
		RewardMaxRatio: 0.30, RewardCapQuota: quotaUnits(18), RewardMinQuota: quotaUnits(0.5), RewardMaxQuota: quotaUnits(18)}
	reward, err := calculateConsumeRateReward(quotaUnits(100), policy, true)
	require.NoError(t, err)
	assert.Equal(t, quotaUnits(18), reward)
	policy.RewardMinQuota = quotaUnits(20)
	reward, err = calculateConsumeRateReward(10, policy, true)
	require.NoError(t, err)
	assert.Equal(t, quotaUnits(20), reward)
	for range 5 {
		reward, err = generateRandomQuotaAward(100, 200)
		require.NoError(t, err)
		assert.True(t, reward >= 100 && reward <= 200)
	}
	reward, err = generateRandomQuotaAwardByBands(100, 500, []CheckinRewardBand{
		{MinQuota: 50, MaxQuota: 150, Weight: 1}, {MinQuota: 300, MaxQuota: 600, Weight: 3}, {MinQuota: 200, MaxQuota: 250, Weight: 0}})
	require.NoError(t, err)
	assert.True(t, reward >= 100 && reward <= 500)
	reward, err = generateNormalCheckinQuotaAward(100, 100, nil, true)
	require.NoError(t, err)
	assert.Equal(t, 100, reward)
	hit, err := rollSoftPityHit(1)
	require.NoError(t, err)
	assert.True(t, hit)
	assert.Equal(t, 2500, probabilityToBps(0.25))
	assert.Equal(t, 0.05, GetCheckinSoftPityProbability(setting, -1))
	assert.Equal(t, 1.0, GetCheckinSoftPityProbability(setting, 100))
}

func TestCheckinWeeklyCapDailyBudgetAndCooldown(t *testing.T) {
	db := setupCheckinTest(t)
	now := fixedCheckinNow()
	cfg := simpleCheckinTestSetting()
	cfg.Tiers[0].RewardMinQuota, cfg.Tiers[0].RewardMaxQuota = 100, 1000
	cfg.Tiers[0].RewardBands = []CheckinRewardBand{{MinQuota: 100, MaxQuota: 1000, Weight: 1}}
	cfg.WeeklyRewardCapQuota, cfg.DailyRewardBudgetRatio = 1000, 0.2
	setCheckinTestSetting(t, cfg)
	user := createCheckinTestUser(t, db, "cap-user", 5000)
	insertCheckinTestLog(t, db, user.Id, 1000, model.LogTypeConsume, now)
	record := insertCheckinTestRecord(t, db, user.Id, "2026-06-16", 1000, now.AddDate(0, 0, -1).Unix())
	_, eligibility, err := BuildUserCheckinEligibilityWithCap(user.Id, 5000)
	require.NoError(t, err)
	assert.False(t, eligibility.CanCheckin)
	assert.Contains(t, eligibility.LockReason, "本周签到奖励已达上限")
	require.NoError(t, db.Model(&model.Checkin{}).Where("id = ?", record.Id).Update("quota_awarded", 900).Error)
	_, eligibility, err = BuildUserCheckinEligibilityWithCap(user.Id, 5000)
	require.NoError(t, err)
	assert.True(t, eligibility.CanCheckin)
	assert.Equal(t, 100, eligibility.RewardMaxQuota)
	cfg.WeeklyRewardCapQuota = 0
	setCheckinTestSetting(t, cfg)
	user2 := createCheckinTestUser(t, db, "budget-user", 5000)
	insertCheckinTestLog(t, db, user2.Id, 1000, model.LogTypeConsume, now.Add(-2*time.Hour))
	insertCheckinTestLog(t, db, 99901, 9000, model.LogTypeConsume, now.Add(-time.Hour))
	other := insertCheckinTestRecord(t, db, 99902, now.Format("2006-01-02"), 1500, now.Add(-time.Minute).Unix())
	_, eligibility, err = BuildUserCheckinEligibilityWithCap(user2.Id, 5000)
	require.NoError(t, err)
	assert.True(t, eligibility.CanCheckin)
	assert.Equal(t, 2200, eligibility.DailyRewardBudgetQuota)
	assert.Equal(t, 700, eligibility.RewardMaxQuota)
	outcome, _, _, err := prepareCheckinOutcome(db, user2.Id, GetNormalizedCheckinSetting(), now, false)
	require.NoError(t, err)
	assert.Equal(t, 700, outcome.Checkin.QuotaAwarded)
	require.NoError(t, db.Model(&model.Checkin{}).Where("id = ?", other.Id).Update("quota_awarded", 2200).Error)
	_, eligibility, err = BuildUserCheckinEligibilityWithCap(user2.Id, 5000)
	require.NoError(t, err)
	assert.False(t, eligibility.CanCheckin)
	assert.Contains(t, eligibility.LockReason, "今日全站签到奖励预算已达上限")
	_, _, _, err = prepareCheckinOutcome(db, user2.Id, GetNormalizedCheckinSetting(), now, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "今日全站签到奖励预算已达上限")
	user3 := createCheckinTestUser(t, db, "cooldown-user", 5000)
	insertCheckinTestRecord(t, db, user3.Id, now.AddDate(0, 0, -1).Format("2006-01-02"), 10, now.Add(-2*time.Hour).Unix())
	err = validateCheckinFrequency(db, user3.Id, now, 24)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cooldown")
	require.NoError(t, validateCheckinFrequency(db, user3.Id, now, 0))
	insertCheckinTestRecord(t, db, user3.Id, now.Format("2006-01-02"), 10, now.Unix())
	err = validateCheckinFrequency(db, user3.Id, now, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Already checked in today")
}

func TestCheckinMilestoneAndMakeupGrantIdempotency(t *testing.T) {
	db := setupCheckinTest(t)
	now := fixedCheckinNow()
	cfg := simpleCheckinTestSetting()
	cfg.MilestoneRewards = []CheckinMilestoneReward{{Days: 7, RewardRatio: 0.1, RewardCapQuota: 300}}
	cfg.MakeupGrantRules = []CheckinMakeupGrantRule{{Days: 7, Count: 1}, {Days: 20, Count: 2}}
	setCheckinTestSetting(t, cfg)
	user := createCheckinTestUser(t, db, "milestone-user", 5000)
	start := getDateOnly(now).AddDate(0, 0, -6)
	for i := range 6 {
		day := start.AddDate(0, 0, i)
		insertCheckinTestRecord(t, db, user.Id, day.Format("2006-01-02"), 100, day.Add(10*time.Hour).Unix())
	}
	require.NoError(t, db.Create(&CheckinState{UserId: user.Id, LastCheckinDate: now.AddDate(0, 0, -1).Format("2006-01-02"),
		CurrentStreakDays: 6, MaxStreakDays: 6, CreatedAt: now.Unix(), UpdatedAt: now.Unix()}).Error)
	for i := range 7 {
		insertCheckinTestLog(t, db, user.Id, 1000, model.LogTypeConsume, start.AddDate(0, 0, i).Add(2*time.Hour))
	}
	progress, err := GetUserCheckinProgress(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 6, progress.CurrentStreakDays)
	assert.Equal(t, 7, progress.NextMilestoneDays)
	assert.Equal(t, 6000, progress.NextMilestoneConsumedQuota)
	outcome, _, totalGranted, err := prepareCheckinOutcome(db, user.Id, GetNormalizedCheckinSetting(), now, false)
	require.NoError(t, err)
	require.NotNil(t, outcome.MilestoneReward)
	assert.Equal(t, 7, outcome.CurrentStreakDays)
	assert.Equal(t, 7000, outcome.MilestoneReward.ConsumedQuota)
	assert.Equal(t, 300, outcome.MilestoneReward.RewardQuota)
	assert.Equal(t, 400, totalGranted)
	require.NoError(t, db.Create(&CheckinMilestoneRewardRecord{UserId: user.Id, MilestoneDays: 7,
		PeriodStartDate: start.Format("2006-01-02"), PeriodEndDate: now.Format("2006-01-02"),
		ConsumedQuota: 7000, RewardRatio: 0.1, RewardQuota: 300, CreatedAt: now.Unix()}).Error)
	outcome, _, totalGranted, err = prepareCheckinOutcome(db, user.Id, GetNormalizedCheckinSetting(), now, false)
	require.NoError(t, err)
	assert.Nil(t, outcome.MilestoneReward)
	assert.Equal(t, 100, totalGranted)
	setting := GetNormalizedCheckinSetting()
	ids, err := grantMakeupCardsForStreakMilestone(db, user.Id, setting, 7, now)
	require.NoError(t, err)
	assert.Len(t, ids, 1)
	_, err = grantMakeupCardsForStreakMilestone(db, user.Id, setting, 7, now.Add(time.Hour))
	require.NoError(t, err)
	balance, err := GetUserMakeupCardBalance(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 1, balance)
	_, err = grantMakeupCardsForStreakMilestone(db, user.Id, setting, 20, now)
	require.NoError(t, err)
	balance, err = GetUserMakeupCardBalance(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 3, balance)
	assert.Equal(t, 300, calculateMilestoneRewardQuota(10000, 0.5, 300))
	assert.Equal(t, 500, calculateMilestoneRewardQuota(10000, 0.05, 0))
}

func TestUserCheckinHookSuccessDuplicateAndBoundary(t *testing.T) {
	db := setupCheckinTest(t)
	now := fixedCheckinNow()
	setCheckinTestSetting(t, simpleCheckinTestSetting())
	model.LocalCheckinHook = handleLocalCheckin
	user := createCheckinTestUser(t, db, "h10-user", 5000)
	insertCheckinTestLog(t, db, user.Id, 1000, model.LogTypeConsume, now)
	checkin, err := model.UserCheckin(user.Id)
	require.NoError(t, err)
	require.NotNil(t, checkin)
	assert.Equal(t, user.Id, checkin.UserId)
	assert.Equal(t, now.Format("2006-01-02"), checkin.CheckinDate)
	assert.Equal(t, 100, checkin.QuotaAwarded)
	assert.Equal(t, 5100, testUserQuota(t, db, user.Id))
	checkins, exts, _, _ := countCheckinTestRows(t, db, user.Id)
	assert.EqualValues(t, 1, checkins)
	assert.EqualValues(t, 1, exts)
	var ext CheckinExt
	require.NoError(t, db.Where("checkin_id = ?", checkin.Id).First(&ext).Error)
	assert.Equal(t, CheckinTierBasic, ext.CheckinTier)
	assert.Equal(t, "", ext.RecoveryState)
	assert.Equal(t, 100, ext.CompensationAmount)
	var state CheckinState
	require.NoError(t, db.Where("user_id = ?", user.Id).First(&state).Error)
	assert.Equal(t, now.Format("2006-01-02"), state.LastCheckinDate)
	assert.Equal(t, 1, state.CurrentStreakDays)
	_, err = model.UserCheckin(user.Id)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Already checked in today")
	assert.Equal(t, 5100, testUserQuota(t, db, user.Id))
	boundaryUser := createCheckinTestUser(t, db, "h10-boundary", common.MaxWalletQuota-50)
	insertCheckinTestLog(t, db, boundaryUser.Id, 1000, model.LogTypeConsume, now)
	_, err = model.UserCheckin(boundaryUser.Id)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "quota update error")
	assert.Equal(t, common.MaxWalletQuota-50, testUserQuota(t, db, boundaryUser.Id))
	checkins, exts, _, _ = countCheckinTestRows(t, db, boundaryUser.Id)
	assert.Zero(t, checkins)
	assert.Zero(t, exts)
	disabled := simpleCheckinTestSetting()
	disabled.Enabled = false
	setCheckinTestSetting(t, disabled)
	got, handled, err := handleLocalCheckin(user.Id)
	assert.Nil(t, got)
	assert.True(t, handled)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Check-in feature is not enabled")
}

func TestUserCheckinFinalizeRecoveryIdempotent(t *testing.T) {
	db := setupCheckinTest(t)
	now := fixedCheckinNow()
	setCheckinTestSetting(t, simpleCheckinTestSetting())
	model.LocalCheckinHook = handleLocalCheckin
	user := createCheckinTestUser(t, db, "recovery-user", 5000)
	insertCheckinTestLog(t, db, user.Id, 1000, model.LogTypeConsume, now)
	require.NoError(t, db.Exec("CREATE TRIGGER trg_fail_checkin_state BEFORE UPDATE ON checkin_states BEGIN SELECT RAISE(ABORT, 'injected'); END").Error)
	_, err := model.UserCheckin(user.Id)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "update check-in state error")
	assert.Equal(t, 5100, testUserQuota(t, db, user.Id))
	checkins, exts, _, _ := countCheckinTestRows(t, db, user.Id)
	assert.EqualValues(t, 1, checkins)
	assert.EqualValues(t, 1, exts)
	var ext CheckinExt
	require.NoError(t, db.Where("user_id = ?", user.Id).First(&ext).Error)
	assert.Equal(t, CheckinRecoveryCredited, ext.RecoveryState)
	var state CheckinState
	require.NoError(t, db.Where("user_id = ?", user.Id).First(&state).Error)
	assert.Equal(t, 0, state.CurrentStreakDays)
	require.NoError(t, db.Exec("DROP TRIGGER trg_fail_checkin_state").Error)
	require.NoError(t, reconcilePendingForUser(user.Id))
	assert.Equal(t, 5000, testUserQuota(t, db, user.Id))
	checkins, exts, _, _ = countCheckinTestRows(t, db, user.Id)
	assert.Zero(t, checkins)
	assert.Zero(t, exts)
	require.NoError(t, reconcilePendingForUser(user.Id))
	assert.Equal(t, 5000, testUserQuota(t, db, user.Id))
	checkin, err := model.UserCheckin(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 100, checkin.QuotaAwarded)
	assert.Equal(t, 5100, testUserQuota(t, db, user.Id))
	require.NoError(t, db.Where("user_id = ?", user.Id).First(&state).Error)
	assert.Equal(t, 1, state.CurrentStreakDays)
	assert.Equal(t, now.Format("2006-01-02"), state.LastCheckinDate)
}

func TestMakeupCardsGrantTxAndRollback(t *testing.T) {
	db := setupCheckinTest(t)
	setCheckinTestSetting(t, simpleCheckinTestSetting())
	now := fixedCheckinNow()
	user := createCheckinTestUser(t, db, "makeup-grant", 100)
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		return GrantUserMakeupCardsTx(tx, user.Id, 2, strings.Repeat("r", 70), "", now.Unix())
	}))
	balance, err := GetUserMakeupCardBalance(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 2, balance)
	var ledger CheckinMakeupCardLedger
	require.NoError(t, db.Where("user_id = ?", user.Id).First(&ledger).Error)
	assert.Len(t, []rune(ledger.Reason), 64)
	assert.Equal(t, now.Format("2006-01-02"), ledger.Date)
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := GrantUserMakeupCardsTx(tx, user.Id, 1, "rollback", "2026-06-14", now.Unix()); err != nil {
			return err
		}
		return errors.New("abort")
	})
	require.Error(t, err)
	balance, err = GetUserMakeupCardBalance(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 2, balance)
	require.Error(t, GrantUserMakeupCardsTx(nil, user.Id, 1, "x", "", now.Unix()))
	require.Error(t, GrantUserMakeupCardsTx(db, user.Id, 0, "x", "", now.Unix()))
	require.NoError(t, GrantUserMakeupCards(user.Id, 1, "admin", "", now.Unix()))
	balance, err = GetUserMakeupCardBalance(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 3, balance)
	disabled := simpleCheckinTestSetting()
	disabled.MakeupEnabled = false
	setCheckinTestSetting(t, disabled)
	status, err := GetUserCheckinMakeupStatus(user.Id)
	require.NoError(t, err)
	assert.False(t, status.Enabled)
	assert.Zero(t, status.AvailableCards)
}

func TestMakeupCheckinConsumeValidationAndHandler(t *testing.T) {
	db := setupCheckinTest(t)
	now := fixedCheckinNow()
	setCheckinTestSetting(t, simpleCheckinTestSetting())
	user := createCheckinTestUser(t, db, "makeup-user", 100)
	require.NoError(t, GrantUserMakeupCards(user.Id, 2, "test", "", now.Unix()))
	start := getDateOnly(now)
	insertCheckinTestRecord(t, db, user.Id, start.AddDate(0, 0, -3).Format("2006-01-02"), 10, start.AddDate(0, 0, -3).Unix())
	insertCheckinTestRecord(t, db, user.Id, start.AddDate(0, 0, -1).Format("2006-01-02"), 10, start.AddDate(0, 0, -1).Unix())
	targetDate := start.AddDate(0, 0, -2).Format("2006-01-02")
	outcome, err := UserMakeupCheckin(user.Id, targetDate)
	require.NoError(t, err)
	assert.True(t, outcome.Ext.IsMakeup)
	assert.Equal(t, CheckinTierBasic, outcome.Ext.CheckinTier)
	assert.Equal(t, 0, outcome.Checkin.QuotaAwarded)
	assert.Equal(t, 3, outcome.CurrentStreakDays)
	assert.Equal(t, 100, testUserQuota(t, db, user.Id))
	balance, err := GetUserMakeupCardBalance(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 1, balance)
	for _, tc := range []struct{ date, want string }{
		{now.Format("2006-01-02"), "past dates"}, {targetDate, "already checked in on this date"},
		{start.AddDate(0, 0, -31).Format("2006-01-02"), "backfill range"}, {"bad-date", "Invalid makeup date format"},
	} {
		_, err = UserMakeupCheckin(user.Id, tc.date)
		require.Error(t, err)
		assert.Contains(t, err.Error(), tc.want)
	}
	noCardUser := createCheckinTestUser(t, db, "makeup-no-card", 100)
	_, err = UserMakeupCheckin(noCardUser.Id, start.AddDate(0, 0, -1).Format("2006-01-02"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Insufficient makeup cards")
	callMakeup := func(bodyText string) map[string]any {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/user/checkin/makeup", strings.NewReader(bodyText))
		c.Set("id", user.Id)
		DoMakeupCheckin(c)
		var body map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		return body
	}
	body := callMakeup("{bad")
	assert.Equal(t, false, body["success"])
	assert.Equal(t, "Invalid parameters", body["message"])
	body = callMakeup(`{"date":"2026-06-11"}`)
	assert.Equal(t, true, body["success"])
	data := body["data"].(map[string]any)
	assert.Equal(t, true, data["is_makeup"])
	assert.Equal(t, "2026-06-11", data["checkin_date"])
	assert.EqualValues(t, 0, data["quota_awarded"])
	assert.EqualValues(t, 100, data["current_quota"])
}

func TestLotteryProviderSemantics(t *testing.T) {
	db := setupCheckinTest(t)
	now := fixedCheckinNow()
	makeTier := func(tier string, minConsume, minBalance, maxBalance int) CheckinTierConfig {
		return CheckinTierConfig{Tier: tier, TierName: tier, Enabled: true, MinConsumeQuota: minConsume,
			MinBalanceQuota: minBalance, MaxBalanceQuota: maxBalance, RewardMode: CheckinRewardModeFixedQuota,
			RewardMinQuota: 10, RewardMaxQuota: 20, RewardBands: []CheckinRewardBand{{MinQuota: 10, MaxQuota: 20, Weight: 1}}}
	}
	setCheckinTestSetting(t, CheckinSetting{Enabled: true, AdvancedEnabled: true, MinIntervalHours: 24,
		Tiers: []CheckinTierConfig{makeTier(CheckinTierBasic, quotaUnits(5), quotaUnits(10), quotaUnits(49)),
			makeTier(CheckinTierMedium, quotaUnits(20), quotaUnits(50), quotaUnits(80)),
			makeTier(CheckinTierAdvanced, quotaUnits(50), quotaUnits(100), quotaUnits(150))},
		SoftPityProbabilities: []float64{1}, MilestoneRewards: []CheckinMilestoneReward{{Days: 999}},
		MakeupGrantRules: []CheckinMakeupGrantRule{{Days: 999, Count: 1}}, MakeupMaxBackfillDays: 30})
	low := createCheckinTestUser(t, db, "lottery-low", quotaUnits(5))
	tier, lockReason, err := ResolveLotteryTier(low.Id)
	require.NoError(t, err)
	assert.Empty(t, tier)
	assert.Contains(t, lockReason, "余额不足")
	currentTier, eligibilityLock, nextMin, err := ResolveLotteryEligibility(low.Id)
	require.NoError(t, err)
	assert.Equal(t, "none", currentTier)
	assert.Equal(t, lockReason, eligibilityLock)
	assert.Equal(t, quotaUnits(10), nextMin)
	for _, tc := range []struct {
		name     string
		quota    int
		wantTier string
		wantBal  string
	}{
		{"basic", quotaUnits(30), CheckinTierBasic, CheckinTierBasic},
		{"gap", quotaUnits(90), "", CheckinTierMedium},
	} {
		user := createCheckinTestUser(t, db, "lottery-"+tc.name, tc.quota)
		tier, lockReason, err := ResolveLotteryTier(user.Id)
		require.NoError(t, err)
		if tc.wantTier == "" {
			assert.Empty(t, tier)
			assert.Contains(t, lockReason, "余额不足")
		} else {
			assert.Equal(t, tc.wantTier, tier)
			assert.Empty(t, lockReason)
		}
		balTier, qualified, err := ResolveLotteryBalanceTier(user.Id)
		require.NoError(t, err)
		assert.Equal(t, tc.wantBal, balTier)
		assert.True(t, qualified)
	}
	progressUser := createCheckinTestUser(t, db, "lottery-progress", quotaUnits(30))
	for i := range 3 {
		insertCheckinTestRecord(t, db, progressUser.Id, now.AddDate(0, 0, i-2).Format("2006-01-02"), 1, now.Unix())
	}
	require.NoError(t, db.Create(&CheckinState{UserId: progressUser.Id, LastCheckinDate: now.Format("2006-01-02"),
		CurrentStreakDays: 5, MaxStreakDays: 30, CreatedAt: now.Unix(), UpdatedAt: now.Unix()}).Error)
	streak, wheelUnlocked, err := LotteryProgress(progressUser.Id)
	require.NoError(t, err)
	assert.Equal(t, 5, streak)
	assert.True(t, wheelUnlocked)
	total, err := TotalCheckins(progressUser.Id)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	var iface lottery.CheckinProvider = NewLotteryProvider()
	tier, _, err = iface.ResolveTier(progressUser.Id)
	require.NoError(t, err)
	assert.Equal(t, CheckinTierBasic, tier)
}

func TestCheckinStatusHandlerAndRoutes(t *testing.T) {
	db := setupCheckinTest(t)
	now := fixedCheckinNow()
	cfg := simpleCheckinTestSetting()
	cfg.WeeklyRewardCapQuota, cfg.DailyRewardBudgetRatio = 1000, 0.2
	setCheckinTestSetting(t, cfg)
	user := createCheckinTestUser(t, db, "status-user", 5000)
	require.NoError(t, GrantUserMakeupCards(user.Id, 1, "test", "", now.Unix()))
	insertCheckinTestLog(t, db, user.Id, 1000, model.LogTypeConsume, now)
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	seeded := insertCheckinTestRecord(t, db, user.Id, yesterday, 50, now.AddDate(0, 0, -1).Unix())
	require.NoError(t, db.Create(&CheckinExt{CheckinId: seeded.Id, UserId: user.Id, CheckinDate: yesterday,
		CheckinTier: CheckinTierBasic, CreatedAt: seeded.CreatedAt, UpdatedAt: seeded.CreatedAt}).Error)
	r := gin.New()
	api := r.Group("/api")
	api.GET("/user/checkin", func(c *gin.Context) {})
	api.POST("/user/checkin", func(c *gin.Context) {})
	require.NotPanics(t, func() { New().RegisterAPIRoutes(api) })
	routeSet := map[string]bool{}
	for _, route := range r.Routes() {
		routeSet[route.Method+" "+route.Path] = true
	}
	assert.True(t, routeSet["GET /api/user/checkin/status"])
	assert.True(t, routeSet["POST /api/user/checkin/makeup"])
	callStatus := func(query string, userId int) map[string]any {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/user/checkin/status"+query, nil)
		c.Set("id", userId)
		GetCheckinStatus(c)
		var body map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		return body
	}
	body := callStatus("?month=2026-06", user.Id)
	assert.Equal(t, true, body["success"])
	data := body["data"].(map[string]any)
	for _, key := range []string{"enabled", "min_quota", "max_quota", "configured_tiers", "min_interval_hours",
		"weekly_reward_cap_quota", "daily_reward_budget_ratio", "reward_rule", "makeup_enabled",
		"makeup_max_backfill_days", "makeup", "stats", "tiers", "eligibility", "progress",
		"remaining_cooldown_seconds", "next_checkin_at"} {
		assert.Contains(t, data, key)
	}
	stats := data["stats"].(map[string]any)
	assert.EqualValues(t, 1, stats["total_checkins"])
	assert.Equal(t, false, stats["checked_in_today"])
	assert.Len(t, stats["records"].([]any), 1)
	assert.Equal(t, true, data["eligibility"].(map[string]any)["can_checkin"])
	makeup := data["makeup"].(map[string]any)
	assert.EqualValues(t, 1, makeup["available_cards"])
	body = callStatus("?month=bad", user.Id)
	assert.Equal(t, false, body["success"])
	assert.Equal(t, "Invalid month format, expected YYYY-MM", body["message"])
}

func claimCheckinRecoveryTask(t *testing.T, runnerID string) *model.SystemTask {
	t.Helper()
	task, err := model.CreateSystemTask(RecoveryTaskType, nil, nil)
	require.NoError(t, err)
	claimed, ok, err := model.ClaimSystemTask(task.ID, RecoveryTaskType, runnerID, common.GetTimestamp()+3600)
	require.NoError(t, err)
	require.True(t, ok)
	return claimed
}

func TestRecoveryJobHandler(t *testing.T) {
	db := setupCheckinTest(t)
	now := fixedCheckinNow()
	ts := now.Unix()
	user1 := createCheckinTestUser(t, db, "job-pending", 1000)
	user2 := createCheckinTestUser(t, db, "job-credited", 1200)
	user3 := createCheckinTestUser(t, db, "job-insufficient", 50)
	date := now.Format("2006-01-02")
	require.NoError(t, db.Create(&model.Checkin{Id: 7001, UserId: user1.Id, CheckinDate: date, QuotaAwarded: 500, CreatedAt: ts}).Error)
	require.NoError(t, db.Create(&CheckinExt{CheckinId: 7001, UserId: user1.Id, CheckinDate: date, CheckinTier: CheckinTierBasic,
		RecoveryState: CheckinRecoveryPending, MilestoneID: 8001, MakeupLedgerIDs: "[9001]",
		CompensationAmount: 700, CreatedAt: ts, UpdatedAt: ts}).Error)
	require.NoError(t, db.Create(&CheckinMilestoneRewardRecord{Id: 8001, UserId: user1.Id, MilestoneDays: 7,
		PeriodStartDate: date, PeriodEndDate: date, ConsumedQuota: 100, RewardRatio: 0.1, RewardQuota: 200, CreatedAt: ts}).Error)
	require.NoError(t, db.Create(&CheckinMakeupCardLedger{Id: 9001, UserId: user1.Id, Delta: 1, Reason: "streak_milestone_7", Date: date, CreatedAt: ts}).Error)
	require.NoError(t, db.Create(&model.Checkin{Id: 7002, UserId: user2.Id, CheckinDate: date, QuotaAwarded: 200, CreatedAt: ts}).Error)
	require.NoError(t, db.Create(&CheckinExt{CheckinId: 7002, UserId: user2.Id, CheckinDate: date, CheckinTier: CheckinTierBasic,
		RecoveryState: CheckinRecoveryCredited, CompensationAmount: 200, CreatedAt: ts, UpdatedAt: ts}).Error)
	require.NoError(t, db.Create(&model.Checkin{Id: 7003, UserId: user3.Id, CheckinDate: date, QuotaAwarded: 200, CreatedAt: ts}).Error)
	require.NoError(t, db.Create(&CheckinExt{CheckinId: 7003, UserId: user3.Id, CheckinDate: date, CheckinTier: CheckinTierBasic,
		RecoveryState: CheckinRecoveryCredited, CompensationAmount: 200, CreatedAt: ts, UpdatedAt: ts}).Error)
	handler := newRecoveryHandler()
	assert.Equal(t, RecoveryTaskType, handler.Type())
	assert.True(t, handler.Enabled())
	assert.Equal(t, time.Minute, handler.Interval())
	task := claimCheckinRecoveryTask(t, "runner-test")
	handler.Run(context.Background(), task, "runner-test")
	finished, err := model.GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	require.NotNil(t, finished)
	assert.Equal(t, model.SystemTaskStatusFailed, finished.Status)
	var result RecoveryTaskResult
	require.NoError(t, common.UnmarshalJsonStr(finished.Result, &result))
	assert.Equal(t, 3, result.Scanned)
	assert.Equal(t, 2, result.Processed)
	assert.Equal(t, 1, result.Failed)
	assert.Equal(t, 1000, testUserQuota(t, db, user1.Id))
	assert.Equal(t, 1000, testUserQuota(t, db, user2.Id))
	assert.Equal(t, 50, testUserQuota(t, db, user3.Id))
	checkins1, exts1, _, _ := countCheckinTestRows(t, db, user1.Id)
	assert.Zero(t, checkins1)
	assert.Zero(t, exts1)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", user3.Id).Update("quota", 500).Error)
	task = claimCheckinRecoveryTask(t, "runner-test-2")
	handler.Run(context.Background(), task, "runner-test-2")
	finished, err = model.GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	assert.Equal(t, model.SystemTaskStatusSucceeded, finished.Status)
	assert.Equal(t, 300, testUserQuota(t, db, user3.Id))
	checkins3, exts3, _, _ := countCheckinTestRows(t, db, user3.Id)
	assert.Zero(t, checkins3)
	assert.Zero(t, exts3)
}

func budgetRaceCheckinTestSetting() CheckinSetting {
	cfg := simpleCheckinTestSetting()
	cfg.WeeklyRewardCapQuota = 0
	cfg.DailyRewardBudgetRatio = 0.2
	cfg.Tiers[0].MinConsumeQuota = 10
	cfg.Tiers[0].RewardMinQuota = 150
	cfg.Tiers[0].RewardMaxQuota = 150
	cfg.Tiers[0].RewardBands = []CheckinRewardBand{{MinQuota: 150, MaxQuota: 150, Weight: 1}}
	return cfg
}

func seedBudgetRaceUsers(t *testing.T, db *gorm.DB, count int) []model.User {
	t.Helper()
	now := fixedCheckinNow()
	insertCheckinTestLog(t, db, 99999, 1000, model.LogTypeConsume, now.Add(-time.Minute))
	users := make([]model.User, count)
	for i := range count {
		users[i] = createCheckinTestUser(t, db, fmt.Sprintf("budget-race-%d", i), 5000)
		insertCheckinTestLog(t, db, users[i].Id, 10, model.LogTypeConsume, now)
	}
	return users
}

func TestUserCheckinDailyBudgetSerializedAcrossConnections(t *testing.T) {
	db := setupConcurrentCheckinTest(t)
	setCheckinTestSetting(t, budgetRaceCheckinTestSetting())
	model.LocalCheckinHook = handleLocalCheckin
	const userCount = 3
	users := seedBudgetRaceUsers(t, db, userCount)
	budget := int(math.Floor(float64(1000+10*userCount) * 0.2))

	start := make(chan struct{})
	results := make([]error, userCount)
	var wg sync.WaitGroup
	for i := range userCount {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			_, results[index] = UserCheckin(users[index].Id)
		}(i)
	}
	close(start)
	wg.Wait()

	successes := 0
	for i, err := range results {
		if err == nil {
			successes++
			assert.Equal(t, 5000+150, testUserQuota(t, db, users[i].Id))
			continue
		}
		assert.Contains(t, err.Error(), "今日全站签到奖励预算")
		assert.Equal(t, 5000, testUserQuota(t, db, users[i].Id))
	}
	assert.Equal(t, 1, successes)
	var totalAwarded int
	require.NoError(t, db.Model(&model.Checkin{}).Select("COALESCE(SUM(quota_awarded), 0)").Scan(&totalAwarded).Error)
	assert.LessOrEqual(t, totalAwarded, budget)
	assert.Equal(t, 150, totalAwarded)
	var budgetRows int64
	require.NoError(t, db.Model(&CheckinDailyBudget{}).
		Where("budget_date = ?", fixedCheckinNow().Format("2006-01-02")).Count(&budgetRows).Error)
	assert.EqualValues(t, 1, budgetRows)
}

func TestCheckinDailyBudgetRowLockBlocksOtherConnection(t *testing.T) {
	db := setupConcurrentCheckinTest(t)
	setCheckinTestSetting(t, budgetRaceCheckinTestSetting())
	model.LocalCheckinHook = handleLocalCheckin
	users := seedBudgetRaceUsers(t, db, 1)
	now := fixedCheckinNow()

	locked := make(chan struct{})
	release := make(chan struct{})
	lockTxDone := make(chan error, 1)
	go func() {
		lockTxDone <- db.Transaction(func(tx *gorm.DB) error {
			if err := lockCheckinDailyBudgetRow(tx, now); err != nil {
				return err
			}
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked

	checkinDone := make(chan error, 1)
	go func() {
		_, err := UserCheckin(users[0].Id)
		checkinDone <- err
	}()
	select {
	case err := <-checkinDone:
		t.Fatalf("check-in completed while the daily budget row was locked: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	require.NoError(t, <-lockTxDone)
	select {
	case err := <-checkinDone:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("check-in did not resume after the daily budget row was released")
	}
	assert.Equal(t, 5150, testUserQuota(t, db, users[0].Id))
}

func TestUserCheckinDailyBudgetLockFailureRejectsCheckin(t *testing.T) {
	cases := []struct {
		name    string
		breakDB func(t *testing.T, db *gorm.DB)
	}{
		{"insert fails", func(t *testing.T, db *gorm.DB) {
			require.NoError(t, db.Exec("CREATE TRIGGER trg_fail_daily_budget BEFORE INSERT ON ext_checkin_daily_budgets BEGIN SELECT RAISE(ABORT, 'injected'); END").Error)
		}},
		{"row missing", func(t *testing.T, db *gorm.DB) {
			require.NoError(t, db.Exec("CREATE TRIGGER trg_skip_daily_budget BEFORE INSERT ON ext_checkin_daily_budgets BEGIN SELECT RAISE(IGNORE); END").Error)
		}},
		{"table missing", func(t *testing.T, db *gorm.DB) {
			require.NoError(t, db.Migrator().DropTable(&CheckinDailyBudget{}))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := setupCheckinTest(t)
			setCheckinTestSetting(t, budgetRaceCheckinTestSetting())
			model.LocalCheckinHook = handleLocalCheckin
			users := seedBudgetRaceUsers(t, db, 1)
			tc.breakDB(t, db)
			_, err := UserCheckin(users[0].Id)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "daily reward budget lock error")
			assert.Equal(t, 5000, testUserQuota(t, db, users[0].Id))
			checkins, exts, milestones, makeup := countCheckinTestRows(t, db, users[0].Id)
			assert.Zero(t, checkins)
			assert.Zero(t, exts)
			assert.Zero(t, milestones)
			assert.Zero(t, makeup)
		})
	}
}
