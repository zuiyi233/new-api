// LOCAL-ONLY: checkin 签到状态与连签计算（2026-09-10)
package model

import (
	"errors"
	"math"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
)

type CheckinState struct {
	Id              int    `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId          int    `json:"user_id" gorm:"not null;uniqueIndex"`
	LastCheckinDate string `json:"last_checkin_date" gorm:"type:varchar(10);not null;default:''"`

	CurrentStreakDays int `json:"current_streak_days" gorm:"not null;default:0"`
	MaxStreakDays     int `json:"max_streak_days" gorm:"not null;default:0"`
	PityMissCount     int `json:"pity_miss_count" gorm:"not null;default:0"`

	WheelUnlocked   bool  `json:"wheel_unlocked" gorm:"not null;default:false"`
	WheelUnlockedAt int64 `json:"wheel_unlocked_at" gorm:"bigint;not null;default:0"`
	CreatedAt       int64 `json:"created_at" gorm:"bigint"`
	UpdatedAt       int64 `json:"updated_at" gorm:"bigint"`
}

func (CheckinState) TableName() string {
	return "checkin_states"
}

type CheckinMilestoneRewardRecord struct {
	Id              int     `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId          int     `json:"user_id" gorm:"not null;index;uniqueIndex:idx_user_milestone_period"`
	MilestoneDays   int     `json:"milestone_days" gorm:"not null;uniqueIndex:idx_user_milestone_period"`
	PeriodStartDate string  `json:"period_start_date" gorm:"type:varchar(10);not null"`
	PeriodEndDate   string  `json:"period_end_date" gorm:"type:varchar(10);not null;uniqueIndex:idx_user_milestone_period"`
	ConsumedQuota   int     `json:"consumed_quota" gorm:"not null;default:0"`
	RewardRatio     float64 `json:"reward_ratio" gorm:"not null;default:0"`
	RewardQuota     int     `json:"reward_quota" gorm:"not null;default:0"`
	CreatedAt       int64   `json:"created_at" gorm:"bigint"`
}

func (CheckinMilestoneRewardRecord) TableName() string {
	return "checkin_milestone_rewards"
}

type CheckinMilestoneRewardSummary struct {
	MilestoneDays   int     `json:"milestone_days"`
	PeriodStartDate string  `json:"period_start_date"`
	PeriodEndDate   string  `json:"period_end_date"`
	ConsumedQuota   int     `json:"consumed_quota"`
	RewardRatio     float64 `json:"reward_ratio"`
	RewardQuota     int     `json:"reward_quota"`
	CreatedAt       int64   `json:"created_at"`
}

type CheckinMilestoneRule struct {
	Days           int     `json:"days"`
	RewardRatio    float64 `json:"reward_ratio"`
	RewardCapQuota int     `json:"reward_cap_quota"`
}

type CheckinProgress struct {
	CurrentStreakDays            int                             `json:"current_streak_days"`
	MaxStreakDays                int                             `json:"max_streak_days"`
	WheelUnlocked                bool                            `json:"wheel_unlocked"`
	WheelUnlockStreakDays        int                             `json:"wheel_unlock_streak_days"`
	SoftPityMissCount            int                             `json:"soft_pity_miss_count"`
	SoftPityNextProbability      float64                         `json:"soft_pity_next_probability"`
	NextMilestoneDays            int                             `json:"next_milestone_days"`
	NextMilestoneRewardRatio     float64                         `json:"next_milestone_reward_ratio"`
	NextMilestoneRewardCapQuota  int                             `json:"next_milestone_reward_cap_quota"`
	NextMilestoneConsumedQuota   int                             `json:"next_milestone_consumed_quota"`
	NextMilestoneEstimatedReward int                             `json:"next_milestone_estimated_reward"`
	MilestoneRules               []CheckinMilestoneRule          `json:"milestone_rules"`
	TotalMilestoneRewardQuota    int                             `json:"total_milestone_reward_quota"`
	RecentMilestoneRewards       []CheckinMilestoneRewardSummary `json:"recent_milestone_rewards"`
}

func getDateOnly(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}

func daysBetweenDates(from time.Time, to time.Time) int {
	fromDate := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	toDate := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, time.UTC)
	return int(toDate.Sub(fromDate).Hours() / 24)
}

func parseCheckinDate(date string) (time.Time, error) {
	if date == "" {
		return time.Time{}, errors.New("empty checkin date")
	}
	return time.ParseInLocation("2006-01-02", date, time.Now().Location())
}

func resolveEffectiveCurrentStreak(lastCheckinDate string, recordedStreak int, now time.Time) int {
	if lastCheckinDate == "" || recordedStreak <= 0 {
		return 0
	}
	lastDate, err := parseCheckinDate(lastCheckinDate)
	if err != nil {
		return 0
	}
	deltaDays := daysBetweenDates(lastDate, now)
	if deltaDays == 0 || deltaDays == 1 {
		return recordedStreak
	}
	return 0
}

func calculateNextStreakDays(lastCheckinDate string, recordedStreak int, now time.Time) (int, error) {
	if lastCheckinDate == "" || recordedStreak <= 0 {
		return 1, nil
	}
	lastDate, err := parseCheckinDate(lastCheckinDate)
	if err != nil {
		return 1, nil
	}
	deltaDays := daysBetweenDates(lastDate, now)
	switch deltaDays {
	case 0:
		return 0, errors.New("今日已签到")
	case 1:
		return recordedStreak + 1, nil
	default:
		return 1, nil
	}
}

func getMilestonePeriodRange(endDate time.Time, days int) (startDate string, endDateString string, startTimestamp int64, endTimestamp int64) {
	normalizedEnd := getDateOnly(endDate)
	periodStart := normalizedEnd.AddDate(0, 0, -(days - 1))
	periodEndExclusive := normalizedEnd.AddDate(0, 0, 1)
	return periodStart.Format("2006-01-02"), normalizedEnd.Format("2006-01-02"), periodStart.Unix(), periodEndExclusive.Unix()
}

func calculateMilestoneRewardQuota(consumedQuota int, rewardRatio float64, rewardCapQuota int) int {
	if consumedQuota <= 0 || rewardRatio <= 0 {
		return 0
	}
	reward := int(math.Round(float64(consumedQuota) * rewardRatio))
	if reward < 0 {
		reward = 0
	}
	if rewardCapQuota > 0 && reward > rewardCapQuota {
		reward = rewardCapQuota
	}
	return reward
}

func deriveCheckinStateFromHistory(db *gorm.DB, userId int, now time.Time) (CheckinState, error) {
	var records []Checkin
	if err := db.Model(&Checkin{}).
		Select("checkin_date").
		Where("user_id = ?", userId).
		Order("checkin_date ASC").
		Find(&records).Error; err != nil {
		return CheckinState{}, err
	}

	derived := CheckinState{
		UserId: userId,
	}
	if len(records) == 0 {
		return derived, nil
	}

	runLength := 0
	runLengthAtEnd := 0
	var previousDate time.Time
	for i := range records {
		currentDate, err := parseCheckinDate(records[i].CheckinDate)
		if err != nil {
			continue
		}
		if previousDate.IsZero() {
			runLength = 1
		} else {
			deltaDays := daysBetweenDates(previousDate, currentDate)
			if deltaDays == 1 {
				runLength++
			} else {
				runLength = 1
			}
		}
		if runLength > derived.MaxStreakDays {
			derived.MaxStreakDays = runLength
		}
		previousDate = currentDate
		runLengthAtEnd = runLength
	}

	derived.LastCheckinDate = records[len(records)-1].CheckinDate
	derived.CurrentStreakDays = resolveEffectiveCurrentStreak(derived.LastCheckinDate, runLengthAtEnd, now)
	wheelUnlockDays := operation_setting.GetNormalizedLotterySetting().GetWheelUnlockStreakDays()
	derived.WheelUnlocked = wheelUnlockDays > 0 && derived.CurrentStreakDays >= wheelUnlockDays
	return derived, nil
}

func getUserCheckinState(db *gorm.DB, userId int, forUpdate bool) (*CheckinState, error) {
	var state CheckinState
	query := db.Where("user_id = ?", userId)
	if forUpdate {
		query = lockForUpdate(query)
	}
	if err := query.First(&state).Error; err == nil {
		return &state, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	derived, err := deriveCheckinStateFromHistory(db, userId, time.Now())
	if err != nil {
		return nil, err
	}
	derived.CreatedAt = time.Now().Unix()
	derived.UpdatedAt = derived.CreatedAt
	if err := db.Create(&derived).Error; err != nil {
		var existing CheckinState
		query = db.Where("user_id = ?", userId)
		if forUpdate {
			query = lockForUpdate(query)
		}
		if getErr := query.First(&existing).Error; getErr == nil {
			return &existing, nil
		}
		return nil, err
	}
	return &derived, nil
}

func getUserTotalMilestoneRewardQuota(db *gorm.DB, userId int) (int, error) {
	var total int64
	if err := db.Model(&CheckinMilestoneRewardRecord{}).
		Where("user_id = ?", userId).
		Select("COALESCE(SUM(reward_quota), 0)").
		Scan(&total).Error; err != nil {
		return 0, err
	}
	return int(total), nil
}

func getRecentMilestoneRewardSummaries(db *gorm.DB, userId int, limit int) ([]CheckinMilestoneRewardSummary, error) {
	if limit <= 0 {
		limit = 5
	}
	var records []CheckinMilestoneRewardRecord
	if err := db.Where("user_id = ?", userId).
		Order("created_at DESC").
		Limit(limit).
		Find(&records).Error; err != nil {
		return nil, err
	}
	summaries := make([]CheckinMilestoneRewardSummary, 0, len(records))
	for i := range records {
		summaries = append(summaries, CheckinMilestoneRewardSummary{
			MilestoneDays:   records[i].MilestoneDays,
			PeriodStartDate: records[i].PeriodStartDate,
			PeriodEndDate:   records[i].PeriodEndDate,
			ConsumedQuota:   records[i].ConsumedQuota,
			RewardRatio:     records[i].RewardRatio,
			RewardQuota:     records[i].RewardQuota,
			CreatedAt:       records[i].CreatedAt,
		})
	}
	return summaries, nil
}

func GetUserCheckinProgress(userId int) (CheckinProgress, error) {
	setting := operation_setting.GetNormalizedCheckinSetting()
	state, err := getUserCheckinState(DB, userId, false)
	if err != nil {
		return CheckinProgress{}, err
	}

	now := time.Now()
	currentStreakDays := resolveEffectiveCurrentStreak(state.LastCheckinDate, state.CurrentStreakDays, now)
	progress := CheckinProgress{
		CurrentStreakDays:       currentStreakDays,
		MaxStreakDays:           state.MaxStreakDays,
		WheelUnlocked:           state.WheelUnlocked,
		WheelUnlockStreakDays:   operation_setting.GetNormalizedLotterySetting().GetWheelUnlockStreakDays(),
		SoftPityMissCount:       common.Max(state.PityMissCount, 0),
		SoftPityNextProbability: operation_setting.GetCheckinSoftPityProbability(setting, state.PityMissCount),
	}
	if len(setting.MilestoneRewards) > 0 {
		progress.MilestoneRules = make([]CheckinMilestoneRule, 0, len(setting.MilestoneRewards))
		for i := range setting.MilestoneRewards {
			reward := setting.MilestoneRewards[i]
			progress.MilestoneRules = append(progress.MilestoneRules, CheckinMilestoneRule{
				Days:           reward.Days,
				RewardRatio:    reward.RewardRatio,
				RewardCapQuota: reward.RewardCapQuota,
			})
		}
	}
	if progress.WheelUnlockStreakDays > 0 && !progress.WheelUnlocked && progress.MaxStreakDays >= progress.WheelUnlockStreakDays {
		progress.WheelUnlocked = true
	}

	progress.TotalMilestoneRewardQuota, err = getUserTotalMilestoneRewardQuota(DB, userId)
	if err != nil {
		return CheckinProgress{}, err
	}
	progress.RecentMilestoneRewards, err = getRecentMilestoneRewardSummaries(DB, userId, 5)
	if err != nil {
		return CheckinProgress{}, err
	}

	nextMilestone, ok := operation_setting.GetNextCheckinMilestoneReward(setting, currentStreakDays)
	if !ok {
		return progress, nil
	}
	progress.NextMilestoneDays = nextMilestone.Days
	progress.NextMilestoneRewardRatio = nextMilestone.RewardRatio
	progress.NextMilestoneRewardCapQuota = nextMilestone.RewardCapQuota

	if currentStreakDays <= 0 || state.LastCheckinDate == "" {
		return progress, nil
	}
	lastCheckinDate, err := parseCheckinDate(state.LastCheckinDate)
	if err != nil {
		return progress, nil
	}
	consumedDays := currentStreakDays
	if consumedDays > nextMilestone.Days {
		consumedDays = nextMilestone.Days
	}
	_, _, startTimestamp, endTimestamp := getMilestonePeriodRange(lastCheckinDate, consumedDays)
	progress.NextMilestoneConsumedQuota, err = SumUserNetConsumedQuota(userId, startTimestamp, endTimestamp)
	if err != nil {
		return CheckinProgress{}, err
	}
	progress.NextMilestoneEstimatedReward = calculateMilestoneRewardQuota(
		progress.NextMilestoneConsumedQuota,
		nextMilestone.RewardRatio,
		nextMilestone.RewardCapQuota,
	)
	return progress, nil
}
