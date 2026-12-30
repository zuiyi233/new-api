package channelpolicy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	PeakSettingName           = "peak_setting"
	PeakSettingOptionEnabled  = "peak_setting.enabled"
	PeakSettingOptionTimezone = "peak_setting.timezone"
	PeakSettingOptionWindows  = "peak_setting.windows"
	DefaultPeakTimezone       = "Asia/Shanghai"
)

// PeakSetting is the peak window configuration registered with the layered
// config manager. Windows share the channel availability schedule syntax.
type PeakSetting struct {
	Enabled  bool                    `json:"enabled"`
	Timezone string                  `json:"timezone"`
	Windows  []ChannelScheduleWindow `json:"windows"`
}

func defaultPeakWindows() []ChannelScheduleWindow {
	return []ChannelScheduleWindow{
		{Days: []int{1, 2, 3, 4, 5}, Start: "09:00", End: "12:00"},
		{Days: []int{1, 2, 3, 4, 5}, Start: "14:00", End: "18:00"},
	}
}

var (
	peakSetting = PeakSetting{
		Enabled:  true,
		Timezone: DefaultPeakTimezone,
		Windows:  defaultPeakWindows(),
	}
	peakSettingSnapshot atomic.Pointer[PeakSetting]
	locationCache       sync.Map
)

func init() {
	current := clonePeakSetting(peakSetting)
	peakSettingSnapshot.Store(&current)
	RegisterConfig()
}

// RegisterConfig registers peak_setting with the layered configuration manager.
// It is safe to call more than once.
func RegisterConfig() {
	config.GlobalConfig.Register(PeakSettingName, &peakSetting)
}

// ReloadPeakSetting publishes a copy of the live configuration. Call it after
// programmatic option updates so the next read does not wait for lazy refresh.
func ReloadPeakSetting() {
	common.OptionMapRWMutex.RLock()
	current := clonePeakSetting(peakSetting)
	common.OptionMapRWMutex.RUnlock()
	peakSettingSnapshot.Store(&current)
}

// ReloadPeakSettingFromDatabase applies the stored peak_setting options to the
// live configuration and publishes them. Missing option rows keep their current
// values.
func ReloadPeakSettingFromDatabase(ctx context.Context) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if model.DB == nil {
		return errors.New("database is not initialized")
	}
	options, err := model.AllOption()
	if err != nil {
		return fmt.Errorf("load %s options: %w", PeakSettingName, err)
	}
	values := make(map[string]string, 3)
	optionValues := make(map[string]string, 3)
	for _, option := range options {
		if option == nil {
			continue
		}
		switch option.Key {
		case PeakSettingOptionEnabled:
			values["enabled"] = option.Value
		case PeakSettingOptionTimezone:
			values["timezone"] = option.Value
		case PeakSettingOptionWindows:
			values["windows"] = option.Value
		default:
			continue
		}
		optionValues[option.Key] = option.Value
	}
	if len(values) == 0 {
		ReloadPeakSetting()
		return nil
	}
	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = make(map[string]string, len(optionValues))
	}
	for key, value := range optionValues {
		common.OptionMap[key] = value
	}
	err = config.UpdateConfigFromMap(&peakSetting, values)
	common.OptionMapRWMutex.Unlock()
	if err != nil {
		return fmt.Errorf("apply %s: %w", PeakSettingName, err)
	}
	ReloadPeakSetting()
	return nil
}

// Get returns the configuration in effect. The returned value must not be
// mutated; its windows slice is shared with the published snapshot. Updates
// made through the layered config manager are picked up without blocking the
// caller when an option write holds the option lock.
func Get() PeakSetting {
	if common.OptionMapRWMutex.TryRLock() {
		live := peakSetting
		for {
			current := peakSettingSnapshot.Load()
			if current != nil && peakSettingEqual(live, *current) {
				common.OptionMapRWMutex.RUnlock()
				return *current
			}
			copied := clonePeakSetting(live)
			if current == nil || peakSettingSnapshot.CompareAndSwap(current, &copied) {
				common.OptionMapRWMutex.RUnlock()
				return copied
			}
		}
	}
	if current := peakSettingSnapshot.Load(); current != nil {
		return *current
	}
	return PeakSetting{}
}

// IsPeakAt reports whether now falls inside the configured peak window. A
// disabled setting or one with no windows is never peak.
func IsPeakAt(now time.Time) bool {
	current := Get()
	if !current.Enabled || len(current.Windows) == 0 {
		return false
	}
	local := now
	if timezone := strings.TrimSpace(current.Timezone); timezone != "" {
		if location, err := loadLocation(timezone); err == nil {
			local = now.In(location)
		}
	}
	for _, window := range current.Windows {
		if window.AllowsAt(local) {
			return true
		}
	}
	return false
}

// Validate checks a candidate peak configuration.
func Validate(candidate PeakSetting) error {
	return ValidatePeakSetting(candidate)
}

// ValidatePeakSetting checks the timezone and every window of candidate.
func ValidatePeakSetting(candidate PeakSetting) error {
	if err := ValidateTimezone(candidate.Timezone); err != nil {
		return err
	}
	return validateScheduleWindows(candidate.Windows)
}

// ValidateTimezone validates a single timezone option value.
func ValidateTimezone(value string) error {
	timezone := strings.TrimSpace(value)
	if timezone == "" {
		return errors.New("peak timezone is required")
	}
	if _, err := loadLocation(timezone); err != nil {
		return fmt.Errorf("invalid peak timezone %q", value)
	}
	return nil
}

// ValidateWindowsJSON validates a peak windows JSON option value.
func ValidateWindowsJSON(value string) error {
	var windows []ChannelScheduleWindow
	if err := common.UnmarshalJsonStr(value, &windows); err != nil {
		return fmt.Errorf("invalid peak windows: %w", err)
	}
	return validateScheduleWindows(windows)
}

func validateScheduleWindows(windows []ChannelScheduleWindow) error {
	for i, window := range windows {
		if err := window.Validate(); err != nil {
			return fmt.Errorf("peak window %d: %w", i, err)
		}
	}
	return nil
}

func loadLocation(name string) (*time.Location, error) {
	if cached, ok := locationCache.Load(name); ok {
		return cached.(*time.Location), nil
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return nil, err
	}
	locationCache.Store(name, location)
	return location, nil
}

func clonePeakSetting(src PeakSetting) PeakSetting {
	out := PeakSetting{
		Enabled:  src.Enabled,
		Timezone: src.Timezone,
		Windows:  make([]ChannelScheduleWindow, len(src.Windows)),
	}
	for i, window := range src.Windows {
		out.Windows[i] = ChannelScheduleWindow{
			Days:  slices.Clone(window.Days),
			Start: window.Start,
			End:   window.End,
		}
	}
	return out
}

func peakSettingEqual(a, b PeakSetting) bool {
	if a.Enabled != b.Enabled || a.Timezone != b.Timezone || len(a.Windows) != len(b.Windows) {
		return false
	}
	for i := range a.Windows {
		if a.Windows[i].Start != b.Windows[i].Start || a.Windows[i].End != b.Windows[i].End {
			return false
		}
		if !slices.Equal(a.Windows[i].Days, b.Windows[i].Days) {
			return false
		}
	}
	return true
}
