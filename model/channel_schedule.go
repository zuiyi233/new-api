// LOCAL-ONLY: 渠道可用时段（按星期 + 时段路由）与高峰跳过（按模型）本地增量。
package model

import (
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/peak_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

// channelRoutingRule is the parsed routing-relevant part of a channel's
// settings JSON. Both fields are optional; a channel with neither takes part in
// no time based filtering at all.
type channelRoutingRule struct {
	schedule *dto.ChannelSchedule
	// peakSkip lists model names the channel refuses to serve during peak.
	// A set is used because selection probes it for every candidate.
	peakSkip map[string]struct{}
}

// channel2rule caches parsed rules so channel selection does not re-unmarshal
// the settings JSON for every candidate. It has its own lock because selection
// reads it from goroutines that do not hold channelSyncLock (database mode and
// the affinity path).
var (
	ruleCacheMu  sync.RWMutex
	channel2rule map[int]*channelRoutingRule
)

// ChannelScheduleAllows reports whether the channel may serve traffic at now,
// ignoring the request's model. Prefer ChannelAllowsModelAt on the selection
// path: this one cannot see peak skip rules.
func ChannelScheduleAllows(channel *Channel, now time.Time) bool {
	if channel == nil {
		return false
	}
	rule := channelRoutingRuleOf(channel)
	if rule == nil {
		return true
	}
	return rule.schedule.AllowsAt(now)
}

// ChannelAllowsModelAt is the single routing predicate for time based channel
// filtering. It combines the whole-channel availability schedule with the
// per-model peak skip list:
//
//   - a channel closed by its schedule is out of rotation for every model;
//   - a channel whose peak skip list contains modelName is out of rotation for
//     that model while the configured peak window is active;
//   - everything else is eligible.
//
// The check is a hard constraint: when every candidate is filtered out the
// caller must report no available channel rather than fall back to an excluded
// one.
func ChannelAllowsModelAt(channel *Channel, modelName string, now time.Time) bool {
	if channel == nil {
		return false
	}
	return channelAllowsModelWithPeak(channel, modelName, now, peak_setting.IsPeakAt(now))
}

// channelAllowsModelWithPeak is ChannelAllowsModelAt with the peak verdict
// resolved by the caller, so filtering a candidate list evaluates the peak
// window once instead of once per candidate.
func channelAllowsModelWithPeak(channel *Channel, modelName string, now time.Time, peakNow bool) bool {
	if channel == nil {
		return false
	}
	rule := channelRoutingRuleOf(channel)
	if rule == nil {
		return true
	}
	if !rule.schedule.AllowsAt(now) {
		return false
	}
	if !peakNow || len(rule.peakSkip) == 0 {
		return true
	}
	if _, skipped := rule.peakSkip[modelName]; skipped {
		return false
	}
	// The skip list holds ability model names, but a caller may pass the name the
	// client asked for, which can carry a routing modifier (thinking suffix,
	// gizmo alias, vendor prefix). Normalize once so the cache path, the database
	// path and the affinity check all reach the same verdict.
	if normalized := ratio_setting.RoutingMatchModelName(modelName); normalized != "" && normalized != modelName {
		_, skipped := rule.peakSkip[normalized]
		return !skipped
	}
	return true
}

// channelRoutingRuleOf resolves a channel's parsed rule, filling the cache
// lazily so the database path and channels saved while the cache was cold still
// get the right answer. Parsing happens outside the lock.
func channelRoutingRuleOf(channel *Channel) *channelRoutingRule {
	ruleCacheMu.RLock()
	cached, ok := channel2rule[channel.Id]
	ruleCacheMu.RUnlock()
	if ok {
		return cached
	}
	parsed := parseChannelRoutingRule(channel)
	ruleCacheMu.Lock()
	if channel2rule == nil {
		channel2rule = make(map[int]*channelRoutingRule)
	}
	// Cache the negative result too: a channel whose settings JSON carries a
	// disabled schedule would otherwise be re-parsed per request.
	channel2rule[channel.Id] = parsed
	ruleCacheMu.Unlock()
	return parsed
}

// channelMayCarryRoutingRule is the cheap pre-check that keeps the cache sync
// from unmarshalling settings JSON for every channel.
func channelMayCarryRoutingRule(channel *Channel) bool {
	if channel == nil || channel.Setting == nil {
		return false
	}
	setting := *channel.Setting
	return strings.Contains(setting, `"schedule"`) || strings.Contains(setting, `"peak_skip_models"`)
}

// parseChannelRoutingRule builds the cached rule from a channel's settings. It
// returns nil when the channel has nothing time based to enforce.
func parseChannelRoutingRule(channel *Channel) *channelRoutingRule {
	if !channelMayCarryRoutingRule(channel) {
		return nil
	}
	setting := channel.GetSetting()
	rule := &channelRoutingRule{}
	if setting.Schedule != nil && setting.Schedule.Enabled {
		rule.schedule = setting.Schedule
	}
	if len(setting.PeakSkipModels) > 0 {
		rule.peakSkip = make(map[string]struct{}, len(setting.PeakSkipModels))
		for _, name := range setting.PeakSkipModels {
			if name = strings.TrimSpace(name); name != "" {
				rule.peakSkip[name] = struct{}{}
			}
		}
	}
	if rule.schedule == nil && len(rule.peakSkip) == 0 {
		return nil
	}
	return rule
}

// refreshChannelRoutingRuleCacheLocked rebuilds the parsed rule index.
// Callers hold channelSyncLock for writing.
func refreshChannelRoutingRuleCacheLocked(channels map[int]*Channel) {
	rules := make(map[int]*channelRoutingRule)
	for id, channel := range channels {
		if rule := parseChannelRoutingRule(channel); rule != nil {
			rules[id] = rule
		}
	}
	ruleCacheMu.Lock()
	channel2rule = rules
	ruleCacheMu.Unlock()
}

// setChannelRoutingRuleLocked updates one entry after a channel save.
// Callers hold channelSyncLock for writing.
func setChannelRoutingRuleLocked(channel *Channel) {
	if channel == nil {
		return
	}
	rule := parseChannelRoutingRule(channel)
	ruleCacheMu.Lock()
	defer ruleCacheMu.Unlock()
	if channel2rule == nil {
		channel2rule = make(map[int]*channelRoutingRule)
	}
	if rule == nil {
		delete(channel2rule, channel.Id)
		return
	}
	channel2rule[channel.Id] = rule
}
