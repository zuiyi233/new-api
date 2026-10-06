package operation_setting

import "testing"

func TestNormalizeCheckinTierConfigRepairsWindows1252UTF8MojibakeTierName(t *testing.T) {
	tier := CheckinTierConfig{
		Tier:           CheckinTierBasic,
		TierName:       "åŸºç¡€ç­¾åˆ°",
		Enabled:        true,
		RewardMode:     CheckinRewardModeConsumeRate,
		RewardMinQuota: 1,
		RewardMaxQuota: 1,
		RewardBands: []CheckinRewardBand{
			{MinQuota: 1, MaxQuota: 1, Weight: 1},
		},
	}

	normalized := normalizeCheckinTierConfig(tier, defaultCheckinTiers()[0])

	if normalized.TierName != "基础签到" {
		t.Fatalf("expected repaired tier name 基础签到, got %q", normalized.TierName)
	}
}

func TestNormalizeCheckinTierConfigKeepsNormalLatinTierName(t *testing.T) {
	tier := CheckinTierConfig{
		Tier:           CheckinTierBasic,
		TierName:       "Café Basic",
		Enabled:        true,
		RewardMode:     CheckinRewardModeConsumeRate,
		RewardMinQuota: 1,
		RewardMaxQuota: 1,
		RewardBands: []CheckinRewardBand{
			{MinQuota: 1, MaxQuota: 1, Weight: 1},
		},
	}

	normalized := normalizeCheckinTierConfig(tier, defaultCheckinTiers()[0])

	if normalized.TierName != "Café Basic" {
		t.Fatalf("expected normal latin tier name unchanged, got %q", normalized.TierName)
	}
}
