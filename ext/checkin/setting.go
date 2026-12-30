package checkin

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

const (
	CheckinTierBasic    = "basic"
	CheckinTierMedium   = "medium"
	CheckinTierAdvanced = "advanced"

	CheckinRewardRuleHighestEligible = "highest_eligible"
	CheckinRewardRuleLowestEligible  = "lowest_eligible"

	CheckinRewardModeFixedQuota  = "fixed_quota"
	CheckinRewardModeConsumeRate = "consume_rate"

	checkinSettingOptionPrefix = "checkin_setting."
)

// CheckinRewardBand 概率分段
type CheckinRewardBand struct {
	MinQuota int `json:"min_quota"`
	MaxQuota int `json:"max_quota"`
	Weight   int `json:"weight"`
}

type CheckinMilestoneReward struct {
	Days           int     `json:"days"`
	RewardRatio    float64 `json:"reward_ratio"`
	RewardCapQuota int     `json:"reward_cap_quota"`
}

type CheckinMakeupGrantRule struct {
	Days  int `json:"days"`
	Count int `json:"count"`
}

type CheckinTierConfig struct {
	Tier            string              `json:"tier"`
	TierName        string              `json:"tier_name"`
	Enabled         bool                `json:"enabled"`
	MinBalanceQuota int                 `json:"min_balance_quota"`
	MaxBalanceQuota int                 `json:"max_balance_quota"`
	MinConsumeQuota int                 `json:"min_consume_quota"`
	MaxConsumeQuota int                 `json:"max_consume_quota"`
	RewardMode      string              `json:"reward_mode"`
	RewardMinQuota  int                 `json:"reward_min_quota"`
	RewardMaxQuota  int                 `json:"reward_max_quota"`
	RewardBands     []CheckinRewardBand `json:"reward_bands"`
	RewardMinRatio  float64             `json:"reward_min_ratio"`
	RewardMaxRatio  float64             `json:"reward_max_ratio"`
	RewardCapQuota  int                 `json:"reward_cap_quota"`
}

// CheckinSetting 签到功能配置（与旧版 operation_setting.CheckinSetting 字段/JSON 一致）
type CheckinSetting struct {
	Enabled bool `json:"enabled"`

	Tiers []CheckinTierConfig `json:"tiers"`

	EntryMinBalanceQuota int                 `json:"entry_min_balance_quota"`
	EntryMaxBalanceQuota int                 `json:"entry_max_balance_quota"`
	EntryMinConsumeQuota int                 `json:"entry_min_consume_quota"`
	EntryMaxConsumeQuota int                 `json:"entry_max_consume_quota"`
	EntryMinQuota        int                 `json:"entry_min_quota"`
	EntryMaxQuota        int                 `json:"entry_max_quota"`
	EntryRewardBands     []CheckinRewardBand `json:"entry_reward_bands"`

	BasicMinBalanceQuota int                 `json:"basic_min_balance_quota"`
	BasicMaxBalanceQuota int                 `json:"basic_max_balance_quota"`
	BasicMinConsumeQuota int                 `json:"basic_min_consume_quota"`
	BasicMaxConsumeQuota int                 `json:"basic_max_consume_quota"`
	MinQuota             int                 `json:"min_quota"`
	MaxQuota             int                 `json:"max_quota"`
	BasicRewardBands     []CheckinRewardBand `json:"basic_reward_bands"`

	AdvancedEnabled         bool                `json:"advanced_enabled"`
	AdvancedMinBalanceQuota int                 `json:"advanced_min_balance_quota"`
	AdvancedMaxBalanceQuota int                 `json:"advanced_max_balance_quota"`
	AdvancedMinConsumeQuota int                 `json:"advanced_min_consume_quota"`
	AdvancedMaxConsumeQuota int                 `json:"advanced_max_consume_quota"`
	AdvancedMinQuota        int                 `json:"advanced_min_quota"`
	AdvancedMaxQuota        int                 `json:"advanced_max_quota"`
	AdvancedRewardBands     []CheckinRewardBand `json:"advanced_reward_bands"`

	MinIntervalHours       int     `json:"min_interval_hours"`
	WeeklyRewardCapQuota   int     `json:"weekly_reward_cap_quota"`
	DailyRewardBudgetRatio float64 `json:"daily_reward_budget_ratio"`
	RewardRule             string  `json:"reward_rule"`

	SoftPityProbabilities []float64                `json:"soft_pity_probabilities"`
	MilestoneRewards      []CheckinMilestoneReward `json:"milestone_rewards"`

	MakeupEnabled          bool                     `json:"makeup_enabled"`
	MakeupGrantIntervalDay int                      `json:"makeup_grant_interval_day"`
	MakeupGrantCount       int                      `json:"makeup_grant_count"`
	MakeupGrantRules       []CheckinMakeupGrantRule `json:"makeup_grant_rules"`
	MakeupMaxBackfillDays  int                      `json:"makeup_max_backfill_days"`
}

var (
	checkinSettingMu sync.RWMutex
	checkinSetting   = defaultCheckinSetting()
)

func quotaUnits(units float64) int {
	return common.QuotaFromFloat(units * common.QuotaPerUnit)
}

func defaultEntryRewardBands() []CheckinRewardBand {
	return []CheckinRewardBand{
		{MinQuota: quotaUnits(0.01), MaxQuota: quotaUnits(0.05), Weight: 72},
		{MinQuota: quotaUnits(0.05), MaxQuota: quotaUnits(0.12), Weight: 23},
		{MinQuota: quotaUnits(0.12), MaxQuota: quotaUnits(0.2), Weight: 5},
	}
}

func defaultBasicRewardBands() []CheckinRewardBand {
	return []CheckinRewardBand{
		{MinQuota: quotaUnits(0.05), MaxQuota: quotaUnits(0.2), Weight: 70},
		{MinQuota: quotaUnits(0.2), MaxQuota: quotaUnits(0.6), Weight: 25},
		{MinQuota: quotaUnits(0.6), MaxQuota: quotaUnits(1.0), Weight: 5},
	}
}

func defaultAdvancedRewardBands() []CheckinRewardBand {
	return []CheckinRewardBand{
		{MinQuota: quotaUnits(0.5), MaxQuota: quotaUnits(1.5), Weight: 65},
		{MinQuota: quotaUnits(1.5), MaxQuota: quotaUnits(3.0), Weight: 30},
		{MinQuota: quotaUnits(3.0), MaxQuota: quotaUnits(5.0), Weight: 5},
	}
}

func defaultCheckinSoftPityProbabilities() []float64 {
	return []float64{0.05, 0.05, 0.10, 0.15, 0.25, 0.40, 0.60, 0.80, 0.95, 1.0}
}

func defaultCheckinMilestoneRewards() []CheckinMilestoneReward {
	return []CheckinMilestoneReward{
		{Days: 7, RewardRatio: 0.01, RewardCapQuota: quotaUnits(5)},
		{Days: 14, RewardRatio: 0.01, RewardCapQuota: quotaUnits(10)},
		{Days: 30, RewardRatio: 0.03, RewardCapQuota: quotaUnits(30)},
		{Days: 60, RewardRatio: 0.05, RewardCapQuota: quotaUnits(50)},
	}
}

func defaultCheckinMakeupGrantRules() []CheckinMakeupGrantRule {
	return []CheckinMakeupGrantRule{{Days: 20, Count: 1}, {Days: 30, Count: 2}}
}

func defaultCheckinTiers() []CheckinTierConfig {
	return []CheckinTierConfig{
		{
			Tier: CheckinTierBasic, TierName: "基础签到", Enabled: true,
			MinBalanceQuota: quotaUnits(10), MaxBalanceQuota: quotaUnits(49),
			MinConsumeQuota: quotaUnits(5), MaxConsumeQuota: quotaUnits(29),
			RewardMode: CheckinRewardModeConsumeRate, RewardMinRatio: 0.01, RewardMaxRatio: 0.09,
			RewardCapQuota: quotaUnits(3), RewardMinQuota: quotaUnits(0.01), RewardMaxQuota: quotaUnits(3),
			RewardBands: defaultEntryRewardBands(),
		},
		{
			Tier: CheckinTierMedium, TierName: "中级签到", Enabled: true,
			MinBalanceQuota: quotaUnits(50), MaxBalanceQuota: quotaUnits(85),
			MinConsumeQuota: quotaUnits(30), MaxConsumeQuota: quotaUnits(49),
			RewardMode: CheckinRewardModeConsumeRate, RewardMinRatio: 0.02, RewardMaxRatio: 0.12,
			RewardCapQuota: quotaUnits(6), RewardMinQuota: quotaUnits(0.05), RewardMaxQuota: quotaUnits(6),
			RewardBands: defaultBasicRewardBands(),
		},
		{
			Tier: "plus", TierName: "进阶签到", Enabled: true,
			MinBalanceQuota: quotaUnits(86), MaxBalanceQuota: quotaUnits(99),
			MinConsumeQuota: quotaUnits(50), MaxConsumeQuota: quotaUnits(99),
			RewardMode: CheckinRewardModeConsumeRate, RewardMinRatio: 0.04, RewardMaxRatio: 0.15,
			RewardCapQuota: quotaUnits(15), RewardMinQuota: quotaUnits(0.1), RewardMaxQuota: quotaUnits(15),
			RewardBands: []CheckinRewardBand{
				{MinQuota: quotaUnits(0.1), MaxQuota: quotaUnits(2), Weight: 65},
				{MinQuota: quotaUnits(2), MaxQuota: quotaUnits(6), Weight: 30},
				{MinQuota: quotaUnits(6), MaxQuota: quotaUnits(15), Weight: 5},
			},
		},
		{
			Tier: CheckinTierAdvanced, TierName: "高级签到", Enabled: true,
			MinBalanceQuota: quotaUnits(100), MaxBalanceQuota: quotaUnits(150),
			MinConsumeQuota: quotaUnits(100), MaxConsumeQuota: 0,
			RewardMode: CheckinRewardModeConsumeRate, RewardMinRatio: 0.04, RewardMaxRatio: 0.18,
			RewardCapQuota: quotaUnits(18), RewardMinQuota: quotaUnits(0.5), RewardMaxQuota: quotaUnits(18),
			RewardBands: defaultAdvancedRewardBands(),
		},
	}
}

func defaultCheckinSetting() CheckinSetting {
	return CheckinSetting{
		Enabled: false,
		Tiers:   defaultCheckinTiers(),

		EntryMinBalanceQuota: quotaUnits(10),
		EntryMaxBalanceQuota: quotaUnits(49),
		EntryMinConsumeQuota: quotaUnits(5),
		EntryMaxConsumeQuota: quotaUnits(19),
		EntryMinQuota:        quotaUnits(0.01),
		EntryMaxQuota:        quotaUnits(0.2),
		EntryRewardBands:     defaultEntryRewardBands(),

		BasicMinBalanceQuota: quotaUnits(50),
		BasicMaxBalanceQuota: quotaUnits(85),
		BasicMinConsumeQuota: quotaUnits(20),
		BasicMaxConsumeQuota: quotaUnits(49),
		MinQuota:             quotaUnits(0.05),
		MaxQuota:             quotaUnits(1),
		BasicRewardBands:     defaultBasicRewardBands(),

		AdvancedEnabled:         true,
		AdvancedMinBalanceQuota: quotaUnits(100),
		AdvancedMaxBalanceQuota: quotaUnits(150),
		AdvancedMinConsumeQuota: quotaUnits(50),
		AdvancedMaxConsumeQuota: 0,
		AdvancedMinQuota:        quotaUnits(0.5),
		AdvancedMaxQuota:        quotaUnits(5),
		AdvancedRewardBands:     defaultAdvancedRewardBands(),

		MinIntervalHours:       24,
		WeeklyRewardCapQuota:   quotaUnits(3),
		DailyRewardBudgetRatio: 0.20,
		RewardRule:             CheckinRewardRuleHighestEligible,
		SoftPityProbabilities:  defaultCheckinSoftPityProbabilities(),
		MilestoneRewards:       defaultCheckinMilestoneRewards(),

		MakeupEnabled:          true,
		MakeupGrantIntervalDay: 20,
		MakeupGrantCount:       1,
		MakeupGrantRules:       defaultCheckinMakeupGrantRules(),
		MakeupMaxBackfillDays:  30,
	}
}

func cloneCheckinSetting(raw CheckinSetting) *CheckinSetting {
	cloned := raw
	cloned.Tiers = make([]CheckinTierConfig, len(raw.Tiers))
	for i := range raw.Tiers {
		cloned.Tiers[i] = raw.Tiers[i]
		cloned.Tiers[i].RewardBands = append([]CheckinRewardBand(nil), raw.Tiers[i].RewardBands...)
	}
	cloned.EntryRewardBands = append([]CheckinRewardBand(nil), raw.EntryRewardBands...)
	cloned.BasicRewardBands = append([]CheckinRewardBand(nil), raw.BasicRewardBands...)
	cloned.AdvancedRewardBands = append([]CheckinRewardBand(nil), raw.AdvancedRewardBands...)
	cloned.SoftPityProbabilities = append([]float64(nil), raw.SoftPityProbabilities...)
	cloned.MilestoneRewards = append([]CheckinMilestoneReward(nil), raw.MilestoneRewards...)
	cloned.MakeupGrantRules = append([]CheckinMakeupGrantRule(nil), raw.MakeupGrantRules...)
	return &cloned
}

// RegisterConfig initializes the rich check-in setting defaults. It never
// registers the upstream "checkin_setting" config name.
func RegisterConfig() {
	checkinSettingMu.Lock()
	checkinSetting = defaultCheckinSetting()
	checkinSettingMu.Unlock()
}

// GetCheckinSetting 获取签到配置（原始值副本）
func GetCheckinSetting() *CheckinSetting {
	checkinSettingMu.RLock()
	defer checkinSettingMu.RUnlock()
	return cloneCheckinSetting(checkinSetting)
}

// GetNormalizedCheckinSetting 获取归一化后的签到配置
func GetNormalizedCheckinSetting() CheckinSetting {
	checkinSettingMu.RLock()
	raw := cloneCheckinSetting(checkinSetting)
	checkinSettingMu.RUnlock()
	return normalizeCheckinSetting(raw)
}

// IsCheckinEnabled 是否启用签到功能
func IsCheckinEnabled() bool {
	checkinSettingMu.RLock()
	defer checkinSettingMu.RUnlock()
	return checkinSetting.Enabled
}

// GetCheckinQuotaRange 获取基础签到额度范围（兼容历史调用）
func GetCheckinQuotaRange() (minQuota, maxQuota int) {
	normalized := GetNormalizedCheckinSetting()
	return normalized.MinQuota, normalized.MaxQuota
}

func parseCheckinOptionBool(key, raw string) (bool, bool) {
	trimmed := strings.TrimSpace(raw)
	if value, err := strconv.ParseBool(trimmed); err == nil {
		return value, true
	}
	var value bool
	if err := common.UnmarshalJsonStr(trimmed, &value); err == nil {
		return value, true
	}
	common.SysError(common.LogText("checkin: invalid bool option %s: %q", key, raw))
	return false, false
}

func parseCheckinOptionInt(key, raw string) (int, bool) {
	trimmed := strings.TrimSpace(raw)
	if value, err := strconv.Atoi(trimmed); err == nil {
		return value, true
	}
	value, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) ||
		value < math.MinInt32 || value > float64(common.MaxWalletQuota) {
		common.SysError(common.LogText("checkin: invalid int option %s: %q", key, raw))
		return 0, false
	}
	return int(value), true
}

func parseCheckinOptionFloat(key, raw string) (float64, bool) {
	trimmed := strings.TrimSpace(raw)
	value, err := strconv.ParseFloat(trimmed, 64)
	if err != nil {
		common.SysError(common.LogText("checkin: invalid float option %s: %q", key, raw))
		return 0, false
	}
	return value, true
}

func parseCheckinOptionJSON(key, raw string, dst any) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		common.SysError(common.LogText("checkin: empty json option %s", key))
		return false
	}
	if err := common.UnmarshalJsonStr(trimmed, dst); err == nil {
		return true
	}
	if strings.HasPrefix(trimmed, `"`) {
		var inner string
		if err := common.UnmarshalJsonStr(trimmed, &inner); err == nil {
			if err := common.UnmarshalJsonStr(inner, dst); err == nil {
				return true
			}
		}
	}
	common.SysError(common.LogText("checkin: invalid json option %s, fallback to previous value", key))
	return false
}

func applyCheckinSettingOption(setting *CheckinSetting, key, raw string) (enabledPresent bool) {
	if key == "enabled" {
		if value, ok := parseCheckinOptionBool(key, raw); ok {
			setting.Enabled = value
			return true
		}
		return false
	}
	if key == "tiers" {
		var tiers []CheckinTierConfig
		if parseCheckinOptionJSON(key, raw, &tiers) {
			setting.Tiers = tiers
		}
		return false
	}
	if applyLegacyTierOption(setting, key, raw) {
		return false
	}
	applyExtendedCheckinOption(setting, key, raw)
	return false
}

func applyLegacyTierOption(setting *CheckinSetting, key, raw string) bool {
	switch key {
	case "entry_min_balance_quota":
		applyIntOption(&setting.EntryMinBalanceQuota, key, raw)
	case "entry_max_balance_quota":
		applyIntOption(&setting.EntryMaxBalanceQuota, key, raw)
	case "entry_min_consume_quota":
		applyIntOption(&setting.EntryMinConsumeQuota, key, raw)
	case "entry_max_consume_quota":
		applyIntOption(&setting.EntryMaxConsumeQuota, key, raw)
	case "entry_min_quota":
		applyIntOption(&setting.EntryMinQuota, key, raw)
	case "entry_max_quota":
		applyIntOption(&setting.EntryMaxQuota, key, raw)
	case "entry_reward_bands":
		applyBandsOption(&setting.EntryRewardBands, key, raw)
	case "basic_min_balance_quota":
		applyIntOption(&setting.BasicMinBalanceQuota, key, raw)
	case "basic_max_balance_quota":
		applyIntOption(&setting.BasicMaxBalanceQuota, key, raw)
	case "basic_min_consume_quota":
		applyIntOption(&setting.BasicMinConsumeQuota, key, raw)
	case "basic_max_consume_quota":
		applyIntOption(&setting.BasicMaxConsumeQuota, key, raw)
	case "min_quota":
		applyIntOption(&setting.MinQuota, key, raw)
	case "max_quota":
		applyIntOption(&setting.MaxQuota, key, raw)
	case "basic_reward_bands":
		applyBandsOption(&setting.BasicRewardBands, key, raw)
	case "advanced_enabled":
		if value, ok := parseCheckinOptionBool(key, raw); ok {
			setting.AdvancedEnabled = value
		}
	case "advanced_min_balance_quota":
		applyIntOption(&setting.AdvancedMinBalanceQuota, key, raw)
	case "advanced_max_balance_quota":
		applyIntOption(&setting.AdvancedMaxBalanceQuota, key, raw)
	case "advanced_min_consume_quota":
		applyIntOption(&setting.AdvancedMinConsumeQuota, key, raw)
	case "advanced_max_consume_quota":
		applyIntOption(&setting.AdvancedMaxConsumeQuota, key, raw)
	case "advanced_min_quota":
		applyIntOption(&setting.AdvancedMinQuota, key, raw)
	case "advanced_max_quota":
		applyIntOption(&setting.AdvancedMaxQuota, key, raw)
	case "advanced_reward_bands":
		applyBandsOption(&setting.AdvancedRewardBands, key, raw)
	default:
		return false
	}
	return true
}

func applyExtendedCheckinOption(setting *CheckinSetting, key, raw string) {
	switch key {
	case "min_interval_hours":
		applyIntOption(&setting.MinIntervalHours, key, raw)
	case "weekly_reward_cap_quota":
		applyIntOption(&setting.WeeklyRewardCapQuota, key, raw)
	case "daily_reward_budget_ratio":
		if value, ok := parseCheckinOptionFloat(key, raw); ok {
			setting.DailyRewardBudgetRatio = value
		}
	case "reward_rule":
		setting.RewardRule = strings.TrimSpace(raw)
	case "soft_pity_probabilities":
		var values []float64
		if parseCheckinOptionJSON(key, raw, &values) {
			setting.SoftPityProbabilities = values
		}
	case "milestone_rewards":
		var values []CheckinMilestoneReward
		if parseCheckinOptionJSON(key, raw, &values) {
			setting.MilestoneRewards = values
		}
	case "makeup_enabled":
		if value, ok := parseCheckinOptionBool(key, raw); ok {
			setting.MakeupEnabled = value
		}
	case "makeup_grant_interval_day":
		applyIntOption(&setting.MakeupGrantIntervalDay, key, raw)
	case "makeup_grant_count":
		applyIntOption(&setting.MakeupGrantCount, key, raw)
	case "makeup_grant_rules":
		var values []CheckinMakeupGrantRule
		if parseCheckinOptionJSON(key, raw, &values) {
			setting.MakeupGrantRules = values
		}
	case "makeup_max_backfill_days":
		applyIntOption(&setting.MakeupMaxBackfillDays, key, raw)
	}
}

func applyIntOption(dst *int, key, raw string) {
	if value, ok := parseCheckinOptionInt(key, raw); ok {
		*dst = value
	}
}

func applyBandsOption(dst *[]CheckinRewardBand, key, raw string) {
	var bands []CheckinRewardBand
	if parseCheckinOptionJSON(key, raw, &bands) {
		*dst = bands
	}
}

func loadCheckinSettingFromDB() (CheckinSetting, bool, error) {
	setting := defaultCheckinSetting()
	if model.DB == nil {
		return setting, false, fmt.Errorf("database is not initialized")
	}
	options, err := model.AllOption()
	if err != nil {
		return setting, false, err
	}
	enabledPresent := false
	for _, option := range options {
		if option == nil {
			continue
		}
		key, ok := strings.CutPrefix(option.Key, checkinSettingOptionPrefix)
		if !ok {
			continue
		}
		if applyCheckinSettingOption(&setting, key, option.Value) {
			enabledPresent = true
		}
	}
	return setting, enabledPresent, nil
}

func syncUpstreamCheckinEnabled(enabled bool) {
	upstream := operation_setting.GetCheckinSetting()
	if upstream == nil || upstream.Enabled == enabled {
		return
	}
	upstream.Enabled = enabled
	common.SysLog(common.LogText("checkin: synchronized upstream checkin_setting.enabled=%v from database option", enabled))
}

// RefreshCheckinSetting reloads all checkin_setting.* options from the main
// database. Parse failures keep defaults/previous values and log SysError.
func RefreshCheckinSetting() error {
	setting, enabledPresent, err := loadCheckinSettingFromDB()
	if err != nil {
		common.SysError(common.LogText("checkin: failed to load checkin_setting options: %s", err.Error()))
		setting = defaultCheckinSetting()
		enabledPresent = false
	}
	checkinSettingMu.Lock()
	checkinSetting = setting
	checkinSettingMu.Unlock()
	if enabledPresent {
		syncUpstreamCheckinEnabled(setting.Enabled)
	}
	return err
}

// RefreshCheckinSettingForTest exposes the same refresh path for tests.
func RefreshCheckinSettingForTest() error {
	return RefreshCheckinSetting()
}

// IsValidCheckinRewardRule 校验奖励规则是否合法
func IsValidCheckinRewardRule(rule string) bool {
	switch strings.ToLower(strings.TrimSpace(rule)) {
	case CheckinRewardRuleHighestEligible, CheckinRewardRuleLowestEligible:
		return true
	default:
		return false
	}
}

// ValidateCheckinRewardBands 校验概率分段
func ValidateCheckinRewardBands(bands []CheckinRewardBand, minQuota int, maxQuota int) error {
	if len(bands) == 0 {
		return fmt.Errorf("reward bands must contain at least one band")
	}
	if len(bands) > 20 {
		return fmt.Errorf("reward bands must not contain more than 20 bands")
	}
	if maxQuota < minQuota {
		return fmt.Errorf("invalid reward range: max is less than min")
	}
	validIntersectCount := 0
	for i := range bands {
		if bands[i].Weight <= 0 {
			return fmt.Errorf("reward band %d weight must be greater than 0", i+1)
		}
		if bands[i].MinQuota < 0 || bands[i].MaxQuota < 0 {
			return fmt.Errorf("reward band %d quota must not be negative", i+1)
		}
		if bands[i].MaxQuota < bands[i].MinQuota {
			return fmt.Errorf("reward band %d max_quota must not be less than min_quota", i+1)
		}
		if !(bands[i].MaxQuota < minQuota || bands[i].MinQuota > maxQuota) {
			validIntersectCount++
		}
	}
	if validIntersectCount == 0 {
		return fmt.Errorf("reward bands do not cover the tier reward range")
	}
	return nil
}

func ValidateCheckinSoftPityProbabilities(probabilities []float64) error {
	if len(probabilities) == 0 {
		return fmt.Errorf("soft pity probability table requires at least one entry")
	}
	if len(probabilities) > 100 {
		return fmt.Errorf("soft pity probability table must not contain more than 100 entries")
	}
	for i := range probabilities {
		p := probabilities[i]
		if math.IsNaN(p) || math.IsInf(p, 0) {
			return fmt.Errorf("soft pity probability entry %d is not a valid number", i+1)
		}
		if p < 0 || p > 1 {
			return fmt.Errorf("soft pity probability entry %d must be between 0 and 1", i+1)
		}
	}
	if probabilities[len(probabilities)-1] < 1 {
		return fmt.Errorf("soft pity probability table last entry must be 1")
	}
	return nil
}

func ValidateCheckinMilestoneRewards(rewards []CheckinMilestoneReward) error {
	if len(rewards) == 0 {
		return fmt.Errorf("milestone rewards require at least one entry")
	}
	if len(rewards) > 20 {
		return fmt.Errorf("milestone rewards must not contain more than 20 entries")
	}
	lastDays := 0
	seen := make(map[int]struct{}, len(rewards))
	for i := range rewards {
		reward := rewards[i]
		if reward.Days <= 0 {
			return fmt.Errorf("milestone reward %d days must be greater than 0", i+1)
		}
		if _, exists := seen[reward.Days]; exists {
			return fmt.Errorf("milestone days %d is duplicated", reward.Days)
		}
		seen[reward.Days] = struct{}{}
		if reward.Days < lastDays {
			return fmt.Errorf("milestone rewards must be ordered by ascending days")
		}
		lastDays = reward.Days
		if math.IsNaN(reward.RewardRatio) || math.IsInf(reward.RewardRatio, 0) {
			return fmt.Errorf("milestone reward %d ratio is not a valid number", i+1)
		}
		if reward.RewardRatio < 0 || reward.RewardRatio > 1 {
			return fmt.Errorf("milestone reward %d ratio must be between 0 and 1", i+1)
		}
		if reward.RewardCapQuota < 0 {
			return fmt.Errorf("milestone reward %d cap must not be negative", i+1)
		}
	}
	return nil
}

func ValidateCheckinMakeupGrantRules(rules []CheckinMakeupGrantRule) error {
	if len(rules) == 0 {
		return nil
	}
	lastDays := 0
	seen := make(map[int]struct{}, len(rules))
	for i := range rules {
		rule := rules[i]
		if rule.Days <= 0 {
			return fmt.Errorf("makeup grant rule %d days must be greater than 0", i+1)
		}
		if rule.Days > 3650 {
			return fmt.Errorf("makeup grant rule %d days must not exceed 3650", i+1)
		}
		if rule.Count <= 0 {
			return fmt.Errorf("makeup grant rule %d count must be greater than 0", i+1)
		}
		if rule.Count > 100 {
			return fmt.Errorf("makeup grant rule %d count must not exceed 100", i+1)
		}
		if _, exists := seen[rule.Days]; exists {
			return fmt.Errorf("makeup grant rule days %d is duplicated", rule.Days)
		}
		seen[rule.Days] = struct{}{}
		if rule.Days < lastDays {
			return fmt.Errorf("makeup grant rules must be ordered by ascending days")
		}
		lastDays = rule.Days
	}
	return nil
}

func IsValidCheckinRewardMode(mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case CheckinRewardModeFixedQuota, CheckinRewardModeConsumeRate:
		return true
	default:
		return false
	}
}

func ValidateCheckinTiers(tiers []CheckinTierConfig) error {
	enabledCount := 0
	seen := make(map[string]struct{}, len(tiers))
	lastMinConsume := 0
	for i := range tiers {
		tier := tiers[i]
		tierKey := strings.TrimSpace(tier.Tier)
		if tierKey == "" {
			return fmt.Errorf("checkin tier %d must not be empty", i+1)
		}
		if _, exists := seen[tierKey]; exists {
			return fmt.Errorf("checkin tier %s is duplicated", tierKey)
		}
		seen[tierKey] = struct{}{}
		if !tier.Enabled {
			continue
		}
		enabledCount++
		if err := validateEnabledCheckinTier(tier, tierKey, lastMinConsume); err != nil {
			return err
		}
		lastMinConsume = tier.MinConsumeQuota
	}
	if enabledCount == 0 {
		return fmt.Errorf("at least one checkin tier must be enabled")
	}
	return nil
}

func validateEnabledCheckinTier(tier CheckinTierConfig, tierKey string, lastMinConsume int) error {
	if tier.MinBalanceQuota < 0 || tier.MaxBalanceQuota < 0 ||
		tier.MinConsumeQuota < 0 || tier.MaxConsumeQuota < 0 {
		return fmt.Errorf("checkin tier %s thresholds must not be negative", tierKey)
	}
	if tier.MaxBalanceQuota > 0 && tier.MaxBalanceQuota < tier.MinBalanceQuota {
		return fmt.Errorf("checkin tier %s max balance quota must not be less than min balance quota", tierKey)
	}
	if tier.MaxConsumeQuota > 0 && tier.MaxConsumeQuota < tier.MinConsumeQuota {
		return fmt.Errorf("checkin tier %s max consume quota must not be less than min consume quota", tierKey)
	}
	if tier.MinConsumeQuota < lastMinConsume {
		return fmt.Errorf("checkin tiers must be ordered by ascending min consume quota")
	}
	if !IsValidCheckinRewardMode(tier.RewardMode) {
		return fmt.Errorf("checkin tier %s reward mode is invalid", tierKey)
	}
	if tier.RewardMinQuota < 0 || tier.RewardMaxQuota < 0 || tier.RewardCapQuota < 0 {
		return fmt.Errorf("checkin tier %s reward quota must not be negative", tierKey)
	}
	if tier.RewardMaxQuota < tier.RewardMinQuota {
		return fmt.Errorf("checkin tier %s max reward must not be less than min reward", tierKey)
	}
	if math.IsNaN(tier.RewardMinRatio) || math.IsInf(tier.RewardMinRatio, 0) ||
		math.IsNaN(tier.RewardMaxRatio) || math.IsInf(tier.RewardMaxRatio, 0) {
		return fmt.Errorf("checkin tier %s reward ratio is not a valid number", tierKey)
	}
	if tier.RewardMinRatio < 0 || tier.RewardMaxRatio < 0 || tier.RewardMaxRatio > 1 {
		return fmt.Errorf("checkin tier %s reward ratio must be between 0 and 1", tierKey)
	}
	if tier.RewardMaxRatio < tier.RewardMinRatio {
		return fmt.Errorf("checkin tier %s max reward ratio must not be less than min reward ratio", tierKey)
	}
	if err := ValidateCheckinRewardBands(tier.RewardBands, tier.RewardMinQuota, tier.RewardMaxQuota); err != nil {
		return fmt.Errorf("checkin tier %s reward bands invalid: %w", tierKey, err)
	}
	return nil
}

// GetRewardBandsByTier 获取指定等级的概率分段
func GetRewardBandsByTier(setting CheckinSetting, tier string) []CheckinRewardBand {
	for i := range setting.Tiers {
		if setting.Tiers[i].Tier == tier {
			return append([]CheckinRewardBand(nil), setting.Tiers[i].RewardBands...)
		}
	}
	switch tier {
	case CheckinTierAdvanced:
		return append([]CheckinRewardBand(nil), setting.AdvancedRewardBands...)
	case CheckinTierMedium:
		return append([]CheckinRewardBand(nil), setting.BasicRewardBands...)
	default:
		return append([]CheckinRewardBand(nil), setting.EntryRewardBands...)
	}
}

func GetCheckinSoftPityProbability(setting CheckinSetting, missCount int) float64 {
	probabilities := setting.SoftPityProbabilities
	if len(probabilities) == 0 {
		probabilities = defaultCheckinSoftPityProbabilities()
	}
	if missCount < 0 {
		missCount = 0
	}
	if missCount >= len(probabilities) {
		return probabilities[len(probabilities)-1]
	}
	return probabilities[missCount]
}

func GetCheckinMilestoneReward(setting CheckinSetting, days int) (CheckinMilestoneReward, bool) {
	for i := range setting.MilestoneRewards {
		if setting.MilestoneRewards[i].Days == days {
			return setting.MilestoneRewards[i], true
		}
	}
	return CheckinMilestoneReward{}, false
}

func GetNextCheckinMilestoneReward(setting CheckinSetting, currentStreakDays int) (CheckinMilestoneReward, bool) {
	for i := range setting.MilestoneRewards {
		if setting.MilestoneRewards[i].Days > currentStreakDays {
			return setting.MilestoneRewards[i], true
		}
	}
	return CheckinMilestoneReward{}, false
}
