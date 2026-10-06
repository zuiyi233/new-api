package model

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestGetRecordIpLogSettingFromContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c := &gin.Context{}

	if needRecordIp, ok := getRecordIpLogSettingFromContext(c); ok || needRecordIp {
		t.Fatalf("empty context setting = (%v, %v), want (false, false)", needRecordIp, ok)
	}

	common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{RecordIpLog: true})
	if needRecordIp, ok := getRecordIpLogSettingFromContext(c); !ok || !needRecordIp {
		t.Fatalf("enabled context setting = (%v, %v), want (true, true)", needRecordIp, ok)
	}

	common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{RecordIpLog: false})
	if needRecordIp, ok := getRecordIpLogSettingFromContext(c); !ok || needRecordIp {
		t.Fatalf("disabled context setting = (%v, %v), want (false, true)", needRecordIp, ok)
	}
}

func newLogTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	// An in-memory sqlite database is per-connection; pin a single connection
	// so log queue workers sharing this DB never hit a second pooled
	// connection that cannot see the migrated tables.
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&Log{}, &TaskBillingLogReceipt{}); err != nil {
		t.Fatalf("failed to migrate log table: %v", err)
	}
	return db
}

func installManualLogQueueForTest(t *testing.T) chan func() {
	t.Helper()
	originalQueue := logWriteQueue
	originalOnce := logWriteQueueOnce
	originalPending := logWritePending.Load()
	originalOverflowSlots := logWriteOverflowSlots
	originalOverflow := logWriteOverflowCount.Load()
	originalReport := lastLogWriteOverflowReport.Load()
	queue := make(chan func(), 1)
	logWriteQueue = queue
	logWriteOverflowSlots = make(chan struct{}, 1)
	logWriteQueueOnce = &sync.Once{}
	logWriteQueueOnce.Do(func() {})
	t.Cleanup(func() {
		logWriteQueue = originalQueue
		logWriteQueueOnce = originalOnce
		logWritePending.Store(originalPending)
		logWriteOverflowSlots = originalOverflowSlots
		logWriteOverflowCount.Store(originalOverflow)
		lastLogWriteOverflowReport.Store(originalReport)
	})
	return queue
}

func countLogRowsForTest(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var count int64
	if err := db.Model(&Log{}).Count(&count).Error; err != nil {
		t.Fatalf("failed to count logs: %v", err)
	}
	return count
}

func TestRecordConsumeLogCapturesLogDBWhenEnqueued(t *testing.T) {
	gin.SetMode(gin.TestMode)
	originalLogDB := LOG_DB
	originalConsumeEnabled := common.LogConsumeEnabled
	originalGroups := GetConsumeLogGroups()
	t.Cleanup(func() {
		LOG_DB = originalLogDB
		common.LogConsumeEnabled = originalConsumeEnabled
		replaceConsumeLogGroups(originalGroups)
	})

	firstDB := newLogTestDB(t)
	secondDB := newLogTestDB(t)
	queue := installManualLogQueueForTest(t)
	common.LogConsumeEnabled = true
	replaceConsumeLogGroups(nil)
	LOG_DB = firstDB

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Request.RemoteAddr = "127.0.0.1:12345"
	common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{RecordIpLog: false})
	RecordConsumeLog(c, 1, RecordConsumeLogParams{
		ModelName: "test-model",
		Group:     "default",
		Quota:     100,
	})
	LOG_DB = secondDB

	select {
	case job := <-queue:
		job()
	case <-time.After(time.Second):
		t.Fatal("consume log job was not queued")
	}

	if got := countLogRowsForTest(t, firstDB); got != 1 {
		t.Fatalf("first LOG_DB rows = %d, want 1", got)
	}
	if got := countLogRowsForTest(t, secondDB); got != 0 {
		t.Fatalf("second LOG_DB rows = %d, want 0", got)
	}
}

func TestRecordTaskBillingLogCapturesLogDBWhenEnqueued(t *testing.T) {
	originalLogDB := LOG_DB
	t.Cleanup(func() {
		LOG_DB = originalLogDB
	})

	firstDB := newLogTestDB(t)
	secondDB := newLogTestDB(t)
	queue := installManualLogQueueForTest(t)
	LOG_DB = firstDB

	RecordTaskBillingLog(RecordTaskBillingLogParams{
		UserId:  1,
		LogType: LogTypeRefund,
		Content: "refund",
		Quota:   100,
	})
	LOG_DB = secondDB

	select {
	case job := <-queue:
		job()
	case <-time.After(time.Second):
		t.Fatal("task billing log job was not queued")
	}

	if got := countLogRowsForTest(t, firstDB); got != 1 {
		t.Fatalf("first LOG_DB rows = %d, want 1", got)
	}
	if got := countLogRowsForTest(t, secondDB); got != 0 {
		t.Fatalf("second LOG_DB rows = %d, want 0", got)
	}
}

func TestRecordTaskBillingLogSyncIsIdempotentByReceipt(t *testing.T) {
	originalLogDB := LOG_DB
	originalConsumeEnabled := common.LogConsumeEnabled
	originalGroups := GetConsumeLogGroups()
	t.Cleanup(func() {
		LOG_DB = originalLogDB
		common.LogConsumeEnabled = originalConsumeEnabled
		replaceConsumeLogGroups(originalGroups)
	})

	LOG_DB = newLogTestDB(t)
	common.LogConsumeEnabled = true
	replaceConsumeLogGroups(nil)
	params := RecordTaskBillingLogParams{
		UserId:    1,
		LogType:   LogTypeConsume,
		Content:   "consume",
		ModelName: "test-model",
		Quota:     100,
		RequestId: "task-billing-log:receipt-1",
	}
	require.NoError(t, RecordTaskBillingLogSync(params))
	require.NoError(t, RecordTaskBillingLogSync(params))

	var logs []Log
	require.NoError(t, LOG_DB.Where("request_id = ?", params.RequestId).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Equal(t, LogTypeConsume, logs[0].Type)
	var receipts []TaskBillingLogReceipt
	require.NoError(t, LOG_DB.Where("receipt_id = ?", params.RequestId).Find(&receipts).Error)
	require.Len(t, receipts, 1)
	assert.Equal(t, LogTypeConsume, receipts[0].LogType)
}

func TestRecordTaskBillingLogSyncBackfillsReceiptForHistoricalLog(t *testing.T) {
	originalLogDB := LOG_DB
	originalConsumeEnabled := common.LogConsumeEnabled
	originalGroups := GetConsumeLogGroups()
	t.Cleanup(func() {
		LOG_DB = originalLogDB
		common.LogConsumeEnabled = originalConsumeEnabled
		replaceConsumeLogGroups(originalGroups)
	})

	LOG_DB = newLogTestDB(t)
	common.LogConsumeEnabled = true
	replaceConsumeLogGroups(nil)
	params := RecordTaskBillingLogParams{
		UserId:    1,
		LogType:   LogTypeConsume,
		Content:   "consume",
		Quota:     100,
		RequestId: "task-billing-log:historical",
	}
	require.NoError(t, LOG_DB.Create(buildTaskBillingLog(params)).Error)
	require.NoError(t, RecordTaskBillingLogSync(params))

	var logs []Log
	require.NoError(t, LOG_DB.Where("request_id = ?", params.RequestId).Find(&logs).Error)
	require.Len(t, logs, 1)
	var receipts []TaskBillingLogReceipt
	require.NoError(t, LOG_DB.Where("receipt_id = ?", params.RequestId).Find(&receipts).Error)
	require.Len(t, receipts, 1)
}

func TestRecordTaskBillingLogSyncRejectsOrphanedReceipt(t *testing.T) {
	originalLogDB := LOG_DB
	originalConsumeEnabled := common.LogConsumeEnabled
	originalGroups := GetConsumeLogGroups()
	t.Cleanup(func() {
		LOG_DB = originalLogDB
		common.LogConsumeEnabled = originalConsumeEnabled
		replaceConsumeLogGroups(originalGroups)
	})

	LOG_DB = newLogTestDB(t)
	common.LogConsumeEnabled = true
	replaceConsumeLogGroups(nil)
	params := RecordTaskBillingLogParams{
		UserId:    1,
		LogType:   LogTypeConsume,
		Content:   "consume",
		Quota:     100,
		RequestId: "task-billing-log:orphan",
	}
	require.NoError(t, LOG_DB.Create(&TaskBillingLogReceipt{
		ReceiptId: params.RequestId,
		LogType:   params.LogType,
		CreatedAt: common.GetTimestamp(),
	}).Error)

	err := RecordTaskBillingLogSync(params)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exists without a log")
}

func TestRecordTaskBillingLogSyncAllowsConsumeAfterErrorLog(t *testing.T) {
	originalLogDB := LOG_DB
	originalConsumeEnabled := common.LogConsumeEnabled
	originalGroups := GetConsumeLogGroups()
	t.Cleanup(func() {
		LOG_DB = originalLogDB
		common.LogConsumeEnabled = originalConsumeEnabled
		replaceConsumeLogGroups(originalGroups)
	})

	LOG_DB = newLogTestDB(t)
	common.LogConsumeEnabled = true
	replaceConsumeLogGroups(nil)
	params := RecordTaskBillingLogParams{
		UserId:    1,
		LogType:   LogTypeConsume,
		Content:   "consume",
		Quota:     100,
		RequestId: "request-shared-with-error",
	}
	require.NoError(t, LOG_DB.Create(&Log{
		UserId:    params.UserId,
		Type:      LogTypeError,
		Content:   "upstream error",
		RequestId: params.RequestId,
	}).Error)

	require.NoError(t, RecordTaskBillingLogSync(params))

	var logs []Log
	require.NoError(t, LOG_DB.Where("request_id = ?", params.RequestId).Order("type").Find(&logs).Error)
	require.Len(t, logs, 2)
	assert.Equal(t, LogTypeConsume, logs[0].Type)
	assert.Equal(t, LogTypeError, logs[1].Type)
	var receipt TaskBillingLogReceipt
	require.NoError(t, LOG_DB.Where("receipt_id = ?", params.RequestId).First(&receipt).Error)
	assert.Equal(t, LogTypeConsume, receipt.LogType)
}

func TestRecordTaskBillingLogSyncRejectsReceiptTypeMismatch(t *testing.T) {
	originalLogDB := LOG_DB
	originalConsumeEnabled := common.LogConsumeEnabled
	originalGroups := GetConsumeLogGroups()
	t.Cleanup(func() {
		LOG_DB = originalLogDB
		common.LogConsumeEnabled = originalConsumeEnabled
		replaceConsumeLogGroups(originalGroups)
	})

	LOG_DB = newLogTestDB(t)
	common.LogConsumeEnabled = true
	replaceConsumeLogGroups(nil)
	params := RecordTaskBillingLogParams{
		UserId:    1,
		LogType:   LogTypeConsume,
		Content:   "consume",
		Quota:     100,
		RequestId: "task-billing-log:type-mismatch",
	}
	require.NoError(t, LOG_DB.Create(&TaskBillingLogReceipt{
		ReceiptId: params.RequestId,
		LogType:   LogTypeRefund,
		CreatedAt: common.GetTimestamp(),
	}).Error)

	err := RecordTaskBillingLogSync(params)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "has log type")
	var logs []Log
	require.NoError(t, LOG_DB.Where("request_id = ? AND type = ?", params.RequestId, LogTypeConsume).Find(&logs).Error)
	assert.Empty(t, logs)
}
