package model

import (
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupUserQuotaTestState(t *testing.T) {
	t.Helper()
	truncateTables(t)
	require.NoError(t, DB.Exec("DELETE FROM users").Error)

	oldRedisEnabled := common.RedisEnabled
	oldBatchUpdateEnabled := common.BatchUpdateEnabled
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false
	t.Cleanup(func() {
		common.RedisEnabled = oldRedisEnabled
		common.BatchUpdateEnabled = oldBatchUpdateEnabled
	})
}

func TestDecreaseUserQuota_AtomicInsufficient(t *testing.T) {
	setupUserQuotaTestState(t)

	user := User{
		Id:       1,
		Username: "quota-dec-user",
		Password: "password",
		Status:   common.UserStatusEnabled,
		Quota:    100,
	}
	require.NoError(t, DB.Create(&user).Error)

	require.NoError(t, DecreaseUserQuota(user.Id, 60, true))
	var after User
	require.NoError(t, DB.First(&after, user.Id).Error)
	assert.Equal(t, 40, after.Quota)

	err := DecreaseUserQuota(user.Id, 50, true)
	require.Error(t, err)
	assert.Equal(t, "用户额度不足", err.Error())

	var still User
	require.NoError(t, DB.First(&still, user.Id).Error)
	assert.Equal(t, 40, still.Quota, "insufficient decrease must not change quota")
}

func TestDecreaseUserQuota_IgnoresBatchPath(t *testing.T) {
	setupUserQuotaTestState(t)

	user := User{
		Id:       2,
		Username: "quota-batch-user",
		Password: "password",
		Status:   common.UserStatusEnabled,
		Quota:    500,
	}
	require.NoError(t, DB.Create(&user).Error)

	// Even with batch enabled and db=false, decrease must hit SQL immediately.
	common.BatchUpdateEnabled = true
	require.NoError(t, DecreaseUserQuota(user.Id, 200, false))

	var got User
	require.NoError(t, DB.First(&got, user.Id).Error)
	assert.Equal(t, 300, got.Quota)
}

func TestDecreaseUserQuota_ConcurrentNoOverdraw(t *testing.T) {
	setupUserQuotaTestState(t)

	user := User{
		Id:       3,
		Username: "quota-race-user",
		Password: "password",
		Status:   common.UserStatusEnabled,
		Quota:    100,
	}
	require.NoError(t, DB.Create(&user).Error)

	const workers = 20
	const each = 10 // 20*10=200 > 100
	var wg sync.WaitGroup
	successes := make(chan struct{}, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := DecreaseUserQuota(user.Id, each, true); err == nil {
				successes <- struct{}{}
			}
		}()
	}
	wg.Wait()
	close(successes)

	nOK := 0
	for range successes {
		nOK++
	}
	assert.Equal(t, 10, nOK, "exactly quota/each atomic successes expected")

	var got User
	require.NoError(t, DB.First(&got, user.Id).Error)
	assert.Equal(t, 0, got.Quota)
}

func TestIncreaseUserQuota_AlwaysPersistsSQL(t *testing.T) {
	setupUserQuotaTestState(t)

	user := User{
		Id:       4,
		Username: "quota-inc-user",
		Password: "password",
		Status:   common.UserStatusEnabled,
		Quota:    10,
	}
	require.NoError(t, DB.Create(&user).Error)

	// Batch flag must not defer wallet increases (multi-instance safety).
	common.BatchUpdateEnabled = true
	t.Cleanup(func() { common.BatchUpdateEnabled = false })

	require.NoError(t, IncreaseUserQuota(user.Id, 5, false))
	var got User
	require.NoError(t, DB.First(&got, user.Id).Error)
	assert.Equal(t, 15, got.Quota)

	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	_, inBatch := batchUpdateStores[BatchUpdateTypeUserQuota][user.Id]
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
	assert.False(t, inBatch, "increase must not enqueue process-local batch")
}
