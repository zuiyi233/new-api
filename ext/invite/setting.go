package invite

import (
	"errors"
	"math"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

type AffiliateRebateSetting struct {
	Enabled                       bool    `json:"enabled"`
	Ratio                         float64 `json:"ratio"`
	MinTopupQuota                 int     `json:"min_topup_quota"`
	RequiredConsumeRatio          float64 `json:"required_consume_ratio"`
	MaxRewardCountPerInvitee      int     `json:"max_reward_count_per_invitee"`
	MaxRewardedInviteesPerInviter int     `json:"max_rewarded_invitees_per_inviter"`
}

var affiliateRebateSetting = AffiliateRebateSetting{
	Enabled:                       true,
	Ratio:                         0.05,
	MinTopupQuota:                 int(10 * common.QuotaPerUnit),
	RequiredConsumeRatio:          0.5,
	MaxRewardCountPerInvitee:      5,
	MaxRewardedInviteesPerInviter: 0,
}

func RegisterConfig() {
	config.GlobalConfig.Register("affiliate_rebate_setting", &affiliateRebateSetting)
}

func GetAffiliateRebateSetting() *AffiliateRebateSetting {
	return &affiliateRebateSetting
}

type rebateCaps struct {
	maxRewardCountPerInvitee      int
	maxRewardedInviteesPerInviter int
}

type rebateRegistrationConfig struct {
	ratio                float64
	minTopupQuota        int
	requiredConsumeRatio float64
	caps                 rebateCaps
}

// normalizeAffiliateRebateSetting keeps the legacy fail-closed semantics:
// a disabled setting or an invalid reward ratio skips registration silently,
// while an invalid required-consume ratio is rejected explicitly.
func normalizeAffiliateRebateSetting(setting *AffiliateRebateSetting) (rebateRegistrationConfig, bool, error) {
	if setting == nil || !setting.Enabled {
		return rebateRegistrationConfig{}, false, nil
	}
	if setting.Ratio <= 0 || math.IsNaN(setting.Ratio) || math.IsInf(setting.Ratio, 0) {
		return rebateRegistrationConfig{}, false, nil
	}
	if math.IsNaN(setting.RequiredConsumeRatio) || math.IsInf(setting.RequiredConsumeRatio, 0) {
		return rebateRegistrationConfig{}, false, errors.New("affiliate rebate consume ratio is invalid")
	}
	return rebateRegistrationConfig{
		ratio:                setting.Ratio,
		minTopupQuota:        setting.MinTopupQuota,
		requiredConsumeRatio: min(max(setting.RequiredConsumeRatio, 0), 1),
		caps: rebateCaps{
			maxRewardCountPerInvitee:      setting.MaxRewardCountPerInvitee,
			maxRewardedInviteesPerInviter: setting.MaxRewardedInviteesPerInviter,
		},
	}, true, nil
}

func capsFromSetting(setting *AffiliateRebateSetting) rebateCaps {
	if setting == nil {
		return rebateCaps{}
	}
	return rebateCaps{
		maxRewardCountPerInvitee:      setting.MaxRewardCountPerInvitee,
		maxRewardedInviteesPerInviter: setting.MaxRewardedInviteesPerInviter,
	}
}
