package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 批次 E：GetUserSetting / GetUsernameById 的"DB 读成功后异步单字段 HSET 写回
// 缓存"已删除——读路径不得再以无 CAS 基准的单字段 HSET 向活跃 user cache hash
// 发布（含 mutation fence+DEL 后旧写回晚到、污染重建完整 hash 的窗口）；cache
// 只能由 cacheInitUserBase guarded 完整水合发布。用例 ID 段 7401-7405。

// TestGetUserSettingDBReadDoesNotWriteBackCache 完整 hash 已存在（Setting=旧值）、
// DB setting 已更新时：GetUserSetting 返回 DB 新值（读语义不变），且不得用单
// 字段 HSET 覆盖 hash 中的旧 Setting；完整 hash 保持完整。
func TestGetUserSettingDBReadDoesNotWriteBackCache(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)

	oldSetting := `{"language":"zh","notify_type":"email"}`
	newSetting := `{"language":"en"}`

	insertUserForPaymentGuardTest(t, 7401, 100)
	seedCompleteUserHash(t, 7401, 100)
	require.NoError(t, common.RedisHSetField(getUserCacheKey(7401), "Setting", oldSetting))

	require.NoError(t, DB.Model(&User{}).Where("id = ?", 7401).Update("setting", newSetting).Error)

	setting, err := GetUserSetting(7401, true)
	require.NoError(t, err)
	assert.Equal(t, "en", setting.Language, "DB 读语义必须不变")

	hash, err := common.RedisHGetAll(getUserCacheKey(7401))
	require.NoError(t, err)
	assert.True(t, userCacheHashComplete(hash), "完整 hash 不得被破坏")
	assert.Equal(t, oldSetting, hash["Setting"], "读后写回已删除：hash 中 Setting 必须仍是 seed 旧值")
}

// TestGetUsernameByIdDBReadDoesNotWriteBackCache 与 Setting 同构：DB 改名后
// GetUsernameById 返回新名，hash 中 Username 保持 seed 旧值，完整 hash 不变。
func TestGetUsernameByIdDBReadDoesNotWriteBackCache(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 7402, 100)
	seedCompleteUserHash(t, 7402, 100)
	hashBefore, err := common.RedisHGetAll(getUserCacheKey(7402))
	require.NoError(t, err)
	oldName := hashBefore["Username"]
	require.NotEmpty(t, oldName)

	require.NoError(t, DB.Model(&User{}).Where("id = ?", 7402).Update("username", "renamed-7402").Error)

	name, err := GetUsernameById(7402, true)
	require.NoError(t, err)
	assert.Equal(t, "renamed-7402", name, "DB 读语义必须不变")

	hash, err := common.RedisHGetAll(getUserCacheKey(7402))
	require.NoError(t, err)
	assert.True(t, userCacheHashComplete(hash), "完整 hash 不得被破坏")
	assert.Equal(t, oldName, hash["Username"], "读后写回已删除：hash 中 Username 必须仍是 seed 旧值")
}

// TestGetUserSettingColdCacheNoPartialHash 冷 cache 下 DB 直读不得创建任何
// （残缺）hash：写回删除后读路径是纯读。
func TestGetUserSettingColdCacheNoPartialHash(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 7403, 100)
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 7403).Update("setting", `{"language":"en"}`).Error)

	setting, err := GetUserSetting(7403, true)
	require.NoError(t, err)
	assert.Equal(t, "en", setting.Language)
	assert.False(t, srv.keyExists(t, getUserCacheKey(7403)), "DB 读不得创建残缺 hash")
}

// TestUserReadWritebackDoesNotResurrectAfterMutationDel mutation 的 fence+DEL
// 之后，GetUsernameById 直读 DB 不得以单字段 HSET 复活残缺 hash；fence 过期后
// 只允许 guarded 完整水合发布 DB 新名。
func TestUserReadWritebackDoesNotResurrectAfterMutationDel(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 7404, 100)
	seedCompleteUserHash(t, 7404, 100)
	require.True(t, userCacheKeyExists(t, 7404))

	require.NoError(t, invalidateUserCacheForMutation(7404), "mutation fence+DEL 必须成功")
	require.False(t, userCacheKeyExists(t, 7404))
	require.True(t, userCacheFenceExists(t, 7404))

	name, err := GetUsernameById(7404, true)
	require.NoError(t, err)
	assert.Equal(t, "payment_guard_user", name, "fence 期间直读 DB")
	assert.False(t, srv.keyExists(t, getUserCacheKey(7404)), "旧写回不得复活残缺 hash")

	srv.FastForward(time.Duration(userCacheFenceSeconds+1) * time.Second)
	cached, err := GetUserCache(7404)
	require.NoError(t, err)
	assert.Equal(t, "payment_guard_user", cached.Username, "fence 过期后从 DB 完整水合")

	require.Eventually(t, func() bool {
		return srv.keyExists(t, getUserCacheKey(7404))
	}, 2*time.Second, 10*time.Millisecond, "异步 guarded 水合必须完成发布")
	hash, err := common.RedisHGetAll(getUserCacheKey(7404))
	require.NoError(t, err)
	assert.True(t, userCacheHashComplete(hash), "水合必须是完整 schema，不得是单字段残缺 hash")
	assert.Equal(t, "payment_guard_user", hash["Username"], "水合必须携带 DB 新名")
}

// TestGetUserSettingRedisDisabledDBReadNoCacheWrite Redis 关闭时两个读函数仍
// 返回 DB 值，且不触碰任何缓存状态。
func TestGetUserSettingRedisDisabledDBReadNoCacheWrite(t *testing.T) {
	truncateTables(t)
	oldRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = oldRedisEnabled })

	insertUserForPaymentGuardTest(t, 7405, 100)
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 7405).Update("setting", `{"language":"en"}`).Error)

	setting, err := GetUserSetting(7405, true)
	require.NoError(t, err)
	assert.Equal(t, "en", setting.Language, "Redis 关闭时 DB 读语义不变")

	name, err := GetUsernameById(7405, true)
	require.NoError(t, err)
	assert.Equal(t, "payment_guard_user", name, "Redis 关闭时 DB 读语义不变")
}
