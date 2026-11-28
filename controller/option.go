package controller

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/console_setting"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/peak_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

var completionRatioMetaOptionKeys = []string{
	"ModelPrice",
	"ModelRatio",
	"CompletionRatio",
	"CacheRatio",
	"CreateCacheRatio",
	"ImageRatio",
	"AudioRatio",
	"AudioCompletionRatio",
}

// LOCAL-ADAPT: upstream 2035a82ae — 签到四档/补签卡配置的金额(元)<->quota
// 双向往返换算与前端直写 key 白名单（下方区块自 backup 迁入）。
var checkinQuotaAmountOptionKeys = map[string]struct{}{
	"checkin_setting.entry_min_balance_quota":    {},
	"checkin_setting.entry_max_balance_quota":    {},
	"checkin_setting.entry_min_consume_quota":    {},
	"checkin_setting.entry_max_consume_quota":    {},
	"checkin_setting.entry_min_quota":            {},
	"checkin_setting.entry_max_quota":            {},
	"checkin_setting.min_quota":                  {},
	"checkin_setting.max_quota":                  {},
	"checkin_setting.basic_min_balance_quota":    {},
	"checkin_setting.basic_max_balance_quota":    {},
	"checkin_setting.basic_min_consume_quota":    {},
	"checkin_setting.basic_max_consume_quota":    {},
	"checkin_setting.advanced_min_balance_quota": {},
	"checkin_setting.advanced_max_balance_quota": {},
	"checkin_setting.advanced_min_consume_quota": {},
	"checkin_setting.advanced_max_consume_quota": {},
	"checkin_setting.advanced_min_quota":         {},
	"checkin_setting.advanced_max_quota":         {},
	"checkin_setting.weekly_reward_cap_quota":    {},
}

type checkinRewardBandAmount struct {
	MinQuota float64 `json:"min_quota"`
	MaxQuota float64 `json:"max_quota"`
	Weight   int     `json:"weight"`
}

type checkinMilestoneRewardAmount struct {
	Days           int     `json:"days"`
	RewardRatio    float64 `json:"reward_ratio"`
	RewardCapQuota float64 `json:"reward_cap_quota"`
}

type checkinTierAmount struct {
	Tier            string                    `json:"tier"`
	TierName        string                    `json:"tier_name"`
	Enabled         bool                      `json:"enabled"`
	MinBalanceQuota float64                   `json:"min_balance_quota"`
	MaxBalanceQuota float64                   `json:"max_balance_quota"`
	MinConsumeQuota float64                   `json:"min_consume_quota"`
	MaxConsumeQuota float64                   `json:"max_consume_quota"`
	RewardMode      string                    `json:"reward_mode"`
	RewardMinQuota  float64                   `json:"reward_min_quota"`
	RewardMaxQuota  float64                   `json:"reward_max_quota"`
	RewardBands     []checkinRewardBandAmount `json:"reward_bands"`
	RewardMinRatio  float64                   `json:"reward_min_ratio"`
	RewardMaxRatio  float64                   `json:"reward_max_ratio"`
	RewardCapQuota  float64                   `json:"reward_cap_quota"`
}

func isCheckinQuotaAmountOptionKey(key string) bool {
	_, ok := checkinQuotaAmountOptionKeys[key]
	return ok
}

func amountToQuotaValue(amount float64) int {
	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount <= 0 {
		return 0
	}
	quota := math.Round(amount * common.QuotaPerUnit)
	if quota <= 0 {
		return 0
	}
	return int(quota)
}

func looksLikeLegacyQuotaValue(value float64) bool {
	if common.QuotaPerUnit <= 0 {
		return value > 10000
	}
	return value > common.QuotaPerUnit
}

func quotaToAmountValue(quota float64) float64 {
	if math.IsNaN(quota) || math.IsInf(quota, 0) || quota <= 0 {
		return 0
	}
	if common.QuotaPerUnit <= 0 {
		return quota
	}
	amount := quota / common.QuotaPerUnit
	// 6 位小数（而非 4 位）降低 display↔storage 往返量化漂移：
	// QuotaPerUnit=500000 时 4 位小数每单位量化 50 quota，往返约漂移 25 quota。
	return math.Round(amount*1e6) / 1e6
}

func normalizeAmountString(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func convertCheckinOptionValueForDisplay(key string, rawValue string) (string, error) {
	switch key {
	case "checkin_setting.entry_reward_bands",
		"checkin_setting.basic_reward_bands",
		"checkin_setting.advanced_reward_bands":
		var bands []operation_setting.CheckinRewardBand
		if err := common.UnmarshalJsonStr(rawValue, &bands); err != nil {
			return "", err
		}
		amountBands := make([]checkinRewardBandAmount, 0, len(bands))
		for i := range bands {
			amountBands = append(amountBands, checkinRewardBandAmount{
				MinQuota: quotaToAmountValue(float64(bands[i].MinQuota)),
				MaxQuota: quotaToAmountValue(float64(bands[i].MaxQuota)),
				Weight:   bands[i].Weight,
			})
		}
		payload, err := common.Marshal(amountBands)
		if err != nil {
			return "", err
		}
		return string(payload), nil
	case "checkin_setting.milestone_rewards":
		var rewards []operation_setting.CheckinMilestoneReward
		if err := common.UnmarshalJsonStr(rawValue, &rewards); err != nil {
			return "", err
		}
		amountRewards := make([]checkinMilestoneRewardAmount, 0, len(rewards))
		for i := range rewards {
			amountRewards = append(amountRewards, checkinMilestoneRewardAmount{
				Days:           rewards[i].Days,
				RewardRatio:    rewards[i].RewardRatio,
				RewardCapQuota: quotaToAmountValue(float64(rewards[i].RewardCapQuota)),
			})
		}
		payload, err := common.Marshal(amountRewards)
		if err != nil {
			return "", err
		}
		return string(payload), nil
	case "checkin_setting.makeup_grant_rules":
		var rules []operation_setting.CheckinMakeupGrantRule
		if err := common.UnmarshalJsonStr(rawValue, &rules); err != nil {
			return "", err
		}
		payload, err := common.Marshal(rules)
		if err != nil {
			return "", err
		}
		return string(payload), nil
	case "checkin_setting.tiers":
		var tiers []operation_setting.CheckinTierConfig
		if err := common.UnmarshalJsonStr(rawValue, &tiers); err != nil {
			return "", err
		}
		amountTiers := make([]checkinTierAmount, 0, len(tiers))
		for i := range tiers {
			bands := make([]checkinRewardBandAmount, 0, len(tiers[i].RewardBands))
			for j := range tiers[i].RewardBands {
				bands = append(bands, checkinRewardBandAmount{
					MinQuota: quotaToAmountValue(float64(tiers[i].RewardBands[j].MinQuota)),
					MaxQuota: quotaToAmountValue(float64(tiers[i].RewardBands[j].MaxQuota)),
					Weight:   tiers[i].RewardBands[j].Weight,
				})
			}
			amountTiers = append(amountTiers, checkinTierAmount{
				Tier:            tiers[i].Tier,
				TierName:        tiers[i].TierName,
				Enabled:         tiers[i].Enabled,
				MinBalanceQuota: quotaToAmountValue(float64(tiers[i].MinBalanceQuota)),
				MaxBalanceQuota: quotaToAmountValue(float64(tiers[i].MaxBalanceQuota)),
				MinConsumeQuota: quotaToAmountValue(float64(tiers[i].MinConsumeQuota)),
				MaxConsumeQuota: quotaToAmountValue(float64(tiers[i].MaxConsumeQuota)),
				RewardMode:      tiers[i].RewardMode,
				RewardMinQuota:  quotaToAmountValue(float64(tiers[i].RewardMinQuota)),
				RewardMaxQuota:  quotaToAmountValue(float64(tiers[i].RewardMaxQuota)),
				RewardBands:     bands,
				RewardMinRatio:  tiers[i].RewardMinRatio,
				RewardMaxRatio:  tiers[i].RewardMaxRatio,
				RewardCapQuota:  quotaToAmountValue(float64(tiers[i].RewardCapQuota)),
			})
		}
		payload, err := common.Marshal(amountTiers)
		if err != nil {
			return "", err
		}
		return string(payload), nil
	default:
		if !isCheckinQuotaAmountOptionKey(key) {
			return rawValue, nil
		}
		quotaValue, err := strconv.ParseFloat(rawValue, 64)
		if err != nil {
			return "", err
		}
		amountValue := quotaToAmountValue(quotaValue)
		return normalizeAmountString(amountValue), nil
	}
}

func convertCheckinOptionValueToStorage(key string, displayValue string) (string, error) {
	switch key {
	case "checkin_setting.entry_reward_bands",
		"checkin_setting.basic_reward_bands",
		"checkin_setting.advanced_reward_bands":
		var amountBands []checkinRewardBandAmount
		if err := common.UnmarshalJsonStr(displayValue, &amountBands); err != nil {
			var quotaBands []operation_setting.CheckinRewardBand
			// 兼容旧客户端直接传 quota 的情况
			if legacyErr := common.UnmarshalJsonStr(displayValue, &quotaBands); legacyErr == nil {
				payload, marshalErr := common.Marshal(quotaBands)
				if marshalErr != nil {
					return "", marshalErr
				}
				return string(payload), nil
			}
			return "", err
		}
		quotaBands := make([]operation_setting.CheckinRewardBand, 0, len(amountBands))
		useLegacyQuota := false
		for i := range amountBands {
			if looksLikeLegacyQuotaValue(amountBands[i].MinQuota) || looksLikeLegacyQuotaValue(amountBands[i].MaxQuota) {
				useLegacyQuota = true
				break
			}
		}
		for i := range amountBands {
			minQuota := amountToQuotaValue(amountBands[i].MinQuota)
			maxQuota := amountToQuotaValue(amountBands[i].MaxQuota)
			if useLegacyQuota {
				minQuota = int(math.Round(amountBands[i].MinQuota))
				maxQuota = int(math.Round(amountBands[i].MaxQuota))
			}
			quotaBands = append(quotaBands, operation_setting.CheckinRewardBand{
				MinQuota: minQuota,
				MaxQuota: maxQuota,
				Weight:   amountBands[i].Weight,
			})
		}
		payload, err := common.Marshal(quotaBands)
		if err != nil {
			return "", err
		}
		return string(payload), nil
	case "checkin_setting.milestone_rewards":
		var amountRewards []checkinMilestoneRewardAmount
		if err := common.UnmarshalJsonStr(displayValue, &amountRewards); err != nil {
			var quotaRewards []operation_setting.CheckinMilestoneReward
			if legacyErr := common.UnmarshalJsonStr(displayValue, &quotaRewards); legacyErr == nil {
				payload, marshalErr := common.Marshal(quotaRewards)
				if marshalErr != nil {
					return "", marshalErr
				}
				return string(payload), nil
			}
			return "", err
		}
		quotaRewards := make([]operation_setting.CheckinMilestoneReward, 0, len(amountRewards))
		useLegacyQuota := false
		for i := range amountRewards {
			if looksLikeLegacyQuotaValue(amountRewards[i].RewardCapQuota) {
				useLegacyQuota = true
				break
			}
		}
		for i := range amountRewards {
			rewardCapQuota := amountToQuotaValue(amountRewards[i].RewardCapQuota)
			if useLegacyQuota {
				rewardCapQuota = int(math.Round(amountRewards[i].RewardCapQuota))
			}
			quotaRewards = append(quotaRewards, operation_setting.CheckinMilestoneReward{
				Days:           amountRewards[i].Days,
				RewardRatio:    amountRewards[i].RewardRatio,
				RewardCapQuota: rewardCapQuota,
			})
		}
		payload, err := common.Marshal(quotaRewards)
		if err != nil {
			return "", err
		}
		return string(payload), nil
	case "checkin_setting.makeup_grant_rules":
		var rules []operation_setting.CheckinMakeupGrantRule
		if err := common.UnmarshalJsonStr(displayValue, &rules); err != nil {
			return "", err
		}
		payload, err := common.Marshal(rules)
		if err != nil {
			return "", err
		}
		return string(payload), nil
	case "checkin_setting.tiers":
		var amountTiers []checkinTierAmount
		if err := common.UnmarshalJsonStr(displayValue, &amountTiers); err != nil {
			var quotaTiers []operation_setting.CheckinTierConfig
			if legacyErr := common.UnmarshalJsonStr(displayValue, &quotaTiers); legacyErr == nil {
				payload, marshalErr := common.Marshal(quotaTiers)
				if marshalErr != nil {
					return "", marshalErr
				}
				return string(payload), nil
			}
			return "", err
		}
		useLegacyQuota := false
		for i := range amountTiers {
			if looksLikeLegacyQuotaValue(amountTiers[i].MinBalanceQuota) ||
				looksLikeLegacyQuotaValue(amountTiers[i].MaxBalanceQuota) ||
				looksLikeLegacyQuotaValue(amountTiers[i].MinConsumeQuota) ||
				looksLikeLegacyQuotaValue(amountTiers[i].MaxConsumeQuota) ||
				looksLikeLegacyQuotaValue(amountTiers[i].RewardMinQuota) ||
				looksLikeLegacyQuotaValue(amountTiers[i].RewardMaxQuota) ||
				looksLikeLegacyQuotaValue(amountTiers[i].RewardCapQuota) {
				useLegacyQuota = true
				break
			}
		}
		quotaTiers := make([]operation_setting.CheckinTierConfig, 0, len(amountTiers))
		for i := range amountTiers {
			convertAmount := func(value float64) int {
				if useLegacyQuota {
					return int(math.Round(value))
				}
				return amountToQuotaValue(value)
			}
			bands := make([]operation_setting.CheckinRewardBand, 0, len(amountTiers[i].RewardBands))
			for j := range amountTiers[i].RewardBands {
				bands = append(bands, operation_setting.CheckinRewardBand{
					MinQuota: convertAmount(amountTiers[i].RewardBands[j].MinQuota),
					MaxQuota: convertAmount(amountTiers[i].RewardBands[j].MaxQuota),
					Weight:   amountTiers[i].RewardBands[j].Weight,
				})
			}
			quotaTiers = append(quotaTiers, operation_setting.CheckinTierConfig{
				Tier:            amountTiers[i].Tier,
				TierName:        amountTiers[i].TierName,
				Enabled:         amountTiers[i].Enabled,
				MinBalanceQuota: convertAmount(amountTiers[i].MinBalanceQuota),
				MaxBalanceQuota: convertAmount(amountTiers[i].MaxBalanceQuota),
				MinConsumeQuota: convertAmount(amountTiers[i].MinConsumeQuota),
				MaxConsumeQuota: convertAmount(amountTiers[i].MaxConsumeQuota),
				RewardMode:      amountTiers[i].RewardMode,
				RewardMinQuota:  convertAmount(amountTiers[i].RewardMinQuota),
				RewardMaxQuota:  convertAmount(amountTiers[i].RewardMaxQuota),
				RewardBands:     bands,
				RewardMinRatio:  amountTiers[i].RewardMinRatio,
				RewardMaxRatio:  amountTiers[i].RewardMaxRatio,
				RewardCapQuota:  convertAmount(amountTiers[i].RewardCapQuota),
			})
		}
		payload, err := common.Marshal(quotaTiers)
		if err != nil {
			return "", err
		}
		return string(payload), nil
	default:
		if !isCheckinQuotaAmountOptionKey(key) {
			return displayValue, nil
		}
		amountValue, err := strconv.ParseFloat(displayValue, 64)
		if err != nil {
			return "", err
		}
		// NaN/±Inf 与负值一律显式拒绝：legacy 分支直接 int(math.Round(NaN/Inf))
		// 会产出垃圾串，非 legacy 分支被 amountToQuotaValue 静默转 0；
		// 0 值保持合法（amountToQuotaValue(0) 返回 0）。
		if math.IsNaN(amountValue) || math.IsInf(amountValue, 0) || amountValue < 0 {
			return "", fmt.Errorf("invalid amount value %v", amountValue)
		}
		if looksLikeLegacyQuotaValue(amountValue) {
			return strconv.Itoa(int(math.Round(amountValue))), nil
		}
		quotaValue := amountToQuotaValue(amountValue)
		return strconv.Itoa(quotaValue), nil
	}
}

func isPaymentComplianceOptionKey(key string) bool {
	return strings.HasPrefix(key, "payment_setting.compliance_")
}

func isPositiveOptionValue(value string) bool {
	intValue, err := strconv.Atoi(strings.TrimSpace(value))
	if err == nil {
		return intValue > 0
	}
	floatValue, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	return err == nil && floatValue > 0
}

// LOCAL-ADAPT: upstream 2035a82ae — 邀请奖励配额合规门控（自 backup 迁入）。
var errPaymentComplianceRequired = errors.New("payment compliance required")

// validateInviteQuotaOption 校验邀请奖励相关配置
// （QuotaForInviter / QuotaForInvitee / QuotaForInviterMaxCount）：
//   - 数值必须是 0 <= v <= common.MaxQuota 的非负整数；负数、非数字、
//     int32 溢出（含超过 common.MaxQuota 的值）一律拒绝；
//   - QuotaForInviter / QuotaForInvitee 的非零正数奖励值必须在支付合规
//     确认后才能设置，0 表示关闭奖励，不需要合规确认；
//   - QuotaForInviterMaxCount 是奖励人数上限（0 表示不限制），不是奖励值，
//     沿用现有语义不要求合规确认。
func validateInviteQuotaOption(key, value string) error {
	if _, err := model.ParseInviteQuotaOptionValue(value); err != nil {
		if key == "QuotaForInviterMaxCount" {
			return fmt.Errorf("邀请奖励人数上限必须为 0 到 %d 之间的非负整数，0 表示不限制", common.MaxQuota)
		}
		return fmt.Errorf("邀请奖励配额必须为 0 到 %d 之间的非负整数", common.MaxQuota)
	}
	if key != "QuotaForInviterMaxCount" &&
		isPositiveOptionValue(value) &&
		!operation_setting.IsPaymentComplianceConfirmed() {
		return errPaymentComplianceRequired
	}
	return nil
}

func collectModelNamesFromOptionValue(raw string, modelNames map[string]struct{}) {
	if strings.TrimSpace(raw) == "" {
		return
	}

	var parsed map[string]any
	if err := common.UnmarshalJsonStr(raw, &parsed); err != nil {
		return
	}

	for modelName := range parsed {
		modelNames[modelName] = struct{}{}
	}
}

func buildCompletionRatioMetaValue(optionValues map[string]string) string {
	modelNames := make(map[string]struct{})
	for _, key := range completionRatioMetaOptionKeys {
		collectModelNamesFromOptionValue(optionValues[key], modelNames)
	}

	meta := make(map[string]ratio_setting.CompletionRatioInfo, len(modelNames))
	for modelName := range modelNames {
		meta[modelName] = ratio_setting.GetCompletionRatioInfo(modelName)
	}

	jsonBytes, err := common.Marshal(meta)
	if err != nil {
		return "{}"
	}
	return string(jsonBytes)
}

// LOCAL-ADAPT: upstream 2035a82ae — 签到/抽奖选项数值校验（自 backup 迁入）。
func validateCheckinOptionValue(key string, value string) error {
	const maxCheckinQuotaValue = 2_000_000_000
	const maxCheckinIntervalHours = 24 * 365

	candidate := operation_setting.GetNormalizedCheckinSetting()

	parseIntWithRange := func(minAllowed int, maxAllowed int) (int, error) {
		intValue, err := strconv.Atoi(value)
		if err != nil {
			// 兼容数据库中可能存在的 "2.000000" 这类值
			floatValue, floatErr := strconv.ParseFloat(value, 64)
			if floatErr != nil {
				return 0, fmt.Errorf("签到配置 %s 需要为整数", key)
			}
			intValue = int(floatValue)
		}
		if intValue < minAllowed {
			return 0, fmt.Errorf("签到配置 %s 不能小于 %d", key, minAllowed)
		}
		if intValue > maxAllowed {
			return 0, fmt.Errorf("签到配置 %s 不能大于 %d", key, maxAllowed)
		}
		return intValue, nil
	}

	switch key {
	case "checkin_setting.enabled":
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("签到配置 %s 需要为布尔值", key)
		}
		candidate.Enabled = enabled
	case "checkin_setting.advanced_enabled":
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("签到配置 %s 需要为布尔值", key)
		}
		candidate.AdvancedEnabled = enabled
	case "checkin_setting.entry_min_balance_quota",
		"checkin_setting.entry_max_balance_quota",
		"checkin_setting.entry_min_consume_quota",
		"checkin_setting.entry_max_consume_quota",
		"checkin_setting.entry_min_quota",
		"checkin_setting.entry_max_quota",
		"checkin_setting.min_quota",
		"checkin_setting.max_quota",
		"checkin_setting.basic_min_balance_quota",
		"checkin_setting.basic_max_balance_quota",
		"checkin_setting.basic_min_consume_quota",
		"checkin_setting.basic_max_consume_quota",
		"checkin_setting.advanced_min_balance_quota",
		"checkin_setting.advanced_max_balance_quota",
		"checkin_setting.advanced_min_consume_quota",
		"checkin_setting.advanced_max_consume_quota",
		"checkin_setting.advanced_min_quota",
		"checkin_setting.advanced_max_quota",
		"checkin_setting.weekly_reward_cap_quota":
		intValue, err := parseIntWithRange(0, maxCheckinQuotaValue)
		if err != nil {
			return err
		}
		switch key {
		case "checkin_setting.entry_min_balance_quota":
			candidate.EntryMinBalanceQuota = intValue
		case "checkin_setting.entry_max_balance_quota":
			candidate.EntryMaxBalanceQuota = intValue
		case "checkin_setting.entry_min_consume_quota":
			candidate.EntryMinConsumeQuota = intValue
		case "checkin_setting.entry_max_consume_quota":
			candidate.EntryMaxConsumeQuota = intValue
		case "checkin_setting.entry_min_quota":
			candidate.EntryMinQuota = intValue
		case "checkin_setting.entry_max_quota":
			candidate.EntryMaxQuota = intValue
		case "checkin_setting.min_quota":
			candidate.MinQuota = intValue
		case "checkin_setting.max_quota":
			candidate.MaxQuota = intValue
		case "checkin_setting.basic_min_balance_quota":
			candidate.BasicMinBalanceQuota = intValue
		case "checkin_setting.basic_max_balance_quota":
			candidate.BasicMaxBalanceQuota = intValue
		case "checkin_setting.basic_min_consume_quota":
			candidate.BasicMinConsumeQuota = intValue
		case "checkin_setting.basic_max_consume_quota":
			candidate.BasicMaxConsumeQuota = intValue
		case "checkin_setting.advanced_min_balance_quota":
			candidate.AdvancedMinBalanceQuota = intValue
		case "checkin_setting.advanced_max_balance_quota":
			candidate.AdvancedMaxBalanceQuota = intValue
		case "checkin_setting.advanced_min_consume_quota":
			candidate.AdvancedMinConsumeQuota = intValue
		case "checkin_setting.advanced_max_consume_quota":
			candidate.AdvancedMaxConsumeQuota = intValue
		case "checkin_setting.advanced_min_quota":
			candidate.AdvancedMinQuota = intValue
		case "checkin_setting.advanced_max_quota":
			candidate.AdvancedMaxQuota = intValue
		case "checkin_setting.weekly_reward_cap_quota":
			candidate.WeeklyRewardCapQuota = intValue
		}
	case "checkin_setting.entry_reward_bands":
		var bands []operation_setting.CheckinRewardBand
		if err := common.UnmarshalJsonStr(value, &bands); err != nil {
			return fmt.Errorf("签到配置 %s 需要为合法 JSON", key)
		}
		candidate.EntryRewardBands = bands
	case "checkin_setting.basic_reward_bands":
		var bands []operation_setting.CheckinRewardBand
		if err := common.UnmarshalJsonStr(value, &bands); err != nil {
			return fmt.Errorf("签到配置 %s 需要为合法 JSON", key)
		}
		candidate.BasicRewardBands = bands
	case "checkin_setting.advanced_reward_bands":
		var bands []operation_setting.CheckinRewardBand
		if err := common.UnmarshalJsonStr(value, &bands); err != nil {
			return fmt.Errorf("签到配置 %s 需要为合法 JSON", key)
		}
		candidate.AdvancedRewardBands = bands
	case "checkin_setting.soft_pity_probabilities":
		var probabilities []float64
		if err := common.UnmarshalJsonStr(value, &probabilities); err != nil {
			return fmt.Errorf("签到配置 %s 需要为合法 JSON", key)
		}
		candidate.SoftPityProbabilities = probabilities
	case "checkin_setting.milestone_rewards":
		var rewards []operation_setting.CheckinMilestoneReward
		if err := common.UnmarshalJsonStr(value, &rewards); err != nil {
			return fmt.Errorf("签到配置 %s 需要为合法 JSON", key)
		}
		candidate.MilestoneRewards = rewards
	case "checkin_setting.makeup_grant_rules":
		var rules []operation_setting.CheckinMakeupGrantRule
		if err := common.UnmarshalJsonStr(value, &rules); err != nil {
			return fmt.Errorf("签到配置 %s 需要为合法 JSON", key)
		}
		candidate.MakeupGrantRules = rules
	case "checkin_setting.tiers":
		var tiers []operation_setting.CheckinTierConfig
		if err := common.UnmarshalJsonStr(value, &tiers); err != nil {
			return fmt.Errorf("签到配置 %s 需要为合法 JSON", key)
		}
		candidate.Tiers = tiers
	case "checkin_setting.min_interval_hours":
		intValue, err := parseIntWithRange(0, maxCheckinIntervalHours)
		if err != nil {
			return err
		}
		candidate.MinIntervalHours = intValue
	case "checkin_setting.daily_reward_budget_ratio":
		ratio, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
			return fmt.Errorf("签到配置 %s 需要为合法数字", key)
		}
		if ratio < 0 || ratio > 1 {
			return fmt.Errorf("签到配置 %s 必须在 0~1 之间", key)
		}
		candidate.DailyRewardBudgetRatio = ratio
	case "checkin_setting.makeup_enabled":
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("签到配置 %s 需要为布尔值", key)
		}
		candidate.MakeupEnabled = enabled
	case "checkin_setting.makeup_grant_interval_day":
		intValue, err := parseIntWithRange(0, 365)
		if err != nil {
			return err
		}
		candidate.MakeupGrantIntervalDay = intValue
	case "checkin_setting.makeup_grant_count":
		intValue, err := parseIntWithRange(0, 100)
		if err != nil {
			return err
		}
		candidate.MakeupGrantCount = intValue
	case "checkin_setting.makeup_max_backfill_days":
		intValue, err := parseIntWithRange(1, 3650)
		if err != nil {
			return err
		}
		candidate.MakeupMaxBackfillDays = intValue
	case "checkin_setting.reward_rule":
		if !operation_setting.IsValidCheckinRewardRule(value) {
			return fmt.Errorf("签到配置 reward_rule 非法，仅支持 %s / %s",
				operation_setting.CheckinRewardRuleHighestEligible,
				operation_setting.CheckinRewardRuleLowestEligible)
		}
		candidate.RewardRule = value
	}

	if candidate.EntryMaxQuota < candidate.EntryMinQuota {
		return errors.New("基础签到最大奖励不能小于最小奖励")
	}
	if candidate.EntryMaxBalanceQuota > 0 && candidate.EntryMaxBalanceQuota < candidate.EntryMinBalanceQuota {
		return errors.New("基础签到余额上限不能低于基础签到余额门槛")
	}
	if candidate.EntryMaxConsumeQuota > 0 && candidate.EntryMaxConsumeQuota < candidate.EntryMinConsumeQuota {
		return errors.New("基础签到今日消费上限不能低于基础签到今日消费门槛")
	}
	if candidate.BasicMinBalanceQuota < candidate.EntryMinBalanceQuota {
		return errors.New("中级签到余额门槛不能低于基础签到余额门槛")
	}
	if candidate.BasicMinConsumeQuota < candidate.EntryMinConsumeQuota {
		return errors.New("中级签到今日消费门槛不能低于基础签到今日消费门槛")
	}
	if candidate.MaxQuota < candidate.MinQuota {
		return errors.New("中级签到最大奖励不能小于最小奖励")
	}
	if candidate.BasicMaxBalanceQuota > 0 && candidate.BasicMaxBalanceQuota < candidate.BasicMinBalanceQuota {
		return errors.New("中级签到余额上限不能低于中级签到余额门槛")
	}
	if candidate.BasicMaxConsumeQuota > 0 && candidate.BasicMaxConsumeQuota < candidate.BasicMinConsumeQuota {
		return errors.New("中级签到今日消费上限不能低于中级签到今日消费门槛")
	}
	if candidate.AdvancedEnabled {
		if candidate.AdvancedMinBalanceQuota < candidate.BasicMinBalanceQuota {
			return errors.New("高级签到余额门槛不能低于中级签到余额门槛")
		}
		if candidate.AdvancedMinConsumeQuota < candidate.BasicMinConsumeQuota {
			return errors.New("高级签到今日消费门槛不能低于中级签到今日消费门槛")
		}
		if candidate.AdvancedMaxBalanceQuota > 0 &&
			candidate.AdvancedMaxBalanceQuota < candidate.AdvancedMinBalanceQuota {
			return errors.New("高级签到余额上限不能低于高级签到余额门槛")
		}
		if candidate.AdvancedMaxConsumeQuota > 0 &&
			candidate.AdvancedMaxConsumeQuota < candidate.AdvancedMinConsumeQuota {
			return errors.New("高级签到今日消费上限不能低于高级签到今日消费门槛")
		}
		if candidate.AdvancedMaxQuota < candidate.AdvancedMinQuota {
			return errors.New("高级签到最大奖励不能小于最小奖励")
		}
	}
	if candidate.WeeklyRewardCapQuota > 0 &&
		candidate.WeeklyRewardCapQuota < candidate.EntryMinQuota {
		return errors.New("每周奖励封顶不能低于基础签到最小奖励")
	}

	switch key {
	case "checkin_setting.tiers":
		if err := operation_setting.ValidateCheckinTiers(candidate.Tiers); err != nil {
			return fmt.Errorf("签到档位配置校验失败：%w", err)
		}
	case "checkin_setting.entry_reward_bands":
		if err := operation_setting.ValidateCheckinRewardBands(
			candidate.EntryRewardBands,
			candidate.EntryMinQuota,
			candidate.EntryMaxQuota,
		); err != nil {
			return fmt.Errorf("基础签到奖励分布校验失败：%w", err)
		}
	case "checkin_setting.basic_reward_bands":
		if err := operation_setting.ValidateCheckinRewardBands(
			candidate.BasicRewardBands,
			candidate.MinQuota,
			candidate.MaxQuota,
		); err != nil {
			return fmt.Errorf("中级签到奖励分布校验失败：%w", err)
		}
	case "checkin_setting.advanced_reward_bands":
		if err := operation_setting.ValidateCheckinRewardBands(
			candidate.AdvancedRewardBands,
			candidate.AdvancedMinQuota,
			candidate.AdvancedMaxQuota,
		); err != nil {
			return fmt.Errorf("高级签到奖励分布校验失败：%w", err)
		}
	case "checkin_setting.soft_pity_probabilities":
		if err := operation_setting.ValidateCheckinSoftPityProbabilities(candidate.SoftPityProbabilities); err != nil {
			return fmt.Errorf("签到软保底概率表校验失败：%w", err)
		}
	case "checkin_setting.milestone_rewards":
		if err := operation_setting.ValidateCheckinMilestoneRewards(candidate.MilestoneRewards); err != nil {
			return fmt.Errorf("连续签到里程碑奖励校验失败：%w", err)
		}
	case "checkin_setting.makeup_grant_rules":
		if err := operation_setting.ValidateCheckinMakeupGrantRules(candidate.MakeupGrantRules); err != nil {
			return fmt.Errorf("补签卡发放规则校验失败：%w", err)
		}
	}

	return nil
}

func validateLotteryOptionValue(key string, value string) error {
	switch key {
	case "lottery_setting.enabled":
		if _, err := strconv.ParseBool(value); err != nil {
			return fmt.Errorf("抽奖配置 %s 需要为布尔值", key)
		}
	case "lottery_setting.basic_tier_multiplier",
		"lottery_setting.medium_tier_multiplier",
		"lottery_setting.advanced_tier_multiplier":
		floatValue, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(floatValue) || math.IsInf(floatValue, 0) {
			return fmt.Errorf("抽奖配置 %s 需要为合法数字", key)
		}
		if floatValue <= 0 {
			return fmt.Errorf("抽奖配置 %s 必须大于 0", key)
		}
		if floatValue > 100 {
			return fmt.Errorf("抽奖配置 %s 不能大于 100", key)
		}
	}
	return nil
}

func GetOptions(c *gin.Context) {
	var options []*model.Option
	optionValues := make(map[string]string)
	common.OptionMapRWMutex.Lock()
	for k, v := range common.OptionMap {
		if k == "theme.frontend" || k == "billing_setting.billing_mode" || k == "billing_setting.billing_expr" || k == "ResendKeyConfigured" {
			continue
		}
		value := common.Interface2String(v)
		// LOCAL-ADAPT: upstream 2035a82ae — 签到金额类配置回显为"元金额"，
		// 与前端录入口径一致（quota 值经 quotaToAmountValue 往返）。
		displayValue := value
		if strings.HasPrefix(k, "checkin_setting.") {
			if converted, convertErr := convertCheckinOptionValueForDisplay(k, value); convertErr == nil {
				displayValue = converted
			}
		}
		isSensitiveKey := strings.HasSuffix(k, "Token") ||
			strings.HasSuffix(k, "Secret") ||
			strings.HasSuffix(k, "Key") ||
			strings.HasSuffix(k, "secret") ||
			strings.HasSuffix(k, "api_key") ||
			strings.HasSuffix(k, "private_key")
		if isSensitiveKey {
			continue
		}
		options = append(options, &model.Option{
			Key:   k,
			Value: displayValue,
		})
		if slices.Contains(completionRatioMetaOptionKeys, k) {
			optionValues[k] = value
		}
	}
	// LOCAL-ADAPT: upstream 32e587406 — resend 密钥是否已配置为派生只读项，
	// 不暴露密钥本身。
	options = append(options, &model.Option{
		Key:   "ResendKeyConfigured",
		Value: strconv.FormatBool(strings.TrimSpace(common.OptionMap["ResendApiKey"]) != ""),
	})
	common.OptionMapRWMutex.Unlock()
	// Display the same effective expressions used by pricing and settlement,
	// including built-in defaults absent from persisted administrator options.
	for key, values := range map[string]map[string]string{
		"billing_setting.billing_mode": billing_setting.GetBillingModeCopy(),
		"billing_setting.billing_expr": billing_setting.GetBillingExprCopy(),
	} {
		encoded, err := common.Marshal(values)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
			return
		}
		options = append(options, &model.Option{Key: key, Value: string(encoded)})
	}
	options = append(options, &model.Option{
		Key:   "CompletionRatioMeta",
		Value: buildCompletionRatioMetaValue(optionValues),
	})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    options,
	})
}

type OptionUpdateRequest struct {
	Key   string `json:"key"`
	Value any    `json:"value"`
}

func UpdatePasskeyDomains(c *gin.Context) {
	var request struct {
		RPID                *string `json:"rp_id"`
		LegacyRPIDs         *string `json:"legacy_rp_ids"`
		Origins             *string `json:"origins"`
		Preview             bool    `json:"preview"`
		RemovalConfirmation string  `json:"removal_confirmation"`
	}
	if err := common.DecodeJson(c.Request.Body, &request); err != nil || request.RPID == nil || request.LegacyRPIDs == nil || request.Origins == nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	change, err := model.UpdatePasskeyDomainOptions(map[string]string{
		"passkey.rp_id": *request.RPID, "passkey.legacy_rp_ids": *request.LegacyRPIDs, "passkey.origins": *request.Origins,
	}, request.Preview, request.RemovalConfirmation)
	if err != nil {
		writePasskeyDomainSettingsError(c, err)
		if !request.Preview {
			recordPasskeyDomainAudit(c, change, request.RemovalConfirmation != "", err)
		}
		return
	}
	if !request.Preview {
		recordPasskeyDomainAudit(c, change, request.RemovalConfirmation != "", nil)
	}
	common.ApiSuccess(c, change)
}

func writePasskeyDomainSettingsError(c *gin.Context, err error) {
	var removal *model.PasskeyDomainRemovalError
	if errors.As(err, &removal) {
		c.JSON(http.StatusConflict, gin.H{
			"success": false, "code": "PASSKEY_RP_ID_REMOVAL_CONFIRMATION_REQUIRED",
			"message": i18n.T(c, i18n.MsgPasskeyRPIDRemovalConfirmation), "data": removal.Change,
		})
		return
	}
	if errors.Is(err, system_setting.ErrPasskeyRPIDInvalid) {
		writeSecurityOperationError(c, err)
		return
	}
	common.ApiError(c, err)
}

func UpdateOption(c *gin.Context) {
	var option OptionUpdateRequest
	err := common.DecodeJson(c.Request.Body, &option)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "无效的参数",
		})
		return
	}
	switch option.Value.(type) {
	case bool:
		option.Value = common.Interface2String(option.Value.(bool))
	case float64:
		option.Value = common.Interface2String(option.Value.(float64))
	case int:
		option.Value = common.Interface2String(option.Value.(int))
	default:
		option.Value = fmt.Sprintf("%v", option.Value)
	}
	// LOCAL-ADAPT: upstream 2035a82ae — 归一化 key 首尾空白：白名单判定内部会
	// trim，此处先 trim 再进入校验与写库，避免带空白的 key 通过白名单却建立
	// 幽灵行。白名单（isKnownUpdateOptionKey）只放行 OptionMap 中已存在的 key
	//（InitOptionMap 播种契约），未知 key 一律拒绝且不建行。
	option.Key = strings.TrimSpace(option.Key)
	originalOptionValue := option.Value.(string)
	if !isKnownUpdateOptionKey(option.Key) {
		common.ApiErrorMsg(c, "未知配置项")
		return
	}

	// 签到金额类配置：前端按"元金额"录入，写库前换算为 quota 存储值。
	if strings.HasPrefix(option.Key, "checkin_setting.") {
		convertedValue, convertErr := convertCheckinOptionValueToStorage(option.Key, originalOptionValue)
		if convertErr != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": fmt.Sprintf("签到配置 %s 格式错误，请输入元金额", option.Key),
			})
			return
		}
		option.Value = convertedValue
	}

	switch option.Key {
	case "QuotaForInviter", "QuotaForInvitee", "QuotaForInviterMaxCount":
		if err := validateInviteQuotaOption(option.Key, option.Value.(string)); err != nil {
			if errors.Is(err, errPaymentComplianceRequired) {
				common.ApiErrorI18n(c, i18n.MsgPaymentComplianceRequired)
			} else {
				common.ApiErrorMsg(c, err.Error())
			}
			return
		}
	case "affiliate_rebate_setting.ratio", "affiliate_rebate_setting.required_consume_ratio":
		ratio, parseErr := strconv.ParseFloat(strings.TrimSpace(option.Value.(string)), 64)
		if parseErr != nil || ratio < 0 || ratio > 1 {
			common.ApiErrorMsg(c, "邀请充值返利比例配置必须在 0 到 1 之间")
			return
		}
		if option.Key == "affiliate_rebate_setting.ratio" && ratio > 0 && !operation_setting.IsPaymentComplianceConfirmed() {
			common.ApiErrorI18n(c, i18n.MsgPaymentComplianceRequired)
			return
		}
	case "affiliate_rebate_setting.min_topup_quota", "affiliate_rebate_setting.max_reward_count_per_invitee", "affiliate_rebate_setting.max_rewarded_invitees_per_inviter":
		value, parseErr := strconv.Atoi(strings.TrimSpace(option.Value.(string)))
		if parseErr != nil || value < 0 {
			common.ApiErrorMsg(c, "邀请充值返利配置必须为非负整数，0 表示不限制")
			return
		}
	case "Chats":
		// 写库前预校验 JSON，避免 updateOptionMap 解析失败后出现
		// "报错但已落库"：库与运行时都不接受坏值。
		var chats []map[string]string
		if err = common.UnmarshalJsonStr(option.Value.(string), &chats); err != nil {
			common.ApiErrorMsg(c, "快捷入口配置必须是 JSON 数组")
			return
		}
	case "AutoGroups":
		var autoGroups []string
		if err = common.UnmarshalJsonStr(option.Value.(string), &autoGroups); err != nil {
			common.ApiErrorMsg(c, "自动分组配置必须是 JSON 字符串数组")
			return
		}
	case peak_setting.OptionTimezone:
		if err := peak_setting.ValidateTimezone(option.Value.(string)); err != nil {
			common.ApiErrorMsg(c, err.Error())
			return
		}
	case peak_setting.OptionWindows:
		// 写库前预校验：坏窗口一旦落库，路由要么在高峰静默跳过渠道、要么永不
		// 跳过，两种失效都不会报错。
		if err := peak_setting.ValidateWindowsJSON(option.Value.(string)); err != nil {
			common.ApiErrorMsg(c, err.Error())
			return
		}
	default:
		if isPaymentComplianceOptionKey(option.Key) {
			common.ApiErrorMsg(c, "合规确认字段不允许通过通用设置接口修改")
			return
		}
	}
	if option.Key == "TaskPublicAddress" && option.Value.(string) != "" {
		if err := service.ValidateTaskArtifactBaseURL(option.Value.(string)); err != nil {
			common.ApiErrorMsg(c, err.Error())
			return
		}
	}
	switch option.Key {
	case "GitHubOAuthEnabled":
		if option.Value == "true" && common.GitHubClientId == "" {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "无法启用 GitHub OAuth，请先填入 GitHub Client Id 以及 GitHub Client Secret！",
			})
			return
		}
	case "discord.enabled":
		if option.Value == "true" && system_setting.GetDiscordSettings().ClientId == "" {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "无法启用 Discord OAuth，请先填入 Discord Client Id 以及 Discord Client Secret！",
			})
			return
		}
	case "oidc.enabled":
		if option.Value == "true" && system_setting.GetOIDCSettings().ClientId == "" {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "无法启用 OIDC 登录，请先填入 OIDC Client Id 以及 OIDC Client Secret！",
			})
			return
		}
	case "LinuxDOOAuthEnabled":
		if option.Value == "true" && common.LinuxDOClientId == "" {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "无法启用 LinuxDO OAuth，请先填入 LinuxDO Client Id 以及 LinuxDO Client Secret！",
			})
			return
		}
	case "EmailDomainRestrictionEnabled":
		if option.Value == "true" && len(common.EmailDomainWhitelist) == 0 {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "无法启用邮箱域名限制，请先填入限制的邮箱域名！",
			})
			return
		}
	case "WeChatAuthEnabled":
		if option.Value == "true" && common.WeChatServerAddress == "" {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "无法启用微信登录，请先填入微信登录相关配置信息！",
			})
			return
		}
	case "TurnstileCheckEnabled":
		if option.Value == "true" && common.TurnstileSiteKey == "" {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "无法启用 Turnstile 校验，请先填入 Turnstile 校验相关配置信息！",
			})

			return
		}
	case "TelegramOAuthEnabled":
		if option.Value == "true" && !system_setting.GetTelegramSettings().IsConfigured() {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"code":    "TELEGRAM_OAUTH_NOT_CONFIGURED",
				"message": "Telegram OAuth is not configured or enabled. Please contact your administrator.",
			})
			return
		}
	case "theme.frontend":
		if option.Value != "default" {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "Classic 前端已移除，主题只能设置为 default",
			})
			return
		}
	case "GroupRatio":
		err = ratio_setting.CheckGroupRatio(option.Value.(string))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
	case "gemini.safety_settings":
		err = model_setting.ValidateGeminiSafetySettings(option.Value.(string))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
	case "claude.default_max_tokens":
		err = model_setting.ValidateClaudeDefaultMaxTokens(option.Value.(string))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
	case operation_setting.ToolPriceOptionKey:
		err = operation_setting.ValidateToolPricesJSON(option.Value.(string))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
	case "ImageRatio":
		err = ratio_setting.UpdateImageRatioByJSONString(option.Value.(string))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "图片倍率设置失败: " + err.Error(),
			})
			return
		}
	case "AudioRatio":
		err = ratio_setting.UpdateAudioRatioByJSONString(option.Value.(string))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "音频倍率设置失败: " + err.Error(),
			})
			return
		}
	case "AudioCompletionRatio":
		err = ratio_setting.UpdateAudioCompletionRatioByJSONString(option.Value.(string))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "音频补全倍率设置失败: " + err.Error(),
			})
			return
		}
	case "CreateCacheRatio":
		err = ratio_setting.UpdateCreateCacheRatioByJSONString(option.Value.(string))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "缓存创建倍率设置失败: " + err.Error(),
			})
			return
		}
	case "ModelRequestRateLimitGroup":
		err = setting.CheckModelRequestRateLimitGroup(option.Value.(string))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
	case "AutomaticDisableStatusCodes":
		_, err = operation_setting.ParseHTTPStatusCodeRanges(option.Value.(string))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
	case "AutomaticRetryStatusCodes":
		_, err = operation_setting.ParseHTTPStatusCodeRanges(option.Value.(string))
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
	case "billing_setting.billing_expr":
		expressions := make(map[string]string)
		if err = common.UnmarshalJsonStr(option.Value.(string), &expressions); err != nil {
			common.ApiErrorMsg(c, "计费表达式配置必须是模型到表达式的 JSON 对象: "+err.Error())
			return
		}
		models := make([]string, 0, len(expressions))
		for modelName := range expressions {
			models = append(models, modelName)
		}
		sort.Strings(models)
		storedVariants := billing_setting.GetPluginBillingExprCopy()
		for _, modelName := range models {
			variants := make(map[string]any)
			for key, expression := range storedVariants {
				if plugin, name, ok := billing_setting.SplitPluginBillingExprKey(key); ok && name == modelName {
					variants[plugin] = expression
				}
			}
			err = model.ValidateModelPricing(modelName, model.PricingValues{
				"billing_setting.billing_expr":          expressions[modelName],
				billing_setting.PluginBillingExprOption: variants,
			})
			if err != nil {
				common.ApiErrorMsg(c, fmt.Sprintf("模型 %s 的计费表达式无效: %v", modelName, err))
				return
			}
		}
	case billing_setting.PluginBillingExprOption:
		var expressions map[string]string
		if err = common.UnmarshalJsonStr(option.Value.(string), &expressions); err != nil || expressions == nil {
			common.ApiErrorMsg(c, "plugin billing expressions must be a JSON object")
			return
		}
		for key, expression := range expressions {
			plugin, name, valid := billing_setting.SplitPluginBillingExprKey(key)
			if !valid {
				common.ApiErrorMsg(c, "invalid plugin billing expression key: "+key)
				return
			}
			if err = model.ValidateModelPricing(name, model.PricingValues{
				billing_setting.PluginBillingExprOption: map[string]any{plugin: expression},
			}); err != nil {
				common.ApiErrorMsg(c, err.Error())
				return
			}
		}
	case "console_setting.api_info":
		err = console_setting.ValidateConsoleSettings(option.Value.(string), "ApiInfo")
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
	case "console_setting.announcements":
		err = console_setting.ValidateConsoleSettings(option.Value.(string), "Announcements")
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
	case "console_setting.faq":
		err = console_setting.ValidateConsoleSettings(option.Value.(string), "FAQ")
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
	case "console_setting.uptime_kuma_groups":
		err = console_setting.ValidateConsoleSettings(option.Value.(string), "UptimeKumaGroups")
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
	}
	// LOCAL-ADAPT: upstream 2035a82ae — 签到/抽奖配置数值校验（元金额已在上方
	// 换算为 quota，此处校验纯数值边界）。
	if strings.HasPrefix(option.Key, "checkin_setting.") {
		if err := validateCheckinOptionValue(option.Key, option.Value.(string)); err != nil {
			common.ApiErrorMsg(c, err.Error())
			return
		}
	}
	if strings.HasPrefix(option.Key, "lottery_setting.") {
		if err := validateLotteryOptionValue(option.Key, option.Value.(string)); err != nil {
			common.ApiErrorMsg(c, err.Error())
			return
		}
	}
	if model.IsPasskeyDomainOption(option.Key) {
		change, updateErr := model.UpdatePasskeyDomainOptions(map[string]string{option.Key: option.Value.(string)}, false, "")
		if updateErr != nil {
			writePasskeyDomainSettingsError(c, updateErr)
			recordPasskeyDomainAudit(c, change, false, updateErr)
			return
		}
		recordPasskeyDomainAudit(c, change, false, nil)
		common.ApiSuccess(c, change)
		return
	}
	err = model.UpdateOption(option.Key, option.Value.(string))
	if err != nil {
		if errors.Is(err, system_setting.ErrPasskeyRPIDInvalid) {
			writeSecurityOperationError(c, err)
		} else {
			common.ApiError(c, err)
		}
		return
	}
	// 出于安全考虑只记录被修改的配置项名称，不记录配置值（可能含密钥等敏感信息）。
	recordManageAudit(c, "option.update", map[string]any{
		"key": option.Key,
	})
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
}

// LOCAL-ADAPT: upstream 2035a82ae — 二开前端写白名单（自 backup 迁入）。
func isKnownUpdateOptionKey(key string) bool {
	return model.IsKnownOptionKey(key)
}

func containsDomain(domains []string, target string) bool {
	target = strings.ToLower(strings.TrimSpace(target))
	for _, domain := range domains {
		if strings.ToLower(strings.TrimSpace(domain)) == target {
			return true
		}
	}
	return false
}
