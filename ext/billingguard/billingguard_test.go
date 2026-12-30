package billingguard

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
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
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedisEnabled := common.RedisEnabled
	previousErrorWriter := gin.DefaultErrorWriter
	previousHook := model.LocalSubscriptionDowngradeTarget
	common.OptionMapRWMutex.RLock()
	previousSetting := setting
	common.OptionMapRWMutex.RUnlock()

	gin.DefaultErrorWriter = io.Discard
	common.RedisEnabled = false
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.OptionMapRWMutex.Lock()
	setting = Setting{
		Enabled:              true,
		AuditIntervalSeconds: DefaultAuditIntervalSeconds,
		LookbackSeconds:      DefaultLookbackSeconds,
		ScanBatchSize:        DefaultScanBatchSize,
	}
	common.OptionMapRWMutex.Unlock()
	model.LocalSubscriptionDowngradeTarget = func(_ *gorm.DB, _ *model.UserSubscription, _ int64, target string) string {
		return target
	}

	dir := t.TempDir()
	mainDB := openBillingGuardSQLite(t, filepath.Join(dir, "main.db"))
	logDB := mainDB
	if separateLogDB {
		logDB = openBillingGuardSQLite(t, filepath.Join(dir, "logs.db"))
	}
	model.DB, model.LOG_DB = mainDB, logDB
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.RedisEnabled = previousRedisEnabled
		gin.DefaultErrorWriter = previousErrorWriter
		model.LocalSubscriptionDowngradeTarget = previousHook
		common.OptionMapRWMutex.Lock()
		setting = previousSetting
		common.OptionMapRWMutex.Unlock()
	})
	require.NoError(t, mainDB.AutoMigrate(
		&model.User{},
		&model.Log{},
		&model.UserSubscription{},
		&model.SubscriptionPlan{},
		&model.SystemTask{},
		&model.SystemTaskLock{},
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
	user := model.User{Username: username, Password: "password123", Group: group, Quota: quota, AffCode: username, Status: 1, Role: 1}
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
		task.Status = CompensationStatusPending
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
	first := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-unique", UserId: 1})
	assert.Positive(t, first.Id)
	duplicate := BillingCompensationTask{RequestId: "req-unique", UserId: 2, Status: CompensationStatusPending}
	require.Error(t, env.main.Create(&duplicate).Error)
	var count int64
	require.NoError(t, env.main.Model(&BillingCompensationTask{}).Where("request_id = ?", "req-unique").Count(&count).Error)
	assert.Equal(t, int64(1), count)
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

func TestResolveSubscriptionDowngradeTargetIntegration(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	now := int64(300)
	user := createBillingGuardUser(t, env.main, "chain-user", "g2", 0)
	subA := model.UserSubscription{UserId: user.Id, Status: "expired", EndTime: 100, PrevUserGroup: "g0", UpgradeGroup: "g1"}
	subB := model.UserSubscription{UserId: user.Id, Status: "expired", EndTime: 200, PrevUserGroup: "g1", UpgradeGroup: "g2"}
	require.NoError(t, env.main.Create(&subA).Error)
	require.NoError(t, env.main.Create(&subB).Error)
	assert.Equal(t, "g0", ResolveSubscriptionDowngradeTarget(env.main, &subB, now, "g1"))
	assert.Equal(t, "fallback", ResolveSubscriptionDowngradeTarget(nil, &subB, now, "fallback"))
	assert.Equal(t, "fallback", ResolveSubscriptionDowngradeTarget(env.main, nil, now, "fallback"))

	active := subB
	active.Status = "active"
	assert.Equal(t, "g1", ResolveSubscriptionDowngradeTarget(env.main, &active, now, "g1"))
	cancelled := subB
	cancelled.Status = "cancelled"
	assert.Equal(t, "g1", ResolveSubscriptionDowngradeTarget(env.main, &cancelled, now, "g1"))

	user2 := createBillingGuardUser(t, env.main, "chain-user-2", "g2", 0)
	require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user2.Id, Status: "expired", EndTime: 100, PrevUserGroup: "g0", UpgradeGroup: "g1"}).Error)
	unpersisted := model.UserSubscription{UserId: user2.Id, Status: "expired", EndTime: 200, PrevUserGroup: "g1", UpgradeGroup: "g2"}
	assert.Equal(t, "g0", ResolveSubscriptionDowngradeTarget(env.main, &unpersisted, now, "g1"))

	user3 := createBillingGuardUser(t, env.main, "chain-user-3", "g1", 0)
	require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user3.Id, Status: "expired", EndTime: 100, PrevUserGroup: "g0", UpgradeGroup: "g1"}).Error)
	require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user3.Id, Status: "expired", EndTime: 200, PrevUserGroup: "g1", UpgradeGroup: "g2"}).Error)
	assert.Equal(t, "", ResolveSubscriptionDowngradeTarget(env.main, &model.UserSubscription{UserId: user3.Id, Status: "expired", EndTime: 200}, now, "fallback"))
	user5 := createBillingGuardUser(t, env.main, "chain-user-5", "g2", 0)
	require.NoError(t, env.main.Create(&model.UserSubscription{UserId: user5.Id, Status: "expired", EndTime: 100, PrevUserGroup: "g0", UpgradeGroup: "g1"}).Error)
	conflictSub := model.UserSubscription{UserId: user5.Id, Status: "expired", EndTime: 200, PrevUserGroup: "g0", UpgradeGroup: "g2"}
	require.NoError(t, env.main.Create(&conflictSub).Error)
	assert.Equal(t, "", ResolveSubscriptionDowngradeTarget(env.main, &conflictSub, now, "g0"))

	user4 := createBillingGuardUser(t, env.main, "chain-user-4", "g2", 0)
	explicit := model.UserSubscription{UserId: user4.Id, Status: "expired", EndTime: 100, PrevUserGroup: "g0", UpgradeGroup: "g1", DowngradeGroup: "vip"}
	require.NoError(t, env.main.Create(&explicit).Error)
	assert.Equal(t, "vip", ResolveSubscriptionDowngradeTarget(env.main, &explicit, now, "g1"))
}

func TestRegisterEarlyHooksInstallsResolver(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	user := createBillingGuardUser(t, env.main, "hook-user", "g2", 0)
	subA := model.UserSubscription{UserId: user.Id, Status: "expired", EndTime: 100, PrevUserGroup: "g0", UpgradeGroup: "g1"}
	subB := model.UserSubscription{UserId: user.Id, Status: "expired", EndTime: 200, PrevUserGroup: "g1", UpgradeGroup: "g2"}
	require.NoError(t, env.main.Create(&subA).Error)
	require.NoError(t, env.main.Create(&subB).Error)
	New().RegisterEarlyHooks()
	assert.Equal(t, "g0", model.LocalSubscriptionDowngradeTarget(env.main, &subB, 300, "g1"))
}

func TestAuditCreatesPendingCompensationTask(t *testing.T) {
	env := setupBillingGuardTestEnv(t, true)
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
	created, scanned, err := AuditRecentFailedRequests(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, created)
	assert.Equal(t, 1, scanned)

	var task BillingCompensationTask
	require.NoError(t, env.main.Where("request_id = ?", "req-audit-1").Take(&task).Error)
	assert.Equal(t, 7, task.UserId)
	assert.Equal(t, 9, task.TokenId)
	assert.Equal(t, errorLog.Id, task.ErrorLogId)
	assert.Equal(t, CompensationStatusPending, task.Status)
	assert.Equal(t, 0, task.Amount)
	assert.Equal(t, compensationReasonUnsettledFailure, task.Reason)
	assert.Positive(t, task.CreatedAt)
	assert.Positive(t, task.UpdatedAt)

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
	assert.Empty(t, evidence.OtherParseError)
	assert.Equal(t, maxEvidenceMessageRunes+3, len([]rune(evidence.MessageExcerpt)))

	var rawEvidence map[string]any
	require.NoError(t, common.UnmarshalJsonStr(task.Evidence, &rawEvidence))
	for _, key := range []string{"token_name", "token", "secret", "api_key", "username", "ip"} {
		assert.NotContains(t, rawEvidence, key)
	}
}

func TestAuditSkipsSettledPreChargeAndInvalidLogs(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	now := common.GetTimestamp()
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-consume", Type: model.LogTypeError, CreatedAt: now})
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-consume", Type: model.LogTypeConsume, CreatedAt: now})
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-refund", Type: model.LogTypeError, CreatedAt: now})
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-refund", Type: model.LogTypeRefund, CreatedAt: now})
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-precharge", Type: model.LogTypeError, CreatedAt: now, Other: `{"error_code":"pre_consume_token_quota_failed"}`})
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-insufficient", Type: model.LogTypeError, CreatedAt: now, Other: `{"error_code":"insufficient_user_quota"}`})
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "", Type: model.LogTypeError, CreatedAt: now})
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "   ", Type: model.LogTypeError, CreatedAt: now})
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-old", Type: model.LogTypeError, CreatedAt: now - 7200})
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-dup", Type: model.LogTypeError, CreatedAt: now})
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-dup", Type: model.LogTypeError, CreatedAt: now})
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-parse", Type: model.LogTypeError, CreatedAt: now, Other: `{bad`})

	created, scanned, err := AuditRecentFailedRequests(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 2, created)
	assert.Equal(t, 9, scanned)
	var tasks []BillingCompensationTask
	require.NoError(t, env.main.Order("request_id asc").Find(&tasks).Error)
	require.Len(t, tasks, 2)
	assert.Equal(t, "req-dup", tasks[0].RequestId)
	assert.Equal(t, "req-parse", tasks[1].RequestId)
	var evidence CompensationEvidence
	require.NoError(t, common.UnmarshalJsonStr(tasks[1].Evidence, &evidence))
	assert.NotEmpty(t, evidence.OtherParseError)

	created, scanned, err = AuditRecentFailedRequests(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 0, created)
	assert.Equal(t, 9, scanned)
	var count int64
	require.NoError(t, env.main.Model(&BillingCompensationTask{}).Count(&count).Error)
	assert.Equal(t, int64(2), count)
}

func TestAuditSkipsWhenLogDBUnavailable(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-skip", Type: model.LogTypeError})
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

func TestExecuteCompensationTaskSuccessAndIdempotency(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	user := createBillingGuardUser(t, env.main, "exec-user", "default", 1000)
	task := createCompensationTaskForTest(t, env.main, BillingCompensationTask{
		RequestId: "req-exec-1", UserId: user.Id, TokenId: 3, Status: CompensationStatusPending, Amount: 250, Notes: "initial",
	})
	require.NoError(t, ExecuteCompensationTask(task.Id, 42, "manual ok"))

	reloaded, err := GetCompensationTask(task.Id)
	require.NoError(t, err)
	assert.Equal(t, CompensationStatusExecuted, reloaded.Status)
	assert.Equal(t, 250, reloaded.Amount)
	assert.Equal(t, 42, reloaded.ExecutedBy)
	assert.Positive(t, reloaded.ExecutedAt)
	assert.Equal(t, "manual ok", reloaded.Notes)
	assert.Equal(t, 1250, loadBillingGuardUser(t, env.main, user.Id).Quota)

	var logs []model.Log
	require.NoError(t, env.main.Where("user_id = ? AND type = ?", user.Id, model.LogTypeSystem).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Contains(t, logs[0].Content, "Billing compensation applied")
	assert.Contains(t, logs[0].Content, "req-exec-1")

	require.Error(t, ExecuteCompensationTask(task.Id, 42, "again"))
	assert.Equal(t, 1250, loadBillingGuardUser(t, env.main, user.Id).Quota)
	require.Error(t, ConfirmCompensationTask(task.Id, 100, "late"))
	require.Error(t, DismissCompensationTask(task.Id, "late"))
	var logCount int64
	require.NoError(t, env.main.Model(&model.Log{}).Where("user_id = ? AND type = ?", user.Id, model.LogTypeSystem).Count(&logCount).Error)
	assert.Equal(t, int64(1), logCount)

	logDB := model.LOG_DB
	model.LOG_DB = nil
	user2 := createBillingGuardUser(t, env.main, "exec-user-2", "default", 10)
	task2 := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-exec-nolog", UserId: user2.Id, Status: CompensationStatusConfirmed, Amount: 20})
	require.NoError(t, ExecuteCompensationTask(task2.Id, 1, ""))
	assert.Equal(t, 30, loadBillingGuardUser(t, env.main, user2.Id).Quota)
	model.LOG_DB = logDB
}

func TestExecuteCompensationTaskRollback(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	user := createBillingGuardUser(t, env.main, "rollback-user", "default", 100)
	zeroTask := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-zero", UserId: user.Id, Status: CompensationStatusPending, Amount: 0})
	err := ExecuteCompensationTask(zeroTask.Id, 1, "")
	require.EqualError(t, err, "compensation amount must be positive")
	require.Error(t, ConfirmCompensationTask(zeroTask.Id, 0, "bad"))
	require.Error(t, ConfirmCompensationTask(zeroTask.Id, -5, "bad"))
	require.Error(t, ConfirmCompensationTask(zeroTask.Id, common.MaxWalletQuota+1, "bad"))
	assert.Equal(t, CompensationStatusPending, mustGetTask(t, zeroTask.Id).Status)

	missingTask := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-missing-user", UserId: 9999, Status: CompensationStatusConfirmed, Amount: 50})
	require.Error(t, ExecuteCompensationTask(missingTask.Id, 1, ""))
	assert.Equal(t, CompensationStatusConfirmed, mustGetTask(t, missingTask.Id).Status)
	assert.Zero(t, mustGetTask(t, missingTask.Id).ExecutedAt)

	limitUser := createBillingGuardUser(t, env.main, "limit-user", "default", 0)
	require.NoError(t, env.main.Model(&model.User{}).Where("id = ?", limitUser.Id).Update("quota", common.MaxWalletQuota-10).Error)
	limitTask := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-limit", UserId: limitUser.Id, Status: CompensationStatusPending, Amount: 20})
	require.Error(t, ExecuteCompensationTask(limitTask.Id, 1, ""))
	assert.Equal(t, CompensationStatusPending, mustGetTask(t, limitTask.Id).Status)
	assert.Equal(t, common.MaxWalletQuota-10, loadBillingGuardUser(t, env.main, limitUser.Id).Quota)

	tooLargeTask := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-too-large", UserId: user.Id, Status: CompensationStatusPending, Amount: common.MaxWalletQuota + 1})
	require.Error(t, ExecuteCompensationTask(tooLargeTask.Id, 1, ""))
	assert.Equal(t, CompensationStatusPending, mustGetTask(t, tooLargeTask.Id).Status)
	assert.Equal(t, 100, loadBillingGuardUser(t, env.main, user.Id).Quota)

	require.Error(t, ExecuteCompensationTask(9999, 1, ""))
	require.Error(t, ExecuteCompensationTask(0, 1, ""))
	require.Error(t, ConfirmCompensationTask(9999, 10, ""))
	require.Error(t, DismissCompensationTask(9999, ""))
}

func TestCompensationTaskStateMachine(t *testing.T) {
	env := setupBillingGuardTestEnv(t, false)
	user := createBillingGuardUser(t, env.main, "state-user", "default", 0)
	task := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-state-1", UserId: user.Id})
	require.NoError(t, ConfirmCompensationTask(task.Id, 100, "first"))
	confirmed := mustGetTask(t, task.Id)
	assert.Equal(t, CompensationStatusConfirmed, confirmed.Status)
	assert.Equal(t, 100, confirmed.Amount)
	assert.Equal(t, "first", confirmed.Notes)
	require.NoError(t, ConfirmCompensationTask(task.Id, 150, "second"))
	assert.Equal(t, 150, mustGetTask(t, task.Id).Amount)
	assert.Equal(t, "second", mustGetTask(t, task.Id).Notes)

	require.NoError(t, DismissCompensationTask(task.Id, "not needed"))
	dismissed := mustGetTask(t, task.Id)
	assert.Equal(t, CompensationStatusDismissed, dismissed.Status)
	assert.Equal(t, "not needed", dismissed.Notes)
	require.Error(t, ConfirmCompensationTask(task.Id, 200, "late"))
	require.Error(t, DismissCompensationTask(task.Id, "again"))
	require.Error(t, ExecuteCompensationTask(task.Id, 1, ""))
	assert.Zero(t, loadBillingGuardUser(t, env.main, user.Id).Quota)

	executedTask := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-state-2", UserId: user.Id, Status: CompensationStatusConfirmed, Amount: 40})
	require.NoError(t, ExecuteCompensationTask(executedTask.Id, 9, ""))
	require.Error(t, ConfirmCompensationTask(executedTask.Id, 60, "late"))
	require.Error(t, DismissCompensationTask(executedTask.Id, "late"))
	assert.Equal(t, 40, loadBillingGuardUser(t, env.main, user.Id).Quota)

	keepNotesTask := createCompensationTaskForTest(t, env.main, BillingCompensationTask{RequestId: "req-state-3", UserId: user.Id, Notes: "keep"})
	require.NoError(t, DismissCompensationTask(keepNotesTask.Id, ""))
	assert.Equal(t, "keep", mustGetTask(t, keepNotesTask.Id).Notes)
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

	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-task-1", Type: model.LogTypeError})
	task := createAndClaimAuditTask(t, "runner-1")
	handler.Run(context.Background(), task, "runner-1")
	finished := loadAuditSystemTask(t, task.TaskID)
	assert.Equal(t, model.SystemTaskStatusSucceeded, finished.Status)
	assert.Empty(t, finished.Error)
	var result AuditResult
	require.NoError(t, common.UnmarshalJsonStr(finished.Result, &result))
	assert.Equal(t, 1, result.CreatedCount)
	assert.Equal(t, 1, result.Scanned)

	require.NoError(t, env.main.Migrator().DropTable(&BillingCompensationTask{}))
	insertBillingGuardLog(t, env.main, model.Log{UserId: 1, RequestId: "req-task-2", Type: model.LogTypeError})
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

func TestSettingDefaultsAndNormalization(t *testing.T) {
	setupBillingGuardTestEnv(t, false)
	New().RegisterConfig()
	registered, ok := config.GlobalConfig.Get(SettingName).(*Setting)
	require.True(t, ok)
	require.NotNil(t, registered)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{}))
	assert.Equal(t, Setting{Enabled: true, AuditIntervalSeconds: 60, LookbackSeconds: 3600, ScanBatchSize: 200}, GetSetting())

	assert.Equal(t, Setting{Enabled: false, AuditIntervalSeconds: 10, LookbackSeconds: 3600, ScanBatchSize: 200},
		NormalizeSetting(Setting{Enabled: false, AuditIntervalSeconds: 5, LookbackSeconds: -1, ScanBatchSize: 0}))
	assert.Equal(t, Setting{Enabled: true, AuditIntervalSeconds: 60, LookbackSeconds: 3600, ScanBatchSize: 200},
		NormalizeSetting(Setting{Enabled: true, AuditIntervalSeconds: 0, LookbackSeconds: 0, ScanBatchSize: -5}))
	assert.Equal(t, 120, NormalizeSetting(Setting{AuditIntervalSeconds: 120, LookbackSeconds: 600, ScanBatchSize: 50}).AuditIntervalSeconds)

	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_guard.enabled":                "false",
		"billing_guard.audit_interval_seconds": "30",
		"billing_guard.lookback_seconds":       "600",
		"billing_guard.scan_batch_size":        "50",
	}))
	assert.Equal(t, Setting{Enabled: false, AuditIntervalSeconds: 30, LookbackSeconds: 600, ScanBatchSize: 50}, GetSetting())
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"billing_guard.audit_interval_seconds": "5"}))
	assert.Equal(t, 10, GetSetting().AuditIntervalSeconds)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"billing_guard.audit_interval_seconds": "0"}))
	assert.Equal(t, 60, GetSetting().AuditIntervalSeconds)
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

	response = callBillingGuardHandler(t, http.MethodGet, "/api/ext/billingguard/compensation-tasks?status=pending&page=1&page_size=10", "", nil, 0, HandleListCompensationTasks)
	require.True(t, response.Success, response.Message)
	list = CompensationTaskList{}
	require.NoError(t, common.Unmarshal(response.Data, &list))
	assert.Equal(t, int64(1), list.Total)
	require.Len(t, list.Items, 1)
	assert.Equal(t, task.Id, list.Items[0].Id)

	for _, target := range []string{
		"/api/ext/billingguard/compensation-tasks?status=unknown",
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

	insertBillingGuardLog(t, env.main, model.Log{UserId: user.Id, RequestId: "req-handler-audit", Type: model.LogTypeError})
	response = callBillingGuardHandler(t, http.MethodPost, "/api/ext/billingguard/audit/run", "", nil, 0, HandleRunAudit)
	require.True(t, response.Success, response.Message)
	var auditResult AuditResult
	require.NoError(t, common.Unmarshal(response.Data, &auditResult))
	assert.Equal(t, 1, auditResult.CreatedCount)
	assert.Equal(t, 1, auditResult.Scanned)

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
