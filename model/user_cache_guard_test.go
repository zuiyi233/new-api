package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupMiniRedisEnv 启用 Redis 并指向进程内 mini redis 服务器；测试结束后恢复全局状态。
func setupMiniRedisEnv(t *testing.T) *miniRedis {
	t.Helper()
	srv := newMiniRedis(t)
	oldRedisEnabled, oldRDB := common.RedisEnabled, common.RDB
	common.RedisEnabled = true
	common.RDB = redis.NewClient(&redis.Options{Addr: srv.Addr(), MaxRetries: -1})
	t.Cleanup(func() {
		_ = common.RDB.Close()
		common.RedisEnabled, common.RDB = oldRedisEnabled, oldRDB
	})
	return srv
}

// saveRestoreQuotaPerUnit 保存并恢复 common.QuotaPerUnit（自 backup
// model/topup_epay_test.go 提取，供 user cache/aff quota 测试共用）。
// LOCAL-ADAPT: 上游基线无此 helper。
func saveRestoreQuotaPerUnit(t *testing.T) {
	t.Helper()
	oldQuotaPerUnit := common.QuotaPerUnit
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
}

// seedCompleteUserHash 用生产写入方（RedisHSetObj + UserBase）落一个完整 user cache hash。
// LOCAL-ADAPT: ConcurrencyOverride 显式非 nil（0），避开上游 rc.41
// common/redis.go decodeRedisHashField 无法解码空指针占位（""）的回归。
func seedCompleteUserHash(t *testing.T, userId int, quota int) {
	t.Helper()
	concurrencyOverride := 0
	userCache := &UserBase{
		Id:                  userId,
		Group:               "default",
		Role:                common.RoleCommonUser,
		Email:               "cache@example.com",
		Quota:               quota,
		Status:              common.UserStatusEnabled,
		Username:            fmt.Sprintf("cache-user-%d", userId),
		ConcurrencyOverride: &concurrencyOverride,
	}
	userCache.CacheExpiresAt = time.Now().Add(600 * time.Second).UnixMilli()
	mac, err := userCache.cacheMAC()
	require.NoError(t, err)
	userCache.CacheMAC = mac
	require.NoError(t, common.RedisHSetObj(getUserCacheKey(userId), userCache, 600*time.Second))
}

// seedPartialUserHash 构造带 TTL 但只有 Quota 字段的残缺 user cache hash（模拟
// 旧版/外部写入方留下的部分 hash —— TTL 存在并不能证明 hash 完整）。
func seedPartialUserHash(t *testing.T, userId int, quota int) {
	t.Helper()
	key := getUserCacheKey(userId)
	require.NoError(t, common.RedisHSetField(key, "Quota", fmt.Sprintf("%d", quota)))
	rdb := common.RDB
	ctx := t.Context()
	_, err := rdb.Expire(ctx, key, 600*time.Second).Result()
	require.NoError(t, err)
}

func userCacheKeyExists(t *testing.T, userId int) bool {
	t.Helper()
	rdb := common.RDB
	count, err := rdb.Exists(t.Context(), getUserCacheKey(userId)).Result()
	require.NoError(t, err)
	return count > 0
}

// TestRechargeEpayRedisNilRDBNeverPanics 覆盖 RedisEnabled=true 且 RDB=nil 的崩溃窗口：
// 充值事务已提交后的缓存同步不得 panic，DB 入账事实必须完整保留。
func TestRechargeEpayRedisNilRDBNeverPanics(t *testing.T) {
	truncateTables(t)
	saveRestoreQuotaPerUnit(t)
	common.QuotaPerUnit = 500000

	oldRedisEnabled, oldRDB := common.RedisEnabled, common.RDB
	common.RedisEnabled = true
	common.RDB = nil
	t.Cleanup(func() {
		common.RedisEnabled, common.RDB = oldRedisEnabled, oldRDB
	})

	insertUserForPaymentGuardTest(t, 601, 0)
	order := createEpayTestOrder(t, 601, "EPAYCTL_RDBNIL", PaymentProviderEpay, common.TopUpStatusPending)

	require.NotPanics(t, func() {
		alreadyDone, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
		require.NoError(t, err)
		assert.False(t, alreadyDone)
	})
	assert.Equal(t, 2*500000, getUserQuotaForPaymentGuardTest(t, 601))
	assert.Equal(t, common.TopUpStatusSuccess, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))
}

// TestGetUserCacheRejectsPartialHashAndHydratesFromDB 残缺 hash 不得被 GetUserCache
// 当作完整用户缓存返回；必须失效并从 DB 完整水合。
func TestGetUserCacheRejectsPartialHashAndHydratesFromDB(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 606, 42)
	seedPartialUserHash(t, 606, 999999)

	userCache, err := GetUserCache(606)
	require.NoError(t, err)
	require.NotNil(t, userCache)
	assert.Equal(t, 606, userCache.Id)
	assert.Equal(t, 42, userCache.Quota, "value must come from DB, not the partial hash")
	assert.False(t, srv.keyExists(t, getUserCacheKey(606)), "partial hash must be invalidated")
}

// TestRechargeEpayCreditCommitInvalidatesCacheAndHydratesFromDB 充值 commit 后不再做
// cache delta：旧预提交快照不得残留。缓存要么被 DEL、要么被并发读取从 DB 水合为
// 权威新值（充值流程自身的读路径可能触发水合），绝不可能是旧快照 + 盲增量。
func TestRechargeEpayCreditCommitInvalidatesCacheAndHydratesFromDB(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)
	saveRestoreQuotaPerUnit(t)
	common.QuotaPerUnit = 500000

	insertUserForPaymentGuardTest(t, 607, 100000)
	seedCompleteUserHash(t, 607, 100000)
	order := createEpayTestOrder(t, 607, "EPAYCTL_CACHEFULL", PaymentProviderEpay, common.TopUpStatusPending)

	alreadyDone, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, 1100000, getUserQuotaForPaymentGuardTest(t, 607))

	hash, err := common.RedisHGetAll(getUserCacheKey(607))
	require.NoError(t, err)
	if len(hash) > 0 {
		assert.True(t, userCacheHashComplete(hash), "any surviving cache must be a complete hash")
		assert.Equal(t, "1100000", hash["Quota"], "cache must not carry the stale pre-commit snapshot (no blind delta)")
	}

	userCache, err := GetUserCache(607)
	require.NoError(t, err)
	require.NotNil(t, userCache)
	assert.Equal(t, 1100000, userCache.Quota, "hydration must come from the committed DB value")
}

// TestUserCacheHashCompleteSchemaGuard 本地 cache schema 校验的确定性单元用例。
func TestUserCacheHashCompleteSchemaGuard(t *testing.T) {
	complete := map[string]string{
		"Id": "1", "Group": "default", "Role": "1", "Email": "e@e.com",
		"Quota": "100", "Status": "1", "Username": "u", "Setting": "", "ConcurrencyOverride": "",
	}
	assert.True(t, userCacheHashComplete(complete))
	for _, missing := range userCacheRequiredFields {
		partial := make(map[string]string, len(complete))
		for k, v := range complete {
			partial[k] = v
		}
		delete(partial, missing)
		assert.False(t, userCacheHashComplete(partial), "hash missing field %s must be incomplete", missing)
	}
	assert.False(t, userCacheHashComplete(nil))
	assert.False(t, userCacheHashComplete(map[string]string{}))
}
