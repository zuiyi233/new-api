package model

import (
	"math"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func createPurchaseLockTestPlan(t *testing.T, maxPurchase int) *SubscriptionPlan {
	t.Helper()
	plan := &SubscriptionPlan{
		Title:              "purchase-lock-plan",
		PriceAmount:        9.99,
		Currency:           "USD",
		DurationUnit:       SubscriptionDurationMonth,
		DurationValue:      1,
		Enabled:            true,
		MaxPurchasePerUser: maxPurchase,
		TotalAmount:        1000,
	}
	require.NoError(t, DB.Create(plan).Error)
	return plan
}

// setupPurchaseLockTestDB 替换为 shared-cache 内存 SQLite + 扩大连接池：
// CompleteSubscriptionOrder 事务内会经全局 DB 读取（GetDBTimestamp/RecordLog 等既有结构），
// TestMain 的 `:memory:` 单连接池会死锁且多连接时各连各自独立库（表丢失）。
// shared-cache 保证多连接共享同一数据库。
func setupPurchaseLockTestDB(t *testing.T) {
	t.Helper()
	originalDB := DB
	originalLogDB := LOG_DB
	originalMainDBType := common.MainDatabaseType()
	originalLogDBType := common.LogDatabaseType()
	db, err := gorm.Open(sqlite.Open("file:subscription-purchase-lock?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&User{}, &TopUp{}, &Log{}, &SubscriptionPlan{}, &SubscriptionOrder{}, &UserSubscription{},
	))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(8)
	DB = db
	LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		_ = sqlDB.Close()
		DB = originalDB
		LOG_DB = originalLogDB
		common.SetDatabaseTypes(originalMainDBType, originalLogDBType)
	})
}

func countUserSubscription(t *testing.T, userId int, planId int) int {
	t.Helper()
	var count int64
	require.NoError(t, DB.Model(&UserSubscription{}).
		Where("user_id = ? AND plan_id = ?", userId, planId).
		Count(&count).Error)
	return int(count)
}

func countTopUpByTradeNo(t *testing.T, tradeNo string) int {
	t.Helper()
	var count int64
	require.NoError(t, DB.Model(&TopUp{}).Where("trade_no = ?", tradeNo).Count(&count).Error)
	return int(count)
}

func countSuccessSubscriptionOrders(t *testing.T, tradeNos []string) int {
	t.Helper()
	var count int64
	require.NoError(t, DB.Model(&SubscriptionOrder{}).
		Where("trade_no IN ? AND status = ?", tradeNos, common.TopUpStatusSuccess).
		Count(&count).Error)
	return int(count)
}

// TestCompleteSubscriptionOrderConcurrentPurchaseOnce 同一用户并发购买同一限量套餐：
// user-row lock 使 MaxPurchasePerUser 计数检查串行化，最终只成功一次。
func TestCompleteSubscriptionOrderConcurrentPurchaseOnce(t *testing.T) {
	truncateTables(t)
	setupPurchaseLockTestDB(t)

	insertUserForPaymentGuardTest(t, 8001, 1000000)
	plan := createPurchaseLockTestPlan(t, 1)
	insertSubscriptionOrderForPaymentGuardTest(t, "LOCK-A1", 8001, plan.Id, PaymentProviderStripe)
	insertSubscriptionOrderForPaymentGuardTest(t, "LOCK-A2", 8001, plan.Id, PaymentProviderStripe)

	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, tradeNo := range []string{"LOCK-A1", "LOCK-A2"} {
		wg.Add(1)
		go func(idx int, tradeNo string) {
			defer wg.Done()
			errs[idx] = CompleteSubscriptionOrder(tradeNo, "", PaymentProviderStripe, "card")
		}(i, tradeNo)
	}
	wg.Wait()

	assert.Equal(t, 1, countUserSubscription(t, 8001, plan.Id), "concurrent purchases must succeed exactly once")
	assert.Equal(t, 1, countSuccessSubscriptionOrders(t, []string{"LOCK-A1", "LOCK-A2"}))
	succeeded := 0
	failed := 0
	for _, err := range errs {
		if err == nil {
			succeeded++
		} else {
			failed++
		}
	}
	assert.Equal(t, 1, succeeded)
	assert.Equal(t, 1, failed)
}

// TestCompleteSubscriptionOrderSequentialPurchaseLimit 顺序购买同一限量套餐：
// 第二次购买必须被 MaxPurchasePerUser 计数检查拒绝（确定性错误消息）。
func TestCompleteSubscriptionOrderSequentialPurchaseLimit(t *testing.T) {
	setupPurchaseLockTestDB(t)

	insertUserForPaymentGuardTest(t, 8004, 1000000)
	plan := createPurchaseLockTestPlan(t, 1)
	insertSubscriptionOrderForPaymentGuardTest(t, "LOCK-S1", 8004, plan.Id, PaymentProviderStripe)
	insertSubscriptionOrderForPaymentGuardTest(t, "LOCK-S2", 8004, plan.Id, PaymentProviderStripe)

	require.NoError(t, CompleteSubscriptionOrder("LOCK-S1", "", PaymentProviderStripe, "card"))
	err := CompleteSubscriptionOrder("LOCK-S2", "", PaymentProviderStripe, "card")
	require.Error(t, err)
	assert.ErrorContains(t, err, "购买上限")
	assert.Equal(t, 1, countUserSubscription(t, 8004, plan.Id))
}

// TestAdminBindSubscriptionConcurrentPurchaseOnce 管理员并发绑定同一限量套餐：只成功一次。
func TestAdminBindSubscriptionConcurrentPurchaseOnce(t *testing.T) {
	truncateTables(t)
	setupPurchaseLockTestDB(t)

	insertUserForPaymentGuardTest(t, 8002, 0)
	plan := createPurchaseLockTestPlan(t, 1)

	messages := make([]string, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			messages[idx], errs[idx] = AdminBindSubscription(8002, plan.Id, "concurrent-test")
		}(i)
	}
	wg.Wait()

	assert.Equal(t, 1, countUserSubscription(t, 8002, plan.Id), "concurrent admin binds must succeed exactly once")
	succeeded := 0
	for _, err := range errs {
		if err == nil {
			succeeded++
		}
	}
	assert.Equal(t, 1, succeeded)
}

// TestCompleteSubscriptionOrderExistingReceiptIdempotent 已存在 receipt（订单已成功）
// 的重复回调幂等：不重复创建订阅/充值记录。
func TestCompleteSubscriptionOrderExistingReceiptIdempotent(t *testing.T) {
	truncateTables(t)
	setupPurchaseLockTestDB(t)

	insertUserForPaymentGuardTest(t, 8003, 1000000)
	plan := createPurchaseLockTestPlan(t, 0)
	insertSubscriptionOrderForPaymentGuardTest(t, "LOCK-R1", 8003, plan.Id, PaymentProviderStripe)

	require.NoError(t, CompleteSubscriptionOrder("LOCK-R1", "", PaymentProviderStripe, "card"))
	require.NoError(t, CompleteSubscriptionOrder("LOCK-R1", "", PaymentProviderStripe, "card"))

	assert.Equal(t, 1, countUserSubscription(t, 8003, plan.Id), "repeat completion must not create a second subscription")
	assert.Equal(t, 1, countTopUpByTradeNo(t, "LOCK-R1"), "repeat completion must not create a second topup receipt")
	assert.Equal(t, 1, countSuccessSubscriptionOrders(t, []string{"LOCK-R1"}))
}

// TestCalcSubscriptionBalanceQuotaConversion 订阅余额购买额度转换：
// rounding（Ceil）、饱和、非正值与 MaxQuota 边界。
func TestCalcSubscriptionBalanceQuotaConversion(t *testing.T) {
	saveRestoreQuotaPerUnit(t)
	common.QuotaPerUnit = 500000

	t.Run("zero and rounding", func(t *testing.T) {
		quota, err := calcSubscriptionBalanceQuota(0)
		require.NoError(t, err)
		assert.Zero(t, quota)

		quota, err = calcSubscriptionBalanceQuota(9.99)
		require.NoError(t, err)
		assert.Equal(t, 4995000, quota, "9.99 * 500000 向上取整")

		quota, err = calcSubscriptionBalanceQuota(0.000001)
		require.NoError(t, err)
		assert.Equal(t, 1, quota, "0.000001 * 500000 = 0.5 向上取整为 1")
	})

	t.Run("non-finite and negative", func(t *testing.T) {
		_, err := calcSubscriptionBalanceQuota(math.NaN())
		require.Error(t, err)

		_, err = calcSubscriptionBalanceQuota(math.Inf(1))
		require.Error(t, err)

		_, err = calcSubscriptionBalanceQuota(-1)
		require.Error(t, err)
	})

	t.Run("overflow rejection", func(t *testing.T) {
		_, err := calcSubscriptionBalanceQuota(4295.0)
		require.Error(t, err, "4295 * 500000 超出 int32 上限必须拒绝")
	})

	t.Run("invalid quota per unit", func(t *testing.T) {
		common.QuotaPerUnit = math.NaN()
		_, err := calcSubscriptionBalanceQuota(10)
		require.Error(t, err)

		common.QuotaPerUnit = math.Inf(1)
		_, err = calcSubscriptionBalanceQuota(10)
		require.Error(t, err)

		common.QuotaPerUnit = 0
		_, err = calcSubscriptionBalanceQuota(10)
		require.Error(t, err)

		common.QuotaPerUnit = -1
		_, err = calcSubscriptionBalanceQuota(10)
		require.Error(t, err)
	})
}

// TestCalcSubscriptionBalanceQuotaMaxQuotaBoundary 以 QuotaPerUnit=1 精确验证
// MaxQuota 边界：MaxQuota-1 允许，MaxQuota/MaxQuota+1 拒绝（饱和不得产生额度）。
func TestCalcSubscriptionBalanceQuotaMaxQuotaBoundary(t *testing.T) {
	saveRestoreQuotaPerUnit(t)
	common.QuotaPerUnit = 1

	quota, err := calcSubscriptionBalanceQuota(float64(common.MaxQuota - 1))
	require.NoError(t, err)
	assert.Equal(t, common.MaxQuota-1, quota)

	_, err = calcSubscriptionBalanceQuota(float64(common.MaxQuota))
	require.Error(t, err)

	_, err = calcSubscriptionBalanceQuota(float64(common.MaxQuota) + 1)
	require.Error(t, err)
}
