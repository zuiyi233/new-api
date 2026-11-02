// LOCAL-ONLY: 渠道可用时段（按星期 + 时段路由）本地增量。
package model

import (
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/relaykit/dto"
)

// channel2schedule caches parsed availability schedules so channel selection
// does not re-unmarshal the settings JSON for every candidate. It has its own
// lock because selection reads it from goroutines that do not hold
// channelSyncLock (database mode and the affinity path).
var (
	scheduleCacheMu  sync.RWMutex
	channel2schedule map[int]*dto.ChannelSchedule
)

// ChannelScheduleAllows reports whether the channel may serve traffic at now.
// A channel without an enabled schedule, or with an enabled schedule that has
// no windows, is always allowed: a half-configured schedule must never take a
// channel out of service.
func ChannelScheduleAllows(channel *Channel, now time.Time) bool {
	if channel == nil {
		return false
	}
	return scheduleAllows(channelScheduleOf(channel), now)
}

// channelScheduleOf resolves a channel's parsed schedule, filling the cache
// lazily so the database path and channels saved while the cache was cold still
// get the right answer. Parsing happens outside the lock.
func channelScheduleOf(channel *Channel) *dto.ChannelSchedule {
	scheduleCacheMu.RLock()
	cached, ok := channel2schedule[channel.Id]
	scheduleCacheMu.RUnlock()
	if ok {
		return cached
	}
	if !channelMayCarrySchedule(channel) {
		return nil
	}
	parsed := channel.GetSetting().Schedule
	if parsed == nil || !parsed.Enabled {
		// Cache the negative result too: a channel whose settings JSON still
		// carries a disabled schedule would otherwise be re-parsed per request.
		parsed = nil
	}
	scheduleCacheMu.Lock()
	if channel2schedule == nil {
		channel2schedule = make(map[int]*dto.ChannelSchedule)
	}
	channel2schedule[channel.Id] = parsed
	scheduleCacheMu.Unlock()
	return parsed
}

// channelMayCarrySchedule is the cheap pre-check that keeps the channel cache
// sync from unmarshalling settings JSON for every channel.
func channelMayCarrySchedule(channel *Channel) bool {
	return channel != nil && channel.Setting != nil && strings.Contains(*channel.Setting, `"schedule"`)
}

func scheduleAllows(schedule *dto.ChannelSchedule, now time.Time) bool {
	if schedule == nil || !schedule.Enabled || len(schedule.Windows) == 0 {
		return true
	}
	local := now
	if timezone := strings.TrimSpace(schedule.Timezone); timezone != "" {
		if location, err := time.LoadLocation(timezone); err == nil {
			local = now.In(location)
		}
	}
	for _, window := range schedule.Windows {
		if scheduleWindowAllows(window, local) {
			return true
		}
	}
	return false
}

func scheduleWindowAllows(window dto.ChannelScheduleWindow, local time.Time) bool {
	start, startErr := dto.ParseClockMinutes(window.Start)
	end, endErr := dto.ParseClockMinutes(window.End)
	if startErr != nil || endErr != nil {
		// Fail open: invalid windows are rejected at save time, and a stale
		// hand-edited value must not silently disable the channel.
		return true
	}
	nowMinutes := local.Hour()*60 + local.Minute()
	weekday := int(local.Weekday())

	if start == end {
		return scheduleDayAllowed(window.Days, weekday)
	}
	if start < end {
		return scheduleDayAllowed(window.Days, weekday) && nowMinutes >= start && nowMinutes < end
	}
	// Overnight window: the start day owns the whole window, so the early
	// morning tail belongs to the previous weekday.
	if nowMinutes >= start {
		return scheduleDayAllowed(window.Days, weekday)
	}
	if nowMinutes < end {
		return scheduleDayAllowed(window.Days, (weekday+6)%7)
	}
	return false
}

func scheduleDayAllowed(days []int, weekday int) bool {
	if len(days) == 0 {
		return true
	}
	for _, day := range days {
		if day == weekday {
			return true
		}
	}
	return false
}

// refreshChannelScheduleCacheLocked rebuilds the parsed schedule index.
// Callers hold channelSyncLock for writing.
func refreshChannelScheduleCacheLocked(channels map[int]*Channel) {
	schedules := make(map[int]*dto.ChannelSchedule)
	for id, channel := range channels {
		if !channelMayCarrySchedule(channel) {
			continue
		}
		if schedule := channel.GetSetting().Schedule; schedule != nil && schedule.Enabled {
			schedules[id] = schedule
		}
	}
	scheduleCacheMu.Lock()
	channel2schedule = schedules
	scheduleCacheMu.Unlock()
}

// setChannelScheduleLocked updates one entry after a channel save.
// Callers hold channelSyncLock for writing.
func setChannelScheduleLocked(channel *Channel) {
	if channel == nil {
		return
	}
	scheduleCacheMu.Lock()
	defer scheduleCacheMu.Unlock()
	if channel2schedule == nil {
		channel2schedule = make(map[int]*dto.ChannelSchedule)
	}
	if !channelMayCarrySchedule(channel) {
		delete(channel2schedule, channel.Id)
		return
	}
	schedule := channel.GetSetting().Schedule
	if schedule == nil || !schedule.Enabled {
		delete(channel2schedule, channel.Id)
		return
	}
	channel2schedule[channel.Id] = schedule
}
