package model

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 本文件覆盖批次 A 的 user/token cache fail-closed 与认证状态一致性契约：
//  1. user mutation（Update/Edit/Delete/HardDelete/ClearBinding/BindEmailToUser）
//     在写库前完成 fence+DEL，失效失败拒绝 DB mutation（fail closed）；
//  2. 并发水合：pre-mutation 快照不得在 fence 期间重新发布；
//  3. 认证路径（GetUserCacheForAuth / ValidateUserToken）以 DB 为权威：
//     DB 已禁用/删除而缓存仍 enabled 时认证必须拒绝并自愈失效。

func loadUserForTest(t *testing.T, id int) *User {
	t.Helper()
	user, err := GetUserById(id, true)
	require.NoError(t, err)
	return user
}

func userCacheFenceExists(t *testing.T, userId int) bool {
	t.Helper()
	count, err := common.RDB.Exists(t.Context(), getUserCacheFenceKey(userId)).Result()
	require.NoError(t, err)
	return count > 0
}

func tokenCacheFenceExists(t *testing.T, key string) bool {
	t.Helper()
	count, err := common.RDB.Exists(t.Context(), getTokenCacheFenceKey(key)).Result()
	require.NoError(t, err)
	return count > 0
}

func softDeletedAtValid(t *testing.T, id int) bool {
	t.Helper()
	var user User
	require.NoError(t, DB.Unscoped().First(&user, id).Error)
	return user.DeletedAt.Valid
}

// TestUserUpdateInvalidatesCacheBeforeWriteAndFenceBlocksStalePublish
// Update 写前失效 + fence：缓存被删除、fence 升起；fence 期间读取服务 DB 值且
// 不发布缓存；fence 过期后按新状态重新水合。
func TestUserUpdateInvalidatesCacheBeforeWriteAndFenceBlocksStalePublish(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 6101, 100)
	seedCompleteUserHash(t, 6101, 100)

	user := loadUserForTest(t, 6101)
	user.Status = common.UserStatusDisabled
	require.NoError(t, user.Update(false))

	require.False(t, userCacheKeyExists(t, 6101), "pre-update cache must be deleted")
	require.True(t, userCacheFenceExists(t, 6101), "mutation fence must be up")

	// fence 期间：GetUserCacheForAuth 服务 DB 值（disabled），不得发布缓存。
	uc, err := GetUserCacheForAuth(6101)
	require.NoError(t, err)
	assert.Equal(t, common.UserStatusDisabled, uc.Status)
	assert.False(t, userCacheKeyExists(t, 6101), "must not publish while fenced")

	// fence 过期后：新读取从 DB 完整水合（disabled）。
	srv.FastForward(time.Duration(userCacheFenceSeconds+1) * time.Second)
	code, err := cacheInitUserBase(*loadUserForTest(t, 6101))
	require.NoError(t, err)
	assert.Equal(t, 1, code)
	cached, err := GetUserCache(6101)
	require.NoError(t, err)
	assert.Equal(t, common.UserStatusDisabled, cached.Status)
}

// TestUserMutationFenceFailFailsClosed SET/DEL 故障时 user mutation 必须 fail
// closed：返回明确错误且 DB 不变（旧 enabled hash 仍可被读取者信任时不得写库）。
func TestUserMutationFenceFailFailsClosed(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 6102, 100)
	seedCompleteUserHash(t, 6102, 100)
	user := loadUserForTest(t, 6102)

	srv.setFailCommand("SET", getUserCacheFenceKey(6102), "injected set failure")
	srv.setFailCommand("DEL", getUserCacheKey(6102), "injected del failure")

	user.Status = common.UserStatusDisabled
	err := user.Update(false)
	require.Error(t, err, "fence 失败必须 fail closed")
	reloaded := loadUserForTest(t, 6102)
	assert.Equal(t, common.UserStatusEnabled, reloaded.Status, "DB 不得变更")

	// 旧 hash 仍可读：mutation 未执行，缓存与 DB 一致，不构成认证窗口。
	hash, err := common.RedisHGetAll(getUserCacheKey(6102))
	require.NoError(t, err)
	assert.Equal(t, strconv.Itoa(common.UserStatusEnabled), hash["Status"])

	// 仅 DEL 失败（SET fence 成功）：同样 fail closed；fence 已升起，读取走 DB。
	srv.clearFailCommands()
	require.NoError(t, DB.Create(&User{
		Id:       6103,
		Username: "fence-fail-user-6103",
		AffCode:  "aff6103",
		Status:   common.UserStatusEnabled,
		Quota:    100,
	}).Error)
	seedCompleteUserHash(t, 6103, 100)
	user3 := loadUserForTest(t, 6103)
	srv.setFailCommand("DEL", getUserCacheKey(6103), "injected del failure")
	user3.Status = common.UserStatusDisabled
	err = user3.Update(false)
	require.Error(t, err)
	assert.Equal(t, common.UserStatusEnabled, loadUserForTest(t, 6103).Status)
	require.True(t, userCacheFenceExists(t, 6103), "fence must be up even when DEL failed")
	uc, err := GetUserCacheForAuth(6103)
	require.NoError(t, err)
	assert.Equal(t, common.UserStatusEnabled, uc.Status, "fenced read serves DB value")

	// 故障恢复后 fence 过期：mutation 可重试成功。
	srv.clearFailCommands()
	srv.FastForward(time.Duration(userCacheFenceSeconds+1) * time.Second)
	user3.Status = common.UserStatusDisabled
	require.NoError(t, user3.Update(false))
	assert.Equal(t, common.UserStatusDisabled, loadUserForTest(t, 6103).Status)
}

// TestUserDeleteInvalidatesCachesBeforeDBDelete soft delete 前完成 token/user
// cache 的 fence+失效；失效失败 fail closed，DB 不被删除。
func TestUserDeleteInvalidatesCachesBeforeDBDelete(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 6104, 100)
	seedCompleteUserHash(t, 6104, 100)
	token := insertReserveTestToken(t, "user-delete-token-1", 100, false)
	require.NoError(t, DB.Model(&Token{}).Where("id = ?", token.Id).Update("user_id", 6104).Error)
	seedReserveTokenCache(t, token)

	user := loadUserForTest(t, 6104)
	_, delErr := user.Delete()
	require.NoError(t, delErr)

	assert.False(t, userCacheKeyExists(t, 6104), "user cache must be deleted")
	assert.False(t, srv.keyExists(t, getTokenCacheKey(token.Key)), "token cache must be deleted")
	require.True(t, userCacheFenceExists(t, 6104))
	require.True(t, tokenCacheFenceExists(t, token.Key))
	require.True(t, softDeletedAtValid(t, 6104), "DB soft delete must succeed")

	// 软删后认证读取必须拒绝：GetUserCacheForAuth 返回 not found。
	_, err := GetUserCacheForAuth(6104)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

// TestUserDeleteFailsClosedWhenCacheInvalidationFails 失效失败时 soft delete 被拒绝。
func TestUserDeleteFailsClosedWhenCacheInvalidationFails(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 6105, 100)
	seedCompleteUserHash(t, 6105, 100)
	srv.setFailCommand("DEL", getUserCacheKey(6105), "injected del failure")

	user := loadUserForTest(t, 6105)
	_, err := user.Delete()
	require.Error(t, err, "cache 失效失败必须 fail closed")
	require.False(t, softDeletedAtValid(t, 6105), "DB 不得被删除")
	require.True(t, userCacheFenceExists(t, 6105), "fence 已升起：读取走 DB")
}

// TestUserHardDeleteFailsClosedWhenCacheInvalidationFails hard delete 前完成
// token/user cache 的 fence+失效；失效失败时整个删除事务不执行，认证数据保留。
func TestUserHardDeleteFailsClosedWhenCacheInvalidationFails(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 6106, 100)
	require.NoError(t, DB.Create(&Token{UserId: 6106, Key: "hard-delete-fc-token"}).Error)
	require.NoError(t, DB.Create(&TwoFA{UserId: 6106, Secret: "secret", IsEnabled: true}).Error)

	srv.setFailCommand("SET", getUserCacheFenceKey(6106), "injected set failure")
	srv.setFailCommand("DEL", getUserCacheKey(6106), "injected del failure")

	_, err := HardDeleteUserById(6106)
	require.Error(t, err, "失效失败必须 fail closed，禁止"+"删除后只记日志")
	var count int64
	require.NoError(t, DB.Unscoped().Model(&User{}).Where("id = ?", 6106).Count(&count).Error)
	assert.Equal(t, int64(1), count, "user 必须保留")
	require.NoError(t, DB.Unscoped().Model(&Token{}).Where("user_id = ?", 6106).Count(&count).Error)
	assert.Equal(t, int64(1), count, "token 必须保留")
	require.NoError(t, DB.Unscoped().Model(&TwoFA{}).Where("user_id = ?", 6106).Count(&count).Error)
	assert.Equal(t, int64(1), count, "2FA 必须保留")
}

// TestUserHardDeleteInvalidatesCachesBeforeDBDelete hard delete 成功路径：
// token/user 缓存全部失效 + fence 升起，DB 认证数据全部清除。
func TestUserHardDeleteInvalidatesCachesBeforeDBDelete(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 6107, 100)
	seedCompleteUserHash(t, 6107, 100)
	token := insertReserveTestToken(t, "hard-delete-token-1", 100, false)
	require.NoError(t, DB.Model(&Token{}).Where("id = ?", token.Id).Update("user_id", 6107).Error)
	seedReserveTokenCache(t, token)

	_, hardDelErr := HardDeleteUserById(6107)
	require.NoError(t, hardDelErr)

	assert.False(t, userCacheKeyExists(t, 6107))
	assert.False(t, srv.keyExists(t, getTokenCacheKey(token.Key)))
	require.True(t, userCacheFenceExists(t, 6107))
	require.True(t, tokenCacheFenceExists(t, token.Key))
	var count int64
	require.NoError(t, DB.Unscoped().Model(&User{}).Where("id = ?", 6107).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, DB.Unscoped().Model(&Token{}).Where("user_id = ?", 6107).Count(&count).Error)
	assert.Zero(t, count)
}

// TestGetUserCacheHydrationBlockedWhileFenced 并发水合交错：持有 pre-mutation
// 快照的 hydrator 不得在 mutation 后重新发布；fence 过期后只发布新状态。
func TestGetUserCacheHydrationBlockedWhileFenced(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 6108, 100)
	seedCompleteUserHash(t, 6108, 100)

	// hydrator 在 mutation 前读取 DB snapshot（enabled）。
	stale := *loadUserForTest(t, 6108)
	require.Equal(t, common.UserStatusEnabled, stale.Status)

	// mutation：fence+DEL + DB 更新为 disabled。
	disabling := stale
	disabling.Status = common.UserStatusDisabled
	require.NoError(t, disabling.Update(false))

	// hydrator 尝试发布旧 snapshot：必须被 fence 拦截，缓存保持为空。
	code, err := cacheInitUserBase(stale)
	require.NoError(t, err)
	assert.Zero(t, code, "pre-mutation snapshot must not be published while fenced")
	_, err = cacheGetUserBase(6108)
	require.Error(t, err, "cache must stay empty while fenced")

	// 认证读取以 DB 为准（disabled）。
	uc, err := GetUserCacheForAuth(6108)
	require.NoError(t, err)
	assert.Equal(t, common.UserStatusDisabled, uc.Status)

	// fence 过期后：只允许新状态（disabled）水合。
	srv.FastForward(time.Duration(userCacheFenceSeconds+1) * time.Second)
	code, err = cacheInitUserBase(disabling)
	require.NoError(t, err)
	assert.Equal(t, 1, code)
	cached, err := GetUserCache(6108)
	require.NoError(t, err)
	assert.Equal(t, common.UserStatusDisabled, cached.Status)
}

// TestGetUserCacheForAuthRejectsStaleEnabledCacheWhenDBDisablesUser
// DB 已 disable、缓存仍 enabled（stale）→ 认证读取必须拒绝：以 DB 为准返回
// disabled，并自愈失效缓存。
func TestGetUserCacheForAuthRejectsStaleEnabledCacheWhenDBDisablesUser(t *testing.T) {
	truncateTables(t)
	srv := setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 6109, 100)
	seedCompleteUserHash(t, 6109, 100)
	require.True(t, userCacheKeyExists(t, 6109))

	// 模拟 stale 来源：绕过 mutation 直接改 DB（外部写入/遗漏路径）。
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 6109).
		Update("status", common.UserStatusDisabled).Error)

	uc, err := GetUserCacheForAuth(6109)
	require.NoError(t, err)
	assert.Equal(t, common.UserStatusDisabled, uc.Status, "认证读取必须反映 DB 状态")
	assert.False(t, srv.keyExists(t, getUserCacheKey(6109)), "stale cache must be invalidated (self-heal)")
	require.True(t, userCacheFenceExists(t, 6109))
}

// TestGetUserCacheForAuthRejectsDeletedUser DB 已软删用户、缓存仍 enabled →
// 认证读取必须返回错误（拒绝）。
func TestGetUserCacheForAuthRejectsDeletedUser(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)

	insertUserForPaymentGuardTest(t, 6110, 100)
	seedCompleteUserHash(t, 6110, 100)

	// 绕过 mutation 直接软删 DB 行，模拟 stale cache 残留。
	require.NoError(t, DB.Delete(&User{Id: 6110}).Error)

	_, err := GetUserCacheForAuth(6110)
	require.Error(t, err, "已删除用户的 stale cache 不得通过认证")
	require.True(t, errors.Is(err, gorm.ErrRecordNotFound))
}

// TestValidateUserTokenRejectsStaleEnabledHashWhenDBDisablesToken
// DB 已禁用 token、缓存仍 enabled → 认证必须拒绝，并自愈失效 stale hash。
func TestValidateUserTokenRejectsStaleEnabledHashWhenDBDisablesToken(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)

	token := insertReserveTestToken(t, "stale-status-token", 100, false)
	seedReserveTokenCache(t, token)

	// 绕过 mutation 直接改 DB（模拟 stale cache 残留）。
	require.NoError(t, DB.Model(&Token{}).Where("id = ?", token.Id).
		Update("status", common.TokenStatusDisabled).Error)

	_, err := ValidateUserToken(token.Key)
	require.ErrorIs(t, err, ErrTokenInvalid, "已禁用 token 的 stale hash 必须拒绝认证")
	_, cacheErr := cacheGetTokenByKey(token.Key)
	require.Error(t, cacheErr, "stale hash 必须被自愈失效")
}

// TestValidateUserTokenRejectsStaleHashWhenDBDeletesToken DB 已删除 token、
// 缓存仍有效 → 认证必须拒绝（DB 权威，不依赖缓存）。
func TestValidateUserTokenRejectsStaleHashWhenDBDeletesToken(t *testing.T) {
	truncateTables(t)
	setupMiniRedisEnv(t)

	token := insertReserveTestToken(t, "stale-deleted-token", 100, false)
	seedReserveTokenCache(t, token)
	_, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err, "cache must be warm before simulating stale state")

	// 绕过 mutation 直接删除 DB 行，模拟 stale hash 残留。
	require.NoError(t, DB.Delete(&Token{Id: token.Id}).Error)

	_, err = ValidateUserToken(token.Key)
	require.ErrorIs(t, err, ErrTokenInvalid, "已删除 token 的 stale hash 必须拒绝认证")
}

// TestUserMutationRedisDisabledKeepsOriginalBehavior Redis 关闭时 mutation 与
// 认证读取保持既有行为：不因 Redis 关闭返回错误。
func TestUserMutationRedisDisabledKeepsOriginalBehavior(t *testing.T) {
	truncateTables(t)
	oldRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = oldRedisEnabled })

	insertUserForPaymentGuardTest(t, 6111, 100)

	user := loadUserForTest(t, 6111)
	user.Status = common.UserStatusDisabled
	require.NoError(t, user.Update(false), "Redis 关闭时 Update 必须成功")
	assert.Equal(t, common.UserStatusDisabled, loadUserForTest(t, 6111).Status)

	uc, err := GetUserCacheForAuth(6111)
	require.NoError(t, err)
	assert.Equal(t, common.UserStatusDisabled, uc.Status)

	// Redis 关闭时 soft delete 同样成功（fence/失效均为 no-op）。
	user = loadUserForTest(t, 6111)
	_, delErr := user.Delete()
	require.NoError(t, delErr)
	require.True(t, softDeletedAtValid(t, 6111))
}

// insertReserveTestToken / seedReserveTokenCache 自 backup model/token_reserve_test.go
// 提取（fence 测试需要；token 域测试文件未整体恢复，helpers 随本文件维护）。
// LOCAL-ADAPT: 签名与 backup 一致。
func insertReserveTestToken(t *testing.T, key string, remain int, unlimited bool) Token {
	t.Helper()
	token := Token{
		UserId:         1,
		Key:            key,
		Name:           "reserve-test",
		Status:         common.TokenStatusEnabled,
		ExpiredTime:    -1,
		RemainQuota:    remain,
		UnlimitedQuota: unlimited,
	}
	require.NoError(t, token.Insert())
	return token
}

func seedReserveTokenCache(t *testing.T, token Token) {
	t.Helper()
	require.NoError(t, cacheSetTokenForTest(token))
}
