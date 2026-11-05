// Package peak_setting holds the routing-side peak window. It is deliberately
// independent of any single vendor: it answers "is it peak right now", and the
// billing expression DSL reads the same answer through peak(), so a channel is
// never skipped for peak while the request is billed at the off-peak price.
package peak_setting

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	// DefaultTimezone matches the vendor price sheet these windows come from.
	DefaultTimezone = "Asia/Shanghai"

	OptionEnabled  = "peak_setting.enabled"
	OptionTimezone = "peak_setting.timezone"
	OptionWindows  = "peak_setting.windows"
)

// Setting is the peak window configuration. Windows use the same weekday +
// "HH:MM" syntax as a channel availability schedule, so an operator who already
// configured one already knows the other.
type Setting struct {
	Enabled bool `json:"enabled"`
	// Timezone is an IANA name; the windows are local clock times in it.
	Timezone string                      `json:"timezone"`
	Windows  []dto.ChannelScheduleWindow `json:"windows"`
}

// DefaultWindows is the peak window published by the vendor price sheet this
// feature was built for (weekday 09:00-12:00 and 14:00-18:00). Everything else
// is off-peak.
func DefaultWindows() []dto.ChannelScheduleWindow {
	weekdays := []int{1, 2, 3, 4, 5}
	return []dto.ChannelScheduleWindow{
		{Days: weekdays, Start: "09:00", End: "12:00"},
		{Days: weekdays, Start: "14:00", End: "18:00"},
	}
}

var (
	setting = Setting{
		Enabled:  true,
		Timezone: DefaultTimezone,
		Windows:  DefaultWindows(),
	}

	// snapshot is the read copy. The configuration framework mutates setting
	// in place through reflection without a lock, so the hot path must never
	// read setting directly; Reload (called after every save) publishes a copy.
	snapshot atomic.Pointer[Setting]
)

func init() {
	config.GlobalConfig.Register("peak_setting", &setting)
	// Publish the defaults so every read after package init sees a value.
	Reload()
}

// Reload publishes a copy of the current configuration for the hot path.
func Reload() {
	current := setting
	if current.Windows != nil {
		current.Windows = append([]dto.ChannelScheduleWindow(nil), current.Windows...)
	}
	snapshot.Store(&current)
}

// Get returns the configuration in effect. The returned value must not be
// mutated; it shares the windows slice with the published copy.
func Get() Setting {
	if current := snapshot.Load(); current != nil {
		return *current
	}
	return Setting{}
}

// IsPeakAt reports whether now falls inside the configured peak window. A
// disabled setting, or one with no windows, is never peak: a half-configured
// setting must never take channel capacity away.
func IsPeakAt(now time.Time) bool {
	current := Get()
	if !current.Enabled || len(current.Windows) == 0 {
		return false
	}
	local := now
	if timezone := strings.TrimSpace(current.Timezone); timezone != "" {
		if location, err := time.LoadLocation(timezone); err == nil {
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

// Validate checks a candidate configuration; the option controller calls it so
// an invalid window never reaches routing or billing.
func Validate(candidate Setting) error {
	if _, err := validateTimezone(candidate.Timezone); err != nil {
		return err
	}
	for i, window := range candidate.Windows {
		if err := window.Validate(); err != nil {
			return fmt.Errorf("peak window %d: %w", i, err)
		}
	}
	return nil
}

// ValidateTimezone validates a single timezone option value.
func ValidateTimezone(value string) error {
	_, err := validateTimezone(value)
	return err
}

// ValidateWindowsJSON validates a windows option value before it is stored.
func ValidateWindowsJSON(value string) error {
	windows := make([]dto.ChannelScheduleWindow, 0)
	if err := common.UnmarshalJsonStr(value, &windows); err != nil {
		return fmt.Errorf("invalid peak windows: %w", err)
	}
	for i, window := range windows {
		if err := window.Validate(); err != nil {
			return fmt.Errorf("peak window %d: %w", i, err)
		}
	}
	return nil
}

func validateTimezone(value string) (string, error) {
	timezone := strings.TrimSpace(value)
	if timezone == "" {
		return "", fmt.Errorf("peak timezone is required")
	}
	if _, err := time.LoadLocation(timezone); err != nil {
		return "", fmt.Errorf("invalid peak timezone %q", timezone)
	}
	return timezone, nil
}
