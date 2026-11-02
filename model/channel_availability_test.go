package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func scheduleTestChannel(t *testing.T, schedule *kitdto.ChannelSchedule) *Channel {
	t.Helper()
	channel := &Channel{Id: 940001}
	channel.SetSetting(kitdto.ChannelSettings{Schedule: schedule})
	// The parsed schedule cache is keyed by channel id and every case reuses the
	// same id, so drop the previous case's entry before it can be served again.
	scheduleCacheMu.Lock()
	delete(channel2schedule, channel.Id)
	scheduleCacheMu.Unlock()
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
	scheduleCacheMu.Lock()
	previousSchedules := channel2schedule
	scheduleCacheMu.Unlock()
	t.Cleanup(func() {
		ResetChannelCooldownsForTest()
		channelsIDM = previousIndex
		scheduleCacheMu.Lock()
		channel2schedule = previousSchedules
		scheduleCacheMu.Unlock()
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
	scheduleCacheMu.Lock()
	channel2schedule = map[int]*kitdto.ChannelSchedule{nightOnly.Id: nightOnly.GetSetting().Schedule}
	scheduleCacheMu.Unlock()
	MarkChannelCooldown(cooling.Id, ChannelCooldownWholeChannel, 60, "test")

	kept := filterUnavailableChannelIDs([]int{nightOnly.Id, alwaysOn.Id, cooling.Id, 940404}, now)
	assert.Equal(t, []int{alwaysOn.Id, 940404}, kept, "out-of-window channels, cooling channels and missing ids are handled distinctly")

	// When every scheduled candidate is cooling the list is returned unchanged:
	// a saturated group must not turn into a hard outage.
	MarkChannelCooldown(alwaysOn.Id, ChannelCooldownWholeChannel, 60, "test")
	assert.Equal(t, []int{alwaysOn.Id, cooling.Id}, filterUnavailableChannelIDs([]int{alwaysOn.Id, cooling.Id}, now))

	// The schedule stays a hard constraint even when everything is cooling.
	assert.Empty(t, filterUnavailableChannelIDs([]int{nightOnly.Id}, now))

	// The cached candidate slice must never be mutated in place.
	original := []int{nightOnly.Id, alwaysOn.Id, cooling.Id}
	_ = filterUnavailableChannelIDs(original, now)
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
