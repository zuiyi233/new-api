// LOCAL-ADAPT: upstream 2035a82ae — 本文件与上游 rc41 model/quota_reserve.go（240 行）为两侧独立发明的 reservation 机制；以本地 DB-first durable 语义为准，对外 API（TryReserveUserQuota/TryReserveTokenQuota）签名与上游一致，直接满足基线引用方，无需桥接。
package model

// 本文件实现 user（wallet）/ token 额度的原子预留（reservation）。
//
// 顺序设计（DB-first，DB 是扣减权威）：
//   1. 读取 DB pre-snapshot（预留前的 remain/used；空 key 时同时解析真实 key）；
//   2. DB 条件更新权威扣减（防超扣、防 remain/used 越过 int32 列边界）；
//   3. DB 提交后以 pre-snapshot 为 CAS 基准同步 cache：仅当缓存值恰好等于
//      DB pre-snapshot 才应用 delta（cache 收敛到 DB post）；任何不一致
//      （并发水合/推进/虚高旧快照/fence 拦截/Redis 故障）一律失效重建，
//      下次读取从 DB 水合——绝不在未知快照上盲目增量。
//
// 可证明性（cache 可信余额永不高于 durable DB）：
//   - cache 的写入口只有两类：DB snapshot 水合（cacheInitToken/cacheInitUserBase，
//     值 = DB 快照）与 CAS 守卫增量（前提 cache == DB pre-snapshot，应用后 == DB post）；
//   - 其余路径（预扣/补偿/同步）不再直接信任缓存值作为 gate：预留决策只看
//     DB 条件更新的结果；cache 与 DB 初始快照不一致时立即失效，不让旧高缓存
//     继续被信任；
//   - 因此任意时刻缓存要么不存在，要么等于"某个 DB 快照 ± 已提交 delta 序列"，
//     不可能高于 DB 当前余额。
//
// 与官方 ccd535e 的差异（本地安全优先）：
// - 官方 persistUserQuotaDelta 在直写模式下无条件 UPDATE，本实现改用条件更新
//   （WHERE quota >= ?），使"cache 预扣成功但 DB 余额不足/用户已删除"无法把余额打负；
// - 批量更新模式下同样使用条件直写（本地先例：DecreaseUserQuota 明确禁止 wallet
//   走内存批量路径，见 model/user.go），官方"批量排队 + flush 无条件应用"在缓存
//   膨胀场景会把 DB 余额打成负数，违反本地账务不变量；
// - cache 守卫复用本地 userCacheRequiredFields schema（P0-A 定稿），不引入
//   CacheSchema 版本字段与 Lua 脚本：check-and-decrement 用 WATCH/MULTI 事务实现。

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

// ErrUserQuotaInsufficient 是 wallet 预扣"DB 权威判定余额不足/用户不存在"的哨兵错误。
// 归一来源：
//   - DB-first 预留：TryReserveUserQuota 返回 (false, nil)（余额不足或用户不存在）；
//   - durable 预留：ApplyWalletQuotaDeltaWithReceipt 的条件余额更新未命中行。
//
// service 层据此映射为 InsufficientUserQuota(403)（skip-retry + no-record-error-log），
// 并恢复 wallet_first 的订阅回退语义。禁止以其它错误冒充（系统故障必须保持原样上抛）。
var ErrUserQuotaInsufficient = errors.New("user quota insufficient")

// ErrRelayBillingSourceClaimLost 表示 wallet debit 尝试在 settlement 行上
// 输掉了资金来源 claim（行已被 rebind/释放/他方 debit 占用）。调用方映射为
// 403 且不得重试；该错误绝不包装 ErrUserQuotaInsufficient（契约见
// ApplyWalletQuotaDeltaWithReceipt 注释）。
var ErrRelayBillingSourceClaimLost = errors.New("relay billing funding source claim lost")

type cacheQuotaResult int

const (
	// cacheQuotaOK 表示缓存侧增量成功执行。
	cacheQuotaOK cacheQuotaResult = 1
	// cacheQuotaMiss 表示没有可用的完整缓存条目（key 缺失/残缺/Id 不匹配/快照
	// 不一致/Redis 不可用），调用方必须按"失效重建"处理，不得在此基础上继续增量。
	cacheQuotaMiss cacheQuotaResult = -1
)

// reserveUserQuotaDB 是权威降级路径：仅当用户存在且余额足够时原子扣减。
// 返回 false 表示余额不足或用户不存在（无任何扣减发生）。
func reserveUserQuotaDB(id int, quota int) (bool, error) {
	result := DB.Model(&User{}).
		Where("id = ? AND quota >= ?", id, quota).
		Update("quota", gorm.Expr("quota - ?", quota))
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}

// cacheApplyUserQuotaDeltaCAS 守卫式 CAS 增量（user wallet 缓存同步）：
// 仅当缓存 Quota 恰好等于 DB pre-snapshot（preQuota）时才应用 delta——缓存与
// DB 初始快照一致才允许收敛；任何不一致（并发水合/推进/虚高旧快照/残缺/Id
// 不匹配/fence 拦截）一律返回 cacheQuotaMiss，由调用方失效重建，绝不在未知
// 快照上增量（防止缓存可信余额偏离 DB）。持续 WATCH 冲突则失效缓存走明确重建。
func cacheApplyUserQuotaDeltaCAS(userID int, preQuota int64, delta int64) (cacheQuotaResult, error) {
	if !common.RedisEnabled || common.RDB == nil {
		return cacheQuotaMiss, nil
	}
	key := getUserCacheKey(userID)
	ctx := context.Background()
	fenceKey := getUserCacheFenceKey(userID)
	var result cacheQuotaResult = cacheQuotaMiss
	attempt := func(tx *redis.Tx) error {
		fenced, err := tx.Exists(ctx, fenceKey).Result()
		if err != nil {
			return err
		}
		if fenced == 1 {
			result = cacheQuotaMiss
			return nil
		}
		hash, err := tx.HGetAll(ctx, key).Result()
		if err != nil {
			return err
		}
		if len(hash) == 0 {
			result = cacheQuotaMiss
			return nil
		}
		if !userCacheHashComplete(hash) || hash["Id"] != strconv.Itoa(userID) {
			result = cacheQuotaMiss
			return nil
		}
		balance, err := strconv.ParseInt(hash["Quota"], 10, 64)
		if err != nil {
			result = cacheQuotaMiss
			return nil
		}
		if balance != preQuota {
			// 缓存与 DB pre-snapshot 不一致：不得盲目增量，调用方失效重建。
			result = cacheQuotaMiss
			return nil
		}
		// 应用后不得越过 int32 列边界（防 HINCRBY 溢出为负扣/扩额）。
		if delta < int64(common.MinQuota)-balance || delta > int64(common.MaxQuota)-balance {
			result = cacheQuotaMiss
			return nil
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.HIncrBy(ctx, key, "Quota", delta)
			ttlSeconds := common.RedisKeyCacheSeconds()
			if ttlSeconds <= 0 {
				ttlSeconds = 60
			}
			pipe.Expire(ctx, key, time.Duration(ttlSeconds)*time.Second)
			return nil
		})
		if err != nil {
			return err
		}
		result = cacheQuotaOK
		return nil
	}
	err := common.RDB.Watch(ctx, func(tx *redis.Tx) error {
		return attempt(tx)
	}, key, fenceKey)
	if err == redis.TxFailedErr {
		err = common.RDB.Watch(ctx, func(tx *redis.Tx) error {
			return attempt(tx)
		}, key, fenceKey)
		if err == redis.TxFailedErr {
			// 并发 writer 持续冲突：失效缓存（明确重建路径），下次读取从 DB 水合。
			_ = common.RedisDelKey(key)
			return cacheQuotaMiss, nil
		}
	}
	if err != nil {
		return cacheQuotaMiss, err
	}
	return result, nil
}

// cacheApplyUserQuotaDelta 守卫式缓存增量（补偿/授信同步共用）：
// 完整且 Id 匹配 → HINCRBY；残缺/不匹配 → 失效（DEL）后下次读取从 DB 水合；
// key 缺失 → miss（无操作）；Redis 不可用 → error。
func cacheApplyUserQuotaDelta(userID int, delta int64) (cacheQuotaResult, error) {
	if !common.RedisEnabled {
		return cacheQuotaMiss, nil
	}
	key := getUserCacheKey(userID)
	hash, err := common.RedisHGetAll(key)
	if err != nil {
		return cacheQuotaMiss, err
	}
	if len(hash) == 0 {
		return cacheQuotaMiss, nil
	}
	if !userCacheHashComplete(hash) || hash["Id"] != strconv.Itoa(userID) {
		if delErr := common.RedisDelKey(key); delErr != nil {
			return cacheQuotaMiss, delErr
		}
		return cacheQuotaMiss, nil
	}
	if err := common.RedisHIncrBy(key, "Quota", delta); err != nil {
		return cacheQuotaMiss, err
	}
	return cacheQuotaOK, nil
}

// invalidateUserCacheBestEffort 尽力失效用户缓存（post-commit：fence+DEL）：
// 失败仅记日志。reserve 的成败由 DB 权威决定，缓存失效失败不改变返回值
// （DB 已提交或已拒绝）；残留旧值不再被 reserve 信任（gate 只看 DB），只影响
// 展示与下次水合时机。
// 与 invalidateUserCacheForMutation 共用 fenceAndDeleteUserCachePipe：fence 在
// DEL 之后继续存在，阻断"commit 前读到 DB 旧值"的异步水合把旧快照重新发布进
// 缓存（无 fence 时旧快照会在 DEL 之后发布并污染缓存至 TTL）。pipe 失败重试
// 一次，仍失败仅 SysLog：Redis 故障不撤销已提交的 DB 结果（契约保持）。
func invalidateUserCacheBestEffort(userID int) {
	if !common.RedisEnabled || common.RDB == nil {
		return
	}
	if err := fenceAndDeleteUserCachePipe(userID); err != nil {
		if retryErr := fenceAndDeleteUserCachePipe(userID); retryErr != nil {
			common.SysLog(fmt.Sprintf("failed to invalidate user cache: user_id=%d error=%v", userID, retryErr))
		}
	}
}

// TryReserveUserQuota 原子检查并扣减用户 wallet 额度（DB-first，DB 是扣减权威）。
//
// 返回语义：
//   - (true, nil)  扣减成功：DB 条件更新已提交；cache 已尽力同步（CAS 命中收敛到
//     DB 新值）或已失效重建，任何情况下 cache 都不会高于 durable DB；
//   - (false, nil) 余额不足或用户不存在（DB 权威判定）：未发生任何扣减；cache
//     （可能虚高）已尽力失效，不得继续被信任；
//   - (false, err) 系统错误（DB 故障等）：扣减未执行或状态未知，调用方按失败处理。
//
// Redis 路径不再以 cache 值作为余额 gate：cache 只参与"DB 提交后的同步"，避免
// cache-first 预扣在 cache 与 DB 初始快照不一致时产生新的不一致（如
// DB=90/cache=100 时预扣 50 会让 cache 残留在 50 而 DB 在 40）。
func TryReserveUserQuota(id int, quota int) (bool, error) {
	if quota < 0 || quota > common.MaxQuota {
		return false, fmt.Errorf("quota 超出合法范围: %d", quota)
	}
	if quota == 0 {
		return true, nil
	}
	if !common.RedisEnabled || common.RDB == nil {
		return reserveUserQuotaDB(id, quota)
	}

	// 1) DB pre-snapshot：cache 同步的 CAS 基准（DB 是 durable truth）。
	var row struct{ Quota int64 }
	if err := DB.Model(&User{}).Select("quota").Where("id = ?", id).First(&row).Error; err != nil {
		if isRecordNotFound(err) {
			// 用户不存在：与 reserveUserQuotaDB 的 RowsAffected=0 语义一致；
			// 残留 cache（可能虚高）必须失效。
			invalidateUserCacheBestEffort(id)
			return false, nil
		}
		return false, err
	}
	preQuota := row.Quota

	// 2) 权威扣减：DB 条件更新。
	persisted, persistErr := reserveUserQuotaDB(id, quota)
	if persistErr != nil {
		return false, persistErr
	}
	if !persisted {
		// 3a) DB 权威拒绝（余额不足/用户已删除）：cache 可能虚高，失效重建。
		invalidateUserCacheBestEffort(id)
		return false, nil
	}

	// 3b) DB 已提交：以 DB pre-snapshot 为 CAS 基准同步 cache。任何不一致
	// （并发水合/推进/虚高快照/fence/Redis 故障）都不得盲目增量 → 失效重建。
	// 本路径失败不影响返回值：DB 扣减已提交，返回错误会诱使上层重试造成重复扣减。
	result, casErr := cacheApplyUserQuotaDeltaCAS(id, preQuota, -int64(quota))
	if casErr != nil || result != cacheQuotaOK {
		invalidateUserCacheBestEffort(id)
	}
	return true, nil
}

// ---------------------------------------------------------------------------
// token reserve（B2）
// ---------------------------------------------------------------------------

// tokenCacheHashUsable 是 token cache hash 的 schema 守卫（与官方 token Lua 一致）：
// Id 必须匹配 token id，且 RemainQuota/UsedQuota 字段必须存在。不完整的 hash
// 不得被当作有效缓存，不得裸 HINCRBY。
func tokenCacheHashUsable(hash map[string]string, tokenID int) bool {
	return tokenCacheHashComplete(hash, tokenID)
}

// reserveTokenQuotaDB 是限额令牌的权威扣减路径：条件更新 remain/used/accessed_time。
// unlimited 令牌在 TryReserveTokenQuota 中直接走 DecreaseTokenQuota（累计记账不设
// int32 边界），正常不会进入本函数；下方 unlimited_quota 分支仅作防御，若因调用方
// 标志错误而命中，仍按列边界 fail-closed，避免把无限令牌按限额语义扣成异常。
// 普通 token 由 remain_quota >= quota 蕴含 remain_quota >= MinQuota + quota
// （MinQuota <= 0），下界条件对其无行为影响。
func reserveTokenQuotaDB(id int, quota int) (bool, error) {
	result := DB.Model(&Token{}).
		Where("id = ? AND (unlimited_quota = ? OR remain_quota >= ?) AND remain_quota >= ? AND used_quota <= ?",
			id, true, quota, int64(common.MinQuota)+int64(quota), int64(common.MaxQuota)-int64(quota)).
		Updates(map[string]interface{}{
			"remain_quota":  gorm.Expr("remain_quota - ?", quota),
			"used_quota":    gorm.Expr("used_quota + ?", quota),
			"accessed_time": common.GetTimestamp(),
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}

// cacheTryReserveTokenQuota 已废弃（DB-first 后无调用方）：预留决策只看 DB 条件
// 更新，cache 不再参与 gate；缓存同步统一走 cacheApplyTokenQuotaDeltaCAS。

// cacheApplyTokenQuotaDelta 守卫式 token 缓存增量（补偿用）：Id 匹配且字段齐备才增量；
// 缺失/不完整 → miss（无操作，下次读取从 DB 水合）。空 key 一律 miss。
func cacheApplyTokenQuotaDelta(id int, key string, delta int64) (cacheQuotaResult, error) {
	if !common.RedisEnabled || key == "" {
		return cacheQuotaMiss, nil
	}
	cacheKey := getTokenCacheKey(key)
	ctx := context.Background()
	fenceKey := getTokenCacheFenceKey(key)
	var result cacheQuotaResult = cacheQuotaMiss
	attempt := func(tx *redis.Tx) error {
		fenced, err := tx.Exists(ctx, fenceKey).Result()
		if err != nil {
			return err
		}
		if fenced == 1 {
			result = cacheQuotaMiss
			return nil
		}
		hash, err := tx.HGetAll(ctx, cacheKey).Result()
		if err != nil {
			return err
		}
		if len(hash) == 0 {
			result = cacheQuotaMiss
			return nil
		}
		remain, used, usable := tokenCacheQuotaValuesUsable(hash, id)
		if !usable || !tokenCacheHashComplete(hash, id) || !tokenCacheQuotaDeltaWithinBounds(remain, used, delta) {
			result = cacheQuotaMiss
			return nil
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.HIncrBy(ctx, cacheKey, "RemainQuota", delta)
			pipe.HIncrBy(ctx, cacheKey, "UsedQuota", -delta)
			pipe.HSet(ctx, cacheKey, "AccessedTime", common.GetTimestamp())
			ttlSeconds := common.RedisKeyCacheSeconds()
			if ttlSeconds <= 0 {
				ttlSeconds = 60
			}
			pipe.Expire(ctx, cacheKey, time.Duration(ttlSeconds)*time.Second)
			return nil
		})
		if err != nil {
			return err
		}
		result = cacheQuotaOK
		return nil
	}
	if common.RDB == nil {
		return cacheQuotaMiss, fmt.Errorf("redis client is not initialized (RDB is nil)")
	}
	err := common.RDB.Watch(ctx, func(tx *redis.Tx) error {
		return attempt(tx)
	}, cacheKey, fenceKey)
	if err == redis.TxFailedErr {
		err = common.RDB.Watch(ctx, func(tx *redis.Tx) error {
			return attempt(tx)
		}, cacheKey, fenceKey)
	}
	if err != nil {
		return cacheQuotaMiss, err
	}
	return result, nil
}

// cacheApplyTokenQuotaDeltaCAS 是异步 settlement delta 的 CAS 守卫：缓存中的
// RemainQuota/UsedQuota 必须等于 mutation 前抓取的 pre-mutation 快照才应用 delta。
// 不匹配意味着缓存已被并发水合（发布 mutation 后新值）或其他 writer 推进，此时放弃
// delta（不 DEL、不覆盖），由下次读取从 DB 水合权威值——DB 是 durable truth，旧缓存
// 不得扩额，delta 不得重复应用。fence 存在期间一律 miss；持续 WATCH 冲突则失效缓存
// 走明确重建路径。空 key 一律 miss（绝不写向 HMAC("") 的错位缓存）。
func cacheApplyTokenQuotaDeltaCAS(id int, key string, preRemain, preUsed, delta int64) (cacheQuotaResult, error) {
	if !common.RedisEnabled || key == "" {
		return cacheQuotaMiss, nil
	}
	if common.RDB == nil {
		return cacheQuotaMiss, fmt.Errorf("redis client is not initialized (RDB is nil)")
	}
	cacheKey := getTokenCacheKey(key)
	ctx := context.Background()
	fenceKey := getTokenCacheFenceKey(key)
	var result cacheQuotaResult = cacheQuotaMiss
	attempt := func(tx *redis.Tx) error {
		fenced, err := tx.Exists(ctx, fenceKey).Result()
		if err != nil {
			return err
		}
		if fenced == 1 {
			result = cacheQuotaMiss
			return nil
		}
		hash, err := tx.HGetAll(ctx, cacheKey).Result()
		if err != nil {
			return err
		}
		if len(hash) == 0 {
			result = cacheQuotaMiss
			return nil
		}
		remain, used, usable := tokenCacheQuotaValuesUsable(hash, id)
		if !usable || !tokenCacheHashComplete(hash, id) {
			result = cacheQuotaMiss
			return nil
		}
		if remain != preRemain || used != preUsed {
			// 缓存已被并发水合/推进：不得在此基础上重复应用本 delta。
			result = cacheQuotaMiss
			return nil
		}
		if !tokenCacheQuotaDeltaWithinBounds(remain, used, delta) {
			result = cacheQuotaMiss
			return nil
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.HIncrBy(ctx, cacheKey, "RemainQuota", delta)
			pipe.HIncrBy(ctx, cacheKey, "UsedQuota", -delta)
			pipe.HSet(ctx, cacheKey, "AccessedTime", common.GetTimestamp())
			ttlSeconds := common.RedisKeyCacheSeconds()
			if ttlSeconds <= 0 {
				ttlSeconds = 60
			}
			pipe.Expire(ctx, cacheKey, time.Duration(ttlSeconds)*time.Second)
			return nil
		})
		if err != nil {
			return err
		}
		result = cacheQuotaOK
		return nil
	}
	err := common.RDB.Watch(ctx, func(tx *redis.Tx) error {
		return attempt(tx)
	}, cacheKey, fenceKey)
	if err == redis.TxFailedErr {
		err = common.RDB.Watch(ctx, func(tx *redis.Tx) error {
			return attempt(tx)
		}, cacheKey, fenceKey)
		if err == redis.TxFailedErr {
			// 并发 writer 持续冲突：失效缓存（明确重建路径），下次读取从 DB 水合。
			_ = common.RedisDelKey(cacheKey)
			return cacheQuotaMiss, nil
		}
	}
	if err != nil {
		return cacheQuotaMiss, err
	}
	return result, nil
}

// invalidateTokenCacheBestEffort 尽力失效 token 缓存：失败仅记日志。
// reserve 的成败由 DB 权威决定，缓存失效失败不改变返回值（DB 已提交或已拒绝）；
// 残留旧值不再被 reserve 信任（gate 只看 DB），只影响展示与下次水合时机。
func invalidateTokenCacheBestEffort(key string) {
	if !common.RedisEnabled || common.RDB == nil {
		return
	}
	if delErr := common.RedisDelKey(getTokenCacheKey(key)); delErr != nil {
		common.SysLog("failed to invalidate token cache: " + delErr.Error())
	}
}

// TryReserveTokenQuota 原子检查并扣减 token 额度（DB-first，DB 是扣减权威）。
// unlimited token 跳过余额检查，但保留 remain/used 账务记录（复用
// DecreaseTokenQuota）；其 SQL 对 unlimited 不做 int32 累计边界约束，累计记账
// 允许越过列边界（DB 列为 bigint），避免长期使用的无限令牌被误判"额度不足"。
// key 不落日志/不落缓存原文。
//
// 边界契约：单次 quota 必须落在 [0, MaxQuota]；超出即拒绝。累计边界只对限额
// 令牌生效（unlimited 不设累计上限）。
//
// 返回语义：
//   - (true, nil)  预留成功：DB 条件更新已提交（含 unlimited 的记账成功）；cache
//     已尽力同步（CAS 命中收敛到 DB 新值）或已失效重建，任何情况下 cache 都不会
//     高于 durable DB；
//   - (false, nil) DB 权威拒绝（余额不足 / token 不存在 / 限额令牌 used 越界）：
//     未发生任何扣减；cache（可能虚高）已尽力失效，不得继续被信任；
//   - (false, err) 系统错误（DB 故障 / 参数非法 / 空 key 且按 Id 解析失败）：
//     扣减未执行或状态未知，调用方按失败处理，绝不静默成功。
//
// Redis 路径不再以 cache 值作为余额 gate：cache 只参与"DB 提交后的同步"，避免
// cache-first 预扣在 cache 与 DB 初始快照不一致时产生新的不一致（如
// DB=90/cache=100 时预扣 50 会让 cache 残留在 50 而 DB 在 40）。
func TryReserveTokenQuota(id int, key string, quota int, unlimited bool) (bool, error) {
	if quota < 0 || quota > common.MaxQuota {
		return false, fmt.Errorf("quota 超出合法范围: %d", quota)
	}
	if quota == 0 {
		return true, nil
	}
	if unlimited {
		// 空 key 时按 Id 解析真实 key；解析失败 fail closed（绝不写向 HMAC("") 的错位缓存）。
		if common.RedisEnabled && key == "" {
			snap, snapErr := loadTokenQuotaSnapshot(id)
			if snapErr != nil {
				if isRecordNotFound(snapErr) {
					return false, errors.New("无法解析 token key：token 不存在")
				}
				return false, snapErr
			}
			key = snap.Key
		}
		// 记账失败（限额令牌 remain 下溢/used 越界；unlimited 行不存在）必须返回
		// (false, err)：返回 (true, err) 会让调用方混淆"预留成功但同步失败"与"记账失败"。
		if err := DecreaseTokenQuota(id, key, quota); err != nil {
			return false, err
		}
		return true, nil
	}
	if !common.RedisEnabled || common.RDB == nil {
		return reserveTokenQuotaDB(id, quota)
	}

	// 1) DB pre-snapshot：cache 同步的 CAS 基准；空 key 时解析真实 key。
	pre, snapErr := loadTokenQuotaSnapshot(id)
	if snapErr != nil {
		if isRecordNotFound(snapErr) {
			if key == "" {
				return false, errors.New("无法解析 token key：token 不存在")
			}
			// 非空 key 但行不存在：与 reserveTokenQuotaDB 的 RowsAffected=0 语义
			// 一致；残留 cache（可能虚高）必须失效。
			invalidateTokenCacheBestEffort(key)
			return false, nil
		}
		return false, snapErr
	}
	if key == "" {
		key = pre.Key
	}

	// 2) 权威扣减：DB 条件更新。
	persisted, persistErr := reserveTokenQuotaDB(id, quota)
	if persistErr != nil {
		return false, persistErr
	}
	if !persisted {
		// 3a) DB 权威拒绝（余额不足/行不存在/used 越界）：cache 可能虚高，失效重建。
		invalidateTokenCacheBestEffort(key)
		return false, nil
	}

	// 3b) DB 已提交：以 DB pre-snapshot 为 CAS 基准同步 cache。任何不一致
	// （并发水合/推进/虚高快照/fence/Redis 故障）都不得盲目增量 → 失效重建，
	// 下次读取从 DB 水合权威值。本路径失败不影响返回值：DB 扣减已提交，
	// 返回错误会诱使上层重试造成重复扣减。
	result, casErr := cacheApplyTokenQuotaDeltaCAS(id, key, int64(pre.RemainQuota), int64(pre.UsedQuota), -int64(quota))
	if casErr != nil || result != cacheQuotaOK {
		invalidateTokenCacheBestEffort(key)
	}
	return true, nil
}

// ---------------------------------------------------------------------------
