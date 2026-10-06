// LOCAL-ONLY: checkin 签到补签卡逻辑（2026-09-10)
package model

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
)

type CheckinMakeupCardLedger struct {
	Id        int    `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId    int    `json:"user_id" gorm:"not null;index"`
	Delta     int    `json:"delta" gorm:"not null"`
	Reason    string `json:"reason" gorm:"type:varchar(64);not null"`
	Date      string `json:"date" gorm:"type:varchar(10);not null;default:''"`
	CreatedAt int64  `json:"created_at" gorm:"bigint;not null;default:0"`
}

func (CheckinMakeupCardLedger) TableName() string {
	return "checkin_makeup_card_ledgers"
}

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
	if len([]rune(reason)) > 64 {
		return string([]rune(reason)[:64])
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

// validateCheckinMakeupLedgersOwnership 全量校验补签卡 ledger 列表归属：全部
// 不存在的 ID = 幂等成功（已清理）；任一存在的 ledger 属于其他用户 = fail-closed
// 错误（调用方不得执行任何删除）。
func validateCheckinMakeupLedgersOwnership(ids []int64, userId int) error {
	if len(ids) == 0 {
		return nil
	}
	var existing []CheckinMakeupCardLedger
	if err := DB.Where("id IN ?", ids).Find(&existing).Error; err != nil {
		return fmt.Errorf("checkin makeup card rollback lookup failed: ids=%v: %w", ids, err)
	}
	for i := range existing {
		if existing[i].UserId != userId {
			return fmt.Errorf("checkin makeup card rollback ownership mismatch: id=%d belongs to user %d, expected user %d", existing[i].Id, existing[i].UserId, userId)
		}
	}
	return nil
}

// rollbackCheckinMakeupCardLedgers 精确删除本次签到发放的补签卡 ledger（按创建
// 时回填的 ID），绝不按 user+reason 批量删除历史发放。删除前先全量校验归属：
// 全部不存在的 ID = 幂等成功（已清理）；任一存在的 ledger 属于其他用户 =
// fail-closed 报错，且整个列表不删除任何记录（不允许先删自己的再发现他人的）；
// 全部验证通过后按 id + user_id 条件删除。
func rollbackCheckinMakeupCardLedgers(ids []int64, userId int) error {
	if len(ids) == 0 {
		return nil
	}
	if err := validateCheckinMakeupLedgersOwnership(ids, userId); err != nil {
		return err
	}
	if err := DB.Where("id IN ? AND user_id = ?", ids, userId).
		Delete(&CheckinMakeupCardLedger{}).Error; err != nil {
		return fmt.Errorf("checkin makeup card rollback failed: ids=%v: %w", ids, err)
	}
	return nil
}

func GetUserMakeupCardBalance(userId int) (int, error) {
	return getUserMakeupCardBalance(DB, userId)
}

func GrantUserMakeupCardsTx(tx *gorm.DB, userId int, count int, reason string, date string, createdAt int64) error {
	if userId <= 0 {
		return errors.New("无效的 user id")
	}
	if count <= 0 {
		return errors.New("补签卡数量必须大于 0")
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
	return GrantUserMakeupCardsTx(DB, userId, count, reason, date, createdAt)
}

// grantMakeupCardsForStreakMilestone 为达成 streak 里程碑发放补签卡（幂等：
// 同 reason 已有历史发放则跳过），并返回本次调用实际创建的 ledger ID 列表。
// 调用方必须持有该 ownership 才能做精确回滚（部分成功时只删本次创建的卡，
// 绝不误删该用户过去同 reason 的合法发放）。
func grantMakeupCardsForStreakMilestone(db *gorm.DB, userId int, setting operation_setting.CheckinSetting, streakDays int, now time.Time) ([]int64, error) {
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
	setting := operation_setting.GetNormalizedCheckinSetting()
	if !setting.MakeupEnabled {
		return CheckinMakeupStatus{Enabled: false, MaxBackfillDays: setting.MakeupMaxBackfillDays}, nil
	}
	balance, err := getUserMakeupCardBalance(DB, userId)
	if err != nil {
		return CheckinMakeupStatus{}, err
	}
	return CheckinMakeupStatus{
		Enabled:         true,
		AvailableCards:  balance,
		MaxBackfillDays: setting.MakeupMaxBackfillDays,
	}, nil
}

func validateMakeupDate(db *gorm.DB, userId int, targetDate time.Time, now time.Time, setting operation_setting.CheckinSetting) error {
	target := getDateOnly(targetDate)
	today := getDateOnly(now)
	if !target.Before(today) {
		return errors.New("只能补签今天之前的日期")
	}
	if setting.MakeupMaxBackfillDays > 0 && target.Before(today.AddDate(0, 0, -setting.MakeupMaxBackfillDays)) {
		return errors.New("补签日期已超过允许补签范围")
	}
	exists, err := hasCheckedInDate(db, userId, target.Format("2006-01-02"))
	if err != nil {
		return err
	}
	if exists {
		return errors.New("该日期已经签到")
	}
	return nil
}

func UserMakeupCheckin(userId int, date string) (*CheckinOutcome, error) {
	setting := operation_setting.GetNormalizedCheckinSetting()
	if !setting.Enabled {
		return nil, errors.New("签到功能未启用")
	}
	if !setting.MakeupEnabled {
		return nil, errors.New("补签功能未启用")
	}
	targetDate, err := time.ParseInLocation("2006-01-02", date, time.Now().Location())
	if err != nil {
		return nil, errors.New("补签日期格式错误")
	}
	if common.UsingSQLite {
		return userMakeupCheckinWithoutTransaction(userId, targetDate, setting, time.Now())
	}
	return userMakeupCheckinWithTransaction(userId, targetDate, setting, time.Now())
}

func userMakeupCheckinWithTransaction(userId int, targetDate time.Time, setting operation_setting.CheckinSetting, now time.Time) (*CheckinOutcome, error) {
	var outcome *CheckinOutcome
	err := DB.Transaction(func(tx *gorm.DB) error {
		prepared, err := prepareMakeupCheckinOutcome(tx, userId, targetDate, setting, now, true)
		if err != nil {
			return err
		}
		outcome = prepared
		return nil
	})
	return outcome, err
}

func userMakeupCheckinWithoutTransaction(userId int, targetDate time.Time, setting operation_setting.CheckinSetting, now time.Time) (*CheckinOutcome, error) {
	lockRef := checkinUserMutexPool.lock(userId)
	defer checkinUserMutexPool.unlock(userId, lockRef)
	return prepareMakeupCheckinOutcome(DB, userId, targetDate, setting, now, false)
}

func prepareMakeupCheckinOutcome(db *gorm.DB, userId int, targetDate time.Time, setting operation_setting.CheckinSetting, now time.Time, lockUser bool) (*CheckinOutcome, error) {
	if err := validateMakeupDate(db, userId, targetDate, now, setting); err != nil {
		return nil, err
	}
	state, err := getUserCheckinState(db, userId, lockUser)
	if err != nil {
		return nil, err
	}
	balance, err := getUserMakeupCardBalance(db, userId)
	if err != nil {
		return nil, err
	}
	if balance <= 0 {
		return nil, errors.New("补签卡不足")
	}
	targetDateStr := getDateOnly(targetDate).Format("2006-01-02")
	if err := db.Create(&CheckinMakeupCardLedger{
		UserId:    userId,
		Delta:     -1,
		Reason:    "use",
		Date:      targetDateStr,
		CreatedAt: now.Unix(),
	}).Error; err != nil {
		return nil, errors.New("补签失败：扣除补签卡出错")
	}
	checkin := &Checkin{
		UserId:             userId,
		CheckinDate:        targetDateStr,
		QuotaAwarded:       0,
		CheckinTier:        operation_setting.CheckinTierBasic,
		TodayConsumedQuota: 0,
		IsMakeup:           true,
		CreatedAt:          now.Unix(),
	}
	if err := db.Create(checkin).Error; err != nil {
		return nil, mapCheckinCreateError(err)
	}
	derived, err := deriveCheckinStateFromHistory(db, userId, now)
	if err != nil {
		return nil, errors.New("补签失败：重算连续签到失败")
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
		return nil, errors.New("补签失败：更新签到状态出错")
	}
	return &CheckinOutcome{
		Checkin:                 checkin,
		CurrentStreakDays:       state.CurrentStreakDays,
		WheelUnlocked:           state.WheelUnlocked,
		WheelUnlockedJustNow:    false,
		SoftPityMissCount:       state.PityMissCount,
		SoftPityNextProbability: operation_setting.GetCheckinSoftPityProbability(setting, state.PityMissCount),
	}, nil
}
