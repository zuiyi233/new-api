package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedUsageUsers(t *testing.T, userId, channelId int, usedQuota int) {
	t.Helper()
	require.NoError(t, DB.Create(&User{
		Id:        userId,
		Username:  fmt.Sprintf("usage_receipt_user%d", userId),
		AffCode:   fmt.Sprintf("USG%d", userId),
		Status:    common.UserStatusEnabled,
		UsedQuota: usedQuota,
	}).Error)
	if channelId > 0 {
		require.NoError(t, DB.Create(&Channel{
			Id:        channelId,
			Name:      "usage_receipt_channel",
			Key:       "sk-usage-receipt",
			Status:    common.ChannelStatusEnabled,
			UsedQuota: int64(usedQuota),
		}).Error)
	}
}

func getUserUsedQuotaForReceiptTest(t *testing.T, userId int) int {
	t.Helper()
	var user User
	require.NoError(t, DB.Select("used_quota").Where("id = ?", userId).First(&user).Error)
	return user.UsedQuota
}

func getChannelUsedQuotaForReceiptTest(t *testing.T, channelId int) int64 {
	t.Helper()
	var channel Channel
	require.NoError(t, DB.Select("used_quota").Where("id = ?", channelId).First(&channel).Error)
	return channel.UsedQuota
}

func TestApplyTaskUsageAdjustmentOnce_AppliesSignedDelta(t *testing.T) {
	truncateTables(t)

	seedUsageUsers(t, 601, 601, 1000)

	applied, err := ApplyTaskUsageAdjustmentOnce("task-usage:test-apply", 601, 601, -400)
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, 600, getUserUsedQuotaForReceiptTest(t, 601))
	assert.Equal(t, int64(600), getChannelUsedQuotaForReceiptTest(t, 601))

	applied, err = ApplyTaskUsageAdjustmentOnce("task-usage:test-apply-pos", 601, 601, 250)
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, 850, getUserUsedQuotaForReceiptTest(t, 601))
	assert.Equal(t, int64(850), getChannelUsedQuotaForReceiptTest(t, 601))
}

func TestApplyTaskUsageAdjustmentOnce_ReplayIsNoOp(t *testing.T) {
	truncateTables(t)

	seedUsageUsers(t, 602, 602, 1000)

	applied, err := ApplyTaskUsageAdjustmentOnce("task-usage:test-replay", 602, 602, -300)
	require.NoError(t, err)
	assert.True(t, applied)

	applied, err = ApplyTaskUsageAdjustmentOnce("task-usage:test-replay", 602, 602, -300)
	require.NoError(t, err)
	assert.False(t, applied)
	assert.Equal(t, 700, getUserUsedQuotaForReceiptTest(t, 602))
	assert.Equal(t, int64(700), getChannelUsedQuotaForReceiptTest(t, 602))
}

func TestApplyTaskUsageAdjustmentOnce_RejectsConflictingPayload(t *testing.T) {
	truncateTables(t)

	seedUsageUsers(t, 603, 0, 1000)

	applied, err := ApplyTaskUsageAdjustmentOnce("task-usage:test-conflict", 603, 0, -300)
	require.NoError(t, err)
	assert.True(t, applied)

	_, err = ApplyTaskUsageAdjustmentOnce("task-usage:test-conflict", 603, 0, -200)
	require.Error(t, err)

	_, err = ApplyTaskUsageAdjustmentOnce("task-usage:test-conflict", 604, 0, -300)
	require.Error(t, err)
	assert.Equal(t, 700, getUserUsedQuotaForReceiptTest(t, 603))
}

func TestApplyTaskUsageAdjustmentOnce_RejectsInvalidPayload(t *testing.T) {
	truncateTables(t)

	seedUsageUsers(t, 605, 0, 1000)

	_, err := ApplyTaskUsageAdjustmentOnce("", 605, 0, -100)
	require.Error(t, err)

	_, err = ApplyTaskUsageAdjustmentOnce("task-usage:test-zero", 605, 0, 0)
	require.Error(t, err)

	_, err = ApplyTaskUsageAdjustmentOnce("task-usage:test-max", 605, 0, common.MaxQuota+1)
	require.Error(t, err)

	_, err = ApplyTaskUsageAdjustmentOnce("task-usage:test-min", 605, 0, -common.MaxQuota-1)
	require.Error(t, err)

	_, err = ApplyTaskUsageAdjustmentOnce("task-usage:test-user", 0, 0, -100)
	require.Error(t, err)

	_, err = ApplyTaskUsageAdjustmentOnce("task-usage:test-too-long-01234567890123456789012345678901234567890123456789", 605, 0, -100)
	require.Error(t, err)
	assert.Equal(t, 1000, getUserUsedQuotaForReceiptTest(t, 605))
}

func TestApplyTaskUsageAdjustmentOnce_Bounds(t *testing.T) {
	truncateTables(t)

	// Refund below zero fails and rolls back the receipt.
	seedUsageUsers(t, 606, 0, 100)
	applied, err := ApplyTaskUsageAdjustmentOnce("task-usage:test-underflow", 606, 0, -200)
	require.Error(t, err)
	assert.False(t, applied)
	assert.Equal(t, 100, getUserUsedQuotaForReceiptTest(t, 606))

	// Retry after the usage is corrected applies exactly once.
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 606).Update("used_quota", 500).Error)
	applied, err = ApplyTaskUsageAdjustmentOnce("task-usage:test-underflow", 606, 0, -200)
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, 300, getUserUsedQuotaForReceiptTest(t, 606))

	// Additional usage at the int32 ceiling fails and rolls back.
	seedUsageUsers(t, 607, 0, common.MaxQuota-100)
	applied, err = ApplyTaskUsageAdjustmentOnce("task-usage:test-overflow", 607, 0, 200)
	require.Error(t, err)
	assert.False(t, applied)
	assert.Equal(t, common.MaxQuota-100, getUserUsedQuotaForReceiptTest(t, 607))
}

func TestApplyTaskUsageAdjustmentOnce_MissingUserRollsBackReceipt(t *testing.T) {
	truncateTables(t)

	applied, err := ApplyTaskUsageAdjustmentOnce("task-usage:test-missing-user", 999, 0, -100)
	require.Error(t, err)
	assert.False(t, applied)

	var count int64
	require.NoError(t, DB.Model(&TaskUsageAdjustmentReceipt{}).Where("request_id = ?", "task-usage:test-missing-user").Count(&count).Error)
	assert.Zero(t, count)
}

func TestApplyTaskUsageAdjustmentOnce_ChannelZeroSkipsChannel(t *testing.T) {
	truncateTables(t)

	seedUsageUsers(t, 608, 0, 1000)

	applied, err := ApplyTaskUsageAdjustmentOnce("task-usage:test-no-channel", 608, 0, -300)
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, 700, getUserUsedQuotaForReceiptTest(t, 608))
}

func TestApplyTaskUsageAdjustmentOnce_MissingChannelRollsBackUser(t *testing.T) {
	truncateTables(t)

	seedUsageUsers(t, 609, 0, 1000)

	applied, err := ApplyTaskUsageAdjustmentOnce("task-usage:test-missing-channel", 609, 5000, -300)
	require.Error(t, err)
	assert.False(t, applied)
	assert.Equal(t, 1000, getUserUsedQuotaForReceiptTest(t, 609))

	// The receipt rolled back, so the same id can be retried after the fix.
	require.NoError(t, DB.Create(&Channel{
		Id:        5000,
		Name:      "usage_receipt_channel_fixed",
		Key:       "sk-usage-receipt-fixed",
		Status:    common.ChannelStatusEnabled,
		UsedQuota: 1000,
	}).Error)
	applied, err = ApplyTaskUsageAdjustmentOnce("task-usage:test-missing-channel", 609, 5000, -300)
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, 700, getUserUsedQuotaForReceiptTest(t, 609))
	assert.Equal(t, int64(700), getChannelUsedQuotaForReceiptTest(t, 5000))
}
