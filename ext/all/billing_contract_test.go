package all_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ext/billingguard"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var billingContractSeq atomic.Uint64

func billingContractKey(prefix string) string {
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), billingContractSeq.Add(1))
}

func billingContractAffCode() string {
	return fmt.Sprintf("AF%x%04x", time.Now().UnixNano()&0xffffffff, billingContractSeq.Add(1)&0xffff)
}

func setupBillingContractDB(t *testing.T, maxOpenConns int) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	require.NoError(t, i18n.Init())
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedisEnabled, previousRDB := common.RedisEnabled, common.RDB
	previousMaster := common.IsMasterNode
	previousBatchUpdate := common.BatchUpdateEnabled
	previousLogConsume := common.LogConsumeEnabled
	previousQuotaPerUnit := common.QuotaPerUnit
	previousErrorWriter := gin.DefaultErrorWriter
	previousQuotaSetting := *operation_setting.GetQuotaSetting()

	gin.DefaultErrorWriter = io.Discard
	common.RedisEnabled = false
	common.RDB = nil
	common.BatchUpdateEnabled = false
	common.LogConsumeEnabled = true
	common.QuotaPerUnit = 500_000

	var db *gorm.DB
	var dbType common.DatabaseType
	dsn := strings.TrimSpace(os.Getenv("EXT_BILLING_TEST_DSN"))
	switch {
	case dsn == "":
		path := filepath.Join(t.TempDir(), "billing-contract.db") + "?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)&_txlock=immediate"
		opened, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		require.NoError(t, err)
		db, dbType = opened, common.DatabaseTypeSQLite
	case strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://"):
		opened, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		require.NoError(t, err)
		db, dbType = opened, common.DatabaseTypePostgreSQL
	default:
		if !strings.Contains(dsn, "parseTime") {
			if strings.Contains(dsn, "?") {
				dsn += "&parseTime=true"
			} else {
				dsn += "?parseTime=true"
			}
		}
		opened, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		require.NoError(t, err)
		db, dbType = opened, common.DatabaseTypeMySQL
	}
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(maxOpenConns)
	sqlDB.SetMaxIdleConns(maxOpenConns)
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.Token{},
		&model.SubscriptionPlan{},
		&model.UserSubscription{},
		&model.SubscriptionPreConsumeRecord{},
	))
	model.DB = db
	common.SetDatabaseTypes(dbType, dbType)
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode = false
	require.NoError(t, model.InitLogDB())
	common.IsMasterNode = previousMaster
	t.Cleanup(func() {
		_ = model.PurgeSubscriptionPlanCache()
		_ = sqlDB.Close()
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.RedisEnabled, common.RDB = previousRedisEnabled, previousRDB
		common.IsMasterNode = previousMaster
		common.BatchUpdateEnabled = previousBatchUpdate
		common.LogConsumeEnabled = previousLogConsume
		common.QuotaPerUnit = previousQuotaPerUnit
		*operation_setting.GetQuotaSetting() = previousQuotaSetting
		gin.DefaultErrorWriter = previousErrorWriter
	})
	return db
}

func newBillingContractUser(t *testing.T, db *gorm.DB, quota int) model.User {
	t.Helper()
	user := model.User{
		Username:    billingContractKey("billing-user"),
		Password:    "unused-password-hash",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
		Quota:       quota,
		AffCode:     billingContractAffCode(),
	}
	require.NoError(t, db.Create(&user).Error)
	return user
}

func newBillingContractToken(t *testing.T, db *gorm.DB, userID int, key string, remain int, unlimited bool) model.Token {
	t.Helper()
	token := model.Token{
		UserId:         userID,
		Key:            key,
		Name:           "billing-contract",
		Status:         common.TokenStatusEnabled,
		ExpiredTime:    -1,
		RemainQuota:    remain,
		UnlimitedQuota: unlimited,
	}
	require.NoError(t, db.Create(&token).Error)
	return token
}

func newBillingContractSubscription(t *testing.T, db *gorm.DB, userID int, total, used int64, allowOverflow bool, duration time.Duration) (*model.SubscriptionPlan, *model.UserSubscription) {
	t.Helper()
	plan := &model.SubscriptionPlan{
		Title:               billingContractKey("plan"),
		DurationUnit:        model.SubscriptionDurationDay,
		DurationValue:       1,
		TotalAmount:         total,
		QuotaResetPeriod:    model.SubscriptionResetNever,
		AllowWalletOverflow: common.GetPointer(allowOverflow),
		Enabled:             true,
	}
	require.NoError(t, db.Create(plan).Error)
	now := model.GetDBTimestamp()
	sub := &model.UserSubscription{
		UserId:              userID,
		PlanId:              plan.Id,
		AmountTotal:         total,
		AmountUsed:          used,
		StartTime:           now,
		EndTime:             now + int64(duration.Seconds()),
		Status:              "active",
		AllowWalletOverflow: allowOverflow,
	}
	require.NoError(t, db.Create(sub).Error)
	return plan, sub
}

func newBillingContractContext() *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	return c
}

func newBillingContractInfo(userID, tokenID int, key, requestID, preference string, unlimited bool) *relaycommon.RelayInfo {
	info := &relaycommon.RelayInfo{
		RequestId:       requestID,
		UserId:          userID,
		TokenId:         tokenID,
		TokenKey:        key,
		TokenUnlimited:  unlimited,
		OriginModelName: "billing-contract-model",
		StartTime:       time.Now(),
		UsingGroup:      "default",
		UserGroup:       "default",
	}
	info.UserSetting.BillingPreference = preference
	info.UserSetting.QuotaWarningEnabled = common.GetPointer(false)
	return info
}

func reloadBillingContractUser(t *testing.T, db *gorm.DB, id int) model.User {
	t.Helper()
	var user model.User
	require.NoError(t, db.First(&user, id).Error)
	return user
}

func reloadBillingContractToken(t *testing.T, db *gorm.DB, id int) model.Token {
	t.Helper()
	var token model.Token
	require.NoError(t, db.First(&token, id).Error)
	return token
}

func reloadBillingContractSubscription(t *testing.T, db *gorm.DB, id int) model.UserSubscription {
	t.Helper()
	var sub model.UserSubscription
	require.NoError(t, db.First(&sub, id).Error)
	return sub
}

func reloadBillingContractPreConsume(t *testing.T, db *gorm.DB, requestID string) model.SubscriptionPreConsumeRecord {
	t.Helper()
	var record model.SubscriptionPreConsumeRecord
	require.NoError(t, db.Where("request_id = ?", requestID).First(&record).Error)
	return record
}

func waitBillingContractRefunds(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.NoError(t, service.WaitBillingRefunds(ctx))
}

type billingContractAPIResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

func TestBillingContractT9RefundFailureCompensationGuardrail(t *testing.T) {
	db := setupBillingContractDB(t, 8)
	require.NoError(t, db.AutoMigrate(
		&model.Log{},
		&model.UserSession{},
		&model.AuditLog{},
		&billingguard.BillingCompensationTask{},
	))
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	require.NoError(t, client.Ping(context.Background()).Err())
	common.RedisEnabled = true
	common.RDB = client
	t.Cleanup(func() {
		_ = client.Close()
		common.RedisEnabled = false
		common.RDB = nil
	})
	previousSecret := common.SessionSecret
	common.SessionSecret = "billing-contract-t9-root-auth-test-secret"
	t.Cleanup(func() { common.SessionSecret = previousSecret })

	admin := newBillingContractUser(t, db, 100)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", admin.Id).Update("role", common.RoleAdminUser).Error)
	root := newBillingContractUser(t, db, 100)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", root.Id).Update("role", common.RoleRootUser).Error)
	adminBundle, err := service.CreateLoginSession(admin.Id, "password", "127.0.0.1", "billing-contract-t9")
	require.NoError(t, err)
	rootBundle, err := service.CreateLoginSession(root.Id, "password", "127.0.0.1", "billing-contract-t9")
	require.NoError(t, err)

	engine := gin.New()
	billingguard.New().RegisterAPIRoutes(engine.Group("/api"))
	request := func(method, target, token, body string) (*httptest.ResponseRecorder, billingContractAPIResponse) {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		var response billingContractAPIResponse
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &response))
		return rec, response
	}
	loadTask := func(id int) billingguard.BillingCompensationTask {
		var task billingguard.BillingCompensationTask
		require.NoError(t, db.First(&task, id).Error)
		return task
	}

	cases := []struct {
		name                    string
		preference              string
		initialQuota            int
		quotaAfterPreConsume    int
		quotaAfterCompensation  int
		useSubscription         bool
		failOnSubscriptionModel bool
	}{
		{name: "wallet", preference: "wallet_only", initialQuota: 1000, quotaAfterPreConsume: 900, quotaAfterCompensation: 1000},
		{name: "subscription", preference: "subscription_only", initialQuota: 0, quotaAfterPreConsume: 0, quotaAfterCompensation: 100, useSubscription: true, failOnSubscriptionModel: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			user := newBillingContractUser(t, db, tc.initialQuota)
			key := billingContractKey("t9-" + tc.name + "-token")
			token := newBillingContractToken(t, db, user.Id, key, 5_000, false)
			var sub *model.UserSubscription
			if tc.useSubscription {
				_, sub = newBillingContractSubscription(t, db, user.Id, 1_000, 0, false, time.Hour)
			}
			_, err := model.GetUserCache(user.Id)
			require.NoError(t, err)
			_, err = model.GetTokenByKey(key, false)
			require.NoError(t, err)

			requestID := billingContractKey("t9-" + tc.name + "-req")
			c := newBillingContractContext()
			info := newBillingContractInfo(user.Id, token.Id, key, requestID, tc.preference, false)
			require.Nil(t, service.PreConsumeBilling(c, 100, info))
			require.NotNil(t, info.Billing)
			require.True(t, info.Billing.NeedsRefund())
			assert.Equal(t, tc.quotaAfterPreConsume, reloadBillingContractUser(t, db, user.Id).Quota)
			if sub != nil {
				assert.Equal(t, int64(100), reloadBillingContractSubscription(t, db, sub.Id).AmountUsed)
			}

			injectedErr := errors.New("injected refund sql failure")
			callbackName := billingContractKey("fail-refund-update")
			updates := db.Callback().Update()
			require.NoError(t, updates.After("gorm:update").Before("gorm:commit_or_rollback_transaction").Register(callbackName, func(tx *gorm.DB) {
				if tc.failOnSubscriptionModel {
					if _, ok := tx.Statement.Model.(*model.UserSubscription); ok {
						tx.AddError(injectedErr)
					}
					return
				}
				if _, ok := tx.Statement.Model.(*model.User); ok {
					tx.AddError(injectedErr)
				}
			}))
			info.Billing.Refund(c)
			waitBillingContractRefunds(t)
			require.NoError(t, updates.Remove(callbackName))

			assert.False(t, info.Billing.NeedsRefund())
			assert.Equal(t, tc.quotaAfterPreConsume, reloadBillingContractUser(t, db, user.Id).Quota)
			if sub != nil {
				assert.Equal(t, int64(100), reloadBillingContractSubscription(t, db, sub.Id).AmountUsed)
				record := reloadBillingContractPreConsume(t, db, requestID)
				assert.Equal(t, "consumed", record.Status)
			}
			var refundLogCount int64
			require.NoError(t, db.Model(&model.Log{}).Where("request_id = ? AND type = ?", requestID, model.LogTypeRefund).Count(&refundLogCount).Error)
			assert.Zero(t, refundLogCount)

			require.NoError(t, db.Create(&model.Log{
				UserId:    user.Id,
				TokenId:   token.Id,
				CreatedAt: common.GetTimestamp(),
				Type:      model.LogTypeError,
				Content:   "injected upstream failure after refund SQL failure",
				ModelName: "billing-contract-model",
				RequestId: requestID,
				Other:     `{"error_code":"upstream_error","error_type":"upstream_error","status_code":502,"request_path":"/v1/chat/completions"}`,
			}).Error)
			var errorLogCount int64
			require.NoError(t, db.Model(&model.Log{}).Where("request_id = ? AND type = ?", requestID, model.LogTypeError).Count(&errorLogCount).Error)
			assert.Equal(t, int64(1), errorLogCount)

			created, scanned, err := billingguard.AuditRecentFailedRequests(context.Background())
			require.NoError(t, err)
			assert.Equal(t, 1, created)
			assert.GreaterOrEqual(t, scanned, 1)
			var tasks []billingguard.BillingCompensationTask
			require.NoError(t, db.Where("request_id = ?", requestID).Find(&tasks).Error)
			require.Len(t, tasks, 1)
			task := tasks[0]
			assert.Equal(t, billingguard.CompensationStatusUnverifiedCandidate, task.Status)
			assert.Zero(t, task.Amount)

			created, _, err = billingguard.AuditRecentFailedRequests(context.Background())
			require.NoError(t, err)
			assert.Zero(t, created)
			var taskCount int64
			require.NoError(t, db.Model(&billingguard.BillingCompensationTask{}).Where("request_id = ?", requestID).Count(&taskCount).Error)
			assert.Equal(t, int64(1), taskCount)

			executePath := fmt.Sprintf("/api/ext/billingguard/compensation-tasks/%d/execute", task.Id)
			adminExecute, _ := request(http.MethodPost, executePath, adminBundle.AccessToken, `{"notes":"admin execute"}`)
			assert.Equal(t, http.StatusForbidden, adminExecute.Code)
			assert.Equal(t, billingguard.CompensationStatusUnverifiedCandidate, loadTask(task.Id).Status)

			confirmPath := fmt.Sprintf("/api/ext/billingguard/compensation-tasks/%d/confirm", task.Id)
			confirmResp, confirmBody := request(http.MethodPost, confirmPath, rootBundle.AccessToken, `{"amount":100,"notes":"t9 confirmed"}`)
			require.Equal(t, http.StatusOK, confirmResp.Code, confirmResp.Body.String())
			require.True(t, confirmBody.Success, confirmBody.Message)
			confirmed := loadTask(task.Id)
			assert.Equal(t, billingguard.CompensationStatusConfirmed, confirmed.Status)
			assert.Equal(t, 100, confirmed.Amount)

			cached, err := model.GetUserCache(user.Id)
			require.NoError(t, err)
			assert.Equal(t, tc.quotaAfterPreConsume, cached.Quota)
			cacheKey := fmt.Sprintf("user:%d", user.Id)
			server.HSet(cacheKey, "QuotaGeneration", "t9-generation")
			assert.Equal(t, fmt.Sprintf("%d", tc.quotaAfterPreConsume), server.HGet(cacheKey, "Quota"))

			executeResp, executeBody := request(http.MethodPost, executePath, rootBundle.AccessToken, `{"notes":"t9 executed"}`)
			require.Equal(t, http.StatusOK, executeResp.Code, executeResp.Body.String())
			require.True(t, executeBody.Success, executeBody.Message)
			executed := loadTask(task.Id)
			assert.Equal(t, billingguard.CompensationStatusExecuted, executed.Status)
			assert.Equal(t, root.Id, executed.ExecutedBy)
			assert.Equal(t, tc.quotaAfterCompensation, reloadBillingContractUser(t, db, user.Id).Quota)
			assert.Equal(t, fmt.Sprintf("%d", tc.quotaAfterCompensation), server.HGet(cacheKey, "Quota"))
			assert.Equal(t, "t9-generation", server.HGet(cacheKey, "QuotaGeneration"))

			repeatResp, repeatBody := request(http.MethodPost, executePath, rootBundle.AccessToken, `{"notes":"t9 repeat"}`)
			require.Equal(t, http.StatusOK, repeatResp.Code, repeatResp.Body.String())
			assert.False(t, repeatBody.Success)
			assert.Equal(t, tc.quotaAfterCompensation, reloadBillingContractUser(t, db, user.Id).Quota)
			assert.Equal(t, fmt.Sprintf("%d", tc.quotaAfterCompensation), server.HGet(cacheKey, "Quota"))
			assert.Equal(t, billingguard.CompensationStatusExecuted, loadTask(task.Id).Status)
		})
	}
}

// TestRealRedisQuotaCacheMatchesDatabase exercises the live Redis quota
// counters against SQL under concurrency. It only runs when EXT_REDIS_TEST_URL
// points at an isolated non-zero Redis database.
func TestRealRedisQuotaCacheMatchesDatabase(t *testing.T) {
	redisURL := strings.TrimSpace(os.Getenv("EXT_REDIS_TEST_URL"))
	if redisURL == "" {
		t.Skip("EXT_REDIS_TEST_URL not set")
	}
	opts, err := redis.ParseURL(redisURL)
	require.NoError(t, err)
	require.NotZero(t, opts.DB, "EXT_REDIS_TEST_URL must select a dedicated non-zero Redis DB")
	db := setupBillingContractDB(t, 20)
	client := redis.NewClient(opts)
	require.NoError(t, client.Ping(context.Background()).Err())
	require.NoError(t, client.FlushDB(context.Background()).Err())
	previousRedisEnabled, previousRDB := common.RedisEnabled, common.RDB
	previousSyncFrequency := common.SyncFrequency
	common.RedisEnabled, common.RDB = true, client
	common.SyncFrequency = 60
	t.Cleanup(func() {
		common.RedisEnabled, common.RDB = previousRedisEnabled, previousRDB
		common.SyncFrequency = previousSyncFrequency
		_ = client.Close()
	})
	common.BatchUpdateEnabled = false
	ctx := context.Background()

	t.Run("wallet boundary reservations never overspend", func(t *testing.T) {
		user := newBillingContractUser(t, db, 1000)
		_, err := model.GetUserCache(user.Id)
		require.NoError(t, err)
		var reserved atomic.Int64
		var wg sync.WaitGroup
		errs := make(chan error, 30)
		for range 30 {
			wg.Go(func() {
				ok, err := model.TryReserveUserQuota(user.Id, 100)
				if err != nil {
					errs <- err
					return
				}
				if ok {
					reserved.Add(1)
				}
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}
		assert.EqualValues(t, 10, reserved.Load())
		var stored model.User
		require.NoError(t, db.First(&stored, user.Id).Error)
		assert.Equal(t, 0, stored.Quota)
		cachedQuota, err := client.HGet(ctx, fmt.Sprintf("user:%d", user.Id), "Quota").Int()
		require.NoError(t, err)
		assert.Equal(t, 0, cachedQuota)
	})

	t.Run("token boundary reservations never overspend", func(t *testing.T) {
		user := newBillingContractUser(t, db, 1000)
		token := newBillingContractToken(t, db, user.Id, billingContractKey("real-redis-token"), 1000, false)
		_, err := model.GetTokenByKey(token.Key, false)
		require.NoError(t, err)
		var reserved atomic.Int64
		var wg sync.WaitGroup
		errs := make(chan error, 30)
		for range 30 {
			wg.Go(func() {
				ok, err := model.TryReserveTokenQuota(token.Id, token.Key, 100, false)
				if err != nil {
					errs <- err
					return
				}
				if ok {
					reserved.Add(1)
				}
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}
		assert.EqualValues(t, 10, reserved.Load())
		var stored model.Token
		require.NoError(t, db.First(&stored, token.Id).Error)
		assert.Equal(t, 0, stored.RemainQuota)
		assert.Equal(t, 1000, stored.UsedQuota)
		cacheKey := "token:" + common.GenerateHMAC(token.Key)
		cachedRemain, err := client.HGet(ctx, cacheKey, "RemainQuota").Int()
		require.NoError(t, err)
		cachedUsed, err := client.HGet(ctx, cacheKey, "UsedQuota").Int()
		require.NoError(t, err)
		assert.Equal(t, 0, cachedRemain)
		assert.Equal(t, 1000, cachedUsed)
	})

	t.Run("concurrent reserve and settle keeps cache and database aligned", func(t *testing.T) {
		user := newBillingContractUser(t, db, 1_000_000)
		token := newBillingContractToken(t, db, user.Id, billingContractKey("real-redis-pair"), 1_000_000, false)
		_, err := model.GetUserCache(user.Id)
		require.NoError(t, err)
		_, err = model.GetTokenByKey(token.Key, false)
		require.NoError(t, err)
		var wg sync.WaitGroup
		errs := make(chan error, 30)
		for range 30 {
			wg.Go(func() {
				ok, err := model.TryReserveUserQuota(user.Id, 100)
				if err != nil || !ok {
					errs <- fmt.Errorf("wallet reserve ok=%v err=%w", ok, err)
					return
				}
				ok, err = model.TryReserveTokenQuota(token.Id, token.Key, 100, false)
				if err != nil || !ok {
					errs <- fmt.Errorf("token reserve ok=%v err=%w", ok, err)
					return
				}
				if err := model.SettleWalletQuota(user.Id, 50, &model.SettlementToken{ID: token.Id, Key: token.Key}); err != nil {
					errs <- err
				}
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}
		var storedUser model.User
		require.NoError(t, db.First(&storedUser, user.Id).Error)
		var storedToken model.Token
		require.NoError(t, db.First(&storedToken, token.Id).Error)
		assert.Equal(t, 995_500, storedUser.Quota)
		assert.Equal(t, 995_500, storedToken.RemainQuota)
		assert.Equal(t, 4_500, storedToken.UsedQuota)
		cachedQuota, err := client.HGet(ctx, fmt.Sprintf("user:%d", user.Id), "Quota").Int()
		require.NoError(t, err)
		assert.Equal(t, storedUser.Quota, cachedQuota)
		cacheKey := "token:" + common.GenerateHMAC(token.Key)
		cachedRemain, err := client.HGet(ctx, cacheKey, "RemainQuota").Int()
		require.NoError(t, err)
		cachedUsed, err := client.HGet(ctx, cacheKey, "UsedQuota").Int()
		require.NoError(t, err)
		assert.Equal(t, storedToken.RemainQuota, cachedRemain)
		assert.Equal(t, storedToken.UsedQuota, cachedUsed)
	})
}

func TestBillingContractT1UnlimitedTokenUsedQuotaCrossesMaxQuota(t *testing.T) {
	db := setupBillingContractDB(t, 4)
	user := newBillingContractUser(t, db, 100_000)
	key := billingContractKey("t1-token")
	token := newBillingContractToken(t, db, user.Id, key, 1_000, true)
	initialUsed := common.MaxQuota - 10
	require.NoError(t, db.Model(&model.Token{}).Where("id = ?", token.Id).Update("used_quota", initialUsed).Error)

	for i, actual := range []int{20, 50} {
		c := newBillingContractContext()
		info := newBillingContractInfo(user.Id, token.Id, key, billingContractKey(fmt.Sprintf("t1-req-%d", i)), "wallet_only", true)
		require.Nil(t, service.PreConsumeBilling(c, 0, info))
		require.NoError(t, service.SettleBilling(c, info, actual))
	}

	storedToken := reloadBillingContractToken(t, db, token.Id)
	storedUser := reloadBillingContractUser(t, db, user.Id)
	assert.Equal(t, initialUsed+70, storedToken.UsedQuota)
	assert.Greater(t, storedToken.UsedQuota, common.MaxQuota)
	assert.Equal(t, 930, storedToken.RemainQuota)
	assert.Equal(t, 99_930, storedUser.Quota)
	assert.Equal(t, common.TokenStatusEnabled, storedToken.Status)

	validated, err := model.ValidateUserToken(key)
	require.NoError(t, err)
	assert.Equal(t, token.Id, validated.Id)
	assert.True(t, validated.UnlimitedQuota)
}

func TestBillingContractT2NormalTokenConcurrentReservationAndExhaustion(t *testing.T) {
	db := setupBillingContractDB(t, 8)
	user := newBillingContractUser(t, db, 1_000_000)
	key := billingContractKey("t2-token")
	token := newBillingContractToken(t, db, user.Id, key, 100, false)

	const attempts = 10
	const preConsume = 30
	type attemptResult struct {
		ctx  *gin.Context
		info *relaycommon.RelayInfo
		err  *types.NewAPIError
	}
	results := make([]attemptResult, attempts)
	contexts := make([]*gin.Context, attempts)
	for i := range contexts {
		contexts[i] = newBillingContractContext()
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range attempts {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			info := newBillingContractInfo(user.Id, token.Id, key, billingContractKey(fmt.Sprintf("t2-req-%d", i)), "wallet_only", false)
			apiErr := service.PreConsumeBilling(contexts[i], preConsume, info)
			results[i] = attemptResult{ctx: contexts[i], info: info, err: apiErr}
		}(i)
	}
	close(start)
	wg.Wait()

	successes := 0
	failures := 0
	for _, result := range results {
		if result.err == nil {
			successes++
			require.NotNil(t, result.info.Billing)
			require.NoError(t, service.SettleBilling(result.ctx, result.info, preConsume))
			continue
		}
		failures++
		assert.Equal(t, http.StatusForbidden, result.err.StatusCode)
		assert.Equal(t, types.ErrorCodePreConsumeTokenQuotaFailed, result.err.GetErrorCode())
	}
	assert.Equal(t, 3, successes)
	assert.Equal(t, 7, failures)

	storedToken := reloadBillingContractToken(t, db, token.Id)
	storedUser := reloadBillingContractUser(t, db, user.Id)
	assert.Equal(t, 10, storedToken.RemainQuota)
	assert.Equal(t, 90, storedToken.UsedQuota)
	assert.Equal(t, 999_910, storedUser.Quota)

	rejectedCtx := newBillingContractContext()
	rejectedInfo := newBillingContractInfo(user.Id, token.Id, key, billingContractKey("t2-rejected"), "wallet_only", false)
	rejectedErr := service.PreConsumeBilling(rejectedCtx, preConsume, rejectedInfo)
	require.NotNil(t, rejectedErr)
	assert.Equal(t, http.StatusForbidden, rejectedErr.StatusCode)
	storedToken = reloadBillingContractToken(t, db, token.Id)
	assert.Equal(t, 10, storedToken.RemainQuota)

	drainCtx := newBillingContractContext()
	drainInfo := newBillingContractInfo(user.Id, token.Id, key, billingContractKey("t2-drain"), "wallet_only", false)
	require.Nil(t, service.PreConsumeBilling(drainCtx, 10, drainInfo))
	require.NoError(t, service.SettleBilling(drainCtx, drainInfo, 10))
	storedToken = reloadBillingContractToken(t, db, token.Id)
	assert.Equal(t, 0, storedToken.RemainQuota)
	assert.Equal(t, 100, storedToken.UsedQuota)

	_, err := model.ValidateUserToken(key)
	require.Error(t, err)
	storedToken = reloadBillingContractToken(t, db, token.Id)
	assert.Equal(t, common.TokenStatusExhausted, storedToken.Status)
	assert.GreaterOrEqual(t, storedToken.RemainQuota, 0)

	afterExhaustionCtx := newBillingContractContext()
	afterExhaustionInfo := newBillingContractInfo(user.Id, token.Id, key, billingContractKey("t2-after-exhaustion"), "wallet_only", false)
	afterExhaustionErr := service.PreConsumeBilling(afterExhaustionCtx, 10, afterExhaustionInfo)
	require.NotNil(t, afterExhaustionErr)
	assert.Equal(t, http.StatusForbidden, afterExhaustionErr.StatusCode)
	_, err = model.ValidateUserToken(key)
	require.Error(t, err)
}

func TestBillingContractT3SettlementRollsBackWalletAndTokenTogether(t *testing.T) {
	db := setupBillingContractDB(t, 4)
	user := newBillingContractUser(t, db, 1_000)
	key := billingContractKey("t3-token")
	token := newBillingContractToken(t, db, user.Id, key, 1_000, false)
	c := newBillingContractContext()
	info := newBillingContractInfo(user.Id, token.Id, key, billingContractKey("t3-req"), "wallet_only", false)
	require.Nil(t, service.PreConsumeBilling(c, 100, info))

	storedUser := reloadBillingContractUser(t, db, user.Id)
	storedToken := reloadBillingContractToken(t, db, token.Id)
	assert.Equal(t, 900, storedUser.Quota)
	assert.Equal(t, 900, storedToken.RemainQuota)
	assert.Equal(t, 100, storedToken.UsedQuota)

	injectedErr := errors.New("injected token settlement write failure")
	callbackName := billingContractKey("fail-token-update")
	updates := db.Callback().Update()
	require.NoError(t, updates.After("gorm:update").Before("gorm:commit_or_rollback_transaction").Register(callbackName, func(tx *gorm.DB) {
		if _, ok := tx.Statement.Model.(*model.Token); ok {
			tx.AddError(injectedErr)
		}
	}))
	settleErr := service.SettleBilling(c, info, 200)
	require.ErrorIs(t, settleErr, injectedErr)
	require.NoError(t, updates.Remove(callbackName))

	storedUser = reloadBillingContractUser(t, db, user.Id)
	storedToken = reloadBillingContractToken(t, db, token.Id)
	assert.Equal(t, 900, storedUser.Quota)
	assert.Equal(t, 900, storedToken.RemainQuota)
	assert.Equal(t, 100, storedToken.UsedQuota)

	retryErr := service.SettleBilling(c, info, 201)
	require.ErrorContains(t, retryErr, "cannot change quota during settlement retry")
	require.NoError(t, service.SettleBilling(c, info, 200))

	storedUser = reloadBillingContractUser(t, db, user.Id)
	storedToken = reloadBillingContractToken(t, db, token.Id)
	assert.Equal(t, 800, storedUser.Quota)
	assert.Equal(t, 800, storedToken.RemainQuota)
	assert.Equal(t, 200, storedToken.UsedQuota)

	invalidTokenErr := model.SettleWalletQuota(user.Id, 50, &model.SettlementToken{ID: 9_999_999, Key: "missing-t3-token"})
	require.Error(t, invalidTokenErr)
	storedUser = reloadBillingContractUser(t, db, user.Id)
	storedToken = reloadBillingContractToken(t, db, token.Id)
	assert.Equal(t, 800, storedUser.Quota)
	assert.Equal(t, 800, storedToken.RemainQuota)
	assert.Equal(t, 200, storedToken.UsedQuota)
}

func TestBillingContractT4SubscriptionSettlementCapsAtPlanTotal(t *testing.T) {
	db := setupBillingContractDB(t, 4)
	user := newBillingContractUser(t, db, 0)
	key := billingContractKey("t4-token")
	token := newBillingContractToken(t, db, user.Id, key, 5_000, false)
	_, sub := newBillingContractSubscription(t, db, user.Id, 1_000, 0, false, time.Hour)
	c := newBillingContractContext()
	info := newBillingContractInfo(user.Id, token.Id, key, billingContractKey("t4-req"), "subscription_only", false)
	require.Nil(t, service.PreConsumeBilling(c, 100, info))

	storedSub := reloadBillingContractSubscription(t, db, sub.Id)
	storedToken := reloadBillingContractToken(t, db, token.Id)
	assert.Equal(t, int64(100), storedSub.AmountUsed)
	assert.Equal(t, 4_900, storedToken.RemainQuota)
	assert.Equal(t, 100, storedToken.UsedQuota)

	require.NoError(t, service.SettleBilling(c, info, 1_200))
	storedSub = reloadBillingContractSubscription(t, db, sub.Id)
	storedToken = reloadBillingContractToken(t, db, token.Id)
	assert.Equal(t, int64(1_000), storedSub.AmountUsed)
	assert.Equal(t, int64(900), info.SubscriptionPostDelta)
	assert.Equal(t, 3_800, storedToken.RemainQuota)
	assert.Equal(t, 1_200, storedToken.UsedQuota)

	require.NoError(t, service.SettleBilling(c, info, 1_200))
	storedSub = reloadBillingContractSubscription(t, db, sub.Id)
	storedToken = reloadBillingContractToken(t, db, token.Id)
	assert.Equal(t, int64(1_000), storedSub.AmountUsed)
	assert.Equal(t, int64(900), info.SubscriptionPostDelta)
	assert.Equal(t, 3_800, storedToken.RemainQuota)
	assert.Equal(t, 1_200, storedToken.UsedQuota)

	nextCtx := newBillingContractContext()
	nextInfo := newBillingContractInfo(user.Id, token.Id, key, billingContractKey("t4-next"), "subscription_only", false)
	nextErr := service.PreConsumeBilling(nextCtx, 10, nextInfo)
	require.NotNil(t, nextErr)
	assert.Equal(t, http.StatusForbidden, nextErr.StatusCode)
	assert.Equal(t, types.ErrorCodeInsufficientUserQuota, nextErr.GetErrorCode())
	assert.Nil(t, nextInfo.Billing)

	var rejectedRecords int64
	require.NoError(t, db.Model(&model.SubscriptionPreConsumeRecord{}).Where("request_id = ?", nextInfo.RequestId).Count(&rejectedRecords).Error)
	assert.Zero(t, rejectedRecords)
	storedUser := reloadBillingContractUser(t, db, user.Id)
	assert.Zero(t, storedUser.Quota)
}

func TestBillingContractT5ConcurrentSubscriptionRefundsAreIdempotent(t *testing.T) {
	db := setupBillingContractDB(t, 8)
	user := newBillingContractUser(t, db, 0)
	key := billingContractKey("t5-token")
	token := newBillingContractToken(t, db, user.Id, key, 1_000, false)
	_, sub := newBillingContractSubscription(t, db, user.Id, 2_000, 500, false, time.Hour)

	sessionRequestID := billingContractKey("t5-session")
	sessionCtx := newBillingContractContext()
	sessionInfo := newBillingContractInfo(user.Id, token.Id, key, sessionRequestID, "subscription_only", false)
	require.Nil(t, service.PreConsumeBilling(sessionCtx, 100, sessionInfo))
	assert.Equal(t, int64(600), reloadBillingContractSubscription(t, db, sub.Id).AmountUsed)
	assert.Equal(t, 900, reloadBillingContractToken(t, db, token.Id).RemainQuota)

	refundContexts := make([]*gin.Context, 10)
	for i := range refundContexts {
		refundContexts[i] = newBillingContractContext()
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range refundContexts {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			sessionInfo.Billing.Refund(refundContexts[i])
		}(i)
	}
	close(start)
	wg.Wait()
	waitBillingContractRefunds(t)

	assert.Equal(t, int64(500), reloadBillingContractSubscription(t, db, sub.Id).AmountUsed)
	storedToken := reloadBillingContractToken(t, db, token.Id)
	assert.Equal(t, 1_000, storedToken.RemainQuota)
	assert.Zero(t, storedToken.UsedQuota)
	record := reloadBillingContractPreConsume(t, db, sessionRequestID)
	assert.Equal(t, "refunded", record.Status)
	assert.False(t, sessionInfo.Billing.NeedsRefund())

	require.NoError(t, service.SettleBilling(sessionCtx, sessionInfo, 100))
	assert.Equal(t, int64(500), reloadBillingContractSubscription(t, db, sub.Id).AmountUsed)
	assert.Equal(t, 1_000, reloadBillingContractToken(t, db, token.Id).RemainQuota)

	dbRequestID := billingContractKey("t5-db")
	dbCtx := newBillingContractContext()
	dbInfo := newBillingContractInfo(user.Id, token.Id, key, dbRequestID, "subscription_only", false)
	require.Nil(t, service.PreConsumeBilling(dbCtx, 100, dbInfo))
	assert.Equal(t, int64(600), reloadBillingContractSubscription(t, db, sub.Id).AmountUsed)

	dbErrors := make([]error, 10)
	start = make(chan struct{})
	for i := range dbErrors {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			dbErrors[i] = model.RefundSubscriptionPreConsume(dbRequestID)
		}(i)
	}
	close(start)
	wg.Wait()
	for i, err := range dbErrors {
		assert.NoError(t, err, "refund goroutine %d", i)
	}
	assert.Equal(t, int64(500), reloadBillingContractSubscription(t, db, sub.Id).AmountUsed)
	dbRecord := reloadBillingContractPreConsume(t, db, dbRequestID)
	assert.Equal(t, "refunded", dbRecord.Status)
	assert.Equal(t, 900, reloadBillingContractToken(t, db, token.Id).RemainQuota)
}

func TestBillingContractT6TrustQuotaBoundary(t *testing.T) {
	db := setupBillingContractDB(t, 4)
	assert.Equal(t, 10.0, operation_setting.GetQuotaSetting().TrustQuotaUSD)
	unit := int(common.QuotaPerUnit)
	const preConsume = 1_000

	cases := []struct {
		name      string
		threshold float64
		wallet    int
		token     int
		unlimited bool
		wantHeld  int
	}{
		{name: "above threshold bypasses reservation", threshold: 10, wallet: 11 * unit, token: 11 * unit, wantHeld: 0},
		{name: "wallet equals threshold holds reservation", threshold: 10, wallet: 10 * unit, token: 11 * unit, wantHeld: preConsume},
		{name: "token equals threshold holds reservation", threshold: 10, wallet: 11 * unit, token: 10 * unit, wantHeld: preConsume},
		{name: "zero threshold disables bypass", threshold: 0, wallet: 11 * unit, token: 11 * unit, wantHeld: preConsume},
		{name: "unlimited token bypasses with above-threshold wallet", threshold: 10, wallet: 11 * unit, token: 0, unlimited: true, wantHeld: 0},
		{name: "fractional threshold compares exact quota", threshold: 10.5, wallet: 5_250_001, token: 5_250_001, wantHeld: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			operation_setting.GetQuotaSetting().TrustQuotaUSD = tc.threshold
			user := newBillingContractUser(t, db, tc.wallet)
			key := billingContractKey("t6-token")
			token := newBillingContractToken(t, db, user.Id, key, tc.token, tc.unlimited)
			c := newBillingContractContext()
			c.Set("token_quota", tc.token)
			info := newBillingContractInfo(user.Id, token.Id, key, billingContractKey("t6-req"), "wallet_only", tc.unlimited)
			require.Nil(t, service.PreConsumeBilling(c, preConsume, info))
			assert.Equal(t, tc.wantHeld, info.FinalPreConsumedQuota)
			assert.Equal(t, tc.wallet-tc.wantHeld, reloadBillingContractUser(t, db, user.Id).Quota)
			storedToken := reloadBillingContractToken(t, db, token.Id)
			assert.Equal(t, tc.token-tc.wantHeld, storedToken.RemainQuota)
			assert.Equal(t, tc.wantHeld, storedToken.UsedQuota)
		})
	}

	t.Run("trusted request settlement may drive wallet and token negative", func(t *testing.T) {
		operation_setting.GetQuotaSetting().TrustQuotaUSD = 10
		user := newBillingContractUser(t, db, 11*unit)
		key := billingContractKey("t6-large-token")
		token := newBillingContractToken(t, db, user.Id, key, 11*unit, false)
		c := newBillingContractContext()
		c.Set("token_quota", 11*unit)
		info := newBillingContractInfo(user.Id, token.Id, key, billingContractKey("t6-large-req"), "wallet_only", false)
		require.Nil(t, service.PreConsumeBilling(c, preConsume, info))
		require.Zero(t, info.FinalPreConsumedQuota)

		const actual = 500 * 500_000
		require.NoError(t, service.SettleBilling(c, info, actual))
		storedUser := reloadBillingContractUser(t, db, user.Id)
		storedToken := reloadBillingContractToken(t, db, token.Id)
		assert.Equal(t, 11*unit-actual, storedUser.Quota)
		assert.Negative(t, storedUser.Quota)
		assert.Equal(t, 11*unit-actual, storedToken.RemainQuota)
		assert.Equal(t, actual, storedToken.UsedQuota)
	})
}

func TestBillingContractT7RetryTopUpFailureKeepsSessionState(t *testing.T) {
	db := setupBillingContractDB(t, 4)

	t.Run("insufficient top-up leaves reservation intact for settlement", func(t *testing.T) {
		user := newBillingContractUser(t, db, 150)
		key := billingContractKey("t7-settle-token")
		token := newBillingContractToken(t, db, user.Id, key, 1_000, false)
		c := newBillingContractContext()
		info := newBillingContractInfo(user.Id, token.Id, key, billingContractKey("t7-settle-req"), "wallet_only", false)
		require.Nil(t, service.PreConsumeBilling(c, 100, info))
		assert.Equal(t, 100, info.FinalPreConsumedQuota)

		topUpErr := service.PreConsumeBilling(c, 200, info)
		require.NotNil(t, topUpErr)
		assert.Equal(t, http.StatusForbidden, topUpErr.StatusCode)
		assert.Equal(t, types.ErrorCodeInsufficientUserQuota, topUpErr.GetErrorCode())
		assert.Equal(t, 100, info.FinalPreConsumedQuota)
		assert.Equal(t, 50, reloadBillingContractUser(t, db, user.Id).Quota)
		storedToken := reloadBillingContractToken(t, db, token.Id)
		assert.Equal(t, 900, storedToken.RemainQuota)
		assert.Equal(t, 100, storedToken.UsedQuota)

		require.NoError(t, service.SettleBilling(c, info, 100))
		assert.Equal(t, 50, reloadBillingContractUser(t, db, user.Id).Quota)
		storedToken = reloadBillingContractToken(t, db, token.Id)
		assert.Equal(t, 900, storedToken.RemainQuota)
		assert.Equal(t, 100, storedToken.UsedQuota)
	})

	t.Run("insufficient top-up leaves refund path intact", func(t *testing.T) {
		user := newBillingContractUser(t, db, 150)
		key := billingContractKey("t7-refund-token")
		token := newBillingContractToken(t, db, user.Id, key, 1_000, false)
		c := newBillingContractContext()
		info := newBillingContractInfo(user.Id, token.Id, key, billingContractKey("t7-refund-req"), "wallet_only", false)
		require.Nil(t, service.PreConsumeBilling(c, 100, info))

		topUpErr := service.PreConsumeBilling(c, 200, info)
		require.NotNil(t, topUpErr)
		assert.Equal(t, http.StatusForbidden, topUpErr.StatusCode)
		require.True(t, info.Billing.NeedsRefund())

		refundCtx := newBillingContractContext()
		info.Billing.Refund(refundCtx)
		waitBillingContractRefunds(t)
		assert.Equal(t, 150, reloadBillingContractUser(t, db, user.Id).Quota)
		storedToken := reloadBillingContractToken(t, db, token.Id)
		assert.Equal(t, 1_000, storedToken.RemainQuota)
		assert.Zero(t, storedToken.UsedQuota)
		assert.False(t, info.Billing.NeedsRefund())

		require.NoError(t, service.SettleBilling(c, info, 100))
		assert.Equal(t, 150, reloadBillingContractUser(t, db, user.Id).Quota)
		assert.Equal(t, 1_000, reloadBillingContractToken(t, db, token.Id).RemainQuota)
	})

	t.Run("image top-up enforces available wallet after trusted bypass", func(t *testing.T) {
		operation_setting.GetQuotaSetting().TrustQuotaUSD = 10
		unit := int(common.QuotaPerUnit)
		user := newBillingContractUser(t, db, 11*unit)
		key := billingContractKey("t7-image-token")
		token := newBillingContractToken(t, db, user.Id, key, 11*unit, false)
		c := newBillingContractContext()
		c.Set("token_quota", 11*unit)
		info := newBillingContractInfo(user.Id, token.Id, key, billingContractKey("t7-image-req"), "wallet_only", false)
		require.Nil(t, service.PreConsumeBilling(c, 1_000, info))
		require.Zero(t, info.FinalPreConsumedQuota)

		info.ImageRequestCount = 1
		topUpErr := service.PreConsumeBilling(c, 6_000_000, info)
		require.NotNil(t, topUpErr)
		assert.Equal(t, http.StatusForbidden, topUpErr.StatusCode)
		assert.Equal(t, types.ErrorCodeInsufficientUserQuota, topUpErr.GetErrorCode())
		assert.Zero(t, info.FinalPreConsumedQuota)
		assert.Equal(t, 11*unit, reloadBillingContractUser(t, db, user.Id).Quota)
		storedToken := reloadBillingContractToken(t, db, token.Id)
		assert.Equal(t, 11*unit, storedToken.RemainQuota)
		assert.Zero(t, storedToken.UsedQuota)

		require.NoError(t, service.SettleBilling(c, info, 1_000))
		assert.Equal(t, 11*unit-1_000, reloadBillingContractUser(t, db, user.Id).Quota)
		storedToken = reloadBillingContractToken(t, db, token.Id)
		assert.Equal(t, 11*unit-1_000, storedToken.RemainQuota)
		assert.Equal(t, 1_000, storedToken.UsedQuota)
	})
}
