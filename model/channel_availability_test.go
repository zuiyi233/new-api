package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/peak_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func scheduleTestChannel(t *testing.T, schedule *kitdto.ChannelSchedule) *Channel {
	t.Helper()
	channel := &Channel{Id: 940001}
	channel.SetSetting(kitdto.ChannelSettings{Schedule: schedule})
	// The parsed rule cache is keyed by channel id and every case reuses the
	// same id, so drop the previous case's entry before it can be served again.
	ruleCacheMu.Lock()
	delete(channel2rule, channel.Id)
	ruleCacheMu.Unlock()
	return channel
}

func mustLoadLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	location, err := time.LoadLocation(name)
	require.NoError(t, err)
	return location
}

func TestChannelScheduleAllows(t *testing.T) {
	shanghai := mustLoadLocation(t, "Asia/Shanghai")
	at := func(hour, minute int) time.Time {
		return time.Date(2026, time.November, 6, hour, minute, 0, 0, shanghai) // Friday
	}

	tests := []struct {
		name     string
		schedule *kitdto.ChannelSchedule
		now      time.Time
		want     bool
	}{
		{
			name:     "no schedule always allows",
			schedule: nil,
			now:      at(3, 0),
			want:     true,
		},
		{
			name:     "disabled schedule always allows",
			schedule: &kitdto.ChannelSchedule{Enabled: false, Windows: []kitdto.ChannelScheduleWindow{{Start: "09:00", End: "18:00"}}},
			now:      at(3, 0),
			want:     true,
		},
		{
			name:     "enabled schedule without windows always allows",
			schedule: &kitdto.ChannelSchedule{Enabled: true},
			now:      at(3, 0),
			want:     true,
		},
		{
			name: "same-day window matches inside",
			schedule: &kitdto.ChannelSchedule{Enabled: true, Timezone: "Asia/Shanghai", Windows: []kitdto.ChannelScheduleWindow{
				{Start: "09:00", End: "18:00"},
			}},
			now:  at(13, 30),
			want: true,
		},
		{
			name: "same-day window excludes outside",
			schedule: &kitdto.ChannelSchedule{Enabled: true, Timezone: "Asia/Shanghai", Windows: []kitdto.ChannelScheduleWindow{
				{Start: "09:00", End: "18:00"},
			}},
			now:  at(20, 0),
			want: false,
		},
		{
			name: "window end is exclusive",
			schedule: &kitdto.ChannelSchedule{Enabled: true, Timezone: "Asia/Shanghai", Windows: []kitdto.ChannelScheduleWindow{
				{Start: "09:00", End: "18:00"},
			}},
			now:  at(18, 0),
			want: false,
		},
		{
			name: "overnight window covers late evening on the start day",
			schedule: &kitdto.ChannelSchedule{Enabled: true, Timezone: "Asia/Shanghai", Windows: []kitdto.ChannelScheduleWindow{
				{Start: "22:00", End: "06:00"},
			}},
			now:  at(23, 0),
			want: true,
		},
		{
			name: "overnight window covers the morning tail",
			schedule: &kitdto.ChannelSchedule{Enabled: true, Timezone: "Asia/Shanghai", Windows: []kitdto.ChannelScheduleWindow{
				{Start: "22:00", End: "06:00"},
			}},
			now:  at(5, 0),
			want: true,
		},
		{
			name: "overnight window excludes the afternoon",
			schedule: &kitdto.ChannelSchedule{Enabled: true, Timezone: "Asia/Shanghai", Windows: []kitdto.ChannelScheduleWindow{
				{Start: "22:00", End: "06:00"},
			}},
			now:  at(14, 0),
			want: false,
		},
		{
			name: "weekday restriction matches the start day",
			schedule: &kitdto.ChannelSchedule{Enabled: true, Timezone: "Asia/Shanghai", Windows: []kitdto.ChannelScheduleWindow{
				{Days: []int{5}, Start: "22:00", End: "06:00"}, // Friday only
			}},
			now:  at(23, 0),
			want: true,
		},
		{
			name: "weekday restriction keeps the overnight tail on the start day",
			schedule: &kitdto.ChannelSchedule{Enabled: true, Timezone: "Asia/Shanghai", Windows: []kitdto.ChannelScheduleWindow{
				{Days: []int{5}, Start: "22:00", End: "06:00"}, // Friday 22:00 -> Saturday 06:00
			}},
			now:  time.Date(2026, time.November, 7, 1, 0, 0, 0, shanghai), // Saturday
			want: true,
		},
		{
			name: "weekday restriction excludes days not listed",
			schedule: &kitdto.ChannelSchedule{Enabled: true, Timezone: "Asia/Shanghai", Windows: []kitdto.ChannelScheduleWindow{
				{Days: []int{5}, Start: "09:00", End: "18:00"},
			}},
			now:  time.Date(2026, time.November, 7, 13, 0, 0, 0, shanghai), // Saturday
			want: false,
		},
		{
			name: "timezone shifts the clock used for matching",
			schedule: &kitdto.ChannelSchedule{Enabled: true, Timezone: "UTC", Windows: []kitdto.ChannelScheduleWindow{
				{Start: "00:00", End: "02:00"},
			}},
			now:  at(7, 0), // 23:00 previous day UTC
			want: false,
		},
		{
			name: "invalid window fails open",
			schedule: &kitdto.ChannelSchedule{Enabled: true, Windows: []kitdto.ChannelScheduleWindow{
				{Start: "25:99", End: "26:99"},
			}},
			now:  at(3, 0),
			want: true,
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, ChannelScheduleAllows(scheduleTestChannel(t, testCase.schedule), testCase.now))
		})
	}
}

func TestChannelScheduleValidation(t *testing.T) {
	require.NoError(t, (*kitdto.ChannelSchedule)(nil).Validate())
	require.NoError(t, (&kitdto.ChannelSchedule{Enabled: false, Timezone: "Not/AZone"}).Validate())
	require.NoError(t, (&kitdto.ChannelSchedule{
		Enabled:  true,
		Timezone: "Asia/Shanghai",
		Windows:  []kitdto.ChannelScheduleWindow{{Days: []int{0, 6}, Start: "22:00", End: "6:00"}},
	}).Validate())

	require.Error(t, (&kitdto.ChannelSchedule{Enabled: true, Timezone: "Not/AZone"}).Validate())
	require.Error(t, (&kitdto.ChannelSchedule{Enabled: true, Windows: []kitdto.ChannelScheduleWindow{{Start: "9", End: "18:00"}}}).Validate())
	require.Error(t, (&kitdto.ChannelSchedule{Enabled: true, Windows: []kitdto.ChannelScheduleWindow{{Start: "09:00", End: "24:30"}}}).Validate())
	require.Error(t, (&kitdto.ChannelSchedule{Enabled: true, Windows: []kitdto.ChannelScheduleWindow{{Days: []int{7}, Start: "09:00", End: "18:00"}}}).Validate())
}

func TestChannelCooldownStore(t *testing.T) {
	ResetChannelCooldownsForTest()
	t.Cleanup(ResetChannelCooldownsForTest)

	MarkChannelCooldown(940101, ChannelCooldownWholeChannel, 60, "test")
	remaining := ChannelKeyCooldownRemaining(940101, ChannelCooldownWholeChannel)
	require.Greater(t, remaining, time.Duration(0))
	require.LessOrEqual(t, remaining, time.Minute)
	assert.Equal(t, time.Duration(0), ChannelKeyCooldownRemaining(940102, ChannelCooldownWholeChannel))

	// Expired marks must not keep a channel out of routing.
	channelCooldowns.mu.Lock()
	channelCooldowns.until[channelCooldownField(940103, ChannelCooldownWholeChannel)] = time.Now().Add(-time.Second).Unix()
	channelCooldowns.mu.Unlock()
	assert.Equal(t, time.Duration(0), ChannelKeyCooldownRemaining(940103, ChannelCooldownWholeChannel))

	// Zero and negative windows are no-ops.
	MarkChannelCooldown(940104, ChannelCooldownWholeChannel, 0, "test")
	assert.Equal(t, time.Duration(0), ChannelKeyCooldownRemaining(940104, ChannelCooldownWholeChannel))
}

func TestChannelCooldownRemainingForMultiKeyChannel(t *testing.T) {
	ResetChannelCooldownsForTest()
	t.Cleanup(ResetChannelCooldownsForTest)

	multiKey := &Channel{
		Id:  940201,
		Key: "key-a\nkey-b\nkey-c",
		ChannelInfo: ChannelInfo{
			IsMultiKey:   true,
			MultiKeySize: 3,
		},
	}
	singleKey := &Channel{Id: 940202, Key: "key-a"}

	MarkChannelCooldown(multiKey.Id, 1, 60, "test")
	assert.False(t, ChannelCoolingDown(multiKey), "one cooling key must not sideline the channel")
	assert.Greater(t, ChannelKeyCooldownRemaining(multiKey.Id, 1), time.Duration(0))
	assert.Equal(t, time.Duration(0), ChannelKeyCooldownRemaining(multiKey.Id, 0))

	MarkChannelCooldown(multiKey.Id, 0, 60, "test")
	MarkChannelCooldown(multiKey.Id, 2, 60, "test")
	assert.True(t, ChannelCoolingDown(multiKey), "all keys cooling must sideline the channel")

	MarkChannelCooldown(singleKey.Id, ChannelCooldownWholeChannel, 60, "test")
	assert.True(t, ChannelCoolingDown(singleKey))

	ClearChannelCooldown(multiKey.Id)
	assert.False(t, ChannelCoolingDown(multiKey))
	assert.True(t, ChannelCoolingDown(singleKey), "clearing one channel must not touch another")
}

func TestFilterUnavailableChannelIDs(t *testing.T) {
	ResetChannelCooldownsForTest()
	previousIndex := channelsIDM
	ruleCacheMu.Lock()
	previousRules := channel2rule
	ruleCacheMu.Unlock()
	t.Cleanup(func() {
		ResetChannelCooldownsForTest()
		channelsIDM = previousIndex
		ruleCacheMu.Lock()
		channel2rule = previousRules
		ruleCacheMu.Unlock()
	})

	shanghai := mustLoadLocation(t, "Asia/Shanghai")
	now := time.Date(2026, time.November, 6, 13, 0, 0, 0, shanghai) // Friday 13:00
	nightOnly := scheduleTestChannel(t, &kitdto.ChannelSchedule{
		Enabled:  true,
		Timezone: "Asia/Shanghai",
		Windows:  []kitdto.ChannelScheduleWindow{{Start: "22:00", End: "06:00"}},
	})
	nightOnly.Id = 940401
	alwaysOn := &Channel{Id: 940402}
	cooling := &Channel{Id: 940403}

	channelsIDM = map[int]*Channel{
		nightOnly.Id: nightOnly,
		alwaysOn.Id:  alwaysOn,
		cooling.Id:   cooling,
	}
	ruleCacheMu.Lock()
	channel2rule = map[int]*channelRoutingRule{nightOnly.Id: parseChannelRoutingRule(nightOnly)}
	ruleCacheMu.Unlock()
	MarkChannelCooldown(cooling.Id, ChannelCooldownWholeChannel, 60, "test")

	kept := filterUnavailableChannelIDs([]int{nightOnly.Id, alwaysOn.Id, cooling.Id, 940404}, "gpt-4", now)
	assert.Equal(t, []int{alwaysOn.Id, 940404}, kept, "out-of-window channels, cooling channels and missing ids are handled distinctly")

	// When every scheduled candidate is cooling the list is returned unchanged:
	// a saturated group must not turn into a hard outage.
	MarkChannelCooldown(alwaysOn.Id, ChannelCooldownWholeChannel, 60, "test")
	assert.Equal(t, []int{alwaysOn.Id, cooling.Id}, filterUnavailableChannelIDs([]int{alwaysOn.Id, cooling.Id}, "gpt-4", now))

	// The schedule stays a hard constraint even when everything is cooling.
	assert.Empty(t, filterUnavailableChannelIDs([]int{nightOnly.Id}, "gpt-4", now))

	// The cached candidate slice must never be mutated in place.
	original := []int{nightOnly.Id, alwaysOn.Id, cooling.Id}
	_ = filterUnavailableChannelIDs(original, "gpt-4", now)
	assert.Equal(t, []int{nightOnly.Id, alwaysOn.Id, cooling.Id}, original)
}

func TestGetNextEnabledKeyForRequestSkipsCoolingKeys(t *testing.T) {
	ResetChannelCooldownsForTest()
	t.Cleanup(ResetChannelCooldownsForTest)

	channel := &Channel{
		Id:  940501,
		Key: "key-a\nkey-b",
		ChannelInfo: ChannelInfo{
			IsMultiKey:   true,
			MultiKeySize: 2,
			MultiKeyMode: constant.MultiKeyModeRandom,
		},
	}

	MarkChannelCooldown(channel.Id, 0, 60, "test")
	for range 5 {
		key, index, err := channel.GetNextEnabledKeyForRequest()
		require.Nil(t, err)
		assert.Equal(t, "key-b", key, "a cooling key must not be selected while another key is usable")
		assert.Equal(t, 1, index)
	}

	// Admin paths keep the previous behaviour and ignore cooldowns.
	key, _, err := channel.GetNextEnabledKey()
	require.Nil(t, err)
	assert.Contains(t, []string{"key-a", "key-b"}, key)

	// Every key cooling: the request path still has to return a key, otherwise
	// the distributor would continue with an empty key.
	MarkChannelCooldown(channel.Id, 1, 60, "test")
	key, _, err = channel.GetNextEnabledKeyForRequest()
	require.Nil(t, err)
	assert.Contains(t, []string{"key-a", "key-b"}, key)
}

// withPeakWindow installs a peak window for the duration of the test.
func withPeakWindow(t *testing.T, windowsJSON string) {
	t.Helper()
	previous := peak_setting.Get()
	windows, err := common.Marshal(previous.Windows)
	require.NoError(t, err)
	apply := func(windows string) {
		instance := config.GlobalConfig.Get("peak_setting")
		require.NotNil(t, instance)
		require.NoError(t, config.UpdateConfigFromMap(instance, map[string]string{
			"enabled":  "true",
			"timezone": "Asia/Shanghai",
			"windows":  windows,
		}))
		peak_setting.Reload()
	}
	apply(windowsJSON)
	t.Cleanup(func() { apply(string(windows)) })
}

// peakSkipTestChannel builds a channel serving the given models with the given
// peak skip list.
func peakSkipTestChannel(t *testing.T, id int, models string, peakSkip []string) *Channel {
	t.Helper()
	channel := &Channel{Id: id, Models: models}
	channel.SetSetting(kitdto.ChannelSettings{PeakSkipModels: peakSkip})
	ruleCacheMu.Lock()
	delete(channel2rule, id)
	ruleCacheMu.Unlock()
	return channel
}

// TestChannelAllowsModelAtPeakSkip covers the per-model half of the routing
// predicate: the skip applies to the listed model only, and only inside the
// configured window.
func TestChannelAllowsModelAtPeakSkip(t *testing.T) {
	withPeakWindow(t, `[{"days":[1,2,3,4,5],"start":"09:00","end":"12:00"}]`)
	shanghai := mustLoadLocation(t, "Asia/Shanghai")
	peak := time.Date(2026, time.November, 2, 10, 0, 0, 0, shanghai)    // Monday 10:00
	offPeak := time.Date(2026, time.November, 2, 13, 0, 0, 0, shanghai) // Monday 13:00
	channel := peakSkipTestChannel(t, 940601, "deepseek-v4-pro,deepseek-v4-pro-free", []string{"deepseek-v4-pro-free"})

	assert.False(t, ChannelAllowsModelAt(channel, "deepseek-v4-pro-free", peak), "listed model is skipped during peak")
	assert.True(t, ChannelAllowsModelAt(channel, "deepseek-v4-pro-free", offPeak), "listed model returns off-peak")
	assert.True(t, ChannelAllowsModelAt(channel, "deepseek-v4-pro", peak), "an unlisted model keeps using the channel at peak")

	always := peakSkipTestChannel(t, 940602, "deepseek-v4-pro", nil)
	assert.True(t, ChannelAllowsModelAt(always, "deepseek-v4-pro", peak), "a channel without a rule never participates")
}

// TestPeakSkipIsHardInBothPaths is the parity test for the two filtering
// implementations. The same candidate set must yield the same decision from the
// memory-cache path (channel ids) and the database path (abilities), including
// the all-excluded case: peak skip must NOT fall back to a skipped channel.
func TestPeakSkipIsHardInBothPaths(t *testing.T) {
	withPeakWindow(t, `[{"days":[1,2,3,4,5],"start":"09:00","end":"12:00"}]`)
	ResetChannelCooldownsForTest()
	previousIndex := channelsIDM
	ruleCacheMu.Lock()
	previousRules := channel2rule
	ruleCacheMu.Unlock()
	t.Cleanup(func() {
		ResetChannelCooldownsForTest()
		channelsIDM = previousIndex
		ruleCacheMu.Lock()
		channel2rule = previousRules
		ruleCacheMu.Unlock()
	})

	shanghai := mustLoadLocation(t, "Asia/Shanghai")
	peak := time.Date(2026, time.November, 2, 10, 0, 0, 0, shanghai)
	skipped := peakSkipTestChannel(t, 940611, "deepseek-v4-pro", []string{"deepseek-v4-pro"})
	allowed := peakSkipTestChannel(t, 940612, "deepseek-v4-pro", nil)

	channelsIDM = map[int]*Channel{skipped.Id: skipped, allowed.Id: allowed}
	ruleCacheMu.Lock()
	channel2rule = map[int]*channelRoutingRule{
		skipped.Id: parseChannelRoutingRule(skipped),
		allowed.Id: parseChannelRoutingRule(allowed),
	}
	ruleCacheMu.Unlock()

	ids := []int{skipped.Id, allowed.Id}
	abilities := []Ability{
		{Group: "default", Model: "deepseek-v4-pro", ChannelId: skipped.Id, Enabled: true},
		{Group: "default", Model: "deepseek-v4-pro", ChannelId: allowed.Id, Enabled: true},
	}
	byID := map[int]*Channel{skipped.Id: skipped, allowed.Id: allowed}

	assert.Equal(t, []int{allowed.Id}, filterUnavailableChannelIDs(ids, "deepseek-v4-pro", peak))
	kept := filterAbilitiesByAvailability(abilities, byID, peak)
	require.Len(t, kept, 1)
	assert.Equal(t, allowed.Id, kept[0].ChannelId, "both paths must drop the skipped channel")

	// Every candidate skipped: no fallback in either path.
	assert.Empty(t, filterUnavailableChannelIDs([]int{skipped.Id}, "deepseek-v4-pro", peak))
	assert.Empty(t, filterAbilitiesByAvailability(abilities[:1], byID, peak))

	// A model the rule does not mention still uses both channels.
	assert.Equal(t, ids, filterUnavailableChannelIDs(ids, "deepseek-v4-flash", peak))
	assert.Len(t, filterAbilitiesByAvailability([]Ability{
		{Group: "default", Model: "deepseek-v4-flash", ChannelId: skipped.Id, Enabled: true},
		{Group: "default", Model: "deepseek-v4-flash", ChannelId: allowed.Id, Enabled: true},
	}, byID, peak), 2)
}

// TestPeakSkipIsNotResurrectedByCooldownFallback keeps the two preference rules
// separate: when every remaining candidate is cooling the cooldown fallback
// returns them, but a channel excluded by peak skip must stay excluded.
func TestPeakSkipIsNotResurrectedByCooldownFallback(t *testing.T) {
	withPeakWindow(t, `[{"days":[1,2,3,4,5],"start":"09:00","end":"12:00"}]`)
	ResetChannelCooldownsForTest()
	t.Cleanup(ResetChannelCooldownsForTest)
	previousIndex := channelsIDM
	t.Cleanup(func() { channelsIDM = previousIndex })

	shanghai := mustLoadLocation(t, "Asia/Shanghai")
	peak := time.Date(2026, time.November, 2, 10, 0, 0, 0, shanghai)
	skipped := peakSkipTestChannel(t, 940621, "deepseek-v4-pro", []string{"deepseek-v4-pro"})
	cooling := peakSkipTestChannel(t, 940622, "deepseek-v4-pro", nil)
	channelsIDM = map[int]*Channel{skipped.Id: skipped, cooling.Id: cooling}
	MarkChannelCooldown(cooling.Id, ChannelCooldownWholeChannel, 60, "test")

	// The cooling channel is returned (cooldown is a preference), the skipped
	// one stays out.
	assert.Equal(t, []int{cooling.Id}, filterUnavailableChannelIDs([]int{skipped.Id, cooling.Id}, "deepseek-v4-pro", peak))
}

// TestValidateSettingsRejectsPeakSkipOutsideChannelModels: a peak skip entry the
// channel does not serve can never match an ability, so it must be rejected at
// save time instead of silently doing nothing.
func TestValidateSettingsRejectsPeakSkipOutsideChannelModels(t *testing.T) {
	channel := &Channel{Id: 940631, Models: "deepseek-v4-pro,deepseek-v4-flash"}

	channel.SetSetting(kitdto.ChannelSettings{PeakSkipModels: []string{"deepseek-v4-pro-free"}})
	require.Error(t, channel.ValidateSettings(), "a model this channel does not serve must be rejected")

	channel.SetSetting(kitdto.ChannelSettings{PeakSkipModels: []string{" deepseek-v4-pro "}})
	require.NoError(t, channel.ValidateSettings(), "surrounding whitespace is normalized, not rejected")

	channel.SetSetting(kitdto.ChannelSettings{PeakSkipModels: []string{"deepseek-v4-pro", "deepseek-v4-pro"}})
	require.Error(t, channel.ValidateSettings(), "duplicate entries are rejected")
}

// TestPeakSkipMatchesNormalizedModelName: the skip list holds ability model
// names, but the affinity path only has the name the client asked for. A name
// that routing normalizes (here the gizmo alias) must reach the same verdict.
func TestPeakSkipMatchesNormalizedModelName(t *testing.T) {
	withPeakWindow(t, `[{"days":[1,2,3,4,5],"start":"09:00","end":"12:00"}]`)
	shanghai := mustLoadLocation(t, "Asia/Shanghai")
	peak := time.Date(2026, time.November, 2, 10, 0, 0, 0, shanghai)

	channel := peakSkipTestChannel(t, 940641, "gpt-4-gizmo-*", []string{"gpt-4-gizmo-*"})

	assert.False(t, ChannelAllowsModelAt(channel, "gpt-4-gizmo", peak), "the listed name is skipped")
	assert.False(t, ChannelAllowsModelAt(channel, "gpt-4-gizmo-custom-suffix", peak), "a normalized alias is skipped too")
	assert.True(t, ChannelAllowsModelAt(channel, "gpt-4o", peak), "an unrelated model is unaffected")
}
