package invite

import (
	"context"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type inviteTestDB struct {
	main *gorm.DB
	log  *gorm.DB
}

func setupInviteTestDB(t *testing.T, separateLogDB bool) inviteTestDB {
	t.Helper()
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousSetting := *GetAffiliateRebateSetting()
	previousErrorWriter := gin.DefaultErrorWriter
	previousRedisEnabled := common.RedisEnabled

	gin.DefaultErrorWriter = io.Discard
	common.RedisEnabled = false
	dir := t.TempDir()
	mainDB, err := gorm.Open(sqlite.Open(filepath.Join(dir, "main.db")), &gorm.Config{})
	require.NoError(t, err)
	mainSQL, err := mainDB.DB()
	require.NoError(t, err)
	mainSQL.SetMaxOpenConns(1)

	logDB := mainDB
	if separateLogDB {
		logDB, err = gorm.Open(sqlite.Open(filepath.Join(dir, "logs.db")), &gorm.Config{})
		require.NoError(t, err)
		logSQL, sqlErr := logDB.DB()
		require.NoError(t, sqlErr)
		logSQL.SetMaxOpenConns(1)
		require.NoError(t, logDB.AutoMigrate(&model.Log{}))
	}
	require.NoError(t, mainDB.AutoMigrate(
		&model.User{},
		&model.TopUp{},
		&model.Redemption{},
		&model.Log{},
		&model.SystemTask{},
		&model.SystemTaskLock{},
		&AffiliateRebateLedger{},
		&AffiliateRebatePendingTopup{},
		&AffiliateRebateConsumeReceipt{},
		&InviteCursor{},
	))

	model.DB, model.LOG_DB = mainDB, logDB
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	*GetAffiliateRebateSetting() = AffiliateRebateSetting{
		Enabled:                       true,
		Ratio:                         0.05,
		MinTopupQuota:                 0,
		RequiredConsumeRatio:          0.5,
		MaxRewardCountPerInvitee:      5,
		MaxRewardedInviteesPerInviter: 0,
	}
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		*GetAffiliateRebateSetting() = previousSetting
		gin.DefaultErrorWriter = previousErrorWriter
		common.RedisEnabled = previousRedisEnabled
		_ = mainSQL.Close()
		if separateLogDB {
			if logSQL, err := logDB.DB(); err == nil {
				_ = logSQL.Close()
			}
		}
	})
	return inviteTestDB{main: mainDB, log: logDB}
}

func createInviteTestUsers(t *testing.T, db *gorm.DB) (model.User, model.User) {
	t.Helper()
	inviter := model.User{Username: "inviter", Password: "password123", AffCode: "INVITER"}
	require.NoError(t, db.Create(&inviter).Error)
	invitee := model.User{Username: "invitee", Password: "password123", AffCode: "INVITEE", InviterId: inviter.Id}
	require.NoError(t, db.Create(&invitee).Error)
	return inviter, invitee
}

func loadInviteTestUser(t *testing.T, db *gorm.DB, id int) model.User {
	t.Helper()
	var user model.User
	require.NoError(t, db.First(&user, id).Error)
	return user
}

func claimInviteSettleTask(t *testing.T, taskType string, runnerID string) *model.SystemTask {
	t.Helper()
	task, err := model.CreateSystemTask(taskType, nil, nil)
	require.NoError(t, err)
	claimed, ok, err := model.ClaimSystemTask(task.ID, taskType, runnerID, common.GetTimestamp()+3600)
	require.NoError(t, err)
	require.True(t, ok)
	return claimed
}

func loadInviteSettleTask(t *testing.T, taskID string) *model.SystemTask {
	t.Helper()
	task, err := model.GetSystemTaskByTaskID(taskID)
	require.NoError(t, err)
	require.NotNil(t, task)
	return task
}

func decodeInviteSettleResult(t *testing.T, task *model.SystemTask) SettleResult {
	t.Helper()
	var result SettleResult
	require.NoError(t, common.UnmarshalJsonStr(task.Result, &result))
	return result
}

func readInviteCursor(t *testing.T, db *gorm.DB, name string) int64 {
	t.Helper()
	var cursor InviteCursor
	require.NoError(t, db.Where("name = ?", name).Take(&cursor).Error)
	return cursor.Value
}

func TestAffiliateRebateSettingDefaultsAndNormalize(t *testing.T) {
	original := *GetAffiliateRebateSetting()
	t.Cleanup(func() { *GetAffiliateRebateSetting() = original })

	setting := GetAffiliateRebateSetting()
	assert.True(t, setting.Enabled)
	assert.Equal(t, 0.05, setting.Ratio)
	assert.Equal(t, int(10*common.QuotaPerUnit), setting.MinTopupQuota)
	assert.Equal(t, 0.5, setting.RequiredConsumeRatio)
	assert.Equal(t, 5, setting.MaxRewardCountPerInvitee)
	assert.Equal(t, 0, setting.MaxRewardedInviteesPerInviter)

	New().RegisterConfig()
	assert.Same(t, setting, config.GlobalConfig.Get("affiliate_rebate_setting"))

	configMap, err := config.ConfigToMap(setting)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"enabled":                           "true",
		"ratio":                             "0.05",
		"min_topup_quota":                   strconv.Itoa(int(10 * common.QuotaPerUnit)),
		"required_consume_ratio":            "0.5",
		"max_reward_count_per_invitee":      "5",
		"max_rewarded_invitees_per_inviter": "0",
	}, configMap)

	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"affiliate_rebate_setting.enabled":                           "false",
		"affiliate_rebate_setting.ratio":                             "0.1",
		"affiliate_rebate_setting.min_topup_quota":                   "123",
		"affiliate_rebate_setting.required_consume_ratio":            "1.5",
		"affiliate_rebate_setting.max_reward_count_per_invitee":      "2",
		"affiliate_rebate_setting.max_rewarded_invitees_per_inviter": "7",
	}))
	assert.False(t, setting.Enabled)
	assert.Equal(t, 0.1, setting.Ratio)
	assert.Equal(t, 123, setting.MinTopupQuota)
	assert.Equal(t, 1.5, setting.RequiredConsumeRatio)
	assert.Equal(t, 2, setting.MaxRewardCountPerInvitee)
	assert.Equal(t, 7, setting.MaxRewardedInviteesPerInviter)

	cfg, enabled, err := normalizeAffiliateRebateSetting(&AffiliateRebateSetting{
		Enabled:                       true,
		Ratio:                         0.05,
		MinTopupQuota:                 100,
		RequiredConsumeRatio:          0.5,
		MaxRewardCountPerInvitee:      3,
		MaxRewardedInviteesPerInviter: 2,
	})
	require.NoError(t, err)
	assert.True(t, enabled)
	assert.Equal(t, 0.05, cfg.ratio)
	assert.Equal(t, 100, cfg.minTopupQuota)
	assert.Equal(t, 0.5, cfg.requiredConsumeRatio)
	assert.Equal(t, rebateCaps{maxRewardCountPerInvitee: 3, maxRewardedInviteesPerInviter: 2}, cfg.caps)

	_, enabled, err = normalizeAffiliateRebateSetting(nil)
	require.NoError(t, err)
	assert.False(t, enabled)

	_, enabled, err = normalizeAffiliateRebateSetting(&AffiliateRebateSetting{
		Enabled:              false,
		Ratio:                0.05,
		RequiredConsumeRatio: math.NaN(),
	})
	require.NoError(t, err)
	assert.False(t, enabled)

	for _, ratio := range []float64{0, -0.1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		_, enabled, err = normalizeAffiliateRebateSetting(&AffiliateRebateSetting{
			Enabled:              true,
			Ratio:                ratio,
			RequiredConsumeRatio: 0.5,
		})
		require.NoError(t, err)
		assert.False(t, enabled)
	}
	for _, ratio := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		_, enabled, err = normalizeAffiliateRebateSetting(&AffiliateRebateSetting{
			Enabled:              true,
			Ratio:                0.05,
			RequiredConsumeRatio: ratio,
		})
		require.Error(t, err)
		assert.False(t, enabled)
	}

	for _, tc := range []struct {
		input float64
		want  float64
	}{
		{input: -0.5, want: 0},
		{input: 1.5, want: 1},
		{input: 0.25, want: 0.25},
	} {
		cfg, enabled, err = normalizeAffiliateRebateSetting(&AffiliateRebateSetting{
			Enabled:              true,
			Ratio:                0.05,
			RequiredConsumeRatio: tc.input,
		})
		require.NoError(t, err)
		assert.True(t, enabled)
		assert.Equal(t, tc.want, cfg.requiredConsumeRatio)
	}
}

func TestInviteModuleModelsAndTableNames(t *testing.T) {
	module := New()
	assert.Equal(t, "invite", module.Name())
	assert.Equal(t, "affiliate_rebate_ledgers", (AffiliateRebateLedger{}).TableName())
	assert.Equal(t, "affiliate_rebate_pending_topups", (AffiliateRebatePendingTopup{}).TableName())
	assert.Equal(t, "affiliate_rebate_consume_receipts", (AffiliateRebateConsumeReceipt{}).TableName())
	assert.Equal(t, "ext_invite_cursors", (InviteCursor{}).TableName())
	require.Len(t, module.Models(), 4)

	stop, err := module.StartJobs(context.Background())
	require.NoError(t, err)
	assert.Nil(t, stop)

	db := setupInviteTestDB(t, false)
	for range 2 {
		require.NoError(t, db.main.AutoMigrate(module.Models()...))
	}
	assert.True(t, db.main.Migrator().HasIndex(&AffiliateRebateLedger{}, "idx_affiliate_rebate_source"))
	assert.True(t, db.main.Migrator().HasIndex(&AffiliateRebatePendingTopup{}, "idx_affiliate_rebate_pending_source"))
	assert.True(t, db.main.Migrator().HasColumn(&AffiliateRebateLedger{}, "ratio_snapshot"))
	assert.True(t, db.main.Migrator().HasColumn(&AffiliateRebatePendingTopup{}, "required_consume_snapshot"))
	assert.True(t, db.main.Migrator().HasColumn(&AffiliateRebateConsumeReceipt{}, "event_id"))
	assert.True(t, db.main.Migrator().HasColumn(&InviteCursor{}, "updated_at"))
}

func TestRegisterAffiliateRebateTopupSkipsIneligible(t *testing.T) {
	db := setupInviteTestDB(t, false)
	inviter, invitee := createInviteTestUsers(t, db.main)
	loner := model.User{Username: "loner", Password: "password123", AffCode: "LONER"}
	require.NoError(t, db.main.Create(&loner).Error)
	selfInvitee := model.User{Username: "self", Password: "password123", AffCode: "SELF"}
	require.NoError(t, db.main.Create(&selfInvitee).Error)
	require.NoError(t, db.main.Model(&model.User{}).Where("id = ?", selfInvitee.Id).Update("inviter_id", selfInvitee.Id).Error)

	assert.NoError(t, RegisterAffiliateRebateTopup(loner.Id, AffiliateRebateSourceTopUp, "loner-topup", 1000))
	assert.NoError(t, RegisterAffiliateRebateTopup(selfInvitee.Id, AffiliateRebateSourceTopUp, "self-topup", 1000))
	require.Error(t, RegisterAffiliateRebateTopup(invitee.Id, " ", "src", 1000))
	require.Error(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "  ", 1000))
	require.ErrorIs(t, RegisterAffiliateRebateTopup(999999, AffiliateRebateSourceTopUp, "missing-user", 1000), gorm.ErrRecordNotFound)
	assert.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "zero-quota", 0))
	assert.NoError(t, RegisterAffiliateRebateTopup(0, AffiliateRebateSourceTopUp, "zero-user", 1000))

	setting := GetAffiliateRebateSetting()
	setting.MinTopupQuota = 500
	assert.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "below-min", 499))
	setting.MinTopupQuota = 0

	for _, ratio := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		setting.Ratio = ratio
		sourceID := "invalid-ratio-" + strconv.FormatFloat(ratio, 'g', -1, 64)
		assert.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, sourceID, 1000))
	}
	setting.Ratio = 0.05
	setting.RequiredConsumeRatio = math.Inf(1)
	require.Error(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "invalid-required-ratio", 1000))
	setting.RequiredConsumeRatio = 0.5
	require.Error(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "at-max-quota", common.MaxQuota))
	setting.Ratio = 1e20
	require.Error(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "reward-overflow", 101))
	setting.Ratio = 0.05

	var pendingCount, ledgerCount int64
	require.NoError(t, db.main.Model(&AffiliateRebatePendingTopup{}).Count(&pendingCount).Error)
	require.NoError(t, db.main.Model(&AffiliateRebateLedger{}).Count(&ledgerCount).Error)
	assert.Zero(t, pendingCount)
	assert.Zero(t, ledgerCount)
	savedInviter := loadInviteTestUser(t, db.main, inviter.Id)
	assert.Zero(t, savedInviter.AffQuota)
	assert.Zero(t, savedInviter.AffHistoryQuota)
}

func TestRegisterAffiliateRebateTopupRoundingBoundariesAndIdempotency(t *testing.T) {
	db := setupInviteTestDB(t, false)
	_, invitee := createInviteTestUsers(t, db.main)
	setting := GetAffiliateRebateSetting()
	setting.Ratio = 0.5
	setting.RequiredConsumeRatio = 0.5

	require.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "rounding", 101))
	require.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "rounding", 101))
	var pendings []AffiliateRebatePendingTopup
	require.NoError(t, db.main.Find(&pendings).Error)
	require.Len(t, pendings, 1)
	pending := pendings[0]
	assert.Equal(t, 101, pending.SourceQuota)
	assert.Equal(t, 50, pending.RewardQuota)
	assert.Equal(t, 51, pending.RequiredConsumeQuota)
	assert.Equal(t, 0.5, pending.RatioSnapshot)
	assert.Equal(t, 0.5, pending.RequiredConsumeSnapshot)
	assert.False(t, pending.Settled)

	setting.Ratio = 1
	require.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "near-boundary", common.MaxQuota-1))
	var boundary AffiliateRebatePendingTopup
	require.NoError(t, db.main.Where("source_id = ?", "near-boundary").First(&boundary).Error)
	assert.Equal(t, common.MaxQuota-1, boundary.RewardQuota)
	assert.Equal(t, (common.MaxQuota-1)/2, boundary.RequiredConsumeQuota)

	setting.Ratio = 0.5
	setting.RequiredConsumeRatio = 1.5
	require.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "clamped-required", 1000))
	var clamped AffiliateRebatePendingTopup
	require.NoError(t, db.main.Where("source_id = ?", "clamped-required").First(&clamped).Error)
	assert.Equal(t, 1000, clamped.RequiredConsumeQuota)
	assert.Equal(t, 1.0, clamped.RequiredConsumeSnapshot)
}

func TestRegisterAffiliateRebateTopupImmediateSettlement(t *testing.T) {
	db := setupInviteTestDB(t, false)
	inviter, invitee := createInviteTestUsers(t, db.main)
	setting := GetAffiliateRebateSetting()
	setting.Ratio = 0.05
	setting.RequiredConsumeRatio = 0
	setting.MaxRewardCountPerInvitee = 1

	require.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "immediate-1", 2000))
	var pending AffiliateRebatePendingTopup
	require.NoError(t, db.main.Where("source_id = ?", "immediate-1").First(&pending).Error)
	assert.True(t, pending.Settled)
	assert.NotZero(t, pending.SettledAt)
	assert.Zero(t, pending.ConsumedQuota)
	assert.Zero(t, pending.RequiredConsumeQuota)
	assert.Equal(t, 100, pending.RewardQuota)

	var ledger AffiliateRebateLedger
	require.NoError(t, db.main.Where("source_id = ?", "immediate-1").First(&ledger).Error)
	assert.Equal(t, inviter.Id, ledger.InviterId)
	assert.Equal(t, invitee.Id, ledger.InviteeId)
	assert.Equal(t, 2000, ledger.SourceQuota)
	assert.Equal(t, 100, ledger.RewardQuota)
	assert.Equal(t, 0.05, ledger.RatioSnapshot)

	savedInviter := loadInviteTestUser(t, db.main, inviter.Id)
	assert.Equal(t, 100, savedInviter.AffQuota)
	assert.Equal(t, 100, savedInviter.AffHistoryQuota)

	var logs []model.Log
	require.NoError(t, db.log.Where("user_id = ? AND type = ?", inviter.Id, model.LogTypeSystem).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Contains(t, logs[0].Content, "Affiliate rebate")
	assert.Contains(t, logs[0].Content, "immediate-1")

	require.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "immediate-2", 2000))
	var capped AffiliateRebatePendingTopup
	require.NoError(t, db.main.Where("source_id = ?", "immediate-2").First(&capped).Error)
	assert.True(t, capped.Settled)
	assert.NotZero(t, capped.SettledAt)
	var ledgerCount int64
	require.NoError(t, db.main.Model(&AffiliateRebateLedger{}).Count(&ledgerCount).Error)
	assert.Equal(t, int64(1), ledgerCount)
	savedInviter = loadInviteTestUser(t, db.main, inviter.Id)
	assert.Equal(t, 100, savedInviter.AffQuota)
	assert.Equal(t, 100, savedInviter.AffHistoryQuota)
	require.NoError(t, db.log.Where("user_id = ? AND type = ?", inviter.Id, model.LogTypeSystem).Find(&logs).Error)
	assert.Len(t, logs, 1)
}

func TestRegisterAffiliateRebateTopupRewardBoundaryAndPostCommitLog(t *testing.T) {
	db := setupInviteTestDB(t, false)
	inviter, invitee := createInviteTestUsers(t, db.main)
	setting := GetAffiliateRebateSetting()
	setting.RequiredConsumeRatio = 0

	var rewards []RebateReward
	require.NoError(t, db.main.Transaction(func(tx *gorm.DB) error {
		var err error
		rewards, err = RegisterAffiliateRebateTopupTx(tx, invitee.Id, AffiliateRebateSourceTopUp, "tx-reward", 2000)
		return err
	}))
	require.Len(t, rewards, 1)
	assert.Equal(t, 100, rewards[0].RewardQuota)
	var logCount int64
	require.NoError(t, db.log.Model(&model.Log{}).Where("user_id = ? AND type = ?", inviter.Id, model.LogTypeSystem).Count(&logCount).Error)
	assert.Zero(t, logCount, "tx primitive must not write logs before commit")
	RecordRebateRewards(rewards)
	require.NoError(t, db.log.Model(&model.Log{}).Where("user_id = ? AND type = ?", inviter.Id, model.LogTypeSystem).Count(&logCount).Error)
	assert.Equal(t, int64(1), logCount)

	inviter2 := model.User{Username: "inviter2", Password: "password123", AffCode: "INVITER2"}
	require.NoError(t, db.main.Create(&inviter2).Error)
	invitee2 := model.User{Username: "invitee2", Password: "password123", AffCode: "INVITEE2", InviterId: inviter2.Id}
	require.NoError(t, db.main.Create(&invitee2).Error)
	setting.Ratio = 1
	require.NoError(t, RegisterAffiliateRebateTopup(invitee2.Id, AffiliateRebateSourceTopUp, "max-boundary", common.MaxQuota-1))
	savedInviter2 := loadInviteTestUser(t, db.main, inviter2.Id)
	assert.Equal(t, common.MaxQuota-1, savedInviter2.AffQuota)
	assert.Equal(t, common.MaxQuota-1, savedInviter2.AffHistoryQuota)

	setting.Ratio = 0.05
	overflowCases := []struct {
		name            string
		affQuota        int
		affHistoryQuota int
	}{
		{name: "aff-quota-overflow", affQuota: common.MaxQuota - 99},
		{name: "aff-history-overflow", affHistoryQuota: common.MaxQuota - 99},
	}
	for _, tc := range overflowCases {
		t.Run(tc.name, func(t *testing.T) {
			inviter3 := model.User{
				Username:        "inviter-" + tc.name,
				Password:        "password123",
				AffCode:         "CODE-" + tc.name,
				AffQuota:        tc.affQuota,
				AffHistoryQuota: tc.affHistoryQuota,
			}
			require.NoError(t, db.main.Create(&inviter3).Error)
			invitee3 := model.User{
				Username:  "invitee-" + tc.name,
				Password:  "password123",
				AffCode:   "CODE-INV-" + tc.name,
				InviterId: inviter3.Id,
			}
			require.NoError(t, db.main.Create(&invitee3).Error)
			sourceID := "overflow-" + tc.name
			require.Error(t, RegisterAffiliateRebateTopup(invitee3.Id, AffiliateRebateSourceTopUp, sourceID, 2000))
			var pendingCount int64
			require.NoError(t, db.main.Model(&AffiliateRebatePendingTopup{}).Where("source_id = ?", sourceID).Count(&pendingCount).Error)
			assert.Zero(t, pendingCount)
			saved := loadInviteTestUser(t, db.main, inviter3.Id)
			assert.Equal(t, tc.affQuota, saved.AffQuota)
			assert.Equal(t, tc.affHistoryQuota, saved.AffHistoryQuota)
		})
	}
}

func TestSettleAffiliateRebateOnConsumeProgression(t *testing.T) {
	db := setupInviteTestDB(t, false)
	inviter, invitee := createInviteTestUsers(t, db.main)
	require.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "fifo-1", 1000))
	require.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "fifo-2", 1000))

	require.NoError(t, SettleAffiliateRebateOnConsume(invitee.Id, 300))
	var p1, p2 AffiliateRebatePendingTopup
	require.NoError(t, db.main.Where("source_id = ?", "fifo-1").First(&p1).Error)
	require.NoError(t, db.main.Where("source_id = ?", "fifo-2").First(&p2).Error)
	assert.Equal(t, 300, p1.ConsumedQuota)
	assert.False(t, p1.Settled)
	assert.Zero(t, p2.ConsumedQuota)
	assert.Zero(t, loadInviteTestUser(t, db.main, inviter.Id).AffQuota)

	require.NoError(t, SettleAffiliateRebateOnConsume(invitee.Id, 200))
	require.NoError(t, db.main.Where("source_id = ?", "fifo-1").First(&p1).Error)
	assert.Equal(t, 500, p1.ConsumedQuota)
	assert.True(t, p1.Settled)
	assert.NotZero(t, p1.SettledAt)
	assert.Equal(t, 50, loadInviteTestUser(t, db.main, inviter.Id).AffQuota)
	var ledgerCount int64
	require.NoError(t, db.main.Model(&AffiliateRebateLedger{}).Count(&ledgerCount).Error)
	assert.Equal(t, int64(1), ledgerCount)

	require.NoError(t, SettleAffiliateRebateOnConsume(invitee.Id, 700))
	require.NoError(t, db.main.Where("source_id = ?", "fifo-2").First(&p2).Error)
	assert.Equal(t, 700, p2.ConsumedQuota)
	assert.True(t, p2.Settled)
	saved := loadInviteTestUser(t, db.main, inviter.Id)
	assert.Equal(t, 100, saved.AffQuota)
	assert.Equal(t, 100, saved.AffHistoryQuota)
	require.NoError(t, db.main.Model(&AffiliateRebateLedger{}).Count(&ledgerCount).Error)
	assert.Equal(t, int64(2), ledgerCount)
	var logs []model.Log
	require.NoError(t, db.log.Where("user_id = ? AND type = ?", inviter.Id, model.LogTypeSystem).Find(&logs).Error)
	assert.Len(t, logs, 2)

	require.NoError(t, SettleAffiliateRebateOnConsume(invitee.Id, 100))
	assert.Equal(t, 100, loadInviteTestUser(t, db.main, inviter.Id).AffQuota)
	require.NoError(t, db.log.Where("user_id = ? AND type = ?", inviter.Id, model.LogTypeSystem).Find(&logs).Error)
	assert.Len(t, logs, 2)
}

func TestSettleAffiliateRebateOnConsumeCrossesMultiplePending(t *testing.T) {
	db := setupInviteTestDB(t, false)
	inviter, invitee := createInviteTestUsers(t, db.main)
	require.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "cross-1", 1000))
	require.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "cross-2", 1000))
	require.NoError(t, SettleAffiliateRebateOnConsume(invitee.Id, 1600))

	var pendings []AffiliateRebatePendingTopup
	require.NoError(t, db.main.Order("id ASC").Find(&pendings).Error)
	require.Len(t, pendings, 2)
	assert.Equal(t, 1000, pendings[0].ConsumedQuota)
	assert.True(t, pendings[0].Settled)
	assert.Equal(t, 600, pendings[1].ConsumedQuota)
	assert.True(t, pendings[1].Settled)
	saved := loadInviteTestUser(t, db.main, inviter.Id)
	assert.Equal(t, 100, saved.AffQuota)
	assert.Equal(t, 100, saved.AffHistoryQuota)
}

func TestSettleAffiliateRebateCaps(t *testing.T) {
	t.Run("reward-count-per-invitee", func(t *testing.T) {
		db := setupInviteTestDB(t, false)
		inviter, invitee := createInviteTestUsers(t, db.main)
		setting := GetAffiliateRebateSetting()
		setting.MaxRewardCountPerInvitee = 1
		require.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "cap-1", 1000))
		require.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "cap-2", 1000))
		require.NoError(t, SettleAffiliateRebateOnConsume(invitee.Id, 1500))

		var pendings []AffiliateRebatePendingTopup
		require.NoError(t, db.main.Order("id ASC").Find(&pendings).Error)
		require.Len(t, pendings, 2)
		assert.Equal(t, 1000, pendings[0].ConsumedQuota)
		assert.True(t, pendings[0].Settled)
		assert.Equal(t, 500, pendings[1].ConsumedQuota)
		assert.True(t, pendings[1].Settled)
		var ledgerCount int64
		require.NoError(t, db.main.Model(&AffiliateRebateLedger{}).Count(&ledgerCount).Error)
		assert.Equal(t, int64(1), ledgerCount)
		assert.Equal(t, 50, loadInviteTestUser(t, db.main, inviter.Id).AffQuota)
	})

	t.Run("rewarded-invitees-per-inviter", func(t *testing.T) {
		db := setupInviteTestDB(t, false)
		inviter, inviteeA := createInviteTestUsers(t, db.main)
		inviteeB := model.User{Username: "invitee-b", Password: "password123", AffCode: "INVITEEB", InviterId: inviter.Id}
		require.NoError(t, db.main.Create(&inviteeB).Error)
		setting := GetAffiliateRebateSetting()
		setting.MaxRewardedInviteesPerInviter = 1
		require.NoError(t, RegisterAffiliateRebateTopup(inviteeA.Id, AffiliateRebateSourceTopUp, "a-1", 1000))
		require.NoError(t, RegisterAffiliateRebateTopup(inviteeB.Id, AffiliateRebateSourceTopUp, "b-1", 1000))
		require.NoError(t, SettleAffiliateRebateOnConsume(inviteeA.Id, 500))
		require.NoError(t, SettleAffiliateRebateOnConsume(inviteeB.Id, 500))

		var pendingB AffiliateRebatePendingTopup
		require.NoError(t, db.main.Where("source_id = ?", "b-1").First(&pendingB).Error)
		assert.True(t, pendingB.Settled)
		var ledgerCount int64
		require.NoError(t, db.main.Model(&AffiliateRebateLedger{}).Count(&ledgerCount).Error)
		assert.Equal(t, int64(1), ledgerCount)
		assert.Equal(t, 50, loadInviteTestUser(t, db.main, inviter.Id).AffQuota)

		require.NoError(t, RegisterAffiliateRebateTopup(inviteeA.Id, AffiliateRebateSourceTopUp, "a-2", 1000))
		require.NoError(t, SettleAffiliateRebateOnConsume(inviteeA.Id, 500))
		require.NoError(t, db.main.Model(&AffiliateRebateLedger{}).Count(&ledgerCount).Error)
		assert.Equal(t, int64(2), ledgerCount)
		saved := loadInviteTestUser(t, db.main, inviter.Id)
		assert.Equal(t, 100, saved.AffQuota)
		assert.Equal(t, 100, saved.AffHistoryQuota)
	})
}

func TestSettleAffiliateRebateOnConsumeWithEventIdempotency(t *testing.T) {
	db := setupInviteTestDB(t, false)
	inviter, invitee := createInviteTestUsers(t, db.main)
	require.NoError(t, RegisterAffiliateRebateTopup(invitee.Id, AffiliateRebateSourceTopUp, "event-topup", 1000))

	require.NoError(t, SettleAffiliateRebateOnConsumeWithEvent("req-1", invitee.Id, 500))
	require.NoError(t, SettleAffiliateRebateOnConsumeWithEvent("req-1", invitee.Id, 500))
	var pending AffiliateRebatePendingTopup
	require.NoError(t, db.main.Where("source_id = ?", "event-topup").First(&pending).Error)
	assert.Equal(t, 500, pending.ConsumedQuota)
	assert.True(t, pending.Settled)
	var receiptCount int64
	require.NoError(t, db.main.Model(&AffiliateRebateConsumeReceipt{}).Where("event_id = ?", "req-1").Count(&receiptCount).Error)
	assert.Equal(t, int64(1), receiptCount)
	var ledgerCount int64
	require.NoError(t, db.main.Model(&AffiliateRebateLedger{}).Count(&ledgerCount).Error)
	assert.Equal(t, int64(1), ledgerCount)
	assert.Equal(t, 50, loadInviteTestUser(t, db.main, inviter.Id).AffQuota)

	require.ErrorContains(t, SettleAffiliateRebateOnConsumeWithEvent("req-1", invitee.Id, 600), "conflicts with existing payload")
	require.NoError(t, SettleAffiliateRebateOnConsumeWithEvent("  ", invitee.Id, 500))
	require.NoError(t, db.main.Model(&AffiliateRebateConsumeReceipt{}).Count(&receiptCount).Error)
	assert.Equal(t, int64(1), receiptCount)

	setting := GetAffiliateRebateSetting()
	setting.Enabled = false
	var disabledRewards []RebateReward
	require.NoError(t, db.main.Transaction(func(tx *gorm.DB) error {
		var err error
		disabledRewards, err = SettleAffiliateRebateOnConsumeWithEventTx(tx, "req-disabled", invitee.Id, 500)
		return err
	}))
	assert.Empty(t, disabledRewards)
	require.NoError(t, db.main.Model(&AffiliateRebateConsumeReceipt{}).Where("event_id = ?", "req-disabled").Count(&receiptCount).Error)
	assert.Equal(t, int64(1), receiptCount)

	setting.Enabled = true
	require.NoError(t, SettleAffiliateRebateOnConsumeWithEvent("req-disabled", invitee.Id, 500))
	assert.Equal(t, 50, loadInviteTestUser(t, db.main, inviter.Id).AffQuota)
}

func TestTopUpCreditedQuotaConversion(t *testing.T) {
	originalQuotaPerUnit := common.QuotaPerUnit
	t.Cleanup(func() { common.QuotaPerUnit = originalQuotaPerUnit })
	common.QuotaPerUnit = 500

	credit := func(v int) *int { return &v }
	tests := []struct {
		name    string
		topUp   model.TopUp
		want    int
		wantErr bool
	}{
		{name: "credit-quota", topUp: model.TopUp{CreditQuota: credit(1234)}, want: 1234},
		{name: "credit-quota-zero", topUp: model.TopUp{CreditQuota: credit(0)}, wantErr: true},
		{name: "credit-quota-negative", topUp: model.TopUp{CreditQuota: credit(-5)}, wantErr: true},
		{name: "credit-quota-too-large", topUp: model.TopUp{CreditQuota: credit(common.MaxWalletQuota + 1)}, wantErr: true},
		{name: "credit-quota-max-wallet", topUp: model.TopUp{CreditQuota: credit(common.MaxWalletQuota)}, want: common.MaxWalletQuota},
		{name: "stripe-money", topUp: model.TopUp{PaymentProvider: model.PaymentProviderStripe, Money: 2}, want: 1000},
		{name: "stripe-fractional", topUp: model.TopUp{PaymentProvider: model.PaymentProviderStripe, Money: 1.5}, want: 750},
		{name: "stripe-zero-money", topUp: model.TopUp{PaymentProvider: model.PaymentProviderStripe, Money: 0}, wantErr: true},
		{name: "stripe-nan-money", topUp: model.TopUp{PaymentProvider: model.PaymentProviderStripe, Money: math.NaN()}, wantErr: true},
		{name: "stripe-inf-money", topUp: model.TopUp{PaymentProvider: model.PaymentProviderStripe, Money: math.Inf(1)}, wantErr: true},
		{name: "creem-amount", topUp: model.TopUp{PaymentProvider: model.PaymentProviderCreem, Amount: 10}, want: 10},
		{name: "creem-zero", topUp: model.TopUp{PaymentProvider: model.PaymentProviderCreem, Amount: 0}, wantErr: true},
		{name: "balance-amount", topUp: model.TopUp{PaymentProvider: model.PaymentProviderBalance, Amount: 2}, want: 1000},
		{name: "epay-amount", topUp: model.TopUp{PaymentProvider: model.PaymentProviderEpay, Amount: 2}, want: 1000},
		{name: "default-zero-amount", topUp: model.TopUp{Amount: 0}, wantErr: true},
		{name: "legacy-ref-ambiguous", topUp: model.TopUp{TradeNo: "ref_123", Amount: 2}, wantErr: true},
		{name: "legacy-ref-stripe", topUp: model.TopUp{TradeNo: "ref_123", PaymentMethod: model.PaymentMethodStripe, Money: 2}, want: 1000},
		{name: "legacy-ref-creem", topUp: model.TopUp{TradeNo: "ref_123", PaymentMethod: model.PaymentMethodCreem, Amount: 10}, want: 10},
		{name: "legacy-ref-epay-method", topUp: model.TopUp{TradeNo: "ref_123", PaymentMethod: "epay", Amount: 2}, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			quota, err := topUpCreditedQuota(&tc.topUp)
			if tc.wantErr {
				require.ErrorIs(t, err, model.ErrInvalidTopUpQuota)
				assert.Zero(t, quota)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, quota)
		})
	}

	for _, unit := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		common.QuotaPerUnit = unit
		_, err := topUpCreditedQuota(&model.TopUp{PaymentProvider: model.PaymentProviderStripe, Money: 2})
		require.ErrorIs(t, err, model.ErrInvalidTopUpQuota)
		_, err = topUpCreditedQuota(&model.TopUp{PaymentProvider: model.PaymentProviderBalance, Amount: 2})
		require.ErrorIs(t, err, model.ErrInvalidTopUpQuota)
		quota, err := topUpCreditedQuota(&model.TopUp{PaymentProvider: model.PaymentProviderCreem, Amount: 10})
		require.NoError(t, err)
		assert.Equal(t, 10, quota)
	}
	_, err := topUpCreditedQuota(nil)
	require.ErrorIs(t, err, model.ErrInvalidTopUpQuota)
}

func TestInviteSettleHandlerBaselineAndIncremental(t *testing.T) {
	db := setupInviteTestDB(t, true)
	inviter, invitee := createInviteTestUsers(t, db.main)
	historicalTopup := model.TopUp{
		UserId: invitee.Id, TradeNo: "hist-topup", PaymentProvider: model.PaymentProviderBalance,
		Amount: 10, Status: common.TopUpStatusSuccess, CompleteTime: 1000, CreateTime: 900,
	}
	require.NoError(t, db.main.Create(&historicalTopup).Error)
	historicalRedemption := model.Redemption{
		Key: "hist-redemption", Status: common.RedemptionCodeStatusUsed, Quota: 1000,
		RedeemedTime: 1000, UserId: invitee.Id, UsedUserId: invitee.Id,
	}
	require.NoError(t, db.main.Create(&historicalRedemption).Error)
	historicalLog := model.Log{UserId: invitee.Id, Type: model.LogTypeConsume, Quota: 100, RequestId: "hist-req", CreatedAt: 1000}
	require.NoError(t, db.log.Create(&historicalLog).Error)

	handler := newSettleHandler()
	assert.Equal(t, SettleTaskType, handler.Type())
	assert.True(t, handler.Enabled())
	assert.Equal(t, time.Minute, handler.Interval())
	assert.Nil(t, handler.NewPayload())

	runnerID := "invite-test-runner"
	task := claimInviteSettleTask(t, handler.Type(), runnerID)
	handler.Run(context.Background(), task, runnerID)
	finished := loadInviteSettleTask(t, task.TaskID)
	require.Equal(t, model.SystemTaskStatusSucceeded, finished.Status)
	baselineResult := decodeInviteSettleResult(t, finished)
	assert.True(t, baselineResult.BaselineInitialized)
	assert.Zero(t, baselineResult.TopUpsProcessed)
	assert.Zero(t, baselineResult.RewardsCreated)

	baselineTopupTime := readInviteCursor(t, db.main, CursorTopUpCompleteTime)
	baselineRedemptionTime := readInviteCursor(t, db.main, CursorRedemptionRedeemedTime)
	assert.Greater(t, baselineTopupTime, int64(1000))
	assert.Greater(t, baselineRedemptionTime, int64(1000))
	assert.Zero(t, readInviteCursor(t, db.main, CursorTopUpLastID))
	assert.Zero(t, readInviteCursor(t, db.main, CursorRedemptionLastID))
	assert.Equal(t, int64(historicalLog.Id), readInviteCursor(t, db.main, CursorConsumeLastLogID))
	var pendingCount, ledgerCount, logCount int64
	require.NoError(t, db.main.Model(&AffiliateRebatePendingTopup{}).Count(&pendingCount).Error)
	require.NoError(t, db.main.Model(&AffiliateRebateLedger{}).Count(&ledgerCount).Error)
	require.NoError(t, db.log.Model(&model.Log{}).Where("user_id = ? AND type = ?", inviter.Id, model.LogTypeSystem).Count(&logCount).Error)
	assert.Zero(t, pendingCount)
	assert.Zero(t, ledgerCount)
	assert.Zero(t, logCount)

	badCredit := 0
	badTopup := model.TopUp{
		UserId: invitee.Id, TradeNo: "bad-topup", PaymentProvider: model.PaymentProviderBalance,
		Amount: 10, CreditQuota: &badCredit, Status: common.TopUpStatusSuccess,
		CompleteTime: baselineTopupTime + 5, CreateTime: baselineTopupTime,
	}
	credit1 := 2000
	newTopup1 := model.TopUp{
		UserId: invitee.Id, TradeNo: "new-topup-1", PaymentProvider: model.PaymentProviderBalance,
		CreditQuota: &credit1, Status: common.TopUpStatusSuccess,
		CompleteTime: baselineTopupTime + 10, CreateTime: baselineTopupTime,
	}
	credit2 := 1000
	newTopup2 := model.TopUp{
		UserId: invitee.Id, TradeNo: "new-topup-2", PaymentProvider: model.PaymentProviderBalance,
		CreditQuota: &credit2, Status: common.TopUpStatusSuccess,
		CompleteTime: baselineTopupTime + 10, CreateTime: baselineTopupTime,
	}
	pendingTopup := model.TopUp{
		UserId: invitee.Id, TradeNo: "pending-topup", PaymentProvider: model.PaymentProviderBalance,
		CreditQuota: &credit1, Status: common.TopUpStatusPending,
		CompleteTime: baselineTopupTime + 20, CreateTime: baselineTopupTime,
	}
	zeroTimeTopup := model.TopUp{
		UserId: invitee.Id, TradeNo: "zero-time-topup", PaymentProvider: model.PaymentProviderBalance,
		CreditQuota: &credit1, Status: common.TopUpStatusSuccess, CompleteTime: 0,
	}
	for _, topUp := range []*model.TopUp{&badTopup, &newTopup1, &newTopup2, &pendingTopup, &zeroTimeTopup} {
		require.NoError(t, db.main.Create(topUp).Error)
	}
	newRedemption := model.Redemption{
		Key: "new-redemption", Status: common.RedemptionCodeStatusUsed, Quota: 1000,
		RedeemedTime: baselineRedemptionTime + 10, UserId: 9999, UsedUserId: invitee.Id,
		DeletedAt: gorm.DeletedAt{Time: time.Unix(1700000000, 0), Valid: true},
	}
	require.NoError(t, db.main.Create(&newRedemption).Error)
	var softDeleted model.Redemption
	require.ErrorIs(t, db.main.Where("id = ?", newRedemption.Id).First(&softDeleted).Error, gorm.ErrRecordNotFound)
	newLog := model.Log{UserId: invitee.Id, Type: model.LogTypeConsume, Quota: 1000, RequestId: "new-req-1", CreatedAt: baselineRedemptionTime + 10}
	require.NoError(t, db.log.Create(&newLog).Error)

	task2 := claimInviteSettleTask(t, handler.Type(), runnerID)
	handler.Run(context.Background(), task2, runnerID)
	finished2 := loadInviteSettleTask(t, task2.TaskID)
	require.Equal(t, model.SystemTaskStatusSucceeded, finished2.Status)
	result2 := decodeInviteSettleResult(t, finished2)
	assert.False(t, result2.BaselineInitialized)
	assert.Equal(t, 2, result2.TopUpsProcessed)
	assert.Equal(t, 1, result2.TopUpsSkipped)
	assert.Equal(t, 1, result2.RedemptionsProcessed)
	assert.Equal(t, 1, result2.ConsumeLogsProcessed)
	assert.Equal(t, 1, result2.RewardsCreated)

	var pendings []AffiliateRebatePendingTopup
	require.NoError(t, db.main.Order("id ASC").Find(&pendings).Error)
	require.Len(t, pendings, 3)
	assert.Equal(t, AffiliateRebateSourceTopUp, pendings[0].SourceType)
	assert.Equal(t, "new-topup-1", pendings[0].SourceId)
	assert.Equal(t, 2000, pendings[0].SourceQuota)
	assert.Equal(t, 100, pendings[0].RewardQuota)
	assert.Equal(t, 1000, pendings[0].RequiredConsumeQuota)
	assert.Equal(t, 1000, pendings[0].ConsumedQuota)
	assert.True(t, pendings[0].Settled)
	assert.Equal(t, "new-topup-2", pendings[1].SourceId)
	assert.Zero(t, pendings[1].ConsumedQuota)
	assert.False(t, pendings[1].Settled)
	assert.Equal(t, AffiliateRebateSourceRedemption, pendings[2].SourceType)
	assert.Equal(t, strconv.Itoa(newRedemption.Id), pendings[2].SourceId)
	assert.Equal(t, 1000, pendings[2].SourceQuota)
	assert.Equal(t, 50, pendings[2].RewardQuota)
	assert.False(t, pendings[2].Settled)

	var ledger AffiliateRebateLedger
	require.NoError(t, db.main.First(&ledger).Error)
	assert.Equal(t, AffiliateRebateSourceTopUp, ledger.SourceType)
	assert.Equal(t, "new-topup-1", ledger.SourceId)
	assert.Equal(t, 100, ledger.RewardQuota)
	savedInviter := loadInviteTestUser(t, db.main, inviter.Id)
	assert.Equal(t, 100, savedInviter.AffQuota)
	assert.Equal(t, 100, savedInviter.AffHistoryQuota)

	assert.Equal(t, baselineTopupTime+10, readInviteCursor(t, db.main, CursorTopUpCompleteTime))
	assert.Equal(t, int64(newTopup2.Id), readInviteCursor(t, db.main, CursorTopUpLastID))
	assert.Equal(t, baselineRedemptionTime+10, readInviteCursor(t, db.main, CursorRedemptionRedeemedTime))
	assert.Equal(t, int64(newRedemption.Id), readInviteCursor(t, db.main, CursorRedemptionLastID))
	assert.Equal(t, int64(newLog.Id), readInviteCursor(t, db.main, CursorConsumeLastLogID))

	var systemLogs []model.Log
	require.NoError(t, db.log.Where("user_id = ? AND type = ?", inviter.Id, model.LogTypeSystem).Find(&systemLogs).Error)
	require.Len(t, systemLogs, 1)
	assert.Contains(t, systemLogs[0].Content, "new-topup-1")

	task3 := claimInviteSettleTask(t, handler.Type(), runnerID)
	handler.Run(context.Background(), task3, runnerID)
	result3 := decodeInviteSettleResult(t, loadInviteSettleTask(t, task3.TaskID))
	assert.False(t, result3.BaselineInitialized)
	assert.Zero(t, result3.TopUpsProcessed)
	assert.Zero(t, result3.RedemptionsProcessed)
	assert.Zero(t, result3.ConsumeLogsProcessed)
	assert.Zero(t, result3.RewardsCreated)
	require.NoError(t, db.main.Model(&AffiliateRebatePendingTopup{}).Count(&pendingCount).Error)
	require.NoError(t, db.main.Model(&AffiliateRebateLedger{}).Count(&ledgerCount).Error)
	assert.Equal(t, int64(3), pendingCount)
	assert.Equal(t, int64(1), ledgerCount)
	assert.Equal(t, 100, loadInviteTestUser(t, db.main, inviter.Id).AffQuota)

	duplicateLog := model.Log{UserId: invitee.Id, Type: model.LogTypeConsume, Quota: 1000, RequestId: "new-req-1", CreatedAt: baselineRedemptionTime + 20}
	require.NoError(t, db.log.Create(&duplicateLog).Error)
	fallbackLog := model.Log{UserId: invitee.Id, Type: model.LogTypeConsume, Quota: 500, RequestId: "", CreatedAt: baselineRedemptionTime + 21}
	require.NoError(t, db.log.Create(&fallbackLog).Error)
	task4 := claimInviteSettleTask(t, handler.Type(), runnerID)
	handler.Run(context.Background(), task4, runnerID)
	finished4 := loadInviteSettleTask(t, task4.TaskID)
	require.Equal(t, model.SystemTaskStatusSucceeded, finished4.Status)
	result4 := decodeInviteSettleResult(t, finished4)
	assert.Equal(t, 2, result4.ConsumeLogsProcessed)
	assert.Equal(t, 1, result4.RewardsCreated)

	require.NoError(t, db.main.Where("source_id = ?", "new-topup-2").First(&pendings[1]).Error)
	assert.Equal(t, 500, pendings[1].ConsumedQuota)
	assert.True(t, pendings[1].Settled)
	savedInviter = loadInviteTestUser(t, db.main, inviter.Id)
	assert.Equal(t, 150, savedInviter.AffQuota)
	assert.Equal(t, 150, savedInviter.AffHistoryQuota)
	require.NoError(t, db.main.Model(&AffiliateRebateLedger{}).Count(&ledgerCount).Error)
	assert.Equal(t, int64(2), ledgerCount)
	var receiptCount int64
	require.NoError(t, db.main.Model(&AffiliateRebateConsumeReceipt{}).Where("event_id = ?", "new-req-1").Count(&receiptCount).Error)
	assert.Equal(t, int64(1), receiptCount)
	require.NoError(t, db.main.Model(&AffiliateRebateConsumeReceipt{}).Where("event_id = ?", fmt.Sprintf("log:%d", fallbackLog.Id)).Count(&receiptCount).Error)
	assert.Equal(t, int64(1), receiptCount)
	assert.Equal(t, int64(fallbackLog.Id), readInviteCursor(t, db.main, CursorConsumeLastLogID))
}

func TestInviteSettleHandlerSkipsNonQuotaRedemptions(t *testing.T) {
	db := setupInviteTestDB(t, false)
	_, invitee := createInviteTestUsers(t, db.main)
	require.NoError(t, db.main.Exec("CREATE TABLE ext_redemption_ext (redemption_id INTEGER PRIMARY KEY, benefit_type VARCHAR(32))").Error)
	handler := newSettleHandler()
	runnerID := "invite-test-runner"
	task := claimInviteSettleTask(t, handler.Type(), runnerID)
	handler.Run(context.Background(), task, runnerID)
	base := readInviteCursor(t, db.main, CursorRedemptionRedeemedTime) + 10

	makeRedemption := func(key string) model.Redemption {
		return model.Redemption{
			Key: key, Status: common.RedemptionCodeStatusUsed, Quota: 1000,
			RedeemedTime: base, UserId: 9999, UsedUserId: invitee.Id,
		}
	}
	rMakeup := makeRedemption("ext-makeup")
	rStack := makeRedemption("ext-stack")
	rOverride := makeRedemption("ext-override")
	rMixed := makeRedemption("ext-mixed")
	rQuota := makeRedemption("ext-quota")
	rNoExt := makeRedemption("ext-none")
	for _, redemption := range []*model.Redemption{&rMakeup, &rStack, &rOverride, &rMixed, &rQuota, &rNoExt} {
		require.NoError(t, db.main.Create(redemption).Error)
	}
	for _, row := range []struct {
		id      int
		benefit string
	}{
		{rMakeup.Id, "makeup_card"},
		{rStack.Id, "concurrency_stack"},
		{rOverride.Id, "concurrency_override"},
		{rMixed.Id, "mixed"},
		{rQuota.Id, "quota"},
	} {
		require.NoError(t, db.main.Exec("INSERT INTO ext_redemption_ext (redemption_id, benefit_type) VALUES (?, ?)", row.id, row.benefit).Error)
	}

	task2 := claimInviteSettleTask(t, handler.Type(), runnerID)
	handler.Run(context.Background(), task2, runnerID)
	finished := loadInviteSettleTask(t, task2.TaskID)
	require.Equal(t, model.SystemTaskStatusSucceeded, finished.Status)
	result := decodeInviteSettleResult(t, finished)
	assert.Equal(t, 3, result.RedemptionsProcessed)
	assert.Equal(t, 3, result.RedemptionsSkipped)

	var pendings []AffiliateRebatePendingTopup
	require.NoError(t, db.main.Order("id ASC").Find(&pendings).Error)
	require.Len(t, pendings, 3)
	wantIDs := []string{strconv.Itoa(rMixed.Id), strconv.Itoa(rQuota.Id), strconv.Itoa(rNoExt.Id)}
	for i := range pendings {
		assert.Equal(t, AffiliateRebateSourceRedemption, pendings[i].SourceType)
		assert.Equal(t, wantIDs[i], pendings[i].SourceId)
	}
	assert.Equal(t, base, readInviteCursor(t, db.main, CursorRedemptionRedeemedTime))
	assert.Equal(t, int64(rNoExt.Id), readInviteCursor(t, db.main, CursorRedemptionLastID))
}

func TestInviteSettleHandlerDisabledFastForward(t *testing.T) {
	db := setupInviteTestDB(t, false)
	inviter, invitee := createInviteTestUsers(t, db.main)
	handler := newSettleHandler()
	runnerID := "invite-test-runner"
	task := claimInviteSettleTask(t, handler.Type(), runnerID)
	handler.Run(context.Background(), task, runnerID)
	baselineTopupTime := readInviteCursor(t, db.main, CursorTopUpCompleteTime)
	baselineRedemptionTime := readInviteCursor(t, db.main, CursorRedemptionRedeemedTime)
	assert.Zero(t, readInviteCursor(t, db.main, CursorConsumeLastLogID))

	setting := GetAffiliateRebateSetting()
	setting.Enabled = false
	credit := 2000
	disabledTopup := model.TopUp{
		UserId: invitee.Id, TradeNo: "disabled-topup", PaymentProvider: model.PaymentProviderBalance,
		CreditQuota: &credit, Status: common.TopUpStatusSuccess,
		CompleteTime: baselineTopupTime + 10, CreateTime: baselineTopupTime,
	}
	require.NoError(t, db.main.Create(&disabledTopup).Error)
	disabledRedemption := model.Redemption{
		Key: "disabled-redemption", Status: common.RedemptionCodeStatusUsed, Quota: 1000,
		RedeemedTime: baselineRedemptionTime + 10, UserId: 9999, UsedUserId: invitee.Id,
	}
	require.NoError(t, db.main.Create(&disabledRedemption).Error)
	disabledLog := model.Log{UserId: invitee.Id, Type: model.LogTypeConsume, Quota: 1000, RequestId: "disabled-req", CreatedAt: baselineRedemptionTime + 10}
	require.NoError(t, db.log.Create(&disabledLog).Error)

	task2 := claimInviteSettleTask(t, handler.Type(), runnerID)
	handler.Run(context.Background(), task2, runnerID)
	finished2 := loadInviteSettleTask(t, task2.TaskID)
	require.Equal(t, model.SystemTaskStatusSucceeded, finished2.Status)
	result2 := decodeInviteSettleResult(t, finished2)
	assert.True(t, result2.Disabled)
	assert.Equal(t, baselineTopupTime+10, readInviteCursor(t, db.main, CursorTopUpCompleteTime))
	assert.Equal(t, int64(disabledTopup.Id), readInviteCursor(t, db.main, CursorTopUpLastID))
	assert.Equal(t, baselineRedemptionTime+10, readInviteCursor(t, db.main, CursorRedemptionRedeemedTime))
	assert.Equal(t, int64(disabledRedemption.Id), readInviteCursor(t, db.main, CursorRedemptionLastID))
	assert.Equal(t, int64(disabledLog.Id), readInviteCursor(t, db.main, CursorConsumeLastLogID))
	var count int64
	require.NoError(t, db.main.Model(&AffiliateRebatePendingTopup{}).Count(&count).Error)
	assert.Zero(t, count)
	assert.Zero(t, loadInviteTestUser(t, db.main, inviter.Id).AffQuota)

	setting.Enabled = true
	task3 := claimInviteSettleTask(t, handler.Type(), runnerID)
	handler.Run(context.Background(), task3, runnerID)
	require.NoError(t, db.main.Model(&AffiliateRebatePendingTopup{}).Count(&count).Error)
	assert.Zero(t, count, "disabled-period events must not be backfilled after re-enable")
	require.NoError(t, db.main.Model(&AffiliateRebateConsumeReceipt{}).Count(&count).Error)
	assert.Zero(t, count)

	newTopup := model.TopUp{
		UserId: invitee.Id, TradeNo: "enabled-topup", PaymentProvider: model.PaymentProviderBalance,
		CreditQuota: &credit, Status: common.TopUpStatusSuccess,
		CompleteTime: baselineTopupTime + 20, CreateTime: baselineTopupTime + 20,
	}
	require.NoError(t, db.main.Create(&newTopup).Error)
	task4 := claimInviteSettleTask(t, handler.Type(), runnerID)
	handler.Run(context.Background(), task4, runnerID)
	var pending AffiliateRebatePendingTopup
	require.NoError(t, db.main.Where("source_id = ?", "enabled-topup").First(&pending).Error)
	assert.Equal(t, 2000, pending.SourceQuota)
	assert.False(t, pending.Settled)
}

func TestInviteSettleHandlerContextCancellation(t *testing.T) {
	db := setupInviteTestDB(t, false)
	handler := newSettleHandler()
	runnerID := "invite-test-runner"
	task := claimInviteSettleTask(t, handler.Type(), runnerID)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	handler.Run(ctx, task, runnerID)
	finished := loadInviteSettleTask(t, task.TaskID)
	require.Equal(t, model.SystemTaskStatusFailed, finished.Status)
	assert.Contains(t, finished.Error, "context canceled")
	var cursorCount int64
	require.NoError(t, db.main.Model(&InviteCursor{}).Count(&cursorCount).Error)
	assert.Zero(t, cursorCount)
}

func TestInviteSettleHandlerSkipsConsumeScanWithoutQueryableLogDB(t *testing.T) {
	t.Run("nil-log-db", func(t *testing.T) {
		db := setupInviteTestDB(t, false)
		_, invitee := createInviteTestUsers(t, db.main)
		model.LOG_DB = nil
		handler := newSettleHandler()
		runnerID := "invite-test-runner"
		task := claimInviteSettleTask(t, handler.Type(), runnerID)
		handler.Run(context.Background(), task, runnerID)
		finished := loadInviteSettleTask(t, task.TaskID)
		require.Equal(t, model.SystemTaskStatusSucceeded, finished.Status)
		baselineResult := decodeInviteSettleResult(t, finished)
		assert.True(t, baselineResult.BaselineInitialized)
		assert.Zero(t, readInviteCursor(t, db.main, CursorConsumeLastLogID))

		credit := 2000
		topup := model.TopUp{
			UserId: invitee.Id, TradeNo: "nil-log-topup", PaymentProvider: model.PaymentProviderBalance,
			CreditQuota: &credit, Status: common.TopUpStatusSuccess,
			CompleteTime: readInviteCursor(t, db.main, CursorTopUpCompleteTime) + 10,
		}
		require.NoError(t, db.main.Create(&topup).Error)
		task2 := claimInviteSettleTask(t, handler.Type(), runnerID)
		handler.Run(context.Background(), task2, runnerID)
		finished2 := loadInviteSettleTask(t, task2.TaskID)
		require.Equal(t, model.SystemTaskStatusSucceeded, finished2.Status)
		result := decodeInviteSettleResult(t, finished2)
		assert.Equal(t, 1, result.TopUpsProcessed)
		assert.Zero(t, result.ConsumeLogsProcessed)
	})

	t.Run("clickhouse-log-db", func(t *testing.T) {
		db := setupInviteTestDB(t, false)
		_, invitee := createInviteTestUsers(t, db.main)
		handler := newSettleHandler()
		runnerID := "invite-test-runner"
		task := claimInviteSettleTask(t, handler.Type(), runnerID)
		handler.Run(context.Background(), task, runnerID)
		common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeClickHouse)

		credit := 2000
		topup := model.TopUp{
			UserId: invitee.Id, TradeNo: "ch-topup", PaymentProvider: model.PaymentProviderBalance,
			CreditQuota: &credit, Status: common.TopUpStatusSuccess,
			CompleteTime: readInviteCursor(t, db.main, CursorTopUpCompleteTime) + 10,
		}
		require.NoError(t, db.main.Create(&topup).Error)
		task2 := claimInviteSettleTask(t, handler.Type(), runnerID)
		handler.Run(context.Background(), task2, runnerID)
		finished2 := loadInviteSettleTask(t, task2.TaskID)
		require.Equal(t, model.SystemTaskStatusSucceeded, finished2.Status)
		result := decodeInviteSettleResult(t, finished2)
		assert.Equal(t, 1, result.TopUpsProcessed)
		assert.Zero(t, result.ConsumeLogsProcessed)
	})
}
