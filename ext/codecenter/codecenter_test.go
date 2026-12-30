package codecenter

import (
	"bytes"
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/checkin"
	"github.com/QuantumNous/new-api/ext/concurrency"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type testEnv struct {
	db *gorm.DB
}

func setupTestEnv(t *testing.T) *testEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevMainType, prevLogType := common.MainDatabaseType(), common.LogDatabaseType()
	prevHook := model.LocalRedeemExtraGrant
	prevRedis := common.RedisEnabled
	prevWriter := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = io.Discard
	common.RedisEnabled = false
	common.OptionMapRWMutex.Lock()
	prevSetting := setting
	setting = Setting{GiftQuotaScanIntervalSeconds: DefaultGiftQuotaScanIntervalSeconds, GiftQuotaScanBatchSize: DefaultGiftQuotaScanBatchSize}
	common.OptionMapRWMutex.Unlock()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "codecenter.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(4)
	require.NoError(t, db.Exec("PRAGMA journal_mode=WAL").Error)
	require.NoError(t, db.AutoMigrate(
		&model.User{}, &model.Redemption{}, &model.SubscriptionPlan{}, &model.UserSubscription{},
		&model.Log{}, &model.SystemTask{}, &model.SystemTaskLock{},
		&concurrency.UserConcurrencyGrant{}, &concurrency.UserConcurrencyOverride{}, &checkin.CheckinMakeupCardLedger{},
	))
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, model.PurgeSubscriptionPlanCache())
	require.NoError(t, Migrate(context.Background(), db))
	t.Cleanup(func() {
		model.DB, model.LOG_DB = prevDB, prevLogDB
		model.LocalRedeemExtraGrant = prevHook
		common.SetDatabaseTypes(prevMainType, prevLogType)
		common.RedisEnabled = prevRedis
		gin.DefaultErrorWriter = prevWriter
		common.OptionMapRWMutex.Lock()
		setting = prevSetting
		common.OptionMapRWMutex.Unlock()
		_ = model.PurgeSubscriptionPlanCache()
		_ = sqlDB.Close()
	})
	return &testEnv{db: db}
}

func createTestUser(t *testing.T, env *testEnv, name string, quota int) model.User {
	t.Helper()
	user := model.User{Username: name, Password: "password123", AffCode: "AFF" + name, Quota: quota, Role: 1, Status: 1, Group: "default"}
	require.NoError(t, env.db.Create(&user).Error)
	return user
}

func createTestPlan(t *testing.T, env *testEnv, title string) model.SubscriptionPlan {
	t.Helper()
	plan := model.SubscriptionPlan{Title: title, DurationUnit: model.SubscriptionDurationDay, DurationValue: 1, Enabled: true, TotalAmount: 1000}
	require.NoError(t, env.db.Create(&plan).Error)
	return plan
}

func createTestRedemption(t *testing.T, env *testEnv, key string, quota int, ext *ExtRedemption) *model.Redemption {
	t.Helper()
	redemption := &model.Redemption{UserId: 1, Key: key, Status: common.RedemptionCodeStatusEnabled, Name: "test", Quota: quota, CreatedTime: common.GetTimestamp()}
	require.NoError(t, env.db.Create(redemption).Error)
	if quota == 0 {
		require.NoError(t, env.db.Model(redemption).UpdateColumn("quota", 0).Error)
		redemption.Quota = 0
	}
	if ext != nil {
		ext.RedemptionId = redemption.Id
		now := common.GetTimestamp()
		ext.CreatedAt, ext.UpdatedAt = now, now
		if ext.BenefitType == "" {
			ext.BenefitType = RedemptionBenefitTypeQuota
		}
		require.NoError(t, env.db.Create(ext).Error)
	}
	return redemption
}

func createTestClaim(t *testing.T, env *testEnv, userId int, order string) *OrderClaim {
	t.Helper()
	claim, err := CreateOrderClaim(userId, &OrderClaim{
		SourcePlatform: "taobao", ExternalOrderNo: order, BuyerContact: "buyer@example.com", ClaimedProduct: "pro",
		ProofImages: []string{"https://example.com/1.png"},
	})
	require.NoError(t, err)
	return claim
}

func claimTestTask(t *testing.T, taskType string) *model.SystemTask {
	t.Helper()
	task, err := model.CreateSystemTask(taskType, nil, nil)
	require.NoError(t, err)
	claimed, ok, err := model.ClaimSystemTask(task.ID, taskType, "runner-1", common.GetTimestamp()+3600)
	require.NoError(t, err)
	require.True(t, ok)
	return claimed
}

func findRedemptionGrant(t *testing.T, env *testEnv, redemptionId int) concurrency.UserConcurrencyGrant {
	t.Helper()
	var grant concurrency.UserConcurrencyGrant
	require.NoError(t, env.db.Where("source_type = ? AND source_id = ?", concurrency.SourceRedemption, redemptionId).First(&grant).Error)
	return grant
}

func runGiftQuotaTask(t *testing.T, handler *giftQuotaHandler, wantStatus model.SystemTaskStatus) GiftQuotaResult {
	t.Helper()
	task := claimTestTask(t, GiftQuotaTaskType)
	handler.Run(context.Background(), task, "runner-1")
	finished, err := model.GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	assert.Equal(t, wantStatus, finished.Status)
	var result GiftQuotaResult
	require.NoError(t, common.UnmarshalJsonStr(finished.Result, &result))
	return result
}

func performJSON(t *testing.T, method string, path string, body string, handler gin.HandlerFunc, params gin.Params, userId int) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	c.Params = params
	if userId > 0 {
		c.Set("id", userId)
	}
	handler(c)
	return w
}

func decodeResponse(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var payload map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &payload))
	return payload
}

func TestMigrateBackfillAndIdempotency(t *testing.T) {
	env := setupTestEnv(t)
	require.NoError(t, Migrate(context.Background(), env.db))
	require.NoError(t, Migrate(context.Background(), env.db))
	require.NoError(t, env.db.AutoMigrate(&legacyRedemptionRow{}))
	legacy := []legacyRedemptionRow{
		{Id: 101, Key: "LEGACY101", Name: "old1", Status: 1, Quota: 10, BenefitType: "concurrency_stack", ConcurrencyMode: "stack", ConcurrencyValue: 3, BenefitExpiresAt: 12345},
		{Id: 102, Key: "LEGACY102", Name: "old2", Status: 1, Quota: 20, BenefitType: "unknown_type", ConcurrencyValue: 0},
		{Id: 103, Key: "LEGACY103", Name: "old3", Status: 1, Quota: 30, BenefitType: "mixed", ConcurrencyMode: "override", ConcurrencyValue: 2},
	}
	require.NoError(t, env.db.Create(&legacy).Error)
	require.NoError(t, env.db.Create(&ExtRedemption{RedemptionId: 101, BenefitType: "quota", CreatedAt: 1, UpdatedAt: 1}).Error)
	require.NoError(t, env.db.Exec("ALTER TABLE subscription_plans ADD COLUMN gift_quota_amount decimal(10,6) NOT NULL DEFAULT 0").Error)
	plans := []model.SubscriptionPlan{
		{Title: "p1", DurationUnit: "day", DurationValue: 1, Enabled: true},
		{Title: "p2", DurationUnit: "day", DurationValue: 1, Enabled: true},
		{Title: "p3", DurationUnit: "day", DurationValue: 1, Enabled: true},
	}
	require.NoError(t, env.db.Create(&plans).Error)
	require.NoError(t, env.db.Exec("UPDATE subscription_plans SET gift_quota_amount = 1.5 WHERE id = ?", plans[0].Id).Error)
	require.NoError(t, env.db.Exec("UPDATE subscription_plans SET gift_quota_amount = 2.25 WHERE id = ?", plans[1].Id).Error)
	require.NoError(t, env.db.Create(&ExtSubscriptionPlan{PlanId: plans[0].Id, GiftQuotaAmount: 9.9, UpdatedAt: 1}).Error)

	require.NoError(t, Migrate(context.Background(), env.db))
	require.NoError(t, Migrate(context.Background(), env.db))

	var ext101, ext102, ext103 ExtRedemption
	require.NoError(t, env.db.First(&ext101, "redemption_id = ?", 101).Error)
	require.NoError(t, env.db.First(&ext102, "redemption_id = ?", 102).Error)
	require.NoError(t, env.db.First(&ext103, "redemption_id = ?", 103).Error)
	assert.Equal(t, "quota", ext101.BenefitType)
	assert.Equal(t, "quota", ext102.BenefitType)
	assert.Equal(t, "mixed", ext103.BenefitType)
	assert.Equal(t, "override", ext103.ConcurrencyMode)
	assert.Equal(t, 2, ext103.ConcurrencyValue)
	var planExt1, planExt2 ExtSubscriptionPlan
	require.NoError(t, env.db.First(&planExt1, "plan_id = ?", plans[0].Id).Error)
	require.NoError(t, env.db.First(&planExt2, "plan_id = ?", plans[1].Id).Error)
	assert.InDelta(t, 9.9, planExt1.GiftQuotaAmount, 0.0001)
	assert.InDelta(t, 2.25, planExt2.GiftQuotaAmount, 0.0001)
	var planExtCount int64
	require.NoError(t, env.db.Model(&ExtSubscriptionPlan{}).Where("plan_id = ?", plans[2].Id).Count(&planExtCount).Error)
	assert.Zero(t, planExtCount)
	assert.True(t, env.db.Migrator().HasColumn("redemptions", "benefit_type"))
	var legacy102 legacyRedemptionRow
	require.NoError(t, env.db.First(&legacy102, "id = ?", 102).Error)
	assert.Equal(t, "unknown_type", legacy102.BenefitType)
	red := createTestRedemption(t, env, "DEL-1", 5, &ExtRedemption{BenefitType: "mixed", ConcurrencyValue: 2})
	_, err := DeleteRedemptionWithExt(red.Id)
	require.NoError(t, err)
	var deleted model.Redemption
	assert.ErrorIs(t, env.db.First(&deleted, red.Id).Error, gorm.ErrRecordNotFound)
	var keptExt ExtRedemption
	require.NoError(t, env.db.First(&keptExt, "redemption_id = ?", red.Id).Error)
	assert.Equal(t, "mixed", keptExt.BenefitType)
}

type legacyRedemptionRow struct {
	Id               int `gorm:"primaryKey"`
	UserId           int
	Key              string `gorm:"type:char(32);uniqueIndex"`
	Status           int
	Name             string
	Quota            int
	CreatedTime      int64
	RedeemedTime     int64
	UsedUserId       int
	ExpiredTime      int64
	DeletedAt        gorm.DeletedAt `gorm:"index"`
	BenefitType      string         `gorm:"type:varchar(32);default:'quota';index"`
	ConcurrencyMode  string         `gorm:"type:varchar(16)"`
	ConcurrencyValue int
	BenefitExpiresAt int64
}

func (legacyRedemptionRow) TableName() string { return "redemptions" }

func TestRedeemHook(t *testing.T) {
	env := setupTestEnv(t)
	model.LocalRedeemExtraGrant = onRedeemExtraGrant
	now := common.GetTimestamp()
	user := createTestUser(t, env, "hookuser", 1000)
	createTestRedemption(t, env, "QUOTA-NOEXT", 50, nil)
	quota, err := model.Redeem("QUOTA-NOEXT", user.Id)
	require.NoError(t, err)
	assert.Equal(t, 50, quota)
	createTestRedemption(t, env, "QUOTA-EXT", 30, &ExtRedemption{BenefitType: "quota"})
	quota, err = model.Redeem("QUOTA-EXT", user.Id)
	require.NoError(t, err)
	assert.Equal(t, 30, quota)
	quota, err = model.Redeem("QUOTA-EXT", user.Id)
	assert.ErrorIs(t, err, model.ErrRedeemFailed)
	assert.Zero(t, quota)
	mixedRed := createTestRedemption(t, env, "MIXED-1", 20, &ExtRedemption{BenefitType: "mixed", ConcurrencyMode: "stack", ConcurrencyValue: 3, BenefitExpiresAt: now + 3600})
	quota, err = model.Redeem("MIXED-1", user.Id)
	require.NoError(t, err)
	assert.Equal(t, 20, quota)
	grant := findRedemptionGrant(t, env, mixedRed.Id)
	assert.Equal(t, 3, grant.Value)
	assert.Equal(t, concurrency.ModeStack, grant.Mode)
	assert.Equal(t, now+3600, grant.ExpiresAt)
	stackRed := createTestRedemption(t, env, "STACK-1", 10, &ExtRedemption{BenefitType: "concurrency_stack", ConcurrencyValue: 2, BenefitExpiresAt: now + 3600})
	quota, err = model.Redeem("STACK-1", user.Id)
	require.NoError(t, err)
	assert.Zero(t, quota)
	stackGrant := findRedemptionGrant(t, env, stackRed.Id)
	assert.Equal(t, 2, stackGrant.Value)
	assert.Equal(t, concurrency.ModeStack, stackGrant.Mode)
	overrideRed := createTestRedemption(t, env, "OVERRIDE-1", 5, &ExtRedemption{BenefitType: "concurrency_override", ConcurrencyValue: 4})
	_, err = model.Redeem("OVERRIDE-1", user.Id)
	require.NoError(t, err)
	overrideGrant := findRedemptionGrant(t, env, overrideRed.Id)
	assert.Equal(t, concurrency.ModeOverride, overrideGrant.Mode)
	assert.Equal(t, 4, overrideGrant.Value)
	var reloaded model.User
	require.NoError(t, env.db.First(&reloaded, user.Id).Error)
	assert.Equal(t, 1100, reloaded.Quota)
	zeroUser := createTestUser(t, env, "zerouser", 0)
	createTestRedemption(t, env, "ZERO-CONC", 0, &ExtRedemption{BenefitType: "concurrency_stack", ConcurrencyValue: 1})
	quota, err = model.Redeem("ZERO-CONC", zeroUser.Id)
	require.NoError(t, err)
	assert.Zero(t, quota)
	var zeroReloaded model.User
	require.NoError(t, env.db.First(&zeroReloaded, zeroUser.Id).Error)
	assert.Zero(t, zeroReloaded.Quota)
	idemRed := createTestRedemption(t, env, "IDEM-1", 0, &ExtRedemption{BenefitType: "concurrency_stack", ConcurrencyValue: 7})
	require.NoError(t, env.db.Create(&concurrency.UserConcurrencyGrant{UserId: user.Id, SourceType: concurrency.SourceRedemption, SourceId: idemRed.Id, Mode: concurrency.ModeStack, Value: 7, Status: concurrency.StatusActive, StartsAt: now}).Error)
	_, err = model.Redeem("IDEM-1", user.Id)
	require.NoError(t, err)
	var grantCount int64
	require.NoError(t, env.db.Model(&concurrency.UserConcurrencyGrant{}).Where("source_type = ? AND source_id = ?", concurrency.SourceRedemption, idemRed.Id).Count(&grantCount).Error)
	assert.Equal(t, int64(1), grantCount)
	createTestRedemption(t, env, "MAKEUP-1", 3, &ExtRedemption{BenefitType: "makeup_card"})
	_, err = model.Redeem("MAKEUP-1", user.Id)
	require.NoError(t, err)
	balance, err := checkin.GetUserMakeupCardBalance(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 3, balance)
	productZero := createTestRedemption(t, env, "PROD-ZERO", 0, &ExtRedemption{BenefitType: "product_entitlement"})
	_, err = model.Redeem("PROD-ZERO", user.Id)
	assert.ErrorIs(t, err, model.ErrRedeemFailed)
	var productRow model.Redemption
	require.NoError(t, env.db.First(&productRow, productZero.Id).Error)
	assert.Equal(t, common.RedemptionCodeStatusEnabled, productRow.Status)
	createTestRedemption(t, env, "PROD-QUOTA", 25, &ExtRedemption{BenefitType: "product_entitlement"})
	quota, err = model.Redeem("PROD-QUOTA", user.Id)
	require.NoError(t, err)
	assert.Equal(t, 25, quota)
	assert.False(t, env.db.Migrator().HasTable("user_product_entitlements"))
	badRed := createTestRedemption(t, env, "BAD-CONC", 0, &ExtRedemption{BenefitType: "concurrency_stack", ConcurrencyValue: 0})
	_, err = model.Redeem("BAD-CONC", user.Id)
	assert.ErrorIs(t, err, model.ErrRedeemFailed)
	var badRow model.Redemption
	require.NoError(t, env.db.First(&badRow, badRed.Id).Error)
	assert.Equal(t, common.RedemptionCodeStatusEnabled, badRow.Status)
	var badGrantCount int64
	require.NoError(t, env.db.Model(&concurrency.UserConcurrencyGrant{}).Where("source_type = ? AND source_id = ?", concurrency.SourceRedemption, badRed.Id).Count(&badGrantCount).Error)
	assert.Zero(t, badGrantCount)
	require.NoError(t, env.db.First(&reloaded, user.Id).Error)
	assert.Equal(t, 1125, reloaded.Quota)
}

func TestUnifiedRedeem(t *testing.T) {
	env := setupTestEnv(t)
	model.LocalRedeemExtraGrant = onRedeemExtraGrant
	plan := createTestPlan(t, env, "pro")
	user := createTestUser(t, env, "redeemuser", 100)

	subCode := &SubscriptionCode{Code: "SUBCODE1", Name: "sub", PlanId: plan.Id, Status: SubscriptionCodeStatusEnabled, MaxUses: 2}
	require.NoError(t, subCode.Insert())
	result, err := RedeemUnifiedCode(user.Id, "subcode1", "1.2.3.4")
	require.NoError(t, err)
	assert.Equal(t, RedeemCodeTypeSubscription, result.CodeType)
	assert.Equal(t, RedeemCodeActionCreateSubscription, result.Action)
	require.NotNil(t, result.Subscription)
	assert.Equal(t, plan.Id, result.Subscription.PlanId)
	assert.Equal(t, "pro", result.Subscription.PlanTitle)
	var sub model.UserSubscription
	require.NoError(t, env.db.First(&sub, result.Subscription.SubscriptionId).Error)
	assert.Equal(t, "subscription_code", sub.Source)
	var usage SubscriptionCodeUsage
	require.NoError(t, env.db.Where("subscription_code_id = ?", subCode.Id).First(&usage).Error)
	assert.Equal(t, "1.2.3.4", usage.IP)
	assert.Equal(t, "redeem_code", usage.Notes)
	assert.Equal(t, sub.Id, usage.UserSubscriptionId)
	require.NoError(t, env.db.First(subCode, subCode.Id).Error)
	assert.Equal(t, 1, subCode.UsedCount)
	assert.Equal(t, SubscriptionCodeStatusEnabled, subCode.Status)

	_, err = RedeemUnifiedCode(user.Id, "SUBCODE1", "1.2.3.4")
	require.NoError(t, err)
	require.NoError(t, env.db.First(subCode, subCode.Id).Error)
	assert.Equal(t, 2, subCode.UsedCount)
	assert.Equal(t, SubscriptionCodeStatusUsed, subCode.Status)
	_, err = RedeemUnifiedCode(user.Id, "SUBCODE1", "1.2.3.4")
	assert.Error(t, err)

	require.NoError(t, (&SubscriptionCode{Code: "SUBEXP", Name: "exp", PlanId: plan.Id, ExpiresAt: common.GetTimestamp() - 10, MaxUses: 1}).Insert())
	_, err = RedeemUnifiedCode(user.Id, "SUBEXP", "1.1.1.1")
	assert.Error(t, err)
	require.NoError(t, (&SubscriptionCode{Code: "SUBDIS", Name: "dis", PlanId: plan.Id, Status: SubscriptionCodeStatusDisabled, MaxUses: 1}).Insert())
	_, err = RedeemUnifiedCode(user.Id, "SUBDIS", "1.1.1.1")
	assert.Error(t, err)

	concUser := createTestUser(t, env, "concuser", 0)
	require.NoError(t, (&SubscriptionCode{Code: "SUBCONC", Name: "conc", PlanId: plan.Id, Status: SubscriptionCodeStatusEnabled, MaxUses: 1}).Insert())
	var wg sync.WaitGroup
	var successCount, errorCount int32
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := RedeemUnifiedCode(concUser.Id, "SUBCONC", "2.2.2.2"); err == nil {
				successCount++
			} else {
				errorCount++
			}
		}()
	}
	wg.Wait()
	assert.Equal(t, int32(1), successCount)
	assert.Equal(t, int32(1), errorCount)
	var subCount int64
	require.NoError(t, env.db.Model(&model.UserSubscription{}).Where("user_id = ?", concUser.Id).Count(&subCount).Error)
	assert.Equal(t, int64(1), subCount)
}

func TestUnifiedRedeemRedemption(t *testing.T) {
	env := setupTestEnv(t)
	model.LocalRedeemExtraGrant = onRedeemExtraGrant
	redUser := createTestUser(t, env, "reduser", 100)
	createTestRedemption(t, env, "UNIQ-1", 40, nil)
	result, err := RedeemUnifiedCode(redUser.Id, "uniq-1", "3.3.3.3")
	require.NoError(t, err)
	assert.Equal(t, RedeemCodeTypeRedemption, result.CodeType)
	assert.Equal(t, RedeemCodeActionQuotaTopUp, result.Action)
	assert.Equal(t, 40, result.Quota)
	var redUserRow model.User
	require.NoError(t, env.db.First(&redUserRow, redUser.Id).Error)
	assert.Equal(t, 140, redUserRow.Quota)

	now := common.GetTimestamp()
	createTestRedemption(t, env, "UNIMIX-1", 15, &ExtRedemption{BenefitType: "mixed", ConcurrencyMode: "stack", ConcurrencyValue: 2, BenefitExpiresAt: now + 3600})
	result, err = RedeemUnifiedCode(redUser.Id, "UNIMIX-1", "3.3.3.3")
	require.NoError(t, err)
	assert.Equal(t, RedeemCodeActionQuotaAndConcurrency, result.Action)
	assert.Equal(t, 15, result.Quota)
	require.NotNil(t, result.Concurrency)
	assert.Equal(t, 2, result.Concurrency.Value)
	assert.Equal(t, "stack", result.Concurrency.Mode)
	assert.Greater(t, result.Concurrency.EffectiveLimit, 0)

	_, err = RedeemUnifiedCode(redUser.Id, "NO-SUCH-CODE", "3.3.3.3")
	assert.Error(t, err)
	_, err = RedeemUnifiedCode(redUser.Id, " ", "3.3.3.3")
	assert.Error(t, err)
}

func TestRegistrationAndSubscriptionCodeAdmin(t *testing.T) {
	env := setupTestEnv(t)
	admin := createTestUser(t, env, "admin", 0)
	plan := createTestPlan(t, env, "pro")
	w := performJSON(t, http.MethodPost, "/api/registration-code/", `{"name":"batch","count":2,"max_uses":2,"batch_no":"B1"}`, HandleCreateRegistrationCode, nil, admin.Id)
	resp := decodeResponse(t, w)
	require.Equal(t, true, resp["success"])
	codes, total, err := GetAllRegistrationCodes(0, 10, RegistrationCodeQuery{BatchNo: "B1"})
	require.NoError(t, err)
	require.Len(t, codes, 2)
	assert.Equal(t, int64(2), total)
	updated, err := BatchUpdateRegistrationCodeStatus([]int{codes[0].Id, codes[1].Id}, RegistrationCodeStatusDisabled)
	require.NoError(t, err)
	assert.Equal(t, int64(2), updated)
	_, err = ValidateRegistrationCode(codes[0].Code)
	assert.Error(t, err)
	_, err = BatchUpdateRegistrationCodeStatus([]int{codes[0].Id, codes[1].Id}, RegistrationCodeStatusEnabled)
	require.NoError(t, err)
	validated, err := ValidateRegistrationCode(codes[0].Code)
	require.NoError(t, err)
	assert.Equal(t, codes[0].Id, validated.Id)

	u1 := createTestUser(t, env, "reguser1", 0)
	u2 := createTestUser(t, env, "reguser2", 0)
	require.NoError(t, env.db.Transaction(func(tx *gorm.DB) error { return codes[0].ConsumeForUserTx(tx, u1.Id, "9.9.9.9", "reg") }))
	err = env.db.Transaction(func(tx *gorm.DB) error {
		return codes[1].ConsumeForUserTx(tx, u2.Id, "9.9.9.9", "reg")
	})
	assert.ErrorIs(t, err, ErrIPAlreadyUsedRegistrationCode)
	usages, usageTotal, err := GetRegistrationCodeUsages(0, 10, 0)
	require.NoError(t, err)
	assert.Equal(t, int64(1), usageTotal)
	require.Len(t, usages, 1)
	assert.Equal(t, "9.9.9.9", usages[0].IP)
	require.ErrorIs(t, env.db.Transaction(func(tx *gorm.DB) error { return CheckIPAlreadyUsedRegistrationCodeTx(tx, "9.9.9.9") }), ErrIPAlreadyUsedRegistrationCode)

	csvReg := "code,name,status,max_uses,batch_no\nIMP-1,import one,enabled,1,B2\nIMP-2,import two,,2,B2\nMISSING-NAME,,enabled,1,B2\n"
	preview, err := PreviewRegistrationCodeCSV("reg.csv", csvReg)
	require.NoError(t, err)
	assert.Equal(t, 3, preview.TotalRows)
	assert.Equal(t, 2, preview.ValidRows)
	assert.Equal(t, 1, preview.InvalidRows)
	assert.Equal(t, 4, preview.Errors[0].Row)
	commit, err := ImportRegistrationCodeCSV(admin.Id, "reg.csv", csvReg)
	require.NoError(t, err)
	assert.Equal(t, 2, commit.SuccessCount)
	assert.Equal(t, 1, commit.FailedCount)
	assert.ElementsMatch(t, []string{"IMP-1", "IMP-2"}, commit.CreatedCodes)
	dup, err := ImportRegistrationCodeCSV(admin.Id, "reg.csv", "code,name\nIMP-1,dup\n")
	require.NoError(t, err)
	assert.Equal(t, 0, dup.SuccessCount)
	assert.Equal(t, 1, dup.FailedCount)

	w = performJSON(t, http.MethodPost, "/api/subscription-code/", `{"name":"sub batch","plan_id":`+jsonInt(plan.Id)+`,"count":2,"max_uses":1,"batch_no":"SB1"}`, HandleCreateSubscriptionCode, nil, admin.Id)
	require.Equal(t, true, decodeResponse(t, w)["success"])
	subCodes, subTotal, err := GetAllSubscriptionCodes(0, 10, SubscriptionCodeQuery{BatchNo: "SB1"})
	require.NoError(t, err)
	require.Len(t, subCodes, 2)
	assert.Equal(t, int64(2), subTotal)
	_, err = ValidateSubscriptionCode(subCodes[0].Code)
	require.NoError(t, err)
	err = ValidateSubscriptionCodeAdminPayload(&SubscriptionCode{Name: "bad", PlanId: 99999})
	assert.Error(t, err)
	csvSub := "code,name,plan_id,max_uses,batch_no\nSUBIMP-1,sub one," + jsonInt(plan.Id) + ",1,SB2\nSUBIMP-2,sub bad,99999,1,SB2\n"
	subPreview, err := PreviewSubscriptionCodeCSV("sub.csv", csvSub)
	require.NoError(t, err)
	assert.Equal(t, 2, subPreview.TotalRows)
	assert.Equal(t, 1, subPreview.ValidRows)
	assert.Equal(t, 1, subPreview.InvalidRows)
	subCommit, err := ImportSubscriptionCodeCSV(admin.Id, "sub.csv", csvSub)
	require.NoError(t, err)
	assert.Equal(t, 1, subCommit.SuccessCount)
	assert.Equal(t, 1, subCommit.FailedCount)
	assert.Equal(t, []string{"SUBIMP-1"}, subCommit.CreatedCodes)
	logs, logTotal, err := GetCodeOperationLogs(0, 10, CodeOperationLogQuery{CodeType: CodeTypeRegistrationCode})
	require.NoError(t, err)
	assert.GreaterOrEqual(t, logTotal, int64(1))
	assert.NotEmpty(t, logs)
}

func jsonInt(value int) string {
	return strconv.Itoa(value)
}

func TestOrderClaimAndPublication(t *testing.T) {
	env := setupTestEnv(t)
	admin := createTestUser(t, env, "reviewer", 0)
	user := createTestUser(t, env, "claimuser", 0)
	plan := createTestPlan(t, env, "pro")

	_, err := CreateOrderClaim(user.Id, &OrderClaim{SourcePlatform: "taobao"})
	assert.Error(t, err)
	claim := createTestClaim(t, env, user.Id, "ORDER-1")
	_, err = CreateOrderClaim(user.Id, &OrderClaim{SourcePlatform: "taobao", ExternalOrderNo: "ORDER-1", BuyerContact: "b", ClaimedProduct: "p"})
	assert.Error(t, err)
	claims, total, err := GetAllOrderClaims(0, 10, OrderClaimQuery{UserId: user.Id})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, claims, 1)
	assert.Equal(t, claim.Id, claims[0].Id)

	reject := createTestClaim(t, env, user.Id, "ORDER-REJECT")
	rejectResult, err := AdminReviewOrderClaim(reject.Id, admin.Id, &OrderClaimReviewInput{Action: OrderClaimActionReject, ReviewNote: "no"})
	require.NoError(t, err)
	assert.Equal(t, OrderClaimStatusRejected, rejectResult.Claim.ClaimStatus)
	_, err = AdminReviewOrderClaim(reject.Id, admin.Id, &OrderClaimReviewInput{Action: OrderClaimActionReject})
	assert.Error(t, err)

	quotaClaim := createTestClaim(t, env, user.Id, "ORDER-QUOTA")
	quotaResult, err := AdminReviewOrderClaim(quotaClaim.Id, admin.Id, &OrderClaimReviewInput{Action: OrderClaimActionApprove, GrantType: OrderClaimGrantTypeRedemption, Quota: 50, MaxUses: 1})
	require.NoError(t, err)
	assert.NotEmpty(t, quotaResult.GeneratedCode)
	assert.Equal(t, 50, quotaResult.Claim.GrantedQuota)
	assert.Greater(t, quotaResult.Claim.GrantedRedemptionId, 0)
	var redemption model.Redemption
	require.NoError(t, env.db.First(&redemption, quotaResult.Claim.GrantedRedemptionId).Error)
	assert.Equal(t, 50, redemption.Quota)
	_, err = AdminReviewOrderClaim(quotaClaim.Id, admin.Id, &OrderClaimReviewInput{Action: OrderClaimActionApprove, GrantType: OrderClaimGrantTypeRedemption, Quota: 50})
	assert.Error(t, err)

	regClaim := createTestClaim(t, env, user.Id, "ORDER-REG")
	regResult, err := AdminReviewOrderClaim(regClaim.Id, admin.Id, &OrderClaimReviewInput{Action: OrderClaimActionApprove, GrantType: OrderClaimGrantTypeRegistrationCode, MaxUses: 2})
	require.NoError(t, err)
	assert.Greater(t, regResult.Claim.GrantedRegistrationCodeId, 0)
	assert.Equal(t, regResult.GeneratedCode, regResult.Claim.GrantedCode)
	var regCode RegistrationCode
	require.NoError(t, env.db.First(&regCode, regResult.Claim.GrantedRegistrationCodeId).Error)
	assert.Equal(t, 2, regCode.MaxUses)

	subCodeClaim := createTestClaim(t, env, user.Id, "ORDER-SUBCODE")
	subCodeResult, err := AdminReviewOrderClaim(subCodeClaim.Id, admin.Id, &OrderClaimReviewInput{Action: OrderClaimActionApprove, GrantType: OrderClaimGrantTypeSubscriptionCode, PlanId: plan.Id, MaxUses: 1})
	require.NoError(t, err)
	assert.Greater(t, subCodeResult.Claim.GrantedSubscriptionCodeId, 0)
	var subCode SubscriptionCode
	require.NoError(t, env.db.First(&subCode, subCodeResult.Claim.GrantedSubscriptionCodeId).Error)
	assert.Equal(t, plan.Id, subCode.PlanId)

	subClaim := createTestClaim(t, env, user.Id, "ORDER-SUB")
	subResult, err := AdminReviewOrderClaim(subClaim.Id, admin.Id, &OrderClaimReviewInput{Action: OrderClaimActionApprove, GrantType: OrderClaimGrantTypeSubscription, PlanId: plan.Id})
	require.NoError(t, err)
	require.NotNil(t, subResult.Subscription)
	assert.Greater(t, subResult.Claim.GrantedSubscriptionId, 0)
	var sub model.UserSubscription
	require.NoError(t, env.db.First(&sub, subResult.Claim.GrantedSubscriptionId).Error)
	assert.Equal(t, "order_claim", sub.Source)

	prodClaim := createTestClaim(t, env, user.Id, "ORDER-PROD")
	_, err = AdminReviewOrderClaim(prodClaim.Id, admin.Id, &OrderClaimReviewInput{Action: OrderClaimActionApprove, GrantType: OrderClaimGrantTypeProductEntitlement})
	assert.Error(t, err)

	var publications []CodePublication
	require.NoError(t, env.db.Where("code_type = ? AND code_id = ?", OrderClaimGrantTypeRegistrationCode, regResult.Claim.GrantedRegistrationCodeId).Find(&publications).Error)
	require.Len(t, publications, 1)
	pub := publications[0]
	assertCodePublicationLifecycle(t, env, admin.Id, regCode, quotaResult, pub)
}

func assertCodePublicationLifecycle(t *testing.T, env *testEnv, adminId int, regCode RegistrationCode, quotaResult *OrderClaimReviewResult, pub CodePublication) {
	t.Helper()
	detail, err := GetCodePublicationDetail(pub.Id)
	require.NoError(t, err)
	require.NotNil(t, detail.CodeObject)
	assert.Equal(t, regCode.Code, detail.CodeObject.CodeValue)
	require.Len(t, detail.Deliveries, 1)
	assert.Len(t, detail.OperationLogs, 1)
	delivery := detail.Deliveries[0]

	delivered, err := UpdateCodeDeliveryStatus(delivery.Id, adminId, &CodeDeliveryUpdateInput{DeliveryStatus: CodePublicationStatusDelivered, DeliveryChannel: "email"})
	require.NoError(t, err)
	assert.Equal(t, 2, delivered.AttemptNo)
	assert.Equal(t, CodePublicationStatusDelivered, delivered.DeliveryStatus)
	reissued, err := ReissueCodePublication(pub.Id, adminId, &CodePublicationActionInput{DeliveryChannel: "sms", Notes: "again"})
	require.NoError(t, err)
	assert.Equal(t, 3, reissued.AttemptNo)
	assert.Equal(t, CodePublicationStatusPendingDelivery, reissued.DeliveryStatus)
	claimed, err := UpdateCodeDeliveryStatus(delivery.Id, adminId, &CodeDeliveryUpdateInput{DeliveryStatus: CodePublicationStatusClaimed})
	require.NoError(t, err)
	assert.Equal(t, 4, claimed.AttemptNo)
	rolledBack, err := RollbackCodePublication(pub.Id, adminId, &CodePublicationActionInput{})
	require.NoError(t, err)
	assert.Equal(t, 5, rolledBack.AttemptNo)
	assert.Equal(t, CodePublicationStatusPendingDelivery, rolledBack.DeliveryStatus)
	var rollbackLog CodeDeliveryOperationLog
	require.NoError(t, env.db.Where("publication_id = ? AND operation_type = ?", pub.Id, CodeDeliveryOperationRollback).First(&rollbackLog).Error)
	assert.Contains(t, rollbackLog.MetaJSON, "rollback_from_delivery_id")
	_, err = RevokeCodePublication(pub.Id, adminId, &CodePublicationActionInput{})
	assert.Error(t, err)
	revoked, err := RevokeCodePublication(pub.Id, adminId, &CodePublicationActionInput{RevokeReason: "fraud"})
	require.NoError(t, err)
	assert.Equal(t, CodePublicationStatusRevoked, revoked.DeliveryStatus)
	var disabledReg RegistrationCode
	require.NoError(t, env.db.First(&disabledReg, regCode.Id).Error)
	assert.Equal(t, RegistrationCodeStatusDisabled, disabledReg.Status)
	_, err = RevokeCodePublication(pub.Id, adminId, &CodePublicationActionInput{RevokeReason: "again"})
	require.NoError(t, err)
	require.NoError(t, env.db.First(&disabledReg, regCode.Id).Error)
	assert.Equal(t, RegistrationCodeStatusDisabled, disabledReg.Status)
	deliveryDetail, err := GetCodeDeliveryDetail(revoked.Id)
	require.NoError(t, err)
	assert.Equal(t, pub.Id, deliveryDetail.Publication.Id)

	var quotaPub CodePublication
	require.NoError(t, env.db.Where("code_type = ? AND code_id = ?", OrderClaimGrantTypeRedemption, quotaResult.Claim.GrantedRedemptionId).First(&quotaPub).Error)
	w := performJSON(t, http.MethodPost, "/api/code-publication/publish", `{"publicationId":`+jsonInt(quotaPub.Id)+`,"action":"reissue","deliveryChannel":"sms"}`, HandlePublishCodePublicationCompat, nil, adminId)
	require.Equal(t, true, decodeResponse(t, w)["success"])
	w = performJSON(t, http.MethodGet, "/api/code-publication/", ``, HandleListCodePublications, nil, adminId)
	require.Equal(t, true, decodeResponse(t, w)["success"])
}
func TestStatsHistoryRoutesAndConfig(t *testing.T) {
	env := setupTestEnv(t)
	admin := createTestUser(t, env, "statsadmin", 0)
	plan := createTestPlan(t, env, "pro")
	require.NoError(t, (&RegistrationCode{Code: "STAT-REG", Name: "r", Status: RegistrationCodeStatusEnabled}).Insert())
	require.NoError(t, (&SubscriptionCode{Code: "STAT-SUB", Name: "s", PlanId: plan.Id, Status: SubscriptionCodeStatusEnabled}).Insert())
	_, err := CreateRedemptionWithExt(admin.Id, &RedemptionAdminPayload{Name: "r", Quota: 10, Count: 1})
	require.NoError(t, err)
	claim := createTestClaim(t, env, admin.Id, "STAT-ORDER")
	_, err = AdminReviewOrderClaim(claim.Id, admin.Id, &OrderClaimReviewInput{Action: OrderClaimActionApprove, GrantType: OrderClaimGrantTypeRedemption, Quota: 5})
	require.NoError(t, err)

	w := performJSON(t, http.MethodGet, "/api/code-center/stats", ``, HandleCodeCenterStats, nil, admin.Id)
	resp := decodeResponse(t, w)
	require.Equal(t, true, resp["success"])
	data := resp["data"].(map[string]any)
	assert.Equal(t, float64(1), data["registration_codes"].(map[string]any)["total"])
	assert.Equal(t, float64(1), data["subscription_codes"].(map[string]any)["total"])
	assert.Equal(t, float64(2), data["redemptions"].(map[string]any)["total"])
	assert.Equal(t, float64(1), data["order_claims"].(map[string]any)["approved"])
	assert.Equal(t, float64(1), data["publications"].(map[string]any)["total"])

	recordCodeOperationLog(nil, &CodeOperationLog{CodeType: CodeTypeRegistrationCode, OperationType: CodeOperationCreate, OperatorId: admin.Id, TotalCount: 1, SuccessCount: 1})
	w = performJSON(t, http.MethodGet, "/api/code-center/history?code_type=registration_code", ``, HandleCodeOperationHistory, nil, admin.Id)
	require.Equal(t, true, decodeResponse(t, w)["success"])
	w = performJSON(t, http.MethodPost, "/api/code-center/history/export", `{"code_type":"registration_code","file_name":"a.csv","total_count":1,"success_count":1}`, HandleCreateCodeOperationHistoryExportLog, nil, admin.Id)
	require.Equal(t, true, decodeResponse(t, w)["success"])
	exportLogs, exportTotal, err := GetCodeOperationLogs(0, 10, CodeOperationLogQuery{CodeType: CodeTypeRegistrationCode, OperationType: CodeOperationExport})
	require.NoError(t, err)
	assert.Equal(t, int64(1), exportTotal)
	require.Len(t, exportLogs, 1)

	r := gin.New()
	require.NotPanics(t, func() { RegisterAPIRoutes(r.Group("/api")) })
	require.NotPanics(t, func() { RegisterAPIRoutes(nil) })
	paths := map[string]bool{}
	for _, route := range r.Routes() {
		paths[route.Method+" "+route.Path] = true
	}
	assert.True(t, paths["POST /api/registration-code/validate"])
	assert.True(t, paths["POST /api/user/redeem-code"])
	assert.True(t, paths["GET /api/code-center/stats"])
	assert.True(t, paths["GET /api/order-claim/self"])
	assert.True(t, paths["GET /api/code-publication/:id/detail"])
	assert.True(t, paths["PUT /api/code-center/subscription-plans/:id/ext"])

	assert.Equal(t, Setting{GiftQuotaScanIntervalSeconds: 60, GiftQuotaScanBatchSize: 100}, GetSetting())
	assert.Equal(t, Setting{GiftQuotaScanIntervalSeconds: 60, GiftQuotaScanBatchSize: 100}, NormalizeSetting(Setting{GiftQuotaScanIntervalSeconds: 0, GiftQuotaScanBatchSize: -1}))
	assert.Equal(t, Setting{GiftQuotaScanIntervalSeconds: 30, GiftQuotaScanBatchSize: 50}, NormalizeSetting(Setting{GiftQuotaScanIntervalSeconds: 30, GiftQuotaScanBatchSize: 50}))
	h := &giftQuotaHandler{}
	assert.Equal(t, GiftQuotaTaskType, h.Type())
	assert.True(t, h.Enabled())
	assert.Nil(t, h.NewPayload())

	ext, err := SetSubscriptionPlanGiftQuota(plan.Id, 1.5)
	require.NoError(t, err)
	assert.InDelta(t, 1.5, ext.GiftQuotaAmount, 0.0001)
	gift, err := GetSubscriptionPlanGiftQuota(plan.Id)
	require.NoError(t, err)
	assert.InDelta(t, 1.5, gift, 0.0001)
	_, err = SetSubscriptionPlanGiftQuota(plan.Id, -1)
	assert.Error(t, err)
	_, err = SetSubscriptionPlanGiftQuota(plan.Id, math.NaN())
	assert.Error(t, err)
	_, err = SetSubscriptionPlanGiftQuota(plan.Id, math.Inf(1))
	assert.Error(t, err)
	_, err = SetSubscriptionPlanGiftQuota(plan.Id, 10000)
	assert.Error(t, err)
	_, err = SetSubscriptionPlanGiftQuota(99999, 1)
	assert.Error(t, err)
	views, err := ListSubscriptionPlanExts()
	require.NoError(t, err)
	require.NotEmpty(t, views)
	assert.InDelta(t, 1.5, views[0].GiftQuotaAmount, 0.0001)
	w = performJSON(t, http.MethodGet, "/api/code-center/redemptions?benefit_type=quota", ``, HandleListRedemptions, nil, admin.Id)
	require.Equal(t, true, decodeResponse(t, w)["success"])
}

func TestGiftQuotaJob(t *testing.T) {
	env := setupTestEnv(t)
	handler := &giftQuotaHandler{}
	giftPlan := createTestPlan(t, env, "gift")
	zeroPlan := createTestPlan(t, env, "zero")
	_, err := SetSubscriptionPlanGiftQuota(giftPlan.Id, 0.01)
	require.NoError(t, err)
	u1 := createTestUser(t, env, "giftu1", 0)
	u2 := createTestUser(t, env, "giftu2", 0)
	u3 := createTestUser(t, env, "giftu3", 0)
	u4 := createTestUser(t, env, "giftu4", common.MaxWalletQuota-10)

	historical := model.UserSubscription{UserId: u1.Id, PlanId: giftPlan.Id, Status: "active", Source: "order"}
	require.NoError(t, env.db.Create(&historical).Error)
	result1 := runGiftQuotaTask(t, handler, model.SystemTaskStatusSucceeded)
	assert.True(t, result1.BaselineInitialized)
	var ledgerCount int64
	require.NoError(t, env.db.Model(&SubscriptionGiftLedger{}).Count(&ledgerCount).Error)
	assert.Zero(t, ledgerCount)

	sub2 := model.UserSubscription{UserId: u2.Id, PlanId: giftPlan.Id, Status: "active", Source: "order"}
	require.NoError(t, env.db.Create(&sub2).Error)
	result2 := runGiftQuotaTask(t, handler, model.SystemTaskStatusSucceeded)
	assert.Equal(t, 1, result2.Applied)
	assert.Equal(t, int64(5000), result2.GiftQuotaTotal)
	var u2Row model.User
	require.NoError(t, env.db.First(&u2Row, u2.Id).Error)
	assert.Equal(t, 5000, u2Row.Quota)
	var ledger2 SubscriptionGiftLedger
	require.NoError(t, env.db.Where("user_subscription_id = ?", sub2.Id).First(&ledger2).Error)
	assert.Equal(t, GiftLedgerStatusApplied, ledger2.Status)
	assert.Greater(t, ledger2.AppliedAt, int64(0))
	var logCount int64
	require.NoError(t, env.db.Model(&model.Log{}).Where("user_id = ? AND type = ?", u2.Id, model.LogTypeSystem).Count(&logCount).Error)
	assert.GreaterOrEqual(t, logCount, int64(1))
	var cursor ExtCursor
	require.NoError(t, env.db.First(&cursor, "name = ?", CursorSubscriptionGiftLastID).Error)
	assert.Equal(t, int64(sub2.Id), cursor.Value)

	result3 := runGiftQuotaTask(t, handler, model.SystemTaskStatusSucceeded)
	assert.Zero(t, result3.Applied)
	require.NoError(t, env.db.First(&u2Row, u2.Id).Error)
	assert.Equal(t, 5000, u2Row.Quota)
	require.NoError(t, env.db.Model(&SubscriptionGiftLedger{}).Where("user_subscription_id = ?", sub2.Id).Count(&ledgerCount).Error)
	assert.Equal(t, int64(1), ledgerCount)

	sub3 := model.UserSubscription{UserId: u3.Id, PlanId: zeroPlan.Id, Status: "active", Source: "order"}
	require.NoError(t, env.db.Create(&sub3).Error)
	result4 := runGiftQuotaTask(t, handler, model.SystemTaskStatusSucceeded)
	assert.Zero(t, result4.Applied)
	require.NoError(t, env.db.Model(&SubscriptionGiftLedger{}).Where("user_subscription_id = ?", sub3.Id).Count(&ledgerCount).Error)
	assert.Zero(t, ledgerCount)

	sub4 := model.UserSubscription{UserId: u4.Id, PlanId: giftPlan.Id, Status: "active", Source: "order"}
	require.NoError(t, env.db.Create(&sub4).Error)
	runGiftQuotaTask(t, handler, model.SystemTaskStatusFailed)
	var u4Row model.User
	require.NoError(t, env.db.First(&u4Row, u4.Id).Error)
	assert.Equal(t, common.MaxWalletQuota-10, u4Row.Quota)
	var failedLedger SubscriptionGiftLedger
	require.NoError(t, env.db.Where("user_subscription_id = ?", sub4.Id).First(&failedLedger).Error)
	assert.NotEqual(t, GiftLedgerStatusApplied, failedLedger.Status)
	require.NoError(t, env.db.Model(&model.User{}).Where("id = ?", u4.Id).Update("quota", 0).Error)
	result6 := runGiftQuotaTask(t, handler, model.SystemTaskStatusSucceeded)
	assert.Equal(t, 1, result6.Applied)
	require.NoError(t, env.db.First(&u4Row, u4.Id).Error)
	assert.Equal(t, 5000, u4Row.Quota)
	require.NoError(t, env.db.Where("user_subscription_id = ?", sub4.Id).First(&failedLedger).Error)
	assert.Equal(t, GiftLedgerStatusApplied, failedLedger.Status)
	require.NoError(t, env.db.First(&cursor, "name = ?", CursorSubscriptionGiftLastID).Error)
	assert.Equal(t, int64(sub4.Id), cursor.Value)
}
