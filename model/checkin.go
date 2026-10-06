package model

import (
	crand "crypto/rand"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
)

var checkinUserMutexPool = newUserMutexPool()
var checkinDailyBudgetMutex sync.Mutex

// Checkin 签到记录
type Checkin struct {
	Id                      int    `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId                  int    `json:"user_id" gorm:"not null;uniqueIndex:idx_user_checkin_date"`
	CheckinDate             string `json:"checkin_date" gorm:"type:varchar(10);not null;uniqueIndex:idx_user_checkin_date"` // 格式: YYYY-MM-DD
	QuotaAwarded            int    `json:"quota_awarded" gorm:"not null"`
	CheckinTier             string `json:"checkin_tier" gorm:"type:varchar(32);not null;default:basic"`
	TodayConsumedQuota      int    `json:"today_consumed_quota" gorm:"not null;default:0"`
	IsMakeup                bool   `json:"is_makeup" gorm:"not null;default:false"`
	SoftPityHit             bool   `json:"soft_pity_hit" gorm:"not null;default:false"`
	SoftPityMissCountBefore int    `json:"soft_pity_miss_count_before" gorm:"not null;default:0"`
	SoftPityProbabilityBps  int    `json:"soft_pity_probability_bps" gorm:"not null;default:0"`
	CreatedAt               int64  `json:"created_at" gorm:"bigint"`
	// RecoveryState 是 SQLite 非事务签到路径的 durable recovery 状态：
	//   - ""（默认）：正常完成的签到，recovery 扫描一律不处理；
	//   - CheckinRecoveryPending：签到主记录已创建、外部副作用（额度授信/
	//     状态保存）可能已发生或进行中，recovery 必须依据 credit/compensation
	//     receipt 判定实际已授信状态，绝不假设标记一定写成功。
	// 该状态随主记录创建原子写入（在任何外部副作用之前），成功收口时条件更新
	// 回 ""。因此任何后续失败（含 compensation_pending / cleanup_pending
	// 标记自身写入失败）都不会让残留记录脱离 recovery 扫描。
	RecoveryState string `json:"-" gorm:"type:varchar(16);not null;default:''"`
	// MilestoneID 本次签到创建的里程碑奖励记录 ID（未创建为 0）。recovery 按
	// ID 精确删除，绝不按 user+period_end_date 或 user+created_at 批量删除。
	MilestoneID int `json:"-" gorm:"not null;default:0"`
	// MakeupLedgerIDs 本次签到创建的补签卡 ledger ID 列表（common.Marshal 的
	// JSON 数组，空字符串表示未创建或未持久化）。recovery 按 ID 精确删除。
	MakeupLedgerIDs string `json:"-" gorm:"type:varchar(255);not null;default:''"`
	// CompensationPending 标记 SQLite 非事务路径下授信额度补偿失败的签到行：
	// 保留原始记录（唯一约束阻止当日重签）并待下次签到入口重试补偿（fail-closed）。
	// CompensationPending 同时承载"补偿成功但清理未完成"的恢复语义：reconcile
	// 对已 applied 的补偿 receipt 幂等 no-op，只重试剩余清理步骤。
	// 该标记只承担可观测性与旧数据兼容（recovery 扫描以 RecoveryState 为主入口）。
	CompensationPending bool `json:"compensation_pending" gorm:"not null;default:false"`
	// CompensationAmount 持久化原始补偿总额：授信（额度增加）前写入，后续
	// recovery 一律使用持久化金额，绝不在 child record 部分删除后重新动态计算。
	CompensationAmount int `json:"-" gorm:"not null;default:0"`
	// CleanupPending 标记"无授信但清理失败"的签到行（额度增加失败等未授信
	// 路径的失败回滚残留）：reconcile 只清理、绝不补偿，防止误扣额度。
	// 该标记只承担可观测性与旧数据兼容（recovery 扫描以 RecoveryState 为主入口）。
	CleanupPending bool `json:"-" gorm:"not null;default:false"`
}

// CheckinRecoveryPending 是 Checkin.RecoveryState 的恢复中取值。
const CheckinRecoveryPending = "pending"

// CheckinRecord 用于API返回的签到记录（不包含敏感字段）
type CheckinRecord struct {
	CheckinDate             string `json:"checkin_date"`
	QuotaAwarded            int    `json:"quota_awarded"`
	CheckinTier             string `json:"checkin_tier"`
	TodayConsumedQuota      int    `json:"today_consumed_quota"`
	IsMakeup                bool   `json:"is_makeup"`
	SoftPityHit             bool   `json:"soft_pity_hit"`
	SoftPityMissCountBefore int    `json:"soft_pity_miss_count_before"`
	SoftPityProbabilityBps  int    `json:"soft_pity_probability_bps"`
}

type CheckinOutcome struct {
	Checkin                 *Checkin                       `json:"checkin"`
	MilestoneReward         *CheckinMilestoneRewardSummary `json:"milestone_reward,omitempty"`
	CurrentStreakDays       int                            `json:"current_streak_days"`
	WheelUnlocked           bool                           `json:"wheel_unlocked"`
	WheelUnlockedJustNow    bool                           `json:"wheel_unlocked_just_now"`
	SoftPityMissCount       int                            `json:"soft_pity_miss_count"`
	SoftPityNextProbability float64                        `json:"soft_pity_next_probability"`
}

// CheckinTierPolicy 签到等级策略（用于前端展示）
type CheckinTierPolicy struct {
	Tier            string                                `json:"tier"`
	TierName        string                                `json:"tier_name"`
	Enabled         bool                                  `json:"enabled"`
	MinBalanceQuota int                                   `json:"min_balance_quota"`
	MaxBalanceQuota int                                   `json:"max_balance_quota"`
	MinConsumeQuota int                                   `json:"min_consume_quota"`
	MaxConsumeQuota int                                   `json:"max_consume_quota"`
	RewardMode      string                                `json:"reward_mode"`
	RewardMinQuota  int                                   `json:"reward_min_quota"`
	RewardMaxQuota  int                                   `json:"reward_max_quota"`
	RewardBands     []operation_setting.CheckinRewardBand `json:"reward_bands"`
	RewardMinRatio  float64                               `json:"reward_min_ratio"`
	RewardMaxRatio  float64                               `json:"reward_max_ratio"`
	RewardCapQuota  int                                   `json:"reward_cap_quota"`
	Eligible        bool                                  `json:"eligible"`
}

// CheckinEligibility 当前用户签到资格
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

func (Checkin) TableName() string {
	return "checkins"
}

// GetUserCheckinRecords 获取用户在指定日期范围内的签到记录
func GetUserCheckinRecords(userId int, startDate, endDate string) ([]Checkin, error) {
	var records []Checkin
	err := DB.Where("user_id = ? AND checkin_date >= ? AND checkin_date <= ?",
		userId, startDate, endDate).
		Order("checkin_date DESC").
		Find(&records).Error
	return records, err
}

// HasCheckedInToday 检查用户今天是否已签到
func HasCheckedInToday(userId int) (bool, error) {
	today := time.Now().Format("2006-01-02")
	return hasCheckedInDate(DB, userId, today)
}

func hasCheckedInDate(db *gorm.DB, userId int, date string) (bool, error) {
	var count int64
	err := db.Model(&Checkin{}).
		Where("user_id = ? AND checkin_date = ?", userId, date).
		Count(&count).Error
	return count > 0, err
}

func getTierDisplayName(tier string) string {
	switch tier {
	case operation_setting.CheckinTierAdvanced:
		return "高级签到"
	case operation_setting.CheckinTierMedium:
		return "中级签到"
	case operation_setting.CheckinTierBasic:
		return "基础签到"
	default:
		return "未解锁"
	}
}

func buildCheckinTierPolicies(setting operation_setting.CheckinSetting) []CheckinTierPolicy {
	if len(setting.Tiers) > 0 {
		policies := make([]CheckinTierPolicy, 0, len(setting.Tiers))
		for i := range setting.Tiers {
			tier := setting.Tiers[i]
			policies = append(policies, CheckinTierPolicy{
				Tier:            tier.Tier,
				TierName:        tier.TierName,
				Enabled:         tier.Enabled,
				MinBalanceQuota: tier.MinBalanceQuota,
				MaxBalanceQuota: tier.MaxBalanceQuota,
				MinConsumeQuota: tier.MinConsumeQuota,
				MaxConsumeQuota: tier.MaxConsumeQuota,
				RewardMode:      tier.RewardMode,
				RewardMinQuota:  tier.RewardMinQuota,
				RewardMaxQuota:  tier.RewardMaxQuota,
				RewardBands:     tier.RewardBands,
				RewardMinRatio:  tier.RewardMinRatio,
				RewardMaxRatio:  tier.RewardMaxRatio,
				RewardCapQuota:  tier.RewardCapQuota,
			})
		}
		return policies
	}
	policies := []CheckinTierPolicy{
		{
			Tier:            operation_setting.CheckinTierBasic,
			TierName:        getTierDisplayName(operation_setting.CheckinTierBasic),
			Enabled:         true,
			MinBalanceQuota: setting.EntryMinBalanceQuota,
			MaxBalanceQuota: setting.EntryMaxBalanceQuota,
			MinConsumeQuota: setting.EntryMinConsumeQuota,
			MaxConsumeQuota: setting.EntryMaxConsumeQuota,
			RewardMode:      operation_setting.CheckinRewardModeFixedQuota,
			RewardMinQuota:  setting.EntryMinQuota,
			RewardMaxQuota:  setting.EntryMaxQuota,
			RewardBands:     operation_setting.GetRewardBandsByTier(setting, operation_setting.CheckinTierBasic),
		},
		{
			Tier:            operation_setting.CheckinTierMedium,
			TierName:        getTierDisplayName(operation_setting.CheckinTierMedium),
			Enabled:         true,
			MinBalanceQuota: setting.BasicMinBalanceQuota,
			MaxBalanceQuota: setting.BasicMaxBalanceQuota,
			MinConsumeQuota: setting.BasicMinConsumeQuota,
			MaxConsumeQuota: setting.BasicMaxConsumeQuota,
			RewardMode:      operation_setting.CheckinRewardModeFixedQuota,
			RewardMinQuota:  setting.MinQuota,
			RewardMaxQuota:  setting.MaxQuota,
			RewardBands:     operation_setting.GetRewardBandsByTier(setting, operation_setting.CheckinTierMedium),
		},
	}

	if setting.AdvancedEnabled {
		policies = append(policies, CheckinTierPolicy{
			Tier:            operation_setting.CheckinTierAdvanced,
			TierName:        getTierDisplayName(operation_setting.CheckinTierAdvanced),
			Enabled:         true,
			MinBalanceQuota: setting.AdvancedMinBalanceQuota,
			MaxBalanceQuota: setting.AdvancedMaxBalanceQuota,
			MinConsumeQuota: setting.AdvancedMinConsumeQuota,
			MaxConsumeQuota: setting.AdvancedMaxConsumeQuota,
			RewardMode:      operation_setting.CheckinRewardModeFixedQuota,
			RewardMinQuota:  setting.AdvancedMinQuota,
			RewardMaxQuota:  setting.AdvancedMaxQuota,
			RewardBands:     operation_setting.GetRewardBandsByTier(setting, operation_setting.CheckinTierAdvanced),
		})
	}

	return policies
}

func buildUserCheckinEligibility(currentQuota int, setting operation_setting.CheckinSetting) ([]CheckinTierPolicy, CheckinEligibility) {
	policies := buildCheckinTierPolicies(setting)
	return buildCheckinEligibilityByQuota(currentQuota, policies, setting, true)
}

func buildCheckinEligibilityByQuota(
	currentQuota int,
	policies []CheckinTierPolicy,
	setting operation_setting.CheckinSetting,
	useConsumeQuota bool,
) ([]CheckinTierPolicy, CheckinEligibility) {
	eligibility := CheckinEligibility{
		CurrentQuota:            currentQuota,
		TodayConsumedQuota:      currentQuota,
		CurrentEligibilityQuota: currentQuota,
		CurrentTier:             "none",
	}

	eligiblePolicies := make([]CheckinTierPolicy, 0, len(policies))
	var nextTier *CheckinTierPolicy
	maxReachableQuota := 0

	for i := range policies {
		if !policies[i].Enabled {
			continue
		}
		minQuota := policies[i].MinBalanceQuota
		maxQuota := policies[i].MaxBalanceQuota
		if useConsumeQuota {
			minQuota = policies[i].MinConsumeQuota
			maxQuota = policies[i].MaxConsumeQuota
		}
		inMinRange := currentQuota >= minQuota
		inMaxRange := maxQuota <= 0 || currentQuota <= maxQuota
		if inMinRange && inMaxRange {
			policies[i].Eligible = true
			eligiblePolicies = append(eligiblePolicies, policies[i])
		}
		nextMinQuota := policies[i].MinBalanceQuota
		if useConsumeQuota {
			nextMinQuota = policies[i].MinConsumeQuota
		}
		if currentQuota < nextMinQuota &&
			(nextTier == nil || nextMinQuota < tierMinQuota(*nextTier, useConsumeQuota)) {
			p := policies[i]
			nextTier = &p
		}
		if maxQuota > maxReachableQuota {
			maxReachableQuota = maxQuota
		}
	}

	if len(eligiblePolicies) == 0 {
		eligibility.CanCheckin = false
		if nextTier != nil {
			eligibility.NextTier = nextTier.Tier
			eligibility.NextTierName = nextTier.TierName
			eligibility.NextTierMinBalanceQuota = nextTier.MinBalanceQuota
			eligibility.NextTierMinConsumeQuota = nextTier.MinConsumeQuota
			lockFormat := "今日消费不足：当前今日消费 %s，达到 %s 后解锁%s"
			if !useConsumeQuota {
				lockFormat = "余额不足：当前余额 %s，达到 %s 后解锁%s"
			}
			eligibility.LockReason = fmt.Sprintf(
				lockFormat,
				logger.LogQuota(currentQuota),
				logger.LogQuota(tierMinQuota(*nextTier, useConsumeQuota)),
				nextTier.TierName,
			)
		} else if maxReachableQuota > 0 && currentQuota > maxReachableQuota {
			lockFormat := "当前今日消费 %s 已超过签到消费上限 %s"
			if !useConsumeQuota {
				lockFormat = "当前余额 %s 已超过签到余额上限 %s，请先消费后再签到"
			}
			eligibility.LockReason = fmt.Sprintf(
				lockFormat,
				logger.LogQuota(currentQuota),
				logger.LogQuota(maxReachableQuota),
			)
		} else {
			eligibility.LockReason = "当前未配置可用签到等级"
		}
		return policies, eligibility
	}

	var selectedPolicy CheckinTierPolicy
	switch strings.ToLower(strings.TrimSpace(setting.RewardRule)) {
	case operation_setting.CheckinRewardRuleLowestEligible:
		selectedPolicy = eligiblePolicies[0]
	default:
		selectedPolicy = eligiblePolicies[len(eligiblePolicies)-1]
	}

	eligibility.CanCheckin = true
	eligibility.CurrentTier = selectedPolicy.Tier
	eligibility.CurrentTierName = selectedPolicy.TierName
	eligibility.CurrentTierMaxBalanceQuota = selectedPolicy.MaxBalanceQuota
	eligibility.CurrentTierMaxConsumeQuota = selectedPolicy.MaxConsumeQuota
	eligibility.RewardMinQuota = selectedPolicy.RewardMinQuota
	eligibility.RewardMaxQuota = selectedPolicy.RewardMaxQuota

	if nextTier != nil {
		eligibility.NextTier = nextTier.Tier
		eligibility.NextTierName = nextTier.TierName
		eligibility.NextTierMinBalanceQuota = nextTier.MinBalanceQuota
		eligibility.NextTierMinConsumeQuota = nextTier.MinConsumeQuota
	}

	return policies, eligibility
}

func findCheckinTierPolicy(setting operation_setting.CheckinSetting, tier string) (CheckinTierPolicy, bool) {
	policies := buildCheckinTierPolicies(setting)
	for i := range policies {
		if policies[i].Tier == tier {
			return policies[i], true
		}
	}
	return CheckinTierPolicy{}, false
}

func tierMinQuota(policy CheckinTierPolicy, useConsumeQuota bool) int {
	if useConsumeQuota {
		return policy.MinConsumeQuota
	}
	return policy.MinBalanceQuota
}

func buildUserCheckinBalanceEligibility(currentQuota int, setting operation_setting.CheckinSetting) ([]CheckinTierPolicy, CheckinEligibility) {
	policies := buildCheckinTierPolicies(setting)
	tiers, eligibility := buildCheckinEligibilityByQuota(currentQuota, policies, setting, false)
	eligibility.TodayConsumedQuota = 0
	eligibility.CurrentEligibilityQuota = currentQuota
	return tiers, eligibility
}

func getDayTimeRange(now time.Time) (start int64, end int64) {
	startTime := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	return startTime.Unix(), startTime.AddDate(0, 0, 1).Unix()
}

func getUserTodayConsumedQuota(now time.Time, userId int) (int, error) {
	if !common.LogConsumeEnabled {
		return 0, errors.New("今日消费门槛需要启用额度消费日志记录")
	}
	start, end := getDayTimeRange(now)
	return SumUserNetConsumedQuota(userId, start, end)
}

// BuildUserCheckinEligibility 构建用户签到资格与等级（用于状态展示）
func BuildUserCheckinEligibility(currentQuota int) ([]CheckinTierPolicy, CheckinEligibility) {
	setting := operation_setting.GetNormalizedCheckinSetting()
	return buildUserCheckinEligibility(currentQuota, setting)
}

// BuildUserCheckinEligibilityWithCap 构建签到资格（含周奖励封顶约束）
func BuildUserCheckinEligibilityWithCap(userId int, currentQuota int) ([]CheckinTierPolicy, CheckinEligibility, error) {
	setting := operation_setting.GetNormalizedCheckinSetting()
	todayConsumedQuota, err := getUserTodayConsumedQuota(time.Now(), userId)
	if err != nil {
		return nil, CheckinEligibility{}, err
	}
	tiers, eligibility := buildUserCheckinEligibility(todayConsumedQuota, setting)
	eligibility.CurrentQuota = currentQuota
	eligibility.TodayConsumedQuota = todayConsumedQuota
	eligibility.CurrentEligibilityQuota = todayConsumedQuota
	if _, _, err := applyWeeklyRewardCapConstraint(DB, userId, time.Now(), setting, &eligibility); err != nil {
		return tiers, eligibility, err
	}
	if _, _, _, err := applyDailyRewardBudgetConstraint(DB, time.Now(), setting, &eligibility); err != nil {
		return tiers, eligibility, err
	}
	return tiers, eligibility, nil
}

// GetUserCheckinCooldown 获取用户签到冷却状态
func GetUserCheckinCooldown(userId int, minIntervalHours int) (remainingSeconds int, nextCheckinAt int64, err error) {
	if minIntervalHours <= 0 {
		return 0, 0, nil
	}

	var lastCheckin Checkin
	if dbErr := DB.Where("user_id = ?", userId).Order("created_at DESC").First(&lastCheckin).Error; dbErr != nil {
		if errors.Is(dbErr, gorm.ErrRecordNotFound) {
			return 0, 0, nil
		}
		return 0, 0, dbErr
	}

	nextCheckinAt = lastCheckin.CreatedAt + int64(minIntervalHours*3600)
	remainingSeconds = int(nextCheckinAt - time.Now().Unix())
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
		return errors.New("今日已签到")
	}

	if minIntervalHours <= 0 {
		return nil
	}

	var lastCheckin Checkin
	err = db.Where("user_id = ?", userId).Order("created_at DESC").First(&lastCheckin).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}

	nextAllowed := time.Unix(lastCheckin.CreatedAt, 0).Add(time.Duration(minIntervalHours) * time.Hour)
	if now.Before(nextAllowed) {
		remainSeconds := int(nextAllowed.Sub(now).Seconds())
		if remainSeconds <= 0 {
			remainSeconds = 1
		}
		return fmt.Errorf("签到冷却中，请 %s 后再试", common.Seconds2Time(remainSeconds))
	}

	return nil
}

func getUserQuotaForCheckin(db *gorm.DB, userId int, forUpdate bool) (int, error) {
	var user User
	query := db.Select("id", "quota").Where("id = ?", userId)
	if forUpdate {
		query = lockForUpdate(query)
	}
	if err := query.First(&user).Error; err != nil {
		return 0, err
	}
	return user.Quota, nil
}

func getWeekDateRange(now time.Time) (startDate string, endDate string) {
	base := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	weekday := int(base.Weekday()) // Sunday = 0
	if weekday == 0 {
		weekday = 7
	}
	weekStart := base.AddDate(0, 0, -(weekday - 1))
	weekEnd := weekStart.AddDate(0, 0, 6)
	return weekStart.Format("2006-01-02"), weekEnd.Format("2006-01-02")
}

func getUserAwardedQuotaByDateRange(db *gorm.DB, userId int, startDate string, endDate string) (int, error) {
	var totalQuota int64
	err := db.Model(&Checkin{}).
		Where("user_id = ? AND checkin_date >= ? AND checkin_date <= ?", userId, startDate, endDate).
		Select("COALESCE(SUM(quota_awarded), 0)").
		Scan(&totalQuota).Error
	if err != nil {
		return 0, err
	}
	return int(totalQuota), nil
}

func getSiteCheckinAwardedQuotaByTimeRange(db *gorm.DB, startTimestamp int64, endTimestamp int64) (int, error) {
	var totalQuota int64
	err := db.Model(&Checkin{}).
		Where("created_at >= ? AND created_at < ?", startTimestamp, endTimestamp).
		Select("COALESCE(SUM(quota_awarded), 0)").
		Scan(&totalQuota).Error
	if err != nil {
		return 0, err
	}
	return int(totalQuota), nil
}

func calculateDailyRewardBudgetQuota(now time.Time, ratio float64) (int, error) {
	if ratio <= 0 {
		return 0, nil
	}
	start, end := getDayTimeRange(now)
	siteConsumedQuota, err := SumSiteNetConsumedQuota(start, end)
	if err != nil {
		return 0, err
	}
	budget := int(math.Floor(float64(siteConsumedQuota) * ratio))
	if budget < 0 {
		budget = 0
	}
	return budget, nil
}

func applyDailyRewardBudgetConstraint(
	db *gorm.DB,
	now time.Time,
	setting operation_setting.CheckinSetting,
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
	dailyBudget, err := calculateDailyRewardBudgetQuota(now, setting.DailyRewardBudgetRatio)
	if err != nil {
		return 0, 0, 0, err
	}
	dailyAwarded, err := getSiteCheckinAwardedQuotaByTimeRange(db, start, end)
	if err != nil {
		return 0, 0, 0, err
	}
	remaining := dailyBudget - dailyAwarded
	if remaining < 0 {
		remaining = 0
	}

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
		eligibility.LockReason = fmt.Sprintf(
			"今日全站签到奖励预算已达上限（%s）",
			logger.LogQuota(dailyBudget),
		)
		return dailyBudget, dailyAwarded, remaining, nil
	}
	if remaining < eligibility.RewardMinQuota {
		eligibility.CanCheckin = false
		eligibility.LockReason = fmt.Sprintf(
			"今日全站签到奖励预算仅剩 %s，低于当前等级最低奖励 %s",
			logger.LogQuota(remaining),
			logger.LogQuota(eligibility.RewardMinQuota),
		)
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
	setting operation_setting.CheckinSetting,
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

	remaining := setting.WeeklyRewardCapQuota - weeklyAwarded
	if remaining < 0 {
		remaining = 0
	}

	eligibility.WeeklyRewardAwardedQuota = weeklyAwarded
	eligibility.WeeklyRewardRemainingQuota = remaining

	if !eligibility.CanCheckin {
		return weeklyAwarded, remaining, nil
	}

	if remaining <= 0 {
		eligibility.CanCheckin = false
		eligibility.LockReason = fmt.Sprintf(
			"本周签到奖励已达上限（%s）",
			logger.LogQuota(setting.WeeklyRewardCapQuota),
		)
		return weeklyAwarded, remaining, nil
	}

	if remaining < eligibility.RewardMinQuota {
		eligibility.CanCheckin = false
		eligibility.LockReason = fmt.Sprintf(
			"本周可领取奖励仅剩 %s，低于当前等级最低奖励 %s",
			logger.LogQuota(remaining),
			logger.LogQuota(eligibility.RewardMinQuota),
		)
		return weeklyAwarded, remaining, nil
	}

	if remaining < eligibility.RewardMaxQuota {
		eligibility.RewardMaxQuota = remaining
	}

	return weeklyAwarded, remaining, nil
}

func generateRandomQuotaAward(minQuota, maxQuota int) (int, error) {
	minQuota = common.Max(minQuota, 0)
	maxQuota = common.Max(maxQuota, 0)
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

func generateRandomQuotaAwardByBands(
	minQuota int,
	maxQuota int,
	bands []operation_setting.CheckinRewardBand,
) (int, error) {
	minQuota = common.Max(minQuota, 0)
	maxQuota = common.Max(maxQuota, 0)
	if maxQuota < minQuota {
		maxQuota = minQuota
	}
	if len(bands) == 0 {
		return generateRandomQuotaAward(minQuota, maxQuota)
	}

	type weightedBand struct {
		minQuota int
		maxQuota int
		weight   int
	}

	validBands := make([]weightedBand, 0, len(bands))
	totalWeight := 0
	for i := range bands {
		weight := bands[i].Weight
		if weight <= 0 {
			continue
		}
		bandMin := common.Max(bands[i].MinQuota, minQuota)
		bandMax := bands[i].MaxQuota
		if bandMax > maxQuota {
			bandMax = maxQuota
		}
		if bandMax < bandMin {
			continue
		}
		validBands = append(validBands, weightedBand{
			minQuota: bandMin,
			maxQuota: bandMax,
			weight:   weight,
		})
		totalWeight += weight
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

func generateNormalCheckinQuotaAward(
	minQuota int,
	maxQuota int,
	bands []operation_setting.CheckinRewardBand,
	reserveTopReward bool,
) (int, error) {
	normalMaxQuota := maxQuota
	if reserveTopReward && normalMaxQuota > minQuota {
		normalMaxQuota--
	}
	return generateRandomQuotaAwardByBands(minQuota, normalMaxQuota, bands)
}

func randomRatioBetween(minRatio float64, maxRatio float64) (float64, error) {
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
	reward := int(math.Round(float64(todayConsumedQuota) * ratio))
	if policy.RewardCapQuota > 0 && reward > policy.RewardCapQuota {
		reward = policy.RewardCapQuota
	}
	if policy.RewardMaxQuota > 0 && reward > policy.RewardMaxQuota {
		reward = policy.RewardMaxQuota
	}
	if policy.RewardMinQuota > 0 && reward < policy.RewardMinQuota {
		reward = policy.RewardMinQuota
	}
	if reward < 0 {
		reward = 0
	}
	return reward, nil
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

func mapCheckinCreateError(err error) error {
	if err == nil {
		return nil
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "idx_user_checkin_date") ||
		strings.Contains(lower, "checkins_user_id_checkin_date") ||
		strings.Contains(lower, "duplicate") ||
		strings.Contains(lower, "unique") {
		return errors.New("今日已签到")
	}
	return errors.New("签到失败，请稍后重试")
}

func saveCheckinState(db *gorm.DB, state *CheckinState) error {
	if state == nil {
		return nil
	}
	if state.Id == 0 {
		return db.Create(state).Error
	}
	return db.Model(&CheckinState{}).Where("id = ?", state.Id).Updates(map[string]interface{}{
		"last_checkin_date":   state.LastCheckinDate,
		"current_streak_days": state.CurrentStreakDays,
		"max_streak_days":     state.MaxStreakDays,
		"pity_miss_count":     state.PityMissCount,
		"wheel_unlocked":      state.WheelUnlocked,
		"wheel_unlocked_at":   state.WheelUnlockedAt,
		"updated_at":          state.UpdatedAt,
	}).Error
}

func buildMilestoneRewardSummary(record *CheckinMilestoneRewardRecord) *CheckinMilestoneRewardSummary {
	if record == nil {
		return nil
	}
	return &CheckinMilestoneRewardSummary{
		MilestoneDays:   record.MilestoneDays,
		PeriodStartDate: record.PeriodStartDate,
		PeriodEndDate:   record.PeriodEndDate,
		ConsumedQuota:   record.ConsumedQuota,
		RewardRatio:     record.RewardRatio,
		RewardQuota:     record.RewardQuota,
		CreatedAt:       record.CreatedAt,
	}
}

func prepareCheckinOutcome(
	db *gorm.DB,
	userId int,
	setting operation_setting.CheckinSetting,
	now time.Time,
	lockUser bool,
) (*CheckinOutcome, *CheckinState, int, error) {
	userQuota, err := getUserQuotaForCheckin(db, userId, lockUser)
	if err != nil {
		return nil, nil, 0, err
	}

	todayConsumedQuota, err := getUserTodayConsumedQuota(now, userId)
	if err != nil {
		return nil, nil, 0, err
	}
	_, eligibility := buildUserCheckinEligibility(todayConsumedQuota, setting)
	eligibility.CurrentQuota = userQuota
	eligibility.TodayConsumedQuota = todayConsumedQuota
	eligibility.CurrentEligibilityQuota = todayConsumedQuota
	if !eligibility.CanCheckin {
		return nil, nil, 0, errors.New(eligibility.LockReason)
	}

	if _, _, err = applyWeeklyRewardCapConstraint(db, userId, now, setting, &eligibility); err != nil {
		return nil, nil, 0, errors.New("签到失败：周封顶计算异常")
	}
	if !eligibility.CanCheckin {
		return nil, nil, 0, errors.New(eligibility.LockReason)
	}
	if _, _, _, err = applyDailyRewardBudgetConstraint(db, now, setting, &eligibility); err != nil {
		return nil, nil, 0, errors.New("签到失败：每日预算计算异常")
	}
	if !eligibility.CanCheckin {
		return nil, nil, 0, errors.New(eligibility.LockReason)
	}

	state, err := getUserCheckinState(db, userId, lockUser)
	if err != nil {
		return nil, nil, 0, err
	}
	effectiveCurrentStreak := resolveEffectiveCurrentStreak(state.LastCheckinDate, state.CurrentStreakDays, now)
	nextStreakDays, err := calculateNextStreakDays(state.LastCheckinDate, effectiveCurrentStreak, now)
	if err != nil {
		return nil, nil, 0, err
	}

	softPityMissCountBefore := common.Max(state.PityMissCount, 0)
	softPityProbability := operation_setting.GetCheckinSoftPityProbability(setting, softPityMissCountBefore)
	softPityHit, err := rollSoftPityHit(softPityProbability)
	if err != nil {
		return nil, nil, 0, errors.New("签到失败：软保底判定异常")
	}

	quotaAwarded := eligibility.RewardMaxQuota
	selectedPolicy, _ := findCheckinTierPolicy(setting, eligibility.CurrentTier)
	selectedPolicy = applyRewardUpperBoundToPolicy(selectedPolicy, eligibility.RewardMaxQuota)
	if selectedPolicy.RewardMode == operation_setting.CheckinRewardModeConsumeRate {
		quotaAwarded, err = calculateConsumeRateReward(todayConsumedQuota, selectedPolicy, softPityHit)
		if err != nil {
			return nil, nil, 0, errors.New("签到失败：奖励生成异常")
		}
	} else if !softPityHit {
		rewardBands := operation_setting.GetRewardBandsByTier(setting, eligibility.CurrentTier)
		quotaAwarded, err = generateNormalCheckinQuotaAward(
			eligibility.RewardMinQuota,
			eligibility.RewardMaxQuota,
			rewardBands,
			len(setting.SoftPityProbabilities) > 0,
		)
		if err != nil {
			return nil, nil, 0, errors.New("签到失败：奖励生成异常")
		}
	}

	checkin := &Checkin{
		UserId:                  userId,
		CheckinDate:             now.Format("2006-01-02"),
		QuotaAwarded:            quotaAwarded,
		CheckinTier:             eligibility.CurrentTier,
		TodayConsumedQuota:      todayConsumedQuota,
		SoftPityHit:             softPityHit,
		SoftPityMissCountBefore: softPityMissCountBefore,
		SoftPityProbabilityBps:  probabilityToBps(softPityProbability),
		CreatedAt:               now.Unix(),
	}

	var milestoneRecord *CheckinMilestoneRewardRecord
	if milestoneReward, ok := operation_setting.GetCheckinMilestoneReward(setting, nextStreakDays); ok {
		startDate, endDate, startTimestamp, endTimestamp := getMilestonePeriodRange(now, nextStreakDays)
		consumedQuota, consumeErr := SumUserNetConsumedQuota(userId, startTimestamp, endTimestamp)
		if consumeErr != nil {
			return nil, nil, 0, consumeErr
		}
		rewardQuota := calculateMilestoneRewardQuota(
			consumedQuota,
			milestoneReward.RewardRatio,
			milestoneReward.RewardCapQuota,
		)
		milestoneRecord = &CheckinMilestoneRewardRecord{
			UserId:          userId,
			MilestoneDays:   milestoneReward.Days,
			PeriodStartDate: startDate,
			PeriodEndDate:   endDate,
			ConsumedQuota:   consumedQuota,
			RewardRatio:     milestoneReward.RewardRatio,
			RewardQuota:     rewardQuota,
			CreatedAt:       now.Unix(),
		}
	}

	wheelUnlockedJustNow := false
	wheelUnlockStreakDays := operation_setting.GetNormalizedLotterySetting().GetWheelUnlockStreakDays()
	if !state.WheelUnlocked && wheelUnlockStreakDays > 0 && nextStreakDays >= wheelUnlockStreakDays {
		state.WheelUnlocked = true
		state.WheelUnlockedAt = now.Unix()
		wheelUnlockedJustNow = true
	}
	state.LastCheckinDate = checkin.CheckinDate
	state.CurrentStreakDays = nextStreakDays
	state.MaxStreakDays = common.Max(state.MaxStreakDays, nextStreakDays)
	if softPityHit {
		state.PityMissCount = 0
	} else {
		state.PityMissCount = softPityMissCountBefore + 1
	}
	state.UpdatedAt = now.Unix()
	if state.CreatedAt == 0 {
		state.CreatedAt = state.UpdatedAt
	}

	totalGranted := checkin.QuotaAwarded
	if milestoneRecord != nil {
		totalGranted += milestoneRecord.RewardQuota
	}
	outcome := &CheckinOutcome{
		Checkin:                 checkin,
		MilestoneReward:         buildMilestoneRewardSummary(milestoneRecord),
		CurrentStreakDays:       nextStreakDays,
		WheelUnlocked:           state.WheelUnlocked,
		WheelUnlockedJustNow:    wheelUnlockedJustNow,
		SoftPityMissCount:       state.PityMissCount,
		SoftPityNextProbability: operation_setting.GetCheckinSoftPityProbability(setting, state.PityMissCount),
	}
	return outcome, state, totalGranted, nil
}

// UserCheckin 执行用户签到
// MySQL 和 PostgreSQL 使用事务保证原子性
// SQLite 不支持嵌套事务，使用顺序操作 + 手动回滚
func UserCheckin(userId int) (*CheckinOutcome, error) {
	setting := operation_setting.GetNormalizedCheckinSetting()
	if !setting.Enabled {
		return nil, errors.New("签到功能未启用")
	}
	if setting.DailyRewardBudgetRatio > 0 {
		checkinDailyBudgetMutex.Lock()
		defer checkinDailyBudgetMutex.Unlock()
	}
	now := time.Now()

	// 根据数据库类型选择不同的策略
	if common.UsingSQLite {
		// SQLite 不支持嵌套事务，使用顺序操作 + 手动回滚
		return userCheckinWithoutTransaction(userId, setting, now)
	}

	// MySQL 和 PostgreSQL 支持事务，使用事务保证原子性
	return userCheckinWithTransaction(userId, setting, now)
}

// userCheckinWithTransaction 使用事务执行签到（适用于 MySQL 和 PostgreSQL）
func userCheckinWithTransaction(userId int, setting operation_setting.CheckinSetting, now time.Time) (*CheckinOutcome, error) {
	var outcome *CheckinOutcome

	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := validateCheckinFrequency(tx, userId, now, setting.MinIntervalHours); err != nil {
			return err
		}
		preparedOutcome, state, grantedQuota, err := prepareCheckinOutcome(tx, userId, setting, now, true)
		if err != nil {
			return err
		}
		if err := tx.Create(preparedOutcome.Checkin).Error; err != nil {
			return mapCheckinCreateError(err)
		}
		if preparedOutcome.MilestoneReward != nil {
			milestoneRecord := &CheckinMilestoneRewardRecord{
				UserId:          userId,
				MilestoneDays:   preparedOutcome.MilestoneReward.MilestoneDays,
				PeriodStartDate: preparedOutcome.MilestoneReward.PeriodStartDate,
				PeriodEndDate:   preparedOutcome.MilestoneReward.PeriodEndDate,
				ConsumedQuota:   preparedOutcome.MilestoneReward.ConsumedQuota,
				RewardRatio:     preparedOutcome.MilestoneReward.RewardRatio,
				RewardQuota:     preparedOutcome.MilestoneReward.RewardQuota,
				CreatedAt:       preparedOutcome.MilestoneReward.CreatedAt,
			}
			if err := tx.Create(milestoneRecord).Error; err != nil {
				return errors.New("签到失败：创建里程碑奖励记录出错")
			}
		}
		if _, err := grantMakeupCardsForStreakMilestone(tx, userId, setting, preparedOutcome.CurrentStreakDays, now); err != nil {
			return errors.New("签到失败：发放补签卡出错")
		}
		if err := saveCheckinState(tx, state); err != nil {
			return errors.New("签到失败：更新签到状态出错")
		}
		// IncreaseUserQuotaTx bounded（quota>MaxQuota 拒绝、累加越过 MaxQuota → RowsAffected=0
		// → 错误），失败使整个事务回滚（含签到记录/里程碑/补签卡），保证不出现"记录成功但
		// 额度未加/越界"的中间态。
		if err := IncreaseUserQuotaTx(tx, userId, grantedQuota); err != nil {
			return errors.New("签到失败：更新额度出错")
		}
		outcome = preparedOutcome
		return nil
	})

	if err != nil {
		return nil, err
	}

	// 签到授信已 commit：不做 cache delta（无 CAS 基准的增量会把过期值发布进活跃
	// hash）。失效重建——缓存冷掉后由下一次读取从 DB 完整水合。
	InvalidateUserQuotaCacheBestEffort(userId)

	return outcome, nil
}

// checkinCompensateQuota 补偿签到已授信额度：幂等（receipt requestID =
// checkin-compensate:{checkinId}）+ 余额条件（quota >= amount）+ 事务内原子。
// 测试通过替换该函数变量做确定性故障注入。
// db 参数保留仅为注入签名一致，默认实现内部用全局 DB（ApplyWalletQuotaDeltaWithReceipt
// 自开事务——SQLite 下是顶层事务，合法；禁止把补偿挪进已开启事务）。
var checkinCompensateQuota = func(db *gorm.DB, checkinId, userId, amount int) error {
	if amount <= 0 {
		return nil
	}
	if amount > common.MaxQuota {
		return errors.New("checkin compensation amount exceeds max quota")
	}
	return ApplyWalletQuotaDeltaWithReceipt(fmt.Sprintf("checkin-compensate:%d", checkinId), userId, -amount)
}

// checkinCreditQuota 授信签到额度：receipt（checkin-credit:{checkinId}）与额度
// 增加在同一事务内原子提交。credit receipt 是 recovery 判定"是否已授信"的
// durable 事实：receipt 不存在 = 未授信 = 只清理不补偿；receipt applied =
// 已授信 = 必须幂等补偿。测试通过替换该函数变量做确定性故障注入。
var checkinCreditQuota = func(checkinId, userId, amount int) error {
	if amount <= 0 {
		return nil
	}
	if amount > common.MaxQuota {
		return errors.New("checkin credit amount exceeds max quota")
	}
	return ApplyWalletQuotaDeltaWithReceipt(fmt.Sprintf("checkin-credit:%d", checkinId), userId, amount)
}

// userCheckinWithoutTransaction 不使用事务执行签到（适用于 SQLite）
//
// 可证明的 recovery 契约：
//   - 主记录创建时即写入 RecoveryState=pending（先于任何外部副作用），因此
//     后续任一步失败后，残留记录都必然被下次签到入口的 reconcile 扫描命中；
//   - 授信（额度增加）通过 checkinCreditQuota（receipt 原子化），credit
//     receipt 是 recovery 判定"是否已授信"的 durable 事实；
//   - 补偿通过 checkinCompensateQuota（receipt 幂等），recovery 重放最多
//     执行一次补偿；
//   - 签到状态保存与 recovery 收口在 finalizeCheckinRecovery 内同事务原子
//     提交：任一步失败两者全部回滚，绝不出现"状态已保存但 recovery 未收口"
//     的组合，pending 行始终代表"签到状态没有完成保存"；
//   - recovery 依据 receipt 事实补偿或只清理，绝不猜测、绝不二次扣减。
func userCheckinWithoutTransaction(userId int, setting operation_setting.CheckinSetting, now time.Time) (*CheckinOutcome, error) {
	lockRef := checkinUserMutexPool.lock(userId)
	defer checkinUserMutexPool.unlock(userId, lockRef)

	// 先重试历史补偿失败的签到：残留 pending 行会先触发"今日已签到"，必须早于频率校验。
	if err := reconcilePendingCheckinCompensation(userId); err != nil {
		return nil, err
	}

	if err := validateCheckinFrequency(DB, userId, now, setting.MinIntervalHours); err != nil {
		return nil, err
	}
	outcome, state, totalGranted, err := prepareCheckinOutcome(DB, userId, setting, now, false)
	if err != nil {
		return nil, err
	}

	// 步骤1: 创建签到记录（进入 pending recovery 状态，先于一切外部副作用）。
	// 数据库有唯一约束 (user_id, checkin_date)，可以防止并发重复签到。
	outcome.Checkin.RecoveryState = CheckinRecoveryPending
	if err := DB.Create(outcome.Checkin).Error; err != nil {
		return nil, mapCheckinCreateError(err)
	}
	var milestoneID int
	if outcome.MilestoneReward != nil {
		milestoneRecord := &CheckinMilestoneRewardRecord{
			UserId:          userId,
			MilestoneDays:   outcome.MilestoneReward.MilestoneDays,
			PeriodStartDate: outcome.MilestoneReward.PeriodStartDate,
			PeriodEndDate:   outcome.MilestoneReward.PeriodEndDate,
			ConsumedQuota:   outcome.MilestoneReward.ConsumedQuota,
			RewardRatio:     outcome.MilestoneReward.RewardRatio,
			RewardQuota:     outcome.MilestoneReward.RewardQuota,
			CreatedAt:       outcome.MilestoneReward.CreatedAt,
		}
		if err := DB.Create(milestoneRecord).Error; err != nil {
			// 未授信：尝试直接删除主记录；删除失败则保留 pending 行（recovery
			// 依据无 credit receipt 只清理不补偿），标记失败不影响可恢复性。
			if rollbackErr := DB.Delete(outcome.Checkin).Error; rollbackErr != nil {
				common.SysError(fmt.Sprintf("checkin milestone-create rollback failed: userId=%d, checkinId=%d, err=%s", userId, outcome.Checkin.Id, rollbackErr.Error()))
				markCheckinCleanupPendingBestEffort(outcome.Checkin.Id, userId)
			}
			return nil, errors.New("签到失败：创建里程碑奖励记录出错")
		}
		milestoneID = milestoneRecord.Id
	}
	makeupLedgerIDs, err := grantMakeupCardsForStreakMilestone(DB, userId, setting, outcome.CurrentStreakDays, now)
	if err != nil {
		// 本次签到已发放的补签卡（部分成功）必须精确回滚——只删本次创建的
		// ledger，绝不按 user+reason 误删该用户过去同 reason 的合法发放；
		// child 清理失败不得删除主记录：保留 pending recovery anchor。
		rollbackErr := errors.Join(
			rollbackCheckinMilestoneRewardByID(milestoneID, userId),
			rollbackCheckinMakeupCardLedgers(makeupLedgerIDs, userId),
		)
		if rollbackErr == nil {
			rollbackErr = DB.Delete(outcome.Checkin).Error
		}
		if rollbackErr != nil {
			common.SysError(fmt.Sprintf("checkin makeup-grant rollback incomplete: userId=%d, checkinId=%d, err=%s", userId, outcome.Checkin.Id, rollbackErr.Error()))
			markCheckinCleanupPendingBestEffort(outcome.Checkin.Id, userId)
		}
		return nil, errors.New("签到失败：发放补签卡出错")
	}

	// 步骤2: 授信前持久化补偿金额与 child ownership（单一事实，先于任何授信）。
	// 任一失败即 fail-closed：未授信、无 credit receipt，尝试回滚；回滚失败
	// 保留 pending 行，recovery 只清理不补偿。绝不先补偿再持久化金额。
	if persistErr := persistCheckinRecoveryState(outcome.Checkin.Id, totalGranted, milestoneID, makeupLedgerIDs); persistErr != nil {
		common.SysError(fmt.Sprintf("checkin recovery state persist failed: userId=%d, checkinId=%d, amount=%d, err=%s", userId, outcome.Checkin.Id, totalGranted, persistErr.Error()))
		rollbackErr := errors.Join(
			rollbackCheckinMilestoneRewardByID(milestoneID, userId),
			rollbackCheckinMakeupCardLedgers(makeupLedgerIDs, userId),
		)
		if rollbackErr == nil {
			rollbackErr = DB.Delete(outcome.Checkin).Error
		}
		if rollbackErr != nil {
			common.SysError(fmt.Sprintf("checkin recovery-persist rollback incomplete: userId=%d, checkinId=%d, err=%s", userId, outcome.Checkin.Id, rollbackErr.Error()))
			markCheckinCleanupPendingBestEffort(outcome.Checkin.Id, userId)
		}
		return nil, errors.New("签到失败：更新签到状态出错")
	}

	// 步骤3: 增加用户额度（receipt 原子化）。credit receipt 存在且 applied 是
	// recovery 判定"已授信"的唯一 durable 事实；失败（含越过 MaxQuota →
	// RowsAffected=0）时无 receipt = 未授信，走清理路径，绝无"授信了但无法
	// 证明"的中间态。
	if err := checkinCreditQuota(outcome.Checkin.Id, userId, totalGranted); err != nil {
		rollbackErrs := errors.Join(
			rollbackCheckinMilestoneRewardByID(milestoneID, userId),
			rollbackCheckinMakeupCardLedgers(makeupLedgerIDs, userId),
		)
		if rollbackErrs == nil {
			rollbackErrs = DB.Delete(outcome.Checkin).Error
		}
		if rollbackErrs != nil {
			common.SysError(fmt.Sprintf("checkin quota-fail rollback incomplete: userId=%d, checkinId=%d, err=%s", userId, outcome.Checkin.Id, rollbackErrs.Error()))
			markCheckinCleanupPendingBestEffort(outcome.Checkin.Id, userId)
		}
		return nil, errors.New("签到失败：更新额度出错")
	}

	// 步骤4: 成功收口——签到状态保存与 recovery 状态清空必须在同一事务内原子
	// 提交（finalizeCheckinRecovery）。任一步失败则两者全部回滚：CheckinState
	// 不推进、主记录保持 pending，下一次签到入口 reconcile 依据 credit receipt
	// 幂等补偿并清理（fail-closed，用户看到的是失败）。绝不出现"CheckinState
	// 已推进、recovery_state 仍 pending"的组合——否则已成功签到会被误判为失败
	// 并补偿，而 CheckinState 却保留"今日已签到"，导致状态与账务不一致。
	if err := finalizeCheckinRecovery(outcome.Checkin.Id, state); err != nil {
		common.SysError(fmt.Sprintf("checkin recovery finalize failed: userId=%d, checkinId=%d, err=%s", userId, outcome.Checkin.Id, err.Error()))
		return nil, errors.New("签到失败：更新签到状态出错")
	}
	// 签到授信已提交（非事务路径）：失效重建，缓存冷掉后由下一次读取从 DB 完整水合。
	InvalidateUserQuotaCacheBestEffort(userId)

	return outcome, nil
}

// reconcilePendingCheckinCompensation 重试补偿/清理未完成的签到。扫描条件以
// durable RecoveryState=pending 为主入口，并兼容旧数据（仅 compensation_pending
// / cleanup_pending 标记的 e48ee1bb0 时代行）。是否补偿依据 durable receipt 事实：
//   - RecoveryState=pending 的新行：credit receipt applied = 已授信 → 幂等补偿；
//     credit receipt 不存在 = 未授信 → 只清理，绝不补偿；
//   - 仅标记的旧行：compensation_pending 只在授信后写入（旧语义）→ 补偿；
//     cleanup_pending = 未授信 → 只清理；
//   - 未知 RecoveryState：fail-closed 报错，不处理。
//
// 清理顺序固定：milestone → makeup 卡 → checkin 主记录；任一步失败返回错误并
// 保留 pending 行（含主记录），下一次 reconcile 只重试未完成步骤——各清理步骤
// 幂等，补偿 receipt 幂等防重复扣额。金额一律使用持久化 CompensationAmount
// （resolve 兜底 receipt/首次动态计算并持久化），绝不在 child 部分删除后重算。
// 补偿或清理失败不依赖任何标记写入（RecoveryState 是唯一 durable 恢复入口）。
//
// child 清理所有权：新行按持久化的 MilestoneID / MakeupLedgerIDs 精确删除，
// 删除前先全量校验归属（任何 child 属于其他用户即 fail-closed，不执行任何
// 删除）；旧行或 ownership 未持久化的行使用 user_id + created_at +
// period_end_date/date 三重条件的候选查询——候选 0 幂等成功、候选 1 按明确
// ID 删除、候选 >1 报错保留（不把一次批量 Delete 当作唯一性证明），绝不按
// user+reason 或仅 user+created_at 批量删除。
func reconcilePendingCheckinCompensation(userId int) error {
	var pendings []Checkin
	if err := DB.Where("user_id = ? AND (recovery_state = ? OR compensation_pending = ? OR cleanup_pending = ?)",
		userId, CheckinRecoveryPending, true, true).
		Find(&pendings).Error; err != nil {
		return err
	}
	for i := range pendings {
		p := &pendings[i]
		credited := false
		switch p.RecoveryState {
		case "":
			// 旧数据（无 recovery 状态字段）：compensation_pending 只在授信后
			// 写入，是旧语义下的授信事实；cleanup_pending 明确表示未授信。
			credited = p.CompensationPending
		case CheckinRecoveryPending:
			var err error
			credited, err = checkinCreditReceiptApplied(p.Id, p.UserId, p.CompensationAmount)
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("checkin recovery state is invalid: %q", p.RecoveryState)
		}
		if credited {
			amount, err := resolveCheckinCompensationAmount(p)
			if err != nil {
				return err
			}
			if err := checkinCompensateQuota(DB, p.Id, userId, amount); err != nil {
				return errors.New("签到补偿重试失败，请稍后再试")
			}
		}
		if err := rollbackCheckinChildrenForRecovery(p); err != nil {
			return err
		}
		if err := DB.Delete(&Checkin{}, p.Id).Error; err != nil {
			return fmt.Errorf("签到补偿清理失败（签到主记录）: %w", err)
		}
	}
	return nil
}

// resolveCheckinCompensationAmount 解析一笔 pending 签到的补偿总额（有界）。
// 优先级：持久化 CompensationAmount → 已存在的补偿 receipt（旧数据/部分清理后
// 的 durable 金额事实）→ 首次动态计算（QuotaAwarded + 里程碑奖励）并持久化。
// child record 一旦部分删除，绝不允许退回动态计算。
//
// 所有异常数据 fail-closed：负金额、超界金额、receipt 归属/状态/delta 不匹配、
// 极端负数取反溢出一律报错，调用方不得继续清理并删除主记录。
func resolveCheckinCompensationAmount(p *Checkin) (int, error) {
	if p == nil {
		return 0, errors.New("checkin is nil")
	}
	if p.CompensationAmount < 0 {
		return 0, errors.New("checkin compensation amount is negative")
	}
	if p.CompensationAmount > 0 {
		if p.CompensationAmount > common.MaxQuota {
			return 0, errors.New("checkin compensation amount exceeds max quota")
		}
		return p.CompensationAmount, nil
	}
	receiptID := fmt.Sprintf("checkin-compensate:%d", p.Id)
	var receipt WalletQuotaAdjustmentReceipt
	if err := DB.Where("request_id = ?", receiptID).First(&receipt).Error; err == nil {
		if receipt.UserID != p.UserId {
			return 0, errors.New("checkin compensation receipt user mismatch")
		}
		if receipt.Status != "applied" {
			return 0, errors.New("checkin compensation receipt is not applied")
		}
		if receipt.Delta >= 0 {
			return 0, errors.New("checkin compensation receipt delta is invalid")
		}
		// 先界再取反：Delta 为极端负数时 -Delta 会溢出，必须用 MaxQuota 下界
		// 挡住（Delta < -MaxQuota 即非法）。闭区间契约：生产补偿入口允许
		// delta == -MaxQuota（checkinCompensateQuota / persistCheckinCompensation
		// Amount / ApplyWalletQuotaDeltaWithReceipt 全部接受精确 MaxQuota），
		// recovery 必须同样接受，否则合法 receipt 无法恢复。
		if receipt.Delta < -common.MaxQuota {
			return 0, errors.New("checkin compensation receipt amount exceeds max quota")
		}
		amount := -receipt.Delta
		if amount <= 0 {
			return 0, errors.New("checkin compensation receipt amount is not positive")
		}
		if err := persistCheckinCompensationAmount(p.Id, amount); err != nil {
			return 0, err
		}
		return amount, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, err
	}
	if p.QuotaAwarded < 0 {
		return 0, errors.New("checkin awarded quota is negative")
	}
	var milestoneQuota int64
	if err := DB.Model(&CheckinMilestoneRewardRecord{}).
		Where("user_id = ? AND period_end_date = ?", p.UserId, p.CheckinDate).
		Select("COALESCE(SUM(reward_quota), 0)").Scan(&milestoneQuota).Error; err != nil {
		return 0, err
	}
	if milestoneQuota < 0 || milestoneQuota > int64(common.MaxQuota)-int64(p.QuotaAwarded) {
		return 0, errors.New("checkin milestone compensation amount exceeds max quota")
	}
	amount := p.QuotaAwarded + int(milestoneQuota)
	if amount <= 0 {
		return 0, errors.New("checkin compensation amount is not positive")
	}
	if err := persistCheckinCompensationAmount(p.Id, amount); err != nil {
		return 0, err
	}
	return amount, nil
}

// persistCheckinCompensationAmount 在第一次补偿尝试前持久化补偿总额；后续
// recovery 一律读取持久化金额（resolveCheckinCompensationAmount 不再动态重算）。
// 条件更新只允许从 0 写入：RowsAffected==0 时重读确认——相同金额幂等成功，
// 不同非零金额返回冲突（绝不允许用新的动态金额覆盖已持久化金额），主记录
// 不存在或数据库不可写返回错误（fail-closed，调用方不得继续补偿）。
func persistCheckinCompensationAmount(checkinId, amount int) error {
	if checkinId <= 0 {
		return errors.New("checkin id is invalid")
	}
	if amount <= 0 || amount > common.MaxQuota {
		return errors.New("checkin compensation amount is outside billing bounds")
	}
	result := DB.Model(&Checkin{}).
		Where("id = ? AND compensation_amount = ?", checkinId, 0).
		Update("compensation_amount", amount)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}
	// 未命中：重读确认已持久化的金额。
	var existing Checkin
	if err := DB.First(&existing, checkinId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("checkin record not found for compensation amount")
		}
		return err
	}
	if existing.CompensationAmount == amount {
		return nil
	}
	if existing.CompensationAmount != 0 {
		return errors.New("checkin compensation amount conflicts with persisted value")
	}
	return errors.New("checkin compensation amount persist did not affect a row")
}

// persistCheckinRecoveryState 在授信前一次性持久化补偿金额（amount>0 时）与
// child ownership（milestone ID / makeup ledger ID JSON）。失败即 fail-closed：
// 尚未授信，调用方必须回滚或保留 pending 行交由 recovery 只清理。与
// persistCheckinCompensationAmount 相同，条件更新从 0 写入金额，RowsAffected==0
// 时重读确认（相同金额与 ownership 幂等成功，冲突返回错误）。
func persistCheckinRecoveryState(checkinId, amount, milestoneID int, makeupLedgerIDs []int64) error {
	if checkinId <= 0 {
		return errors.New("checkin id is invalid")
	}
	if amount < 0 || amount > common.MaxQuota {
		return errors.New("checkin recovery amount is outside billing bounds")
	}
	if milestoneID < 0 {
		return errors.New("checkin milestone id is invalid")
	}
	ownership := ""
	if len(makeupLedgerIDs) > 0 {
		encoded, err := common.Marshal(makeupLedgerIDs)
		if err != nil {
			return err
		}
		ownership = string(encoded)
	}
	updates := map[string]interface{}{
		"milestone_id": milestoneID,
	}
	if ownership != "" {
		updates["makeup_ledger_ids"] = ownership
	}
	if amount > 0 {
		updates["compensation_amount"] = amount
	}
	result := DB.Model(&Checkin{}).
		Where("id = ? AND compensation_amount = ?", checkinId, 0).
		Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}
	// 未命中：重读确认已持久化的金额与 ownership。
	var existing Checkin
	if err := DB.First(&existing, checkinId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("checkin record not found for recovery state")
		}
		return err
	}
	if existing.CompensationAmount == amount && existing.MilestoneID == milestoneID && existing.MakeupLedgerIDs == ownership {
		return nil
	}
	if existing.CompensationAmount != 0 && existing.CompensationAmount != amount {
		return errors.New("checkin compensation amount conflicts with persisted value")
	}
	return errors.New("checkin recovery state persist did not affect a row")
}

// commitCheckinRecoveryTx 在调用方事务内把 RecoveryState=pending 条件更新为
// ""（正常完成状态，退出 recovery 扫描）。RowsAffected==0 时重读确认——已是
// 正常状态则幂等成功，否则返回错误（调用方必须 fail-closed，不得把未收口的
// 签到当作成功）。只在 finalizeCheckinRecovery 的事务内调用，禁止使用全局 DB。
func commitCheckinRecoveryTx(tx *gorm.DB, checkinId int) error {
	if checkinId <= 0 {
		return errors.New("checkin id is invalid")
	}
	result := tx.Model(&Checkin{}).
		Where("id = ? AND recovery_state = ?", checkinId, CheckinRecoveryPending).
		Update("recovery_state", "")
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}
	// 未命中：重读确认是否已是正常状态。
	var existing Checkin
	if err := tx.First(&existing, checkinId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("checkin record not found for recovery commit")
		}
		return err
	}
	if existing.RecoveryState == "" {
		return nil
	}
	return errors.New("checkin recovery state commit did not affect a row")
}

// finalizeCheckinRecovery 是 SQLite 签到路径的最终化步骤：签到状态保存与
// recovery 收口在同一事务内原子提交（SQLite 顶层事务，非嵌套；MySQL/
// PostgreSQL 路径本身已在事务内逐项执行，不经过本函数）。任一步失败则两者
// 全部回滚——绝不出现"CheckinState 已推进、recovery_state 仍 pending"的
// 组合。失败时调用方必须返回错误：主记录保持 pending 且 CheckinState 未推进，
// pending 行仍代表"签到状态没有完成保存"，下一次签到入口 reconcile 依据
// credit receipt 幂等补偿并清理。
func finalizeCheckinRecovery(checkinId int, state *CheckinState) error {
	if checkinId <= 0 {
		return errors.New("checkin id is invalid")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := saveCheckinState(tx, state); err != nil {
			return err
		}
		return commitCheckinRecoveryTx(tx, checkinId)
	})
}

// checkinCreditReceiptApplied 判定签到授信是否已发生（credit receipt applied 且
// 归属用户一致、delta 为正）。receipt 不存在 = 未授信（receipt 与授信同事务原子
// 提交，不存在"已授信但无 receipt"的中间态）；其余异常一律 fail-closed 报错。
//
// expectedAmount 是持久化的 CompensationAmount（>0 表示新 recovery 行在授信前
// 已持久化金额）：此时必须 receipt.Delta == expectedAmount，防止 receipt 金额
// 与持久化补偿金额不一致时按错误金额补偿（例如持久化 800、实际只授信 100，
// 直接补偿会误扣 800）。expectedAmount<=0（旧数据未持久化金额）时保持旧语义
// 不校验金额；绝不把"receipt 存在"直接当成"本次签到已授信正确金额"。
func checkinCreditReceiptApplied(checkinId, userId, expectedAmount int) (bool, error) {
	if checkinId <= 0 || userId <= 0 {
		return false, errors.New("checkin credit receipt lookup is invalid")
	}
	var receipt WalletQuotaAdjustmentReceipt
	if err := DB.Where("request_id = ?", fmt.Sprintf("checkin-credit:%d", checkinId)).First(&receipt).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	if receipt.UserID != userId {
		return false, errors.New("checkin credit receipt user mismatch")
	}
	if receipt.Status != "applied" {
		return false, errors.New("checkin credit receipt is not applied")
	}
	if receipt.Delta <= 0 {
		return false, errors.New("checkin credit receipt delta is invalid")
	}
	if expectedAmount > 0 && receipt.Delta != expectedAmount {
		return false, errors.New("checkin credit receipt amount mismatches persisted compensation amount")
	}
	return true, nil
}

// markCheckinCleanupPending 把无授信失败回滚残留的签到行标记为 cleanup-pending
// （可观测性 + 旧数据扫描兼容；durable 恢复入口是 RecoveryState），由下次签到
// 入口 reconcile 只清理（绝不补偿）。RowsAffected==0 时重读确认——已标记则幂等
// 成功，否则返回错误。
func markCheckinCleanupPending(checkinId, userId int) error {
	if checkinId <= 0 || userId <= 0 {
		return errors.New("checkin id or user id is invalid")
	}
	result := DB.Model(&Checkin{}).Where("id = ? AND user_id = ?", checkinId, userId).
		Update("cleanup_pending", true)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}
	var existing Checkin
	if err := DB.Where("id = ? AND user_id = ?", checkinId, userId).First(&existing).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("checkin record not found for cleanup pending mark")
		}
		return err
	}
	if existing.CleanupPending {
		return nil
	}
	return errors.New("checkin cleanup pending mark did not affect a row")
}

// markCheckinCleanupPendingBestEffort 标记清理待重试失败时只记日志：
// RecoveryState=pending 已保证恢复入口不丢，标记仅为可观测性，写入失败不得
// 掩盖已经进入 recovery 的事实。
func markCheckinCleanupPendingBestEffort(checkinId, userId int) {
	if err := markCheckinCleanupPending(checkinId, userId); err != nil {
		common.SysError(fmt.Sprintf("checkin cleanup pending mark failed: checkinId=%d, err=%s", checkinId, err.Error()))
	}
}

// parseCheckinMakeupLedgerIDs 解析持久化的补签卡 ledger ID JSON 列表。空字符串、
// 非法 JSON、空列表或含非正 ID 一律返回 ok=false（按未持久化处理，调用方走
// 保守的精确匹配 fallback），绝不部分使用。
func parseCheckinMakeupLedgerIDs(encoded string) ([]int64, bool) {
	if strings.TrimSpace(encoded) == "" {
		return nil, false
	}
	var ids []int64
	if err := common.Unmarshal([]byte(encoded), &ids); err != nil {
		return nil, false
	}
	if len(ids) == 0 {
		return nil, false
	}
	for _, id := range ids {
		if id <= 0 {
			return nil, false
		}
	}
	return ids, true
}

// rollbackCheckinChildrenForRecovery 按持久化 ownership 精确清理一次签到创建的
// child。新行：MilestoneID / MakeupLedgerIDs 精确删除（RowsAffected==0 幂等
// 成功）；旧行或 ownership 未持久化的行：使用 user_id + created_at +
// period_end_date/date 三重条件的保守精确匹配（Stage D 候选门禁），无法唯一确认
// 时保留。
//
// ownership 防护：删除任何 child 之前先全量校验——milestone 与补签卡列表任一
// 记录属于其他用户时 fail-closed，不执行任何删除（不允许先删自己的记录、再
// 发现另一个 ID 属于其他用户的部分删除）；ID 不存在视为已清理（幂等）。
func rollbackCheckinChildrenForRecovery(p *Checkin) error {
	if p == nil {
		return errors.New("checkin is nil")
	}
	if p.MilestoneID > 0 {
		if err := validateCheckinMilestoneOwnership(p.MilestoneID, p.UserId); err != nil {
			return err
		}
	}
	if ids, ok := parseCheckinMakeupLedgerIDs(p.MakeupLedgerIDs); ok {
		if err := validateCheckinMakeupLedgersOwnership(ids, p.UserId); err != nil {
			return err
		}
	}
	if p.MilestoneID > 0 {
		if err := rollbackCheckinMilestoneRewardByID(p.MilestoneID, p.UserId); err != nil {
			return err
		}
	} else {
		if err := rollbackCheckinMilestoneRewardAt(p.UserId, p.CreatedAt, p.CheckinDate); err != nil {
			return fmt.Errorf("签到补偿清理失败（里程碑奖励）: %w", err)
		}
	}
	if ids, ok := parseCheckinMakeupLedgerIDs(p.MakeupLedgerIDs); ok {
		if err := rollbackCheckinMakeupCardLedgers(ids, p.UserId); err != nil {
			return fmt.Errorf("签到补偿清理失败（补签卡）: %w", err)
		}
	} else {
		if err := rollbackCheckinMakeupCardsAt(p.UserId, p.CreatedAt, p.CheckinDate); err != nil {
			return fmt.Errorf("签到补偿清理失败（补签卡）: %w", err)
		}
	}
	return nil
}

// rollbackCheckinMilestoneRewardAt 旧数据/ownership 未持久化路径：按 user_id +
// created_at + period_end_date 查询候选里程碑行（periodEndDate 取主记录
// CheckinDate），唯一候选才按明确 ID 删除（fail-closed 候选门禁）：
//   - 候选 0：幂等成功（无此签到创建的里程碑）；
//   - 候选 1：确认归属后按具体 ID 删除；
//   - 候选 >1：返回明确错误，不删除任何候选、不删除主记录（不把一次批量
//     Delete 当作唯一性证明；同一用户同一秒不同 milestone_days 的多条记录
//     必须保留待处理）。
func rollbackCheckinMilestoneRewardAt(userId int, createdAt int64, periodEndDate string) error {
	if periodEndDate == "" {
		return errors.New("checkin milestone rollback period end date is empty")
	}
	var candidates []CheckinMilestoneRewardRecord
	if err := DB.Where("user_id = ? AND created_at = ? AND period_end_date = ?", userId, createdAt, periodEndDate).
		Find(&candidates).Error; err != nil {
		return fmt.Errorf("checkin milestone rollback at failed: userId=%d, createdAt=%d, periodEndDate=%s: %w", userId, createdAt, periodEndDate, err)
	}
	switch len(candidates) {
	case 0:
		return nil
	case 1:
		if err := DB.Where("id = ? AND user_id = ?", candidates[0].Id, userId).
			Delete(&CheckinMilestoneRewardRecord{}).Error; err != nil {
			return fmt.Errorf("checkin milestone rollback at failed: userId=%d, createdAt=%d, periodEndDate=%s: %w", userId, createdAt, periodEndDate, err)
		}
		return nil
	default:
		return fmt.Errorf("checkin milestone rollback at found %d candidates for userId=%d, createdAt=%d, periodEndDate=%s; refusing to delete", len(candidates), userId, createdAt, periodEndDate)
	}
}

// rollbackCheckinMakeupCardsAt 旧数据/ownership 未持久化路径：按 user_id +
// created_at + date + reason 前缀查询候选补签卡 ledger（date 取主记录
// CheckinDate），唯一候选才按明确 ID 删除（fail-closed 候选门禁）：
//   - 候选 0：幂等成功；
//   - 候选 1：确认归属后按具体 ID 删除；
//   - 候选 >1：返回明确错误，不删除任何候选、不删除主记录。
func rollbackCheckinMakeupCardsAt(userId int, createdAt int64, date string) error {
	if date == "" {
		return errors.New("checkin makeup rollback date is empty")
	}
	var candidates []CheckinMakeupCardLedger
	if err := DB.Where("user_id = ? AND created_at = ? AND date = ? AND reason LIKE 'streak_milestone_%'", userId, createdAt, date).
		Find(&candidates).Error; err != nil {
		return fmt.Errorf("checkin makeup card rollback at failed: userId=%d, createdAt=%d, date=%s: %w", userId, createdAt, date, err)
	}
	switch len(candidates) {
	case 0:
		return nil
	case 1:
		if err := DB.Where("id = ? AND user_id = ?", candidates[0].Id, userId).
			Delete(&CheckinMakeupCardLedger{}).Error; err != nil {
			return fmt.Errorf("checkin makeup card rollback at failed: userId=%d, createdAt=%d, date=%s: %w", userId, createdAt, date, err)
		}
		return nil
	default:
		return fmt.Errorf("checkin makeup card rollback at found %d candidates for userId=%d, createdAt=%d, date=%s; refusing to delete", len(candidates), userId, createdAt, date)
	}
}

// validateCheckinMilestoneOwnership 按 ID 读取里程碑并验证归属：ID 不存在 =
// 幂等成功（已清理）；存在但属于其他用户 = fail-closed 错误（绝不删除其他
// 用户的里程碑）。
func validateCheckinMilestoneOwnership(milestoneID, userId int) error {
	if milestoneID <= 0 {
		return nil
	}
	var record CheckinMilestoneRewardRecord
	if err := DB.First(&record, milestoneID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return fmt.Errorf("checkin milestone rollback lookup failed: id=%d: %w", milestoneID, err)
	}
	if record.UserId != userId {
		return fmt.Errorf("checkin milestone rollback ownership mismatch: id=%d belongs to user %d, expected user %d", milestoneID, record.UserId, userId)
	}
	return nil
}

// rollbackCheckinMilestoneRewardByID 精确删除本次签到创建的里程碑奖励行（创建时
// 回填的 ID）。milestoneID<=0（本次未创建）视为无操作。先验证归属（fail-closed），
// 验证通过后按 id + user_id 条件删除。
func rollbackCheckinMilestoneRewardByID(milestoneID, userId int) error {
	if milestoneID <= 0 {
		return nil
	}
	if err := validateCheckinMilestoneOwnership(milestoneID, userId); err != nil {
		return err
	}
	if err := DB.Where("id = ? AND user_id = ?", milestoneID, userId).
		Delete(&CheckinMilestoneRewardRecord{}).Error; err != nil {
		return fmt.Errorf("checkin milestone rollback failed: id=%d: %w", milestoneID, err)
	}
	return nil
}

// GetUserCheckinStats 获取用户签到统计信息
func GetUserCheckinStats(userId int, month string) (map[string]interface{}, error) {
	// 获取指定月份的所有签到记录
	monthDate, err := time.ParseInLocation("2006-01", month, time.Now().Location())
	if err != nil {
		return nil, errors.New("月份参数格式错误，应为 YYYY-MM")
	}
	startDate := monthDate.Format("2006-01-02")
	endDate := monthDate.AddDate(0, 1, -1).Format("2006-01-02")

	records, err := GetUserCheckinRecords(userId, startDate, endDate)
	if err != nil {
		return nil, err
	}

	// 转换为不包含敏感字段的记录
	checkinRecords := make([]CheckinRecord, len(records))
	for i, r := range records {
		checkinRecords[i] = CheckinRecord{
			CheckinDate:             r.CheckinDate,
			QuotaAwarded:            r.QuotaAwarded,
			CheckinTier:             r.CheckinTier,
			TodayConsumedQuota:      r.TodayConsumedQuota,
			IsMakeup:                r.IsMakeup,
			SoftPityHit:             r.SoftPityHit,
			SoftPityMissCountBefore: r.SoftPityMissCountBefore,
			SoftPityProbabilityBps:  r.SoftPityProbabilityBps,
		}
	}

	// 检查今天是否已签到
	hasCheckedToday, err := HasCheckedInToday(userId)
	if err != nil {
		return nil, err
	}

	// 获取用户所有时间的签到统计
	var totalCheckins int64
	var totalDailyQuota int64
	DB.Model(&Checkin{}).Where("user_id = ?", userId).Count(&totalCheckins)
	DB.Model(&Checkin{}).Where("user_id = ?", userId).Select("COALESCE(SUM(quota_awarded), 0)").Scan(&totalDailyQuota)
	totalMilestoneQuota, err := getUserTotalMilestoneRewardQuota(DB, userId)
	if err != nil {
		return nil, err
	}
	progress, err := GetUserCheckinProgress(userId)
	if err != nil {
		return nil, err
	}

	normalizedSetting := operation_setting.GetNormalizedCheckinSetting()
	weekStartDate, weekEndDate := getWeekDateRange(time.Now())
	weeklyQuotaAwarded, err := getUserAwardedQuotaByDateRange(DB, userId, weekStartDate, weekEndDate)
	if err != nil {
		return nil, err
	}
	weeklyRemaining := 0
	if normalizedSetting.WeeklyRewardCapQuota > 0 {
		weeklyRemaining = normalizedSetting.WeeklyRewardCapQuota - weeklyQuotaAwarded
		if weeklyRemaining < 0 {
			weeklyRemaining = 0
		}
	}
	dayStartTimestamp, dayEndTimestamp := getDayTimeRange(time.Now())
	dailyBudgetQuota, err := calculateDailyRewardBudgetQuota(time.Now(), normalizedSetting.DailyRewardBudgetRatio)
	if err != nil {
		return nil, err
	}
	dailyAwardedQuota, err := getSiteCheckinAwardedQuotaByTimeRange(DB, dayStartTimestamp, dayEndTimestamp)
	if err != nil {
		return nil, err
	}
	dailyRemainingQuota := 0
	if normalizedSetting.DailyRewardBudgetRatio > 0 {
		dailyRemainingQuota = dailyBudgetQuota - dailyAwardedQuota
		if dailyRemainingQuota < 0 {
			dailyRemainingQuota = 0
		}
	}

	return map[string]interface{}{
		"total_quota":                   totalDailyQuota + int64(totalMilestoneQuota), // 所有时间累计签到收益（含里程碑）
		"total_daily_quota":             totalDailyQuota,                              // 所有时间累计日常签到收益
		"total_milestone_quota":         totalMilestoneQuota,                          // 所有时间累计里程碑奖励
		"total_checkins":                totalCheckins,                                // 所有时间累计签到次数
		"checkin_count":                 len(records),                                 // 本月签到次数
		"checked_in_today":              hasCheckedToday,                              // 今天是否已签到
		"records":                       checkinRecords,                               // 本月签到记录详情（不含id和user_id）
		"weekly_quota_awarded":          weeklyQuotaAwarded,                           // 本周累计签到奖励
		"weekly_reward_cap_quota":       normalizedSetting.WeeklyRewardCapQuota,       // 本周奖励上限（0 表示不限制）
		"weekly_reward_remaining_quota": weeklyRemaining,                              // 本周剩余额度
		"daily_reward_budget_ratio":     normalizedSetting.DailyRewardBudgetRatio,     // 每日全站签到奖励预算比例（0 表示不限制）
		"daily_reward_budget_quota":     dailyBudgetQuota,                             // 今日全站签到奖励预算
		"daily_reward_awarded_quota":    dailyAwardedQuota,                            // 今日全站已发签到奖励
		"daily_reward_remaining_quota":  dailyRemainingQuota,                          // 今日全站剩余签到奖励预算
		"week_start_date":               weekStartDate,                                // 本周起始日（周一）
		"week_end_date":                 weekEndDate,                                  // 本周结束日（周日）
		"current_streak_days":           progress.CurrentStreakDays,
		"max_streak_days":               progress.MaxStreakDays,
		"wheel_unlocked":                progress.WheelUnlocked,
		"wheel_unlock_streak_days":      progress.WheelUnlockStreakDays,
	}, nil
}
