package billingguard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type billingGuardTestEnv struct {
	main *gorm.DB
	log  *gorm.DB
}

func openBillingGuardSQLite(t *testing.T, path string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func setupBillingGuardTestEnv(t *testing.T, separateLogDB bool) billingGuardTestEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	require.NoError(t, i18n.Init())
	t.Setenv("SQL_DSN", "")
	t.Setenv("LOG_SQL_DSN", "")
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedisEnabled := common.RedisEnabled
	previousRedis := common.RDB
	previousBatchUpdate := common.BatchUpdateEnabled
	previousErrorWriter := gin.DefaultErrorWriter
	previousHook := model.LocalSubscriptionExpiryDowngrade
	previousSQLitePath := common.SQLitePath
	previousMaster := common.IsMasterNode
	common.OptionMapRWMutex.RLock()
	previousSetting := setting
	common.OptionMapRWMutex.RUnlock()

	gin.DefaultErrorWriter = io.Discard
	common.RedisEnabled = false
	common.RDB = nil
	common.BatchUpdateEnabled = false
	common.OptionMapRWMutex.Lock()
	setting = Setting{
		Enabled:              true,
		AuditIntervalSeconds: DefaultAuditIntervalSeconds,
		LookbackSeconds:      DefaultLookbackSeconds,
		ScanBatchSize:        DefaultScanBatchSize,
	}
	common.OptionMapRWMutex.Unlock()
	model.LocalSubscriptionExpiryDowngrade = ResolveExpiredSubscriptionDowngrade

	dir := t.TempDir()
	common.SQLitePath = filepath.Join(dir, "main.db") + "?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)&_txlock=immediate"
	common.IsMasterNode = true
	require.NoError(t, model.InitDB())
	mainDB := model.DB
	logDB := mainDB
	if separateLogDB {
		logDB = openBillingGuardSQLite(t, filepath.Join(dir, "logs.db"))
	}
	model.LOG_DB = logDB
	t.Cleanup(func() {
		if sqlDB, err := mainDB.DB(); err == nil {
			_ = sqlDB.Close()
		}
		if separateLogDB {
			if sqlDB, err := logDB.DB(); err == nil {
				_ = sqlDB.Close()
			}
		}
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.SQLitePath = previousSQLitePath
		common.IsMasterNode = previousMaster
		common.RedisEnabled = previousRedisEnabled
		common.RDB = previousRedis
		common.BatchUpdateEnabled = previousBatchUpdate
		gin.DefaultErrorWriter = previousErrorWriter
		model.LocalSubscriptionExpiryDowngrade = previousHook
		common.OptionMapRWMutex.Lock()
		setting = previousSetting
		common.OptionMapRWMutex.Unlock()
	})
	require.NoError(t, mainDB.AutoMigrate(
		&model.SubscriptionPlan{},
		&model.UserSubscription{},
		&model.SystemTask{},
		&model.SystemTaskLock{},
		&model.UserAccessToken{},
		&model.AuditLog{},
		&model.Option{},
		&BillingCompensationTask{},
	))
	if separateLogDB {
		require.NoError(t, logDB.AutoMigrate(&model.Log{}))
	}
	return billingGuardTestEnv{main: mainDB, log: logDB}
}

func withBillingGuardSetting(t *testing.T, value Setting) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	previous := setting
	setting = value
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		setting = previous
		common.OptionMapRWMutex.Unlock()
	})
}

func createBillingGuardUser(t *testing.T, db *gorm.DB, username, group string, quota int) model.User {
	t.Helper()
	user := model.User{Username: username, Password: "password123", Group: group, Quota: quota, AffCode: username, Status: 1, Role: 1, AuthVersion: 1}
	require.NoError(t, db.Create(&user).Error)
	return user
}

func loadBillingGuardUser(t *testing.T, db *gorm.DB, id int) model.User {
	t.Helper()
	var user model.User
	require.NoError(t, db.First(&user, id).Error)
	return user
}

func createCompensationTaskForTest(t *testing.T, db *gorm.DB, task BillingCompensationTask) BillingCompensationTask {
	t.Helper()
	now := common.GetTimestamp()
	if task.Status == "" {
		task.Status = CompensationStatusUnverifiedCandidate
	}
	if task.CreatedAt == 0 {
		task.CreatedAt = now
	}
	if task.UpdatedAt == 0 {
		task.UpdatedAt = now
	}
	require.NoError(t, db.Create(&task).Error)
	return task
}

func insertBillingGuardLog(t *testing.T, db *gorm.DB, entry model.Log) model.Log {
	t.Helper()
	if entry.CreatedAt == 0 {
		entry.CreatedAt = common.GetTimestamp()
	}
	require.NoError(t, db.Create(&entry).Error)
	return entry
}

func mustGetTask(t *testing.T, id int) *BillingCompensationTask {
	t.Helper()
	task, err := GetCompensationTask(id)
	require.NoError(t, err)
	return task
}

func createAndClaimAuditTask(t *testing.T, runnerID string) *model.SystemTask {
	t.Helper()
	task, err := model.CreateSystemTask(AuditTaskType, nil, nil)
	require.NoError(t, err)
	claimed, ok, err := model.ClaimSystemTask(task.ID, AuditTaskType, runnerID, common.GetTimestamp()+3600)
	require.NoError(t, err)
	require.True(t, ok)
	return claimed
}

func loadAuditSystemTask(t *testing.T, taskID string) *model.SystemTask {
	t.Helper()
	finished, err := model.GetSystemTaskByTaskID(taskID)
	require.NoError(t, err)
	require.NotNil(t, finished)
	return finished
}

type billingGuardTestResponse struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func callBillingGuardHandler(t *testing.T, method, target, body string, params gin.Params, operatorID int, handler gin.HandlerFunc) billingGuardTestResponse {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	c.Request = httptest.NewRequest(method, target, reader)
	if body != "" {
		c.Request.Header.Set("Content-Type", "application/json")
	}
	c.Params = params
	if operatorID > 0 {
		c.Set("id", operatorID)
	}
	handler(c)
	var response billingGuardTestResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	return response
}

func taskIDParams(id int) gin.Params {
	return gin.Params{{Key: "id", Value: strconv.Itoa(id)}}
}

func TestMigrateFreshAndIdempotent(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	require.NoError(t, env.main.Migrator().DropTable(&BillingCompensationTask{}))
	module := New()
	require.Len(t, module.Models(), 1)
	_, ok := module.Models()[0].(*BillingCompensationTask)
	require.True(t, ok)
	require.Error(t, module.Migrate(context.Background(), nil))
	require.NoError(t, module.Migrate(context.Background(), env.main))
	require.NoError(t, module.Migrate(context.Background(), env.main))
	assert.True(t, env.main.Migrator().HasTable(BillingCompensationTaskTableName))
	assert.True(t, env.main.Migrator().HasIndex(&BillingCompensationTask{}, "idx_ext_billing_compensation_tasks_request_id"))

	legacy := BillingCompensationTask{RequestId: "req-legacy-pending", UserId: 1, Status: legacyCompensationStatusPending}
	require.NoError(t, env.main.Create(&legacy).Error)
	require.NoError(t, module.Migrate(context.Background(), env.main))
	assert.Equal(t, CompensationStatusUnverifiedCandidate, mustGetTask(t, legacy.Id).Status)

	first := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-unique", UserId: 1})
	assert.Positive(t, first.Id)
	duplicate := BillingCompensationTask{RequestId: "req-unique", UserId: 2, Status: CompensationStatusUnverifiedCandidate}
	require.Error(t, env.main.Create(&duplicate).Error)
	var count int64
	require.NoError(t, env.main.Model(&BillingCompensationTask{}).Where("request_id = ?", "req-unique").Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestSettingDefaultsAndNormalization(t *testing.T) {
	setupBillingGuardTestEnv(t, false)
	common.OptionMapRWMutex.Lock()
	setting = Setting{Enabled: false, AuditIntervalSeconds: DefaultAuditIntervalSeconds, LookbackSeconds: DefaultLookbackSeconds, ScanBatchSize: DefaultScanBatchSize}
	common.OptionMapRWMutex.Unlock()
	New().RegisterConfig()
	registered, ok := config.GlobalConfig.Get(SettingName).(*Setting)
	require.True(t, ok)
	require.NotNil(t, registered)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{}))
	assert.Equal(t, Setting{Enabled: false, AuditIntervalSeconds: 60, LookbackSeconds: 3600, ScanBatchSize: 200}, GetSetting())

	assert.Equal(t, Setting{Enabled: false, AuditIntervalSeconds: 10, LookbackSeconds: 3600, ScanBatchSize: 200},
		NormalizeSetting(Setting{Enabled: false, AuditIntervalSeconds: 5, LookbackSeconds: -1, ScanBatchSize: 0}))
	assert.Equal(t, Setting{Enabled: true, AuditIntervalSeconds: 60, LookbackSeconds: 3600, ScanBatchSize: 200},
		NormalizeSetting(Setting{Enabled: true, AuditIntervalSeconds: 0, LookbackSeconds: 0, ScanBatchSize: -5}))
	assert.Equal(t, 120, NormalizeSetting(Setting{AuditIntervalSeconds: 120, LookbackSeconds: 600, ScanBatchSize: 50}).AuditIntervalSeconds)

	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_guard.enabled":                "true",
		"billing_guard.audit_interval_seconds": "30",
		"billing_guard.lookback_seconds":       "600",
		"billing_guard.scan_batch_size":        "50",
	}))
	assert.Equal(t, Setting{Enabled: true, AuditIntervalSeconds: 30, LookbackSeconds: 600, ScanBatchSize: 50}, GetSetting())
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"billing_guard.audit_interval_seconds": "5"}))
	assert.Equal(t, 10, GetSetting().AuditIntervalSeconds)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"billing_guard.audit_interval_seconds": "0"}))
	assert.Equal(t, 60, GetSetting().AuditIntervalSeconds)
}

func TestResolveDowngradeTargetPure(t *testing.T) {
	sub := func(id int, endTime int64, prev, upgrade, downgrade string) model.UserSubscription {
		return model.UserSubscription{Id: id, EndTime: endTime, PrevUserGroup: prev, UpgradeGroup: upgrade, DowngradeGroup: downgrade}
	}
	tests := []struct {
		name         string
		subs         []model.UserSubscription
		currentGroup string
		fallback     string
		want         string
	}{
		{"chain resolves base", []model.UserSubscription{sub(1, 100, "g0", "g1", ""), sub(2, 200, "g1", "g2", "")}, "g2", "g1", "g0"},
		{"unordered chain resolves base", []model.UserSubscription{sub(2, 200, "g1", "g2", ""), sub(1, 100, "g0", "g1", "")}, "g2", "g1", "g0"},
		{"three step chain resolves root", []model.UserSubscription{sub(3, 300, "g2", "g3", ""), sub(1, 100, "g0", "g1", ""), sub(2, 200, "g1", "g2", "")}, "g3", "g2", "g0"},
		{"branch conflict returns fallback", []model.UserSubscription{sub(1, 100, "g0", "g1", ""), sub(2, 200, "g0", "g2", "")}, "g2", "fb", "fb"},
		{"multiple base groups return fallback", []model.UserSubscription{sub(1, 100, "g0", "g1", ""), sub(2, 200, "h0", "h1", "")}, "g1", "fb", "fb"},
		{"current group not terminal returns fallback", []model.UserSubscription{sub(1, 100, "g0", "g1", ""), sub(2, 200, "g1", "g2", "")}, "g1", "fb", "fb"},
		{"cycle returns fallback", []model.UserSubscription{sub(1, 100, "g0", "g1", ""), sub(2, 200, "g1", "g0", "")}, "g0", "fb", "fb"},
		{"no mapping returns fallback", []model.UserSubscription{sub(1, 100, "", "g1", "")}, "g1", "fb", "fb"},
		{"explicit downgrade latest end_time wins", []model.UserSubscription{sub(1, 100, "g0", "g1", "vip"), sub(2, 200, "g1", "g2", "basic")}, "g2", "fb", "basic"},
		{"explicit downgrade same end_time larger id wins", []model.UserSubscription{sub(2, 200, "g0", "g1", "vip"), sub(1, 200, "g1", "g2", "basic")}, "g1", "fb", "vip"},
		{"explicit downgrade beats chain", []model.UserSubscription{sub(1, 100, "g0", "g1", "vip"), sub(2, 200, "g1", "g2", "")}, "g2", "fb", "vip"},
		{"empty fallback returns empty", nil, "g1", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ResolveDowngradeTarget(tc.subs, tc.currentGroup, tc.fallback))
		})
	}
}

func TestResolveExpiredSubscriptionDowngradeValidation(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	user := createBillingGuardUser(t, env.main, "sub-hook-user", "g2", 0)
	now := common.GetTimestamp()

	_, err := ResolveExpiredSubscriptionDowngrade(nil, user.Id, now, "g2", nil)
	require.Error(t, err)
	_, err = ResolveExpiredSubscriptionDowngrade(env.main, 0, now, "g2", nil)
	require.Error(t, err)
	target, err := ResolveExpiredSubscriptionDowngrade(env.main, user.Id, now, "g2", nil)
	require.NoError(t, err)
	assert.Empty(t, target)

	future := model.UserSubscription{UserId: user.Id, Status: "expired", EndTime: now + 100, PrevUserGroup: "g0", UpgradeGroup: "g2"}
	target, err = ResolveExpiredSubscriptionDowngrade(env.main, user.Id, now, "g2", []model.UserSubscription{future})
	require.NoError(t, err)
	assert.Empty(t, target)
	assert.Equal(t, "g2", loadBillingGuardUser(t, env.main, user.Id).Group)

	missing := model.UserSubscription{UserId: 9999, Status: "expired", EndTime: now - 10, PrevUserGroup: "g0", UpgradeGroup: "g2"}
	_, err = ResolveExpiredSubscriptionDowngrade(env.main, 9999, now, "g2", []model.UserSubscription{missing})
	require.Error(t, err)

	due := model.UserSubscription{UserId: user.Id, Status: "expired", EndTime: now - 10, PrevUserGroup: "g0", UpgradeGroup: "g2"}
	target, err = ResolveExpiredSubscriptionDowngrade(env.main, user.Id, now, "g2", []model.UserSubscription{due})
	require.NoError(t, err)
	assert.Equal(t, "g0", target)
	assert.Equal(t, "g0", loadBillingGuardUser(t, env.main, user.Id).Group)
}

func TestExpireDueSubscriptionsChainIntegration(t *testing.T) {
	t.Run("chain A and B expiring together resolves root", func(t *testing.T) {
		env := setupBillingGuardTestEnv(t, false)
		now := common.GetTimestamp()
		user := createBillingGuardUser(t, env.main, "chain-user", "g2", 0)
		require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user.Id, Status: "active", EndTime: now - 20, PrevUserGroup: "g0", UpgradeGroup: "g1"}).Error)
		require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user.Id, Status: "active", EndTime: now - 10, PrevUserGroup: "g1", UpgradeGroup: "g2"}).Error)
		expired, err := model.ExpireDueSubscriptions(100)
		require.NoError(t, err)
		assert.Equal(t, 2, expired)
		assert.Equal(t, "g0", loadBillingGuardUser(t, env.main, user.Id).Group)
		var activeCount int64
		require.NoError(t, env.main.Model(&model.UserSubscription{}).Where("user_id = ? AND status = ?", user.Id, "active").Count(&activeCount).Error)
		assert.Zero(t, activeCount)
	})

	t.Run("historical expired subscription is not part of this round", func(t *testing.T) {
		env := setupBillingGuardTestEnv(t, false)
		now := common.GetTimestamp()
		user := createBillingGuardUser(t, env.main, "history-user", "g2", 0)
		require.NoError(t, env.main.Create(&model.UserSubscription{
			UserId: user.Id, Status: "expired", EndTime: now - 86400,
			PrevUserGroup: "g8", UpgradeGroup: "g9", DowngradeGroup: "legacy-vip",
		}).Error)
		require.NoError(t, env.main.Create(&model.UserSubscription{
			UserId: user.Id, Status: "active", EndTime: now - 10, PrevUserGroup: "g1", UpgradeGroup: "g2",
		}).Error)
		expired, err := model.ExpireDueSubscriptions(100)
		require.NoError(t, err)
		assert.Equal(t, 1, expired)
		assert.Equal(t, "g1", loadBillingGuardUser(t, env.main, user.Id).Group)
	})

	t.Run("admin changed current group prevents downgrade", func(t *testing.T) {
		env := setupBillingGuardTestEnv(t, false)
		now := common.GetTimestamp()
		user := createBillingGuardUser(t, env.main, "changed-user", "vip", 0)
		require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user.Id, Status: "active", EndTime: now - 20, PrevUserGroup: "g0", UpgradeGroup: "g1"}).Error)
		require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user.Id, Status: "active", EndTime: now - 10, PrevUserGroup: "g1", UpgradeGroup: "g2"}).Error)
		expired, err := model.ExpireDueSubscriptions(100)
		require.NoError(t, err)
		assert.Equal(t, 2, expired)
		assert.Equal(t, "vip", loadBillingGuardUser(t, env.main, user.Id).Group)
	})

	t.Run("explicit downgrade group wins latest end time and id", func(t *testing.T) {
		env := setupBillingGuardTestEnv(t, false)
		now := common.GetTimestamp()
		user := createBillingGuardUser(t, env.main, "explicit-user", "g2", 0)
		require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user.Id, Status: "active", EndTime: now - 20, PrevUserGroup: "g0", UpgradeGroup: "g1", DowngradeGroup: "vip-old"}).Error)
		require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user.Id, Status: "active", EndTime: now - 10, PrevUserGroup: "g1", UpgradeGroup: "g2", DowngradeGroup: "vip-new"}).Error)
		expired, err := model.ExpireDueSubscriptions(100)
		require.NoError(t, err)
		assert.Equal(t, 2, expired)
		assert.Equal(t, "vip-new", loadBillingGuardUser(t, env.main, user.Id).Group)
	})

	t.Run("conflicting branches keep current group", func(t *testing.T) {
		env := setupBillingGuardTestEnv(t, false)
		now := common.GetTimestamp()
		user := createBillingGuardUser(t, env.main, "conflict-user", "g2", 0)
		require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user.Id, Status: "active", EndTime: now - 20, PrevUserGroup: "g0", UpgradeGroup: "g1"}).Error)
		require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user.Id, Status: "active", EndTime: now - 10, PrevUserGroup: "g0", UpgradeGroup: "g2"}).Error)
		expired, err := model.ExpireDueSubscriptions(100)
		require.NoError(t, err)
		assert.Equal(t, 2, expired)
		assert.Equal(t, "g2", loadBillingGuardUser(t, env.main, user.Id).Group)
	})

	t.Run("multiple roots keep current group", func(t *testing.T) {
		env := setupBillingGuardTestEnv(t, false)
		now := common.GetTimestamp()
		user := createBillingGuardUser(t, env.main, "roots-user", "g1", 0)
		require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user.Id, Status: "active", EndTime: now - 20, PrevUserGroup: "g0", UpgradeGroup: "g1"}).Error)
		require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user.Id, Status: "active", EndTime: now - 10, PrevUserGroup: "h0", UpgradeGroup: "h1"}).Error)
		expired, err := model.ExpireDueSubscriptions(100)
		require.NoError(t, err)
		assert.Equal(t, 2, expired)
		assert.Equal(t, "g1", loadBillingGuardUser(t, env.main, user.Id).Group)
	})

	t.Run("active upgraded subscription protects current group", func(t *testing.T) {
		env := setupBillingGuardTestEnv(t, false)
		now := common.GetTimestamp()
		user := createBillingGuardUser(t, env.main, "active-user", "g2", 0)
		require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user.Id, Status: "active", EndTime: now - 10, PrevUserGroup: "g0", UpgradeGroup: "g1"}).Error)
		require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user.Id, Status: "active", EndTime: now + 1000, PrevUserGroup: "g1", UpgradeGroup: "g2"}).Error)
		expired, err := model.ExpireDueSubscriptions(100)
		require.NoError(t, err)
		assert.Equal(t, 1, expired)
		assert.Equal(t, "g2", loadBillingGuardUser(t, env.main, user.Id).Group)
	})

	t.Run("hook error rolls back expiration transaction", func(t *testing.T) {
		env := setupBillingGuardTestEnv(t, false)
		now := common.GetTimestamp()
		user := createBillingGuardUser(t, env.main, "rollback-sub-user", "g2", 0)
		sub := model.UserSubscription{UserId: user.Id, Status: "active", EndTime: now - 10, PrevUserGroup: "g0", UpgradeGroup: "g2"}
		require.NoError(t, env.main.Create(&sub).Error)
		model.LocalSubscriptionExpiryDowngrade = func(*gorm.DB, int, int64, string, []model.UserSubscription) (string, error) {
			return "", errors.New("forced downgrade failure")
		}
		_, err := model.ExpireDueSubscriptions(100)
		require.ErrorContains(t, err, "forced downgrade failure")
		var reloaded model.UserSubscription
		require.NoError(t, env.main.First(&reloaded, sub.Id).Error)
		assert.Equal(t, "active", reloaded.Status)
		assert.Equal(t, "g2", loadBillingGuardUser(t, env.main, user.Id).Group)
	})
}

func TestAdminSubscriptionPathsKeepUpstreamFallback(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	now := common.GetTimestamp()
	user := createBillingGuardUser(t, env.main, "admin-cancel-user", "g2", 0)
	require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user.Id, Status: "expired", EndTime: now - 100, PrevUserGroup: "g0", UpgradeGroup: "g1"}).Error)
	cancelSub := model.UserSubscription{UserId: user.Id, Status: "active", EndTime: now + 1000, PrevUserGroup: "g1", UpgradeGroup: "g2"}
	require.NoError(t, env.main.Create(&cancelSub).Error)
	_, err := model.AdminInvalidateUserSubscription(cancelSub.Id)
	require.NoError(t, err)
	assert.Equal(t, "g1", loadBillingGuardUser(t, env.main, user.Id).Group)
	var reloaded model.UserSubscription
	require.NoError(t, env.main.First(&reloaded, cancelSub.Id).Error)
	assert.Equal(t, "cancelled", reloaded.Status)

	user2 := createBillingGuardUser(t, env.main, "admin-delete-user", "g2", 0)
	deleteSub := model.UserSubscription{UserId: user2.Id, Status: "active", EndTime: now + 1000, PrevUserGroup: "g1", UpgradeGroup: "g2"}
	require.NoError(t, env.main.Create(&deleteSub).Error)
	_, err = model.AdminDeleteUserSubscription(deleteSub.Id)
	require.NoError(t, err)
	assert.Equal(t, "g1", loadBillingGuardUser(t, env.main, user2.Id).Group)
	require.Error(t, env.main.First(&model.UserSubscription{}, deleteSub.Id).Error)

	user3 := createBillingGuardUser(t, env.main, "admin-explicit-user", "g2", 0)
	explicitSub := model.UserSubscription{UserId: user3.Id, Status: "active", EndTime: now + 1000, PrevUserGroup: "g1", UpgradeGroup: "g2", DowngradeGroup: "vip"}
	require.NoError(t, env.main.Create(&explicitSub).Error)
	_, err = model.AdminInvalidateUserSubscription(explicitSub.Id)
	require.NoError(t, err)
	assert.Equal(t, "vip", loadBillingGuardUser(t, env.main, user3.Id).Group)
}

func TestRegisterEarlyHooksInstallsResolver(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	model.LocalSubscriptionExpiryDowngrade = nil
	New().RegisterEarlyHooks()
	require.NotNil(t, model.LocalSubscriptionExpiryDowngrade)
	user := createBillingGuardUser(t, env.main, "hook-user", "g2", 0)
	now := common.GetTimestamp()
	subA := model.UserSubscription{UserId: user.Id, Status: "expired", EndTime: now - 20, PrevUserGroup: "g0", UpgradeGroup: "g1"}
	subB := model.UserSubscription{UserId: user.Id, Status: "expired", EndTime: now - 10, PrevUserGroup: "g1", UpgradeGroup: "g2"}
	target, err := model.LocalSubscriptionExpiryDowngrade(env.main, user.Id, now, "g2", []model.UserSubscription{subA, subB})
	require.NoError(t, err)
	assert.Equal(t, "g0", target)
}

func TestAuditRecordsUnverifiedCandidatesOnly(t *testing.T) {
	env := setupBillingGuardTestEnv(t, true)
	now := common.GetTimestamp()
	longContent := "upstream failed: " + strings.Repeat("x", 600)
	errorLog := insertBillingGuardLog(t, env.log, model.Log{
		UserId:    7,
		TokenId:   9,
		RequestId: "req-audit-1",
		Type:      model.LogTypeError,
		Content:   longContent,
		ModelName: "gpt-x",
		ChannelId: 3,
		Other:     `{"error_code":"upstream_error","error_type":"upstream_error","status_code":502,"request_path":"/v1/chat/completions"}`,
	})
	// The following must never become candidates: 4xx, pre-charge codes,
	// settled/refunded logs, other settlement evidence, malformed metadata,
	// missing request id/user, and records outside the lookback window.
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "req-4xx", Type: model.LogTypeError, CreatedAt: now, Other: `{"error_code":"upstream_error","status_code":400}`})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "req-429", Type: model.LogTypeError, CreatedAt: now, Other: `{"error_code":"upstream_error","status_code":429}`})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "req-precharge", Type: model.LogTypeError, CreatedAt: now, Other: `{"error_code":"pre_consume_token_quota_failed","status_code":502}`})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "req-consume", Type: model.LogTypeError, CreatedAt: now, Other: `{"error_code":"upstream_error","status_code":502}`})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "req-consume", Type: model.LogTypeConsume, CreatedAt: now})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "req-refund", Type: model.LogTypeError, CreatedAt: now, Other: `{"error_code":"upstream_error","status_code":502}`})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "req-refund", Type: model.LogTypeRefund, CreatedAt: now})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "req-settlement-failure", Type: model.LogTypeError, CreatedAt: now, Other: `{"error_code":"upstream_error","status_code":502,"settlement_failure":{"expected_quota":10,"commit_unknown":false}}`})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "req-sub-consumed", Type: model.LogTypeError, CreatedAt: now, Other: `{"error_code":"upstream_error","status_code":502,"subscription_consumed":100}`})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "req-sub-delta", Type: model.LogTypeError, CreatedAt: now, Other: `{"error_code":"upstream_error","status_code":502,"subscription_post_delta":-50}`})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "req-bad-other", Type: model.LogTypeError, CreatedAt: now, Other: `{bad`})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "req-no-status", Type: model.LogTypeError, CreatedAt: now})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 0, RequestId: "req-no-user", Type: model.LogTypeError, CreatedAt: now, Other: `{"error_code":"upstream_error","status_code":502}`})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "", Type: model.LogTypeError, CreatedAt: now, Other: `{"error_code":"upstream_error","status_code":502}`})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "   ", Type: model.LogTypeError, CreatedAt: now, Other: `{"error_code":"upstream_error","status_code":502}`})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "req-old", Type: model.LogTypeError, CreatedAt: now - 7200, Other: `{"error_code":"upstream_error","status_code":502}`})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "req-dup", Type: model.LogTypeError, CreatedAt: now, Other: `{"error_code":"upstream_error","status_code":502}`})
	insertBillingGuardLog(t, env.log, model.Log{UserId: 1, RequestId: "req-dup", Type: model.LogTypeError, CreatedAt: now, Other: `{"error_code":"upstream_error","status_code":502}`})

	created, scanned, err := AuditRecentFailedRequests(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 2, created)
	assert.GreaterOrEqual(t, scanned, 10)

	var tasks []BillingCompensationTask
	require.NoError(t, env.main.Order("request_id asc").Find(&tasks).Error)
	require.Len(t, tasks, 2)
	assert.Equal(t, "req-audit-1", tasks[0].RequestId)
	assert.Equal(t, "req-dup", tasks[1].RequestId)
	for _, task := range tasks {
		assert.Equal(t, CompensationStatusUnverifiedCandidate, task.Status)
		assert.Zero(t, task.Amount)
		assert.Equal(t, compensationReasonUnsettledFailure, task.Reason)
		assert.Positive(t, task.CreatedAt)
		assert.Positive(t, task.UpdatedAt)
	}
	task := tasks[0]
	assert.Equal(t, 7, task.UserId)
	assert.Equal(t, 9, task.TokenId)
	assert.Equal(t, errorLog.Id, task.ErrorLogId)

	var evidence CompensationEvidence
	require.NoError(t, common.UnmarshalJsonStr(task.Evidence, &evidence))
	assert.Equal(t, errorLog.Id, evidence.ErrorLogId)
	assert.Equal(t, errorLog.CreatedAt, evidence.LogCreatedAt)
	assert.Equal(t, "req-audit-1", evidence.RequestId)
	assert.Equal(t, 7, evidence.UserId)
	assert.Equal(t, 9, evidence.TokenId)
	assert.Equal(t, "gpt-x", evidence.ModelName)
	assert.Equal(t, 3, evidence.ChannelId)
	assert.Equal(t, "upstream_error", evidence.ErrorCode)
	assert.Equal(t, "upstream_error", evidence.ErrorType)
	assert.Equal(t, 502, evidence.StatusCode)
	assert.Equal(t, "/v1/chat/completions", evidence.RequestPath)
	assert.Equal(t, compensationReviewWarning, evidence.ReviewWarning)
	assert.NotEmpty(t, evidence.ReviewWarning)
	assert.Equal(t, maxEvidenceMessageRunes+3, len([]rune(evidence.MessageExcerpt)))

	var rawEvidence map[string]any
	require.NoError(t, common.UnmarshalJsonStr(task.Evidence, &rawEvidence))
	for _, key := range []string{"token_name", "token", "secret", "api_key", "username", "ip"} {
		assert.NotContains(t, rawEvidence, key)
	}

	created, scanned, err = AuditRecentFailedRequests(context.Background())
	require.NoError(t, err)
	assert.Zero(t, created)
	assert.GreaterOrEqual(t, scanned, 10)
	var count int64
	require.NoError(t, env.main.Model(&BillingCompensationTask{}).Count(&count).Error)
	assert.Equal(t, int64(2), count)
}

func TestAuditSkipsWhenLogDBUnavailable(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-skip", Type: model.LogTypeError, Other: `{"status_code":502}`})
	originalLogDB := model.LOG_DB
	model.LOG_DB = nil
	created, scanned, err := AuditRecentFailedRequests(context.Background())
	require.NoError(t, err)
	assert.Zero(t, created)
	assert.Zero(t, scanned)

	model.LOG_DB = originalLogDB
	common.SetLogDatabaseType(common.DatabaseTypeClickHouse)
	created, scanned, err = AuditRecentFailedRequests(context.Background())
	require.NoError(t, err)
	assert.Zero(t, created)
	assert.Zero(t, scanned)
	common.SetLogDatabaseType(common.DatabaseTypeSQLite)

	originalDB := model.DB
	model.DB = nil
	_, _, err = AuditRecentFailedRequests(context.Background())
	require.Error(t, err)
	model.DB = originalDB
	var count int64
	require.NoError(t, env.main.Model(&BillingCompensationTask{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestExecuteCompensationTaskStateMachineAndWalletCredit(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	user := createBillingGuardUser(t, env.main, "exec-user", "default", 1000)
	task := createCompensationTaskForTest(t, env.main, BillingCompensationTask{
		RequestId: "req-exec-1", UserId: user.Id, TokenId: 3, Notes: "initial",
	})
	require.Error(t, ExecuteCompensationTask(task.Id, 42, "not confirmed"))
	assert.Equal(t, CompensationStatusUnverifiedCandidate, mustGetTask(t, task.Id).Status)
	assert.Equal(t, 1000, loadBillingGuardUser(t, env.main, user.Id).Quota)

	require.Error(t, ConfirmCompensationTask(task.Id, 0, "bad"))
	require.Error(t, ConfirmCompensationTask(task.Id, -5, "bad"))
	require.Error(t, ConfirmCompensationTask(task.Id, common.MaxWalletQuota+1, "bad"))
	require.NoError(t, ConfirmCompensationTask(task.Id, 250, "manual ok"))
	confirmed := mustGetTask(t, task.Id)
	assert.Equal(t, CompensationStatusConfirmed, confirmed.Status)
	assert.Equal(t, 250, confirmed.Amount)
	assert.Equal(t, "manual ok", confirmed.Notes)
	require.NoError(t, ConfirmCompensationTask(task.Id, 250, "manual ok 2"))
	assert.Equal(t, "manual ok 2", mustGetTask(t, task.Id).Notes)

	require.NoError(t, ExecuteCompensationTask(task.Id, 42, "paid"))
	reloaded, err := GetCompensationTask(task.Id)
	require.NoError(t, err)
	assert.Equal(t, CompensationStatusExecuted, reloaded.Status)
	assert.Equal(t, 250, reloaded.Amount)
	assert.Equal(t, 42, reloaded.ExecutedBy)
	assert.Positive(t, reloaded.ExecutedAt)
	assert.Equal(t, "paid", reloaded.Notes)
	assert.Empty(t, reloaded.LastError)
	assert.Equal(t, 1250, loadBillingGuardUser(t, env.main, user.Id).Quota)

	var logs []model.Log
	require.NoError(t, env.main.Where("user_id = ? AND type = ?", user.Id, model.LogTypeSystem).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Contains(t, logs[0].Content, "Billing compensation applied")
	assert.Contains(t, logs[0].Content, "req-exec-1")
	assert.Contains(t, logs[0].Content, "operator #42")
	assert.Contains(t, logs[0].Content, "Only wallet quota was compensated")

	require.Error(t, ExecuteCompensationTask(task.Id, 42, "again"))
	assert.Equal(t, 1250, loadBillingGuardUser(t, env.main, user.Id).Quota)
	require.Error(t, ConfirmCompensationTask(task.Id, 100, "late"))
	require.Error(t, DismissCompensationTask(task.Id, "late"))
	var logCount int64
	require.NoError(t, env.main.Model(&model.Log{}).Where("user_id = ? AND type = ?", user.Id, model.LogTypeSystem).Count(&logCount).Error)
	assert.Equal(t, int64(1), logCount)

	dismissTask := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-dismiss", UserId: user.Id, Status: CompensationStatusConfirmed, Amount: 30})
	require.NoError(t, DismissCompensationTask(dismissTask.Id, "not needed"))
	assert.Equal(t, CompensationStatusDismissed, mustGetTask(t, dismissTask.Id).Status)
	require.Error(t, ExecuteCompensationTask(dismissTask.Id, 1, ""))
	assert.Equal(t, 1250, loadBillingGuardUser(t, env.main, user.Id).Quota)

	limitUser := createBillingGuardUser(t, env.main, "limit-user", "default", 0)
	require.NoError(t, env.main.Model(&model.User{}).Where("id = ?", limitUser.Id).Update("quota", common.MaxWalletQuota-10).Error)
	limitTask := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-limit", UserId: limitUser.Id, Status: CompensationStatusConfirmed, Amount: 20})
	require.Error(t, ExecuteCompensationTask(limitTask.Id, 1, ""))
	failed := mustGetTask(t, limitTask.Id)
	assert.Equal(t, CompensationStatusFailed, failed.Status)
	assert.Contains(t, failed.LastError, "quota limit exceeded")
	assert.Equal(t, common.MaxWalletQuota-10, loadBillingGuardUser(t, env.main, limitUser.Id).Quota)
	require.NoError(t, ConfirmCompensationTask(limitTask.Id, 10, "retry lower amount"))
	assert.Equal(t, CompensationStatusConfirmed, mustGetTask(t, limitTask.Id).Status)
	require.NoError(t, ExecuteCompensationTask(limitTask.Id, 1, ""))
	assert.Equal(t, common.MaxWalletQuota, loadBillingGuardUser(t, env.main, limitUser.Id).Quota)
	assert.Equal(t, CompensationStatusExecuted, mustGetTask(t, limitTask.Id).Status)

	missingTask := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-missing-user", UserId: 9999, Status: CompensationStatusConfirmed, Amount: 50})
	require.Error(t, ExecuteCompensationTask(missingTask.Id, 1, ""))
	assert.Equal(t, CompensationStatusFailed, mustGetTask(t, missingTask.Id).Status)
	assert.NotEmpty(t, mustGetTask(t, missingTask.Id).LastError)

	zeroTask := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-zero", UserId: user.Id, Status: CompensationStatusConfirmed, Amount: 0})
	require.EqualError(t, ExecuteCompensationTask(zeroTask.Id, 1, ""), "compensation amount must be positive")
	assert.Equal(t, CompensationStatusConfirmed, mustGetTask(t, zeroTask.Id).Status)
	assert.Equal(t, 1250, loadBillingGuardUser(t, env.main, user.Id).Quota)

	batchTask := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-batch", UserId: user.Id, Status: CompensationStatusConfirmed, Amount: 10})
	common.BatchUpdateEnabled = true
	require.ErrorContains(t, ExecuteCompensationTask(batchTask.Id, 1, ""), "BATCH_UPDATE_ENABLED=false")
	common.BatchUpdateEnabled = false
	assert.Equal(t, CompensationStatusConfirmed, mustGetTask(t, batchTask.Id).Status)
	assert.Equal(t, 1250, loadBillingGuardUser(t, env.main, user.Id).Quota)

	logDB := model.LOG_DB
	model.LOG_DB = nil
	require.NoError(t, ExecuteCompensationTask(batchTask.Id, 1, ""))
	assert.Equal(t, 1260, loadBillingGuardUser(t, env.main, user.Id).Quota)
	model.LOG_DB = logDB

	require.Error(t, ExecuteCompensationTask(0, 1, ""))
	require.Error(t, ConfirmCompensationTask(9999, 10, ""))
	require.Error(t, DismissCompensationTask(9999, ""))
}

func TestExecuteCompensationTaskConcurrentOnlyCreditsOnce(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	user := createBillingGuardUser(t, env.main, "concurrent-user", "default", 500)
	task := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-concurrent", UserId: user.Id, Status: CompensationStatusConfirmed, Amount: 100})
	const workers = 10
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- ExecuteCompensationTask(task.Id, 7, "concurrent")
		}()
	}
	wg.Wait()
	close(errs)
	successCount := 0
	for err := range errs {
		if err == nil {
			successCount++
		}
	}
	assert.Equal(t, 1, successCount)
	assert.Equal(t, 600, loadBillingGuardUser(t, env.main, user.Id).Quota)
	assert.Equal(t, CompensationStatusExecuted, mustGetTask(t, task.Id).Status)
	var logCount int64
	require.NoError(t, env.main.Model(&model.Log{}).Where("user_id = ? AND type = ?", user.Id, model.LogTypeSystem).Count(&logCount).Error)
	assert.Equal(t, int64(1), logCount)
}

func TestExecuteCompensationTaskUnknownCommitNeverRetries(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	user := createBillingGuardUser(t, env.main, "unknown-user", "default", 500)
	task := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-unknown", UserId: user.Id, Status: CompensationStatusConfirmed, Amount: 100})

	originalSettle := settleWalletQuota
	t.Cleanup(func() { settleWalletQuota = originalSettle })
	calls := 0
	settleWalletQuota = func(int, int, *model.SettlementToken) error {
		calls++
		return fmt.Errorf("%w: commit timeout", model.ErrSettlementCommitUnknown)
	}
	err := ExecuteCompensationTask(task.Id, 77, "")
	require.ErrorIs(t, err, ErrCompensationSettlementUnknown)
	assert.Equal(t, 1, calls)
	unknownTask := mustGetTask(t, task.Id)
	assert.Equal(t, CompensationStatusUnknown, unknownTask.Status)
	assert.Contains(t, unknownTask.LastError, "operator #77")
	assert.Contains(t, unknownTask.LastError, "commit timeout")
	assert.Equal(t, 500, loadBillingGuardUser(t, env.main, user.Id).Quota)

	require.Error(t, ExecuteCompensationTask(task.Id, 77, ""))
	require.Error(t, ConfirmCompensationTask(task.Id, 100, "retry"))
	require.Error(t, DismissCompensationTask(task.Id, "retry"))
	assert.Equal(t, 1, calls)
	assert.Equal(t, 500, loadBillingGuardUser(t, env.main, user.Id).Quota)
	assert.Equal(t, CompensationStatusUnknown, mustGetTask(t, task.Id).Status)

	failedTask := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-failed", UserId: user.Id, Status: CompensationStatusConfirmed, Amount: 40})
	settleWalletQuota = func(int, int, *model.SettlementToken) error {
		calls++
		return errors.New("temporary database error")
	}
	require.ErrorContains(t, ExecuteCompensationTask(failedTask.Id, 77, ""), "temporary database error")
	assert.Equal(t, CompensationStatusFailed, mustGetTask(t, failedTask.Id).Status)
	assert.Contains(t, mustGetTask(t, failedTask.Id).LastError, "temporary database error")
	require.NoError(t, ConfirmCompensationTask(failedTask.Id, 40, "retry after fix"))
	assert.Equal(t, CompensationStatusConfirmed, mustGetTask(t, failedTask.Id).Status)

	settleWalletQuota = originalSettle
	require.NoError(t, ExecuteCompensationTask(failedTask.Id, 77, ""))
	assert.Equal(t, CompensationStatusExecuted, mustGetTask(t, failedTask.Id).Status)
	assert.Equal(t, 540, loadBillingGuardUser(t, env.main, user.Id).Quota)
}

func TestExecuteCompensationTaskRedisCacheSync(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	require.NoError(t, client.Ping(context.Background()).Err())
	common.RedisEnabled = true
	common.RDB = client
	t.Cleanup(func() { _ = client.Close() })

	user := createBillingGuardUser(t, env.main, "redis-user", "default", 1000)
	cached, err := model.GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 1000, cached.Quota)
	key := fmt.Sprintf("user:%d", user.Id)
	server.HSet(key, "QuotaGeneration", "gen-test")
	require.Equal(t, "1000", server.HGet(key, "Quota"))

	task := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-redis", UserId: user.Id, Status: CompensationStatusConfirmed, Amount: 250})
	require.NoError(t, ExecuteCompensationTask(task.Id, 1, ""))
	assert.Equal(t, 1250, loadBillingGuardUser(t, env.main, user.Id).Quota)
	assert.Equal(t, "1250", server.HGet(key, "Quota"))
	assert.Equal(t, "gen-test", server.HGet(key, "QuotaGeneration"))

	server.Del(key)
	missTask := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-redis-miss", UserId: user.Id, Status: CompensationStatusConfirmed, Amount: 50})
	model.LOG_DB = nil
	require.NoError(t, ExecuteCompensationTask(missTask.Id, 1, ""))
	model.LOG_DB = env.log
	assert.Equal(t, 1300, loadBillingGuardUser(t, env.main, user.Id).Quota)
	assert.False(t, server.Exists(key))
	rehydrated, err := model.GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 1300, rehydrated.Quota)
}

func TestRootAuthRequiredForMutationRoutes(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	previousSecret := common.SessionSecret
	common.SessionSecret = "billingguard-root-auth-test-secret"
	t.Cleanup(func() { common.SessionSecret = previousSecret })
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Unix()))

	admin := createBillingGuardUser(t, env.main, "route-admin", "default", 100)
	admin.Role = common.RoleAdminUser
	require.NoError(t, env.main.Model(&model.User{}).Where("id = ?", admin.Id).Update("role", admin.Role).Error)
	root := createBillingGuardUser(t, env.main, "route-root", "default", 100)
	root.Role = common.RoleRootUser
	require.NoError(t, env.main.Model(&model.User{}).Where("id = ?", root.Id).Update("role", root.Role).Error)

	adminBundle, err := service.CreateLoginSession(admin.Id, "password", "127.0.0.1", "billingguard-test")
	require.NoError(t, err)
	rootBundle, err := service.CreateLoginSession(root.Id, "password", "127.0.0.1", "billingguard-test")
	require.NoError(t, err)

	task := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-auth", UserId: root.Id})
	engine := gin.New()
	New().RegisterAPIRoutes(engine.Group("/api"))

	request := func(method, target, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}

	listResp := request(http.MethodGet, "/api/ext/billingguard/compensation-tasks", adminBundle.AccessToken, "")
	assert.Equal(t, http.StatusOK, listResp.Code)
	for _, target := range []string{
		"/api/ext/billingguard/compensation-tasks/" + strconv.Itoa(task.Id) + "/confirm",
		"/api/ext/billingguard/compensation-tasks/" + strconv.Itoa(task.Id) + "/dismiss",
		"/api/ext/billingguard/compensation-tasks/" + strconv.Itoa(task.Id) + "/execute",
		"/api/ext/billingguard/audit/run",
	} {
		body := ""
		if strings.HasSuffix(target, "/confirm") {
			body = `{"amount":100,"notes":"root only"}`
		}
		resp := request(http.MethodPost, target, adminBundle.AccessToken, body)
		assert.Equal(t, http.StatusForbidden, resp.Code, target)
	}

	confirmResp := request(http.MethodPost, "/api/ext/billingguard/compensation-tasks/"+strconv.Itoa(task.Id)+"/confirm", rootBundle.AccessToken, `{"amount":100,"notes":"root only"}`)
	assert.Equal(t, http.StatusOK, confirmResp.Code, confirmResp.Body.String())
	var confirmed billingGuardTestResponse
	require.NoError(t, common.Unmarshal(confirmResp.Body.Bytes(), &confirmed))
	assert.True(t, confirmed.Success)

	executeResp := request(http.MethodPost, "/api/ext/billingguard/compensation-tasks/"+strconv.Itoa(task.Id)+"/execute", rootBundle.AccessToken, `{"notes":"root paid"}`)
	assert.Equal(t, http.StatusOK, executeResp.Code, executeResp.Body.String())
	var executed billingGuardTestResponse
	require.NoError(t, common.Unmarshal(executeResp.Body.Bytes(), &executed))
	assert.True(t, executed.Success)
	assert.Equal(t, 200, loadBillingGuardUser(t, env.main, root.Id).Quota)

	auditResp := request(http.MethodPost, "/api/ext/billingguard/audit/run", rootBundle.AccessToken, "")
	assert.Equal(t, http.StatusOK, auditResp.Code, auditResp.Body.String())
}

func TestAuditHandlerRun(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	handler := newAuditHandler()
	assert.Equal(t, AuditTaskType, handler.Type())
	assert.True(t, handler.Enabled())
	assert.Equal(t, time.Minute, handler.Interval())
	assert.Nil(t, handler.NewPayload())

	withBillingGuardSetting(t, Setting{Enabled: false, AuditIntervalSeconds: 5, LookbackSeconds: 3600, ScanBatchSize: 200})
	assert.False(t, handler.Enabled())
	assert.Equal(t, 10*time.Second, handler.Interval())

	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-task-1", Type: model.LogTypeError, Other: `{"status_code":502,"error_code":"upstream_error"}`})
	task := createAndClaimAuditTask(t, "runner-1")
	handler.Run(context.Background(), task, "runner-1")
	finished := loadAuditSystemTask(t, task.TaskID)
	assert.Equal(t, model.SystemTaskStatusSucceeded, finished.Status)
	assert.Empty(t, finished.Error)
	var result AuditResult
	require.NoError(t, common.UnmarshalJsonStr(finished.Result, &result))
	assert.Equal(t, 1, result.CreatedCount)
	assert.GreaterOrEqual(t, result.Scanned, 1)
	var candidate BillingCompensationTask
	require.NoError(t, env.main.Where("request_id = ?", "req-task-1").Take(&candidate).Error)
	assert.Equal(t, CompensationStatusUnverifiedCandidate, candidate.Status)

	require.NoError(t, env.main.Migrator().DropTable(&BillingCompensationTask{}))
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-task-2", Type: model.LogTypeError, Other: `{"status_code":502,"error_code":"upstream_error"}`})
	failedTask := createAndClaimAuditTask(t, "runner-2")
	handler.Run(context.Background(), failedTask, "runner-2")
	finished = loadAuditSystemTask(t, failedTask.TaskID)
	assert.Equal(t, model.SystemTaskStatusFailed, finished.Status)
	assert.NotEmpty(t, finished.Error)

	handler.Run(context.Background(), nil, "runner-2")
	stop, err := New().StartJobs(context.Background())
	require.NoError(t, err)
	assert.Nil(t, stop)
}

func TestModuleRoutes(t *testing.T) {
	setupBillingGuardTestEnv(t, false)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	api := engine.Group("/api")
	module := New()
	assert.Equal(t, "billingguard", module.Name())
	module.RegisterAPIRoutes(api)
	module.RegisterAPIRoutes(nil)
	routes := make(map[string]bool)
	for _, route := range engine.Routes() {
		routes[route.Method+" "+route.Path] = true
	}
	for _, want := range []string{
		"GET /api/ext/billingguard/compensation-tasks",
		"GET /api/ext/billingguard/compensation-tasks/:id",
		"POST /api/ext/billingguard/compensation-tasks/:id/confirm",
		"POST /api/ext/billingguard/compensation-tasks/:id/dismiss",
		"POST /api/ext/billingguard/compensation-tasks/:id/execute",
		"POST /api/ext/billingguard/audit/run",
	} {
		assert.True(t, routes[want], want)
	}
}

func TestCompensationTaskQueryAndConfirmHandlers(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	user := createBillingGuardUser(t, env.main, "handler-user", "default", 100)
	task := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-handler-1", UserId: user.Id})
	createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-handler-2", UserId: user.Id, Status: CompensationStatusDismissed})

	response := callBillingGuardHandler(t, http.MethodGet, "/api/ext/billingguard/compensation-tasks", "", nil, 0, HandleListCompensationTasks)
	require.True(t, response.Success, response.Message)
	var list CompensationTaskList
	require.NoError(t, common.Unmarshal(response.Data, &list))
	assert.Equal(t, int64(2), list.Total)
	assert.Len(t, list.Items, 2)
	assert.Equal(t, 1, list.Page)
	assert.Equal(t, 20, list.PageSize)

	response = callBillingGuardHandler(t, http.MethodGet, "/api/ext/billingguard/compensation-tasks?status=unverified_candidate&page=1&page_size=10", "", nil, 0, HandleListCompensationTasks)
	require.True(t, response.Success, response.Message)
	list = CompensationTaskList{}
	require.NoError(t, common.Unmarshal(response.Data, &list))
	assert.Equal(t, int64(1), list.Total)
	require.Len(t, list.Items, 1)
	assert.Equal(t, task.Id, list.Items[0].Id)

	for _, target := range []string{
		"/api/ext/billingguard/compensation-tasks?status=pending",
		"/api/ext/billingguard/compensation-tasks?status=bogus",
		"/api/ext/billingguard/compensation-tasks?page=abc",
		"/api/ext/billingguard/compensation-tasks?page_size=0",
	} {
		response = callBillingGuardHandler(t, http.MethodGet, target, "", nil, 0, HandleListCompensationTasks)
		assert.False(t, response.Success, target)
	}

	response = callBillingGuardHandler(t, http.MethodGet, "/api/ext/billingguard/compensation-tasks/"+strconv.Itoa(task.Id), "", taskIDParams(task.Id), 0, HandleGetCompensationTask)
	require.True(t, response.Success, response.Message)
	response = callBillingGuardHandler(t, http.MethodGet, "/api/ext/billingguard/compensation-tasks/9999", "", taskIDParams(9999), 0, HandleGetCompensationTask)
	assert.False(t, response.Success)
	response = callBillingGuardHandler(t, http.MethodGet, "/api/ext/billingguard/compensation-tasks/abc", "", gin.Params{{Key: "id", Value: "abc"}}, 0, HandleGetCompensationTask)
	assert.False(t, response.Success)

	response = callBillingGuardHandler(t, http.MethodPost, "/api/ext/billingguard/compensation-tasks/confirm", `{"amount":100,"notes":"confirmed"}`, taskIDParams(task.Id), 0, HandleConfirmCompensationTask)
	require.True(t, response.Success, response.Message)
	var confirmed BillingCompensationTask
	require.NoError(t, common.Unmarshal(response.Data, &confirmed))
	assert.Equal(t, CompensationStatusConfirmed, confirmed.Status)
	assert.Equal(t, 100, confirmed.Amount)
	assert.Equal(t, "confirmed", confirmed.Notes)
	response = callBillingGuardHandler(t, http.MethodPost, "/api/ext/billingguard/compensation-tasks/confirm", `{"amount":0}`, taskIDParams(task.Id), 0, HandleConfirmCompensationTask)
	assert.False(t, response.Success)
	assert.Contains(t, response.Message, "compensation amount must be positive")
	response = callBillingGuardHandler(t, http.MethodPost, "/api/ext/billingguard/compensation-tasks/confirm", `{bad`, taskIDParams(task.Id), 0, HandleConfirmCompensationTask)
	assert.False(t, response.Success)
}

func TestCompensationTaskExecuteDismissAndAuditHandlers(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	user := createBillingGuardUser(t, env.main, "handler-exec-user", "default", 500)
	task := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-handler-exec", UserId: user.Id, Status: CompensationStatusConfirmed, Amount: 100})

	response := callBillingGuardHandler(t, http.MethodPost, "/api/ext/billingguard/compensation-tasks/execute", `{"notes":"paid"}`, taskIDParams(task.Id), 77, HandleExecuteCompensationTask)
	require.True(t, response.Success, response.Message)
	var executed BillingCompensationTask
	require.NoError(t, common.Unmarshal(response.Data, &executed))
	assert.Equal(t, CompensationStatusExecuted, executed.Status)
	assert.Equal(t, 77, executed.ExecutedBy)
	assert.Equal(t, "paid", executed.Notes)
	assert.Equal(t, 600, loadBillingGuardUser(t, env.main, user.Id).Quota)

	response = callBillingGuardHandler(t, http.MethodPost, "/api/ext/billingguard/compensation-tasks/execute", `{}`, taskIDParams(task.Id), 77, HandleExecuteCompensationTask)
	assert.False(t, response.Success)
	assert.Equal(t, 600, loadBillingGuardUser(t, env.main, user.Id).Quota)

	dismissTask := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-handler-dismiss", UserId: user.Id})
	response = callBillingGuardHandler(t, http.MethodPost, "/api/ext/billingguard/compensation-tasks/dismiss", `{"notes":"duplicate"}`, taskIDParams(dismissTask.Id), 0, HandleDismissCompensationTask)
	require.True(t, response.Success, response.Message)
	var dismissed BillingCompensationTask
	require.NoError(t, common.Unmarshal(response.Data, &dismissed))
	assert.Equal(t, CompensationStatusDismissed, dismissed.Status)
	assert.Equal(t, "duplicate", dismissed.Notes)
	response = callBillingGuardHandler(t, http.MethodPost, "/api/ext/billingguard/compensation-tasks/execute", "", taskIDParams(dismissTask.Id), 77, HandleExecuteCompensationTask)
	assert.False(t, response.Success)
	response = callBillingGuardHandler(t, http.MethodPost, "/api/ext/billingguard/compensation-tasks/execute", "", gin.Params{{Key: "id", Value: "bad"}}, 77, HandleExecuteCompensationTask)
	assert.False(t, response.Success)

	insertBillingGuardLog(t, env.main, model.Log{UserId: user.Id, RequestId: "req-handler-audit", Type: model.LogTypeError, Other: `{"status_code":502,"error_code":"upstream_error"}`})
	response = callBillingGuardHandler(t, http.MethodPost, "/api/ext/billingguard/audit/run", "", nil, 0, HandleRunAudit)
	require.True(t, response.Success, response.Message)
	var auditResult AuditResult
	require.NoError(t, common.Unmarshal(response.Data, &auditResult))
	assert.Equal(t, 1, auditResult.CreatedCount)
	assert.GreaterOrEqual(t, auditResult.Scanned, 1)

	originalLogDB := model.LOG_DB
	model.LOG_DB = nil
	response = callBillingGuardHandler(t, http.MethodPost, "/api/ext/billingguard/audit/run", "", nil, 0, HandleRunAudit)
	require.True(t, response.Success, response.Message)
	auditResult = AuditResult{}
	require.NoError(t, common.Unmarshal(response.Data, &auditResult))
	assert.Zero(t, auditResult.CreatedCount)
	assert.Zero(t, auditResult.Scanned)
	model.LOG_DB = originalLogDB
}
