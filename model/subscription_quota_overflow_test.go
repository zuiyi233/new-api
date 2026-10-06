package model

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupSubscriptionQuotaOverflowTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	originalDB := DB
	originalLogDB := LOG_DB
	originalMainDBType := common.MainDatabaseType()
	originalLogDBType := common.LogDatabaseType()
	originalGroupCol := commonGroupCol
	originalKeyCol := commonKeyCol
	originalTrueVal := commonTrueVal
	originalFalseVal := commonFalseVal
	originalLogGroupCol := logGroupCol
	originalLogKeyCol := logKeyCol

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(4)

	DB = db
	LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	initCol()
	t.Cleanup(func() {
		DB = originalDB
		LOG_DB = originalLogDB
		common.SetDatabaseTypes(originalMainDBType, originalLogDBType)
		commonGroupCol = originalGroupCol
		commonKeyCol = originalKeyCol
		commonTrueVal = originalTrueVal
		commonFalseVal = originalFalseVal
		logGroupCol = originalLogGroupCol
		logKeyCol = originalLogKeyCol
		_ = sqlDB.Close()
	})

	require.NoError(t, db.AutoMigrate(&User{}, &SubscriptionPlan{}, &SubscriptionOrder{}, &UserSubscription{}))
	return db
}

func withSubscriptionQuotaPerUnit(t *testing.T, quotaPerUnit float64) {
	t.Helper()
	original := common.QuotaPerUnit
	common.QuotaPerUnit = quotaPerUnit
	t.Cleanup(func() {
		common.QuotaPerUnit = original
	})
}

func TestSubscriptionQuotaConversionsPreserveRoundingSemantics(t *testing.T) {
	withSubscriptionQuotaPerUnit(t, 1000)

	charged, err := calcSubscriptionBalanceQuota(1.0001)
	require.NoError(t, err)
	assert.Equal(t, 1001, charged, "balance purchases must keep the existing ceiling behavior")

	gift, err := CalculateSubscriptionGiftQuota(&SubscriptionPlan{GiftQuotaAmount: 1.0009})
	require.NoError(t, err)
	assert.Equal(t, 1000, gift, "subscription gifts must keep the existing truncation behavior")

	charged, err = calcSubscriptionBalanceQuota(0.0001)
	require.NoError(t, err)
	assert.Equal(t, 1, charged, "a positive balance purchase must ceil to one quota unit")

	gift, err = CalculateSubscriptionGiftQuota(&SubscriptionPlan{GiftQuotaAmount: 0.0009})
	require.NoError(t, err)
	assert.Zero(t, gift, "a sub-quota gift must keep the existing truncation to zero")
}

func TestSubscriptionQuotaConversionsRejectInvalidAmounts(t *testing.T) {
	withSubscriptionQuotaPerUnit(t, 1000)

	for _, value := range []float64{-1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		_, err := calcSubscriptionBalanceQuota(value)
		assert.Error(t, err, "balance price %v must be rejected", value)

		_, err = CalculateSubscriptionGiftQuota(&SubscriptionPlan{GiftQuotaAmount: value})
		assert.Error(t, err, "gift amount %v must be rejected", value)
	}

	for _, quotaPerUnit := range []float64{0, -1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		common.QuotaPerUnit = quotaPerUnit
		_, err := calcSubscriptionBalanceQuota(1)
		assert.Error(t, err, "quota unit %v must be rejected for balance purchases", quotaPerUnit)
		_, err = CalculateSubscriptionGiftQuota(&SubscriptionPlan{GiftQuotaAmount: 1})
		assert.Error(t, err, "quota unit %v must be rejected for gifts", quotaPerUnit)
	}
}

func TestSubscriptionQuotaConversionsRejectInt32OverflowAndRespectBoundary(t *testing.T) {
	withSubscriptionQuotaPerUnit(t, 1)

	within, err := calcSubscriptionBalanceQuota(float64(common.MaxQuota - 1))
	require.NoError(t, err)
	assert.Equal(t, common.MaxQuota-1, within)

	_, err = calcSubscriptionBalanceQuota(float64(common.MaxQuota))
	assert.Error(t, err, "the checked helper treats the int32 maximum as a saturated boundary")

	_, err = calcSubscriptionBalanceQuota(float64(common.MaxQuota) + 1)
	assert.Error(t, err, "an oversized balance price must not wrap into a negative charge")

	withinGift, err := CalculateSubscriptionGiftQuota(&SubscriptionPlan{GiftQuotaAmount: float64(common.MaxQuota - 1)})
	require.NoError(t, err)
	assert.Equal(t, common.MaxQuota-1, withinGift)

	_, err = CalculateSubscriptionGiftQuota(&SubscriptionPlan{GiftQuotaAmount: float64(common.MaxQuota)})
	assert.Error(t, err, "the checked helper treats the int32 maximum as a saturated boundary")

	_, err = CalculateSubscriptionGiftQuota(&SubscriptionPlan{GiftQuotaAmount: float64(common.MaxQuota) + 1})
	assert.Error(t, err, "an oversized gift must not wrap into a negative grant")
}

func TestCreateUserSubscriptionFromPlanRejectsWalletQuotaOverflow(t *testing.T) {
	db := setupSubscriptionQuotaOverflowTestDB(t)
	withSubscriptionQuotaPerUnit(t, 1)

	boundaryUser := &User{
		Id:       8100,
		Username: "subscription-quota-boundary-ok-user",
		Status:   common.UserStatusEnabled,
		Quota:    common.MaxQuota - 1,
		AffCode:  "sub-quota-boundary-ok",
	}
	require.NoError(t, db.Create(boundaryUser).Error)

	boundaryPlan := &SubscriptionPlan{
		Id:               8103,
		Title:            "Quota Boundary Gift Allowed",
		PriceAmount:      0,
		GiftQuotaAmount:  1,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		Enabled:          true,
		QuotaResetPeriod: SubscriptionResetNever,
	}
	require.NoError(t, db.Create(boundaryPlan).Error)
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		_, err := CreateUserSubscriptionFromPlanTx(tx, boundaryUser.Id, boundaryPlan, "test")
		return err
	}))

	var boundaryUpdated User
	require.NoError(t, db.First(&boundaryUpdated, boundaryUser.Id).Error)
	assert.Equal(t, common.MaxQuota, boundaryUpdated.Quota)

	user := &User{
		Id:       8101,
		Username: "subscription-quota-boundary-user",
		Status:   common.UserStatusEnabled,
		Quota:    common.MaxQuota,
		AffCode:  "sub-quota-boundary-overflow",
	}
	require.NoError(t, db.Create(user).Error)

	plan := &SubscriptionPlan{
		Id:               8102,
		Title:            "Quota Boundary Gift",
		PriceAmount:      0,
		GiftQuotaAmount:  1,
		DurationUnit:     SubscriptionDurationMonth,
		DurationValue:    1,
		Enabled:          true,
		QuotaResetPeriod: SubscriptionResetNever,
	}
	require.NoError(t, db.Create(plan).Error)

	err := db.Transaction(func(tx *gorm.DB) error {
		_, createErr := CreateUserSubscriptionFromPlanTx(tx, user.Id, plan, "test")
		return createErr
	})
	require.Error(t, err)

	var updated User
	require.NoError(t, db.First(&updated, user.Id).Error)
	assert.Equal(t, common.MaxQuota, updated.Quota)

	var subscriptions int64
	require.NoError(t, db.Model(&UserSubscription{}).Where("user_id = ?", user.Id).Count(&subscriptions).Error)
	assert.Zero(t, subscriptions, "the subscription must roll back when the gift would overflow users.quota")
}

func TestPurchaseSubscriptionWithBalanceRejectsOversizedPriceBeforeCharging(t *testing.T) {
	db := setupSubscriptionQuotaOverflowTestDB(t)
	withSubscriptionQuotaPerUnit(t, 1)

	user := &User{
		Id:       8201,
		Username: "subscription-balance-boundary-user",
		Status:   common.UserStatusEnabled,
		Quota:    common.MaxQuota,
		AffCode:  "sub-balance-boundary-overflow",
	}
	require.NoError(t, db.Create(user).Error)

	plan := &SubscriptionPlan{
		Id:              8202,
		Title:           "Oversized Balance Plan",
		PriceAmount:     float64(common.MaxQuota) + 1,
		DurationUnit:    SubscriptionDurationMonth,
		DurationValue:   1,
		Enabled:         true,
		AllowBalancePay: common.GetPointer(true),
	}
	require.NoError(t, db.Create(plan).Error)

	err := PurchaseSubscriptionWithBalance(user.Id, plan.Id)
	require.Error(t, err)

	var updated User
	require.NoError(t, db.First(&updated, user.Id).Error)
	assert.Equal(t, common.MaxQuota, updated.Quota, "an oversized price must not deduct wallet quota")

	var subscriptions int64
	require.NoError(t, db.Model(&UserSubscription{}).Where("user_id = ?", user.Id).Count(&subscriptions).Error)
	assert.Zero(t, subscriptions)

	var orders int64
	require.NoError(t, db.Model(&SubscriptionOrder{}).Where("user_id = ?", user.Id).Count(&orders).Error)
	assert.Zero(t, orders)
}

func TestPostConsumeSubscriptionDeltaProtectsInt64Boundaries(t *testing.T) {
	db := setupSubscriptionQuotaOverflowTestDB(t)

	subscription := &UserSubscription{
		Id:          8301,
		UserId:      8301,
		PlanId:      8301,
		AmountTotal: math.MaxInt64,
		AmountUsed:  math.MaxInt64 - 1,
		Status:      "active",
	}
	require.NoError(t, db.Create(subscription).Error)

	err := PostConsumeUserSubscriptionDelta(subscription.Id, 2)
	require.Error(t, err)

	var unchanged UserSubscription
	require.NoError(t, db.First(&unchanged, subscription.Id).Error)
	assert.Equal(t, int64(math.MaxInt64-1), unchanged.AmountUsed)

	require.NoError(t, PostConsumeUserSubscriptionDelta(subscription.Id, math.MinInt64))
	var refunded UserSubscription
	require.NoError(t, db.First(&refunded, subscription.Id).Error)
	assert.Zero(t, refunded.AmountUsed, "an oversized refund must clamp to zero without int64 underflow")
}
