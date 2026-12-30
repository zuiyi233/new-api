package egress

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"

	"github.com/go-redis/redis/v8"
)

var (
	redisAcquireEgressConcurrencyScript = redis.NewScript(`
local key = KEYS[1]
local now = tonumber(ARGV[1])
local ttl = tonumber(ARGV[2])
local limit = tonumber(ARGV[3])
local request_id = ARGV[4]

if limit <= 0 then
  return {1, 0}
end

redis.call('ZREMRANGEBYSCORE', key, '-inf', now - ttl)
local existing = redis.call('ZSCORE', key, request_id)
if existing then
  redis.call('PEXPIRE', key, ttl)
  return {1, redis.call('ZCARD', key)}
end

local current = redis.call('ZCARD', key)
if current >= limit then
  redis.call('PEXPIRE', key, ttl)
  return {0, current}
end

redis.call('ZADD', key, now, request_id)
redis.call('PEXPIRE', key, ttl)
return {1, current + 1}
`)
	redisReleaseEgressConcurrencyScript = redis.NewScript(`
local key = KEYS[1]
local request_id = ARGV[1]

redis.call('ZREM', key, request_id)
if redis.call('ZCARD', key) == 0 then
  redis.call('DEL', key)
end
return 1
`)
	redisHeartbeatEgressConcurrencyScript = redis.NewScript(`
local key = KEYS[1]
local now = tonumber(ARGV[1])
local ttl = tonumber(ARGV[2])
local request_id = ARGV[3]

if redis.call('ZSCORE', key, request_id) then
  redis.call('ZADD', key, now, request_id)
  redis.call('PEXPIRE', key, ttl)
  return 1
end
return 0
`)
	redisAcquireEgressRateLimitScript = redis.NewScript(`
local key = KEYS[1]
local now = tonumber(ARGV[1])
local window = tonumber(ARGV[2])
local limit = tonumber(ARGV[3])
local request_id = ARGV[4]

if limit <= 0 then
  return {1, 0}
end

redis.call('ZREMRANGEBYSCORE', key, '-inf', now - window)
local existing = redis.call('ZSCORE', key, request_id)
if existing then
  redis.call('PEXPIRE', key, window)
  local current_existing = redis.call('ZCARD', key)
  return {1, limit - current_existing}
end

local current = redis.call('ZCARD', key)
if current >= limit then
  redis.call('PEXPIRE', key, window)
  return {0, 0}
end

redis.call('ZADD', key, now, request_id)
redis.call('PEXPIRE', key, window)
return {1, limit - current - 1}
`)
)

type EgressLimitLease struct {
	mu                  sync.Mutex
	EgressID            string
	ConcurrencyLimit    int
	ConcurrencyInflight int64
	RpsLimit            int
	RpsRemaining        int64
	RpmLimit            int
	RpmRemaining        int64
	release             func()
}

func (l *EgressLimitLease) Release() {
	if l == nil {
		return
	}
	l.mu.Lock()
	release := l.release
	l.release = nil
	l.mu.Unlock()
	if release == nil {
		return
	}
	release()
}

type egressMemoryConcurrencyLimiter struct {
	mu    sync.Mutex
	slots map[string]map[string]int64
}

func newEgressMemoryConcurrencyLimiter() *egressMemoryConcurrencyLimiter {
	return &egressMemoryConcurrencyLimiter{slots: make(map[string]map[string]int64)}
}

func (m *egressMemoryConcurrencyLimiter) acquire(key string, requestID string, limit int, ttlMs int64) (bool, int64) {
	nowMs := time.Now().UnixMilli()
	m.mu.Lock()
	defer m.mu.Unlock()

	userSlots, ok := m.slots[key]
	if !ok {
		userSlots = make(map[string]int64)
		m.slots[key] = userSlots
	}
	for slotID, expiresAt := range userSlots {
		if expiresAt <= nowMs {
			delete(userSlots, slotID)
		}
	}
	if _, exists := userSlots[requestID]; exists {
		userSlots[requestID] = nowMs + ttlMs
		return true, int64(len(userSlots))
	}
	if len(userSlots) >= limit {
		return false, int64(len(userSlots))
	}
	userSlots[requestID] = nowMs + ttlMs
	return true, int64(len(userSlots))
}

func (m *egressMemoryConcurrencyLimiter) release(key string, requestID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if userSlots, ok := m.slots[key]; ok {
		delete(userSlots, requestID)
		if len(userSlots) == 0 {
			delete(m.slots, key)
		}
	}
}

func (m *egressMemoryConcurrencyLimiter) heartbeat(key string, requestID string, ttlMs int64) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if userSlots, ok := m.slots[key]; ok {
		if _, exists := userSlots[requestID]; exists {
			userSlots[requestID] = time.Now().UnixMilli() + ttlMs
		}
	}
}

func (m *egressMemoryConcurrencyLimiter) count(key string, ttlMs int64) int64 {
	nowMs := time.Now().UnixMilli()
	m.mu.Lock()
	defer m.mu.Unlock()

	userSlots, ok := m.slots[key]
	if !ok {
		return 0
	}
	for slotID, expiresAt := range userSlots {
		if expiresAt <= nowMs {
			delete(userSlots, slotID)
		}
	}
	if len(userSlots) == 0 {
		delete(m.slots, key)
		return 0
	}
	return int64(len(userSlots))
}

type egressMemoryRateLimiter struct {
	mu      sync.Mutex
	entries map[string]map[string]int64
}

func newEgressMemoryRateLimiter() *egressMemoryRateLimiter {
	return &egressMemoryRateLimiter{entries: make(map[string]map[string]int64)}
}

func (m *egressMemoryRateLimiter) acquire(key string, requestID string, limit int, windowMs int64) (bool, int64) {
	nowMs := time.Now().UnixMilli()
	m.mu.Lock()
	defer m.mu.Unlock()

	entries, ok := m.entries[key]
	if !ok {
		entries = make(map[string]int64)
		m.entries[key] = entries
	}
	for id, expiresAt := range entries {
		if expiresAt <= nowMs {
			delete(entries, id)
		}
	}
	if _, exists := entries[requestID]; exists {
		return true, int64(limit - len(entries))
	}
	if len(entries) >= limit {
		return false, 0
	}
	entries[requestID] = nowMs + windowMs
	return true, int64(limit - len(entries))
}

func (m *egressMemoryRateLimiter) count(key string, windowMs int64) int64 {
	nowMs := time.Now().UnixMilli()
	m.mu.Lock()
	defer m.mu.Unlock()

	entries, ok := m.entries[key]
	if !ok {
		return 0
	}
	for id, expiresAt := range entries {
		if expiresAt <= nowMs {
			delete(entries, id)
		}
	}
	if len(entries) == 0 {
		delete(m.entries, key)
		return 0
	}
	return int64(len(entries))
}

var (
	egressConcurrencyLimiter = newEgressMemoryConcurrencyLimiter()
	egressRateLimiter        = newEgressMemoryRateLimiter()
)

func acquireEgressLimits(ctx context.Context, node *EgressNode, requestID string) (*EgressLimitLease, bool, error) {
	if node == nil {
		return nil, true, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	lease := &EgressLimitLease{
		EgressID: node.Id,
		RpsLimit: node.MaxRps,
		RpmLimit: node.MaxRpm,
	}
	if requestID == "" {
		requestID = common.GetUUID()
	}
	ttlMs := egressConcurrencyTTL()
	concurrencyKey := egressConcurrencyKey(node.Id)
	if node.MaxConcurrency > 0 {
		acquired, inflight, err := acquireEgressConcurrencySlot(ctx, concurrencyKey, requestID, node.MaxConcurrency, ttlMs)
		if err != nil {
			return nil, false, err
		}
		if !acquired {
			return nil, false, nil
		}
		lease.ConcurrencyLimit = node.MaxConcurrency
		lease.ConcurrencyInflight = inflight
		stopHeartbeat := make(chan struct{})
		go runEgressConcurrencyHeartbeat(ctx, stopHeartbeat, concurrencyKey, requestID, ttlMs, lease)
		lease.release = func() {
			close(stopHeartbeat)
			releaseEgressConcurrencySlot(context.Background(), concurrencyKey, requestID)
		}
	}
	if node.MaxRps > 0 {
		allowed, remaining, err := acquireEgressRateLimit(ctx, egressRateLimitKey(node.Id, "second"), requestID, node.MaxRps, int64(time.Second/time.Millisecond))
		if err != nil {
			lease.Release()
			return nil, false, err
		}
		if !allowed {
			lease.Release()
			return nil, false, nil
		}
		lease.RpsRemaining = remaining
	}
	if node.MaxRpm > 0 {
		allowed, remaining, err := acquireEgressRateLimit(ctx, egressRateLimitKey(node.Id, "minute"), requestID, node.MaxRpm, int64(time.Minute/time.Millisecond))
		if err != nil {
			lease.Release()
			return nil, false, err
		}
		if !allowed {
			lease.Release()
			return nil, false, nil
		}
		lease.RpmRemaining = remaining
	}
	return lease, true, nil
}

func runEgressConcurrencyHeartbeat(ctx context.Context, stop <-chan struct{}, key string, requestID string, ttlMs int64, lease *EgressLimitLease) {
	ticker := time.NewTicker(egressConcurrencyHeartbeatInterval(ttlMs))
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ctx.Done():
			lease.Release()
			return
		case <-ticker.C:
			_ = heartbeatEgressConcurrencySlot(context.Background(), key, requestID, ttlMs)
		}
	}
}

func egressConcurrencyHeartbeatInterval(ttlMs int64) time.Duration {
	if ttlMs <= 0 {
		return 30 * time.Second
	}
	interval := time.Duration(ttlMs/3) * time.Millisecond
	if interval < time.Second {
		return time.Second
	}
	if interval > 30*time.Second {
		return 30 * time.Second
	}
	return interval
}

func acquireEgressConcurrencySlot(ctx context.Context, key string, requestID string, limit int, ttlMs int64) (bool, int64, error) {
	if !common.RedisEnabled || common.RDB == nil {
		acquired, inflight := egressConcurrencyLimiter.acquire(key, requestID, limit, ttlMs)
		return acquired, inflight, nil
	}
	nowMs := time.Now().UnixMilli()
	raw, err := redisAcquireEgressConcurrencyScript.Run(ctx, common.RDB, []string{key}, nowMs, ttlMs, limit, requestID).Result()
	if err != nil {
		return false, 0, err
	}
	return parseEgressScriptResult(raw)
}

func releaseEgressConcurrencySlot(ctx context.Context, key string, requestID string) {
	if !common.RedisEnabled || common.RDB == nil {
		egressConcurrencyLimiter.release(key, requestID)
		return
	}
	_, _ = redisReleaseEgressConcurrencyScript.Run(ctx, common.RDB, []string{key}, requestID).Result()
}

func heartbeatEgressConcurrencySlot(ctx context.Context, key string, requestID string, ttlMs int64) error {
	if !common.RedisEnabled || common.RDB == nil {
		egressConcurrencyLimiter.heartbeat(key, requestID, ttlMs)
		return nil
	}
	nowMs := time.Now().UnixMilli()
	_, err := redisHeartbeatEgressConcurrencyScript.Run(ctx, common.RDB, []string{key}, nowMs, ttlMs, requestID).Result()
	return err
}

func acquireEgressRateLimit(ctx context.Context, key string, requestID string, limit int, windowMs int64) (bool, int64, error) {
	if limit <= 0 {
		return true, 0, nil
	}
	if !common.RedisEnabled || common.RDB == nil {
		allowed, remaining := egressRateLimiter.acquire(key, requestID, limit, windowMs)
		return allowed, remaining, nil
	}
	nowMs := time.Now().UnixMilli()
	raw, err := redisAcquireEgressRateLimitScript.Run(ctx, common.RDB, []string{key}, nowMs, windowMs, limit, requestID).Result()
	if err != nil {
		return false, 0, err
	}
	return parseEgressScriptResult(raw)
}

func getEgressConcurrencyInflight(ctx context.Context, egressID string) int64 {
	key := egressConcurrencyKey(egressID)
	ttlMs := egressConcurrencyTTL()
	if !common.RedisEnabled || common.RDB == nil {
		return egressConcurrencyLimiter.count(key, ttlMs)
	}
	nowMs := time.Now().UnixMilli()
	_ = common.RDB.ZRemRangeByScore(ctx, key, "-inf", strconv.FormatInt(nowMs-ttlMs, 10)).Err()
	count, err := common.RDB.ZCard(ctx, key).Result()
	if err != nil {
		return 0
	}
	return count
}

func getEgressRateWindowCount(ctx context.Context, egressID string, window string, windowMs int64) int64 {
	key := egressRateLimitKey(egressID, window)
	if !common.RedisEnabled || common.RDB == nil {
		return egressRateLimiter.count(key, windowMs)
	}
	nowMs := time.Now().UnixMilli()
	_ = common.RDB.ZRemRangeByScore(ctx, key, "-inf", strconv.FormatInt(nowMs-windowMs, 10)).Err()
	count, err := common.RDB.ZCard(ctx, key).Result()
	if err != nil {
		return 0
	}
	return count
}

func egressConcurrencyTTL() int64 {
	ttlMs := int64(GetSetting().ConcurrencyCounterTtlSeconds) * int64(time.Second/time.Millisecond)
	if ttlMs <= 0 {
		return DefaultConcurrencyCounterTtlSeconds * int64(time.Second/time.Millisecond)
	}
	return ttlMs
}

func egressConcurrencyKey(egressID string) string {
	return fmt.Sprintf("concurrency:egress:%s", NormalizeEgressNodeID(egressID))
}

func egressRateLimitKey(egressID string, window string) string {
	return fmt.Sprintf("rateLimit:egress:%s:%s", NormalizeEgressNodeID(egressID), window)
}

func parseEgressScriptResult(raw any) (bool, int64, error) {
	items, ok := raw.([]any)
	if !ok || len(items) < 2 {
		return false, 0, fmt.Errorf("invalid redis script result")
	}
	allowed, err := egressScriptInt64(items[0])
	if err != nil {
		return false, 0, err
	}
	current, err := egressScriptInt64(items[1])
	if err != nil {
		return false, 0, err
	}
	return allowed == 1, current, nil
}

func egressScriptInt64(value any) (int64, error) {
	switch v := value.(type) {
	case int64:
		return v, nil
	case int:
		return int64(v), nil
	case string:
		parsed, err := strconv.ParseInt(v, 10, 64)
		return parsed, err
	default:
		return 0, fmt.Errorf("unexpected redis integer type %T", value)
	}
}
