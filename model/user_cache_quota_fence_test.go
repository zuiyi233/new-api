package model

// 批次 D：quota commit 后的用户缓存失效必须带 mutation fence（post-commit
// fence+DEL，与 invalidateUserCacheForMutation 共用 fenceAndDeleteUserCachePipe），
// 关闭"读者 commit 前读到 DB 旧值 → 异步 cacheInitUserBase 在 DEL 之后发布 →
// 旧快照污染缓存至 TTL"的窗口（token 侧与用户元数据 mutation 侧已有同款 fence
// 模式）。
// 全部用例走真实 quota commit 路径（TryReserveUserQuota / IncreaseUserQuota /
// IdempotentIncreaseUserQuota）触发 post-commit 失效，不手工调用失效函数代替。
// fence 过期用 miniRedis 虚拟时钟（FastForward），不依赖墙钟、无随机 sleep。

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUserQuotaReserveCommitFenceBlocksStaleHydrationRace
// TryReserveUserQuota CAS-miss 路径：commit 后 fence+DEL；持有 pre-commit 旧快照
// 的 hydrator 不得在 fence 期间发布（缓存不被 V_old 污染）；fence 过期后从 DB
// 重水合新值。
func TestUserQuotaReserveCommitFenceBlocksStaleHydrationRace(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 713, 100)
	seedCompleteUserHash(t, 713, 999) // 缓存 ≠ DB → CAS 必 miss，确定进 fence+DEL 分支

	// hydrator 在 commit 前读到的旧 DB 快照（Quota=100）。
	stale := *loadUserForTest(t, 713)
	assert.Equal(t, 100, stale.Quota)

	ok, err := TryReserveUserQuota(713, 40)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, 60, getUserQuotaForPaymentGuardTest(t, 713))
	assert.False(t, userCacheKeyExists(t, 713), "post-commit cache must be DEL'd")
	require.True(t, userCacheFenceExists(t, 713), "post-commit fence must be up")

	// 模拟旧 snapshot 晚到发布：fence 必须阻断，缓存保持为空。
	code, err := cacheInitUserBase(stale)
	require.NoError(t, err)
	assert.Zero(t, code, "pre-commit snapshot must not be published while fenced")
	_, err = cacheGetUserBase(713)
	require.Error(t, err, "cache must stay empty while fenced")

	// fence 过期后：只允许从 DB 重水合 60。
	srv.FastForward(time.Duration(userCacheFenceSeconds+1) * time.Second)
	code, err = cacheInitUserBase(*loadUserForTest(t, 713))
	require.NoError(t, err)
	assert.Equal(t, 1, code)
	hash, err := common.RedisHGetAll(getUserCacheKey(713))
	require.NoError(t, err)
	assert.Equal(t, "60", hash["Quota"])
}

// TestUserQuotaRefundCommitFenceBlocksStaleHydration
// IdempotentIncreaseUserQuota 纯 commit 路径（无 CAS）：退款 commit 后 fence+DEL；
// 旧快照（100）发布被阻断；fence 过期后重水合 200。
func TestUserQuotaRefundCommitFenceBlocksStaleHydration(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)
	// wallet_refund_records 只在 wallet_refund_record_test.go 的独立 DB 中迁移；
	// 共享测试库需要幂等补迁移（AutoMigrate 可重复执行）。
	require.NoError(t, DB.AutoMigrate(&WalletRefundRecord{}))

	insertUserForPaymentGuardTest(t, 714, 100)
	seedCompleteUserHash(t, 714, 100)

	stale := *loadUserForTest(t, 714)
	assert.Equal(t, 100, stale.Quota)

	require.NoError(t, IdempotentIncreaseUserQuota("quota-fence-refund-714", 714, 100))

	assert.Equal(t, 200, getUserQuotaForPaymentGuardTest(t, 714))
	assert.False(t, userCacheKeyExists(t, 714), "post-commit cache must be DEL'd")
	require.True(t, userCacheFenceExists(t, 714), "post-commit fence must be up")

	code, err := cacheInitUserBase(stale)
	require.NoError(t, err)
	assert.Zero(t, code, "pre-commit snapshot must not be published while fenced")
	_, err = cacheGetUserBase(714)
	require.Error(t, err, "cache must stay empty while fenced")

	srv.FastForward(time.Duration(userCacheFenceSeconds+1) * time.Second)
	code, err = cacheInitUserBase(*loadUserForTest(t, 714))
	require.NoError(t, err)
	assert.Equal(t, 1, code)
	hash, err := common.RedisHGetAll(getUserCacheKey(714))
	require.NoError(t, err)
	assert.Equal(t, "200", hash["Quota"])
}

// TestUserQuotaIncreaseCommitFenceBlocksStaleHydration
// IncreaseUserQuota CAS-miss 路径（缓存 999 ≠ DB 100 → 失效重建）：commit 后
// fence+DEL；旧快照（100）发布被阻断；fence 过期后重水合 150。
func TestUserQuotaIncreaseCommitFenceBlocksStaleHydration(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 715, 100)
	seedCompleteUserHash(t, 715, 999) // 缓存 ≠ DB → CAS 必 miss

	stale := *loadUserForTest(t, 715)
	assert.Equal(t, 100, stale.Quota)

	require.NoError(t, IncreaseUserQuota(715, 50, false))

	assert.Equal(t, 150, getUserQuotaForPaymentGuardTest(t, 715))
	assert.False(t, userCacheKeyExists(t, 715), "post-commit cache must be DEL'd")
	require.True(t, userCacheFenceExists(t, 715), "post-commit fence must be up")

	code, err := cacheInitUserBase(stale)
	require.NoError(t, err)
	assert.Zero(t, code, "pre-commit snapshot must not be published while fenced")
	_, err = cacheGetUserBase(715)
	require.Error(t, err, "cache must stay empty while fenced")

	srv.FastForward(time.Duration(userCacheFenceSeconds+1) * time.Second)
	code, err = cacheInitUserBase(*loadUserForTest(t, 715))
	require.NoError(t, err)
	assert.Equal(t, 1, code)
	hash, err := common.RedisHGetAll(getUserCacheKey(715))
	require.NoError(t, err)
	assert.Equal(t, "150", hash["Quota"])
}

// TestUserQuotaCommitInvalidationFailureKeepsDBCommit
// post-commit 失效的 SET(fence)/DEL(cache) 均故障（Redis 故障注入）：DB 已提交的
// 结果不得被撤销——TryReserveUserQuota 返回 (true, nil) 且不 panic，DB quota 保持
// 70；故障恢复后 fence 过期，缓存可从 DB 重水合权威值。冷 cache 保证 CAS 必
// miss（cacheQuotaMiss → post-commit 失效分支），使注入的故障必然被触达。
func TestUserQuotaCommitInvalidationFailureKeepsDBCommit(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 716, 100)
	// 冷 cache → CAS miss → invalidateUserCacheBestEffort（SET fence + DEL）必被调用。
	srv.setFailCommand("SET", getUserCacheFenceKey(716), "injected")
	srv.setFailCommand("DEL", getUserCacheKey(716), "injected")

	ok, err := TryReserveUserQuota(716, 30)
	require.NoError(t, err)
	require.True(t, ok, "cache invalidation failure must not revoke the committed DB deduction")
	assert.Equal(t, 70, getUserQuotaForPaymentGuardTest(t, 716), "DB commit must be preserved")
	assert.False(t, userCacheFenceExists(t, 716), "SET failed: no fence may be up")

	// 故障恢复 + fence 到期后：从 DB 重水合 70。
	srv.clearFailCommands()
	srv.FastForward(time.Duration(userCacheFenceSeconds+1) * time.Second)
	code, err := cacheInitUserBase(*loadUserForTest(t, 716))
	require.NoError(t, err)
	assert.Equal(t, 1, code)
	hash, err := common.RedisHGetAll(getUserCacheKey(716))
	require.NoError(t, err)
	assert.Equal(t, "70", hash["Quota"], "after recovery, hydration must reflect the committed DB value")
}

// TestUserQuotaReserveCASSuccessNoOverwriteByStaleHydrator
// CAS 命中路径（cache == DB pre-snapshot）：commit 后缓存收敛到 DB 新值（无 DEL
// 无 fence）；携带旧快照的 hydrator 只能刷 TTL（code 2），不得覆盖收敛后的值。
func TestUserQuotaReserveCASSuccessNoOverwriteByStaleHydrator(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 717, 100)
	seedCompleteUserHash(t, 717, 100)

	stale := *loadUserForTest(t, 717)
	assert.Equal(t, 100, stale.Quota)

	ok, err := TryReserveUserQuota(717, 40)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, 60, getUserQuotaForPaymentGuardTest(t, 717))
	hash, err := common.RedisHGetAll(getUserCacheKey(717))
	require.NoError(t, err)
	assert.Equal(t, "60", hash["Quota"], "CAS hit must converge the cache to the DB post value")
	assert.False(t, userCacheFenceExists(t, 717), "CAS hit must not raise a fence")

	code, err := cacheInitUserBase(stale)
	require.NoError(t, err)
	assert.Equal(t, 2, code, "stale hydrator may only refresh TTL, never overwrite")
	hash, err = common.RedisHGetAll(getUserCacheKey(717))
	require.NoError(t, err)
	assert.Equal(t, "60", hash["Quota"], "stale snapshot must not overwrite the converged cache")
}
