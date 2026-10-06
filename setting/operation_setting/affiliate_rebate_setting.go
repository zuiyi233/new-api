package operation_setting

import (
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

func init() {
	config.GlobalConfig.Register("affiliate_rebate_setting", &affiliateRebateSetting)
}

func GetAffiliateRebateSetting() *AffiliateRebateSetting {
	return &affiliateRebateSetting
}
