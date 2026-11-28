package model

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"
)

func getTokenCacheKey(key string) string {
	return fmt.Sprintf("token:%s", common.GenerateHMAC(key))
}

// cacheMAC signs the token metadata the cache is allowed to vouch for. Quota
// counters and the access timestamp are maintained by atomic Redis paths and
// are therefore excluded from the signature.
func (token Token) cacheMAC() (string, error) {
	key := getTokenCacheKey(token.Key)
	token.Key = ""
	token.RemainQuota = 0
	token.UsedQuota = 0
	token.AccessedTime = 0
	if token.AllowIps != nil && *token.AllowIps == "" {
		token.AllowIps = nil
	}
	return authCacheMAC(key, struct {
		Token          Token
		AutoGroups     string
		CacheExpiresAt int64
	}{token, token.AutoGroups, token.CacheExpiresAt})
}

// The fence uses the cache key as its hash tag so cacheInitToken's script
// reads both keys from one slot on sharded Redis.
func getTokenCacheFenceKey(key string) string {
	return fmt.Sprintf("token:fence:{%s}", getTokenCacheKey(key))
}

func tokenCacheTTLSeconds() int {
	ttl := common.RedisKeyCacheSeconds()
	if ttl <= 0 {
		return 60
	}
	return ttl
}

// tokenCacheFenceSeconds 必须长于一次 token mutation 的数据库写入时间，加上任何在途
// 读取者 "DB 读取 → cache 初始化" 的空窗，以及异步 quota delta 的派发延迟。fence 提交
// 后不主动删除，自然过期——持有 pre-mutation 快照的读取者不能在 mutation 清空缓存后
// 立刻把它重新发布。fence 存在期间读取者直接读 DB 且不缓存。
//
// 注意：10 秒的取值是保守估计（必须同时盖住异步 delta 的 gopool 派发延迟与在途水合
// 空窗）。本项目没有真实 Redis 多实例/负载环境证据，该值标记为 UNVERIFIED——任何
// 依赖真实墙钟的时长假设都未经实测验证；代码契约与测试不得依赖真实时间（测试使用
// miniRedis 虚拟时钟 FastForward 推进）。
const tokenCacheFenceSeconds = 10

// invalidateTokenCacheForMutation 在 token mutation（元数据或额度）写数据库之前调用：
// 升起 fence 并删除缓存 hash，使任何读取者都不能基于（或重新发布）pre-mutation 状态。
// 空 key 必须显式失败：调用方应先通过 resolveTokenKeyByID / invalidateTokenCacheByID
// 解析真实 key，禁止空 key 静默绕过 fence（否则并发水合可能把 pre-mutation 快照发布
// 进缓存，造成 DB 已提交的扣减被覆盖或 delta 被重复应用）。
//
// fail-closed 契约：执行失败时先重试一次完整 pipe（覆盖瞬时网络故障），仍失败则
// 返回明确错误。调用方（元数据/状态/删除/额度 mutation）必须把该错误视为致命并
// 拒绝执行 DB mutation——旧 hash 在 fence 缺失时仍可被读取者信任，继续写库会让
// 旧状态/旧额度继续通过缓存认证，违反"缓存不得放大可用额度"不变量。
func invalidateTokenCacheForMutation(key string) error {
	if !common.RedisEnabled {
		return nil
	}
	if key == "" {
		return errors.New("token key is empty, cannot fence/invalidate token cache")
	}
	if common.RDB == nil {
		return fmt.Errorf("redis client is not initialized (RDB is nil)")
	}
	ctx := context.Background()
	fenceAndDelete := func() error {
		pipe := common.RDB.TxPipeline()
		pipe.Set(ctx, getTokenCacheFenceKey(key), 1, time.Duration(tokenCacheFenceSeconds)*time.Second)
		pipe.Del(ctx, getTokenCacheKey(key))
		_, err := pipe.Exec(ctx)
		return err
	}
	if err := fenceAndDelete(); err != nil {
		// 一次重试：瞬时网络/连接故障在重试后通常恢复；重试仍失败必须上报，
		// 由调用方 fail closed，绝不"记日志后继续"。
		if retryErr := fenceAndDelete(); retryErr != nil {
			// 错误消息只带 HMAC 摘要（即缓存键），绝不输出 token key 原文。
			return fmt.Errorf("failed to fence/invalidate token cache for %q after retry: %w", getTokenCacheKey(key), retryErr)
		}
	}
	return nil
}

// keyColumnName returns the dialect-safe column name for the reserved `key`
// column (mirrors GetTokenKeysByIds).
func keyColumnName() string {
	if commonKeyCol != "" {
		return commonKeyCol
	}
	if common.UsingPostgreSQL {
		return `"key"`
	}
	return "`key`"
}

// resolveTokenKeyByID 按 Id 从数据库解析 token 的真实 key（Unscoped：软删行也必须能
// 解析出 key，否则无法为已删除 token 的缓存升起 fence）。解析失败（含行不存在）返回
// 明确错误，调用方必须 fail closed，不得用空 key 静默绕过缓存 fence。
func resolveTokenKeyByID(id int) (string, error) {
	if id <= 0 {
		return "", errors.New("token id is invalid")
	}
	var row struct{ Key string }
	if err := DB.Unscoped().Model(&Token{}).
		Select(keyColumnName()).
		Where("id = ?", id).
		First(&row).Error; err != nil {
		return "", err
	}
	return row.Key, nil
}

// invalidateTokenCacheByID 是"仅知道 id 不知道 key"场景的按 Id 失效入口：先按 Id 解析
// 真实 key，再升起 fence 并删除缓存。解析失败返回明确错误（调用方 fail closed）。
func invalidateTokenCacheByID(id int) error {
	key, err := resolveTokenKeyByID(id)
	if err != nil {
		return err
	}
	return invalidateTokenCacheForMutation(key)
}

// tokenQuotaSnapshot 是额度 mutation 前的一次性快照读取：提供 CAS delta 所需的
// pre-mutation 余额，以及空 key 场景下的真实 key。行不存在返回 gorm.ErrRecordNotFound。
type tokenQuotaSnapshot struct {
	RemainQuota int
	UsedQuota   int
	Key         string
}

func loadTokenQuotaSnapshot(id int) (*tokenQuotaSnapshot, error) {
	if id <= 0 {
		return nil, errors.New("token id is invalid")
	}
	var snap tokenQuotaSnapshot
	err := DB.Model(&Token{}).
		Select("remain_quota", "used_quota", keyColumnName()).
		Where("id = ?", id).
		First(&snap).Error
	if err != nil {
		return nil, err
	}
	return &snap, nil
}

// assertNoSuchToken 判定错误是否为"行不存在"（供 fail-closed 分支复用）。
func isRecordNotFound(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound)
}

// tokenCacheFields 返回 token cache hash 的字段（与官方 cacheInitToken Lua 的 16 字段
// 一致；不含 Key/DeletedAt——token 原文永不进缓存）。
func tokenCacheFields(token Token) map[string]interface{} {
	allowIps := ""
	if token.AllowIps != nil {
		allowIps = *token.AllowIps
	}
	return map[string]interface{}{
		"Id":                  token.Id,
		"UserId":              token.UserId,
		"Status":              token.Status,
		"Name":                token.Name,
		"CreatedTime":         token.CreatedTime,
		"AccessedTime":        token.AccessedTime,
		"ExpiredTime":         token.ExpiredTime,
		"UnlimitedQuota":      strconv.FormatBool(token.UnlimitedQuota),
		"ModelLimitsEnabled":  strconv.FormatBool(token.ModelLimitsEnabled),
		"ModelLimits":         token.ModelLimits,
		"AllowIps":            allowIps,
		"Group":               token.Group,
		"CrossGroupRetry":     strconv.FormatBool(token.CrossGroupRetry),
		"AutoGroups":          token.AutoGroups,
		"RemainQuota":         token.RemainQuota,
		"UsedQuota":           token.UsedQuota,
		"AllowUserQuotaQuery": strconv.FormatBool(token.AllowUserQuotaQuery),
		"CacheExpiresAt":      token.CacheExpiresAt,
		"CacheMAC":            token.CacheMAC,
	}
}

var tokenCacheRequiredFields = [...]string{
	"Id", "UserId", "Status", "Name", "CreatedTime", "AccessedTime", "ExpiredTime",
	"UnlimitedQuota", "ModelLimitsEnabled", "ModelLimits", "AllowIps", "Group",
	"CrossGroupRetry", "AutoGroups", "RemainQuota", "UsedQuota", "AllowUserQuotaQuery",
}

// tokenCacheQuotaValuesUsable validates the fields used by quota mutations.
// Presence alone is insufficient: RedisHashDecode and HINCRBY must never accept
// malformed numeric values as a live token cache.
func tokenCacheQuotaValuesUsable(hash map[string]string, tokenID int) (int64, int64, bool) {
	if tokenID <= 0 || hash["Id"] != strconv.Itoa(tokenID) {
		return 0, 0, false
	}
	remain, err := strconv.ParseInt(hash["RemainQuota"], 10, 64)
	if err != nil || remain < int64(common.MinQuota) || remain > int64(common.MaxQuota) {
		return 0, 0, false
	}
	used, err := strconv.ParseInt(hash["UsedQuota"], 10, 64)
	if err != nil || used < int64(common.MinQuota) || used > int64(common.MaxQuota) {
		return 0, 0, false
	}
	return remain, used, true
}

func tokenCacheHashComplete(hash map[string]string, tokenID int) bool {
	for _, field := range tokenCacheRequiredFields {
		if _, ok := hash[field]; !ok {
			return false
		}
	}
	var token Token
	if err := common.RedisHashDecode(hash, &token); err != nil {
		return false
	}
	_, _, usable := tokenCacheQuotaValuesUsable(hash, tokenID)
	return usable && token.Id == tokenID
}

// tokenCacheQuotaDeltaWithinBounds prevents Redis HINCRBY from producing a
// value outside the int32 quota column boundary.
func tokenCacheQuotaDeltaWithinBounds(remain, used, delta int64) bool {
	return delta >= int64(common.MinQuota)-remain &&
		delta <= int64(common.MaxQuota)-remain &&
		delta >= used-int64(common.MaxQuota) &&
		delta <= used-int64(common.MinQuota)
}

// cacheInitToken publishes database metadata when the cache is cold or its
// signature no longer verifies. Live quota counters survive repairs because
// pre-consume can advance Redis before the database catches up, so a repair
// rewrites metadata and signature while preserving usable counters.
// Returns 0 when fenced or when an incomplete hash had to be cleared, 1 when
// the cache was initialized, or 2 when an existing hash was refreshed/repaired.
func cacheInitToken(token Token) (int, error) {
	if !common.RedisEnabled || common.RDB == nil {
		return 0, nil
	}
	cacheKey := getTokenCacheKey(token.Key)
	fenceKey := getTokenCacheFenceKey(token.Key)
	ctx := context.Background()
	ttl := time.Duration(tokenCacheTTLSeconds()) * time.Second
	token.CacheExpiresAt = time.Now().Add(ttl).UnixMilli()
	mac, err := token.cacheMAC()
	if err != nil {
		return 0, err
	}
	token.CacheMAC = mac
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
			if !tokenCacheHashComplete(hash, token.Id) {
				_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
					pipe.Del(ctx, cacheKey)
					return nil
				})
				result = 0
				return err
			}
			if !tokenCacheHashSigned(hash, token.Key) {
				fields := tokenCacheFields(token)
				for _, field := range []string{"AccessedTime", "RemainQuota", "UsedQuota"} {
					if value, ok := hash[field]; ok && cacheCounterValue(value) {
						fields[field] = value
					}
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
			pipe.HSet(ctx, cacheKey, tokenCacheFields(token))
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

// tokenCacheHashSigned reports whether an existing hash carries a signature
// that verifies against its own metadata and has not expired.
func tokenCacheHashSigned(hash map[string]string, key string) bool {
	var cached Token
	if err := common.RedisHashDecode(hash, &cached); err != nil {
		return false
	}
	cached.Key = key
	expected, err := cached.cacheMAC()
	if err != nil {
		return false
	}
	return validAuthCacheMAC(expected, cached.CacheMAC, cached.CacheExpiresAt)
}

// cacheCounterValue reports whether a cached field still holds a signed integer
// so a repair can keep it instead of overwriting a live counter.
func cacheCounterValue(value string) bool {
	_, err := strconv.ParseInt(value, 10, 64)
	return err == nil
}

func readTokenCacheHash(key string) (map[string]string, error) {
	if !common.RedisEnabled {
		return nil, fmt.Errorf("redis is not enabled")
	}
	if common.RDB == nil {
		return nil, fmt.Errorf("redis client is not initialized (RDB is nil)")
	}

	cacheKey := getTokenCacheKey(key)
	fenceKey := getTokenCacheFenceKey(key)
	ctx := context.Background()
	var data map[string]string
	attempt := func() error {
		return common.RDB.Watch(ctx, func(tx *redis.Tx) error {
			var fenceCmd *redis.IntCmd
			var hashCmd *redis.StringStringMapCmd
			if _, err := tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
				fenceCmd = pipe.Exists(ctx, fenceKey)
				hashCmd = pipe.HGetAll(ctx, cacheKey)
				return nil
			}); err != nil {
				return err
			}
			if fenceCmd.Val() == 1 {
				return fmt.Errorf("token cache is fenced")
			}
			data = hashCmd.Val()
			return nil
		}, cacheKey, fenceKey)
	}

	err := attempt()
	if err == redis.TxFailedErr {
		err = attempt()
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}

// cacheGetTokenByKey reads a token from Redis. A hash that is missing
// required fields or whose signature does not verify is not a valid cache
// entry: only snapshots published by cacheInitToken carry a signature. Stale
// or tampered hashes fall back to the database, which repairs the cache on
// the next read instead of trusting zero or partial values.
func cacheGetTokenByKey(key string) (*Token, error) {
	data, err := readTokenCacheHash(key)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("token cache is empty")
	}
	var token Token
	if err := common.RedisHashDecode(data, &token); err != nil {
		return nil, err
	}
	if !tokenCacheHashComplete(data, token.Id) {
		return nil, fmt.Errorf("token cache is incomplete or quota fields are invalid")
	}
	if !tokenCacheHashSigned(data, key) {
		return nil, fmt.Errorf("token cache integrity check failed")
	}
	token.Key = key
	return &token, nil
}
