package channelpolicy

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// PolicyPayload uses the legacy channels.setting field names so the web console
// can read and write a policy with the shape it already knows.
type PolicyPayload struct {
	ChannelId                       int              `json:"channel_id"`
	Schedule                        *ChannelSchedule `json:"schedule"`
	PeakSkipModels                  []string         `json:"peak_skip_models"`
	CooldownSeconds                 *int             `json:"cooldown_seconds"`
	DisableAutoBanOn429             bool             `json:"disable_auto_ban_on_429"`
	EgressMode                      string           `json:"egress_mode"`
	EgressIDs                       []string         `json:"egress_ids"`
	EgressStrategy                  string           `json:"egress_strategy"`
	EgressStickyKey                 string           `json:"egress_sticky_key"`
	EgressFailoverEnabled           bool             `json:"egress_failover_enabled"`
	EgressRequired                  bool             `json:"egress_required"`
	MaxConcurrency                  int              `json:"max_concurrency"`
	ConcurrencyQueueWaitMs          int              `json:"concurrency_queue_wait_ms"`
	CompletionSensitiveCheckEnabled bool             `json:"completion_sensitive_check_enabled"`
	MultiKeyEgressID                string           `json:"multi_key_egress_id"`
	MultiKeySwitchCooldownSeconds   int              `json:"multi_key_switch_cooldown_seconds"`
	MultiKeyPerKeyLimitPerMinute    int              `json:"multi_key_per_key_limit_per_minute"`
	UpdatedAt                       int64            `json:"updated_at"`
}

func defaultPolicyPayload(channelID int) PolicyPayload {
	return PolicyPayload{
		ChannelId:      channelID,
		Schedule:       &ChannelSchedule{Windows: []ChannelScheduleWindow{}},
		PeakSkipModels: []string{},
		EgressMode:     "default",
		EgressIDs:      []string{},
	}
}

func policyToPayload(policy ChannelPolicy) PolicyPayload {
	return PolicyPayload{
		ChannelId: policy.ChannelId,
		Schedule: &ChannelSchedule{
			Enabled:  policy.ScheduleEnabled,
			Timezone: policy.ScheduleTimezone,
			Windows:  unmarshalScheduleWindows(policy.ScheduleWindows),
		},
		PeakSkipModels:                  unmarshalStringList(policy.PeakSkipModels),
		CooldownSeconds:                 cloneIntPointer(policy.CooldownSeconds),
		DisableAutoBanOn429:             policy.DisableAutoBanOn429,
		EgressMode:                      normalizeEgressModeValue(policy.EgressMode),
		EgressIDs:                       unmarshalStringList(policy.EgressIDs),
		EgressStrategy:                  policy.EgressStrategy,
		EgressStickyKey:                 policy.EgressStickyKey,
		EgressFailoverEnabled:           policy.EgressFailoverEnabled,
		EgressRequired:                  policy.EgressRequired,
		MaxConcurrency:                  policy.MaxConcurrency,
		ConcurrencyQueueWaitMs:          policy.ConcurrencyQueueWaitMs,
		CompletionSensitiveCheckEnabled: policy.CompletionSensitiveCheckEnabled,
		MultiKeyEgressID:                policy.MultiKeyEgressID,
		MultiKeySwitchCooldownSeconds:   policy.MultiKeySwitchCooldownSeconds,
		MultiKeyPerKeyLimitPerMinute:    policy.MultiKeyPerKeyLimitPerMinute,
		UpdatedAt:                       policy.UpdatedAt,
	}
}

func policyFromPayload(channelID int, payload PolicyPayload, now int64) (ChannelPolicy, error) {
	schedule := payload.Schedule
	if schedule == nil {
		schedule = &ChannelSchedule{}
	}
	windowsJSON, err := marshalPolicyJSON(nonNilScheduleWindows(schedule.Windows))
	if err != nil {
		return ChannelPolicy{}, fmt.Errorf("encode schedule windows: %w", err)
	}
	peakJSON, err := marshalPolicyJSON(nonNilStrings(payload.PeakSkipModels))
	if err != nil {
		return ChannelPolicy{}, fmt.Errorf("encode peak skip models: %w", err)
	}
	egressJSON, err := marshalPolicyJSON(nonNilStrings(payload.EgressIDs))
	if err != nil {
		return ChannelPolicy{}, fmt.Errorf("encode egress ids: %w", err)
	}
	var cooldown *int
	if payload.CooldownSeconds != nil {
		value := *payload.CooldownSeconds
		cooldown = &value
	}
	return ChannelPolicy{
		ChannelId:                       channelID,
		ScheduleEnabled:                 schedule.Enabled,
		ScheduleTimezone:                strings.TrimSpace(schedule.Timezone),
		ScheduleWindows:                 windowsJSON,
		PeakSkipModels:                  peakJSON,
		CooldownSeconds:                 cooldown,
		DisableAutoBanOn429:             payload.DisableAutoBanOn429,
		EgressMode:                      normalizeEgressModeValue(payload.EgressMode),
		EgressIDs:                       egressJSON,
		EgressStrategy:                  strings.TrimSpace(payload.EgressStrategy),
		EgressStickyKey:                 strings.TrimSpace(payload.EgressStickyKey),
		EgressFailoverEnabled:           payload.EgressFailoverEnabled,
		EgressRequired:                  payload.EgressRequired,
		MaxConcurrency:                  payload.MaxConcurrency,
		ConcurrencyQueueWaitMs:          payload.ConcurrencyQueueWaitMs,
		CompletionSensitiveCheckEnabled: payload.CompletionSensitiveCheckEnabled,
		MultiKeyEgressID:                strings.TrimSpace(payload.MultiKeyEgressID),
		MultiKeySwitchCooldownSeconds:   payload.MultiKeySwitchCooldownSeconds,
		MultiKeyPerKeyLimitPerMinute:    payload.MultiKeyPerKeyLimitPerMinute,
		UpdatedAt:                       now,
	}, nil
}

func normalizePolicyPayload(payload *PolicyPayload) error {
	if payload == nil {
		return errors.New("policy is required")
	}
	if err := normalizePolicyNumbers(payload); err != nil {
		return err
	}
	if err := normalizePolicySchedule(payload.Schedule); err != nil {
		return err
	}
	models, err := normalizePeakSkipModels(payload.PeakSkipModels)
	if err != nil {
		return err
	}
	payload.PeakSkipModels = models
	mode, err := normalizeEgressMode(payload.EgressMode)
	if err != nil {
		return err
	}
	payload.EgressMode = mode
	strategy, err := normalizeEgressStrategy(payload.EgressStrategy)
	if err != nil {
		return err
	}
	payload.EgressStrategy = strategy
	ids, err := normalizeEgressIDs(payload.EgressIDs)
	if err != nil {
		return err
	}
	payload.EgressIDs = ids
	payload.EgressStickyKey = strings.TrimSpace(payload.EgressStickyKey)
	if len(payload.EgressStickyKey) > 255 {
		return errors.New("egress_sticky_key must be at most 255 characters")
	}
	payload.MultiKeyEgressID = strings.TrimSpace(payload.MultiKeyEgressID)
	if len(payload.MultiKeyEgressID) > 128 {
		return errors.New("multi_key_egress_id must be at most 128 characters")
	}
	if payload.Schedule == nil {
		payload.Schedule = &ChannelSchedule{Windows: []ChannelScheduleWindow{}}
	}
	if payload.Schedule.Windows == nil {
		payload.Schedule.Windows = []ChannelScheduleWindow{}
	}
	return nil
}

func normalizePolicyNumbers(payload *PolicyPayload) error {
	if payload.CooldownSeconds != nil && (*payload.CooldownSeconds < 0 || *payload.CooldownSeconds > MaxChannelCooldownSeconds) {
		return fmt.Errorf("cooldown_seconds must be between 0 and %d", MaxChannelCooldownSeconds)
	}
	if payload.MaxConcurrency < 0 {
		return errors.New("max_concurrency must be non-negative")
	}
	if payload.ConcurrencyQueueWaitMs < 0 {
		return errors.New("concurrency_queue_wait_ms must be non-negative")
	}
	if payload.MultiKeySwitchCooldownSeconds < 0 {
		return errors.New("multi_key_switch_cooldown_seconds must be non-negative")
	}
	if payload.MultiKeyPerKeyLimitPerMinute < 0 {
		return errors.New("multi_key_per_key_limit_per_minute must be non-negative")
	}
	return nil
}

func normalizePolicySchedule(schedule *ChannelSchedule) error {
	if schedule == nil {
		return nil
	}
	schedule.Timezone = strings.TrimSpace(schedule.Timezone)
	for i := range schedule.Windows {
		schedule.Windows[i].Start = strings.TrimSpace(schedule.Windows[i].Start)
		schedule.Windows[i].End = strings.TrimSpace(schedule.Windows[i].End)
	}
	return schedule.Validate()
}

func normalizePeakSkipModels(models []string) ([]string, error) {
	out := make([]string, 0, len(models))
	seen := make(map[string]struct{}, len(models))
	for i, modelName := range models {
		name := strings.TrimSpace(modelName)
		if name == "" {
			return nil, fmt.Errorf("peak_skip_models[%d] must not be empty", i)
		}
		if _, duplicated := seen[name]; duplicated {
			return nil, fmt.Errorf("peak_skip_models contains duplicate model %q", name)
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out, nil
}

func normalizeEgressIDs(ids []string) ([]string, error) {
	out := make([]string, 0, len(ids))
	for i, id := range ids {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			return nil, fmt.Errorf("egress_ids[%d] must not be empty", i)
		}
		out = append(out, trimmed)
	}
	return out, nil
}

func normalizeEgressMode(mode string) (string, error) {
	normalized := normalizeEgressModeValue(mode)
	switch normalized {
	case "default", "fixed", "pool":
		return normalized, nil
	default:
		return "", fmt.Errorf("egress_mode must be one of default, fixed, pool")
	}
}

func normalizeEgressModeValue(mode string) string {
	normalized := strings.ToLower(strings.TrimSpace(mode))
	if normalized == "" {
		return "default"
	}
	return normalized
}

func normalizeEgressStrategy(strategy string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(strategy))
	switch normalized {
	case "", "fixed", "weighted_random", "sticky_conversation", "failover", "health_weighted":
		return normalized, nil
	default:
		return "", fmt.Errorf("egress_strategy is invalid: %s", strategy)
	}
}

func cloneIntPointer(value *int) *int {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func parseChannelID(c *gin.Context) (int, bool) {
	channelID, err := strconv.Atoi(strings.TrimSpace(c.Param("channel_id")))
	if err != nil || channelID <= 0 {
		common.ApiError(c, common.NewMessage("Invalid channel id"))
		return 0, false
	}
	return channelID, true
}

func decodeJSONBody(c *gin.Context, dest any) error {
	if c == nil || c.Request == nil || c.Request.Body == nil {
		return errors.New("request body is required")
	}
	return common.DecodeJsonBody(c.Request.Body, dest)
}

func requestContext(c *gin.Context) context.Context {
	if c != nil && c.Request != nil {
		return c.Request.Context()
	}
	return context.Background()
}

func ListChannelPolicies(c *gin.Context) {
	db := model.DB
	if db == nil {
		common.ApiError(c, common.NewMessage("Database is not initialized"))
		return
	}
	rows, err := listChannelPolicies(db.WithContext(requestContext(c)))
	if err != nil {
		common.ApiError(c, common.NewMessage("Failed to load channel policies"))
		return
	}
	payloads := make([]PolicyPayload, 0, len(rows))
	for _, row := range rows {
		payloads = append(payloads, policyToPayload(row))
	}
	common.ApiSuccess(c, payloads)
}

func GetChannelPolicy(c *gin.Context) {
	channelID, ok := parseChannelID(c)
	if !ok {
		return
	}
	db := model.DB
	if db == nil {
		common.ApiError(c, common.NewMessage("Database is not initialized"))
		return
	}
	policy, found, err := findChannelPolicy(db.WithContext(requestContext(c)), channelID)
	if err != nil {
		common.ApiError(c, common.NewMessage("Failed to load channel policy"))
		return
	}
	if !found {
		common.ApiSuccess(c, defaultPolicyPayload(channelID))
		return
	}
	common.ApiSuccess(c, policyToPayload(*policy))
}

func UpdateChannelPolicy(c *gin.Context) {
	channelID, ok := parseChannelID(c)
	if !ok {
		return
	}
	var payload PolicyPayload
	if err := decodeJSONBody(c, &payload); err != nil {
		common.ApiError(c, common.NewMessage("Invalid request body"))
		return
	}
	if err := normalizePolicyPayload(&payload); err != nil {
		common.ApiError(c, common.NewMessage("Invalid channel policy: {{reason}}", map[string]any{"reason": err.Error()}))
		return
	}
	db := model.DB
	if db == nil {
		common.ApiError(c, common.NewMessage("Database is not initialized"))
		return
	}
	policy, err := policyFromPayload(channelID, payload, time.Now().Unix())
	if err != nil {
		common.ApiError(c, common.NewMessage("Failed to encode channel policy"))
		return
	}
	ctx := requestContext(c)
	if err := saveChannelPolicy(ctx, db, &policy); err != nil {
		common.ApiError(c, common.NewMessage("Failed to save channel policy"))
		return
	}
	if err := RefreshPolicyCache(ctx); err != nil {
		common.SysError(common.LogText("channelpolicy: refresh cache after save failed: %s", err.Error()))
	}
	model.BumpSyncTopic(ChannelPolicySyncTopic)
	common.ApiSuccessT(c, "Channel policy saved", policyToPayload(policy))
}

func ClearChannelPolicyCooldown(c *gin.Context) {
	channelID, ok := parseChannelID(c)
	if !ok {
		return
	}
	ClearChannelCooldown(channelID)
	common.ApiSuccessT(c, "Channel cooldown cleared", gin.H{"channel_id": channelID})
}

func GetPeakSetting(c *gin.Context) {
	common.ApiSuccess(c, Get())
}

func UpdatePeakSetting(c *gin.Context) {
	if model.DB == nil {
		common.ApiError(c, common.NewMessage("Database is not initialized"))
		return
	}
	var setting PeakSetting
	if err := decodeJSONBody(c, &setting); err != nil {
		common.ApiError(c, common.NewMessage("Invalid request body"))
		return
	}
	setting.Timezone = strings.TrimSpace(setting.Timezone)
	if setting.Windows == nil {
		setting.Windows = []ChannelScheduleWindow{}
	}
	if err := ValidatePeakSetting(setting); err != nil {
		common.ApiError(c, common.NewMessage("Invalid peak setting: {{reason}}", map[string]any{"reason": err.Error()}))
		return
	}
	windowsJSON, err := common.Marshal(setting.Windows)
	if err != nil {
		common.ApiError(c, common.NewMessage("Failed to encode peak setting"))
		return
	}
	updates := []struct {
		key   string
		value string
	}{
		{PeakSettingOptionEnabled, strconv.FormatBool(setting.Enabled)},
		{PeakSettingOptionTimezone, setting.Timezone},
		{PeakSettingOptionWindows, string(windowsJSON)},
	}
	for _, item := range updates {
		if err := model.UpdateOption(item.key, item.value); err != nil {
			common.ApiError(c, common.NewMessage("Failed to save peak setting"))
			return
		}
	}
	ReloadPeakSetting()
	model.BumpSyncTopic(ChannelPolicySyncTopic)
	common.ApiSuccessT(c, "Peak setting saved", Get())
}
