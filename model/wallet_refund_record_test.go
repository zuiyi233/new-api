package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupWalletRefundTestDB(t *testing.T) func() {
	t.Helper()

	originalDB := DB
	originalLogDB := LOG_DB

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite db: %v", err)
	}
	DB = db
	LOG_DB = db
	if err := db.AutoMigrate(&User{}, &Log{}, &WalletRefundRecord{}); err != nil {
		t.Fatalf("failed to migrate test tables: %v", err)
	}

	return func() {
		DB = originalDB
		LOG_DB = originalLogDB
	}
}

func createTestUserForRefund(t *testing.T, quota int) *User {
	t.Helper()
	user := &User{
		Username: "refund_test_user",
		Password: "password123",
		Email:    "refund@test.com",
		Quota:    quota,
	}
	require.NoError(t, DB.Create(user).Error)
	return user
}

func TestIdempotentIncreaseUserQuota_Basic(t *testing.T) {
	cleanup := setupWalletRefundTestDB(t)
	defer cleanup()

	user := createTestUserForRefund(t, 0)

	err := IdempotentIncreaseUserQuota("req-1", user.Id, 100)
	require.NoError(t, err)

	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, 100, updated.Quota)

	var record WalletRefundRecord
	require.NoError(t, DB.Where("request_id = ?", "req-1").First(&record).Error)
	assert.Equal(t, user.Id, record.UserId)
	assert.Equal(t, 100, record.Amount)
}

func TestIdempotentIncreaseUserQuota_AcceptsMaxQuotaAmount(t *testing.T) {
	cleanup := setupWalletRefundTestDB(t)
	defer cleanup()

	user := createTestUserForRefund(t, 0)

	require.NoError(t, IdempotentIncreaseUserQuota("req-max", user.Id, common.MaxQuota))

	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, common.MaxQuota, updated.Quota)

	var record WalletRefundRecord
	require.NoError(t, DB.Where("request_id = ?", "req-max").First(&record).Error)
	assert.Equal(t, common.MaxQuota, record.Amount)
}

func TestIdempotentIncreaseUserQuota_RejectsOversizedAmountWithoutReceipt(t *testing.T) {
	cleanup := setupWalletRefundTestDB(t)
	defer cleanup()

	user := createTestUserForRefund(t, 0)

	err := IdempotentIncreaseUserQuota("req-too-large", user.Id, common.MaxQuota+1)
	require.Error(t, err)

	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, 0, updated.Quota)

	var count int64
	require.NoError(t, DB.Model(&WalletRefundRecord{}).Where("request_id = ?", "req-too-large").Count(&count).Error)
	assert.Zero(t, count)
}

func TestIdempotentIncreaseUserQuota_MissingUserRollsBackReceipt(t *testing.T) {
	cleanup := setupWalletRefundTestDB(t)
	defer cleanup()

	err := IdempotentIncreaseUserQuota("req-missing-user", 999, 100)
	require.Error(t, err)

	var count int64
	require.NoError(t, DB.Model(&WalletRefundRecord{}).Where("request_id = ?", "req-missing-user").Count(&count).Error)
	assert.Zero(t, count)
}

func TestIdempotentIncreaseUserQuota_QuotaOverflowRollsBackReceipt(t *testing.T) {
	cleanup := setupWalletRefundTestDB(t)
	defer cleanup()

	user := createTestUserForRefund(t, common.MaxWalletQuota)

	err := IdempotentIncreaseUserQuota("req-overflow", user.Id, 1)
	require.Error(t, err)

	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, common.MaxWalletQuota, updated.Quota)

	var count int64
	require.NoError(t, DB.Model(&WalletRefundRecord{}).Where("request_id = ?", "req-overflow").Count(&count).Error)
	assert.Zero(t, count)
}

func TestIdempotentIncreaseUserQuota_QuotaNearMaxRollsBackReceipt(t *testing.T) {
	cleanup := setupWalletRefundTestDB(t)
	defer cleanup()

	user := createTestUserForRefund(t, common.MaxWalletQuota-50)

	err := IdempotentIncreaseUserQuota("req-near-max", user.Id, 51)
	require.Error(t, err)

	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, common.MaxWalletQuota-50, updated.Quota)

	var count int64
	require.NoError(t, DB.Model(&WalletRefundRecord{}).Where("request_id = ?", "req-near-max").Count(&count).Error)
	assert.Zero(t, count)
}

// Regression for the 31-verify real-machine failure: a user balance above the
// single-request int32 charge bound (MaxQuota) but below the wallet bound
// (MaxWalletQuota) must still receive task-failure refunds. The update guard
// previously used MaxQuota as the wallet ceiling, so any balance above ~2^31
// made the refund UPDATE match zero rows and the refund failed ("affected
// unexpected rows"), leaving the user charged despite the task failure.
func TestIdempotentIncreaseUserQuota_RefundAboveMaxQuotaBoundSucceeds(t *testing.T) {
	cleanup := setupWalletRefundTestDB(t)
	defer cleanup()

	user := createTestUserForRefund(t, common.MaxQuota+1000)

	require.NoError(t, IdempotentIncreaseUserQuota("req-above-maxquota", user.Id, 50000))

	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, common.MaxQuota+51000, updated.Quota)

	var record WalletRefundRecord
	require.NoError(t, DB.Where("request_id = ?", "req-above-maxquota").First(&record).Error)
	assert.Equal(t, 50000, record.Amount)
}

func TestIdempotentIncreaseUserQuota_DuplicateRequestId(t *testing.T) {
	cleanup := setupWalletRefundTestDB(t)
	defer cleanup()

	user := createTestUserForRefund(t, 0)

	err := IdempotentIncreaseUserQuota("req-1", user.Id, 100)
	require.NoError(t, err)

	err = IdempotentIncreaseUserQuota("req-1", user.Id, 100)
	require.NoError(t, err)

	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, 100, updated.Quota)

	var count int64
	require.NoError(t, DB.Model(&WalletRefundRecord{}).Where("request_id = ?", "req-1").Count(&count).Error)
	assert.EqualValues(t, 1, count)
}

func TestIdempotentIncreaseUserQuota_DifferentRequestIds(t *testing.T) {
	cleanup := setupWalletRefundTestDB(t)
	defer cleanup()

	user := createTestUserForRefund(t, 0)

	err := IdempotentIncreaseUserQuota("req-1", user.Id, 100)
	require.NoError(t, err)

	err = IdempotentIncreaseUserQuota("req-2", user.Id, 50)
	require.NoError(t, err)

	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, 150, updated.Quota)

	var count int64
	require.NoError(t, DB.Model(&WalletRefundRecord{}).Count(&count).Error)
	assert.EqualValues(t, 2, count)
}

func TestIdempotentIncreaseUserQuota_ZeroAmount(t *testing.T) {
	cleanup := setupWalletRefundTestDB(t)
	defer cleanup()

	user := createTestUserForRefund(t, 0)

	err := IdempotentIncreaseUserQuota("req-zero", user.Id, 0)
	assert.Nil(t, err)

	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, 0, updated.Quota)

	var count int64
	require.NoError(t, DB.Model(&WalletRefundRecord{}).Count(&count).Error)
	assert.EqualValues(t, 0, count)
}

func TestIdempotentIncreaseUserQuota_NegativeAmount(t *testing.T) {
	cleanup := setupWalletRefundTestDB(t)
	defer cleanup()

	user := createTestUserForRefund(t, 0)

	err := IdempotentIncreaseUserQuota("req-neg", user.Id, -10)
	assert.Nil(t, err)

	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, 0, updated.Quota)

	var count int64
	require.NoError(t, DB.Model(&WalletRefundRecord{}).Count(&count).Error)
	assert.EqualValues(t, 0, count)
}

func TestIdempotentIncreaseUserQuota_EmptyRequestId(t *testing.T) {
	cleanup := setupWalletRefundTestDB(t)
	defer cleanup()

	user := createTestUserForRefund(t, 0)

	err := IdempotentIncreaseUserQuota("  ", user.Id, 100)
	require.Error(t, err)

	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, 0, updated.Quota)

	var count int64
	require.NoError(t, DB.Model(&WalletRefundRecord{}).Count(&count).Error)
	assert.EqualValues(t, 0, count)
}

func TestIdempotentIncreaseUserQuota_IgnoresBatchFlag(t *testing.T) {
	cleanup := setupWalletRefundTestDB(t)
	defer cleanup()

	originalBatchUpdateEnabled := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = true
	defer func() {
		common.BatchUpdateEnabled = originalBatchUpdateEnabled
		batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
		batchUpdateStores[BatchUpdateTypeUserQuota] = make(map[int]int)
		batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
	}()

	user := createTestUserForRefund(t, 0)

	err := IdempotentIncreaseUserQuota("req-batch", user.Id, 100)
	require.NoError(t, err)

	// Always SQL: quota visible immediately even when BatchUpdateEnabled.
	var updated User
	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, 100, updated.Quota)

	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	_, inBatch := batchUpdateStores[BatchUpdateTypeUserQuota][user.Id]
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
	assert.False(t, inBatch)

	err = IdempotentIncreaseUserQuota("req-batch", user.Id, 100)
	require.NoError(t, err)

	require.NoError(t, DB.First(&updated, user.Id).Error)
	assert.Equal(t, 100, updated.Quota, "duplicate request_id must not double-credit")

	var count int64
	require.NoError(t, DB.Model(&WalletRefundRecord{}).Where("request_id = ?", "req-batch").Count(&count).Error)
	assert.EqualValues(t, 1, count)
}

func TestHasWalletRefundRecord(t *testing.T) {
	cleanup := setupWalletRefundTestDB(t)
	defer cleanup()

	exists, err := HasWalletRefundRecord("nonexistent")
	require.NoError(t, err)
	assert.False(t, exists)

	user := createTestUserForRefund(t, 0)
	err = IdempotentIncreaseUserQuota("req-exist", user.Id, 100)
	require.NoError(t, err)

	exists, err = HasWalletRefundRecord("req-exist")
	require.NoError(t, err)
	assert.True(t, exists)
}
