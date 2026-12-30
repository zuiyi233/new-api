package channelpolicy

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	// ChannelCooldownWholeChannel is the key index used for whole-channel
	// cooldowns and for every single-key channel.
	ChannelCooldownWholeChannel = -1

	channelCooldownRedisKey      = "channel:cooldown"
	channelCooldownRedisTTL      = time.Hour
	channelCooldownRefreshPeriod = time.Second
	// channelCooldownReadTimeout bounds how long a refresh may stall channel
	// selection when Redis is unreachable.
	channelCooldownReadTimeout  = 100 * time.Millisecond
	channelCooldownWriteTimeout = 2 * time.Second
)

type runtimePolicy struct {
	raw                 ChannelPolicy
	schedule            *ChannelSchedule
	peakSkip            map[string]struct{}
	cooldownSeconds     *int
	disableAutoBanOn429 bool
}

func (p *runtimePolicy) peakSkips(modelName string) bool {
	if p == nil || len(p.peakSkip) == 0 {
		return false
	}
	if _, ok := p.peakSkip[modelName]; ok {
		return true
	}
	normalized := ratio_setting.RoutingMatchModelName(modelName)
	if normalized == "" || normalized == modelName {
		return false
	}
	_, ok := p.peakSkip[normalized]
	return ok
}

type channelMetadata struct {
	isMultiKey bool
	keyCount   int
	statusList map[int]int
}

func (m channelMetadata) keyEnabled(index int) bool {
	if m.statusList == nil {
		return true
	}
	status, ok := m.statusList[index]
	return !ok || status == common.ChannelStatusEnabled
}

type policyCacheSnapshot struct {
	policies map[int]*runtimePolicy
	channels map[int]channelMetadata
}

var (
	policyCache         atomic.Pointer[policyCacheSnapshot]
	emptyPolicySnapshot = &policyCacheSnapshot{policies: map[int]*runtimePolicy{}, channels: map[int]channelMetadata{}}
)

type channelMetadataRow struct {
	Id          int            `gorm:"column:id"`
	ChannelInfo sql.NullString `gorm:"column:channel_info"`
}

type channelInfoJSON struct {
	IsMultiKey         bool        `json:"is_multi_key"`
	MultiKeySize       int         `json:"multi_key_size"`
	MultiKeyStatusList map[int]int `json:"multi_key_status_list"`
}

// reloadChannelPolicySync is the node sync topic callback: it refreshes the
// peak setting and the policy cache from the database without holding any
// cache locks across the reload.
func reloadChannelPolicySync(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	peakErr := ReloadPeakSettingFromDatabase(ctx)
	policyErr := RefreshPolicyCache(ctx)
	RefreshCooldownCacheFromRedis()
	return errors.Join(peakErr, policyErr)
}

// RefreshPolicyCache reloads ext_channel_policy and lightweight channel
// metadata into the in-process snapshot. Policy rows are authoritative; a
// metadata read failure logs and falls back to empty metadata (non-multi-key).
func RefreshPolicyCache(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	db := model.DB
	if db == nil {
		return errors.New("database is not initialized")
	}
	policies, err := loadRuntimePolicies(ctx, db)
	if err != nil {
		return err
	}
	channels, err := loadChannelMetadata(ctx, db)
	if err != nil {
		common.SysError(common.LogText("channelpolicy: channel metadata cache load failed, using empty metadata: %s", err.Error()))
		channels = map[int]channelMetadata{}
	}
	policyCache.Store(&policyCacheSnapshot{policies: policies, channels: channels})
	return nil
}

func loadRuntimePolicies(ctx context.Context, db *gorm.DB) (map[int]*runtimePolicy, error) {
	var rows []ChannelPolicy
	if err := db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("load %s: %w", ChannelPolicyTableName, err)
	}
	out := make(map[int]*runtimePolicy, len(rows))
	for i := range rows {
		out[rows[i].ChannelId] = buildRuntimePolicy(rows[i])
	}
	return out, nil
}

func loadChannelMetadata(ctx context.Context, db *gorm.DB) (map[int]channelMetadata, error) {
	var rows []channelMetadataRow
	if err := db.WithContext(ctx).Table("channels").Select("id, channel_info").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("load channel metadata: %w", err)
	}
	out := make(map[int]channelMetadata, len(rows))
	for _, row := range rows {
		meta := channelMetadata{}
		if row.ChannelInfo.Valid && strings.TrimSpace(row.ChannelInfo.String) != "" {
			var info channelInfoJSON
			if err := common.UnmarshalJsonStr(row.ChannelInfo.String, &info); err != nil {
				common.SysError(common.LogText("channelpolicy: invalid channel_info for channel #%d: %s", row.Id, err.Error()))
			} else {
				meta.isMultiKey = info.IsMultiKey
				meta.keyCount = info.MultiKeySize
				meta.statusList = info.MultiKeyStatusList
				if meta.keyCount <= 0 {
					for index := range meta.statusList {
						if index+1 > meta.keyCount {
							meta.keyCount = index + 1
						}
					}
				}
			}
		}
		out[row.Id] = meta
	}
	return out, nil
}

func buildRuntimePolicy(policy ChannelPolicy) *runtimePolicy {
	runtime := &runtimePolicy{raw: policy, disableAutoBanOn429: policy.DisableAutoBanOn429}
	if policy.CooldownSeconds != nil {
		value := *policy.CooldownSeconds
		runtime.cooldownSeconds = &value
	}
	if policy.ScheduleEnabled {
		windows := unmarshalScheduleWindows(policy.ScheduleWindows)
		if len(windows) > 0 {
			runtime.schedule = &ChannelSchedule{
				Enabled:  true,
				Timezone: strings.TrimSpace(policy.ScheduleTimezone),
				Windows:  windows,
			}
		}
	}
	names := unmarshalStringList(policy.PeakSkipModels)
	if len(names) > 0 {
		runtime.peakSkip = make(map[string]struct{}, len(names))
		for _, name := range names {
			if name = strings.TrimSpace(name); name != "" {
				runtime.peakSkip[name] = struct{}{}
			}
		}
	}
	return runtime
}

func currentPolicySnapshot() *policyCacheSnapshot {
	if snapshot := policyCache.Load(); snapshot != nil {
		return snapshot
	}
	return emptyPolicySnapshot
}

func policyForChannel(channelID int) *runtimePolicy {
	return currentPolicySnapshot().policies[channelID]
}

// LookupChannelPolicy returns the cached policy row for a channel. The second
// result is false when the channel has no ext row; callers apply their own
// defaults for absent rows.
func LookupChannelPolicy(channelID int) (ChannelPolicy, bool) {
	policy := policyForChannel(channelID)
	if policy == nil {
		return ChannelPolicy{}, false
	}
	return policy.raw, true
}

// LocalCandidateFilter applies channel availability, peak skip and short
// cooldown rules to a candidate channel ID list. The input slice is never
// mutated. Schedule and peak skip are hard constraints; cooldown is a health
// preference that falls back to the scheduled list when every candidate cools.
func LocalCandidateFilter(ids []int, modelName string, now time.Time) []int {
	if len(ids) == 0 {
		return ids
	}
	snapshot := currentPolicySnapshot()
	peakNow := IsPeakAt(now)
	scheduled := make([]int, 0, len(ids))
	for _, id := range ids {
		policy := snapshot.policies[id]
		if policy != nil {
			if policy.schedule != nil && !policy.schedule.AllowsAt(now) {
				continue
			}
			if peakNow && policy.peakSkips(modelName) {
				continue
			}
		}
		scheduled = append(scheduled, id)
	}
	if len(scheduled) == 0 {
		return scheduled
	}
	healthy := make([]int, 0, len(scheduled))
	for _, id := range scheduled {
		meta, ok := snapshot.channels[id]
		if channelCoolingDown(id, meta, ok) {
			continue
		}
		healthy = append(healthy, id)
	}
	if len(healthy) == 0 {
		return scheduled
	}
	return healthy
}

func channelCoolingDown(channelID int, meta channelMetadata, hasMeta bool) bool {
	if ChannelKeyCooldownRemaining(channelID, ChannelCooldownWholeChannel) > 0 {
		return true
	}
	if !hasMeta || !meta.isMultiKey || meta.keyCount <= 0 {
		return false
	}
	cooling := false
	for index := range meta.keyCount {
		if !meta.keyEnabled(index) {
			continue
		}
		if ChannelKeyCooldownRemaining(channelID, index) == 0 {
			return false
		}
		cooling = true
	}
	return cooling
}

var channelCooldownTriggerStatuses = map[int]struct{}{
	http.StatusTooManyRequests:     {},
	http.StatusInternalServerError: {},
	http.StatusBadGateway:          {},
	http.StatusServiceUnavailable:  {},
	http.StatusGatewayTimeout:      {},
}

var quotaExhaustionErrorTypes = map[string]struct{}{
	"insufficient_quota":         {},
	"quota_exceeded":             {},
	"billing_error":              {},
	"billing_hard_limit_reached": {},
	"quota_exhausted":            {},
}

// LocalChannelErrorHook applies the per-channel 429 auto-ban exemption and arms
// the short cooldown after a transient upstream failure.
func LocalChannelErrorHook(c *gin.Context, channelError *relaytypes.ChannelError, err *relaytypes.NewAPIError) {
	if channelError == nil || err == nil {
		return
	}
	policy := policyForChannel(channelError.ChannelId)
	if err.StatusCode == http.StatusTooManyRequests && policy != nil && policy.disableAutoBanOn429 {
		channelError.AutoBan = false
	}
	if !shouldCooldownChannel(c, err) {
		return
	}
	seconds := DefaultChannelCooldownSeconds
	if policy != nil && policy.cooldownSeconds != nil {
		seconds = *policy.cooldownSeconds
	}
	if seconds <= 0 {
		return
	}
	keyIndex := ChannelCooldownWholeChannel
	if c != nil && common.GetContextKeyBool(c, constant.ContextKeyChannelIsMultiKey) {
		keyIndex = common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex)
	}
	var upstreamURLs []string
	if c != nil {
		upstreamURLs = common.UpstreamAddresses(c)
	}
	reason := err.MaskSensitiveErrorWithStatusCode(upstreamURLs...)
	MarkChannelCooldown(channelError.ChannelId, keyIndex, seconds, reason)
}

func shouldCooldownChannel(c *gin.Context, err *relaytypes.NewAPIError) bool {
	if err == nil {
		return false
	}
	if c != nil && c.Request != nil && c.Request.Context().Err() != nil {
		return false
	}
	if relaytypes.IsChannelError(err) {
		return false
	}
	if isQuotaExhaustionError(err) {
		return false
	}
	if _, triggers := channelCooldownTriggerStatuses[err.StatusCode]; triggers {
		return true
	}
	return err.GetErrorCode() == relaytypes.ErrorCodeDoRequestFailed
}

func isQuotaExhaustionError(err *relaytypes.NewAPIError) bool {
	if err == nil {
		return false
	}
	openAIError := err.ToOpenAIError()
	errorType := strings.ToLower(strings.TrimSpace(openAIError.Type))
	if _, exhausted := quotaExhaustionErrorTypes[errorType]; exhausted {
		return true
	}
	errorCode := normalizeErrorCodeText(openAIError.Code)
	if _, exhausted := quotaExhaustionErrorTypes[errorCode]; !exhausted {
		return false
	}
	return !isRateLimitErrorType(errorType)
}

func normalizeErrorCodeText(code any) string {
	if code == nil {
		return ""
	}
	if text, ok := code.(string); ok {
		return strings.ToLower(strings.TrimSpace(text))
	}
	return strings.ToLower(strings.TrimSpace(fmt.Sprint(code)))
}

func isRateLimitErrorType(errorType string) bool {
	return strings.Contains(errorType, "rate_limit") ||
		strings.Contains(errorType, "rate_limited") ||
		strings.Contains(errorType, "too_many_requests") ||
		strings.Contains(errorType, "cooldown")
}

type channelCooldownMark struct {
	until    int64
	markedAt int64
}

type channelCooldownStore struct {
	mu       sync.RWMutex
	marks    map[string]channelCooldownMark
	syncedAt time.Time
}

var channelCooldowns = &channelCooldownStore{marks: make(map[string]channelCooldownMark)}

func channelCooldownField(channelID int, keyIndex int) string {
	return fmt.Sprintf("%d:%d", channelID, keyIndex)
}

func channelCooldownClearField(channelID int) string {
	return fmt.Sprintf("clear:%d", channelID)
}

func parseChannelCooldownClearField(field string) (int, bool) {
	raw, ok := strings.CutPrefix(field, "clear:")
	if !ok {
		return 0, false
	}
	channelID, err := strconv.Atoi(raw)
	return channelID, err == nil && channelID > 0
}

func channelIDFromCooldownField(field string) (int, bool) {
	raw, _, ok := strings.Cut(field, ":")
	if !ok {
		return 0, false
	}
	channelID, err := strconv.Atoi(raw)
	return channelID, err == nil && channelID > 0
}

func encodeChannelCooldownValue(mark channelCooldownMark) string {
	return fmt.Sprintf("%d|%d", mark.markedAt, mark.until)
}

func parseChannelCooldownValue(raw string) (channelCooldownMark, bool) {
	raw = strings.TrimSpace(raw)
	if markedAtRaw, untilRaw, ok := strings.Cut(raw, "|"); ok {
		markedAt, markedErr := strconv.ParseInt(markedAtRaw, 10, 64)
		until, untilErr := strconv.ParseInt(untilRaw, 10, 64)
		if markedErr != nil || untilErr != nil {
			return channelCooldownMark{}, false
		}
		return channelCooldownMark{until: until, markedAt: markedAt}, true
	}
	until, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return channelCooldownMark{}, false
	}
	return channelCooldownMark{until: until}, true
}

// MarkChannelCooldown puts one channel — or, for a multi-key channel, one key —
// into a short cooldown. seconds <= 0 is a no-op.
func MarkChannelCooldown(channelID int, keyIndex int, seconds int, reason string) {
	if channelID <= 0 || seconds <= 0 {
		return
	}
	now := time.Now()
	until := now.Add(time.Duration(seconds) * time.Second).Unix()
	mark := channelCooldownMark{until: until, markedAt: now.UnixNano()}
	field := channelCooldownField(channelID, keyIndex)

	channelCooldowns.mu.Lock()
	channelCooldowns.marks[field] = mark
	channelCooldowns.mu.Unlock()

	scope := "channel"
	if keyIndex >= 0 {
		scope = fmt.Sprintf("key %d", keyIndex)
	}
	logger.LogInfo(nil, common.LogText("channel cooldown armed: channel #%d %s for %ds (%s)", channelID, scope, seconds, common.LocalLogPreview(reason)))

	// The local map is authoritative for this process and updates
	// synchronously so the retry that follows an error already sees it. Redis
	// only propagates the mark to the other nodes.
	if common.RedisEnabled && common.RDB != nil {
		gopool.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), channelCooldownWriteTimeout)
			defer cancel()
			key := channelCooldownRedisKey
			if err := common.RDB.HSet(ctx, key, field, encodeChannelCooldownValue(mark)).Err(); err != nil {
				logger.LogError(nil, common.LogText("failed to persist channel cooldown (channel #%d, key %d): %s", channelID, keyIndex, err.Error()))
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

	channelCooldowns.mu.RLock()
	until := channelCooldowns.marks[field].until
	needsRefresh := common.RedisEnabled && common.RDB != nil &&
		time.Since(channelCooldowns.syncedAt) >= channelCooldownRefreshPeriod
	channelCooldowns.mu.RUnlock()
	if !needsRefresh {
		return remainingUntil(until)
	}

	channelCooldowns.mu.Lock()
	channelCooldowns.refreshLocked()
	until = channelCooldowns.marks[field].until
	channelCooldowns.mu.Unlock()
	return remainingUntil(until)
}

// ClearChannelCooldown removes every cooldown mark of a channel.
func ClearChannelCooldown(channelID int) {
	if channelID <= 0 {
		return
	}
	prefix := fmt.Sprintf("%d:", channelID)
	clearedAt := time.Now().UnixNano()

	channelCooldowns.mu.Lock()
	for field := range channelCooldowns.marks {
		if strings.HasPrefix(field, prefix) {
			delete(channelCooldowns.marks, field)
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
				logger.LogError(nil, common.LogText("failed to read channel cooldowns for clear (channel #%d): %s", channelID, err.Error()))
				return
			}
			stale := make([]string, 0, len(fields))
			for _, field := range fields {
				if strings.HasPrefix(field, prefix) {
					stale = append(stale, field)
				}
			}
			if len(stale) > 0 {
				if err := common.RDB.HDel(ctx, key, stale...).Err(); err != nil {
					logger.LogError(nil, common.LogText("failed to clear channel cooldowns (channel #%d): %s", channelID, err.Error()))
					return
				}
			}
			if err := common.RDB.HSet(ctx, key, channelCooldownClearField(channelID), strconv.FormatInt(clearedAt, 10)).Err(); err != nil {
				logger.LogError(nil, common.LogText("failed to persist channel cooldown clear marker (channel #%d): %s", channelID, err.Error()))
				return
			}
			_ = common.RDB.Expire(ctx, key, channelCooldownRedisTTL).Err()
		})
	}
	if model.DB != nil {
		model.BumpSyncTopic(ChannelPolicySyncTopic)
	}
}

// ResetForTest clears every cooldown mark. Test-only.
func ResetForTest() {
	channelCooldowns.mu.Lock()
	channelCooldowns.marks = make(map[string]channelCooldownMark)
	channelCooldowns.syncedAt = time.Time{}
	channelCooldowns.mu.Unlock()
}

// ResetPolicyCacheForTest clears the published policy and metadata snapshot.
// Test-only.
func ResetPolicyCacheForTest() {
	policyCache.Store(emptyPolicySnapshot)
}

// RefreshCooldownCacheFromRedis forces a cooldown cache reload from Redis.
// The node sync callback calls it after a remote clear or policy change so
// clear markers apply immediately instead of on the next selection refresh.
func RefreshCooldownCacheFromRedis() {
	if !common.RedisEnabled || common.RDB == nil {
		return
	}
	channelCooldowns.mu.Lock()
	channelCooldowns.syncedAt = time.Time{}
	channelCooldowns.refreshLocked()
	channelCooldowns.mu.Unlock()
}

// refreshLocked merges the Redis snapshot into the local map. A clear marker
// removes local/remote marks created before the clear while preserving marks
// created afterwards. Callers hold mu.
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

	markers := make(map[int]int64)
	for field, raw := range values {
		channelID, ok := parseChannelCooldownClearField(field)
		if !ok {
			continue
		}
		clearedAt, parseErr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if parseErr == nil && clearedAt > markers[channelID] {
			markers[channelID] = clearedAt
		}
	}

	now := time.Now().Unix()
	next := make(map[string]channelCooldownMark, len(values)+len(s.marks))
	for field, mark := range s.marks {
		if mark.until <= now {
			continue
		}
		channelID, ok := channelIDFromCooldownField(field)
		if !ok {
			continue
		}
		if clearedAt, cleared := markers[channelID]; cleared && mark.markedAt <= clearedAt {
			continue
		}
		next[field] = mark
	}
	for field, raw := range values {
		if _, isMarker := parseChannelCooldownClearField(field); isMarker {
			continue
		}
		channelID, ok := channelIDFromCooldownField(field)
		if !ok {
			continue
		}
		mark, parseOK := parseChannelCooldownValue(raw)
		if !parseOK || mark.until <= now {
			continue
		}
		if clearedAt, cleared := markers[channelID]; cleared && mark.markedAt <= clearedAt {
			continue
		}
		if existing, exists := next[field]; !exists || mark.until > existing.until {
			next[field] = mark
		}
	}
	s.marks = next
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
