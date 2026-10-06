package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 本文件覆盖 P1-A 的 group mutation fence 契约（subscription / subscription code
// 路径）：
//  1. users.group 的 DB 写入发生在事务内部时，fence+DEL 必须在事务提交前完成，
//     fence 失败拒绝整个事务（DB 不得写入、不得创建订阅/订单/兑换记录）；
//  2. 不再存在"事务提交后 best-effort 单字段 HSET Group"作为权限收敛手段；
//  3. Redis 关闭时订阅升级/兑换保持既有行为（不因 fence 返回错误）。

// setupSubscriptionGroupTestDB 与 setupPurchaseLockTestDB 相同的内存 SQLite
// shared-cache 模式，额外迁移订阅码表，覆盖 redeem 路径。
func setupSubscriptionGroupTestDB(t *testing.T) {
	t.Helper()
	originalDB := DB
	originalLogDB := LOG_DB
	originalMainDBType := common.MainDatabaseType()
	originalLogDBType := common.LogDatabaseType()
	db, err := gorm.Open(sqlite.Open("file:subscription-group-cache?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&User{}, &TopUp{}, &Log{}, &SubscriptionPlan{}, &SubscriptionOrder{}, &UserSubscription{},
		&SubscriptionCode{}, &SubscriptionCodeUsage{}, &UserProductEntitlement{},
	))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(8)
	DB = db
	LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	// 测试库每次重建后 plan 自增 id 会复用，而 getSubscriptionPlanByIdTx 有进程内
	// HybridCache（key 仅含 plan id）：先跑测试写入的旧 plan 若残留缓存，会让后续
	// 测试读错 plan（如 MaxPurchasePerUser 失效）。这里 Purge 清空，测试期间只
	// 信任当前库的 plan。
	_ = getSubscriptionPlanCache().Purge()
	t.Cleanup(func() {
		_ = sqlDB.Close()
		DB = originalDB
		LOG_DB = originalLogDB
		common.SetDatabaseTypes(originalMainDBType, originalLogDBType)
	})
}

func createGroupUpgradePlanForTest(t *testing.T, title string) *SubscriptionPlan {
	t.Helper()
	plan := &SubscriptionPlan{
		Title:         title,
		PriceAmount:   9.99,
		Currency:      "USD",
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
		Enabled:       true,
		TotalAmount:   1000,
		UpgradeGroup:  "vip",
	}
	require.NoError(t, DB.Create(plan).Error)
	// 测试结束失效本 plan 的进程内缓存：防止 plan id 复用 + 残留缓存污染后续测试。
	t.Cleanup(func() { InvalidateSubscriptionPlanCache(plan.Id) })
	return plan
}

// TestSubscriptionGroupUpgradeFenceFailFailsClosed 余额购买订阅升级 group：
// fence（SET+DEL）故障时整个事务被拒绝——users.group 不变、不创建订阅、不创建
// 订单；故障恢复后重试成功，且缓存保持删除（不残留旧 group 单字段 hash）。
func TestSubscriptionGroupUpgradeFenceFailFailsClosed(t *testing.T) {
	truncateTables(t)
	setupSubscriptionGroupTestDB(t)
	srv := setupMiniRedisEnv(t)
	saveRestoreQuotaPerUnit(t)
	common.QuotaPerUnit = 1

	insertUserWithGroupForTest(t, 7301, "default")
	plan := createGroupUpgradePlanForTest(t, "group-upgrade-plan")
	seedCompleteUserHashWithGroup(t, 7301, 1000, "default")

	srv.setFailCommand("SET", getUserCacheFenceKey(7301), "injected set failure")
	srv.setFailCommand("DEL", getUserCacheKey(7301), "injected del failure")

	err := PurchaseSubscriptionWithBalance(7301, plan.Id)
	require.Error(t, err, "fence 失败必须拒绝整个事务")
	assert.Equal(t, "default", loadUserForTest(t, 7301).Group, "DB group 不得变更")
	var subCount int64
	require.NoError(t, DB.Model(&UserSubscription{}).Where("user_id = ?", 7301).Count(&subCount).Error)
	assert.Zero(t, subCount, "不得创建订阅")
	var orderCount int64
	require.NoError(t, DB.Model(&SubscriptionOrder{}).Where("user_id = ?", 7301).Count(&orderCount).Error)
	assert.Zero(t, orderCount, "不得创建订单")

	// 故障恢复后重试成功：DB group 升级，缓存保持删除。
	srv.clearFailCommands()
	require.NoError(t, PurchaseSubscriptionWithBalance(7301, plan.Id))
	assert.Equal(t, "vip", loadUserForTest(t, 7301).Group)
	require.False(t, userCacheKeyExists(t, 7301), "mutation 后缓存保持删除，不得残留旧 group")
}

// TestCompleteSubscriptionOrderGroupFenceFailFailsClosed 支付回调完成订阅升级：
// fence 故障时订单保持 pending（整个事务回滚），重试成功。
func TestCompleteSubscriptionOrderGroupFenceFailFailsClosed(t *testing.T) {
	truncateTables(t)
	setupSubscriptionGroupTestDB(t)
	srv := setupMiniRedisEnv(t)

	insertUserWithGroupForTest(t, 7303, "default")
	plan := createGroupUpgradePlanForTest(t, "order-upgrade-plan")
	insertSubscriptionOrderForPaymentGuardTest(t, "GRP-FC-1", 7303, plan.Id, PaymentProviderStripe)
	seedCompleteUserHashWithGroup(t, 7303, 100, "default")

	srv.setFailCommand("SET", getUserCacheFenceKey(7303), "injected set failure")
	srv.setFailCommand("DEL", getUserCacheKey(7303), "injected del failure")

	err := CompleteSubscriptionOrder("GRP-FC-1", "", PaymentProviderStripe, "card")
	require.Error(t, err, "fence 失败必须拒绝整个事务")
	assert.Equal(t, "default", loadUserForTest(t, 7303).Group, "DB group 不得变更")
	var subCount int64
	require.NoError(t, DB.Model(&UserSubscription{}).Where("user_id = ?", 7303).Count(&subCount).Error)
	assert.Zero(t, subCount, "不得创建订阅")
	var topUpCount int64
	require.NoError(t, DB.Model(&TopUp{}).Where("trade_no = ?", "GRP-FC-1").Count(&topUpCount).Error)
	assert.Zero(t, topUpCount, "不得创建充值凭据")

	srv.clearFailCommands()
	require.NoError(t, CompleteSubscriptionOrder("GRP-FC-1", "", PaymentProviderStripe, "card"))
	assert.Equal(t, "vip", loadUserForTest(t, 7303).Group)
	require.False(t, userCacheKeyExists(t, 7303))
}

// TestSubscriptionCodeConsumeGroupFenceFailFailsClosed 订阅码兑换升级 group
// （service redeem 的底层 DB 写入路径）：fence 故障时整个兑换事务被拒绝——
// users.group 不变、不创建订阅、不记录 usage；故障恢复后兑换成功。
func TestSubscriptionCodeConsumeGroupFenceFailFailsClosed(t *testing.T) {
	truncateTables(t)
	setupSubscriptionGroupTestDB(t)
	srv := setupMiniRedisEnv(t)

	insertUserWithGroupForTest(t, 7304, "default")
	plan := createGroupUpgradePlanForTest(t, "code-upgrade-plan")
	code := &SubscriptionCode{
		Code:    "GRP-CODE-7304",
		Name:    "group-code",
		PlanId:  plan.Id,
		Status:  common.SubscriptionCodeStatusEnabled,
		MaxUses: 1,
	}
	require.NoError(t, DB.Create(code).Error)
	seedCompleteUserHashWithGroup(t, 7304, 100, "default")

	srv.setFailCommand("SET", getUserCacheFenceKey(7304), "injected set failure")
	srv.setFailCommand("DEL", getUserCacheKey(7304), "injected del failure")

	_, _, err := code.ConsumeForUser(7304, "127.0.0.1", "group-cache-test")
	require.Error(t, err, "fence 失败必须拒绝整个兑换事务")
	assert.Equal(t, "default", loadUserForTest(t, 7304).Group, "DB group 不得变更")
	var usageCount int64
	require.NoError(t, DB.Model(&SubscriptionCodeUsage{}).Where("user_id = ?", 7304).Count(&usageCount).Error)
	assert.Zero(t, usageCount, "不得记录兑换 usage")

	srv.clearFailCommands()
	sub, _, err := code.ConsumeForUser(7304, "127.0.0.1", "group-cache-test")
	require.NoError(t, err)
	require.NotNil(t, sub)
	assert.Equal(t, "vip", loadUserForTest(t, 7304).Group)
	require.False(t, userCacheKeyExists(t, 7304), "兑换后缓存保持删除，不得残留旧 group")
}

// TestSubscriptionGroupUpgradeRedisDisabledKeepsBehavior Redis 关闭时订阅升级
// 保持既有行为：fence 为 no-op，不返回错误，DB group 正常升级。
func TestSubscriptionGroupUpgradeRedisDisabledKeepsBehavior(t *testing.T) {
	truncateTables(t)
	setupSubscriptionGroupTestDB(t)

	oldRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = oldRedisEnabled })
	saveRestoreQuotaPerUnit(t)
	common.QuotaPerUnit = 1

	insertUserWithGroupForTest(t, 7302, "default")
	plan := createGroupUpgradePlanForTest(t, "no-redis-upgrade-plan")

	require.NoError(t, PurchaseSubscriptionWithBalance(7302, plan.Id))
	assert.Equal(t, "vip", loadUserForTest(t, 7302).Group, "Redis 关闭时订阅升级必须成功且无 fence 错误")
}
