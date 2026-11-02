// LOCAL-ONLY: 渠道短冷却（渠道级 / 多 key 按 key）本地增量。
package model

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"

	"github.com/bytedance/gopkg/util/gopool"
)

const (
	// ChannelCooldownWholeChannel is the key index used for whole-channel
	// cooldowns and for every single-key channel.
	ChannelCooldownWholeChannel = -1

	channelCooldownRedisKey      = "channel:cooldown"
	channelCooldownRedisTTL      = time.Hour
	channelCooldownRefreshPeriod = time.Second
	// channelCooldownReadTimeout bounds how long the refresh may stall channel
	// selection when Redis is unreachable.
	channelCooldownReadTimeout  = 100 * time.Millisecond
	channelCooldownWriteTimeout = 2 * time.Second
)

// channelCooldownStore keeps the cooldown deadlines this process knows about.
// Reads are served from memory; when Redis is enabled the store refreshes its
// snapshot at most once per second so a failure observed by one node stops the
// others from selecting the same channel or key.
type channelCooldownStore struct {
	mu       sync.RWMutex
	until    map[string]int64
	syncedAt time.Time
}

var channelCooldowns = &channelCooldownStore{until: make(map[string]int64)}

func channelCooldownField(channelID int, keyIndex int) string {
	return fmt.Sprintf("%d:%d", channelID, keyIndex)
}

// MarkChannelCooldown puts one channel — or, for a multi-key channel, one key —
// into a short cooldown. seconds <= 0 is a no-op so callers can pass through a
// configured duration of zero to disable the behaviour per channel.
func MarkChannelCooldown(channelID int, keyIndex int, seconds int, reason string) {
	if channelID <= 0 || seconds <= 0 {
		return
	}
	until := time.Now().Add(time.Duration(seconds) * time.Second).Unix()
	field := channelCooldownField(channelID, keyIndex)

	channelCooldowns.mu.Lock()
	channelCooldowns.until[field] = until
	channelCooldowns.mu.Unlock()

	scope := "channel"
	if keyIndex >= 0 {
		scope = fmt.Sprintf("key %d", keyIndex)
	}
	logger.LogInfo(nil, fmt.Sprintf("channel cooldown armed: channel #%d %s for %ds (%s)", channelID, scope, seconds, common.LocalLogPreview(reason)))

	// The local map above is authoritative for this process and is updated
	// synchronously so the retry that follows an error already sees it. The
	// Redis write only propagates the mark to the other nodes.
	if common.RedisEnabled && common.RDB != nil {
		gopool.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), channelCooldownWriteTimeout)
			defer cancel()
			key := channelCooldownRedisKey
			if err := common.RDB.HSet(ctx, key, field, until).Err(); err != nil {
				logger.LogError(nil, fmt.Sprintf("failed to persist channel cooldown (channel #%d, key %d): %s", channelID, keyIndex, err.Error()))
				return
			}
			_ = common.RDB.Expire(ctx, key, channelCooldownRedisTTL).Err()
		})
	}
}

// ChannelKeyCooldownRemaining returns how long the given channel/key stays
// cooling down. Zero means it may be used.
func ChannelKeyCooldownRemaining(channelID int, keyIndex int) time.Duration {
	if channelID <= 0 {
		return 0
	}
	field := channelCooldownField(channelID, keyIndex)

	// Selection asks this for every candidate, so the common path takes only the
	// read lock; the Redis refresh runs at most once per period on the slow path
	// and is bounded by channelCooldownReadTimeout.
	channelCooldowns.mu.RLock()
	until := channelCooldowns.until[field]
	needsRefresh := common.RedisEnabled && common.RDB != nil &&
		time.Since(channelCooldowns.syncedAt) >= channelCooldownRefreshPeriod
	channelCooldowns.mu.RUnlock()
	if !needsRefresh {
		return remainingUntil(until)
	}

	channelCooldowns.mu.Lock()
	channelCooldowns.refreshLocked()
	until = channelCooldowns.until[field]
	channelCooldowns.mu.Unlock()
	return remainingUntil(until)
}

// ChannelCooldownRemaining reports how long the channel stays unusable.
// Zero means at least one usable key exists. A whole-channel mark wins; for a
// multi-key channel the cooldown ends as soon as any enabled key is usable.
func ChannelCooldownRemaining(channel *Channel) time.Duration {
	if channel == nil {
		return 0
	}
	if whole := ChannelKeyCooldownRemaining(channel.Id, ChannelCooldownWholeChannel); whole > 0 {
		return whole
	}
	if !channel.ChannelInfo.IsMultiKey {
		return 0
	}

	keys := channel.GetKeys()
	if len(keys) == 0 {
		return 0
	}
	statusList := channel.ChannelInfo.MultiKeyStatusList
	var soonest time.Duration
	for index := range keys {
		if statusList != nil {
			if status, ok := statusList[index]; ok && status != common.ChannelStatusEnabled {
				continue
			}
		}
		remaining := ChannelKeyCooldownRemaining(channel.Id, index)
		if remaining == 0 {
			return 0
		}
		if soonest == 0 || remaining < soonest {
			soonest = remaining
		}
	}
	return soonest
}

// ChannelCoolingDown is the boolean form used by channel selection.
func ChannelCoolingDown(channel *Channel) bool {
	return ChannelCooldownRemaining(channel) > 0
}

// ClearChannelCooldown removes every cooldown mark of a channel. It is used
// when an administrator (or the recovery task) re-enables a channel: the
// operator's decision to bring it back must not be delayed by a stale window.
func ClearChannelCooldown(channelID int) {
	if channelID <= 0 {
		return
	}
	prefix := fmt.Sprintf("%d:", channelID)

	channelCooldowns.mu.Lock()
	for field := range channelCooldowns.until {
		if strings.HasPrefix(field, prefix) {
			delete(channelCooldowns.until, field)
		}
	}
	channelCooldowns.mu.Unlock()

	if common.RedisEnabled && common.RDB != nil {
		gopool.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), channelCooldownWriteTimeout)
			defer cancel()
			key := channelCooldownRedisKey
			fields, err := common.RDB.HKeys(ctx, key).Result()
			if err != nil {
				return
			}
			stale := make([]string, 0, len(fields))
			for _, field := range fields {
				if strings.HasPrefix(field, prefix) {
					stale = append(stale, field)
				}
			}
			if len(stale) > 0 {
				_ = common.RDB.HDel(ctx, key, stale...).Err()
			}
		})
	}
}

// ResetChannelCooldownsForTest clears every cooldown. Test-only.
func ResetChannelCooldownsForTest() {
	channelCooldowns.mu.Lock()
	channelCooldowns.until = make(map[string]int64)
	channelCooldowns.syncedAt = time.Time{}
	channelCooldowns.mu.Unlock()
}

// refreshLocked merges the Redis snapshot into the local map. Callers hold mu.
// Local deadlines always survive: the merge keeps the later of the two values
// so a refresh cannot undo a mark written after the snapshot was read.
func (s *channelCooldownStore) refreshLocked() {
	if !common.RedisEnabled || common.RDB == nil {
		return
	}
	if time.Since(s.syncedAt) < channelCooldownRefreshPeriod {
		return
	}
	s.syncedAt = time.Now()

	ctx, cancel := context.WithTimeout(context.Background(), channelCooldownReadTimeout)
	defer cancel()
	values, err := common.RDB.HGetAll(ctx, channelCooldownRedisKey).Result()
	if err != nil {
		return
	}

	now := time.Now().Unix()
	next := make(map[string]int64, len(values)+len(s.until))
	for field, until := range s.until {
		if until > now {
			next[field] = until
		}
	}
	for field, raw := range values {
		until, convErr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if convErr != nil || until <= now {
			continue
		}
		if until > next[field] {
			next[field] = until
		}
	}
	s.until = next
}

func remainingUntil(until int64) time.Duration {
	if until <= 0 {
		return 0
	}
	remaining := time.Until(time.Unix(until, 0))
	if remaining <= 0 {
		return 0
	}
	return remaining
}
