package checkin

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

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
		if b.Weight <= 0 || b.MaxQuota < b.MinQuota {
			continue
		}
		b.MinQuota = max(b.MinQuota, minQuota)
		b.MaxQuota = min(b.MaxQuota, maxQuota)
		if b.MaxQuota < b.MinQuota {
			continue
		}
		normalized = append(normalized, b)
	}
	if len(normalized) == 0 {
		normalized = make([]CheckinRewardBand, len(fallback))
		copy(normalized, fallback)
		for i := range normalized {
			normalized[i].MinQuota = max(normalized[i].MinQuota, minQuota)
			normalized[i].MaxQuota = min(normalized[i].MaxQuota, maxQuota)
			if normalized[i].MaxQuota < normalized[i].MinQuota {
				normalized[i].MaxQuota = normalized[i].MinQuota
			}
		}
	}
	slices.SortStableFunc(normalized, func(a, b CheckinRewardBand) int {
		if a.MinQuota != b.MinQuota {
			return cmp.Compare(a.MinQuota, b.MinQuota)
		}
		return cmp.Compare(a.MaxQuota, b.MaxQuota)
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
	tier.MinBalanceQuota = max(tier.MinBalanceQuota, 0)
	tier.MaxBalanceQuota = max(tier.MaxBalanceQuota, 0)
	if tier.MaxBalanceQuota > 0 && tier.MaxBalanceQuota < tier.MinBalanceQuota {
		tier.MaxBalanceQuota = tier.MinBalanceQuota
	}
	tier.MinConsumeQuota = max(tier.MinConsumeQuota, 0)
	tier.MaxConsumeQuota = max(tier.MaxConsumeQuota, 0)
	if tier.MinConsumeQuota == 0 && tier.MaxConsumeQuota == 0 &&
		(tier.MinBalanceQuota > 0 || tier.MaxBalanceQuota > 0) {
		tier.MinConsumeQuota = tier.MinBalanceQuota
		tier.MaxConsumeQuota = tier.MaxBalanceQuota
	}
	if tier.MaxConsumeQuota > 0 && tier.MaxConsumeQuota < tier.MinConsumeQuota {
		tier.MaxConsumeQuota = tier.MinConsumeQuota
	}
	tier.RewardMode = normalizeRewardMode(tier.RewardMode)
	tier.RewardMinQuota = max(tier.RewardMinQuota, 0)
	tier.RewardMaxQuota = max(tier.RewardMaxQuota, 0)
	if tier.RewardMaxQuota < tier.RewardMinQuota {
		tier.RewardMaxQuota = tier.RewardMinQuota
	}
	tier.RewardMinRatio, tier.RewardMaxRatio = normalizeRewardRatios(tier.RewardMinRatio, tier.RewardMaxRatio)
	tier.RewardCapQuota = max(tier.RewardCapQuota, 0)
	fallbackBands := fallback.RewardBands
	if len(fallbackBands) == 0 {
		fallbackBands = defaultBasicRewardBands()
	}
	tier.RewardBands = normalizeRewardBands(tier.RewardBands, tier.RewardMinQuota, tier.RewardMaxQuota, fallbackBands)
	return tier
}

func normalizeRewardRatios(minRatio, maxRatio float64) (float64, float64) {
	if math.IsNaN(minRatio) || math.IsInf(minRatio, 0) || minRatio < 0 {
		minRatio = 0
	}
	if math.IsNaN(maxRatio) || math.IsInf(maxRatio, 0) || maxRatio < 0 {
		maxRatio = minRatio
	}
	if maxRatio > 1 {
		maxRatio = 1
	}
	if maxRatio < minRatio {
		maxRatio = minRatio
	}
	return minRatio, maxRatio
}

func legacyCheckinTiers(setting CheckinSetting) []CheckinTierConfig {
	tiers := []CheckinTierConfig{
		{
			Tier: CheckinTierBasic, TierName: "基础签到", Enabled: true,
			MinBalanceQuota: setting.EntryMinBalanceQuota, MaxBalanceQuota: setting.EntryMaxBalanceQuota,
			MinConsumeQuota: setting.EntryMinConsumeQuota, MaxConsumeQuota: setting.EntryMaxConsumeQuota,
			RewardMode: CheckinRewardModeFixedQuota, RewardMinQuota: setting.EntryMinQuota,
			RewardMaxQuota: setting.EntryMaxQuota, RewardBands: setting.EntryRewardBands,
		},
		{
			Tier: CheckinTierMedium, TierName: "中级签到", Enabled: true,
			MinBalanceQuota: setting.BasicMinBalanceQuota, MaxBalanceQuota: setting.BasicMaxBalanceQuota,
			MinConsumeQuota: setting.BasicMinConsumeQuota, MaxConsumeQuota: setting.BasicMaxConsumeQuota,
			RewardMode: CheckinRewardModeFixedQuota, RewardMinQuota: setting.MinQuota,
			RewardMaxQuota: setting.MaxQuota, RewardBands: setting.BasicRewardBands,
		},
	}
	if setting.AdvancedEnabled {
		tiers = append(tiers, CheckinTierConfig{
			Tier: CheckinTierAdvanced, TierName: "高级签到", Enabled: true,
			MinBalanceQuota: setting.AdvancedMinBalanceQuota, MaxBalanceQuota: setting.AdvancedMaxBalanceQuota,
			MinConsumeQuota: setting.AdvancedMinConsumeQuota, MaxConsumeQuota: setting.AdvancedMaxConsumeQuota,
			RewardMode: CheckinRewardModeFixedQuota, RewardMinQuota: setting.AdvancedMinQuota,
			RewardMaxQuota: setting.AdvancedMaxQuota, RewardBands: setting.AdvancedRewardBands,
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
		fallbackIndex := min(i, len(fallbackTiers)-1)
		normalized = append(normalized, normalizeCheckinTierConfig(rawTiers[i], fallbackTiers[fallbackIndex]))
	}
	if len(normalized) == 0 {
		normalized = defaultCheckinTiers()
	}
	slices.SortStableFunc(normalized, func(a, b CheckinTierConfig) int {
		if a.MinConsumeQuota != b.MinConsumeQuota {
			return cmp.Compare(a.MinConsumeQuota, b.MinConsumeQuota)
		}
		return cmp.Compare(a.MinBalanceQuota, b.MinBalanceQuota)
	})
	return normalized
}

func normalizeEntryTierSettings(s *CheckinSetting) {
	s.EntryMinBalanceQuota = max(s.EntryMinBalanceQuota, 0)
	s.EntryMaxBalanceQuota = max(s.EntryMaxBalanceQuota, 0)
	if s.EntryMaxBalanceQuota > 0 && s.EntryMaxBalanceQuota < s.EntryMinBalanceQuota {
		s.EntryMaxBalanceQuota = s.EntryMinBalanceQuota
	}
	s.EntryMinConsumeQuota = max(s.EntryMinConsumeQuota, 0)
	s.EntryMaxConsumeQuota = max(s.EntryMaxConsumeQuota, 0)
	if s.EntryMinConsumeQuota == 0 && s.EntryMaxConsumeQuota == 0 &&
		(s.EntryMinBalanceQuota > 0 || s.EntryMaxBalanceQuota > 0) {
		s.EntryMinConsumeQuota = s.EntryMinBalanceQuota
		s.EntryMaxConsumeQuota = s.EntryMaxBalanceQuota
	}
	if s.EntryMaxConsumeQuota > 0 && s.EntryMaxConsumeQuota < s.EntryMinConsumeQuota {
		s.EntryMaxConsumeQuota = s.EntryMinConsumeQuota
	}
	s.EntryMinQuota = max(s.EntryMinQuota, 0)
	s.EntryMaxQuota = max(s.EntryMaxQuota, 0)
	if s.EntryMaxQuota < s.EntryMinQuota {
		s.EntryMaxQuota = s.EntryMinQuota
	}
	s.EntryRewardBands = normalizeRewardBands(s.EntryRewardBands, s.EntryMinQuota, s.EntryMaxQuota, defaultEntryRewardBands())
}

func normalizeBasicTierSettings(s *CheckinSetting) {
	s.BasicMinBalanceQuota = max(s.BasicMinBalanceQuota, s.EntryMinBalanceQuota)
	s.BasicMaxBalanceQuota = max(s.BasicMaxBalanceQuota, 0)
	if s.BasicMaxBalanceQuota > 0 && s.BasicMaxBalanceQuota < s.BasicMinBalanceQuota {
		s.BasicMaxBalanceQuota = s.BasicMinBalanceQuota
	}
	s.BasicMinConsumeQuota = max(s.BasicMinConsumeQuota, s.EntryMinConsumeQuota)
	s.BasicMaxConsumeQuota = max(s.BasicMaxConsumeQuota, 0)
	if s.BasicMinConsumeQuota == 0 && s.BasicMaxConsumeQuota == 0 &&
		(s.BasicMinBalanceQuota > 0 || s.BasicMaxBalanceQuota > 0) {
		s.BasicMinConsumeQuota = s.BasicMinBalanceQuota
		s.BasicMaxConsumeQuota = s.BasicMaxBalanceQuota
	}
	if s.BasicMaxConsumeQuota > 0 && s.BasicMaxConsumeQuota < s.BasicMinConsumeQuota {
		s.BasicMaxConsumeQuota = s.BasicMinConsumeQuota
	}
	s.MinQuota = max(s.MinQuota, 0)
	s.MaxQuota = max(s.MaxQuota, 0)
	if s.MaxQuota < s.MinQuota {
		s.MaxQuota = s.MinQuota
	}
	s.BasicRewardBands = normalizeRewardBands(s.BasicRewardBands, s.MinQuota, s.MaxQuota, defaultBasicRewardBands())
}

func normalizeAdvancedTierSettings(s *CheckinSetting) {
	s.AdvancedMinBalanceQuota = max(s.AdvancedMinBalanceQuota, s.BasicMinBalanceQuota)
	s.AdvancedMaxBalanceQuota = max(s.AdvancedMaxBalanceQuota, 0)
	if s.AdvancedMaxBalanceQuota > 0 && s.AdvancedMaxBalanceQuota < s.AdvancedMinBalanceQuota {
		s.AdvancedMaxBalanceQuota = s.AdvancedMinBalanceQuota
	}
	s.AdvancedMinConsumeQuota = max(s.AdvancedMinConsumeQuota, s.BasicMinConsumeQuota)
	s.AdvancedMaxConsumeQuota = max(s.AdvancedMaxConsumeQuota, 0)
	if s.AdvancedMinConsumeQuota == 0 && s.AdvancedMaxConsumeQuota == 0 &&
		(s.AdvancedMinBalanceQuota > 0 || s.AdvancedMaxBalanceQuota > 0) {
		s.AdvancedMinConsumeQuota = s.AdvancedMinBalanceQuota
		s.AdvancedMaxConsumeQuota = s.AdvancedMaxBalanceQuota
	}
	if s.AdvancedMaxConsumeQuota > 0 && s.AdvancedMaxConsumeQuota < s.AdvancedMinConsumeQuota {
		s.AdvancedMaxConsumeQuota = s.AdvancedMinConsumeQuota
	}
	s.AdvancedMinQuota = max(s.AdvancedMinQuota, 0)
	s.AdvancedMaxQuota = max(s.AdvancedMaxQuota, 0)
	if s.AdvancedMaxQuota < s.AdvancedMinQuota {
		s.AdvancedMaxQuota = s.AdvancedMinQuota
	}
	s.AdvancedRewardBands = normalizeRewardBands(s.AdvancedRewardBands, s.AdvancedMinQuota, s.AdvancedMaxQuota, defaultAdvancedRewardBands())
}

func normalizeCheckinMakeupGrantRules(setting CheckinSetting) []CheckinMakeupGrantRule {
	source := setting.MakeupGrantRules
	if len(source) == 0 && setting.MakeupGrantIntervalDay > 0 && setting.MakeupGrantCount > 0 {
		source = []CheckinMakeupGrantRule{{Days: setting.MakeupGrantIntervalDay, Count: setting.MakeupGrantCount}}
	}
	if len(source) == 0 {
		source = defaultCheckinMakeupGrantRules()
	}
	byDays := make(map[int]int, len(source))
	for _, rule := range source {
		if rule.Days <= 0 || rule.Count <= 0 {
			continue
		}
		days := min(rule.Days, 3650)
		count := min(rule.Count, 100)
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
	slices.Sort(daysList)
	normalized := make([]CheckinMakeupGrantRule, 0, len(daysList))
	for _, days := range daysList {
		normalized = append(normalized, CheckinMakeupGrantRule{Days: days, Count: byDays[days]})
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
		normalized = append(normalized, min(max(p, 0), 1))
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
		reward.RewardRatio = min(max(reward.RewardRatio, 0), 1)
		reward.RewardCapQuota = max(reward.RewardCapQuota, 0)
		filtered = append(filtered, reward)
	}
	if len(filtered) == 0 {
		filtered = defaultCheckinMilestoneRewards()
	}
	slices.SortStableFunc(filtered, func(a, b CheckinMilestoneReward) int {
		return cmp.Compare(a.Days, b.Days)
	})
	return filtered
}

func normalizeCheckinSetting(raw *CheckinSetting) CheckinSetting {
	if raw == nil {
		return CheckinSetting{}
	}
	normalized := *raw
	normalizeEntryTierSettings(&normalized)
	normalizeBasicTierSettings(&normalized)
	normalizeAdvancedTierSettings(&normalized)
	normalized.MinIntervalHours = max(normalized.MinIntervalHours, 0)
	normalized.WeeklyRewardCapQuota = max(normalized.WeeklyRewardCapQuota, 0)
	if math.IsNaN(normalized.DailyRewardBudgetRatio) || math.IsInf(normalized.DailyRewardBudgetRatio, 0) ||
		normalized.DailyRewardBudgetRatio < 0 {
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
	normalized.MakeupGrantIntervalDay = max(normalized.MakeupGrantIntervalDay, 0)
	normalized.MakeupGrantCount = max(normalized.MakeupGrantCount, 0)
	normalized.MakeupGrantRules = normalizeCheckinMakeupGrantRules(normalized)
	normalized.MakeupMaxBackfillDays = max(normalized.MakeupMaxBackfillDays, 1)
	return normalized
}
