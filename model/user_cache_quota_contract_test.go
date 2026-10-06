package model

// 用户额度缓存契约测试（Stage 3 收口版）：
//   - 冷 cache 不创建残缺 hash；残缺/Id 不匹配 hash 不被 CAS 接受；
//   - CAS 增量仅在 cache == DB pre-snapshot 时应用，任何不一致一律 miss；
//   - quota 写路径 commit 后 invalidateUserCacheBestEffort（DEL），不做裸 delta；
//   - Redis disabled/nil/dial 失败 → 失效 no-op 或记日志，绝不 panic；
//   - mutation fence 存在期间不得发布旧 DB 快照；
//   - DB 权威读取不得把值 HSET 回缓存（读后写回已删除）。

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUserCacheQuotaContractColdCacheNoPartialHash 冷 cache 上执行 CAS delta 必须
// miss，不得创建残缺 hash。
func TestUserCacheQuotaContractColdCacheNoPartialHash(t *testing.T) {
	setupMiniRedisEnv(t)

	result, err := cacheApplyUserQuotaDeltaCAS(701, 0, -10)
	require.NoError(t, err)
	assert.Equal(t, cacheQuotaMiss, result)
	assert.False(t, userCacheKeyExists(t, 701), "cold cache must not create a partial hash")
}

// TestUserCacheQuotaContractPartialHashRejected 残缺 hash 不得被 CAS 接受；
// cacheGetUserBase 对残缺 hash DEL 后返回错误。
func TestUserCacheQuotaContractPartialHashRejected(t *testing.T) {
	setupMiniRedisEnv(t)
	seedPartialUserHash(t, 702, 100)

	result, err := cacheApplyUserQuotaDeltaCAS(702, 100, -10)
	require.NoError(t, err)
	assert.Equal(t, cacheQuotaMiss, result, "partial hash must not be accepted")

	_, err = cacheGetUserBase(702)
	require.Error(t, err, "partial hash must not be served as a complete user cache")
	assert.False(t, userCacheKeyExists(t, 702), "partial hash must be deleted")
}

// TestUserCacheQuotaContractStaleAsyncDeltaCannotInflateCache DB 在 cache 快照之外被
// 推进后，旧式异步 delta 不得把 cache 增量到超过 DB；commit 后必须 DEL，由下一次
// 读取从 DB 水合。
func TestUserCacheQuotaContractStaleAsyncDeltaCannotInflateCache(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)
	// wallet_refund_records 只在 wallet_refund_record_test.go 的独立 DB 中迁移；
	// 共享测试库需要幂等补迁移（AutoMigrate 可重复执行）。
	require.NoError(t, DB.AutoMigrate(&WalletRefundRecord{}))
	insertUserForPaymentGuardTest(t, 703, 100)
	seedCompleteUserHash(t, 703, 100)

	require.NoError(t, DB.Model(&User{}).Where("id = ?", 703).Update("quota", 150).Error)

	require.NoError(t, IdempotentIncreaseUserQuota("contract-stale-delta-703", 703, 100))

	assert.Equal(t, 250, getUserQuotaForPaymentGuardTest(t, 703))
	assert.False(t, userCacheKeyExists(t, 703), "cache must be DEL'd after commit, never blindly incremented")

	userCache, err := GetUserCache(703)
	require.NoError(t, err)
	require.NotNil(t, userCache)
	assert.Equal(t, 250, userCache.Quota, "hydration must reflect the DB value")
}

// TestUserCacheQuotaContractCASMissOnSnapshotMismatch cache 与 DB pre-snapshot 不一致
// 时 CAS 必须 miss；调用方失效后从 DB 重建。
func TestUserCacheQuotaContractCASMissOnSnapshotMismatch(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)
	insertUserForPaymentGuardTest(t, 704, 50)
	seedCompleteUserHash(t, 704, 999)

	result, err := cacheApplyUserQuotaDeltaCAS(704, 50, -10)
	require.NoError(t, err)
	assert.Equal(t, cacheQuotaMiss, result, "cache 999 != DB pre-snapshot 50 must miss")

	invalidateUserCacheBestEffort(704)
	assert.False(t, userCacheKeyExists(t, 704), "inconsistent cache must be invalidated")

	userCache, err := GetUserCache(704)
	require.NoError(t, err)
	require.NotNil(t, userCache)
	assert.Equal(t, 50, userCache.Quota, "rebuild must come from DB")
}

// TestUserCacheQuotaContractRedisDisabledInvalidateNoop Redis 关闭时失效是 no-op，
// 不触碰 Redis 里的已有缓存。
func TestUserCacheQuotaContractRedisDisabledInvalidateNoop(t *testing.T) {
	srv := setupMiniRedisEnv(t)
	seedCompleteUserHash(t, 705, 100)

	oldRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = oldRedisEnabled })

	invalidateUserCacheBestEffort(705)

	assert.True(t, srv.keyExists(t, getUserCacheKey(705)), "disabled redis must leave the cache untouched")
}

// TestUserCacheQuotaContractRedisNilNoPanic RedisEnabled=true 且 RDB=nil 时失效是
// no-op，不 panic。
func TestUserCacheQuotaContractRedisNilNoPanic(t *testing.T) {
	oldRedisEnabled, oldRDB := common.RedisEnabled, common.RDB
	common.RedisEnabled = true
	common.RDB = nil
	t.Cleanup(func() { common.RedisEnabled, common.RDB = oldRedisEnabled, oldRDB })

	require.NotPanics(t, func() { invalidateUserCacheBestEffort(706) })
}

// TestUserCacheQuotaContractRedisDialFailureLogsNoPanic Redis 客户端 dial 失败时失效
// 只记日志，不 panic。
func TestUserCacheQuotaContractRedisDialFailureLogsNoPanic(t *testing.T) {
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

	require.NotPanics(t, func() { invalidateUserCacheBestEffort(707) })
}

// TestUserCacheQuotaContractFenceBlocksStaleSnapshotPublish mutation fence 存在期间
// cacheInitUserBase 不得发布旧 DB 快照（fence 阻断返回 0，key 保持不存在）。
func TestUserCacheQuotaContractFenceBlocksStaleSnapshotPublish(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)
	insertUserForPaymentGuardTest(t, 708, 100)
	seedCompleteUserHash(t, 708, 100)

	require.NoError(t, invalidateUserCacheForMutation(708))

	stale := &User{
		Id:       708,
		Username: "contract-fence",
		Group:    "default",
		Role:     common.RoleCommonUser,
		Email:    "fence@example.com",
		Quota:    100,
		Status:   common.UserStatusEnabled,
	}
	result, err := cacheInitUserBase(*stale)
	require.NoError(t, err)
	assert.Equal(t, 0, result, "fence must block the stale snapshot publish")
	assert.False(t, userCacheKeyExists(t, 708), "fenced publish must not create the key")
}

// TestUserCacheQuotaContractCASAppliesOnlyOnMatchingSnapshot CAS 仅在 cache ==
// pre-snapshot 时应用（收敛到 pre+delta）；缓存被并发推进后再次 CAS 必须 miss，
// 调用方失效而非盲目增量。
func TestUserCacheQuotaContractCASAppliesOnlyOnMatchingSnapshot(t *testing.T) {
	setupMiniRedisEnv(t)
	seedCompleteUserHash(t, 709, 100)

	result, err := cacheApplyUserQuotaDeltaCAS(709, 100, -40)
	require.NoError(t, err)
	assert.Equal(t, cacheQuotaOK, result)
	hash, err := common.RedisHGetAll(getUserCacheKey(709))
	require.NoError(t, err)
	assert.Equal(t, "60", hash["Quota"], "cache must converge to pre+delta")

	seedCompleteUserHash(t, 709, 999)

	result, err = cacheApplyUserQuotaDeltaCAS(709, 100, -40)
	require.NoError(t, err)
	assert.Equal(t, cacheQuotaMiss, result, "cache 999 != pre 100 must miss, never blind increment")

	invalidateUserCacheBestEffort(709)
	assert.False(t, userCacheKeyExists(t, 709), "miss path must invalidate instead of incrementing")
}

// TestUserCacheQuotaContractIdempotentIncreaseInvalidatesCache 退款授信 commit 后缓存
// 被 DEL（而非增量），由下一次读取从 DB 水合。
func TestUserCacheQuotaContractIdempotentIncreaseInvalidatesCache(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)
	require.NoError(t, DB.AutoMigrate(&WalletRefundRecord{}))
	insertUserForPaymentGuardTest(t, 710, 100)
	seedCompleteUserHash(t, 710, 100)

	require.NoError(t, IdempotentIncreaseUserQuota("contract-refund-710", 710, 100))

	assert.Equal(t, 200, getUserQuotaForPaymentGuardTest(t, 710))
	assert.False(t, userCacheKeyExists(t, 710), "cache must be DEL'd after the refund commit")

	userCache, err := GetUserCache(710)
	require.NoError(t, err)
	require.NotNil(t, userCache)
	assert.Equal(t, 200, userCache.Quota, "hydration must reflect the refunded DB value")
}

// TestUserCacheQuotaContractDBReadDoesNotWriteBackCache DB 权威读取不得把值 HSET 回
// 缓存（读后写回已删除：无 CAS 基准的 HSET 会把过期值发布进活跃 hash）。
func TestUserCacheQuotaContractDBReadDoesNotWriteBackCache(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)
	insertUserForPaymentGuardTest(t, 711, 77)
	seedCompleteUserHash(t, 711, 50)

	quota, err := GetUserQuota(711, true)
	require.NoError(t, err)
	assert.Equal(t, 77, quota)

	hash, err := common.RedisHGetAll(getUserCacheKey(711))
	require.NoError(t, err)
	assert.Equal(t, "50", hash["Quota"], "DB-authoritative read must not HSET the cache")
}
