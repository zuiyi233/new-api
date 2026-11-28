package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 本文件覆盖 P1-A 的 group 认证权威与缓存失效契约：
//  1. GetUserCacheForAuth 在缓存命中后回查 DB 的 group：cache 旧值 / DB 已降级或
//     升级时，认证读取一律以 DB group 为准并自愈失效缓存；
//  2. 读取路径（GetUserGroup）不再做单字段 group HSET 写回：mutation 的
//     fence+DEL 后不可能被延迟写回"旧 group 重新发布"，缓存只能由完整 guarded
//     hydration 发布；
//  3. group mutation 与旧 hydration 并发时，旧 group 快照不得重新发布。

func insertUserWithGroupForTest(t *testing.T, id int, group string) {
	t.Helper()
	user := &User{
		Id:       id,
		Username: fmt.Sprintf("group-user-%d", id),
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    group,
		Quota:    100,
	}
	require.NoError(t, DB.Create(user).Error)
}

// seedCompleteUserHashWithGroup 用生产写入方（RedisHSetObj + UserBase）落一个
// 指定 group 的完整 user cache hash。
// LOCAL-ADAPT: ConcurrencyOverride 显式非 nil（0），避开上游 rc.41
// common/redis.go decodeRedisHashField 无法解码空指针占位（""）的回归。
func seedCompleteUserHashWithGroup(t *testing.T, userId int, quota int, group string) {
	t.Helper()
	concurrencyOverride := 0
	userCache := &UserBase{
		Id:                  userId,
		Group:               group,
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

// TestGetUserCacheForAuthGroupDBAuthority cache group 旧值（vip）、DB group 已
// 降级（default）时：认证读取必须以 DB group 为准，并自愈失效 stale cache。
func TestGetUserCacheForAuthGroupDBAuthority(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserWithGroupForTest(t, 7201, "vip")
	seedCompleteUserHashWithGroup(t, 7201, 100, "vip")
	require.True(t, userCacheKeyExists(t, 7201))

	// 绕过 mutation 直接降级 DB group，模拟遗漏失效路径。
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 7201).Update("group", "default").Error)

	uc, err := GetUserCacheForAuth(7201)
	require.NoError(t, err)
	assert.Equal(t, "default", uc.Group, "认证读取必须以 DB group 为准")
	assert.False(t, srv.keyExists(t, getUserCacheKey(7201)), "stale group cache 必须自愈失效")
	require.True(t, userCacheFenceExists(t, 7201))
}

// TestGetUserCacheForAuthGroupUpgradeDBWins cache group 旧值（default）、DB 已
// 升级（vip）时：认证读取返回 DB group 并自愈失效。
func TestGetUserCacheForAuthGroupUpgradeDBWins(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserWithGroupForTest(t, 7203, "vip")
	seedCompleteUserHashWithGroup(t, 7203, 100, "default")

	uc, err := GetUserCacheForAuth(7203)
	require.NoError(t, err)
	assert.Equal(t, "vip", uc.Group, "认证读取必须以 DB group 为准")
	assert.False(t, srv.keyExists(t, getUserCacheKey(7203)), "mismatch 必须自愈失效")
}

// TestGetUserCacheForAuthGroupMatchKeepsCacheWarm cache 与 DB group 一致时：
// 不得失效缓存（缓存里可能还有 live quota mutation），不得升起 fence。
func TestGetUserCacheForAuthGroupMatchKeepsCacheWarm(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserWithGroupForTest(t, 7202, "vip")
	seedCompleteUserHashWithGroup(t, 7202, 100, "vip")

	uc, err := GetUserCacheForAuth(7202)
	require.NoError(t, err)
	assert.Equal(t, "vip", uc.Group)
	assert.True(t, srv.keyExists(t, getUserCacheKey(7202)), "一致时不得失效缓存")
	assert.False(t, userCacheFenceExists(t, 7202), "一致时不得升起 fence")
}

// TestGetUserGroupReadPathNoStaleSingleFieldWriteback 读取路径不写单字段 group：
// mutation fence+DEL 后 GetUserGroup 服务 DB 值且不产生任何残缺 hash；fence
// 过期后只允许完整 guarded hydration 发布新 group。
func TestGetUserGroupReadPathNoStaleSingleFieldWriteback(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserWithGroupForTest(t, 7204, "vip")
	seedCompleteUserHashWithGroup(t, 7204, 100, "vip")

	user := loadUserForTest(t, 7204)
	require.Equal(t, "vip", user.Group)
	user.Group = "default"
	require.NoError(t, user.Update(false))
	require.True(t, userCacheFenceExists(t, 7204))
	require.False(t, userCacheKeyExists(t, 7204))

	// fence 期间读取：服务 DB 值，且不得产生任何 hash（无单字段 HSET 写回）。
	group, err := GetUserGroup(7204, false)
	require.NoError(t, err)
	assert.Equal(t, "default", group)
	hash, err := common.RedisHGetAll(getUserCacheKey(7204))
	require.NoError(t, err)
	assert.Empty(t, hash, "fence 期间不得写入任何 hash（含单字段残缺 hash）")

	// fence 过期后：完整 guarded hydration 发布新 group。水合可能由本测试的显式
	// 调用完成（code=1），也可能由读取路径的异步水合先一步完成（code=2 热刷新），
	// 两种都是契约允许的行为；最终缓存必须是完整 schema 且为新 group。
	srv.FastForward(time.Duration(userCacheFenceSeconds+1) * time.Second)
	code, err := cacheInitUserBase(*loadUserForTest(t, 7204))
	require.NoError(t, err)
	assert.Contains(t, []int{1, 2}, code, "fence 过期后允许发布（1）或热刷新（2）")
	hash, err = common.RedisHGetAll(getUserCacheKey(7204))
	require.NoError(t, err)
	assert.True(t, userCacheHashComplete(hash), "水合必须是完整 schema，不得是单字段残缺 hash")
	assert.Equal(t, "default", hash["Group"])
}

// TestGroupMutationFenceBlocksStaleGroupHydration 持有 pre-mutation 快照（旧
// group）的 hydrator 不得在 mutation 后重新发布旧 group；fence 过期后只发布
// 新 group。
func TestGroupMutationFenceBlocksStaleGroupHydration(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserWithGroupForTest(t, 7205, "vip")
	seedCompleteUserHashWithGroup(t, 7205, 100, "vip")

	stale := *loadUserForTest(t, 7205)
	require.Equal(t, "vip", stale.Group)

	downgrading := stale
	downgrading.Group = "default"
	require.NoError(t, downgrading.Update(false))

	code, err := cacheInitUserBase(stale)
	require.NoError(t, err)
	assert.Zero(t, code, "pre-mutation 旧 group 快照不得在 fence 期间重新发布")
	_, err = cacheGetUserBase(7205)
	require.Error(t, err, "fence 期间缓存必须保持为空")

	uc, err := GetUserCacheForAuth(7205)
	require.NoError(t, err)
	assert.Equal(t, "default", uc.Group, "认证读取以 DB group 为准")

	srv.FastForward(time.Duration(userCacheFenceSeconds+1) * time.Second)
	code, err = cacheInitUserBase(downgrading)
	require.NoError(t, err)
	assert.Equal(t, 1, code)
	cached, err := GetUserCache(7205)
	require.NoError(t, err)
	assert.Equal(t, "default", cached.Group, "fence 过期后只发布新 group")
}
