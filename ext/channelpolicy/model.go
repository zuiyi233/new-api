package channelpolicy

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	ChannelPolicyTableName        = "ext_channel_policy"
	MaxChannelCooldownSeconds     = 3600
	DefaultChannelCooldownSeconds = 60
)

// ChannelPolicy is the per-channel extension row. Local-only fields formerly
// stored in channels.setting are extracted here; channels.setting stays intact.
type ChannelPolicy struct {
	ChannelId                       int    `json:"channel_id" gorm:"column:channel_id;primaryKey;autoIncrement:false"`
	ScheduleEnabled                 bool   `json:"schedule_enabled" gorm:"column:schedule_enabled"`
	ScheduleTimezone                string `json:"schedule_timezone" gorm:"column:schedule_timezone;type:varchar(64)"`
	ScheduleWindows                 string `json:"schedule_windows" gorm:"column:schedule_windows;type:text"`
	PeakSkipModels                  string `json:"peak_skip_models" gorm:"column:peak_skip_models;type:text"`
	CooldownSeconds                 *int   `json:"cooldown_seconds" gorm:"column:cooldown_seconds"`
	DisableAutoBanOn429             bool   `json:"disable_auto_ban_on_429" gorm:"column:disable_auto_ban_on_429"`
	EgressMode                      string `json:"egress_mode" gorm:"column:egress_mode;type:varchar(32)"`
	EgressIDs                       string `json:"egress_ids" gorm:"column:egress_ids;type:text"`
	EgressStrategy                  string `json:"egress_strategy" gorm:"column:egress_strategy;type:varchar(32)"`
	EgressStickyKey                 string `json:"egress_sticky_key" gorm:"column:egress_sticky_key;type:varchar(255)"`
	EgressFailoverEnabled           bool   `json:"egress_failover_enabled" gorm:"column:egress_failover_enabled"`
	EgressRequired                  bool   `json:"egress_required" gorm:"column:egress_required"`
	MaxConcurrency                  int    `json:"max_concurrency" gorm:"column:max_concurrency"`
	ConcurrencyQueueWaitMs          int    `json:"concurrency_queue_wait_ms" gorm:"column:concurrency_queue_wait_ms"`
	CompletionSensitiveCheckEnabled bool   `json:"completion_sensitive_check_enabled" gorm:"column:completion_sensitive_check_enabled"`
	MultiKeyEgressID                string `json:"multi_key_egress_id" gorm:"column:multi_key_egress_id;type:varchar(128)"`
	MultiKeySwitchCooldownSeconds   int    `json:"multi_key_switch_cooldown_seconds" gorm:"column:multi_key_switch_cooldown_seconds"`
	MultiKeyPerKeyLimitPerMinute    int    `json:"multi_key_per_key_limit_per_minute" gorm:"column:multi_key_per_key_limit_per_minute"`
	UpdatedAt                       int64  `json:"updated_at" gorm:"column:updated_at"`
}

func (ChannelPolicy) TableName() string {
	return ChannelPolicyTableName
}

// ChannelScheduleWindow is one availability window. Start and End are local
// clock times ("HH:MM") in the schedule's timezone; Start > End wraps midnight,
// in which case Days selects the weekday the window starts on.
type ChannelScheduleWindow struct {
	Days  []int  `json:"days,omitempty"`
	Start string `json:"start"`
	End   string `json:"end"`
}

// ChannelSchedule restricts when a channel may serve traffic. An enabled
// schedule with no windows is treated as always available.
type ChannelSchedule struct {
	Enabled  bool                    `json:"enabled"`
	Timezone string                  `json:"timezone,omitempty"`
	Windows  []ChannelScheduleWindow `json:"windows"`
}

// ParseClockMinutes parses "HH:MM" (or "H:MM") into minutes after midnight.
func ParseClockMinutes(clock string) (int, error) {
	parts := strings.Split(strings.TrimSpace(clock), ":")
	if len(parts) != 2 {
		return 0, fmt.Errorf("invalid clock time %q, expected HH:MM", clock)
	}
	hour, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return 0, fmt.Errorf("invalid clock time %q, expected HH:MM", clock)
	}
	minute, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return 0, fmt.Errorf("invalid clock time %q, expected HH:MM", clock)
	}
	if hour < 0 || hour > 24 || minute < 0 || minute > 59 {
		return 0, fmt.Errorf("invalid clock time %q, expected HH:MM", clock)
	}
	if hour == 24 && minute != 0 {
		return 0, fmt.Errorf("invalid clock time %q, expected HH:MM", clock)
	}
	return hour*60 + minute, nil
}

// Validate checks one window: both clock times must parse and every weekday
// must be between 0 (Sunday) and 6 (Saturday).
func (w ChannelScheduleWindow) Validate() error {
	if _, err := ParseClockMinutes(w.Start); err != nil {
		return err
	}
	if _, err := ParseClockMinutes(w.End); err != nil {
		return err
	}
	for _, day := range w.Days {
		if day < 0 || day > 6 {
			return fmt.Errorf("weekday %d must be between 0 and 6", day)
		}
	}
	return nil
}

// AllowsAt reports whether the window covers local, a time already converted
// into the schedule's timezone. An unparsable clock fails open.
func (w ChannelScheduleWindow) AllowsAt(local time.Time) bool {
	start, startErr := ParseClockMinutes(w.Start)
	end, endErr := ParseClockMinutes(w.End)
	if startErr != nil || endErr != nil {
		return true
	}
	nowMinutes := local.Hour()*60 + local.Minute()
	weekday := int(local.Weekday())
	if start == end {
		return scheduleDayAllowed(w.Days, weekday)
	}
	if start < end {
		return scheduleDayAllowed(w.Days, weekday) && nowMinutes >= start && nowMinutes < end
	}
	if nowMinutes >= start {
		return scheduleDayAllowed(w.Days, weekday)
	}
	if nowMinutes < end {
		return scheduleDayAllowed(w.Days, (weekday+6)%7)
	}
	return false
}

// Validate checks a schedule for save time. A nil schedule is valid; a timezone
// or window supplied alongside a disabled schedule is still validated.
func (s *ChannelSchedule) Validate() error {
	if s == nil {
		return nil
	}
	tz := strings.TrimSpace(s.Timezone)
	if tz != "" {
		if len(tz) > 64 {
			return fmt.Errorf("schedule timezone is too long")
		}
		if _, err := loadLocation(tz); err != nil {
			return fmt.Errorf("invalid schedule timezone %q", s.Timezone)
		}
	}
	for i, window := range s.Windows {
		if err := window.Validate(); err != nil {
			return fmt.Errorf("window %d: %w", i, err)
		}
	}
	return nil
}

// AllowsAt reports whether the schedule permits traffic at now. A nil, disabled
// or windowless schedule allows everything.
func (s *ChannelSchedule) AllowsAt(now time.Time) bool {
	if s == nil || !s.Enabled || len(s.Windows) == 0 {
		return true
	}
	local := now
	if timezone := strings.TrimSpace(s.Timezone); timezone != "" {
		if location, err := loadLocation(timezone); err == nil {
			local = now.In(location)
		}
	}
	for _, window := range s.Windows {
		if window.AllowsAt(local) {
			return true
		}
	}
	return false
}

func scheduleDayAllowed(days []int, weekday int) bool {
	if len(days) == 0 {
		return true
	}
	return slices.Contains(days, weekday)
}

type legacyChannelSetting struct {
	Schedule                        *ChannelSchedule `json:"schedule,omitempty"`
	PeakSkipModels                  []string         `json:"peak_skip_models,omitempty"`
	CooldownSeconds                 *int             `json:"cooldown_seconds,omitempty"`
	DisableAutoBanOn429             bool             `json:"disable_auto_ban_on_429,omitempty"`
	EgressMode                      string           `json:"egress_mode,omitempty"`
	EgressIDs                       []string         `json:"egress_ids,omitempty"`
	EgressStrategy                  string           `json:"egress_strategy,omitempty"`
	EgressStickyKey                 string           `json:"egress_sticky_key,omitempty"`
	EgressFailoverEnabled           bool             `json:"egress_failover_enabled,omitempty"`
	EgressRequired                  bool             `json:"egress_required,omitempty"`
	MaxConcurrency                  int              `json:"max_concurrency,omitempty"`
	ConcurrencyQueueWaitMs          int              `json:"concurrency_queue_wait_ms,omitempty"`
	CompletionSensitiveCheckEnabled bool             `json:"completion_sensitive_check_enabled,omitempty"`
	MultiKeyEgressID                string           `json:"multi_key_egress_id,omitempty"`
	MultiKeySwitchCooldownSeconds   int              `json:"multi_key_switch_cooldown_seconds,omitempty"`
	MultiKeyPerKeyLimitPerMinute    int              `json:"multi_key_per_key_limit_per_minute,omitempty"`
}

func (s legacyChannelSetting) hasLocalFields() bool {
	if s.Schedule != nil || len(s.PeakSkipModels) > 0 || s.CooldownSeconds != nil || s.DisableAutoBanOn429 {
		return true
	}
	if s.EgressMode != "" || len(s.EgressIDs) > 0 || s.EgressStrategy != "" || s.EgressStickyKey != "" {
		return true
	}
	if s.EgressFailoverEnabled || s.EgressRequired || s.MaxConcurrency != 0 || s.ConcurrencyQueueWaitMs != 0 {
		return true
	}
	if s.CompletionSensitiveCheckEnabled || s.MultiKeyEgressID != "" {
		return true
	}
	return s.MultiKeySwitchCooldownSeconds != 0 || s.MultiKeyPerKeyLimitPerMinute != 0
}

type legacyChannelRow struct {
	Id      int            `gorm:"column:id"`
	Setting sql.NullString `gorm:"column:setting"`
}

// Migrate creates the ext table when absent and copies local-only fields from
// channels.setting into ext_channel_policy rows that do not exist yet. Existing
// rows and channels.setting are never modified, so repeated runs are no-ops.
func Migrate(ctx context.Context, tx *gorm.DB) error {
	if tx == nil {
		return errors.New("channelpolicy migrate: database is not initialized")
	}
	if ctx != nil {
		tx = tx.WithContext(ctx)
	}
	if !tx.Migrator().HasTable(&ChannelPolicy{}) {
		if err := tx.AutoMigrate(&ChannelPolicy{}); err != nil {
			return fmt.Errorf("create %s: %w", ChannelPolicyTableName, err)
		}
	}
	if !tx.Migrator().HasTable("channels") {
		return nil
	}
	var rows []legacyChannelRow
	if err := tx.Table("channels").Select("id, setting").Find(&rows).Error; err != nil {
		return fmt.Errorf("read channels: %w", err)
	}
	var existingIDs []int
	if err := tx.Model(&ChannelPolicy{}).Pluck("channel_id", &existingIDs).Error; err != nil {
		return fmt.Errorf("read existing %s rows: %w", ChannelPolicyTableName, err)
	}
	existing := make(map[int]struct{}, len(existingIDs))
	for _, id := range existingIDs {
		existing[id] = struct{}{}
	}
	now := time.Now().Unix()
	toInsert := make([]ChannelPolicy, 0)
	for _, row := range rows {
		if _, ok := existing[row.Id]; ok {
			continue
		}
		policy, ok, err := policyFromLegacySetting(row.Id, row.Setting, now)
		if err != nil {
			common.SysError(common.LogText("channelpolicy migrate: skip channel #%d: %s", row.Id, err.Error()))
			continue
		}
		if !ok {
			continue
		}
		toInsert = append(toInsert, policy)
	}
	if len(toInsert) == 0 {
		return nil
	}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&toInsert).Error; err != nil {
		return fmt.Errorf("insert %s: %w", ChannelPolicyTableName, err)
	}
	return nil
}

func policyFromLegacySetting(channelID int, raw sql.NullString, now int64) (ChannelPolicy, bool, error) {
	if !raw.Valid || strings.TrimSpace(raw.String) == "" {
		return ChannelPolicy{}, false, nil
	}
	var legacy legacyChannelSetting
	if err := common.Unmarshal([]byte(raw.String), &legacy); err != nil {
		return ChannelPolicy{}, false, fmt.Errorf("invalid setting JSON: %w", err)
	}
	if !legacy.hasLocalFields() {
		return ChannelPolicy{}, false, nil
	}
	policy, err := policyFromLegacy(channelID, legacy, now)
	if err != nil {
		return ChannelPolicy{}, false, err
	}
	return policy, true, nil
}

func policyFromLegacy(channelID int, legacy legacyChannelSetting, now int64) (ChannelPolicy, error) {
	schedule := legacy.Schedule
	if schedule == nil {
		schedule = &ChannelSchedule{}
	}
	windowsJSON, err := marshalPolicyJSON(nonNilScheduleWindows(schedule.Windows))
	if err != nil {
		return ChannelPolicy{}, fmt.Errorf("encode schedule windows: %w", err)
	}
	peakJSON, err := marshalPolicyJSON(cleanStringList(legacy.PeakSkipModels))
	if err != nil {
		return ChannelPolicy{}, fmt.Errorf("encode peak skip models: %w", err)
	}
	egressJSON, err := marshalPolicyJSON(cleanStringList(legacy.EgressIDs))
	if err != nil {
		return ChannelPolicy{}, fmt.Errorf("encode egress ids: %w", err)
	}
	var cooldown *int
	if legacy.CooldownSeconds != nil {
		value := *legacy.CooldownSeconds
		cooldown = &value
	}
	return ChannelPolicy{
		ChannelId:                       channelID,
		ScheduleEnabled:                 schedule.Enabled,
		ScheduleTimezone:                strings.TrimSpace(schedule.Timezone),
		ScheduleWindows:                 windowsJSON,
		PeakSkipModels:                  peakJSON,
		CooldownSeconds:                 cooldown,
		DisableAutoBanOn429:             legacy.DisableAutoBanOn429,
		EgressMode:                      normalizeEgressModeValue(legacy.EgressMode),
		EgressIDs:                       egressJSON,
		EgressStrategy:                  strings.TrimSpace(legacy.EgressStrategy),
		EgressStickyKey:                 strings.TrimSpace(legacy.EgressStickyKey),
		EgressFailoverEnabled:           legacy.EgressFailoverEnabled,
		EgressRequired:                  legacy.EgressRequired,
		MaxConcurrency:                  legacy.MaxConcurrency,
		ConcurrencyQueueWaitMs:          legacy.ConcurrencyQueueWaitMs,
		CompletionSensitiveCheckEnabled: legacy.CompletionSensitiveCheckEnabled,
		MultiKeyEgressID:                strings.TrimSpace(legacy.MultiKeyEgressID),
		MultiKeySwitchCooldownSeconds:   legacy.MultiKeySwitchCooldownSeconds,
		MultiKeyPerKeyLimitPerMinute:    legacy.MultiKeyPerKeyLimitPerMinute,
		UpdatedAt:                       now,
	}, nil
}

func listChannelPolicies(db *gorm.DB) ([]ChannelPolicy, error) {
	var rows []ChannelPolicy
	if err := db.Order("channel_id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func findChannelPolicy(db *gorm.DB, channelID int) (*ChannelPolicy, bool, error) {
	var rows []ChannelPolicy
	if err := db.Where("channel_id = ?", channelID).Limit(1).Find(&rows).Error; err != nil {
		return nil, false, err
	}
	if len(rows) == 0 {
		return nil, false, nil
	}
	return &rows[0], true, nil
}

func saveChannelPolicy(ctx context.Context, db *gorm.DB, policy *ChannelPolicy) error {
	if ctx != nil {
		db = db.WithContext(ctx)
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var existing []ChannelPolicy
		if err := tx.Where("channel_id = ?", policy.ChannelId).Limit(1).Find(&existing).Error; err != nil {
			return err
		}
		if len(existing) == 0 {
			return tx.Create(policy).Error
		}
		var cooldown any
		if policy.CooldownSeconds != nil {
			cooldown = *policy.CooldownSeconds
		}
		updates := map[string]any{
			"schedule_enabled":                   policy.ScheduleEnabled,
			"schedule_timezone":                  policy.ScheduleTimezone,
			"schedule_windows":                   policy.ScheduleWindows,
			"peak_skip_models":                   policy.PeakSkipModels,
			"cooldown_seconds":                   cooldown,
			"disable_auto_ban_on_429":            policy.DisableAutoBanOn429,
			"egress_mode":                        policy.EgressMode,
			"egress_ids":                         policy.EgressIDs,
			"egress_strategy":                    policy.EgressStrategy,
			"egress_sticky_key":                  policy.EgressStickyKey,
			"egress_failover_enabled":            policy.EgressFailoverEnabled,
			"egress_required":                    policy.EgressRequired,
			"max_concurrency":                    policy.MaxConcurrency,
			"concurrency_queue_wait_ms":          policy.ConcurrencyQueueWaitMs,
			"completion_sensitive_check_enabled": policy.CompletionSensitiveCheckEnabled,
			"multi_key_egress_id":                policy.MultiKeyEgressID,
			"multi_key_switch_cooldown_seconds":  policy.MultiKeySwitchCooldownSeconds,
			"multi_key_per_key_limit_per_minute": policy.MultiKeyPerKeyLimitPerMinute,
			"updated_at":                         policy.UpdatedAt,
		}
		return tx.Model(&ChannelPolicy{}).Where("channel_id = ?", policy.ChannelId).Updates(updates).Error
	})
}

func marshalPolicyJSON(value any) (string, error) {
	data, err := common.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func nonNilScheduleWindows(windows []ChannelScheduleWindow) []ChannelScheduleWindow {
	if windows == nil {
		return []ChannelScheduleWindow{}
	}
	return windows
}

func cleanStringList(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func unmarshalStringList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	var out []string
	if err := common.UnmarshalJsonStr(raw, &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func unmarshalScheduleWindows(raw string) []ChannelScheduleWindow {
	if strings.TrimSpace(raw) == "" {
		return []ChannelScheduleWindow{}
	}
	var out []ChannelScheduleWindow
	if err := common.UnmarshalJsonStr(raw, &out); err != nil || out == nil {
		return []ChannelScheduleWindow{}
	}
	return out
}
