package checkin

import (
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/lottery"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var checkinNow = time.Now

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

func wheelUnlockStreakDays() int {
	return lottery.GetNormalizedLotterySetting().GetWheelUnlockStreakDays()
}

func lockForUpdateTx(tx *gorm.DB) *gorm.DB {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return tx
	}
	return tx.Clauses(clause.Locking{Strength: "UPDATE"})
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
	return time.ParseInLocation("2006-01-02", date, checkinNow().Location())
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
	switch daysBetweenDates(lastDate, now) {
	case 0:
		return 0, common.NewMessage("Already checked in today")
	case 1:
		return recordedStreak + 1, nil
	default:
		return 1, nil
	}
}

func getMilestonePeriodRange(endDate time.Time, days int) (startDate, endDateString string, startTimestamp, endTimestamp int64) {
	normalizedEnd := getDateOnly(endDate)
	periodStart := normalizedEnd.AddDate(0, 0, -(days - 1))
	periodEndExclusive := normalizedEnd.AddDate(0, 0, 1)
	return periodStart.Format("2006-01-02"), normalizedEnd.Format("2006-01-02"), periodStart.Unix(), periodEndExclusive.Unix()
}

func calculateMilestoneRewardQuota(consumedQuota int, rewardRatio float64, rewardCapQuota int) int {
	if consumedQuota <= 0 || rewardRatio <= 0 {
		return 0
	}
	reward, clamp := common.QuotaRoundChecked(float64(consumedQuota) * rewardRatio)
	if clamp != nil {
		common.SysError(common.LogText("checkin: milestone reward quota clamped: %s", clamp.Error()))
	}
	if reward < 0 {
		reward = 0
	}
	if rewardCapQuota > 0 && reward > rewardCapQuota {
		reward = rewardCapQuota
	}
	return reward
}

func deriveCheckinStateFromHistory(db *gorm.DB, userId int, now time.Time) (CheckinState, error) {
	var records []model.Checkin
	if err := db.Model(&model.Checkin{}).
		Select("checkin_date").
		Where("user_id = ?", userId).
		Order("checkin_date ASC").
		Find(&records).Error; err != nil {
		return CheckinState{}, err
	}
	derived := CheckinState{UserId: userId}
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
		if previousDate.IsZero() || daysBetweenDates(previousDate, currentDate) != 1 {
			runLength = 1
		} else {
			runLength++
		}
		derived.MaxStreakDays = max(derived.MaxStreakDays, runLength)
		previousDate = currentDate
		runLengthAtEnd = runLength
	}
	derived.LastCheckinDate = records[len(records)-1].CheckinDate
	derived.CurrentStreakDays = resolveEffectiveCurrentStreak(derived.LastCheckinDate, runLengthAtEnd, now)
	wheelUnlockDays := wheelUnlockStreakDays()
	derived.WheelUnlocked = wheelUnlockDays > 0 && derived.CurrentStreakDays >= wheelUnlockDays
	return derived, nil
}

func getUserCheckinState(db *gorm.DB, userId int, forUpdate bool) (*CheckinState, error) {
	var state CheckinState
	query := db.Where("user_id = ?", userId)
	if forUpdate {
		query = lockForUpdateTx(query)
	}
	if err := query.First(&state).Error; err == nil {
		return &state, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	now := checkinNow()
	derived, err := deriveCheckinStateFromHistory(db, userId, now)
	if err != nil {
		return nil, err
	}
	derived.CreatedAt = now.Unix()
	derived.UpdatedAt = derived.CreatedAt
	if err := db.Create(&derived).Error; err != nil {
		var existing CheckinState
		query = db.Where("user_id = ?", userId)
		if forUpdate {
			query = lockForUpdateTx(query)
		}
		if getErr := query.First(&existing).Error; getErr == nil {
			return &existing, nil
		}
		return nil, err
	}
	return &derived, nil
}

func saveCheckinState(db *gorm.DB, state *CheckinState) error {
	if state == nil {
		return nil
	}
	if state.Id == 0 {
		return db.Create(state).Error
	}
	return db.Model(&CheckinState{}).Where("id = ?", state.Id).Updates(map[string]any{
		"last_checkin_date":   state.LastCheckinDate,
		"current_streak_days": state.CurrentStreakDays,
		"max_streak_days":     state.MaxStreakDays,
		"pity_miss_count":     state.PityMissCount,
		"wheel_unlocked":      state.WheelUnlocked,
		"wheel_unlocked_at":   state.WheelUnlockedAt,
		"updated_at":          state.UpdatedAt,
	}).Error
}

func hasCheckedInDate(db *gorm.DB, userId int, date string) (bool, error) {
	var count int64
	err := db.Model(&model.Checkin{}).
		Where("user_id = ? AND checkin_date = ?", userId, date).
		Count(&count).Error
	return count > 0, err
}

func HasCheckedInToday(userId int) (bool, error) {
	if model.DB == nil {
		return false, errors.New("database is not initialized")
	}
	return hasCheckedInDate(model.DB, userId, checkinNow().Format("2006-01-02"))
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
		summaries = append(summaries, milestoneSummaryFromRecord(&records[i]))
	}
	return summaries, nil
}

func milestoneSummaryFromRecord(record *CheckinMilestoneRewardRecord) CheckinMilestoneRewardSummary {
	if record == nil {
		return CheckinMilestoneRewardSummary{}
	}
	return CheckinMilestoneRewardSummary{
		MilestoneDays:   record.MilestoneDays,
		PeriodStartDate: record.PeriodStartDate,
		PeriodEndDate:   record.PeriodEndDate,
		ConsumedQuota:   record.ConsumedQuota,
		RewardRatio:     record.RewardRatio,
		RewardQuota:     record.RewardQuota,
		CreatedAt:       record.CreatedAt,
	}
}

func buildMilestoneRules(rewards []CheckinMilestoneReward) []CheckinMilestoneRule {
	if len(rewards) == 0 {
		return nil
	}
	rules := make([]CheckinMilestoneRule, 0, len(rewards))
	for i := range rewards {
		rules = append(rules, CheckinMilestoneRule{
			Days:           rewards[i].Days,
			RewardRatio:    rewards[i].RewardRatio,
			RewardCapQuota: rewards[i].RewardCapQuota,
		})
	}
	return rules
}

func GetUserCheckinProgress(userId int) (CheckinProgress, error) {
	if model.DB == nil {
		return CheckinProgress{}, errors.New("database is not initialized")
	}
	setting := GetNormalizedCheckinSetting()
	state, err := getUserCheckinState(model.DB, userId, false)
	if err != nil {
		return CheckinProgress{}, err
	}
	now := checkinNow()
	currentStreakDays := resolveEffectiveCurrentStreak(state.LastCheckinDate, state.CurrentStreakDays, now)
	wheelDays := wheelUnlockStreakDays()
	progress := CheckinProgress{
		CurrentStreakDays:       currentStreakDays,
		MaxStreakDays:           state.MaxStreakDays,
		WheelUnlocked:           state.WheelUnlocked,
		WheelUnlockStreakDays:   wheelDays,
		SoftPityMissCount:       max(state.PityMissCount, 0),
		SoftPityNextProbability: GetCheckinSoftPityProbability(setting, state.PityMissCount),
		MilestoneRules:          buildMilestoneRules(setting.MilestoneRewards),
	}
	if wheelDays > 0 && !progress.WheelUnlocked && progress.MaxStreakDays >= wheelDays {
		progress.WheelUnlocked = true
	}
	if progress.TotalMilestoneRewardQuota, err = getUserTotalMilestoneRewardQuota(model.DB, userId); err != nil {
		return CheckinProgress{}, err
	}
	if progress.RecentMilestoneRewards, err = getRecentMilestoneRewardSummaries(model.DB, userId, 5); err != nil {
		return CheckinProgress{}, err
	}
	if err := fillNextMilestoneProgress(&progress, setting, state, currentStreakDays, userId); err != nil {
		return CheckinProgress{}, err
	}
	return progress, nil
}

func fillNextMilestoneProgress(progress *CheckinProgress, setting CheckinSetting, state *CheckinState, currentStreakDays int, userId int) error {
	nextMilestone, ok := GetNextCheckinMilestoneReward(setting, currentStreakDays)
	if !ok {
		return nil
	}
	progress.NextMilestoneDays = nextMilestone.Days
	progress.NextMilestoneRewardRatio = nextMilestone.RewardRatio
	progress.NextMilestoneRewardCapQuota = nextMilestone.RewardCapQuota
	if currentStreakDays <= 0 || state.LastCheckinDate == "" {
		return nil
	}
	lastCheckinDate, err := parseCheckinDate(state.LastCheckinDate)
	if err != nil {
		return nil
	}
	consumedDays := min(currentStreakDays, nextMilestone.Days)
	_, _, startTimestamp, endTimestamp := getMilestonePeriodRange(lastCheckinDate, consumedDays)
	consumedQuota, err := sumUserNetConsumedQuota(model.DB, userId, startTimestamp, endTimestamp)
	if err != nil {
		return err
	}
	progress.NextMilestoneConsumedQuota = consumedQuota
	progress.NextMilestoneEstimatedReward = calculateMilestoneRewardQuota(
		consumedQuota,
		nextMilestone.RewardRatio,
		nextMilestone.RewardCapQuota,
	)
	return nil
}
