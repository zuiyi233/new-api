package checkin

import (
	crand "crypto/rand"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

type CheckinTierPolicy struct {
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
	Eligible        bool                `json:"eligible"`
}

type CheckinEligibility struct {
	CanCheckin bool `json:"can_checkin"`

	CurrentQuota            int `json:"current_quota"`
	TodayConsumedQuota      int `json:"today_consumed_quota"`
	CurrentEligibilityQuota int `json:"current_eligibility_quota"`

	CurrentTier                string `json:"current_tier"`
	CurrentTierName            string `json:"current_tier_name"`
	CurrentTierMaxBalanceQuota int    `json:"current_tier_max_balance_quota"`
	CurrentTierMaxConsumeQuota int    `json:"current_tier_max_consume_quota"`

	RewardMinQuota int `json:"reward_min_quota"`
	RewardMaxQuota int `json:"reward_max_quota"`

	NextTier                string `json:"next_tier"`
	NextTierName            string `json:"next_tier_name"`
	NextTierMinBalanceQuota int    `json:"next_tier_min_balance_quota"`
	NextTierMinConsumeQuota int    `json:"next_tier_min_consume_quota"`

	WeeklyRewardCapQuota       int     `json:"weekly_reward_cap_quota"`
	WeeklyRewardAwardedQuota   int     `json:"weekly_reward_awarded_quota"`
	WeeklyRewardRemainingQuota int     `json:"weekly_reward_remaining_quota"`
	DailyRewardBudgetRatio     float64 `json:"daily_reward_budget_ratio"`
	DailyRewardBudgetQuota     int     `json:"daily_reward_budget_quota"`
	DailyRewardAwardedQuota    int     `json:"daily_reward_awarded_quota"`
	DailyRewardRemainingQuota  int     `json:"daily_reward_remaining_quota"`

	LockReason string `json:"lock_reason"`
}

func getTierDisplayName(tier string) string {
	switch tier {
	case CheckinTierAdvanced:
		return "高级签到"
	case CheckinTierMedium:
		return "中级签到"
	case CheckinTierBasic:
		return "基础签到"
	default:
		return "未解锁"
	}
}

func buildCheckinTierPolicies(setting CheckinSetting) []CheckinTierPolicy {
	if len(setting.Tiers) > 0 {
		policies := make([]CheckinTierPolicy, 0, len(setting.Tiers))
		for i := range setting.Tiers {
			tier := setting.Tiers[i]
			policies = append(policies, CheckinTierPolicy{
				Tier: tier.Tier, TierName: tier.TierName, Enabled: tier.Enabled,
				MinBalanceQuota: tier.MinBalanceQuota, MaxBalanceQuota: tier.MaxBalanceQuota,
				MinConsumeQuota: tier.MinConsumeQuota, MaxConsumeQuota: tier.MaxConsumeQuota,
				RewardMode: tier.RewardMode, RewardMinQuota: tier.RewardMinQuota,
				RewardMaxQuota: tier.RewardMaxQuota, RewardBands: tier.RewardBands,
				RewardMinRatio: tier.RewardMinRatio, RewardMaxRatio: tier.RewardMaxRatio,
				RewardCapQuota: tier.RewardCapQuota,
			})
		}
		return policies
	}
	policies := []CheckinTierPolicy{
		{
			Tier: CheckinTierBasic, TierName: getTierDisplayName(CheckinTierBasic), Enabled: true,
			MinBalanceQuota: setting.EntryMinBalanceQuota, MaxBalanceQuota: setting.EntryMaxBalanceQuota,
			MinConsumeQuota: setting.EntryMinConsumeQuota, MaxConsumeQuota: setting.EntryMaxConsumeQuota,
			RewardMode: CheckinRewardModeFixedQuota, RewardMinQuota: setting.EntryMinQuota,
			RewardMaxQuota: setting.EntryMaxQuota,
			RewardBands:    GetRewardBandsByTier(setting, CheckinTierBasic),
		},
		{
			Tier: CheckinTierMedium, TierName: getTierDisplayName(CheckinTierMedium), Enabled: true,
			MinBalanceQuota: setting.BasicMinBalanceQuota, MaxBalanceQuota: setting.BasicMaxBalanceQuota,
			MinConsumeQuota: setting.BasicMinConsumeQuota, MaxConsumeQuota: setting.BasicMaxConsumeQuota,
			RewardMode: CheckinRewardModeFixedQuota, RewardMinQuota: setting.MinQuota,
			RewardMaxQuota: setting.MaxQuota,
			RewardBands:    GetRewardBandsByTier(setting, CheckinTierMedium),
		},
	}
	if setting.AdvancedEnabled {
		policies = append(policies, CheckinTierPolicy{
			Tier: CheckinTierAdvanced, TierName: getTierDisplayName(CheckinTierAdvanced), Enabled: true,
			MinBalanceQuota: setting.AdvancedMinBalanceQuota, MaxBalanceQuota: setting.AdvancedMaxBalanceQuota,
			MinConsumeQuota: setting.AdvancedMinConsumeQuota, MaxConsumeQuota: setting.AdvancedMaxConsumeQuota,
			RewardMode: CheckinRewardModeFixedQuota, RewardMinQuota: setting.AdvancedMinQuota,
			RewardMaxQuota: setting.AdvancedMaxQuota,
			RewardBands:    GetRewardBandsByTier(setting, CheckinTierAdvanced),
		})
	}
	return policies
}

func buildUserCheckinEligibility(currentQuota int, setting CheckinSetting) ([]CheckinTierPolicy, CheckinEligibility) {
	policies := buildCheckinTierPolicies(setting)
	return buildCheckinEligibilityByQuota(currentQuota, policies, setting, true)
}

func tierMinQuota(policy CheckinTierPolicy, useConsumeQuota bool) int {
	if useConsumeQuota {
		return policy.MinConsumeQuota
	}
	return policy.MinBalanceQuota
}

func buildCheckinEligibilityByQuota(
	currentQuota int,
	policies []CheckinTierPolicy,
	setting CheckinSetting,
	useConsumeQuota bool,
) ([]CheckinTierPolicy, CheckinEligibility) {
	eligibility := CheckinEligibility{
		CurrentQuota: currentQuota, TodayConsumedQuota: currentQuota,
		CurrentEligibilityQuota: currentQuota, CurrentTier: "none",
	}
	eligiblePolicies := make([]CheckinTierPolicy, 0, len(policies))
	var nextTier *CheckinTierPolicy
	maxReachableQuota := 0
	for i := range policies {
		if !policies[i].Enabled {
			continue
		}
		minQuota, maxQuota := policies[i].MinBalanceQuota, policies[i].MaxBalanceQuota
		if useConsumeQuota {
			minQuota, maxQuota = policies[i].MinConsumeQuota, policies[i].MaxConsumeQuota
		}
		if currentQuota >= minQuota && (maxQuota <= 0 || currentQuota <= maxQuota) {
			policies[i].Eligible = true
			eligiblePolicies = append(eligiblePolicies, policies[i])
		}
		if currentQuota < minQuota &&
			(nextTier == nil || minQuota < tierMinQuota(*nextTier, useConsumeQuota)) {
			candidate := policies[i]
			nextTier = &candidate
		}
		maxReachableQuota = max(maxReachableQuota, maxQuota)
	}
	if len(eligiblePolicies) == 0 {
		eligibility.CanCheckin = false
		applyNextTierEligibility(&eligibility, nextTier)
		eligibility.LockReason = buildNoEligibleCheckinLockReason(currentQuota, nextTier, maxReachableQuota, useConsumeQuota)
		return policies, eligibility
	}
	selectedPolicy := selectEligibleCheckinPolicy(eligiblePolicies, setting.RewardRule)
	eligibility.CanCheckin = true
	eligibility.CurrentTier = selectedPolicy.Tier
	eligibility.CurrentTierName = selectedPolicy.TierName
	eligibility.CurrentTierMaxBalanceQuota = selectedPolicy.MaxBalanceQuota
	eligibility.CurrentTierMaxConsumeQuota = selectedPolicy.MaxConsumeQuota
	eligibility.RewardMinQuota = selectedPolicy.RewardMinQuota
	eligibility.RewardMaxQuota = selectedPolicy.RewardMaxQuota
	applyNextTierEligibility(&eligibility, nextTier)
	return policies, eligibility
}

func applyNextTierEligibility(eligibility *CheckinEligibility, nextTier *CheckinTierPolicy) {
	if nextTier == nil {
		return
	}
	eligibility.NextTier = nextTier.Tier
	eligibility.NextTierName = nextTier.TierName
	eligibility.NextTierMinBalanceQuota = nextTier.MinBalanceQuota
	eligibility.NextTierMinConsumeQuota = nextTier.MinConsumeQuota
}

func selectEligibleCheckinPolicy(eligiblePolicies []CheckinTierPolicy, rewardRule string) CheckinTierPolicy {
	if strings.ToLower(strings.TrimSpace(rewardRule)) == CheckinRewardRuleLowestEligible {
		return eligiblePolicies[0]
	}
	return eligiblePolicies[len(eligiblePolicies)-1]
}

func buildNoEligibleCheckinLockReason(currentQuota int, nextTier *CheckinTierPolicy, maxReachableQuota int, useConsumeQuota bool) string {
	if nextTier != nil {
		lockFormat := "今日消费不足：当前今日消费 %s，达到 %s 后解锁%s"
		if !useConsumeQuota {
			lockFormat = "余额不足：当前余额 %s，达到 %s 后解锁%s"
		}
		return fmt.Sprintf(lockFormat, logger.LogQuota(currentQuota),
			logger.LogQuota(tierMinQuota(*nextTier, useConsumeQuota)), nextTier.TierName)
	}
	if maxReachableQuota > 0 && currentQuota > maxReachableQuota {
		lockFormat := "当前今日消费 %s 已超过签到消费上限 %s"
		if !useConsumeQuota {
			lockFormat = "当前余额 %s 已超过签到余额上限 %s，请先消费后再签到"
		}
		return fmt.Sprintf(lockFormat, logger.LogQuota(currentQuota), logger.LogQuota(maxReachableQuota))
	}
	return "当前未配置可用签到等级"
}

func findCheckinTierPolicy(setting CheckinSetting, tier string) (CheckinTierPolicy, bool) {
	policies := buildCheckinTierPolicies(setting)
	for i := range policies {
		if policies[i].Tier == tier {
			return policies[i], true
		}
	}
	return CheckinTierPolicy{}, false
}

func buildUserCheckinBalanceEligibility(currentQuota int, setting CheckinSetting) ([]CheckinTierPolicy, CheckinEligibility) {
	policies := buildCheckinTierPolicies(setting)
	tiers, eligibility := buildCheckinEligibilityByQuota(currentQuota, policies, setting, false)
	eligibility.TodayConsumedQuota = 0
	eligibility.CurrentEligibilityQuota = currentQuota
	return tiers, eligibility
}

func getDayTimeRange(now time.Time) (start, end int64) {
	startTime := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	return startTime.Unix(), startTime.AddDate(0, 0, 1).Unix()
}

func getWeekDateRange(now time.Time) (startDate, endDate string) {
	base := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	weekday := int(base.Weekday())
	if weekday == 0 {
		weekday = 7
	}
	weekStart := base.AddDate(0, 0, -(weekday - 1))
	weekEnd := weekStart.AddDate(0, 0, 6)
	return weekStart.Format("2006-01-02"), weekEnd.Format("2006-01-02")
}

func getUserTodayConsumedQuota(db *gorm.DB, now time.Time, userId int) (int, error) {
	if !common.LogConsumeEnabled {
		return 0, errors.New("today's consumption threshold requires consumption log recording to be enabled")
	}
	start, end := getDayTimeRange(now)
	return sumUserNetConsumedQuota(db, userId, start, end)
}

func BuildUserCheckinEligibility(currentQuota int) ([]CheckinTierPolicy, CheckinEligibility) {
	setting := GetNormalizedCheckinSetting()
	return buildUserCheckinEligibility(currentQuota, setting)
}

func BuildUserCheckinEligibilityWithCap(userId int, currentQuota int) ([]CheckinTierPolicy, CheckinEligibility, error) {
	if model.DB == nil {
		return nil, CheckinEligibility{}, errors.New("database is not initialized")
	}
	setting := GetNormalizedCheckinSetting()
	now := checkinNow()
	todayConsumedQuota, err := getUserTodayConsumedQuota(model.DB, now, userId)
	if err != nil {
		return nil, CheckinEligibility{}, err
	}
	tiers, eligibility := buildUserCheckinEligibility(todayConsumedQuota, setting)
	eligibility.CurrentQuota = currentQuota
	eligibility.TodayConsumedQuota = todayConsumedQuota
	eligibility.CurrentEligibilityQuota = todayConsumedQuota
	if _, _, err := applyWeeklyRewardCapConstraint(model.DB, userId, now, setting, &eligibility); err != nil {
		return tiers, eligibility, err
	}
	if _, _, _, err := applyDailyRewardBudgetConstraint(model.DB, now, setting, &eligibility); err != nil {
		return tiers, eligibility, err
	}
	return tiers, eligibility, nil
}

func GetUserCheckinCooldown(userId int, minIntervalHours int) (remainingSeconds int, nextCheckinAt int64, err error) {
	if minIntervalHours <= 0 {
		return 0, 0, nil
	}
	if model.DB == nil {
		return 0, 0, errors.New("database is not initialized")
	}
	var lastCheckin model.Checkin
	if dbErr := model.DB.Where("user_id = ?", userId).Order("created_at DESC").First(&lastCheckin).Error; dbErr != nil {
		if errors.Is(dbErr, gorm.ErrRecordNotFound) {
			return 0, 0, nil
		}
		return 0, 0, dbErr
	}
	nextCheckinAt = lastCheckin.CreatedAt + int64(minIntervalHours*3600)
	remainingSeconds = int(nextCheckinAt - checkinNow().Unix())
	if remainingSeconds < 0 {
		remainingSeconds = 0
	}
	return remainingSeconds, nextCheckinAt, nil
}

func validateCheckinFrequency(db *gorm.DB, userId int, now time.Time, minIntervalHours int) error {
	today := now.Format("2006-01-02")
	hasChecked, err := hasCheckedInDate(db, userId, today)
	if err != nil {
		return err
	}
	if hasChecked {
		return common.NewMessage("Already checked in today")
	}
	if minIntervalHours <= 0 {
		return nil
	}
	var lastCheckin model.Checkin
	err = db.Where("user_id = ?", userId).Order("created_at DESC").First(&lastCheckin).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	nextAllowed := time.Unix(lastCheckin.CreatedAt, 0).Add(time.Duration(minIntervalHours) * time.Hour)
	if now.Before(nextAllowed) {
		remainSeconds := max(int(nextAllowed.Sub(now).Seconds()), 1)
		return fmt.Errorf("check-in cooldown active, please try again in %d seconds", remainSeconds)
	}
	return nil
}

func getUserQuotaForCheckin(db *gorm.DB, userId int, forUpdate bool) (int, error) {
	var user model.User
	query := db.Select("id", "quota").Where("id = ?", userId)
	if forUpdate {
		query = lockForUpdateTx(query)
	}
	if err := query.First(&user).Error; err != nil {
		return 0, err
	}
	return user.Quota, nil
}

func getUserAwardedQuotaByDateRange(db *gorm.DB, userId int, startDate, endDate string) (int, error) {
	var totalQuota int64
	err := db.Model(&model.Checkin{}).
		Where("user_id = ? AND checkin_date >= ? AND checkin_date <= ?", userId, startDate, endDate).
		Select("COALESCE(SUM(quota_awarded), 0)").
		Scan(&totalQuota).Error
	if err != nil {
		return 0, err
	}
	return int(totalQuota), nil
}

func getSiteCheckinAwardedQuotaByTimeRange(db *gorm.DB, startTimestamp, endTimestamp int64) (int, error) {
	var totalQuota int64
	err := db.Model(&model.Checkin{}).
		Where("created_at >= ? AND created_at < ?", startTimestamp, endTimestamp).
		Select("COALESCE(SUM(quota_awarded), 0)").
		Scan(&totalQuota).Error
	if err != nil {
		return 0, err
	}
	return int(totalQuota), nil
}

func calculateDailyRewardBudgetQuota(db *gorm.DB, now time.Time, ratio float64) (int, error) {
	if ratio <= 0 {
		return 0, nil
	}
	start, end := getDayTimeRange(now)
	siteConsumedQuota, err := sumSiteNetConsumedQuota(db, start, end)
	if err != nil {
		return 0, err
	}
	value := math.Floor(float64(siteConsumedQuota) * ratio)
	budget, clamp := common.QuotaFromFloatChecked(value)
	if clamp != nil {
		common.SysError(common.LogText("checkin: daily reward budget quota clamped: %s", clamp.Error()))
	}
	if budget < 0 {
		budget = 0
	}
	return budget, nil
}

func applyDailyRewardBudgetConstraint(
	db *gorm.DB,
	now time.Time,
	setting CheckinSetting,
	eligibility *CheckinEligibility,
) (int, int, int, error) {
	if eligibility == nil {
		return 0, 0, 0, nil
	}
	eligibility.DailyRewardBudgetRatio = setting.DailyRewardBudgetRatio
	if setting.DailyRewardBudgetRatio <= 0 {
		eligibility.DailyRewardBudgetQuota = 0
		eligibility.DailyRewardAwardedQuota = 0
		eligibility.DailyRewardRemainingQuota = 0
		return 0, 0, 0, nil
	}
	start, end := getDayTimeRange(now)
	dailyBudget, err := calculateDailyRewardBudgetQuota(db, now, setting.DailyRewardBudgetRatio)
	if err != nil {
		return 0, 0, 0, err
	}
	dailyAwarded, err := getSiteCheckinAwardedQuotaByTimeRange(db, start, end)
	if err != nil {
		return 0, 0, 0, err
	}
	remaining := max(dailyBudget-dailyAwarded, 0)
	eligibility.DailyRewardBudgetQuota = dailyBudget
	eligibility.DailyRewardAwardedQuota = dailyAwarded
	eligibility.DailyRewardRemainingQuota = remaining
	if !eligibility.CanCheckin {
		return dailyBudget, dailyAwarded, remaining, nil
	}
	if dailyBudget <= 0 {
		eligibility.CanCheckin = false
		eligibility.LockReason = "今日全站签到奖励预算暂无可用额度"
		return dailyBudget, dailyAwarded, remaining, nil
	}
	if remaining <= 0 {
		eligibility.CanCheckin = false
		eligibility.LockReason = fmt.Sprintf("今日全站签到奖励预算已达上限（%s）", logger.LogQuota(dailyBudget))
		return dailyBudget, dailyAwarded, remaining, nil
	}
	if remaining < eligibility.RewardMinQuota {
		eligibility.CanCheckin = false
		eligibility.LockReason = fmt.Sprintf("今日全站签到奖励预算仅剩 %s，低于当前等级最低奖励 %s",
			logger.LogQuota(remaining), logger.LogQuota(eligibility.RewardMinQuota))
		return dailyBudget, dailyAwarded, remaining, nil
	}
	if remaining < eligibility.RewardMaxQuota {
		eligibility.RewardMaxQuota = remaining
	}
	return dailyBudget, dailyAwarded, remaining, nil
}

func applyWeeklyRewardCapConstraint(
	db *gorm.DB,
	userId int,
	now time.Time,
	setting CheckinSetting,
	eligibility *CheckinEligibility,
) (int, int, error) {
	if eligibility == nil {
		return 0, 0, nil
	}
	eligibility.WeeklyRewardCapQuota = setting.WeeklyRewardCapQuota
	if setting.WeeklyRewardCapQuota <= 0 {
		eligibility.WeeklyRewardAwardedQuota = 0
		eligibility.WeeklyRewardRemainingQuota = 0
		return 0, 0, nil
	}
	startDate, endDate := getWeekDateRange(now)
	weeklyAwarded, err := getUserAwardedQuotaByDateRange(db, userId, startDate, endDate)
	if err != nil {
		return 0, 0, err
	}
	remaining := max(setting.WeeklyRewardCapQuota-weeklyAwarded, 0)
	eligibility.WeeklyRewardAwardedQuota = weeklyAwarded
	eligibility.WeeklyRewardRemainingQuota = remaining
	if !eligibility.CanCheckin {
		return weeklyAwarded, remaining, nil
	}
	if remaining <= 0 {
		eligibility.CanCheckin = false
		eligibility.LockReason = fmt.Sprintf("本周签到奖励已达上限（%s）", logger.LogQuota(setting.WeeklyRewardCapQuota))
		return weeklyAwarded, remaining, nil
	}
	if remaining < eligibility.RewardMinQuota {
		eligibility.CanCheckin = false
		eligibility.LockReason = fmt.Sprintf("本周可领取奖励仅剩 %s，低于当前等级最低奖励 %s",
			logger.LogQuota(remaining), logger.LogQuota(eligibility.RewardMinQuota))
		return weeklyAwarded, remaining, nil
	}
	if remaining < eligibility.RewardMaxQuota {
		eligibility.RewardMaxQuota = remaining
	}
	return weeklyAwarded, remaining, nil
}

func generateRandomQuotaAward(minQuota, maxQuota int) (int, error) {
	minQuota = max(minQuota, 0)
	maxQuota = max(maxQuota, 0)
	if maxQuota < minQuota {
		maxQuota = minQuota
	}
	if maxQuota == minQuota {
		return minQuota, nil
	}
	rangeSize := int64(maxQuota) - int64(minQuota) + 1
	if rangeSize <= 0 {
		return 0, errors.New("invalid reward range")
	}
	n, err := crand.Int(crand.Reader, big.NewInt(rangeSize))
	if err != nil {
		return 0, err
	}
	return minQuota + int(n.Int64()), nil
}

func generateRandomQuotaAwardByBands(minQuota, maxQuota int, bands []CheckinRewardBand) (int, error) {
	minQuota = max(minQuota, 0)
	maxQuota = max(maxQuota, 0)
	if maxQuota < minQuota {
		maxQuota = minQuota
	}
	if len(bands) == 0 {
		return generateRandomQuotaAward(minQuota, maxQuota)
	}
	type weightedBand struct{ minQuota, maxQuota, weight int }
	validBands := make([]weightedBand, 0, len(bands))
	totalWeight := 0
	for i := range bands {
		if bands[i].Weight <= 0 {
			continue
		}
		bandMin := max(bands[i].MinQuota, minQuota)
		bandMax := min(bands[i].MaxQuota, maxQuota)
		if bandMax < bandMin {
			continue
		}
		validBands = append(validBands, weightedBand{minQuota: bandMin, maxQuota: bandMax, weight: bands[i].Weight})
		totalWeight += bands[i].Weight
	}
	if len(validBands) == 0 || totalWeight <= 0 {
		return generateRandomQuotaAward(minQuota, maxQuota)
	}
	randomWeight, err := crand.Int(crand.Reader, big.NewInt(int64(totalWeight)))
	if err != nil {
		return 0, err
	}
	selectedWeight := int(randomWeight.Int64())
	selectedBand := validBands[len(validBands)-1]
	runningWeight := 0
	for i := range validBands {
		runningWeight += validBands[i].weight
		if selectedWeight < runningWeight {
			selectedBand = validBands[i]
			break
		}
	}
	return generateRandomQuotaAward(selectedBand.minQuota, selectedBand.maxQuota)
}

func probabilityToBps(probability float64) int {
	if probability <= 0 {
		return 0
	}
	if probability >= 1 {
		return 10000
	}
	return int(math.Round(probability * 10000))
}

func rollSoftPityHit(probability float64) (bool, error) {
	bps := probabilityToBps(probability)
	if bps <= 0 {
		return false, nil
	}
	if bps >= 10000 {
		return true, nil
	}
	n, err := crand.Int(crand.Reader, big.NewInt(10000))
	if err != nil {
		return false, err
	}
	return int(n.Int64()) < bps, nil
}

func generateNormalCheckinQuotaAward(minQuota, maxQuota int, bands []CheckinRewardBand, reserveTopReward bool) (int, error) {
	normalMaxQuota := maxQuota
	if reserveTopReward && normalMaxQuota > minQuota {
		normalMaxQuota--
	}
	return generateRandomQuotaAwardByBands(minQuota, normalMaxQuota, bands)
}

func randomRatioBetween(minRatio, maxRatio float64) (float64, error) {
	if maxRatio < minRatio {
		maxRatio = minRatio
	}
	if maxRatio <= minRatio {
		return minRatio, nil
	}
	n, err := crand.Int(crand.Reader, big.NewInt(1000000))
	if err != nil {
		return 0, err
	}
	step := float64(n.Int64()) / 999999
	return minRatio + (maxRatio-minRatio)*step, nil
}

func calculateConsumeRateReward(todayConsumedQuota int, policy CheckinTierPolicy, softPityHit bool) (int, error) {
	if todayConsumedQuota <= 0 {
		return 0, nil
	}
	ratio := policy.RewardMaxRatio
	if !softPityHit {
		var err error
		ratio, err = randomRatioBetween(policy.RewardMinRatio, policy.RewardMaxRatio)
		if err != nil {
			return 0, err
		}
	}
	reward, clamp := common.QuotaRoundChecked(float64(todayConsumedQuota) * ratio)
	if clamp != nil {
		common.SysError(common.LogText("checkin: consume rate reward quota clamped: %s", clamp.Error()))
	}
	if policy.RewardCapQuota > 0 && reward > policy.RewardCapQuota {
		reward = policy.RewardCapQuota
	}
	if policy.RewardMaxQuota > 0 && reward > policy.RewardMaxQuota {
		reward = policy.RewardMaxQuota
	}
	if policy.RewardMinQuota > 0 && reward < policy.RewardMinQuota {
		reward = policy.RewardMinQuota
	}
	return max(reward, 0), nil
}

func applyRewardUpperBoundToPolicy(policy CheckinTierPolicy, upperBound int) CheckinTierPolicy {
	if upperBound <= 0 {
		return policy
	}
	if policy.RewardMaxQuota <= 0 || policy.RewardMaxQuota > upperBound {
		policy.RewardMaxQuota = upperBound
	}
	if policy.RewardCapQuota <= 0 || policy.RewardCapQuota > upperBound {
		policy.RewardCapQuota = upperBound
	}
	return policy
}

func isDuplicateCheckinError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "idx_user_checkin_date") ||
		strings.Contains(lower, "checkins_user_id_checkin_date") ||
		strings.Contains(lower, "duplicate") ||
		strings.Contains(lower, "unique")
}

func mapCheckinCreateError(err error) error {
	if err == nil {
		return nil
	}
	if isDuplicateCheckinError(err) {
		return common.NewMessage("Already checked in today")
	}
	return common.NewMessage("Check-in failed, please try again later")
}
