package service

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/go-redis/redis/v8"
)

var redisAcquireEgressRateLimitScript = redis.NewScript(`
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

type egressLimitLease struct {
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

func (l *egressLimitLease) Release() {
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

var egressRateLimiter = newEgressMemoryRateLimiter()

func acquireEgressLimits(ctx context.Context, node *model.EgressNode, requestID string) (*egressLimitLease, bool, error) {
	if node == nil {
		return nil, true, nil
	}
	lease := &egressLimitLease{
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
		acquired, inflight, err := acquireChannelConcurrencySlot(ctx, concurrencyKey, requestID, node.MaxConcurrency, ttlMs)
		if err != nil {
			return nil, false, err
		}
		if !acquired {
			return nil, false, nil
		}
		lease.ConcurrencyLimit = node.MaxConcurrency
		lease.ConcurrencyInflight = inflight
		stopHeartbeat := make(chan struct{})
		go startChannelConcurrencyHeartbeat(ctx, stopHeartbeat, concurrencyKey, requestID, ttlMs)
		var stopContextRelease func() bool
		lease.release = func() {
			if stopContextRelease != nil {
				stopContextRelease()
			}
			close(stopHeartbeat)
			releaseChannelConcurrencySlot(context.Background(), concurrencyKey, requestID)
		}
		stopContextRelease = context.AfterFunc(ctx, lease.Release)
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
	return parseChannelConcurrencyScriptResult(raw)
}

func getEgressConcurrencyInflight(ctx context.Context, egressID string) int64 {
	key := egressConcurrencyKey(egressID)
	ttlMs := egressConcurrencyTTL()
	if !common.RedisEnabled || common.RDB == nil {
		return channelConcurrencyLimiter.count(key, ttlMs)
	}
	nowMs := time.Now().UnixMilli()
	_ = common.RDB.ZRemRangeByScore(ctx, key, "-inf", fmt.Sprintf("%d", nowMs-ttlMs)).Err()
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
	_ = common.RDB.ZRemRangeByScore(ctx, key, "-inf", fmt.Sprintf("%d", nowMs-windowMs)).Err()
	count, err := common.RDB.ZCard(ctx, key).Result()
	if err != nil {
		return 0
	}
	return count
}

func egressConcurrencyTTL() int64 {
	ttlMs := int64(setting.ConcurrencyCounterTtlSeconds) * int64(time.Second/time.Millisecond)
	if ttlMs <= 0 {
		return 600 * int64(time.Second/time.Millisecond)
	}
	return ttlMs
}

func egressConcurrencyKey(egressID string) string {
	return fmt.Sprintf("concurrency:egress:%s", model.NormalizeEgressNodeID(egressID))
}

func egressRateLimitKey(egressID string, window string) string {
	return fmt.Sprintf("rateLimit:egress:%s:%s", model.NormalizeEgressNodeID(egressID), window)
}
