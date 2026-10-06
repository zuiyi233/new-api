// LOCAL-ONLY: channel 级别并发限制(Redis Lua + 内存回退) (3C-3, backup 恢复+适配).
package service

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting"
	"github.com/go-redis/redis/v8"
)

const defaultChannelConcurrencyQueueWaitMs = 30000

var errChannelConcurrencyBusy = errors.New("channel concurrency pool is busy")

var (
	redisAcquireChannelConcurrencyScript = redis.NewScript(`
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
	redisReleaseChannelConcurrencyScript = redis.NewScript(`
local key = KEYS[1]
local request_id = ARGV[1]

redis.call('ZREM', key, request_id)
if redis.call('ZCARD', key) == 0 then
  redis.call('DEL', key)
end
return 1
`)
	redisHeartbeatChannelConcurrencyScript = redis.NewScript(`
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
	channelConcurrencyLimiter = newChannelMemoryConcurrencyLimiter()
)

type ChannelConcurrencySelection struct {
	Channel     *model.Channel
	SelectGroup string
	Priority    int64
	Inflight    int64
	release     func()
}

func (s *ChannelConcurrencySelection) Release() {
	if s == nil || s.release == nil {
		return
	}
	s.release()
	s.release = nil
}

type channelMemoryConcurrencyLimiter struct {
	mu    sync.Mutex
	slots map[string]map[string]int64
}

func newChannelMemoryConcurrencyLimiter() *channelMemoryConcurrencyLimiter {
	return &channelMemoryConcurrencyLimiter{slots: make(map[string]map[string]int64)}
}

func (m *channelMemoryConcurrencyLimiter) acquire(key string, requestID string, limit int, ttlMs int64) (bool, int64) {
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

func (m *channelMemoryConcurrencyLimiter) release(key string, requestID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if userSlots, ok := m.slots[key]; ok {
		delete(userSlots, requestID)
		if len(userSlots) == 0 {
			delete(m.slots, key)
		}
	}
}

func (m *channelMemoryConcurrencyLimiter) heartbeat(key string, requestID string, ttlMs int64) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if userSlots, ok := m.slots[key]; ok {
		if _, exists := userSlots[requestID]; exists {
			userSlots[requestID] = time.Now().UnixMilli() + ttlMs
		}
	}
}

func (m *channelMemoryConcurrencyLimiter) count(key string, ttlMs int64) int64 {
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

func CacheGetAvailableSatisfiedChannel(param *RetryParam) (*ChannelConcurrencySelection, error) {
	userGroup := common.GetContextKeyString(param.Ctx, constant.ContextKeyUserGroup)

	if param.TokenGroup != "auto" {
		selection, hasCandidates, err := selectAvailableChannelInGroup(param, param.TokenGroup, param.GetRetry())
		if err != nil || !hasCandidates {
			return selection, err
		}
		return selection, nil
	}

	autoGroups := GetRequestAutoGroups(param.Ctx, userGroup)
	if len(autoGroups) == 0 {
		return nil, errors.New("auto groups is not enabled")
	}
	startGroupIndex := 0
	crossGroupRetry := common.GetContextKeyBool(param.Ctx, constant.ContextKeyTokenCrossGroupRetry)

	if lastGroupIndex, exists := common.GetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex); exists {
		if idx, ok := lastGroupIndex.(int); ok {
			startGroupIndex = idx
		}
	}

	for i := startGroupIndex; i < len(autoGroups); i++ {
		autoGroup := autoGroups[i]
		priorityRetry := param.GetRetry()
		if i > startGroupIndex {
			priorityRetry = 0
		}

		selection, hasCandidates, err := selectAvailableChannelInGroup(param, autoGroup, priorityRetry)
		if err != nil {
			return nil, err
		}
		if !hasCandidates {
			common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i+1)
			common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupRetryIndex, 0)
			param.SetRetry(0)
			continue
		}
		selection.SelectGroup = autoGroup
		common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroup, autoGroup)

		if crossGroupRetry && priorityRetry >= common.RetryTimes {
			common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i+1)
			param.SetRetry(0)
			param.ResetRetryNextTry()
		} else {
			common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i)
		}
		return selection, nil
	}

	return nil, nil
}

func selectAvailableChannelInGroup(param *RetryParam, group string, retry int) (*ChannelConcurrencySelection, bool, error) {
	// LOCAL-ADAPT: 重建基线的 model 层只暴露单渠道选择器(GetRandomSatisfiedChannel),
	// 本地多候选列表(GetSatisfiedChannels)未随基线恢复。并发池在每次轮询时重新随机
	// 选取目标优先级渠道,队列等待期间可自然探索同优先级下的其他渠道。
	filters := GetChannelConstraints(param.Ctx).Filters
	channel, err := model.GetRandomSatisfiedChannel(group, param.ModelName, retry, filters)
	if err != nil {
		return nil, false, err
	}
	if channel == nil {
		return nil, false, nil
	}
	priority := channel.GetPriority()
	candidates := []*model.Channel{channel}

	selection, err := acquireFromChannelPool(param.Ctx.Request.Context(), group, param.ModelName, priority, candidates, nil)
	if err != nil {
		return nil, true, err
	}
	if selection == nil {
		return nil, true, nil
	}
	selection.SelectGroup = group
	selection.Priority = priority
	return selection, true, nil
}

func acquireFromChannelPool(ctx context.Context, group string, modelName string, priority int64, candidates []*model.Channel, excluded map[int]bool) (*ChannelConcurrencySelection, error) {
	requestID := channelConcurrencyRequestID(ctx)
	ttlMs := channelConcurrencyTTL()
	queueWaitMs := maxChannelQueueWaitMs(candidates)

	if selection, err := tryAcquireFromChannelPool(ctx, requestID, ttlMs, group, modelName, priority, candidates, excluded); selection != nil || err != nil {
		return selection, err
	}
	if queueWaitMs <= 0 {
		return nil, errChannelConcurrencyBusy
	}

	deadline := time.Now().Add(time.Duration(queueWaitMs) * time.Millisecond)
	pollInterval := channelConcurrencyPollInterval(queueWaitMs)
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if time.Now().After(deadline) {
			return nil, errChannelConcurrencyBusy
		}
		timer := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return nil, ctx.Err()
		case <-timer.C:
		}
		if selection, err := tryAcquireFromChannelPool(ctx, requestID, ttlMs, group, modelName, priority, candidates, excluded); selection != nil || err != nil {
			return selection, err
		}
	}
}

func tryAcquireFromChannelPool(ctx context.Context, requestID string, ttlMs int64, group string, modelName string, priority int64, candidates []*model.Channel, excluded map[int]bool) (*ChannelConcurrencySelection, error) {
	ordered := weightedChannelOrder(candidates, group, modelName, priority, excluded)
	for _, channel := range ordered {
		setting := channel.GetSetting()
		if setting.MaxConcurrency <= 0 {
			return &ChannelConcurrencySelection{Channel: channel}, nil
		}
		key := channelConcurrencyKey(channel.Id)
		acquired, inflight, err := acquireChannelConcurrencySlot(ctx, key, requestID, setting.MaxConcurrency, ttlMs)
		if err != nil {
			return nil, err
		}
		if acquired {
			stopHeartbeat := make(chan struct{})
			go startChannelConcurrencyHeartbeat(ctx, stopHeartbeat, key, requestID, ttlMs)
			return &ChannelConcurrencySelection{
				Channel:  channel,
				Inflight: inflight,
				release: func() {
					close(stopHeartbeat)
					releaseChannelConcurrencySlot(context.Background(), key, requestID)
				},
			}, nil
		}
	}
	return nil, nil
}

func weightedChannelOrder(candidates []*model.Channel, group string, modelName string, priority int64, excluded map[int]bool) []*model.Channel {
	// LOCAL-ADAPT: 重建基线未恢复 model.SelectWeightedChannelOrder,
	// 仅保留排除过滤后随机洗牌(健康加权排序由调度层负责)。
	remaining := filterPreferredChannels(candidates, excluded)
	rand.Shuffle(len(remaining), func(i, j int) {
		remaining[i], remaining[j] = remaining[j], remaining[i]
	})
	return remaining
}

func filterPreferredChannels(candidates []*model.Channel, excluded map[int]bool) []*model.Channel {
	if len(excluded) == 0 {
		return append([]*model.Channel(nil), candidates...)
	}
	preferred := make([]*model.Channel, 0, len(candidates))
	for _, channel := range candidates {
		if !excluded[channel.Id] {
			preferred = append(preferred, channel)
		}
	}
	if len(preferred) > 0 {
		return preferred
	}
	return append([]*model.Channel(nil), candidates...)
}

func maxChannelQueueWaitMs(candidates []*model.Channel) int {
	waitMs := 0
	for _, channel := range candidates {
		setting := channel.GetSetting()
		if setting.MaxConcurrency <= 0 {
			continue
		}
		candidateWaitMs := setting.ConcurrencyQueueWaitMs
		if candidateWaitMs <= 0 {
			candidateWaitMs = defaultChannelConcurrencyQueueWaitMs
		}
		if candidateWaitMs > waitMs {
			waitMs = candidateWaitMs
		}
	}
	return waitMs
}

func channelConcurrencyRequestID(ctx context.Context) string {
	if ctx == nil {
		return common.GetUUID()
	}
	return common.GetUUID()
}

func channelConcurrencyTTL() int64 {
	ttlMs := int64(setting.ConcurrencyCounterTtlSeconds) * int64(time.Second/time.Millisecond)
	if ttlMs <= 0 {
		return 600 * int64(time.Second/time.Millisecond)
	}
	return ttlMs
}

func channelConcurrencyPollInterval(waitMs int) time.Duration {
	if waitMs <= 0 {
		return 50 * time.Millisecond
	}
	pollMs := waitMs / 20
	if pollMs < 30 {
		pollMs = 30
	}
	if pollMs > 200 {
		pollMs = 200
	}
	return time.Duration(pollMs) * time.Millisecond
}

func channelConcurrencyKey(channelID int) string {
	return fmt.Sprintf("concurrency:channel:%d", channelID)
}

func acquireChannelConcurrencySlot(ctx context.Context, key string, requestID string, limit int, ttlMs int64) (bool, int64, error) {
	if !common.RedisEnabled {
		acquired, inflight := channelConcurrencyLimiter.acquire(key, requestID, limit, ttlMs)
		return acquired, inflight, nil
	}
	nowMs := time.Now().UnixMilli()
	raw, err := redisAcquireChannelConcurrencyScript.Run(ctx, common.RDB, []string{key}, nowMs, ttlMs, limit, requestID).Result()
	if err != nil {
		return false, 0, err
	}
	return parseChannelConcurrencyScriptResult(raw)
}

func releaseChannelConcurrencySlot(ctx context.Context, key string, requestID string) {
	if !common.RedisEnabled {
		channelConcurrencyLimiter.release(key, requestID)
		return
	}
	_, _ = redisReleaseChannelConcurrencyScript.Run(ctx, common.RDB, []string{key}, requestID).Result()
}

func heartbeatChannelConcurrencySlot(ctx context.Context, key string, requestID string, ttlMs int64) error {
	if !common.RedisEnabled {
		channelConcurrencyLimiter.heartbeat(key, requestID, ttlMs)
		return nil
	}
	nowMs := time.Now().UnixMilli()
	_, err := redisHeartbeatChannelConcurrencyScript.Run(ctx, common.RDB, []string{key}, nowMs, ttlMs, requestID).Result()
	return err
}

func startChannelConcurrencyHeartbeat(ctx context.Context, stop <-chan struct{}, key string, requestID string, ttlMs int64) {
	ticker := time.NewTicker(calculateChannelConcurrencyHeartbeatInterval(ttlMs))
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = heartbeatChannelConcurrencySlot(context.Background(), key, requestID, ttlMs)
		}
	}
}

func calculateChannelConcurrencyHeartbeatInterval(ttlMs int64) time.Duration {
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

func parseChannelConcurrencyScriptResult(raw any) (bool, int64, error) {
	items, ok := raw.([]any)
	if !ok || len(items) < 2 {
		return false, 0, fmt.Errorf("invalid redis script result")
	}
	allowed, err := toInt64(items[0])
	if err != nil {
		return false, 0, err
	}
	current, err := toInt64(items[1])
	if err != nil {
		return false, 0, err
	}
	return allowed == 1, current, nil
}

func toInt64(value any) (int64, error) {
	switch v := value.(type) {
	case int64:
		return v, nil
	case int:
		return int64(v), nil
	case string:
		var parsed int64
		_, err := fmt.Sscanf(v, "%d", &parsed)
		return parsed, err
	default:
		return 0, fmt.Errorf("unexpected redis integer type %T", value)
	}
}

func ChannelConcurrencyBusyError(err error) *types.NewAPIError {
	if !errors.Is(err, errChannelConcurrencyBusy) {
		return nil
	}
	return types.NewErrorWithStatusCode(
		err,
		types.ErrorCodeUpstreamRateLimited,
		http.StatusTooManyRequests,
		types.ErrOptionWithSkipRetry(),
	)
}
