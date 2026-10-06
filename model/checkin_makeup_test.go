package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

func TestUserMakeupCheckinConsumesCardAndRestoresStreak(t *testing.T) {
	truncateTables(t)

	originalCheckin := *operation_setting.GetCheckinSetting()
	t.Cleanup(func() {
		*operation_setting.GetCheckinSetting() = originalCheckin
	})

	cfg := operation_setting.GetCheckinSetting()
	cfg.Enabled = true
	cfg.MakeupEnabled = true
	cfg.MakeupMaxBackfillDays = 30
	cfg.MakeupGrantIntervalDay = 0

	user := &User{
		Id:       23001,
		Username: "makeup_user",
		Password: "Passw0rd!",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		AffCode:  "makeup_user_aff",
	}
	require.NoError(t, DB.Create(user).Error)

	now := time.Now()
	insertCheckinRecordAt(t, user.Id, 1, "basic", now.AddDate(0, 0, -3))
	insertCheckinRecordAt(t, user.Id, 1, "basic", now.AddDate(0, 0, -1))
	require.NoError(t, DB.Create(&CheckinMakeupCardLedger{
		UserId:    user.Id,
		Delta:     1,
		Reason:    "test",
		Date:      now.Format("2006-01-02"),
		CreatedAt: now.Unix(),
	}).Error)

	targetDate := now.AddDate(0, 0, -2).Format("2006-01-02")
	outcome, err := UserMakeupCheckin(user.Id, targetDate)
	require.NoError(t, err)
	require.True(t, outcome.Checkin.IsMakeup)
	require.Equal(t, 0, outcome.Checkin.QuotaAwarded)

	status, err := GetUserCheckinMakeupStatus(user.Id)
	require.NoError(t, err)
	require.Equal(t, 0, status.AvailableCards)

	progress, err := GetUserCheckinProgress(user.Id)
	require.NoError(t, err)
	require.Equal(t, 3, progress.CurrentStreakDays)
}

func TestUserMakeupCheckinRequiresCard(t *testing.T) {
	truncateTables(t)

	originalCheckin := *operation_setting.GetCheckinSetting()
	t.Cleanup(func() {
		*operation_setting.GetCheckinSetting() = originalCheckin
	})

	cfg := operation_setting.GetCheckinSetting()
	cfg.Enabled = true
	cfg.MakeupEnabled = true
	cfg.MakeupMaxBackfillDays = 30

	user := &User{
		Id:       23002,
		Username: "makeup_no_card_user",
		Password: "Passw0rd!",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		AffCode:  "makeup_no_card_user_aff",
	}
	require.NoError(t, DB.Create(user).Error)

	_, err := UserMakeupCheckin(user.Id, time.Now().AddDate(0, 0, -1).Format("2006-01-02"))
	require.Error(t, err)
	require.Contains(t, err.Error(), "补签卡不足")
}

func TestGrantMakeupCardsForConfiguredStreakRule(t *testing.T) {
	truncateTables(t)

	setting := operation_setting.CheckinSetting{
		MakeupEnabled: true,
		MakeupGrantRules: []operation_setting.CheckinMakeupGrantRule{
			{Days: 20, Count: 1},
			{Days: 30, Count: 2},
		},
	}
	userId := 23003
	now := time.Now()

	_, err := grantMakeupCardsForStreakMilestone(DB, userId, setting, 20, now)
	require.NoError(t, err)
	balance, err := GetUserMakeupCardBalance(userId)
	require.NoError(t, err)
	require.Equal(t, 1, balance)

	_, err = grantMakeupCardsForStreakMilestone(DB, userId, setting, 20, now.Add(time.Hour))
	require.NoError(t, err)
	balance, err = GetUserMakeupCardBalance(userId)
	require.NoError(t, err)
	require.Equal(t, 1, balance)

	_, err = grantMakeupCardsForStreakMilestone(DB, userId, setting, 30, now.AddDate(0, 0, 10))
	require.NoError(t, err)
	balance, err = GetUserMakeupCardBalance(userId)
	require.NoError(t, err)
	require.Equal(t, 3, balance)
}

func TestRedeemMakeupCardRedemptionGrantsLedgerWithoutQuota(t *testing.T) {
	truncateTables(t)

	user := &User{
		Id:       23004,
		Username: "makeup_redemption_user",
		Password: "Passw0rd!",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		Quota:    123,
		AffCode:  "makeup_redemption_user_aff",
	}
	require.NoError(t, DB.Create(user).Error)

	redemption := &Redemption{
		UserId:      1,
		Key:         "MAKEUPCARDTESTCODE",
		Status:      common.RedemptionCodeStatusEnabled,
		Name:        "makeup cards",
		Quota:       3,
		BenefitType: RedemptionBenefitTypeMakeupCard,
		CreatedTime: common.GetTimestamp(),
	}
	require.NoError(t, redemption.Insert())

	quota, redeemed, err := RedeemWithDetail(redemption.Key, user.Id)
	require.NoError(t, err)
	require.Equal(t, 3, quota)
	require.Equal(t, RedemptionBenefitTypeMakeupCard, redeemed.BenefitType)

	balance, err := GetUserMakeupCardBalance(user.Id)
	require.NoError(t, err)
	require.Equal(t, 3, balance)

	var refreshed User
	require.NoError(t, DB.First(&refreshed, user.Id).Error)
	require.Equal(t, 123, refreshed.Quota)
}

func TestGrantUserMakeupCardsAddsLedger(t *testing.T) {
	truncateTables(t)

	require.NoError(t, GrantUserMakeupCards(23005, 5, "客服补偿", "", common.GetTimestamp()))
	balance, err := GetUserMakeupCardBalance(23005)
	require.NoError(t, err)
	require.Equal(t, 5, balance)
}
