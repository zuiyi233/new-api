package checkin

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

type CheckinMakeupStatus struct {
	Enabled         bool `json:"enabled"`
	AvailableCards  int  `json:"available_cards"`
	MaxBackfillDays int  `json:"max_backfill_days"`
}

func normalizeMakeupCardReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "admin_grant"
	}
	runes := []rune(reason)
	if len(runes) > 64 {
		return string(runes[:64])
	}
	return reason
}

func getUserMakeupCardBalance(db *gorm.DB, userId int) (int, error) {
	var total int64
	if err := db.Model(&CheckinMakeupCardLedger{}).
		Where("user_id = ?", userId).
		Select("COALESCE(SUM(delta), 0)").
		Scan(&total).Error; err != nil {
		return 0, err
	}
	if total < 0 {
		common.SysLog(fmt.Sprintf("negative makeup card balance detected: userId=%d, balance=%d", userId, total))
		return 0, nil
	}
	return int(total), nil
}

func GetUserMakeupCardBalance(userId int) (int, error) {
	if model.DB == nil {
		return 0, errors.New("database is not initialized")
	}
	return getUserMakeupCardBalance(model.DB, userId)
}

func validateCheckinMakeupLedgersOwnership(db *gorm.DB, ids []int64, userId int) error {
	if len(ids) == 0 {
		return nil
	}
	var existing []CheckinMakeupCardLedger
	if err := db.Where("id IN ?", ids).Find(&existing).Error; err != nil {
		return fmt.Errorf("checkin makeup card rollback lookup failed: ids=%v: %w", ids, err)
	}
	for i := range existing {
		if existing[i].UserId != userId {
			return fmt.Errorf("checkin makeup card rollback ownership mismatch: id=%d belongs to user %d, expected user %d",
				existing[i].Id, existing[i].UserId, userId)
		}
	}
	return nil
}

func rollbackCheckinMakeupCardLedgers(db *gorm.DB, ids []int64, userId int) error {
	if len(ids) == 0 {
		return nil
	}
	if err := validateCheckinMakeupLedgersOwnership(db, ids, userId); err != nil {
		return err
	}
	if err := db.Where("id IN ? AND user_id = ?", ids, userId).
		Delete(&CheckinMakeupCardLedger{}).Error; err != nil {
		return fmt.Errorf("checkin makeup card rollback failed: ids=%v: %w", ids, err)
	}
	return nil
}

// GrantUserMakeupCardsTx grants makeup cards inside the caller's transaction.
func GrantUserMakeupCardsTx(tx *gorm.DB, userId int, count int, reason string, date string, createdAt int64) error {
	if tx == nil {
		return errors.New("makeup card grant transaction is nil")
	}
	if userId <= 0 {
		return errors.New("invalid user id")
	}
	if count <= 0 {
		return errors.New("makeup card count must be greater than 0")
	}
	if createdAt <= 0 {
		createdAt = common.GetTimestamp()
	}
	if date == "" {
		date = time.Unix(createdAt, 0).Format("2006-01-02")
	}
	return tx.Create(&CheckinMakeupCardLedger{
		UserId:    userId,
		Delta:     count,
		Reason:    normalizeMakeupCardReason(reason),
		Date:      date,
		CreatedAt: createdAt,
	}).Error
}

func GrantUserMakeupCards(userId int, count int, reason string, date string, createdAt int64) error {
	if model.DB == nil {
		return errors.New("database is not initialized")
	}
	return GrantUserMakeupCardsTx(model.DB, userId, count, reason, date, createdAt)
}

func grantMakeupCardsForStreakMilestone(db *gorm.DB, userId int, setting CheckinSetting, streakDays int, now time.Time) ([]int64, error) {
	if !setting.MakeupEnabled || streakDays <= 0 {
		return nil, nil
	}
	var createdIDs []int64
	for _, rule := range setting.MakeupGrantRules {
		if rule.Days <= 0 || rule.Count <= 0 || streakDays != rule.Days {
			continue
		}
		reason := fmt.Sprintf("streak_milestone_%d", rule.Days)
		var count int64
		if err := db.Model(&CheckinMakeupCardLedger{}).
			Where("user_id = ? AND reason = ?", userId, reason).
			Count(&count).Error; err != nil {
			return createdIDs, err
		}
		if count > 0 {
			continue
		}
		ledger := &CheckinMakeupCardLedger{
			UserId:    userId,
			Delta:     rule.Count,
			Reason:    normalizeMakeupCardReason(reason),
			Date:      now.Format("2006-01-02"),
			CreatedAt: now.Unix(),
		}
		if err := db.Create(ledger).Error; err != nil {
			return createdIDs, err
		}
		createdIDs = append(createdIDs, int64(ledger.Id))
	}
	return createdIDs, nil
}

func GetUserCheckinMakeupStatus(userId int) (CheckinMakeupStatus, error) {
	setting := GetNormalizedCheckinSetting()
	if !setting.MakeupEnabled {
		return CheckinMakeupStatus{Enabled: false, MaxBackfillDays: setting.MakeupMaxBackfillDays}, nil
	}
	if model.DB == nil {
		return CheckinMakeupStatus{}, errors.New("database is not initialized")
	}
	balance, err := getUserMakeupCardBalance(model.DB, userId)
	if err != nil {
		return CheckinMakeupStatus{}, err
	}
	return CheckinMakeupStatus{
		Enabled:         true,
		AvailableCards:  balance,
		MaxBackfillDays: setting.MakeupMaxBackfillDays,
	}, nil
}

func validateMakeupDate(db *gorm.DB, userId int, targetDate, now time.Time, setting CheckinSetting) error {
	target := getDateOnly(targetDate)
	today := getDateOnly(now)
	if !target.Before(today) {
		return errors.New("makeup check-in is only available for past dates")
	}
	if setting.MakeupMaxBackfillDays > 0 && target.Before(today.AddDate(0, 0, -setting.MakeupMaxBackfillDays)) {
		return errors.New("makeup date exceeds the allowed backfill range")
	}
	exists, err := hasCheckedInDate(db, userId, target.Format("2006-01-02"))
	if err != nil {
		return err
	}
	if exists {
		return errors.New("already checked in on this date")
	}
	return nil
}

func UserMakeupCheckin(userId int, date string) (*CheckinOutcome, error) {
	if userId <= 0 {
		return nil, errors.New("invalid user id")
	}
	setting := GetNormalizedCheckinSetting()
	if !setting.Enabled {
		return nil, common.NewMessage("Check-in feature is not enabled")
	}
	if !setting.MakeupEnabled {
		return nil, common.NewMessage("Makeup check-in is not enabled")
	}
	now := checkinNow()
	targetDate, err := time.ParseInLocation("2006-01-02", date, now.Location())
	if err != nil {
		return nil, common.NewMessage("Invalid makeup date format")
	}
	if model.DB == nil {
		return nil, errors.New("database is not initialized")
	}
	lockRef := checkinUserMutexPool.lock(userId)
	defer checkinUserMutexPool.unlock(userId, lockRef)
	var outcome *CheckinOutcome
	err = model.DB.Transaction(func(tx *gorm.DB) error {
		prepared, txErr := prepareMakeupCheckinOutcome(tx, userId, targetDate, setting, now)
		if txErr != nil {
			return txErr
		}
		outcome = prepared
		return nil
	})
	if err != nil {
		return nil, err
	}
	return outcome, nil
}

func prepareMakeupCheckinOutcome(db *gorm.DB, userId int, targetDate time.Time, setting CheckinSetting, now time.Time) (*CheckinOutcome, error) {
	if err := validateMakeupDate(db, userId, targetDate, now, setting); err != nil {
		return nil, err
	}
	state, err := getUserCheckinState(db, userId, true)
	if err != nil {
		return nil, err
	}
	balance, err := getUserMakeupCardBalance(db, userId)
	if err != nil {
		return nil, err
	}
	if balance <= 0 {
		return nil, common.NewMessage("Insufficient makeup cards")
	}
	targetDateStr := getDateOnly(targetDate).Format("2006-01-02")
	if err := db.Create(&CheckinMakeupCardLedger{
		UserId: userId, Delta: -1, Reason: "use", Date: targetDateStr, CreatedAt: now.Unix(),
	}).Error; err != nil {
		return nil, common.NewMessage("Makeup check-in failed: failed to deduct makeup card")
	}
	checkin := &model.Checkin{
		UserId: userId, CheckinDate: targetDateStr, QuotaAwarded: 0, CreatedAt: now.Unix(),
	}
	if err := db.Create(checkin).Error; err != nil {
		if isDuplicateCheckinError(err) {
			return nil, common.NewMessage("Already checked in on this date")
		}
		return nil, common.NewMessage("Makeup check-in failed, please try again later")
	}
	ext := &CheckinExt{
		CheckinId: checkin.Id, UserId: userId, CheckinDate: targetDateStr,
		CheckinTier: CheckinTierBasic, IsMakeup: true, RecoveryState: "",
		CreatedAt: now.Unix(), UpdatedAt: now.Unix(),
	}
	if err := db.Create(ext).Error; err != nil {
		return nil, common.NewMessage("Makeup check-in failed, please try again later")
	}
	derived, err := deriveCheckinStateFromHistory(db, userId, now)
	if err != nil {
		return nil, common.NewMessage("Makeup check-in failed: failed to recalculate streak")
	}
	state.LastCheckinDate = derived.LastCheckinDate
	state.CurrentStreakDays = derived.CurrentStreakDays
	state.MaxStreakDays = derived.MaxStreakDays
	if derived.WheelUnlocked && !state.WheelUnlocked {
		state.WheelUnlocked = true
		state.WheelUnlockedAt = now.Unix()
	}
	state.UpdatedAt = now.Unix()
	if err := saveCheckinState(db, state); err != nil {
		return nil, common.NewMessage("Makeup check-in failed: failed to update check-in state")
	}
	return &CheckinOutcome{
		Checkin:                 checkin,
		Ext:                     ext,
		CurrentStreakDays:       state.CurrentStreakDays,
		WheelUnlocked:           state.WheelUnlocked,
		WheelUnlockedJustNow:    false,
		SoftPityMissCount:       state.PityMissCount,
		SoftPityNextProbability: GetCheckinSoftPityProbability(setting, state.PityMissCount),
	}, nil
}
