package lottery

import (
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupLotteryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dir := t.TempDir()
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "lottery.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Log{}, &model.Checkin{}, &LotteryRecord{}))

	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedisEnabled := common.RedisEnabled
	previousMemoryCache := common.MemoryCacheEnabled
	previousOptionMap := common.OptionMap
	previousErrorWriter := gin.DefaultErrorWriter

	common.OptionMapRWMutex.Lock()
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	common.MemoryCacheEnabled = false
	gin.DefaultErrorWriter = io.Discard
	model.DB, model.LOG_DB = db, db

	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.RedisEnabled = previousRedisEnabled
		common.MemoryCacheEnabled = previousMemoryCache
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptionMap
		common.OptionMapRWMutex.Unlock()
		gin.DefaultErrorWriter = previousErrorWriter
		require.NoError(t, sqlDB.Close())
	})
	return db
}

func clonePrizesForTest(prizes []LotteryPrizeConfig) []LotteryPrizeConfig {
	if prizes == nil {
		return nil
	}
	return cloneLotteryPrizes(prizes)
}

func cloneLotterySettingForTest(src LotterySetting) LotterySetting {
	dst := src
	dst.Types = make([]LotteryTypeConfig, len(src.Types))
	for i := range src.Types {
		dst.Types[i] = src.Types[i]
		dst.Types[i].Prizes = clonePrizesForTest(src.Types[i].Prizes)
		dst.Types[i].BasicPrizes = clonePrizesForTest(src.Types[i].BasicPrizes)
		dst.Types[i].MediumPrizes = clonePrizesForTest(src.Types[i].MediumPrizes)
		dst.Types[i].AdvancedPrizes = clonePrizesForTest(src.Types[i].AdvancedPrizes)
	}
	return dst
}

func snapshotLotterySettingForTest(t *testing.T) {
	t.Helper()
	original := cloneLotterySettingForTest(*GetLotterySetting())
	SetCheckinProvider(nil)
	t.Cleanup(func() {
		*GetLotterySetting() = original
		SetCheckinProvider(nil)
	})
}

func setTestLotterySetting(t *testing.T, types ...LotteryTypeConfig) {
	t.Helper()
	setting := GetLotterySetting()
	setting.Enabled = true
	setting.BasicTierMultiplier = 1
	setting.MediumTierMultiplier = 1
	setting.AdvancedTierMultiplier = 1
	setting.Types = types
}

func fixedTestPrize(id string, quota int) LotteryPrizeConfig {
	return LotteryPrizeConfig{
		Id:       id,
		Name:     id,
		MinQuota: quota,
		MaxQuota: quota,
		Weight:   1,
	}
}

func createLotteryTestUser(t *testing.T, db *gorm.DB, id int, quota int) *model.User {
	t.Helper()
	user := &model.User{
		Id:       id,
		Username: fmt.Sprintf("lottery_user_%d", id),
		Password: "Passw0rd!",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		AffCode:  fmt.Sprintf("lottery_aff_%d", id),
		Quota:    quota,
	}
	require.NoError(t, db.Create(user).Error)
	return user
}

type fakeCheckinProvider struct {
	resolveTier        func(userID int) (string, string, error)
	resolveEligibility func(userID int) (string, string, int, error)
	resolveBalanceTier func(userID int) (string, bool, error)
	progress           func(userID int) (int, bool, error)
	totalCheckins      func(userID int) (int64, error)
}

func (f *fakeCheckinProvider) ResolveTier(userID int) (string, string, error) {
	if f.resolveTier != nil {
		return f.resolveTier(userID)
	}
	return CheckinTierBasic, "", nil
}

func (f *fakeCheckinProvider) ResolveEligibility(userID int) (string, string, int, error) {
	if f.resolveEligibility != nil {
		return f.resolveEligibility(userID)
	}
	return CheckinTierBasic, "", 0, nil
}

func (f *fakeCheckinProvider) ResolveBalanceTier(userID int) (string, bool, error) {
	if f.resolveBalanceTier != nil {
		return f.resolveBalanceTier(userID)
	}
	return CheckinTierBasic, true, nil
}

func (f *fakeCheckinProvider) Progress(userID int) (int, bool, error) {
	if f.progress != nil {
		return f.progress(userID)
	}
	return 0, false, nil
}

func (f *fakeCheckinProvider) TotalCheckins(userID int) (int64, error) {
	if f.totalCheckins != nil {
		return f.totalCheckins(userID)
	}
	return 0, nil
}

func callLotteryHandler(t *testing.T, method string, target string, paramType string, userID int, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(method, target, nil)
	if paramType != "" {
		ctx.Params = gin.Params{{Key: "type", Value: paramType}}
	}
	if userID > 0 {
		ctx.Set("id", userID)
	}
	handler(ctx)
	return recorder
}

func TestSettingDefaultsAndNormalization(t *testing.T) {
	snapshotLotterySettingForTest(t)

	raw := GetLotterySetting()
	assert.False(t, raw.Enabled)
	assert.False(t, IsLotteryEnabled())

	RegisterConfig()
	assert.Same(t, raw, config.GlobalConfig.Get("lottery_setting"))
	exported := config.GlobalConfig.ExportAllConfigs()
	assert.Contains(t, exported, "lottery_setting.enabled")
	assert.Contains(t, exported, "lottery_setting.types")

	normalized := GetNormalizedLotterySetting()
	assert.Equal(t, defaultLotteryTierMultiplierBasic, normalized.BasicTierMultiplier)
	assert.Equal(t, defaultLotteryTierMultiplierMedium, normalized.MediumTierMultiplier)
	assert.Equal(t, defaultLotteryTierMultiplierAdvanced, normalized.AdvancedTierMultiplier)
	require.Len(t, normalized.Types, 4)

	expected := map[string]struct {
		mode  string
		value int
		limit int
	}{
		LotteryTypeWheel:   {mode: LotteryUnlockModeStreakDays, value: 30, limit: 3},
		LotteryTypeScratch: {mode: LotteryUnlockModeTotalCheckins, value: 30, limit: 5},
		LotteryTypeEgg:     {mode: LotteryUnlockModeTotalCheckins, value: 60, limit: 3},
		LotteryTypeShake:   {mode: LotteryUnlockModeTotalCheckins, value: 90, limit: 5},
	}
	for _, tc := range normalized.Types {
		exp, ok := expected[tc.Type]
		require.True(t, ok, "unexpected lottery type %s", tc.Type)
		assert.True(t, tc.Enabled)
		assert.Equal(t, exp.mode, tc.UnlockMode)
		assert.Equal(t, exp.value, tc.UnlockValue)
		assert.Equal(t, exp.limit, tc.DailyLimit)
		require.NotEmpty(t, tc.Prizes)
		require.NotEmpty(t, tc.BasicPrizes)
		require.NotEmpty(t, tc.MediumPrizes)
		require.NotEmpty(t, tc.AdvancedPrizes)
		assert.Equal(t, tc.Type+"_basic_"+tc.Prizes[0].Id, tc.BasicPrizes[0].Id)
	}
	assert.Equal(t, 30, normalized.GetWheelUnlockStreakDays())

	encoded, err := common.Marshal(normalized)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, common.Unmarshal(encoded, &decoded))
	assert.Contains(t, decoded, "enabled")
	assert.Contains(t, decoded, "basic_tier_multiplier")
	assert.Contains(t, decoded, "medium_tier_multiplier")
	assert.Contains(t, decoded, "advanced_tier_multiplier")
	typesValue, ok := decoded["types"].([]any)
	require.True(t, ok)
	require.Len(t, typesValue, 4)
	firstType, ok := typesValue[0].(map[string]any)
	require.True(t, ok)
	assert.Contains(t, firstType, "basic_prizes")
	assert.Contains(t, firstType, "medium_prizes")
	assert.Contains(t, firstType, "advanced_prizes")
	assert.Contains(t, firstType, "unlock_mode")
	assert.Contains(t, firstType, "daily_limit")

	typeConfig, err := normalized.GetTypeConfig(LotteryTypeWheel)
	require.NoError(t, err)
	assert.Equal(t, LotteryTypeWheel, typeConfig.Type)
	_, err = normalized.GetTypeConfig("missing")
	require.Error(t, err)
	assert.Equal(t, "lottery type missing not found", err.Error())
	assert.Len(t, normalized.GetAllTypeConfigs(), 4)

	tierConfig := LotteryTypeConfig{
		Type:           LotteryTypeWheel,
		Prizes:         []LotteryPrizeConfig{{Id: "default"}},
		BasicPrizes:    []LotteryPrizeConfig{{Id: "basic"}},
		MediumPrizes:   []LotteryPrizeConfig{{Id: "medium"}},
		AdvancedPrizes: []LotteryPrizeConfig{{Id: "advanced"}},
	}
	assert.Equal(t, "basic", tierConfig.GetPrizesByTier(CheckinTierBasic)[0].Id)
	assert.Equal(t, "medium", tierConfig.GetPrizesByTier(CheckinTierMedium)[0].Id)
	assert.Equal(t, "advanced", tierConfig.GetPrizesByTier(CheckinTierAdvanced)[0].Id)
	assert.Equal(t, "basic", tierConfig.GetPrizesByTier("unknown")[0].Id)

	fallbackConfig := LotteryTypeConfig{
		Type:   LotteryTypeScratch,
		Prizes: []LotteryPrizeConfig{{Id: "fallback"}},
	}
	for _, tier := range []string{CheckinTierBasic, CheckinTierMedium, CheckinTierAdvanced} {
		assert.Equal(t, "fallback", fallbackConfig.GetPrizesByTier(tier)[0].Id)
	}

	rawCustom := &LotterySetting{
		Enabled:                true,
		BasicTierMultiplier:    0.5,
		MediumTierMultiplier:   1.25,
		AdvancedTierMultiplier: 2.0,
		Types: []LotteryTypeConfig{
			{
				Type:          LotteryTypeWheel,
				UnlockMode:    "",
				UnlockValue:   -5,
				DailyLimit:    -2,
				IsTimeLimited: true,
				StartTime:     100,
				EndTime:       100,
				Prizes: []LotteryPrizeConfig{
					{MinQuota: -10, MaxQuota: 0, Weight: 0},
					{Id: "p2", MinQuota: 100, MaxQuota: 200, Weight: 5},
				},
			},
		},
	}
	custom := normalizeLotterySetting(rawCustom)
	require.Len(t, custom.Types, 1)
	customType := custom.Types[0]
	assert.Equal(t, LotteryUnlockModeNone, customType.UnlockMode)
	assert.Equal(t, 0, customType.UnlockValue)
	assert.Equal(t, 0, customType.DailyLimit)
	assert.False(t, customType.IsTimeLimited)
	require.Len(t, customType.Prizes, 2)
	assert.Equal(t, "wheel_prize_0", customType.Prizes[0].Id)
	assert.Equal(t, 1, customType.Prizes[0].Weight)
	assert.Equal(t, 0, customType.Prizes[0].MinQuota)
	assert.Equal(t, 0, customType.Prizes[0].MaxQuota)
	require.Len(t, customType.BasicPrizes, 2)
	assert.Equal(t, "wheel_basic_p2", customType.BasicPrizes[1].Id)
	assert.Equal(t, 50, customType.BasicPrizes[1].MinQuota)
	assert.Equal(t, 100, customType.BasicPrizes[1].MaxQuota)
	assert.Equal(t, 125, customType.MediumPrizes[1].MinQuota)
	assert.Equal(t, 250, customType.MediumPrizes[1].MaxQuota)
	assert.Equal(t, 200, customType.AdvancedPrizes[1].MinQuota)
	assert.Equal(t, 400, customType.AdvancedPrizes[1].MaxQuota)

	fallback := normalizeLotterySetting(&LotterySetting{
		BasicTierMultiplier:    0,
		MediumTierMultiplier:   math.NaN(),
		AdvancedTierMultiplier: 999,
		Types: []LotteryTypeConfig{
			{
				Type:   LotteryTypeScratch,
				Prizes: []LotteryPrizeConfig{{Id: "p", MinQuota: 100, MaxQuota: 100, Weight: 1}},
			},
		},
	})
	assert.Equal(t, defaultLotteryTierMultiplierBasic, fallback.BasicTierMultiplier)
	assert.Equal(t, defaultLotteryTierMultiplierMedium, fallback.MediumTierMultiplier)
	assert.Equal(t, 100.0, fallback.AdvancedTierMultiplier)
	require.Len(t, fallback.Types, 1)
	assert.Equal(t, 60, fallback.Types[0].BasicPrizes[0].MinQuota)
	assert.Equal(t, 100, fallback.Types[0].MediumPrizes[0].MinQuota)
	assert.Equal(t, 10000, fallback.Types[0].AdvancedPrizes[0].MinQuota)

	saturated := normalizeLotterySetting(&LotterySetting{
		BasicTierMultiplier:    2,
		MediumTierMultiplier:   2,
		AdvancedTierMultiplier: 2,
		Types: []LotteryTypeConfig{
			{
				Type: LotteryTypeWheel,
				Prizes: []LotteryPrizeConfig{
					{Id: "max", MinQuota: common.MaxQuota, MaxQuota: common.MaxQuota, Weight: 1},
				},
			},
		},
	})
	require.Len(t, saturated.Types, 1)
	require.Len(t, saturated.Types[0].BasicPrizes, 1)
	assert.Equal(t, common.MaxQuota, saturated.Types[0].BasicPrizes[0].MinQuota)
	assert.Equal(t, common.MaxQuota, saturated.Types[0].BasicPrizes[0].MaxQuota)
	assert.Equal(t, LotterySetting{}, normalizeLotterySetting(nil))
}

func TestPrizeSelectionAndQuotaBounds(t *testing.T) {
	setupLotteryTestDB(t)
	snapshotLotterySettingForTest(t)

	_, err := selectPrizeByWeight(nil)
	require.Error(t, err)
	assert.Equal(t, "no prizes configured", err.Error())

	_, err = selectPrizeByWeight([]LotteryPrizeConfig{{Id: "zero", Weight: 0}, {Id: "negative", Weight: -1}})
	require.Error(t, err)
	assert.Equal(t, "no valid prize weights", err.Error())

	only, err := selectPrizeByWeight([]LotteryPrizeConfig{{Id: "only", Weight: 1}})
	require.NoError(t, err)
	require.NotNil(t, only)
	assert.Equal(t, "only", only.Id)

	mixed := []LotteryPrizeConfig{
		{Id: "zero", Weight: 0},
		{Id: "a", Weight: 2},
		{Id: "b", Weight: 1},
		{Id: "negative", Weight: -3},
	}
	for range 64 {
		selected, err := selectPrizeByWeight(mixed)
		require.NoError(t, err)
		require.NotNil(t, selected)
		assert.Contains(t, []string{"a", "b"}, selected.Id)
		assert.Greater(t, selected.Weight, 0)
	}

	_, err = generatePrizeQuota(nil)
	require.Error(t, err)

	quota, err := generatePrizeQuota(&LotteryPrizeConfig{MinQuota: 7, MaxQuota: 7})
	require.NoError(t, err)
	assert.Equal(t, 7, quota)

	for range 64 {
		quota, err := generatePrizeQuota(&LotteryPrizeConfig{MinQuota: 10, MaxQuota: 20})
		require.NoError(t, err)
		assert.GreaterOrEqual(t, quota, 10)
		assert.LessOrEqual(t, quota, 20)
	}
	for range 16 {
		quota, err := generatePrizeQuota(&LotteryPrizeConfig{MinQuota: -5, MaxQuota: 3})
		require.NoError(t, err)
		assert.GreaterOrEqual(t, quota, 0)
		assert.LessOrEqual(t, quota, 3)
	}

	quota, err = generatePrizeQuota(&LotteryPrizeConfig{MinQuota: 5, MaxQuota: 1})
	require.NoError(t, err)
	assert.Equal(t, 5, quota)

	quota, err = generatePrizeQuota(&LotteryPrizeConfig{MinQuota: -10, MaxQuota: -5})
	require.NoError(t, err)
	assert.Equal(t, 0, quota)

	quota, err = generatePrizeQuota(&LotteryPrizeConfig{MinQuota: common.MaxQuota, MaxQuota: common.MaxQuota})
	require.NoError(t, err)
	assert.Equal(t, common.MaxQuota, quota)

	for range 16 {
		quota, err := generatePrizeQuota(&LotteryPrizeConfig{
			MinQuota: common.MaxQuota - 1,
			MaxQuota: common.MaxQuota * 2,
		})
		require.NoError(t, err)
		assert.GreaterOrEqual(t, quota, common.MaxQuota-1)
		assert.LessOrEqual(t, quota, common.MaxQuota)
	}
}

func TestUserLotteryPlayPersistenceAndDailyLimit(t *testing.T) {
	db := setupLotteryTestDB(t)
	snapshotLotterySettingForTest(t)
	setTestLotterySetting(t, LotteryTypeConfig{
		Type:       LotteryTypeWheel,
		Name:       "Lucky Wheel",
		Enabled:    true,
		UnlockMode: LotteryUnlockModeNone,
		DailyLimit: 2,
		Prizes:     []LotteryPrizeConfig{fixedTestPrize("fixed", 100)},
	})
	user := createLotteryTestUser(t, db, 101, 1000)

	first, err := UserLotteryPlay(user.Id, LotteryTypeWheel)
	require.NoError(t, err)
	require.NotNil(t, first)
	assert.True(t, first.Success)
	require.NotNil(t, first.Prize)
	assert.Equal(t, "wheel_basic_fixed", first.Prize.Id)
	assert.Equal(t, 100, first.QuotaAwarded)
	assert.Equal(t, 1100, first.CurrentQuota)
	assert.Equal(t, 1, first.Remaining)
	assert.Equal(t, CheckinTierBasic, first.CheckinTier)

	quota, err := model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 1100, quota)

	var records []LotteryRecord
	require.NoError(t, db.Where("user_id = ?", user.Id).Find(&records).Error)
	require.Len(t, records, 1)
	assert.Equal(t, user.Id, records[0].UserId)
	assert.Equal(t, LotteryTypeWheel, records[0].LotteryType)
	assert.Equal(t, "wheel_basic_fixed", records[0].PrizeId)
	assert.Equal(t, 100, records[0].QuotaAwarded)
	assert.Positive(t, records[0].CreatedAt)

	var logs []model.Log
	require.NoError(t, db.Where("user_id = ?", user.Id).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Equal(t, model.LogTypeSystem, logs[0].Type)
	assert.Contains(t, logs[0].Content, "lottery[wheel]")
	assert.Contains(t, logs[0].Content, "prize[wheel_basic_fixed]")

	second, err := UserLotteryPlay(user.Id, LotteryTypeWheel)
	require.NoError(t, err)
	require.NotNil(t, second)
	assert.Equal(t, 1200, second.CurrentQuota)
	assert.Equal(t, 0, second.Remaining)

	third, err := UserLotteryPlay(user.Id, LotteryTypeWheel)
	require.Error(t, err)
	assert.Nil(t, third)
	assert.Equal(t, "daily limit reached for this lottery type", err.Error())
	quota, err = model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	assert.Equal(t, 1200, quota)

	var recordCount int64
	require.NoError(t, db.Model(&LotteryRecord{}).Where("user_id = ?", user.Id).Count(&recordCount).Error)
	assert.EqualValues(t, 2, recordCount)
	var logCount int64
	require.NoError(t, db.Model(&model.Log{}).Where("user_id = ?", user.Id).Count(&logCount).Error)
	assert.EqualValues(t, 2, logCount)

	GetLotterySetting().Enabled = false
	disabledResult, err := UserLotteryPlay(user.Id, LotteryTypeWheel)
	require.Error(t, err)
	assert.Nil(t, disabledResult)
	assert.Equal(t, "lottery feature is not enabled", err.Error())
	GetLotterySetting().Enabled = true

	GetLotterySetting().Types[0].Enabled = false
	disabledTypeResult, err := UserLotteryPlay(user.Id, LotteryTypeWheel)
	require.Error(t, err)
	assert.Nil(t, disabledTypeResult)
	assert.Equal(t, "lottery type wheel is not enabled", err.Error())
	GetLotterySetting().Types[0].Enabled = true

	unknownResult, err := UserLotteryPlay(user.Id, "unknown")
	require.Error(t, err)
	assert.Nil(t, unknownResult)
	assert.Equal(t, "lottery type unknown not found", err.Error())

	overflowUser := createLotteryTestUser(t, db, 102, common.MaxWalletQuota)
	failedResult, err := UserLotteryPlay(overflowUser.Id, LotteryTypeWheel)
	require.Error(t, err)
	assert.Nil(t, failedResult)
	assert.Equal(t, "failed to update user quota", err.Error())
	quota, err = model.GetUserQuota(overflowUser.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.MaxWalletQuota, quota)
	var overflowRecords int64
	require.NoError(t, db.Model(&LotteryRecord{}).Where("user_id = ?", overflowUser.Id).Count(&overflowRecords).Error)
	assert.EqualValues(t, 0, overflowRecords)
	var overflowLogs int64
	require.NoError(t, db.Model(&model.Log{}).Where("user_id = ?", overflowUser.Id).Count(&overflowLogs).Error)
	assert.EqualValues(t, 0, overflowLogs)

	missingResult, err := UserLotteryPlay(999999, LotteryTypeWheel)
	require.Error(t, err)
	assert.Nil(t, missingResult)
	assert.Equal(t, "failed to update user quota", err.Error())
	var missingRecords int64
	require.NoError(t, db.Model(&LotteryRecord{}).Where("user_id = ?", 999999).Count(&missingRecords).Error)
	assert.EqualValues(t, 0, missingRecords)
}

func TestLotteryUnlockModes(t *testing.T) {
	t.Run("total lottery", func(t *testing.T) {
		db := setupLotteryTestDB(t)
		snapshotLotterySettingForTest(t)
		setTestLotterySetting(t, LotteryTypeConfig{
			Type:        LotteryTypeScratch,
			Name:        "Scratch",
			Enabled:     true,
			UnlockMode:  LotteryUnlockModeTotalLottery,
			UnlockValue: 2,
			DailyLimit:  5,
			Prizes:      []LotteryPrizeConfig{fixedTestPrize("p", 10)},
		})
		user := createLotteryTestUser(t, db, 201, 0)

		result, err := UserLotteryPlay(user.Id, LotteryTypeScratch)
		require.Error(t, err)
		assert.Nil(t, result)
		assert.Equal(t, "unlock requires 2 total lottery plays, you have 0", err.Error())

		for i := range 2 {
			require.NoError(t, db.Create(&LotteryRecord{
				UserId:       user.Id,
				LotteryType:  LotteryTypeWheel,
				PrizeId:      fmt.Sprintf("seed_%d", i),
				QuotaAwarded: 0,
				CreatedAt:    time.Now().Unix(),
			}).Error)
		}
		result, err = UserLotteryPlay(user.Id, LotteryTypeScratch)
		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Equal(t, 10, result.QuotaAwarded)
		assert.Equal(t, 4, result.Remaining)
	})

	t.Run("total checkins fallback provider", func(t *testing.T) {
		db := setupLotteryTestDB(t)
		snapshotLotterySettingForTest(t)
		setTestLotterySetting(t, LotteryTypeConfig{
			Type:        LotteryTypeEgg,
			Name:        "Egg",
			Enabled:     true,
			UnlockMode:  LotteryUnlockModeTotalCheckins,
			UnlockValue: 2,
			DailyLimit:  2,
			Prizes:      []LotteryPrizeConfig{fixedTestPrize("p", 10)},
		})
		user := createLotteryTestUser(t, db, 202, 0)
		require.NoError(t, db.Create(&model.Checkin{
			UserId:       user.Id,
			CheckinDate:  "2026-01-01",
			QuotaAwarded: 1,
			CreatedAt:    1,
		}).Error)

		result, err := UserLotteryPlay(user.Id, LotteryTypeEgg)
		require.Error(t, err)
		assert.Nil(t, result)
		assert.Equal(t, "unlock requires 2 total check-ins, you have 1", err.Error())

		require.NoError(t, db.Create(&model.Checkin{
			UserId:       user.Id,
			CheckinDate:  "2026-01-02",
			QuotaAwarded: 1,
			CreatedAt:    2,
		}).Error)
		result, err = UserLotteryPlay(user.Id, LotteryTypeEgg)
		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Equal(t, 10, result.QuotaAwarded)
	})

	t.Run("balance quota", func(t *testing.T) {
		db := setupLotteryTestDB(t)
		snapshotLotterySettingForTest(t)
		setTestLotterySetting(t, LotteryTypeConfig{
			Type:        LotteryTypeShake,
			Name:        "Shake",
			Enabled:     true,
			UnlockMode:  LotteryUnlockModeBalanceQuota,
			UnlockValue: 1000,
			DailyLimit:  2,
			Prizes:      []LotteryPrizeConfig{fixedTestPrize("p", 10)},
		})
		user := createLotteryTestUser(t, db, 203, 500)

		result, err := UserLotteryPlay(user.Id, LotteryTypeShake)
		require.Error(t, err)
		assert.Nil(t, result)
		assert.Equal(t, fmt.Sprintf("unlock requires %s account balance, you have %s",
			logger.LogQuota(1000), logger.LogQuota(500)), err.Error())

		require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 1000).Error)
		result, err = UserLotteryPlay(user.Id, LotteryTypeShake)
		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Equal(t, 10, result.QuotaAwarded)
		assert.Equal(t, 1010, result.CurrentQuota)
	})

	t.Run("streak days progress", func(t *testing.T) {
		db := setupLotteryTestDB(t)
		snapshotLotterySettingForTest(t)
		setTestLotterySetting(t, LotteryTypeConfig{
			Type:        LotteryTypeWheel,
			Name:        "Lucky Wheel",
			Enabled:     true,
			UnlockMode:  LotteryUnlockModeStreakDays,
			UnlockValue: 3,
			DailyLimit:  2,
			Prizes:      []LotteryPrizeConfig{fixedTestPrize("p", 10)},
		})
		user := createLotteryTestUser(t, db, 204, 0)
		provider := &fakeCheckinProvider{
			progress: func(int) (int, bool, error) {
				return 2, false, nil
			},
		}
		SetCheckinProvider(provider)

		result, err := UserLotteryPlay(user.Id, LotteryTypeWheel)
		require.Error(t, err)
		assert.Nil(t, result)
		assert.Equal(t, "unlock requires 3 consecutive valid check-ins, your current streak is 2", err.Error())

		provider.progress = func(int) (int, bool, error) {
			return 0, true, nil
		}
		result, err = UserLotteryPlay(user.Id, LotteryTypeWheel)
		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Equal(t, 10, result.QuotaAwarded)
		assert.Equal(t, CheckinTierBasic, result.CheckinTier)
	})

	t.Run("time limited window", func(t *testing.T) {
		db := setupLotteryTestDB(t)
		snapshotLotterySettingForTest(t)
		now := time.Now().Unix()
		setTestLotterySetting(t, LotteryTypeConfig{
			Type:          LotteryTypeEgg,
			Name:          "Egg",
			Enabled:       true,
			UnlockMode:    LotteryUnlockModeNone,
			DailyLimit:    5,
			IsTimeLimited: true,
			StartTime:     now + 3600,
			EndTime:       now + 7200,
			Prizes:        []LotteryPrizeConfig{fixedTestPrize("p", 10)},
		})
		user := createLotteryTestUser(t, db, 205, 0)

		result, err := UserLotteryPlay(user.Id, LotteryTypeEgg)
		require.Error(t, err)
		assert.Nil(t, result)
		assert.Equal(t, "lottery event has not started yet", err.Error())

		GetLotterySetting().Types[0].StartTime = now - 7200
		GetLotterySetting().Types[0].EndTime = now - 3600
		result, err = UserLotteryPlay(user.Id, LotteryTypeEgg)
		require.Error(t, err)
		assert.Nil(t, result)
		assert.Equal(t, "lottery event has ended", err.Error())

		GetLotterySetting().Types[0].StartTime = now - 60
		GetLotterySetting().Types[0].EndTime = now + 3600
		result, err = UserLotteryPlay(user.Id, LotteryTypeEgg)
		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Equal(t, 10, result.QuotaAwarded)
	})
}

func TestIndependentWheelBalanceDegradationAndProviderMapping(t *testing.T) {
	t.Run("wheel qualifies through balance tier", func(t *testing.T) {
		db := setupLotteryTestDB(t)
		snapshotLotterySettingForTest(t)
		setTestLotterySetting(t, LotteryTypeConfig{
			Type:        LotteryTypeWheel,
			Name:        "Lucky Wheel",
			Enabled:     true,
			UnlockMode:  LotteryUnlockModeStreakDays,
			UnlockValue: 3,
			DailyLimit:  3,
			Prizes:      []LotteryPrizeConfig{fixedTestPrize("fixed", 10)},
		})
		user := createLotteryTestUser(t, db, 301, 100)
		SetCheckinProvider(&fakeCheckinProvider{
			resolveTier: func(int) (string, string, error) {
				return "", "签到资格暂不可用", nil
			},
			resolveEligibility: func(int) (string, string, int, error) {
				return "none", "当前余额已超过签到余额上限", 0, nil
			},
			resolveBalanceTier: func(int) (string, bool, error) {
				return CheckinTierMedium, true, nil
			},
			progress: func(int) (int, bool, error) {
				return 3, true, nil
			},
		})

		status, err := GetUserLotteryStatus(user.Id)
		require.NoError(t, err)
		require.NotNil(t, status)
		assert.Equal(t, "none", status.CheckinTier)
		assert.False(t, status.CheckinEligible)
		require.Len(t, status.Types, 1)
		wheel := status.Types[0]
		assert.True(t, wheel.IsUnlocked)
		assert.Equal(t, 3, wheel.UnlockCurrentValue)
		require.NotEmpty(t, wheel.Prizes)
		assert.Equal(t, "wheel_medium_fixed", wheel.Prizes[0].Id)

		result, err := UserLotteryPlay(user.Id, LotteryTypeWheel)
		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Equal(t, CheckinTierMedium, result.CheckinTier)
		require.NotNil(t, result.Prize)
		assert.Equal(t, "wheel_medium_fixed", result.Prize.Id)
		assert.Equal(t, 10, result.QuotaAwarded)
	})

	t.Run("wheel streak unlocked but balance not qualified", func(t *testing.T) {
		db := setupLotteryTestDB(t)
		snapshotLotterySettingForTest(t)
		setTestLotterySetting(t, LotteryTypeConfig{
			Type:        LotteryTypeWheel,
			Name:        "Lucky Wheel",
			Enabled:     true,
			UnlockMode:  LotteryUnlockModeStreakDays,
			UnlockValue: 3,
			DailyLimit:  3,
			Prizes:      []LotteryPrizeConfig{fixedTestPrize("fixed", 10)},
		})
		user := createLotteryTestUser(t, db, 302, 100)
		SetCheckinProvider(&fakeCheckinProvider{
			resolveTier: func(int) (string, string, error) {
				return "", "当前签到资格不可用", nil
			},
			resolveEligibility: func(int) (string, string, int, error) {
				return "none", "", 5000, nil
			},
			resolveBalanceTier: func(int) (string, bool, error) {
				return CheckinTierBasic, false, nil
			},
			progress: func(int) (int, bool, error) {
				return 3, true, nil
			},
		})
		expectedReason := fmt.Sprintf("余额不足：当前余额 %s，达到 %s 后可参与 %s",
			logger.LogQuota(100), logger.LogQuota(5000), "Lucky Wheel")

		status, err := GetUserLotteryStatus(user.Id)
		require.NoError(t, err)
		require.NotNil(t, status)
		require.Len(t, status.Types, 1)
		wheel := status.Types[0]
		assert.False(t, wheel.IsUnlocked)
		assert.Equal(t, expectedReason, wheel.LockReason)

		result, err := UserLotteryPlay(user.Id, LotteryTypeWheel)
		require.Error(t, err)
		assert.Nil(t, result)
		assert.Equal(t, expectedReason, err.Error())

		var records int64
		require.NoError(t, db.Model(&LotteryRecord{}).Where("user_id = ?", user.Id).Count(&records).Error)
		assert.EqualValues(t, 0, records)
	})

	t.Run("wheel fallback keeps strict lock error when eligibility fails", func(t *testing.T) {
		db := setupLotteryTestDB(t)
		snapshotLotterySettingForTest(t)
		setTestLotterySetting(t, LotteryTypeConfig{
			Type:        LotteryTypeWheel,
			Name:        "Lucky Wheel",
			Enabled:     true,
			UnlockMode:  LotteryUnlockModeStreakDays,
			UnlockValue: 3,
			DailyLimit:  3,
			Prizes:      []LotteryPrizeConfig{fixedTestPrize("fixed", 10)},
		})
		user := createLotteryTestUser(t, db, 303, 100)
		SetCheckinProvider(&fakeCheckinProvider{
			resolveTier: func(int) (string, string, error) {
				return "", "签到锁定原因", nil
			},
			resolveEligibility: func(int) (string, string, int, error) {
				return "", "", 0, errors.New("eligibility unavailable")
			},
			resolveBalanceTier: func(int) (string, bool, error) {
				return "", false, nil
			},
			progress: func(int) (int, bool, error) {
				return 3, true, nil
			},
		})

		result, err := UserLotteryPlay(user.Id, LotteryTypeWheel)
		require.Error(t, err)
		assert.Nil(t, result)
		assert.Equal(t, "签到锁定原因", err.Error())
	})

	t.Run("non wheel keeps checkin lock and skips balance fallback", func(t *testing.T) {
		db := setupLotteryTestDB(t)
		snapshotLotterySettingForTest(t)
		setTestLotterySetting(t, LotteryTypeConfig{
			Type:       LotteryTypeScratch,
			Name:       "Scratch",
			Enabled:    true,
			UnlockMode: LotteryUnlockModeNone,
			DailyLimit: 2,
			Prizes:     []LotteryPrizeConfig{fixedTestPrize("fixed", 10)},
		})
		user := createLotteryTestUser(t, db, 304, 100)
		balanceCalls := 0
		SetCheckinProvider(&fakeCheckinProvider{
			resolveTier: func(int) (string, string, error) {
				return "", "仅签到用户可参与", nil
			},
			resolveEligibility: func(int) (string, string, int, error) {
				return "none", "仅签到用户可参与", 0, nil
			},
			resolveBalanceTier: func(int) (string, bool, error) {
				balanceCalls++
				return CheckinTierMedium, true, nil
			},
		})

		result, err := UserLotteryPlay(user.Id, LotteryTypeScratch)
		require.Error(t, err)
		assert.Nil(t, result)
		assert.Equal(t, "仅签到用户可参与", err.Error())
		assert.Equal(t, 0, balanceCalls)

		status, err := GetUserLotteryStatus(user.Id)
		require.NoError(t, err)
		require.NotNil(t, status)
		assert.Equal(t, "none", status.CheckinTier)
		assert.False(t, status.CheckinEligible)
		require.Len(t, status.Types, 1)
		assert.False(t, status.Types[0].IsUnlocked)
		assert.Equal(t, "仅签到用户可参与", status.Types[0].LockReason)
		assert.Equal(t, 0, balanceCalls)
	})

	t.Run("tier mapping and provider errors", func(t *testing.T) {
		db := setupLotteryTestDB(t)
		snapshotLotterySettingForTest(t)
		setTestLotterySetting(t, LotteryTypeConfig{
			Type:       LotteryTypeScratch,
			Name:       "Scratch",
			Enabled:    true,
			UnlockMode: LotteryUnlockModeNone,
			DailyLimit: 10,
			Prizes:     []LotteryPrizeConfig{fixedTestPrize("fixed", 10)},
		})
		user := createLotteryTestUser(t, db, 305, 0)

		SetCheckinProvider(&fakeCheckinProvider{
			resolveTier: func(int) (string, string, error) {
				return "", "", nil
			},
			resolveEligibility: func(int) (string, string, int, error) {
				return "", "", 0, nil
			},
		})
		result, err := UserLotteryPlay(user.Id, LotteryTypeScratch)
		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Equal(t, CheckinTierBasic, result.CheckinTier)

		SetCheckinProvider(&fakeCheckinProvider{
			resolveTier: func(int) (string, string, error) {
				return "none", "", nil
			},
		})
		result, err = UserLotteryPlay(user.Id, LotteryTypeScratch)
		require.Error(t, err)
		assert.Nil(t, result)
		assert.Equal(t, "当前签到资格不可用", err.Error())

		SetCheckinProvider(&fakeCheckinProvider{
			resolveTier: func(int) (string, string, error) {
				return "vip", "", nil
			},
		})
		result, err = UserLotteryPlay(user.Id, LotteryTypeScratch)
		require.NoError(t, err)
		require.NotNil(t, result)
		assert.Equal(t, CheckinTierMedium, result.CheckinTier)
		assert.Equal(t, "scratch_medium_fixed", result.Prize.Id)

		SetCheckinProvider(&fakeCheckinProvider{
			resolveTier: func(int) (string, string, error) {
				return "", "", errors.New("provider unavailable")
			},
		})
		result, err = UserLotteryPlay(user.Id, LotteryTypeScratch)
		require.Error(t, err)
		assert.Nil(t, result)
		assert.Equal(t, "provider unavailable", err.Error())

		SetCheckinProvider(&fakeCheckinProvider{
			progress: func(int) (int, bool, error) {
				return 0, false, errors.New("progress unavailable")
			},
		})
		streakUser := createLotteryTestUser(t, db, 306, 0)
		setTestLotterySetting(t, LotteryTypeConfig{
			Type:        LotteryTypeWheel,
			Name:        "Lucky Wheel",
			Enabled:     true,
			UnlockMode:  LotteryUnlockModeStreakDays,
			UnlockValue: 3,
			DailyLimit:  3,
			Prizes:      []LotteryPrizeConfig{fixedTestPrize("fixed", 10)},
		})
		result, err = UserLotteryPlay(streakUser.Id, LotteryTypeWheel)
		require.Error(t, err)
		assert.Nil(t, result)
		assert.Equal(t, "failed to check unlock requirement", err.Error())
	})
}

func TestLotteryStatusAndHistory(t *testing.T) {
	db := setupLotteryTestDB(t)
	snapshotLotterySettingForTest(t)
	setTestLotterySetting(t,
		LotteryTypeConfig{
			Type:       LotteryTypeWheel,
			Name:       "Lucky Wheel",
			Enabled:    true,
			UnlockMode: LotteryUnlockModeNone,
			DailyLimit: 3,
			Prizes:     []LotteryPrizeConfig{fixedTestPrize("fixed", 10)},
		},
		LotteryTypeConfig{
			Type:        LotteryTypeScratch,
			Name:        "Scratch",
			Enabled:     true,
			UnlockMode:  LotteryUnlockModeTotalCheckins,
			UnlockValue: 2,
			DailyLimit:  5,
			Prizes:      []LotteryPrizeConfig{fixedTestPrize("fixed", 10)},
		},
	)
	SetCheckinProvider(&fakeCheckinProvider{
		resolveEligibility: func(int) (string, string, int, error) {
			return CheckinTierMedium, "", 0, nil
		},
		resolveTier: func(int) (string, string, error) {
			return CheckinTierMedium, "", nil
		},
		resolveBalanceTier: func(int) (string, bool, error) {
			return CheckinTierBasic, true, nil
		},
		progress: func(int) (int, bool, error) {
			return 7, false, nil
		},
		totalCheckins: func(int) (int64, error) {
			return 2, nil
		},
	})
	user := createLotteryTestUser(t, db, 401, 0)

	status, err := GetUserLotteryStatus(user.Id)
	require.NoError(t, err)
	require.NotNil(t, status)
	assert.True(t, status.Enabled)
	assert.Equal(t, CheckinTierMedium, status.CheckinTier)
	assert.True(t, status.CheckinEligible)
	assert.Empty(t, status.CheckinLockReason)
	assert.EqualValues(t, 0, status.TotalPlays)
	assert.EqualValues(t, 0, status.TotalQuota)
	require.Len(t, status.Types, 2)
	wheel := status.Types[0]
	scratch := status.Types[1]
	assert.Equal(t, LotteryTypeWheel, wheel.Type)
	assert.True(t, wheel.IsUnlocked)
	assert.Equal(t, 3, wheel.Remaining)
	require.NotEmpty(t, wheel.Prizes)
	assert.Equal(t, "wheel_medium_fixed", wheel.Prizes[0].Id)
	assert.Equal(t, LotteryTypeScratch, scratch.Type)
	assert.True(t, scratch.IsUnlocked)
	assert.Equal(t, 5, scratch.Remaining)
	require.NotEmpty(t, scratch.Prizes)
	assert.Equal(t, "scratch_medium_fixed", scratch.Prizes[0].Id)

	result, err := UserLotteryPlay(user.Id, LotteryTypeWheel)
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, CheckinTierMedium, result.CheckinTier)
	require.NotNil(t, result.Prize)
	assert.Equal(t, "wheel_medium_fixed", result.Prize.Id)
	assert.Equal(t, 10, result.QuotaAwarded)

	status, err = GetUserLotteryStatus(user.Id)
	require.NoError(t, err)
	assert.EqualValues(t, 1, status.TotalPlays)
	assert.EqualValues(t, 10, status.TotalQuota)
	assert.Equal(t, 2, status.Types[0].Remaining)

	GetLotterySetting().Enabled = false
	disabledStatus, err := GetUserLotteryStatus(user.Id)
	require.NoError(t, err)
	require.NotNil(t, disabledStatus)
	assert.False(t, disabledStatus.Enabled)
	assert.Nil(t, disabledStatus.Types)
	GetLotterySetting().Enabled = true

	historyUser := createLotteryTestUser(t, db, 402, 0)
	historyRecords := []LotteryRecord{
		{UserId: historyUser.Id, LotteryType: LotteryTypeWheel, PrizeId: "old", QuotaAwarded: 1, CreatedAt: 1000},
		{UserId: historyUser.Id, LotteryType: LotteryTypeWheel, PrizeId: "mid", QuotaAwarded: 2, CreatedAt: 2000},
		{UserId: historyUser.Id, LotteryType: LotteryTypeScratch, PrizeId: "new", QuotaAwarded: 3, CreatedAt: 3000},
	}
	for i := range historyRecords {
		require.NoError(t, db.Create(&historyRecords[i]).Error)
	}

	records, total, err := GetUserLotteryHistory(historyUser.Id, "", 1, 2)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	require.Len(t, records, 2)
	assert.Equal(t, "new", records[0].PrizeId)
	assert.Equal(t, "mid", records[1].PrizeId)

	records, total, err = GetUserLotteryHistory(historyUser.Id, "", 2, 2)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	require.Len(t, records, 1)
	assert.Equal(t, "old", records[0].PrizeId)

	records, total, err = GetUserLotteryHistory(historyUser.Id, LotteryTypeWheel, 1, 20)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
	require.Len(t, records, 2)
	assert.Equal(t, "mid", records[0].PrizeId)
	assert.Equal(t, "old", records[1].PrizeId)

	records, total, err = GetUserLotteryHistory(historyUser.Id, LotteryTypeEgg, 1, 20)
	require.NoError(t, err)
	assert.EqualValues(t, 0, total)
	assert.Empty(t, records)
}

func TestLotteryHandlersAndRoutes(t *testing.T) {
	db := setupLotteryTestDB(t)
	snapshotLotterySettingForTest(t)

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	module := New()
	assert.Equal(t, "lottery", module.Name())
	models := module.Models()
	require.Len(t, models, 1)
	assert.IsType(t, &LotteryRecord{}, models[0])
	module.RegisterConfig()
	assert.Same(t, GetLotterySetting(), config.GlobalConfig.Get("lottery_setting"))
	require.NoError(t, db.AutoMigrate(module.Models()...))
	require.NoError(t, db.AutoMigrate(module.Models()...))
	assert.True(t, db.Migrator().HasTable(&LotteryRecord{}))

	module.RegisterAPIRoutes(engine.Group("/api"))
	routes := make(map[string]bool, len(engine.Routes()))
	for _, route := range engine.Routes() {
		routes[route.Method+" "+route.Path] = true
	}
	assert.Equal(t, map[string]bool{
		"GET /api/user/lottery/status":      true,
		"POST /api/user/lottery/play/:type": true,
		"GET /api/user/lottery/history":     true,
	}, routes)

	GetLotterySetting().Enabled = false
	disabledHandlers := []struct {
		method    string
		target    string
		paramType string
		handler   gin.HandlerFunc
	}{
		{method: http.MethodGet, target: "/api/user/lottery/status", handler: GetLotteryStatus},
		{method: http.MethodPost, target: "/api/user/lottery/play/wheel", paramType: LotteryTypeWheel, handler: DoLotteryPlay},
		{method: http.MethodGet, target: "/api/user/lottery/history", handler: GetLotteryHistory},
	}
	for _, tc := range disabledHandlers {
		recorder := callLotteryHandler(t, tc.method, tc.target, tc.paramType, 0, tc.handler)
		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.JSONEq(t, `{"success":false,"message":"lottery feature is not enabled"}`, recorder.Body.String())
	}

	setTestLotterySetting(t, LotteryTypeConfig{
		Type:       LotteryTypeWheel,
		Name:       "Lucky Wheel",
		Enabled:    true,
		UnlockMode: LotteryUnlockModeNone,
		DailyLimit: 2,
		Prizes:     []LotteryPrizeConfig{fixedTestPrize("fixed", 10)},
	})
	user := createLotteryTestUser(t, db, 501, 500)

	recorder := callLotteryHandler(t, http.MethodGet, "/api/user/lottery/status", "", user.Id, GetLotteryStatus)
	assert.Equal(t, http.StatusOK, recorder.Code)
	var statusResponse struct {
		Success bool                  `json:"success"`
		Data    LotteryStatusResponse `json:"data"`
	}
	require.NoError(t, common.UnmarshalJsonStr(recorder.Body.String(), &statusResponse))
	assert.True(t, statusResponse.Success)
	assert.True(t, statusResponse.Data.Enabled)
	require.Len(t, statusResponse.Data.Types, 1)
	assert.True(t, statusResponse.Data.Types[0].IsUnlocked)
	assert.Equal(t, 2, statusResponse.Data.Types[0].Remaining)
	require.NotEmpty(t, statusResponse.Data.Types[0].Prizes)
	assert.Equal(t, "wheel_basic_fixed", statusResponse.Data.Types[0].Prizes[0].Id)

	recorder = callLotteryHandler(t, http.MethodPost, "/api/user/lottery/play", "", user.Id, DoLotteryPlay)
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.JSONEq(t, `{"success":false,"message":"lottery type is required"}`, recorder.Body.String())

	recorder = callLotteryHandler(t, http.MethodPost, "/api/user/lottery/play/wheel", LotteryTypeWheel, user.Id, DoLotteryPlay)
	assert.Equal(t, http.StatusOK, recorder.Code)
	var playResponse struct {
		Success bool                `json:"success"`
		Message string              `json:"message"`
		Data    LotteryPlayResponse `json:"data"`
	}
	require.NoError(t, common.UnmarshalJsonStr(recorder.Body.String(), &playResponse))
	assert.True(t, playResponse.Success)
	assert.Equal(t, "lottery play successful", playResponse.Message)
	assert.True(t, playResponse.Data.Success)
	assert.Equal(t, 10, playResponse.Data.QuotaAwarded)
	assert.Equal(t, 510, playResponse.Data.CurrentQuota)
	assert.Equal(t, 1, playResponse.Data.Remaining)
	require.NotNil(t, playResponse.Data.Prize)
	assert.Equal(t, "wheel_basic_fixed", playResponse.Data.Prize.Id)
	assert.Equal(t, CheckinTierBasic, playResponse.Data.CheckinTier)

	recorder = callLotteryHandler(t, http.MethodPost, "/api/user/lottery/play/wheel", LotteryTypeWheel, user.Id, DoLotteryPlay)
	require.NoError(t, common.UnmarshalJsonStr(recorder.Body.String(), &playResponse))
	assert.True(t, playResponse.Success)
	assert.Equal(t, 0, playResponse.Data.Remaining)

	recorder = callLotteryHandler(t, http.MethodPost, "/api/user/lottery/play/wheel", LotteryTypeWheel, user.Id, DoLotteryPlay)
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.JSONEq(t, `{"success":false,"message":"daily limit reached for this lottery type"}`, recorder.Body.String())

	recorder = callLotteryHandler(t, http.MethodGet, "/api/user/lottery/history?type=wheel&page=1&page_size=10", "", user.Id, GetLotteryHistory)
	assert.Equal(t, http.StatusOK, recorder.Code)
	var historyResponse struct {
		Success bool `json:"success"`
		Data    struct {
			Records  []LotteryRecord `json:"records"`
			Total    int64           `json:"total"`
			Page     int             `json:"page"`
			PageSize int             `json:"page_size"`
		} `json:"data"`
	}
	require.NoError(t, common.UnmarshalJsonStr(recorder.Body.String(), &historyResponse))
	assert.True(t, historyResponse.Success)
	assert.EqualValues(t, 2, historyResponse.Data.Total)
	require.Len(t, historyResponse.Data.Records, 2)
	assert.Equal(t, 1, historyResponse.Data.Page)
	assert.Equal(t, 10, historyResponse.Data.PageSize)

	recorder = callLotteryHandler(t, http.MethodGet, "/api/user/lottery/history?page=0&page_size=1000", "", user.Id, GetLotteryHistory)
	require.NoError(t, common.UnmarshalJsonStr(recorder.Body.String(), &historyResponse))
	assert.True(t, historyResponse.Success)
	assert.Equal(t, 1, historyResponse.Data.Page)
	assert.Equal(t, 20, historyResponse.Data.PageSize)
	assert.EqualValues(t, 2, historyResponse.Data.Total)

	GetLotterySetting().Enabled = false
	recorder = callLotteryHandler(t, http.MethodGet, "/api/user/lottery/status", "", user.Id, GetLotteryStatus)
	assert.True(t, strings.Contains(recorder.Body.String(), `"success":false`))
}
