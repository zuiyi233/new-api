package checkin

import (
	"errors"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type userMutexRef struct {
	mu   sync.Mutex
	refs int
}

type userMutexPool struct {
	mu    sync.Mutex
	locks map[int]*userMutexRef
}

func newUserMutexPool() *userMutexPool {
	return &userMutexPool{locks: make(map[int]*userMutexRef)}
}

func (p *userMutexPool) lock(userID int) *userMutexRef {
	p.mu.Lock()
	ref, ok := p.locks[userID]
	if !ok {
		ref = &userMutexRef{}
		p.locks[userID] = ref
	}
	ref.refs++
	p.mu.Unlock()
	ref.mu.Lock()
	return ref
}

func (p *userMutexPool) unlock(userID int, ref *userMutexRef) {
	ref.mu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	ref.refs--
	if ref.refs <= 0 {
		if current, ok := p.locks[userID]; ok && current == ref {
			delete(p.locks, userID)
		}
		ref.refs = 0
	}
}

var checkinUserMutexPool = newUserMutexPool()

type preparedCheckin struct {
	Outcome         *CheckinOutcome
	State           *CheckinState
	TotalGranted    int
	MilestoneID     int
	MakeupLedgerIDs []int64
}

func handleLocalCheckin(userId int) (*model.Checkin, bool, error) {
	outcome, err := UserCheckin(userId)
	if err != nil {
		return nil, true, err
	}
	if outcome == nil {
		return nil, true, common.NewMessage("Check-in failed, please try again later")
	}
	return outcome.Checkin, true, nil
}

func UserCheckin(userId int) (*CheckinOutcome, error) {
	if userId <= 0 {
		return nil, errors.New("invalid user id")
	}
	setting := GetNormalizedCheckinSetting()
	if !setting.Enabled {
		return nil, common.NewMessage("Check-in feature is not enabled")
	}
	if model.DB == nil {
		return nil, errors.New("database is not initialized")
	}
	now := checkinNow()
	lockRef := checkinUserMutexPool.lock(userId)
	defer checkinUserMutexPool.unlock(userId, lockRef)
	if err := reconcilePendingForUser(userId); err != nil {
		return nil, err
	}
	if err := validateCheckinFrequency(model.DB, userId, now, setting.MinIntervalHours); err != nil {
		return nil, err
	}
	var prepared *preparedCheckin
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var txErr error
		prepared, txErr = prepareAndPersistCheckinTx(tx, userId, setting, now)
		return txErr
	})
	if err != nil {
		return nil, err
	}
	if err := creditCheckinQuota(prepared); err != nil {
		cleanupUncreditedCheckin(prepared)
		return nil, errors.New("Check-in failed: quota update error")
	}
	if err := finalizeCheckin(prepared); err != nil {
		common.SysError(common.LogText("checkin: finalize failed: userId=%d checkinId=%d err=%s",
			userId, prepared.Outcome.Checkin.Id, err.Error()))
		return nil, errors.New("Check-in failed: update check-in state error")
	}
	logCheckinOutcome(userId, prepared.Outcome)
	return prepared.Outcome, nil
}

func logCheckinOutcome(userId int, outcome *CheckinOutcome) {
	if outcome == nil || model.LOG_DB == nil {
		return
	}
	if outcome.MilestoneReward != nil {
		model.RecordLog(userId, model.LogTypeSystem, common.NewMessage(
			"Consecutive check-in reached {{days}} days, milestone reward {{quota}} granted (period consumption {{consumed}})",
			map[string]any{
				"days":     outcome.MilestoneReward.MilestoneDays,
				"quota":    logger.FormatQuota(outcome.MilestoneReward.RewardQuota),
				"consumed": logger.FormatQuota(outcome.MilestoneReward.ConsumedQuota),
			},
		))
	}
	if outcome.WheelUnlockedJustNow {
		model.RecordLog(userId, model.LogTypeSystem, common.NewMessage(
			"Consecutive check-in reached {{days}} days, Lucky Wheel permanently unlocked",
			map[string]any{"days": wheelUnlockStreakDays()},
		))
	}
}

// lockCheckinDailyBudgetRow inserts the day's coordination row when absent and
// holds its lock for the rest of the check-in transaction. On MySQL and
// PostgreSQL SELECT ... FOR UPDATE serializes nodes; on SQLite the write below
// takes the database-wide writer lock before any budget reads run. A failed
// insert or a missing row rejects the check-in instead of falling back to an
// unlocked budget check, so a database failure can never overspend the daily
// budget.
func lockCheckinDailyBudgetRow(tx *gorm.DB, now time.Time) error {
	date := now.Format("2006-01-02")
	row := CheckinDailyBudget{BudgetDate: date, CreatedAt: now.Unix(), UpdatedAt: now.Unix()}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		common.SysError(common.LogText("checkin: failed to create daily budget row: date=%s err=%s", date, err.Error()))
		return errors.New("Check-in failed: daily reward budget lock error")
	}
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		if err := tx.Model(&CheckinDailyBudget{}).Where("budget_date = ?", date).
			Update("updated_at", now.Unix()).Error; err != nil {
			common.SysError(common.LogText("checkin: failed to lock daily budget row: date=%s err=%s", date, err.Error()))
			return errors.New("Check-in failed: daily reward budget lock error")
		}
	}
	var locked CheckinDailyBudget
	if err := lockForUpdateTx(tx.Where("budget_date = ?", date)).First(&locked).Error; err != nil {
		common.SysError(common.LogText("checkin: failed to lock daily budget row: date=%s err=%s", date, err.Error()))
		return errors.New("Check-in failed: daily reward budget lock error")
	}
	return nil
}

func prepareAndPersistCheckinTx(tx *gorm.DB, userId int, setting CheckinSetting, now time.Time) (*preparedCheckin, error) {
	if setting.DailyRewardBudgetRatio > 0 {
		if err := lockCheckinDailyBudgetRow(tx, now); err != nil {
			return nil, err
		}
	}
	outcome, state, totalGranted, err := prepareCheckinOutcome(tx, userId, setting, now, true)
	if err != nil {
		return nil, err
	}
	if err := tx.Create(outcome.Checkin).Error; err != nil {
		return nil, mapCheckinCreateError(err)
	}
	prepared := &preparedCheckin{Outcome: outcome, State: state, TotalGranted: totalGranted}
	if outcome.MilestoneReward != nil {
		record := &CheckinMilestoneRewardRecord{
			UserId:          userId,
			MilestoneDays:   outcome.MilestoneReward.MilestoneDays,
			PeriodStartDate: outcome.MilestoneReward.PeriodStartDate,
			PeriodEndDate:   outcome.MilestoneReward.PeriodEndDate,
			ConsumedQuota:   outcome.MilestoneReward.ConsumedQuota,
			RewardRatio:     outcome.MilestoneReward.RewardRatio,
			RewardQuota:     outcome.MilestoneReward.RewardQuota,
			CreatedAt:       outcome.MilestoneReward.CreatedAt,
		}
		if err := tx.Create(record).Error; err != nil {
			return nil, common.NewMessage("Check-in failed: create milestone reward record error")
		}
		prepared.MilestoneID = record.Id
	}
	makeupIDs, err := grantMakeupCardsForStreakMilestone(tx, userId, setting, outcome.CurrentStreakDays, now)
	if err != nil {
		return nil, common.NewMessage("Check-in failed: grant makeup cards error")
	}
	prepared.MakeupLedgerIDs = makeupIDs
	ownership := ""
	if len(makeupIDs) > 0 {
		encoded, err := common.Marshal(makeupIDs)
		if err != nil {
			return nil, common.NewMessage("Check-in failed: grant makeup cards error")
		}
		ownership = string(encoded)
	}
	ext := outcome.Ext
	ext.CheckinId = outcome.Checkin.Id
	ext.RecoveryState = CheckinRecoveryPending
	ext.MilestoneID = prepared.MilestoneID
	ext.MakeupLedgerIDs = ownership
	ext.CompensationAmount = totalGranted
	ext.CreatedAt = now.Unix()
	ext.UpdatedAt = now.Unix()
	if err := tx.Create(ext).Error; err != nil {
		return nil, common.NewMessage("Check-in failed: update check-in state error")
	}
	return prepared, nil
}

func creditCheckinQuota(prepared *preparedCheckin) error {
	if prepared == nil || prepared.Outcome == nil || prepared.Outcome.Checkin == nil {
		return errors.New("checkin credit: invalid prepared outcome")
	}
	amount := prepared.TotalGranted
	if amount < 0 || amount > common.MaxQuota {
		return errors.New("checkin credit: amount outside billing bounds")
	}
	checkinId := prepared.Outcome.Checkin.Id
	userId := prepared.Outcome.Checkin.UserId
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		if amount > 0 {
			result := tx.Model(&model.User{}).
				Where("id = ? AND quota <= ?", userId, common.MaxWalletQuota-amount).
				Update("quota", gorm.Expr("quota + ?", amount))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return errors.New("checkin credit: user not found or wallet quota limit exceeded")
			}
		}
		result := tx.Model(&CheckinExt{}).
			Where("checkin_id = ? AND recovery_state = ?", checkinId, CheckinRecoveryPending).
			Update("recovery_state", CheckinRecoveryCredited)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("checkin credit: recovery state transition failed")
		}
		return nil
	})
	if err != nil {
		return err
	}
	if amount > 0 {
		invalidateUserQuotaCacheBestEffort(userId)
	}
	return nil
}

func finalizeCheckin(prepared *preparedCheckin) error {
	if prepared == nil || prepared.Outcome == nil || prepared.Outcome.Checkin == nil {
		return errors.New("checkin finalize: invalid prepared outcome")
	}
	checkinId := prepared.Outcome.Checkin.Id
	return model.DB.Transaction(func(tx *gorm.DB) error {
		if err := saveCheckinState(tx, prepared.State); err != nil {
			return err
		}
		result := tx.Model(&CheckinExt{}).
			Where("checkin_id = ? AND recovery_state = ?", checkinId, CheckinRecoveryCredited).
			Update("recovery_state", "")
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("checkin finalize: recovery state commit failed")
		}
		return nil
	})
}

func cleanupUncreditedCheckin(prepared *preparedCheckin) {
	if prepared == nil || prepared.Outcome == nil || prepared.Outcome.Checkin == nil {
		return
	}
	userId := prepared.Outcome.Checkin.UserId
	checkinId := prepared.Outcome.Checkin.Id
	cleanupErr := errors.Join(
		rollbackCheckinMilestoneRewardByID(model.DB, prepared.MilestoneID, userId),
		rollbackCheckinMakeupCardLedgers(model.DB, prepared.MakeupLedgerIDs, userId),
	)
	if cleanupErr == nil {
		cleanupErr = model.DB.Where("id = ? AND user_id = ?", checkinId, userId).Delete(&model.Checkin{}).Error
	}
	if cleanupErr == nil {
		cleanupErr = model.DB.Where("checkin_id = ?", checkinId).Delete(&CheckinExt{}).Error
	}
	if cleanupErr != nil {
		common.SysError(common.LogText("checkin: uncredited cleanup incomplete: userId=%d checkinId=%d err=%s",
			userId, checkinId, cleanupErr.Error()))
		_ = model.DB.Model(&CheckinExt{}).Where("checkin_id = ?", checkinId).
			Updates(map[string]any{"cleanup_pending": true, "updated_at": checkinNow().Unix()}).Error
	}
}

func prepareCheckinOutcome(
	db *gorm.DB,
	userId int,
	setting CheckinSetting,
	now time.Time,
	lockUser bool,
) (*CheckinOutcome, *CheckinState, int, error) {
	eligibility, todayConsumedQuota, err := computeCheckinEligibility(db, userId, setting, now, lockUser)
	if err != nil {
		return nil, nil, 0, err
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
	softPityMissCountBefore := max(state.PityMissCount, 0)
	softPityProbability := GetCheckinSoftPityProbability(setting, softPityMissCountBefore)
	softPityHit, err := rollSoftPityHit(softPityProbability)
	if err != nil {
		return nil, nil, 0, errors.New("Check-in failed: soft pity roll error")
	}
	quotaAwarded, err := generateCheckinReward(setting, eligibility, todayConsumedQuota, softPityHit)
	if err != nil {
		return nil, nil, 0, errors.New("Check-in failed: reward generation error")
	}
	checkinDate := now.Format("2006-01-02")
	checkin := &model.Checkin{
		UserId: userId, CheckinDate: checkinDate, QuotaAwarded: quotaAwarded, CreatedAt: now.Unix(),
	}
	ext := &CheckinExt{
		UserId: userId, CheckinDate: checkinDate, CheckinTier: eligibility.CurrentTier,
		TodayConsumedQuota: todayConsumedQuota, SoftPityHit: softPityHit,
		SoftPityMissCountBefore: softPityMissCountBefore,
		SoftPityProbabilityBps:  probabilityToBps(softPityProbability),
	}
	milestoneSummary, err := buildMilestoneRewardCandidate(db, userId, setting, nextStreakDays, now)
	if err != nil {
		return nil, nil, 0, err
	}
	wheelUnlockedJustNow := advanceCheckinState(state, checkinDate, nextStreakDays, softPityHit, softPityMissCountBefore, now)
	totalGranted := quotaAwarded
	if milestoneSummary != nil {
		totalGranted += milestoneSummary.RewardQuota
	}
	outcome := &CheckinOutcome{
		Checkin: checkin, Ext: ext, MilestoneReward: milestoneSummary,
		CurrentStreakDays: nextStreakDays, WheelUnlocked: state.WheelUnlocked,
		WheelUnlockedJustNow: wheelUnlockedJustNow, SoftPityMissCount: state.PityMissCount,
		SoftPityNextProbability: GetCheckinSoftPityProbability(setting, state.PityMissCount),
	}
	return outcome, state, totalGranted, nil
}

func computeCheckinEligibility(db *gorm.DB, userId int, setting CheckinSetting, now time.Time, lockUser bool) (CheckinEligibility, int, error) {
	userQuota, err := getUserQuotaForCheckin(db, userId, lockUser)
	if err != nil {
		return CheckinEligibility{}, 0, err
	}
	todayConsumedQuota, err := getUserTodayConsumedQuota(db, now, userId)
	if err != nil {
		return CheckinEligibility{}, 0, err
	}
	_, eligibility := buildUserCheckinEligibility(todayConsumedQuota, setting)
	eligibility.CurrentQuota = userQuota
	eligibility.TodayConsumedQuota = todayConsumedQuota
	eligibility.CurrentEligibilityQuota = todayConsumedQuota
	if !eligibility.CanCheckin {
		return eligibility, todayConsumedQuota, errors.New(eligibility.LockReason)
	}
	if _, _, err := applyWeeklyRewardCapConstraint(db, userId, now, setting, &eligibility); err != nil {
		return eligibility, todayConsumedQuota, errors.New("Check-in failed: weekly reward cap calculation error")
	}
	if !eligibility.CanCheckin {
		return eligibility, todayConsumedQuota, errors.New(eligibility.LockReason)
	}
	if _, _, _, err := applyDailyRewardBudgetConstraint(db, now, setting, &eligibility); err != nil {
		return eligibility, todayConsumedQuota, errors.New("Check-in failed: daily reward budget calculation error")
	}
	if !eligibility.CanCheckin {
		return eligibility, todayConsumedQuota, errors.New(eligibility.LockReason)
	}
	return eligibility, todayConsumedQuota, nil
}

func generateCheckinReward(setting CheckinSetting, eligibility CheckinEligibility, todayConsumedQuota int, softPityHit bool) (int, error) {
	quotaAwarded := eligibility.RewardMaxQuota
	selectedPolicy, _ := findCheckinTierPolicy(setting, eligibility.CurrentTier)
	selectedPolicy = applyRewardUpperBoundToPolicy(selectedPolicy, eligibility.RewardMaxQuota)
	if selectedPolicy.RewardMode == CheckinRewardModeConsumeRate {
		return calculateConsumeRateReward(todayConsumedQuota, selectedPolicy, softPityHit)
	}
	if softPityHit {
		return quotaAwarded, nil
	}
	rewardBands := GetRewardBandsByTier(setting, eligibility.CurrentTier)
	return generateNormalCheckinQuotaAward(
		eligibility.RewardMinQuota, eligibility.RewardMaxQuota, rewardBands,
		len(setting.SoftPityProbabilities) > 0,
	)
}

func buildMilestoneRewardCandidate(db *gorm.DB, userId int, setting CheckinSetting, nextStreakDays int, now time.Time) (*CheckinMilestoneRewardSummary, error) {
	milestoneReward, ok := GetCheckinMilestoneReward(setting, nextStreakDays)
	if !ok {
		return nil, nil
	}
	startDate, endDate, startTimestamp, endTimestamp := getMilestonePeriodRange(now, nextStreakDays)
	var existing int64
	if err := db.Model(&CheckinMilestoneRewardRecord{}).
		Where("user_id = ? AND milestone_days = ? AND period_end_date = ?", userId, milestoneReward.Days, endDate).
		Count(&existing).Error; err != nil {
		return nil, err
	}
	if existing > 0 {
		return nil, nil
	}
	consumedQuota, err := sumUserNetConsumedQuota(db, userId, startTimestamp, endTimestamp)
	if err != nil {
		return nil, err
	}
	record := &CheckinMilestoneRewardRecord{
		UserId: userId, MilestoneDays: milestoneReward.Days,
		PeriodStartDate: startDate, PeriodEndDate: endDate,
		ConsumedQuota: consumedQuota, RewardRatio: milestoneReward.RewardRatio,
		RewardQuota: calculateMilestoneRewardQuota(consumedQuota, milestoneReward.RewardRatio, milestoneReward.RewardCapQuota),
		CreatedAt:   now.Unix(),
	}
	summary := milestoneSummaryFromRecord(record)
	return &summary, nil
}

func advanceCheckinState(state *CheckinState, checkinDate string, nextStreakDays int, softPityHit bool, missBefore int, now time.Time) bool {
	wheelUnlockedJustNow := false
	wheelDays := wheelUnlockStreakDays()
	if !state.WheelUnlocked && wheelDays > 0 && nextStreakDays >= wheelDays {
		state.WheelUnlocked = true
		state.WheelUnlockedAt = now.Unix()
		wheelUnlockedJustNow = true
	}
	state.LastCheckinDate = checkinDate
	state.CurrentStreakDays = nextStreakDays
	state.MaxStreakDays = max(state.MaxStreakDays, nextStreakDays)
	if softPityHit {
		state.PityMissCount = 0
	} else {
		state.PityMissCount = missBefore + 1
	}
	state.UpdatedAt = now.Unix()
	if state.CreatedAt == 0 {
		state.CreatedAt = state.UpdatedAt
	}
	return wheelUnlockedJustNow
}

func getUserCheckinRecords(db *gorm.DB, userId int, startDate, endDate string) ([]CheckinRecord, error) {
	var checkins []model.Checkin
	if err := db.Where("user_id = ? AND checkin_date >= ? AND checkin_date <= ?", userId, startDate, endDate).
		Order("checkin_date DESC").Find(&checkins).Error; err != nil {
		return nil, err
	}
	records := make([]CheckinRecord, len(checkins))
	if len(checkins) == 0 {
		return records, nil
	}
	ids := make([]int, 0, len(checkins))
	for i := range checkins {
		ids = append(ids, checkins[i].Id)
	}
	var exts []CheckinExt
	if err := db.Where("checkin_id IN ?", ids).Find(&exts).Error; err != nil {
		return nil, err
	}
	extByID := make(map[int]CheckinExt, len(exts))
	for i := range exts {
		extByID[exts[i].CheckinId] = exts[i]
	}
	for i := range checkins {
		ext := extByID[checkins[i].Id]
		tier := ext.CheckinTier
		if tier == "" {
			tier = CheckinTierBasic
		}
		records[i] = CheckinRecord{
			CheckinDate: checkins[i].CheckinDate, QuotaAwarded: checkins[i].QuotaAwarded,
			CheckinTier: tier, TodayConsumedQuota: ext.TodayConsumedQuota, IsMakeup: ext.IsMakeup,
			SoftPityHit: ext.SoftPityHit, SoftPityMissCountBefore: ext.SoftPityMissCountBefore,
			SoftPityProbabilityBps: ext.SoftPityProbabilityBps,
		}
	}
	return records, nil
}

func GetUserCheckinRecords(userId int, startDate, endDate string) ([]CheckinRecord, error) {
	if model.DB == nil {
		return nil, errors.New("database is not initialized")
	}
	return getUserCheckinRecords(model.DB, userId, startDate, endDate)
}

type checkinRewardSummary struct {
	weeklyAwarded   int
	weeklyRemaining int
	dailyBudget     int
	dailyAwarded    int
	dailyRemaining  int
	weekStartDate   string
	weekEndDate     string
}

func computeCheckinRewardSummary(userId int, now time.Time, setting CheckinSetting) (checkinRewardSummary, error) {
	var summary checkinRewardSummary
	summary.weekStartDate, summary.weekEndDate = getWeekDateRange(now)
	weeklyAwarded, err := getUserAwardedQuotaByDateRange(model.DB, userId, summary.weekStartDate, summary.weekEndDate)
	if err != nil {
		return summary, err
	}
	summary.weeklyAwarded = weeklyAwarded
	if setting.WeeklyRewardCapQuota > 0 {
		summary.weeklyRemaining = max(setting.WeeklyRewardCapQuota-weeklyAwarded, 0)
	}
	dayStart, dayEnd := getDayTimeRange(now)
	if summary.dailyBudget, err = calculateDailyRewardBudgetQuota(model.DB, now, setting.DailyRewardBudgetRatio); err != nil {
		return summary, err
	}
	if summary.dailyAwarded, err = getSiteCheckinAwardedQuotaByTimeRange(model.DB, dayStart, dayEnd); err != nil {
		return summary, err
	}
	if setting.DailyRewardBudgetRatio > 0 {
		summary.dailyRemaining = max(summary.dailyBudget-summary.dailyAwarded, 0)
	}
	return summary, nil
}

// GetUserCheckinStats 获取用户签到统计信息（字段与旧版一致）
func GetUserCheckinStats(userId int, month string) (map[string]any, error) {
	if model.DB == nil {
		return nil, errors.New("database is not initialized")
	}
	now := checkinNow()
	monthDate, err := time.ParseInLocation("2006-01", month, now.Location())
	if err != nil {
		return nil, errors.New("Invalid month format, expected YYYY-MM")
	}
	startDate := monthDate.Format("2006-01-02")
	endDate := monthDate.AddDate(0, 1, -1).Format("2006-01-02")
	records, err := getUserCheckinRecords(model.DB, userId, startDate, endDate)
	if err != nil {
		return nil, err
	}
	hasCheckedToday, err := hasCheckedInDate(model.DB, userId, now.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	var totalCheckins, totalDailyQuota int64
	if err := model.DB.Model(&model.Checkin{}).Where("user_id = ?", userId).Count(&totalCheckins).Error; err != nil {
		return nil, err
	}
	if err := model.DB.Model(&model.Checkin{}).Where("user_id = ?", userId).
		Select("COALESCE(SUM(quota_awarded), 0)").Scan(&totalDailyQuota).Error; err != nil {
		return nil, err
	}
	totalMilestoneQuota, err := getUserTotalMilestoneRewardQuota(model.DB, userId)
	if err != nil {
		return nil, err
	}
	progress, err := GetUserCheckinProgress(userId)
	if err != nil {
		return nil, err
	}
	setting := GetNormalizedCheckinSetting()
	summary, err := computeCheckinRewardSummary(userId, now, setting)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"total_quota":                   totalDailyQuota + int64(totalMilestoneQuota),
		"total_daily_quota":             totalDailyQuota,
		"total_milestone_quota":         totalMilestoneQuota,
		"total_checkins":                totalCheckins,
		"checkin_count":                 len(records),
		"checked_in_today":              hasCheckedToday,
		"records":                       records,
		"weekly_quota_awarded":          summary.weeklyAwarded,
		"weekly_reward_cap_quota":       setting.WeeklyRewardCapQuota,
		"weekly_reward_remaining_quota": summary.weeklyRemaining,
		"daily_reward_budget_ratio":     setting.DailyRewardBudgetRatio,
		"daily_reward_budget_quota":     summary.dailyBudget,
		"daily_reward_awarded_quota":    summary.dailyAwarded,
		"daily_reward_remaining_quota":  summary.dailyRemaining,
		"week_start_date":               summary.weekStartDate,
		"week_end_date":                 summary.weekEndDate,
		"current_streak_days":           progress.CurrentStreakDays,
		"max_streak_days":               progress.MaxStreakDays,
		"wheel_unlocked":                progress.WheelUnlocked,
		"wheel_unlock_streak_days":      progress.WheelUnlockStreakDays,
	}, nil
}

func recordSystemLog(userId int, content *common.Message) {
	if model.LOG_DB == nil || content == nil {
		return
	}
	model.RecordLog(userId, model.LogTypeSystem, content)
}
