package checkin

import (
	"errors"

	"github.com/QuantumNous/new-api/ext/lottery"
	"github.com/QuantumNous/new-api/model"
)

// LotteryProvider adapts the check-in rules to lottery.CheckinProvider.
type LotteryProvider struct{}

func NewLotteryProvider() *LotteryProvider {
	return &LotteryProvider{}
}

var _ lottery.CheckinProvider = (*LotteryProvider)(nil)

func (p *LotteryProvider) ResolveTier(userID int) (string, string, error) {
	return ResolveLotteryTier(userID)
}

func (p *LotteryProvider) ResolveEligibility(userID int) (string, string, int, error) {
	return ResolveLotteryEligibility(userID)
}

func (p *LotteryProvider) ResolveBalanceTier(userID int) (string, bool, error) {
	return ResolveLotteryBalanceTier(userID)
}

func (p *LotteryProvider) Progress(userID int) (int, bool, error) {
	return LotteryProgress(userID)
}

func (p *LotteryProvider) TotalCheckins(userID int) (int64, error) {
	return TotalCheckins(userID)
}

func ResolveLotteryTier(userID int) (tier string, lockReason string, err error) {
	if model.DB == nil {
		return "", "", errors.New("database is not initialized")
	}
	userQuota, err := model.GetUserQuota(userID, true)
	if err != nil {
		return "", "", err
	}
	_, eligibility := buildUserCheckinBalanceEligibility(userQuota, GetNormalizedCheckinSetting())
	if !eligibility.CanCheckin {
		if eligibility.LockReason != "" {
			return "", eligibility.LockReason, nil
		}
		return "", "当前签到资格不可用", nil
	}
	switch eligibility.CurrentTier {
	case "":
		return CheckinTierBasic, "", nil
	case CheckinTierAdvanced, CheckinTierMedium, CheckinTierBasic:
		return eligibility.CurrentTier, "", nil
	default:
		return CheckinTierMedium, "", nil
	}
}

func ResolveLotteryEligibility(userID int) (currentTier string, lockReason string, nextTierMinBalanceQuota int, err error) {
	if model.DB == nil {
		return "", "", 0, errors.New("database is not initialized")
	}
	userQuota, err := model.GetUserQuota(userID, true)
	if err != nil {
		return "", "", 0, err
	}
	_, eligibility := buildUserCheckinBalanceEligibility(userQuota, GetNormalizedCheckinSetting())
	return eligibility.CurrentTier, eligibility.LockReason, eligibility.NextTierMinBalanceQuota, nil
}

func ResolveLotteryBalanceTier(userID int) (tier string, qualified bool, err error) {
	if model.DB == nil {
		return "", false, errors.New("database is not initialized")
	}
	userQuota, err := model.GetUserQuota(userID, true)
	if err != nil {
		return "", false, err
	}
	policies := buildCheckinTierPolicies(GetNormalizedCheckinSetting())
	selectedTier := CheckinTierBasic
	hasEnabledPolicy := false
	for i := range policies {
		policy := policies[i]
		if !policy.Enabled {
			continue
		}
		if !hasEnabledPolicy {
			hasEnabledPolicy = true
			if userQuota < policy.MinBalanceQuota {
				return "", false, nil
			}
			selectedTier = policy.Tier
		}
		if userQuota >= policy.MinBalanceQuota {
			selectedTier = policy.Tier
		}
		maxQuota := policy.MaxBalanceQuota
		if userQuota >= policy.MinBalanceQuota && (maxQuota <= 0 || userQuota <= maxQuota) {
			return policy.Tier, true, nil
		}
		if userQuota < policy.MinBalanceQuota {
			return selectedTier, true, nil
		}
	}
	if !hasEnabledPolicy {
		return "", false, nil
	}
	return selectedTier, true, nil
}

func LotteryProgress(userID int) (currentStreakDays int, wheelUnlocked bool, err error) {
	progress, err := GetUserCheckinProgress(userID)
	if err != nil {
		return 0, false, err
	}
	return progress.CurrentStreakDays, progress.WheelUnlocked, nil
}

func TotalCheckins(userID int) (int64, error) {
	if model.DB == nil {
		return 0, errors.New("database is not initialized")
	}
	var total int64
	err := model.DB.Model(&model.Checkin{}).Where("user_id = ?", userID).Count(&total).Error
	return total, err
}
