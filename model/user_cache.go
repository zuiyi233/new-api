package model

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	dkdto "github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gin-gonic/gin"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/go-redis/redis/v8"
)

// 用户缓存契约（quota 写路径收口版）：
//
//  1. 缓存不是 durable accounting truth。key 缺失、hash 残缺、Id 不匹配、
//     mutation fence 存在、Redis=nil/不可用 → 一律不得创建残缺 hash、不得裸
//     HINCRBY/HSET，走失效/重建路径。
//  2. 唯一发布入口：cacheInitUserBase（DB 快照水合，fence 检查 + 残缺/不匹配
//     hash 清理）；唯一增量入口：cacheApplyUserQuotaDeltaCAS（quota_reserve.go，
//     CAS 基准 = DB pre-snapshot，应用后缓存 == DB post）。二者都是"先核对、
//     后写入"，任何不一致都不得盲目增量。
//  3. quota 写路径（充值/退款/订阅赠额/订单申领/签到/抽奖等）commit 后一律
//     invalidateUserCacheBestEffort(userId)（fence+DEL：fence 阻断"commit 前读到的
//     旧快照"晚到发布）；缓存冷掉后由下一次读取从 DB 完整水合。裸/无 CAS
//     基准的 cache delta 入口（cacheIncrUserQuota、
//     cacheDecrUserQuota、syncCreditUserQuotaCache、creditUserQuotaCacheGuarded、
//     updateUserQuotaCache、asyncIncrUserQuotaCache）已全部删除。
//  4. 读后写回（defer updateUserQuotaCache）已废弃：无 CAS 基准的 HSET 会把
//     过期值发布进活跃 hash，删尽。
//
// UserBase struct remains the same as it represents the cached data structure.
// LOCAL-ADAPT: upstream 2035a82ae — AuthVersion/CacheSchema 字段并入本地 UserBase
// （上游 auth-version fence 语义）；ConcurrencyOverride 为本地 schema 保留字段。
type UserBase struct {
	Id                  int    `json:"id"`
	Group               string `json:"group"`
	Role                int    `json:"role"`
	Email               string `json:"email"`
	Quota               int    `json:"quota"`
	Status              int    `json:"status"`
	Username            string `json:"username"`
	Setting             string `json:"setting"`
	ConcurrencyOverride *int   `json:"concurrency_override,omitempty"`
	AuthVersion         int64  `json:"-"`
	CacheSchema         int    `json:"-"`
	CacheExpiresAt      int64  `json:"-"`
	CacheMAC            string `json:"-"`
}

// cacheMAC signs the metadata the cache is allowed to vouch for. Quota is
// maintained by the atomic quota-delta paths and is therefore excluded.
func (user UserBase) cacheMAC() (string, error) {
	user.Quota = 0
	return authCacheMAC(getUserCacheKey(user.Id), struct {
		User           UserBase
		AuthVersion    int64
		CacheSchema    int
		CacheExpiresAt int64
	}{user, user.AuthVersion, user.CacheSchema, user.CacheExpiresAt})
}

// userCacheSchemaVersion identifies the current user cache hash schema.
// LOCAL-ADAPT: upstream 2035a82ae — 上游 schema 版本号（hash 内 CacheSchema 字段）。
const userCacheSchemaVersion = 2

func (user *UserBase) WriteContext(c *gin.Context) {
	common.SetContextKey(c, constant.ContextKeyUserGroup, user.Group)
	common.SetContextKey(c, constant.ContextKeyUserQuota, user.Quota)
	common.SetContextKey(c, constant.ContextKeyUserStatus, user.Status)
	common.SetContextKey(c, constant.ContextKeyUserEmail, user.Email)
	common.SetContextKey(c, constant.ContextKeyUserName, user.Username)
	common.SetContextKey(c, constant.ContextKeyUserSetting, user.GetSetting())
	// LOCAL-ADAPT: 上游 constant/context_key.go 无 ContextKeyUserRole/
	// ContextKeyUserConcurrencyOverride（本地独有键未随合并保留），此处不再写入；
	// 读取方在 merged 代码树中不存在。
}

func (user *UserBase) GetSetting() dkdto.UserSetting {
	setting := dkdto.UserSetting{}
	if user.Setting != "" {
		err := common.Unmarshal([]byte(user.Setting), &setting)
		if err != nil {
			common.SysLog("failed to unmarshal setting: " + err.Error())
		}
	}
	return setting
}

// getUserCacheKey returns the key for user cache
// errUserCacheIntegrity marks a cached user hash whose signature does not
// verify. Callers repair the cache synchronously instead of trusting it.
var errUserCacheIntegrity = errors.New("user cache integrity check failed")

func getUserCacheKey(userId int) string {
	return fmt.Sprintf("user:%d", userId)
}

// getUserCacheFenceKey returns the mutation fence key for the user cache.
func getUserCacheFenceKey(userId int) string {
	return fmt.Sprintf("user:fence:%d", userId)
}

// userCacheFenceSeconds must be longer than one user mutation's database write
// plus any in-flight "DB read -> cache init" hydration window, mirroring
// tokenCacheFenceSeconds. While the fence is up, readers serve the DB value
// and must not publish any snapshot; the fence naturally expires and is never
// explicitly removed.
const userCacheFenceSeconds = 10

func userCacheTTLSeconds() int {
	ttl := common.RedisKeyCacheSeconds()
	if ttl <= 0 {
		return 60
	}
	return ttl
}

// fenceAndDeleteUserCachePipe 原子执行 SET fence(10s TTL) + DEL cache。
// 被 pre-commit fail-closed（invalidateUserCacheForMutation）与 post-commit
// best-effort（invalidateUserCacheBestEffort）两条失效路径共用：fence 在 DEL 之后
// 继续存在，阻断"commit 前读到 DB 旧值"的异步水合把旧快照重新发布进缓存。
func fenceAndDeleteUserCachePipe(userId int) error {
	ctx := context.Background()
	pipe := common.RDB.TxPipeline()
	pipe.Set(ctx, getUserCacheFenceKey(userId), 1, time.Duration(userCacheFenceSeconds)*time.Second)
	pipe.Del(ctx, getUserCacheKey(userId))
	_, err := pipe.Exec(ctx)
	return err
}

// invalidateUserCacheForMutation fences and deletes the user cache BEFORE a
// user mutation (status/role change, profile update, soft/hard delete, binding
// change) writes to the database. It mirrors invalidateTokenCacheForMutation:
//   - Redis disabled (RedisEnabled == false): no-op nil, preserving the
//     no-Redis deployment behavior;
//   - invalid user id fails explicitly;
//   - the fence+DEL pipe is retried once for transient failures; a final
//     failure returns a clear error and the caller MUST fail closed (reject the
//     DB mutation) — a stale enabled/role hash would otherwise keep letting a
//     disabled/demoted user authenticate.
func invalidateUserCacheForMutation(userId int) error {
	if !common.RedisEnabled || common.RDB == nil {
		return nil
	}
	if userId <= 0 {
		return errors.New("user id is invalid, cannot fence/invalidate user cache")
	}
	if common.RDB == nil {
		return fmt.Errorf("redis client is not initialized (RDB is nil)")
	}
	if err := fenceAndDeleteUserCachePipe(userId); err != nil {
		if retryErr := fenceAndDeleteUserCachePipe(userId); retryErr != nil {
			return fmt.Errorf("failed to fence/invalidate user cache for user %d after retry: %w", userId, retryErr)
		}
	}
	return nil
}

// userCacheFields returns the user cache hash fields. The schema mirrors what
// redisHashEncode(UserBase) produces (Go field names; nil ConcurrencyOverride
// becomes an empty-string placeholder) so hashes written by either writer stay
// interchangeable for userCacheHashComplete. AuthVersion/CacheSchema are
// carried so the hash satisfies the upstream auth-version floor reader.
func userCacheFields(user UserBase) map[string]interface{} {
	concurrencyOverride := ""
	if user.ConcurrencyOverride != nil {
		concurrencyOverride = strconv.Itoa(*user.ConcurrencyOverride)
	}
	return map[string]interface{}{
		"Id":                  user.Id,
		"Group":               user.Group,
		"Role":                user.Role,
		"Email":               user.Email,
		"Quota":               user.Quota,
		"Status":              user.Status,
		"Username":            user.Username,
		"Setting":             user.Setting,
		"ConcurrencyOverride": concurrencyOverride,
		"AuthVersion":         user.AuthVersion,
		"CacheSchema":         userCacheSchemaVersion,
		"CacheExpiresAt":      user.CacheExpiresAt,
		"CacheMAC":            user.CacheMAC,
	}
}

// cacheInitUserBase is the guarded hydration path for the user cache: it only
// publishes a DB snapshot when the cache is cold and no mutation fence is up.
// An existing complete hash only gets its TTL refreshed (it may already carry
// live quota mutations that the snapshot must not overwrite); an incomplete or
// id-mismatched hash is deleted without publishing.
// Return codes mirror cacheInitToken: 0=fence blocked (or corrupt hash
// cleared), 1=published, 2=hot TTL refresh only. WATCH conflicts retry once.
func cacheInitUserBase(user User) (int, error) {
	if !common.RedisEnabled || common.RDB == nil {
		return 0, nil
	}
	cacheKey := getUserCacheKey(user.Id)
	fenceKey := getUserCacheFenceKey(user.Id)
	ctx := context.Background()
	ttl := time.Duration(userCacheTTLSeconds()) * time.Second
	snapshot := *user.ToBaseUser()
	snapshot.CacheExpiresAt = time.Now().Add(ttl).UnixMilli()
	mac, err := snapshot.cacheMAC()
	if err != nil {
		return 0, err
	}
	snapshot.CacheMAC = mac
	var result int
	attempt := func(tx *redis.Tx) error {
		fenceExists, err := tx.Exists(ctx, fenceKey).Result()
		if err != nil {
			return err
		}
		if fenceExists == 1 {
			result = 0
			return nil
		}
		exists, err := tx.Exists(ctx, cacheKey).Result()
		if err != nil {
			return err
		}
		if exists == 1 {
			hash, err := tx.HGetAll(ctx, cacheKey).Result()
			if err != nil {
				return err
			}
			if !userCacheHashComplete(hash) || hash["Id"] != strconv.Itoa(user.Id) {
				_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
					pipe.Del(ctx, cacheKey)
					return nil
				})
				result = 0
				return err
			}
			if !userCacheHashSigned(hash, user.Id) {
				fields := userCacheFields(snapshot)
				if quota, ok := hash["Quota"]; ok && cacheCounterValue(quota) {
					fields["Quota"] = quota
				}
				_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
					pipe.HSet(ctx, cacheKey, fields)
					pipe.Expire(ctx, cacheKey, ttl)
					return nil
				})
				result = 2
				return err
			}
			_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
				pipe.Expire(ctx, cacheKey, ttl)
				return nil
			})
			if err != nil {
				return err
			}
			result = 2
			return nil
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.HSet(ctx, cacheKey, userCacheFields(snapshot))
			pipe.Expire(ctx, cacheKey, ttl)
			return nil
		})
		if err != nil {
			return err
		}
		result = 1
		return nil
	}
	err = common.RDB.Watch(ctx, func(tx *redis.Tx) error {
		return attempt(tx)
	}, cacheKey, fenceKey)
	if err == redis.TxFailedErr {
		err = common.RDB.Watch(ctx, func(tx *redis.Tx) error {
			return attempt(tx)
		}, cacheKey, fenceKey)
	}
	if err != nil {
		return 0, err
	}
	return result, nil
}

// getUserCacheFromDB is the cache-miss path: read the user from the DB and
// asynchronously publish the snapshot through the guarded cacheInitUserBase
// (a mutation fence blocks the publish, so a pre-mutation snapshot can never
// be re-published after the DB changed).
func getUserCacheFromDB(userId int) (*UserBase, error) {
	user, err := GetUserById(userId, false)
	if err != nil {
		return nil, err
	}
	if common.RedisEnabled {
		gopool.Go(func() {
			if _, cacheErr := cacheInitUserBase(*user); cacheErr != nil {
				common.SysLog("failed to init user cache: " + cacheErr.Error())
			}
		})
	}
	return user.ToBaseUser(), nil
}

// GetUserCache gets complete user cache from hash
func GetUserCache(userId int) (*UserBase, error) {
	if common.RedisEnabled {
		userCache, err := cacheGetUserBase(userId)
		if err == nil {
			return userCache, nil
		}
		// A signed hash that no longer verifies is repaired synchronously so the
		// next read is served from Redis instead of falling back to the database.
		if errors.Is(err, errUserCacheIntegrity) {
			return repairUserCacheFromDB(userId)
		}
	}
	return getUserCacheFromDB(userId)
}

// repairUserCacheFromDB republishes the database snapshot after an integrity
// failure and returns the authoritative row.
func repairUserCacheFromDB(userId int) (*UserBase, error) {
	user, err := GetUserById(userId, false)
	if err != nil {
		return nil, err
	}
	if _, cacheErr := cacheInitUserBase(*user); cacheErr != nil {
		common.SysLog("failed to repair user cache: " + cacheErr.Error())
	}
	return user.ToBaseUser(), nil
}

// GetUserCacheForAuth is the authentication-path reader. A cache hit is not
// trusted blindly: the DB is queried for the authentication-sensitive fields
// (status/role/group) and any mismatch is resolved in favor of the DB, with
// the stale cache invalidated (self-heal). A deleted user or a DB failure
// returns an error so the auth middleware rejects the request. Group is part
// of this check because TokenAuth's token-group allowlist decision is derived
// from the user's group: a stale cached group (e.g. after an undetected
// downgrade) must never authorize access to a group the DB no longer grants.
// With Redis disabled it degrades to the plain DB read, preserving existing
// behavior.
func GetUserCacheForAuth(userId int) (*UserBase, error) {
	if !common.RedisEnabled {
		return getUserCacheFromDB(userId)
	}
	cached, cacheErr := cacheGetUserBase(userId)
	if cacheErr != nil {
		return getUserCacheFromDB(userId)
	}
	var authRow struct {
		Id     int
		Status int
		Role   int
		Group  string
	}
	if err := DB.Model(&User{}).Select("id", "status", "role", commonGroupCol).Where("id = ?", userId).First(&authRow).Error; err != nil {
		// User was deleted or the DB is unavailable: fail closed, never
		// authenticate against the cached state.
		return nil, err
	}
	if authRow.Status != cached.Status || authRow.Role != cached.Role || authRow.Group != cached.Group {
		// Stale cache: the DB has already changed (e.g. the user was disabled,
		// demoted or downgraded to another group). Self-heal by
		// fencing+deleting the cache; the failure to do so is logged only
		// because this request is already resolved from the DB (correctness
		// does not depend on the invalidation succeeding).
		if invErr := invalidateUserCacheForMutation(userId); invErr != nil {
			common.SysLog(fmt.Sprintf("failed to invalidate stale user cache %d: %v", userId, invErr))
		}
		corrected := *cached
		corrected.Status = authRow.Status
		corrected.Role = authRow.Role
		corrected.Group = authRow.Group
		return &corrected, nil
	}
	return cached, nil
}

// LOCAL-ADAPT: 上游授信事务后的缓存同步入口,委托本地失效语义(cacheIncrUserQuota 同注释)。
func syncCreditUserQuotaCache(userId int, quota int, operation string) {
	if quota <= 0 {
		return
	}
	if err := cacheIncrUserQuota(userId, int64(quota)); err != nil {
		common.SysLog(fmt.Sprintf("failed to sync %s credit to user quota cache: %s", operation, err.Error()))
	}
}

// LOCAL-ONLY: 尽力失效用户额度缓存(调用方多为事务提交后;失败仅记日志,函数名即语义)。
func InvalidateUserQuotaCacheBestEffort(userId int) {
	if err := invalidateUserCacheForMutation(userId); err != nil {
		common.SysLog(fmt.Sprintf("invalidate user quota cache best effort failed (userId=%d): %s", userId, err.Error()))
	}
}

// LOCAL-ADAPT: 上游 rc41 的增量缓存接口(cacheIncr/DecrUserQuota)以本地"守卫失效"语义实现:
// 本地 user cache 采用 fence 失效回填(读时从 DB 水合),不维护哈希增量,保守且正确。
func cacheIncrUserQuota(userId int, delta int64) error {
	// LOCAL-ADAPT: 同时守卫 RDB==nil(RedisEnabled 与客户端初始化可能错位,
	// 支付回调路径要求配置错位不 panic——见 TestRechargeEpayRedisNilRDBNeverPanics)
	if !common.RedisEnabled || common.RDB == nil {
		return nil
	}
	return invalidateUserCacheForMutation(userId)
}

func cacheDecrUserQuota(userId int, delta int64) error {
	return cacheIncrUserQuota(userId, -delta)
}

// ---------------------------------------------------------------------------
// LOCAL-ADAPT: 上游 rc41 user_cache.go 的对外/内部接口以本地 fence 语义或上游
// auth-version publish 语义实现（兼容 model/user_auth_cache.go 与上游 user.go
// 调用点）。
// ---------------------------------------------------------------------------

// invalidateUserCache clears the user cache. 本地语义为 fence+DEL（比上游裸 DEL
// 更强）：fence 阻断"commit 前读到 DB 旧值"的异步水合把旧快照重新发布进缓存。
func invalidateUserCache(userId int) error {
	return invalidateUserCacheForMutation(userId)
}

// updateUserCache 在上游语义下用于"认证敏感事务提交后把 DB 快照按当前
// auth-version 发布进缓存"。LOCAL-ADAPT: 恢复上游 writeUserCache 契约——
// publishCommittedUserAuthVersion 发布 committed floor、消费 pending fence、
// 拒绝低版本迟到写入,这是 auth fence 安全语义的组成部分,不能只用 fence+DEL
// 替代(否则 committed floor 永不更新,迟到的旧版本快照可重新入缓存)。
// includeQuota=false 保留上游"quota 由原子增量路径维护、不被用户快照覆盖"的语义。
func updateUserCache(user User) error {
	if !common.RedisEnabled || common.RDB == nil {
		return nil
	}
	return writeUserCache(user.ToBaseUser(), false)
}

// updateUserSettingCache 上游语义为单字段 HSET 写回；本地已删除无 CAS 基准的
// 单字段写回（读后写回会重发布过期值），改为 fence+DEL，由下次读取水合。
func updateUserSettingCache(userId int, setting string) error {
	return invalidateUserCacheForMutation(userId)
}

// populateUserCache 以本地完整 schema（含 ConcurrencyOverride/AuthVersion/
// CacheSchema）发布 DB 快照，并记录 committed auth-version floor，使上游
// auth-version 读取端能拒绝迟到填充。仅在缓存冷且无 mutation fence 时发布
// （cacheInitUserBase 的 guarded 语义）；floor 通过 publishCommittedUserAuthVersion
// 的 Lua 原子更新。
func populateUserCache(user User) error {
	if !common.RedisEnabled || common.RDB == nil {
		return nil
	}
	if user.AuthVersion <= 0 {
		return fmt.Errorf("invalid user auth version")
	}
	if _, err := cacheInitUserBase(user); err != nil {
		return err
	}
	return publishCommittedUserAuthVersion(user.Id, user.AuthVersion)
}

// RefreshUserGroupCache writes the database-authoritative group into an
// existing user hash without changing the user's authentication version.
// LOCAL-ADAPT: upstream 2035a82ae verbatim — 供订阅升级/降级与 1B 测试使用。
func RefreshUserGroupCache(userId int) error {
	return PublishUserAuthCache(userId)
}

func cacheGetUserBase(userId int) (*UserBase, error) {
	// LOCAL-ADAPT: RDB==nil(RedisEnabled 与客户端初始化错位)时按缓存 miss 处理,
	// 调用方回源 DB——支付回调等关键路径不允许缓存层配置错位引发 panic。
	if !common.RedisEnabled || common.RDB == nil {
		return nil, fmt.Errorf("redis is not enabled")
	}
	key := getUserCacheKey(userId)
	hash, err := common.RedisHGetAll(key)
	if err != nil {
		return nil, err
	}
	// LOCAL-ADAPT: 上游 auth-version floor 检查（user_auth_cache.go 语义）。pending/
	// committed 版本高于 hash 内 AuthVersion 时一律视为 pending——认证敏感变更期间
	// 缓存不得被信任；floor 读取失败显式返回错误（fail explicit）。
	if floor, floorErr := getUserAuthVersionFloor(userId); floorErr != nil {
		return nil, floorErr
	} else if floor > 0 {
		authVersion, parseErr := strconv.ParseInt(hash["AuthVersion"], 10, 64)
		if parseErr != nil || authVersion < floor {
			return nil, ErrUserAuthCachePending
		}
	}
	if !userCacheHashComplete(hash) || hash["Id"] != strconv.Itoa(userId) {
		// 残缺/Id 不匹配的 hash 不能作为完整用户缓存：失效后由 GetUserCache 从 DB 完整水合。
		_ = common.RedisDelKey(key)
		return nil, fmt.Errorf("user cache %s is incomplete or id mismatched", key)
	}
	var userCache UserBase
	if err := common.RedisHashDecode(hash, &userCache); err != nil {
		return nil, err
	}
	if !userCacheHashSigned(hash, userId) {
		return nil, fmt.Errorf("%w: %s", errUserCacheIntegrity, key)
	}
	return &userCache, nil
}

// userCacheRequiredFields 是本地 user cache hash 的完整 schema（与 UserBase 字段一一对应；
// redisHashEncode 按结构体 Go 字段名写入所有字段，含 nil 指针的空字符串占位）。
// 只有全部字段齐备且 Id 与请求 userId 一致的 hash 才被视为完整用户缓存。
var userCacheRequiredFields = []string{"Id", "Group", "Role", "Email", "Quota", "Status", "Username", "Setting", "ConcurrencyOverride"}

// userCacheHashSigned reports whether an existing hash carries a signature that
// verifies against its own metadata and has not expired.
func userCacheHashSigned(hash map[string]string, userId int) bool {
	var cached UserBase
	if err := common.RedisHashDecode(hash, &cached); err != nil {
		return false
	}
	if cached.Id != userId {
		return false
	}
	expected, err := cached.cacheMAC()
	if err != nil {
		return false
	}
	return validAuthCacheMAC(expected, cached.CacheMAC, cached.CacheExpiresAt)
}

// userCacheHashComplete 校验 hash 是否包含本地定义的完整 cache schema。
func userCacheHashComplete(hash map[string]string) bool {
	for _, field := range userCacheRequiredFields {
		if _, ok := hash[field]; !ok {
			return false
		}
	}
	return true
}

// Helper functions to get individual fields if needed
func getUserGroupCache(userId int) (string, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return "", err
	}
	return cache.Group, nil
}

func getUserQuotaCache(userId int) (int, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return 0, err
	}
	return cache.Quota, nil
}

func getUserStatusCache(userId int) (int, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return 0, err
	}
	return cache.Status, nil
}

func getUserNameCache(userId int) (string, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return "", err
	}
	return cache.Username, nil
}

func getUserSettingCache(userId int) (dkdto.UserSetting, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return dkdto.UserSetting{}, err
	}
	return cache.GetSetting(), nil
}

// New functions for individual field updates.
//
// Audit note: there is deliberately NO single-field writer here — the
// Username/Setting write-backs (updateUserNameCache/updateUserSettingCache)
// were removed together with the Quota/Group writers: a blind HSET could
// re-publish a stale value into a live hash after a mutation had
// fenced+deleted it (read-path write-behind race, no CAS baseline). Quota
// changes commit to the DB first and then invalidateUserCacheBestEffort fences+
// deletes the cache; hydration happens from the DB on the next read through the
// guarded cacheInitUserBase. Group mutations fence+delete BEFORE the database
// write (fail closed) and the authentication reader (GetUserCacheForAuth)
// additionally re-checks group against the DB on every cache hit.

// GetUserLanguage returns the user's language preference from cache
// Uses the existing GetUserCache mechanism for efficiency
func GetUserLanguage(userId int) string {
	userCache, err := GetUserCache(userId)
	if err != nil {
		return ""
	}
	return userCache.GetSetting().Language
}
