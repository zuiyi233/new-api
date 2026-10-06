package operation_setting

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"golang.org/x/text/encoding/charmap"
)

const (
	CheckinTierBasic    = "basic"
	CheckinTierMedium   = "medium"
	CheckinTierAdvanced = "advanced"

	CheckinRewardRuleHighestEligible = "highest_eligible"
	CheckinRewardRuleLowestEligible  = "lowest_eligible"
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

const (
	CheckinRewardModeFixedQuota  = "fixed_quota"
	CheckinRewardModeConsumeRate = "consume_rate"
)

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

// CheckinSetting 签到功能配置
type CheckinSetting struct {
	Enabled bool `json:"enabled"` // 是否启用签到功能

	// 动态签到档位。配置后优先使用这里的任意多档配置；为空时回退到旧三档字段。
	Tiers []CheckinTierConfig `json:"tiers"`

	// 基础签到（低门槛档）
	EntryMinBalanceQuota int                 `json:"entry_min_balance_quota"` // 基础签到余额解锁门槛（兼容抽奖分层）
	EntryMaxBalanceQuota int                 `json:"entry_max_balance_quota"` // 基础签到余额上限（0 表示不限制）
	EntryMinConsumeQuota int                 `json:"entry_min_consume_quota"` // 基础签到今日消费解锁门槛
	EntryMaxConsumeQuota int                 `json:"entry_max_consume_quota"` // 基础签到今日消费上限（0 表示不限制）
	EntryMinQuota        int                 `json:"entry_min_quota"`         // 基础签到最小奖励
	EntryMaxQuota        int                 `json:"entry_max_quota"`         // 基础签到最大奖励
	EntryRewardBands     []CheckinRewardBand `json:"entry_reward_bands"`      // 基础签到概率分布

	// 中级签到（兼容历史字段 basic_*/min_quota/max_quota）
	BasicMinBalanceQuota int                 `json:"basic_min_balance_quota"` // 中级签到余额解锁门槛（兼容抽奖分层）
	BasicMaxBalanceQuota int                 `json:"basic_max_balance_quota"` // 中级签到余额上限（0 表示不限制）
	BasicMinConsumeQuota int                 `json:"basic_min_consume_quota"` // 中级签到今日消费解锁门槛
	BasicMaxConsumeQuota int                 `json:"basic_max_consume_quota"` // 中级签到今日消费上限（0 表示不限制）
	MinQuota             int                 `json:"min_quota"`               // 中级签到最小奖励
	MaxQuota             int                 `json:"max_quota"`               // 中级签到最大奖励
	BasicRewardBands     []CheckinRewardBand `json:"basic_reward_bands"`      // 中级签到概率分布

	// 高级签到
	AdvancedEnabled         bool                `json:"advanced_enabled"`           // 是否启用高级签到
	AdvancedMinBalanceQuota int                 `json:"advanced_min_balance_quota"` // 高级签到余额解锁门槛（兼容抽奖分层）
	AdvancedMaxBalanceQuota int                 `json:"advanced_max_balance_quota"` // 高级签到余额上限（0 表示不限制）
	AdvancedMinConsumeQuota int                 `json:"advanced_min_consume_quota"` // 高级签到今日消费解锁门槛
	AdvancedMaxConsumeQuota int                 `json:"advanced_max_consume_quota"` // 高级签到今日消费上限（0 表示不限制）
	AdvancedMinQuota        int                 `json:"advanced_min_quota"`         // 高级签到最小奖励
	AdvancedMaxQuota        int                 `json:"advanced_max_quota"`         // 高级签到最大奖励
	AdvancedRewardBands     []CheckinRewardBand `json:"advanced_reward_bands"`      // 高级签到概率分布

	// 频率限制（小时）
	MinIntervalHours int `json:"min_interval_hours"`
	// 周奖励封顶（0 表示不限制）
	WeeklyRewardCapQuota int `json:"weekly_reward_cap_quota"`
	// 每日全站签到奖励预算比例（0 表示不限制）。预算 = 今日全站净消费 * 该比例。
	DailyRewardBudgetRatio float64 `json:"daily_reward_budget_ratio"`

	// 奖励发放规则：highest_eligible / lowest_eligible
	RewardRule string `json:"reward_rule"`

	// 软保底：索引 = 连续未暴击次数，值 = 下次命中当前档位上限的概率（0~1）
	SoftPityProbabilities []float64 `json:"soft_pity_probabilities"`
	// 连续签到里程碑奖励
	MilestoneRewards []CheckinMilestoneReward `json:"milestone_rewards"`

	// 补签卡设置。补签只补连续记录，不发放普通签到奖励，避免补签套利。
	MakeupEnabled          bool                     `json:"makeup_enabled"`
	MakeupGrantIntervalDay int                      `json:"makeup_grant_interval_day"`
	MakeupGrantCount       int                      `json:"makeup_grant_count"`
	MakeupGrantRules       []CheckinMakeupGrantRule `json:"makeup_grant_rules"`
	MakeupMaxBackfillDays  int                      `json:"makeup_max_backfill_days"`
}

func defaultEntryRewardBands() []CheckinRewardBand {
	return []CheckinRewardBand{
		{
			MinQuota: int(0.01 * common.QuotaPerUnit),
			MaxQuota: int(0.05 * common.QuotaPerUnit),
			Weight:   72,
		},
		{
			MinQuota: int(0.05 * common.QuotaPerUnit),
			MaxQuota: int(0.12 * common.QuotaPerUnit),
			Weight:   23,
		},
		{
			MinQuota: int(0.12 * common.QuotaPerUnit),
			MaxQuota: int(0.2 * common.QuotaPerUnit),
			Weight:   5,
		},
	}
}

func defaultBasicRewardBands() []CheckinRewardBand {
	return []CheckinRewardBand{
		{
			MinQuota: int(0.05 * common.QuotaPerUnit),
			MaxQuota: int(0.2 * common.QuotaPerUnit),
			Weight:   70,
		},
		{
			MinQuota: int(0.2 * common.QuotaPerUnit),
			MaxQuota: int(0.6 * common.QuotaPerUnit),
			Weight:   25,
		},
		{
			MinQuota: int(0.6 * common.QuotaPerUnit),
			MaxQuota: int(1.0 * common.QuotaPerUnit),
			Weight:   5,
		},
	}
}

func defaultAdvancedRewardBands() []CheckinRewardBand {
	return []CheckinRewardBand{
		{
			MinQuota: int(0.5 * common.QuotaPerUnit),
			MaxQuota: int(1.5 * common.QuotaPerUnit),
			Weight:   65,
		},
		{
			MinQuota: int(1.5 * common.QuotaPerUnit),
			MaxQuota: int(3.0 * common.QuotaPerUnit),
			Weight:   30,
		},
		{
			MinQuota: int(3.0 * common.QuotaPerUnit),
			MaxQuota: int(5.0 * common.QuotaPerUnit),
			Weight:   5,
		},
	}
}

func defaultCheckinSoftPityProbabilities() []float64 {
	return []float64{0.05, 0.05, 0.10, 0.15, 0.25, 0.40, 0.60, 0.80, 0.95, 1.0}
}

func defaultCheckinMilestoneRewards() []CheckinMilestoneReward {
	return []CheckinMilestoneReward{
		{
			Days:           7,
			RewardRatio:    0.01,
			RewardCapQuota: int(5 * common.QuotaPerUnit),
		},
		{
			Days:           14,
			RewardRatio:    0.01,
			RewardCapQuota: int(10 * common.QuotaPerUnit),
		},
		{
			Days:           30,
			RewardRatio:    0.03,
			RewardCapQuota: int(30 * common.QuotaPerUnit),
		},
		{
			Days:           60,
			RewardRatio:    0.05,
			RewardCapQuota: int(50 * common.QuotaPerUnit),
		},
	}
}

func defaultCheckinMakeupGrantRules() []CheckinMakeupGrantRule {
	return []CheckinMakeupGrantRule{
		{Days: 20, Count: 1},
		{Days: 30, Count: 2},
	}
}

func defaultCheckinTiers() []CheckinTierConfig {
	return []CheckinTierConfig{
		{
			Tier:            CheckinTierBasic,
			TierName:        "基础签到",
			Enabled:         true,
			MinBalanceQuota: int(10 * common.QuotaPerUnit),
			MaxBalanceQuota: int(49 * common.QuotaPerUnit),
			MinConsumeQuota: int(5 * common.QuotaPerUnit),
			MaxConsumeQuota: int(29 * common.QuotaPerUnit),
			RewardMode:      CheckinRewardModeConsumeRate,
			RewardMinRatio:  0.01,
			RewardMaxRatio:  0.09,
			RewardCapQuota:  int(3 * common.QuotaPerUnit),
			RewardMinQuota:  int(0.01 * common.QuotaPerUnit),
			RewardMaxQuota:  int(3 * common.QuotaPerUnit),
			RewardBands:     defaultEntryRewardBands(),
		},
		{
			Tier:            CheckinTierMedium,
			TierName:        "中级签到",
			Enabled:         true,
			MinBalanceQuota: int(50 * common.QuotaPerUnit),
			MaxBalanceQuota: int(85 * common.QuotaPerUnit),
			MinConsumeQuota: int(30 * common.QuotaPerUnit),
			MaxConsumeQuota: int(49 * common.QuotaPerUnit),
			RewardMode:      CheckinRewardModeConsumeRate,
			RewardMinRatio:  0.02,
			RewardMaxRatio:  0.12,
			RewardCapQuota:  int(6 * common.QuotaPerUnit),
			RewardMinQuota:  int(0.05 * common.QuotaPerUnit),
			RewardMaxQuota:  int(6 * common.QuotaPerUnit),
			RewardBands:     defaultBasicRewardBands(),
		},
		{
			Tier:            "plus",
			TierName:        "进阶签到",
			Enabled:         true,
			MinBalanceQuota: int(86 * common.QuotaPerUnit),
			MaxBalanceQuota: int(99 * common.QuotaPerUnit),
			MinConsumeQuota: int(50 * common.QuotaPerUnit),
			MaxConsumeQuota: int(99 * common.QuotaPerUnit),
			RewardMode:      CheckinRewardModeConsumeRate,
			RewardMinRatio:  0.04,
			RewardMaxRatio:  0.15,
			RewardCapQuota:  int(15 * common.QuotaPerUnit),
			RewardMinQuota:  int(0.1 * common.QuotaPerUnit),
			RewardMaxQuota:  int(15 * common.QuotaPerUnit),
			RewardBands: []CheckinRewardBand{
				{MinQuota: int(0.1 * common.QuotaPerUnit), MaxQuota: int(2 * common.QuotaPerUnit), Weight: 65},
				{MinQuota: int(2 * common.QuotaPerUnit), MaxQuota: int(6 * common.QuotaPerUnit), Weight: 30},
				{MinQuota: int(6 * common.QuotaPerUnit), MaxQuota: int(15 * common.QuotaPerUnit), Weight: 5},
			},
		},
		{
			Tier:            CheckinTierAdvanced,
			TierName:        "高级签到",
			Enabled:         true,
			MinBalanceQuota: int(100 * common.QuotaPerUnit),
			MaxBalanceQuota: int(150 * common.QuotaPerUnit),
			MinConsumeQuota: int(100 * common.QuotaPerUnit),
			MaxConsumeQuota: 0,
			RewardMode:      CheckinRewardModeConsumeRate,
			RewardMinRatio:  0.04,
			RewardMaxRatio:  0.18,
			RewardCapQuota:  int(18 * common.QuotaPerUnit),
			RewardMinQuota:  int(0.5 * common.QuotaPerUnit),
			RewardMaxQuota:  int(18 * common.QuotaPerUnit),
			RewardBands:     defaultAdvancedRewardBands(),
		},
	}
}

// 默认配置：
// - 动态档位默认按活动页配置：今日净消费达到 5 / 30 / 50 / 100 四档。
// 数值按系统额度单位（quota）存储。
var checkinSetting = CheckinSetting{
	Enabled: false,
	Tiers:   defaultCheckinTiers(),

	EntryMinBalanceQuota: int(10 * common.QuotaPerUnit),
	EntryMaxBalanceQuota: int(49 * common.QuotaPerUnit),
	EntryMinConsumeQuota: int(5 * common.QuotaPerUnit),
	EntryMaxConsumeQuota: int(19 * common.QuotaPerUnit),
	EntryMinQuota:        int(0.01 * common.QuotaPerUnit),
	EntryMaxQuota:        int(0.2 * common.QuotaPerUnit),
	EntryRewardBands:     defaultEntryRewardBands(),

	BasicMinBalanceQuota: int(50 * common.QuotaPerUnit),
	BasicMaxBalanceQuota: int(85 * common.QuotaPerUnit),
	BasicMinConsumeQuota: int(20 * common.QuotaPerUnit),
	BasicMaxConsumeQuota: int(49 * common.QuotaPerUnit),
	MinQuota:             int(0.05 * common.QuotaPerUnit),
	MaxQuota:             int(1 * common.QuotaPerUnit),
	BasicRewardBands:     defaultBasicRewardBands(),

	AdvancedEnabled:         true,
	AdvancedMinBalanceQuota: int(100 * common.QuotaPerUnit),
	AdvancedMaxBalanceQuota: int(150 * common.QuotaPerUnit),
	AdvancedMinConsumeQuota: int(50 * common.QuotaPerUnit),
	AdvancedMaxConsumeQuota: 0,
	AdvancedMinQuota:        int(0.5 * common.QuotaPerUnit),
	AdvancedMaxQuota:        int(5 * common.QuotaPerUnit),
	AdvancedRewardBands:     defaultAdvancedRewardBands(),

	MinIntervalHours:       24,
	WeeklyRewardCapQuota:   int(3 * common.QuotaPerUnit),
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

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("checkin_setting", &checkinSetting)
}

// GetCheckinSetting 获取签到配置（原始值）
func GetCheckinSetting() *CheckinSetting {
	return &checkinSetting
}

// GetNormalizedCheckinSetting 获取归一化后的签到配置
func GetNormalizedCheckinSetting() CheckinSetting {
	return normalizeCheckinSetting(&checkinSetting)
}

// IsCheckinEnabled 是否启用签到功能
func IsCheckinEnabled() bool {
	return checkinSetting.Enabled
}

// GetCheckinQuotaRange 获取基础签到额度范围（兼容历史调用）
func GetCheckinQuotaRange() (min, max int) {
	normalized := GetNormalizedCheckinSetting()
	return normalized.MinQuota, normalized.MaxQuota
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

// ValidateCheckinRewardBands 校验并限制概率分段
func ValidateCheckinRewardBands(bands []CheckinRewardBand, minQuota int, maxQuota int) error {
	if len(bands) == 0 {
		return fmt.Errorf("奖励分布至少要有一个分段")
	}
	if len(bands) > 20 {
		return fmt.Errorf("奖励分布分段数量不能超过 20")
	}
	if maxQuota < minQuota {
		return fmt.Errorf("奖励区间非法：max 小于 min")
	}

	validIntersectCount := 0
	for i := range bands {
		if bands[i].Weight <= 0 {
			return fmt.Errorf("第 %d 个分段权重必须大于 0", i+1)
		}
		if bands[i].MinQuota < 0 || bands[i].MaxQuota < 0 {
			return fmt.Errorf("第 %d 个分段奖励不能小于 0", i+1)
		}
		if bands[i].MaxQuota < bands[i].MinQuota {
			return fmt.Errorf("第 %d 个分段 max_quota 不能小于 min_quota", i+1)
		}
		if !(bands[i].MaxQuota < minQuota || bands[i].MinQuota > maxQuota) {
			validIntersectCount++
		}
	}

	if validIntersectCount == 0 {
		return fmt.Errorf("奖励分布未覆盖当前等级奖励区间")
	}

	return nil
}

func ValidateCheckinSoftPityProbabilities(probabilities []float64) error {
	if len(probabilities) == 0 {
		return fmt.Errorf("软保底概率表至少需要一项")
	}
	if len(probabilities) > 100 {
		return fmt.Errorf("软保底概率表长度不能超过 100")
	}
	for i := range probabilities {
		p := probabilities[i]
		if math.IsNaN(p) || math.IsInf(p, 0) {
			return fmt.Errorf("第 %d 项软保底概率不是合法数字", i+1)
		}
		if p < 0 || p > 1 {
			return fmt.Errorf("第 %d 项软保底概率必须在 0~1 之间", i+1)
		}
	}
	if probabilities[len(probabilities)-1] < 1 {
		return fmt.Errorf("软保底概率表最后一项必须为 1，确保最终必出")
	}
	return nil
}

func ValidateCheckinMilestoneRewards(rewards []CheckinMilestoneReward) error {
	if len(rewards) == 0 {
		return fmt.Errorf("连续签到里程碑奖励至少需要一项")
	}
	if len(rewards) > 20 {
		return fmt.Errorf("连续签到里程碑奖励数量不能超过 20")
	}
	lastDays := 0
	seen := make(map[int]struct{}, len(rewards))
	for i := range rewards {
		reward := rewards[i]
		if reward.Days <= 0 {
			return fmt.Errorf("第 %d 个里程碑天数必须大于 0", i+1)
		}
		if _, exists := seen[reward.Days]; exists {
			return fmt.Errorf("里程碑天数 %d 重复配置", reward.Days)
		}
		seen[reward.Days] = struct{}{}
		if reward.Days < lastDays {
			return fmt.Errorf("连续签到里程碑需要按天数升序配置")
		}
		lastDays = reward.Days
		if math.IsNaN(reward.RewardRatio) || math.IsInf(reward.RewardRatio, 0) {
			return fmt.Errorf("第 %d 个里程碑奖励比例不是合法数字", i+1)
		}
		if reward.RewardRatio < 0 || reward.RewardRatio > 1 {
			return fmt.Errorf("第 %d 个里程碑奖励比例必须在 0~1 之间", i+1)
		}
		if reward.RewardCapQuota < 0 {
			return fmt.Errorf("第 %d 个里程碑奖励上限不能小于 0", i+1)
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
			return fmt.Errorf("第 %d 个补签卡规则天数必须大于 0", i+1)
		}
		if rule.Days > 3650 {
			return fmt.Errorf("第 %d 个补签卡规则天数不能大于 3650", i+1)
		}
		if rule.Count <= 0 {
			return fmt.Errorf("第 %d 个补签卡规则数量必须大于 0", i+1)
		}
		if rule.Count > 100 {
			return fmt.Errorf("第 %d 个补签卡规则数量不能大于 100", i+1)
		}
		if _, exists := seen[rule.Days]; exists {
			return fmt.Errorf("补签卡规则天数 %d 重复配置", rule.Days)
		}
		seen[rule.Days] = struct{}{}
		if rule.Days < lastDays {
			return fmt.Errorf("补签卡规则需要按天数升序配置")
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
			return fmt.Errorf("第 %d 个签到档位 tier 不能为空", i+1)
		}
		if _, exists := seen[tierKey]; exists {
			return fmt.Errorf("签到档位 %s 重复配置", tierKey)
		}
		seen[tierKey] = struct{}{}
		if !tier.Enabled {
			continue
		}
		enabledCount++
		if tier.MinBalanceQuota < 0 || tier.MaxBalanceQuota < 0 ||
			tier.MinConsumeQuota < 0 || tier.MaxConsumeQuota < 0 {
			return fmt.Errorf("签到档位 %s 的门槛不能小于 0", tierKey)
		}
		if tier.MaxBalanceQuota > 0 && tier.MaxBalanceQuota < tier.MinBalanceQuota {
			return fmt.Errorf("签到档位 %s 的余额上限不能低于余额门槛", tierKey)
		}
		if tier.MaxConsumeQuota > 0 && tier.MaxConsumeQuota < tier.MinConsumeQuota {
			return fmt.Errorf("签到档位 %s 的今日消费上限不能低于今日消费门槛", tierKey)
		}
		if tier.MinConsumeQuota < lastMinConsume {
			return fmt.Errorf("签到档位需要按今日消费门槛升序配置")
		}
		lastMinConsume = tier.MinConsumeQuota
		if !IsValidCheckinRewardMode(tier.RewardMode) {
			return fmt.Errorf("签到档位 %s 的奖励模式非法", tierKey)
		}
		if tier.RewardMinQuota < 0 || tier.RewardMaxQuota < 0 || tier.RewardCapQuota < 0 {
			return fmt.Errorf("签到档位 %s 的奖励额度不能小于 0", tierKey)
		}
		if tier.RewardMaxQuota < tier.RewardMinQuota {
			return fmt.Errorf("签到档位 %s 的最大奖励不能小于最小奖励", tierKey)
		}
		if math.IsNaN(tier.RewardMinRatio) || math.IsInf(tier.RewardMinRatio, 0) ||
			math.IsNaN(tier.RewardMaxRatio) || math.IsInf(tier.RewardMaxRatio, 0) {
			return fmt.Errorf("签到档位 %s 的奖励比例不是合法数字", tierKey)
		}
		if tier.RewardMinRatio < 0 || tier.RewardMaxRatio < 0 || tier.RewardMaxRatio > 1 {
			return fmt.Errorf("签到档位 %s 的奖励比例必须在 0~1 之间", tierKey)
		}
		if tier.RewardMaxRatio < tier.RewardMinRatio {
			return fmt.Errorf("签到档位 %s 的最大奖励比例不能小于最小奖励比例", tierKey)
		}
		if err := ValidateCheckinRewardBands(tier.RewardBands, tier.RewardMinQuota, tier.RewardMaxQuota); err != nil {
			return fmt.Errorf("签到档位 %s 奖励分布校验失败：%w", tierKey, err)
		}
	}
	if enabledCount == 0 {
		return fmt.Errorf("至少需要启用一个签到档位")
	}
	return nil
}

func normalizeRewardBands(
	bands []CheckinRewardBand,
	minQuota int,
	maxQuota int,
	fallback []CheckinRewardBand,
) []CheckinRewardBand {
	if maxQuota < minQuota {
		maxQuota = minQuota
	}

	normalized := make([]CheckinRewardBand, 0, len(bands))
	for i := range bands {
		b := bands[i]
		if b.Weight <= 0 {
			continue
		}
		if b.MaxQuota < b.MinQuota {
			continue
		}

		if b.MinQuota < minQuota {
			b.MinQuota = minQuota
		}
		if b.MaxQuota > maxQuota {
			b.MaxQuota = maxQuota
		}
		if b.MaxQuota < b.MinQuota {
			continue
		}
		normalized = append(normalized, b)
	}

	if len(normalized) == 0 {
		normalized = make([]CheckinRewardBand, len(fallback))
		copy(normalized, fallback)
		for i := range normalized {
			if normalized[i].MinQuota < minQuota {
				normalized[i].MinQuota = minQuota
			}
			if normalized[i].MaxQuota > maxQuota {
				normalized[i].MaxQuota = maxQuota
			}
			if normalized[i].MaxQuota < normalized[i].MinQuota {
				normalized[i].MaxQuota = normalized[i].MinQuota
			}
		}
	}

	sort.SliceStable(normalized, func(i, j int) bool {
		if normalized[i].MinQuota == normalized[j].MinQuota {
			return normalized[i].MaxQuota < normalized[j].MaxQuota
		}
		return normalized[i].MinQuota < normalized[j].MinQuota
	})

	return normalized
}

func normalizeRewardMode(mode string) string {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if !IsValidCheckinRewardMode(mode) {
		return CheckinRewardModeFixedQuota
	}
	return mode
}

func normalizeDisplayTextEncoding(value string) string {
	if !looksLikeWindows1252UTF8Mojibake(value) {
		return value
	}
	encoded, err := charmap.Windows1252.NewEncoder().Bytes([]byte(value))
	if err != nil || !utf8.Valid(encoded) {
		return value
	}
	decoded := string(encoded)
	if containsCJK(decoded) && !containsCJK(value) {
		return decoded
	}
	return value
}

func looksLikeWindows1252UTF8Mojibake(value string) bool {
	return strings.ContainsAny(value, "ÃÂåæçèéêäöüŸ¡¢£¤¥¦§¨©ª«¬®¯°±²³´µ¶·¸¹º»¼½¾¿€ˆ‰Š‹ŒŽ‘’“”•–—˜™š›œž")
}

func containsCJK(value string) bool {
	for _, r := range value {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func normalizeCheckinTierConfig(tier CheckinTierConfig, fallback CheckinTierConfig) CheckinTierConfig {
	if strings.TrimSpace(tier.Tier) == "" {
		tier.Tier = fallback.Tier
	}
	if strings.TrimSpace(tier.TierName) == "" {
		if strings.TrimSpace(fallback.TierName) != "" {
			tier.TierName = fallback.TierName
		} else {
			tier.TierName = tier.Tier
		}
	}
	tier.TierName = normalizeDisplayTextEncoding(tier.TierName)
	tier.MinBalanceQuota = common.Max(tier.MinBalanceQuota, 0)
	tier.MaxBalanceQuota = common.Max(tier.MaxBalanceQuota, 0)
	if tier.MaxBalanceQuota > 0 && tier.MaxBalanceQuota < tier.MinBalanceQuota {
		tier.MaxBalanceQuota = tier.MinBalanceQuota
	}
	tier.MinConsumeQuota = common.Max(tier.MinConsumeQuota, 0)
	tier.MaxConsumeQuota = common.Max(tier.MaxConsumeQuota, 0)
	if tier.MinConsumeQuota == 0 && tier.MaxConsumeQuota == 0 &&
		(tier.MinBalanceQuota > 0 || tier.MaxBalanceQuota > 0) {
		tier.MinConsumeQuota = tier.MinBalanceQuota
		tier.MaxConsumeQuota = tier.MaxBalanceQuota
	}
	if tier.MaxConsumeQuota > 0 && tier.MaxConsumeQuota < tier.MinConsumeQuota {
		tier.MaxConsumeQuota = tier.MinConsumeQuota
	}
	tier.RewardMode = normalizeRewardMode(tier.RewardMode)
	tier.RewardMinQuota = common.Max(tier.RewardMinQuota, 0)
	tier.RewardMaxQuota = common.Max(tier.RewardMaxQuota, 0)
	if tier.RewardMaxQuota < tier.RewardMinQuota {
		tier.RewardMaxQuota = tier.RewardMinQuota
	}
	if math.IsNaN(tier.RewardMinRatio) || math.IsInf(tier.RewardMinRatio, 0) || tier.RewardMinRatio < 0 {
		tier.RewardMinRatio = 0
	}
	if math.IsNaN(tier.RewardMaxRatio) || math.IsInf(tier.RewardMaxRatio, 0) || tier.RewardMaxRatio < 0 {
		tier.RewardMaxRatio = tier.RewardMinRatio
	}
	if tier.RewardMaxRatio > 1 {
		tier.RewardMaxRatio = 1
	}
	if tier.RewardMaxRatio < tier.RewardMinRatio {
		tier.RewardMaxRatio = tier.RewardMinRatio
	}
	tier.RewardCapQuota = common.Max(tier.RewardCapQuota, 0)
	fallbackBands := fallback.RewardBands
	if len(fallbackBands) == 0 {
		fallbackBands = defaultBasicRewardBands()
	}
	tier.RewardBands = normalizeRewardBands(
		tier.RewardBands,
		tier.RewardMinQuota,
		tier.RewardMaxQuota,
		fallbackBands,
	)
	return tier
}

func legacyCheckinTiers(setting CheckinSetting) []CheckinTierConfig {
	tiers := []CheckinTierConfig{
		{
			Tier:            CheckinTierBasic,
			TierName:        "基础签到",
			Enabled:         true,
			MinBalanceQuota: setting.EntryMinBalanceQuota,
			MaxBalanceQuota: setting.EntryMaxBalanceQuota,
			MinConsumeQuota: setting.EntryMinConsumeQuota,
			MaxConsumeQuota: setting.EntryMaxConsumeQuota,
			RewardMode:      CheckinRewardModeFixedQuota,
			RewardMinQuota:  setting.EntryMinQuota,
			RewardMaxQuota:  setting.EntryMaxQuota,
			RewardBands:     setting.EntryRewardBands,
		},
		{
			Tier:            CheckinTierMedium,
			TierName:        "中级签到",
			Enabled:         true,
			MinBalanceQuota: setting.BasicMinBalanceQuota,
			MaxBalanceQuota: setting.BasicMaxBalanceQuota,
			MinConsumeQuota: setting.BasicMinConsumeQuota,
			MaxConsumeQuota: setting.BasicMaxConsumeQuota,
			RewardMode:      CheckinRewardModeFixedQuota,
			RewardMinQuota:  setting.MinQuota,
			RewardMaxQuota:  setting.MaxQuota,
			RewardBands:     setting.BasicRewardBands,
		},
	}
	if setting.AdvancedEnabled {
		tiers = append(tiers, CheckinTierConfig{
			Tier:            CheckinTierAdvanced,
			TierName:        "高级签到",
			Enabled:         true,
			MinBalanceQuota: setting.AdvancedMinBalanceQuota,
			MaxBalanceQuota: setting.AdvancedMaxBalanceQuota,
			MinConsumeQuota: setting.AdvancedMinConsumeQuota,
			MaxConsumeQuota: setting.AdvancedMaxConsumeQuota,
			RewardMode:      CheckinRewardModeFixedQuota,
			RewardMinQuota:  setting.AdvancedMinQuota,
			RewardMaxQuota:  setting.AdvancedMaxQuota,
			RewardBands:     setting.AdvancedRewardBands,
		})
	}
	return tiers
}

func normalizeCheckinTiers(setting CheckinSetting) []CheckinTierConfig {
	rawTiers := setting.Tiers
	if len(rawTiers) == 0 {
		rawTiers = legacyCheckinTiers(setting)
	}
	fallbackTiers := defaultCheckinTiers()
	normalized := make([]CheckinTierConfig, 0, len(rawTiers))
	for i := range rawTiers {
		fallbackIndex := i
		if fallbackIndex >= len(fallbackTiers) {
			fallbackIndex = len(fallbackTiers) - 1
		}
		fallback := fallbackTiers[fallbackIndex]
		tier := normalizeCheckinTierConfig(rawTiers[i], fallback)
		normalized = append(normalized, tier)
	}
	if len(normalized) == 0 {
		normalized = defaultCheckinTiers()
	}
	sort.SliceStable(normalized, func(i, j int) bool {
		if normalized[i].MinConsumeQuota == normalized[j].MinConsumeQuota {
			return normalized[i].MinBalanceQuota < normalized[j].MinBalanceQuota
		}
		return normalized[i].MinConsumeQuota < normalized[j].MinConsumeQuota
	})
	return normalized
}

// GetRewardBandsByTier 获取指定等级的概率分段
func GetRewardBandsByTier(setting CheckinSetting, tier string) []CheckinRewardBand {
	for i := range setting.Tiers {
		if setting.Tiers[i].Tier == tier {
			bands := make([]CheckinRewardBand, len(setting.Tiers[i].RewardBands))
			copy(bands, setting.Tiers[i].RewardBands)
			return bands
		}
	}
	switch tier {
	case CheckinTierAdvanced:
		bands := make([]CheckinRewardBand, len(setting.AdvancedRewardBands))
		copy(bands, setting.AdvancedRewardBands)
		return bands
	case CheckinTierMedium:
		bands := make([]CheckinRewardBand, len(setting.BasicRewardBands))
		copy(bands, setting.BasicRewardBands)
		return bands
	default:
		bands := make([]CheckinRewardBand, len(setting.EntryRewardBands))
		copy(bands, setting.EntryRewardBands)
		return bands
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

func normalizeCheckinSetting(raw *CheckinSetting) CheckinSetting {
	if raw == nil {
		return CheckinSetting{}
	}
	normalized := *raw

	normalized.EntryMinBalanceQuota = common.Max(normalized.EntryMinBalanceQuota, 0)
	normalized.EntryMaxBalanceQuota = common.Max(normalized.EntryMaxBalanceQuota, 0)
	if normalized.EntryMaxBalanceQuota > 0 && normalized.EntryMaxBalanceQuota < normalized.EntryMinBalanceQuota {
		normalized.EntryMaxBalanceQuota = normalized.EntryMinBalanceQuota
	}
	normalized.EntryMinConsumeQuota = common.Max(normalized.EntryMinConsumeQuota, 0)
	normalized.EntryMaxConsumeQuota = common.Max(normalized.EntryMaxConsumeQuota, 0)
	if normalized.EntryMinConsumeQuota == 0 && normalized.EntryMaxConsumeQuota == 0 &&
		(normalized.EntryMinBalanceQuota > 0 || normalized.EntryMaxBalanceQuota > 0) {
		normalized.EntryMinConsumeQuota = normalized.EntryMinBalanceQuota
		normalized.EntryMaxConsumeQuota = normalized.EntryMaxBalanceQuota
	}
	if normalized.EntryMaxConsumeQuota > 0 && normalized.EntryMaxConsumeQuota < normalized.EntryMinConsumeQuota {
		normalized.EntryMaxConsumeQuota = normalized.EntryMinConsumeQuota
	}
	normalized.EntryMinQuota = common.Max(normalized.EntryMinQuota, 0)
	normalized.EntryMaxQuota = common.Max(normalized.EntryMaxQuota, 0)
	if normalized.EntryMaxQuota < normalized.EntryMinQuota {
		normalized.EntryMaxQuota = normalized.EntryMinQuota
	}
	normalized.EntryRewardBands = normalizeRewardBands(
		normalized.EntryRewardBands,
		normalized.EntryMinQuota,
		normalized.EntryMaxQuota,
		defaultEntryRewardBands(),
	)

	normalized.BasicMinBalanceQuota = common.Max(normalized.BasicMinBalanceQuota, normalized.EntryMinBalanceQuota)
	normalized.BasicMaxBalanceQuota = common.Max(normalized.BasicMaxBalanceQuota, 0)
	if normalized.BasicMaxBalanceQuota > 0 && normalized.BasicMaxBalanceQuota < normalized.BasicMinBalanceQuota {
		normalized.BasicMaxBalanceQuota = normalized.BasicMinBalanceQuota
	}
	normalized.BasicMinConsumeQuota = common.Max(normalized.BasicMinConsumeQuota, normalized.EntryMinConsumeQuota)
	normalized.BasicMaxConsumeQuota = common.Max(normalized.BasicMaxConsumeQuota, 0)
	if normalized.BasicMinConsumeQuota == 0 && normalized.BasicMaxConsumeQuota == 0 &&
		(normalized.BasicMinBalanceQuota > 0 || normalized.BasicMaxBalanceQuota > 0) {
		normalized.BasicMinConsumeQuota = normalized.BasicMinBalanceQuota
		normalized.BasicMaxConsumeQuota = normalized.BasicMaxBalanceQuota
	}
	if normalized.BasicMaxConsumeQuota > 0 && normalized.BasicMaxConsumeQuota < normalized.BasicMinConsumeQuota {
		normalized.BasicMaxConsumeQuota = normalized.BasicMinConsumeQuota
	}
	normalized.MinQuota = common.Max(normalized.MinQuota, 0)
	normalized.MaxQuota = common.Max(normalized.MaxQuota, 0)
	if normalized.MaxQuota < normalized.MinQuota {
		normalized.MaxQuota = normalized.MinQuota
	}
	normalized.BasicRewardBands = normalizeRewardBands(
		normalized.BasicRewardBands,
		normalized.MinQuota,
		normalized.MaxQuota,
		defaultBasicRewardBands(),
	)

	normalized.AdvancedMinBalanceQuota = common.Max(normalized.AdvancedMinBalanceQuota, normalized.BasicMinBalanceQuota)
	normalized.AdvancedMaxBalanceQuota = common.Max(normalized.AdvancedMaxBalanceQuota, 0)
	if normalized.AdvancedMaxBalanceQuota > 0 && normalized.AdvancedMaxBalanceQuota < normalized.AdvancedMinBalanceQuota {
		normalized.AdvancedMaxBalanceQuota = normalized.AdvancedMinBalanceQuota
	}
	normalized.AdvancedMinConsumeQuota = common.Max(normalized.AdvancedMinConsumeQuota, normalized.BasicMinConsumeQuota)
	normalized.AdvancedMaxConsumeQuota = common.Max(normalized.AdvancedMaxConsumeQuota, 0)
	if normalized.AdvancedMinConsumeQuota == 0 && normalized.AdvancedMaxConsumeQuota == 0 &&
		(normalized.AdvancedMinBalanceQuota > 0 || normalized.AdvancedMaxBalanceQuota > 0) {
		normalized.AdvancedMinConsumeQuota = normalized.AdvancedMinBalanceQuota
		normalized.AdvancedMaxConsumeQuota = normalized.AdvancedMaxBalanceQuota
	}
	if normalized.AdvancedMaxConsumeQuota > 0 && normalized.AdvancedMaxConsumeQuota < normalized.AdvancedMinConsumeQuota {
		normalized.AdvancedMaxConsumeQuota = normalized.AdvancedMinConsumeQuota
	}
	normalized.AdvancedMinQuota = common.Max(normalized.AdvancedMinQuota, 0)
	normalized.AdvancedMaxQuota = common.Max(normalized.AdvancedMaxQuota, 0)
	if normalized.AdvancedMaxQuota < normalized.AdvancedMinQuota {
		normalized.AdvancedMaxQuota = normalized.AdvancedMinQuota
	}
	normalized.AdvancedRewardBands = normalizeRewardBands(
		normalized.AdvancedRewardBands,
		normalized.AdvancedMinQuota,
		normalized.AdvancedMaxQuota,
		defaultAdvancedRewardBands(),
	)

	normalized.MinIntervalHours = common.Max(normalized.MinIntervalHours, 0)
	normalized.WeeklyRewardCapQuota = common.Max(normalized.WeeklyRewardCapQuota, 0)
	if math.IsNaN(normalized.DailyRewardBudgetRatio) || math.IsInf(normalized.DailyRewardBudgetRatio, 0) || normalized.DailyRewardBudgetRatio < 0 {
		normalized.DailyRewardBudgetRatio = 0
	}
	if normalized.DailyRewardBudgetRatio > 1 {
		normalized.DailyRewardBudgetRatio = 1
	}
	if !IsValidCheckinRewardRule(normalized.RewardRule) {
		normalized.RewardRule = CheckinRewardRuleHighestEligible
	}
	normalized.SoftPityProbabilities = normalizeCheckinSoftPityProbabilities(normalized.SoftPityProbabilities)
	normalized.MilestoneRewards = normalizeCheckinMilestoneRewards(normalized.MilestoneRewards)
	normalized.Tiers = normalizeCheckinTiers(normalized)
	normalized.MakeupGrantIntervalDay = common.Max(normalized.MakeupGrantIntervalDay, 0)
	normalized.MakeupGrantCount = common.Max(normalized.MakeupGrantCount, 0)
	normalized.MakeupGrantRules = normalizeCheckinMakeupGrantRules(normalized)
	normalized.MakeupMaxBackfillDays = common.Max(normalized.MakeupMaxBackfillDays, 1)

	return normalized
}

func normalizeCheckinMakeupGrantRules(setting CheckinSetting) []CheckinMakeupGrantRule {
	source := setting.MakeupGrantRules
	if len(source) == 0 && setting.MakeupGrantIntervalDay > 0 && setting.MakeupGrantCount > 0 {
		source = []CheckinMakeupGrantRule{
			{Days: setting.MakeupGrantIntervalDay, Count: setting.MakeupGrantCount},
		}
	}
	if len(source) == 0 {
		source = defaultCheckinMakeupGrantRules()
	}

	byDays := make(map[int]int, len(source))
	for _, rule := range source {
		if rule.Days <= 0 || rule.Count <= 0 {
			continue
		}
		days := rule.Days
		if days > 3650 {
			days = 3650
		}
		count := rule.Count
		if count > 100 {
			count = 100
		}
		if existing, ok := byDays[days]; !ok || count > existing {
			byDays[days] = count
		}
	}
	if len(byDays) == 0 {
		return []CheckinMakeupGrantRule{}
	}
	daysList := make([]int, 0, len(byDays))
	for days := range byDays {
		daysList = append(daysList, days)
	}
	sort.Ints(daysList)

	normalized := make([]CheckinMakeupGrantRule, 0, len(daysList))
	for _, days := range daysList {
		normalized = append(normalized, CheckinMakeupGrantRule{
			Days:  days,
			Count: byDays[days],
		})
	}
	return normalized
}

func normalizeCheckinSoftPityProbabilities(probabilities []float64) []float64 {
	if len(probabilities) == 0 {
		probabilities = defaultCheckinSoftPityProbabilities()
	}
	normalized := make([]float64, 0, len(probabilities))
	for i := range probabilities {
		p := probabilities[i]
		if math.IsNaN(p) || math.IsInf(p, 0) {
			continue
		}
		if p < 0 {
			p = 0
		}
		if p > 1 {
			p = 1
		}
		normalized = append(normalized, p)
	}
	if len(normalized) == 0 {
		normalized = defaultCheckinSoftPityProbabilities()
	}
	if normalized[len(normalized)-1] < 1 {
		normalized[len(normalized)-1] = 1
	}
	return normalized
}

func normalizeCheckinMilestoneRewards(rewards []CheckinMilestoneReward) []CheckinMilestoneReward {
	if len(rewards) == 0 {
		rewards = defaultCheckinMilestoneRewards()
	}
	filtered := make([]CheckinMilestoneReward, 0, len(rewards))
	seen := make(map[int]struct{}, len(rewards))
	for i := range rewards {
		reward := rewards[i]
		if reward.Days <= 0 {
			continue
		}
		if _, exists := seen[reward.Days]; exists {
			continue
		}
		seen[reward.Days] = struct{}{}
		if math.IsNaN(reward.RewardRatio) || math.IsInf(reward.RewardRatio, 0) {
			continue
		}
		if reward.RewardRatio < 0 {
			reward.RewardRatio = 0
		}
		if reward.RewardRatio > 1 {
			reward.RewardRatio = 1
		}
		reward.RewardCapQuota = common.Max(reward.RewardCapQuota, 0)
		filtered = append(filtered, reward)
	}
	if len(filtered) == 0 {
		filtered = defaultCheckinMilestoneRewards()
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		return filtered[i].Days < filtered[j].Days
	})
	return filtered
}
