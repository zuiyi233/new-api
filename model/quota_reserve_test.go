package model

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func getReserveTestUserQuota(t *testing.T, id int) int {
	t.Helper()
	var user User
	require.NoError(t, DB.Select("quota").First(&user, id).Error)
	return user.Quota
}

// TestTryReserveUserQuotaWithoutRedis Redis 禁用时走 DB 条件更新权威路径。
func TestTryReserveUserQuotaWithoutRedis(t *testing.T) {
	truncateTables(t)
	saveRestoreQuotaPerUnit(t)

	oldRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = oldRedisEnabled })

	insertUserForPaymentGuardTest(t, 7001, 100)

	reserved, err := TryReserveUserQuota(7001, 60)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 40, getReserveTestUserQuota(t, 7001))

	reserved, err = TryReserveUserQuota(7001, 41)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 40, getReserveTestUserQuota(t, 7001))

	reserved, err = TryReserveUserQuota(7001, 0)
	require.NoError(t, err)
	assert.True(t, reserved)

	_, err = TryReserveUserQuota(7001, -1)
	require.Error(t, err)

	reserved, err = TryReserveUserQuota(99999, 10)
	require.NoError(t, err)
	assert.False(t, reserved)
}

// TestTryReserveUserQuotaCacheHitAtomic 完整 cache 命中：原子检查并扣减 cache 与 DB。
func TestTryReserveUserQuotaCacheHitAtomic(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 7002, 100)
	seedCompleteUserHash(t, 7002, 100)

	reserved, err := TryReserveUserQuota(7002, 60)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 40, getReserveTestUserQuota(t, 7002))

	hash, err := common.RedisHGetAll(getUserCacheKey(7002))
	require.NoError(t, err)
	assert.Equal(t, "40", hash["Quota"])
	assert.Equal(t, "7002", hash["Id"])
	assert.True(t, userCacheHashComplete(hash))

	rdb := common.RDB
	ttl, err := rdb.TTL(t.Context(), getUserCacheKey(7002)).Result()
	require.NoError(t, err)
	assert.Positive(t, ttl)
}

// TestTryReserveUserQuotaCacheInsufficient DB 余额不足（cache 与 DB 一致为 100，
// quota=101）：DB-first 权威拒绝，cache 被失效重建（下次读取从 DB 水合）。
func TestTryReserveUserQuotaCacheInsufficient(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 7003, 100)
	seedCompleteUserHash(t, 7003, 100)

	reserved, err := TryReserveUserQuota(7003, 101)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 100, getReserveTestUserQuota(t, 7003))

	assert.False(t, srv.keyExists(t, getUserCacheKey(7003)), "DB 拒绝后 cache 必须失效重建，不得残留可信余额")
}

// TestTryReserveUserQuotaPartialHashFallsBackToDB 残缺 hash 不被原地扣减：
// 走 DB 条件更新降级，残缺 hash 被失效。
func TestTryReserveUserQuotaPartialHashFallsBackToDB(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 7004, 100)
	seedPartialUserHash(t, 7004, 999999)

	reserved, err := TryReserveUserQuota(7004, 60)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 40, getReserveTestUserQuota(t, 7004))
	assert.False(t, srv.keyExists(t, getUserCacheKey(7004)), "partial hash must be invalidated, never incremented")
}

// TestTryReserveUserQuotaIdMismatchFallsBackToDB Id 不匹配的完整 hash 走 DB 降级并失效。
func TestTryReserveUserQuotaIdMismatchFallsBackToDB(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 7005, 100)
	other := &UserBase{
		Id:       888,
		Group:    "default",
		Role:     common.RoleCommonUser,
		Email:    "other@example.com",
		Quota:    100,
		Status:   common.UserStatusEnabled,
		Username: "other",
	}
	require.NoError(t, common.RedisHSetObj(getUserCacheKey(7005), other, 600*time.Second))

	reserved, err := TryReserveUserQuota(7005, 10)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 90, getReserveTestUserQuota(t, 7005))
	assert.False(t, srv.keyExists(t, getUserCacheKey(7005)), "id-mismatched hash must be invalidated")
}

// TestTryReserveUserQuotaStaleCacheDoesNotAmplifyBalance 旧缓存不得放大可用余额：
// 缓存显示 100 但 DB 只有 10，reserve 50 必须失败（DB 权威 gate），失败后 cache
// 被失效重建（不残留虚高余额），任何路径都不得让缓存可信余额高于 durable DB。
func TestTryReserveUserQuotaStaleCacheDoesNotAmplifyBalance(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 7006, 10)
	seedCompleteUserHash(t, 7006, 100)

	reserved, err := TryReserveUserQuota(7006, 50)
	require.NoError(t, err)
	assert.False(t, reserved, "stale-inflated cache must not authorize spend")
	assert.Equal(t, 10, getReserveTestUserQuota(t, 7006))

	assert.False(t, srv.keyExists(t, getUserCacheKey(7006)), "DB 拒绝后虚高 cache 必须失效重建")

	reserved, err = TryReserveUserQuota(7006, 10)
	require.NoError(t, err)
	assert.True(t, reserved, "amount within real DB balance must still succeed")
	assert.Equal(t, 0, getReserveTestUserQuota(t, 7006))
}

// TestTryReserveUserQuotaPersistFailsCompensatesCache DB-first 下用户已删除：
// DB 权威拒绝（行不存在），cache 必须失效重建，不残留任何可信余额。
func TestTryReserveUserQuotaPersistFailsCompensatesCache(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 7007, 100)
	seedCompleteUserHash(t, 7007, 100)
	require.NoError(t, DB.Where("id = ?", 7007).Delete(&User{}).Error)

	reserved, err := TryReserveUserQuota(7007, 50)
	require.NoError(t, err)
	assert.False(t, reserved)

	assert.False(t, srv.keyExists(t, getUserCacheKey(7007)), "用户已删除时 cache 必须失效，不得残留可信余额")
}

// TestTryReserveUserQuotaRedisUnavailableFallsBackToDB Redis 故障 → DB 条件更新降级。
func TestTryReserveUserQuotaRedisUnavailableFallsBackToDB(t *testing.T) {
	truncateTables(t)

	oldRedisEnabled, oldRDB := common.RedisEnabled, common.RDB
	common.RedisEnabled = true
	common.RDB = redis.NewClient(&redis.Options{
		Dialer: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("forced redis failure")
		},
		MaxRetries: -1,
	})
	t.Cleanup(func() {
		_ = common.RDB.Close()
		common.RedisEnabled, common.RDB = oldRedisEnabled, oldRDB
	})

	insertUserForPaymentGuardTest(t, 7008, 100)

	reserved, err := TryReserveUserQuota(7008, 60)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 40, getReserveTestUserQuota(t, 7008))

	reserved, err = TryReserveUserQuota(7008, 41)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 40, getReserveTestUserQuota(t, 7008))
}

// TestTryReserveUserQuotaRDBNilNoPanic RedisEnabled=true 且 RDB=nil：DB 条件更新降级，不 panic。
func TestTryReserveUserQuotaRDBNilNoPanic(t *testing.T) {
	truncateTables(t)

	oldRedisEnabled, oldRDB := common.RedisEnabled, common.RDB
	common.RedisEnabled = true
	common.RDB = nil
	t.Cleanup(func() {
		common.RedisEnabled, common.RDB = oldRedisEnabled, oldRDB
	})

	insertUserForPaymentGuardTest(t, 7009, 100)

	require.NotPanics(t, func() {
		reserved, err := TryReserveUserQuota(7009, 40)
		require.NoError(t, err)
		assert.True(t, reserved)
	})
	assert.Equal(t, 60, getReserveTestUserQuota(t, 7009))
}

// TestTryReserveUserQuotaBatchModeSameInvariants 批量更新模式与直写模式行为一致：
// 条件直写、不超扣、余额不为负（本地先例：wallet 不走内存批量路径）。
func TestTryReserveUserQuotaBatchModeSameInvariants(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)

	oldBatchEnabled := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = true
	t.Cleanup(func() { common.BatchUpdateEnabled = oldBatchEnabled })

	insertUserForPaymentGuardTest(t, 7010, 10)
	seedCompleteUserHash(t, 7010, 10)

	reserved, err := TryReserveUserQuota(7010, 8)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 2, getReserveTestUserQuota(t, 7010))

	reserved, err = TryReserveUserQuota(7010, 3)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 2, getReserveTestUserQuota(t, 7010), "stale balance must not authorize a second spend")

	cached, err := GetUserCache(7010)
	require.NoError(t, err)
	assert.Equal(t, 2, cached.Quota)
}

// TestTryReserveUserQuotaConcurrentNoOverspend 并发预扣不超扣：
// N 个并发 reserve 的总成功额不得超过用户余额，cache 与 DB 一致且不为负。
func TestTryReserveUserQuotaConcurrentNoOverspend(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)

	const initialQuota = 100
	const perReserve = 15
	const workers = 12

	insertUserForPaymentGuardTest(t, 7011, initialQuota)
	seedCompleteUserHash(t, 7011, initialQuota)

	var successes atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reserved, err := TryReserveUserQuota(7011, perReserve)
			require.NoError(t, err)
			if reserved {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()

	got := successes.Load()
	assert.LessOrEqual(t, int(got*perReserve), initialQuota, "total reserved must not exceed balance")
	dbQuota := getReserveTestUserQuota(t, 7011)
	assert.Equal(t, initialQuota-int(got)*perReserve, dbQuota)
	assert.GreaterOrEqual(t, dbQuota, 0)

	// 并发冲突可能使缓存被失效（明确重建路径）：GetUserCache 从 DB 水合后必须收敛到 DB 值。
	userCache, err := GetUserCache(7011)
	require.NoError(t, err)
	require.NotNil(t, userCache)
	assert.Equal(t, dbQuota, userCache.Quota, "cache must converge to DB balance")
	assert.Equal(t, 7011, userCache.Id)
}

// TestTryReserveUserQuotaCacheHigherThanDBConvergesToDB cache 高于 DB 初始快照
// （DB=90/cache=100，quota=50）：reserve 必须成功（DB 权威 gate 判定 90 >= 50），
// 且最终 cache 不得高于 durable DB（CAS 对照 DB pre-snapshot 失败 → 失效重建，
// 由下次读取从 DB 水合 40）——旧高缓存不得继续被信任。
func TestTryReserveUserQuotaCacheHigherThanDBConvergesToDB(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 7120, 90)
	seedCompleteUserHash(t, 7120, 100)

	reserved, err := TryReserveUserQuota(7120, 50)
	require.NoError(t, err)
	assert.True(t, reserved, "DB 余额足够时不得被虚高 cache 拒绝")
	assert.Equal(t, 40, getReserveTestUserQuota(t, 7120))

	// 最终状态正确：cache 要么不存在（已失效重建），要么等于 DB 权威值 40。
	hash, err := common.RedisHGetAll(getUserCacheKey(7120))
	require.NoError(t, err)
	if len(hash) > 0 {
		assert.Equal(t, "40", hash["Quota"], "cache 若已重建必须等于 DB 权威值，不得残留虚高余额")
	} else {
		assert.False(t, srv.keyExists(t, getUserCacheKey(7120)))
	}
}

// TestTryReserveUserQuotaDBSuccessCacheSyncFailKeepsDBTruth DB 已提交成功但 cache
// 同步失败（注入 HINCRBY 故障）：reserve 必须返回 (true, nil)——DB 扣减已提交，
// 返回错误会诱使上层重试造成重复扣减；cache 被失效重建，不残留可信余额。
func TestTryReserveUserQuotaDBSuccessCacheSyncFailKeepsDBTruth(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 7121, 90)
	seedCompleteUserHash(t, 7121, 100)

	srv.setFailCommand("HINCRBY", getUserCacheKey(7121), "injected hincrby failure")
	reserved, err := TryReserveUserQuota(7121, 50)
	require.NoError(t, err)
	assert.True(t, reserved, "DB 已提交，reserve 必须成功（不得静默失败/诱使重试）")
	assert.Equal(t, 40, getReserveTestUserQuota(t, 7121))

	srv.clearFailCommands()
	assert.False(t, srv.keyExists(t, getUserCacheKey(7121)), "cache 同步失败后必须失效重建")
}

// TestTryReserveUserQuotaDBSuccessDelFailDoesNotAmplify DB 已提交、cache 同步失败
// 且 DEL 也失败（注入 HINCRBY+DEL 故障）：reserve 返回 (true, nil)；残留的虚高
// cache（100）不得被信任——后续 reserve 以 DB 为 gate，虚高值不能授权任何扣减。
func TestTryReserveUserQuotaDBSuccessDelFailDoesNotAmplify(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 7122, 90)
	seedCompleteUserHash(t, 7122, 100)

	srv.setFailCommand("HINCRBY", getUserCacheKey(7122), "injected hincrby failure")
	srv.setFailCommand("DEL", getUserCacheKey(7122), "injected del failure")
	reserved, err := TryReserveUserQuota(7122, 50)
	require.NoError(t, err)
	assert.True(t, reserved, "DB 已提交成功")
	assert.Equal(t, 40, getReserveTestUserQuota(t, 7122))

	// 故障恢复后：残留虚高 cache（100）不能放大可用余额（DB=40 < 45 必须拒绝）。
	srv.clearFailCommands()
	reserved, err = TryReserveUserQuota(7122, 45)
	require.NoError(t, err)
	assert.False(t, reserved, "stale-inflated cache must not authorize spend")
	assert.Equal(t, 40, getReserveTestUserQuota(t, 7122))
}

// TestTryReserveUserQuotaDBRejectsInvalidatesStaleCache DB 拒绝（90 < 95）时，
// 虚高 cache（100）必须被失效重建，不残留可信余额。
func TestTryReserveUserQuotaDBRejectsInvalidatesStaleCache(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 7123, 90)
	seedCompleteUserHash(t, 7123, 100)

	reserved, err := TryReserveUserQuota(7123, 95)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 90, getReserveTestUserQuota(t, 7123))
	assert.False(t, srv.keyExists(t, getUserCacheKey(7123)), "DB 拒绝后虚高 cache 必须失效")
}

// TestTryReserveUserQuotaBoundaries quota 边界：0 不扣减、MaxQuota 恰好可扣、
// MaxQuota+1 拒绝（禁止负扣/溢出）。
func TestTryReserveUserQuotaBoundaries(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 7124, common.MaxQuota)
	seedCompleteUserHash(t, 7124, common.MaxQuota)

	reserved, err := TryReserveUserQuota(7124, 0)
	require.NoError(t, err)
	assert.True(t, reserved, "quota=0 不扣减但视为成功")
	assert.Equal(t, common.MaxQuota, getReserveTestUserQuota(t, 7124))

	reserved, err = TryReserveUserQuota(7124, common.MaxQuota)
	require.NoError(t, err)
	assert.True(t, reserved, "quota=MaxQuota 且余额恰好够：成功")
	assert.Equal(t, 0, getReserveTestUserQuota(t, 7124))

	_, err = TryReserveUserQuota(7124, common.MaxQuota+1)
	require.Error(t, err, "quota 超上界必须拒绝")

	hash, err := common.RedisHGetAll(getUserCacheKey(7124))
	require.NoError(t, err)
	if len(hash) > 0 {
		assert.Equal(t, "0", hash["Quota"], "cache 必须收敛到 DB 值 0")
	}
}
