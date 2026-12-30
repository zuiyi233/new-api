package concurrency

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func intPtr(value int) *int {
	return &value
}

func resetSettingForTest(t *testing.T) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	previous := setting
	setting = Setting{
		Enabled:                  false,
		GlobalDefaultConcurrency: DefaultGlobalDefaultConcurrency,
		CodeOverridePolicy:       DefaultCodeOverridePolicy,
		CounterTtlSeconds:        DefaultCounterTtlSeconds,
		QueueWaitMs:              DefaultQueueWaitMs,
	}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		setting = previous
		common.OptionMapRWMutex.Unlock()
	})
}

func withSetting(t *testing.T, value Setting) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	setting = value
	common.OptionMapRWMutex.Unlock()
}

func openConcurrencyTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	resetSettingForTest(t)
	previousDB := model.DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedis := common.RedisEnabled
	previousErrorWriter := gin.DefaultErrorWriter

	gin.DefaultErrorWriter = io.Discard
	common.RedisEnabled = false
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	model.DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		model.DB = previousDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.RedisEnabled = previousRedis
		gin.DefaultErrorWriter = previousErrorWriter
		_ = sqlDB.Close()
	})
	return db
}

func setupConcurrencyDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := openConcurrencyTestDB(t)
	require.NoError(t, db.AutoMigrate(&UserConcurrencyGrant{}, &UserConcurrencyOverride{}))
	return db
}

func loadOverrides(t *testing.T, db *gorm.DB) map[int]UserConcurrencyOverride {
	t.Helper()
	var rows []UserConcurrencyOverride
	require.NoError(t, db.Find(&rows).Error)
	result := make(map[int]UserConcurrencyOverride, len(rows))
	for _, row := range rows {
		result[row.UserId] = row
	}
	return result
}

func TestMigrateFreshAndLegacyOverrides(t *testing.T) {
	t.Run("fresh without users table", func(t *testing.T) {
		db := openConcurrencyTestDB(t)
		module := New()
		require.Len(t, module.Models(), 2)
		require.NoError(t, module.Migrate(context.Background(), db))
		require.NoError(t, module.Migrate(context.Background(), db))
		assert.True(t, db.Migrator().HasTable("user_concurrency_grants"))
		assert.True(t, db.Migrator().HasTable("ext_user_concurrency"))
		require.Error(t, Migrate(context.Background(), nil))
	})

	t.Run("users without concurrency_override column", func(t *testing.T) {
		db := openConcurrencyTestDB(t)
		require.NoError(t, db.Exec("CREATE TABLE users (id integer primary key, username text)").Error)
		require.NoError(t, db.Exec("INSERT INTO users (id, username) VALUES (1, 'alice')").Error)
		require.NoError(t, Migrate(context.Background(), db))
		require.NoError(t, Migrate(context.Background(), db))
		assert.True(t, db.Migrator().HasColumn("users", "username"))
		assert.False(t, db.Migrator().HasColumn("users", "concurrency_override"))
	})

	t.Run("legacy values copied once without overwriting ext rows", func(t *testing.T) {
		db := openConcurrencyTestDB(t)
		require.NoError(t, db.Exec("CREATE TABLE users (id integer primary key, username text, concurrency_override integer)").Error)
		require.NoError(t, db.Exec("INSERT INTO users (id, username, concurrency_override) VALUES (1, 'a', 5), (2, 'b', NULL), (3, 'c', 0), (4, 'd', 8)").Error)
		require.NoError(t, Migrate(context.Background(), db))

		rows := loadOverrides(t, db)
		require.Len(t, rows, 3)
		require.NotNil(t, rows[1].ConcurrencyOverride)
		require.NotNil(t, rows[3].ConcurrencyOverride)
		require.NotNil(t, rows[4].ConcurrencyOverride)
		assert.Equal(t, 5, *rows[1].ConcurrencyOverride)
		assert.Equal(t, 0, *rows[3].ConcurrencyOverride)
		assert.Equal(t, 8, *rows[4].ConcurrencyOverride)
		_, hasUser2 := rows[2]
		assert.False(t, hasUser2)
		override, err := GetUserConcurrencyOverride(3)
		require.NoError(t, err)
		assert.Nil(t, override)

		require.NoError(t, SetUserConcurrencyOverride(4, intPtr(3)))
		require.NoError(t, db.Exec("UPDATE users SET concurrency_override = 99 WHERE id = 1").Error)
		require.NoError(t, db.Exec("INSERT INTO users (id, username, concurrency_override) VALUES (5, 'e', 7)").Error)
		require.NoError(t, Migrate(context.Background(), db))
		require.NoError(t, Migrate(context.Background(), db))

		rows = loadOverrides(t, db)
		require.Len(t, rows, 4)
		require.NotNil(t, rows[1].ConcurrencyOverride)
		require.NotNil(t, rows[4].ConcurrencyOverride)
		require.NotNil(t, rows[5].ConcurrencyOverride)
		assert.Equal(t, 5, *rows[1].ConcurrencyOverride)
		assert.Equal(t, 3, *rows[4].ConcurrencyOverride)
		assert.Equal(t, 7, *rows[5].ConcurrencyOverride)

		var legacyValues []int
		require.NoError(t, db.Raw("SELECT concurrency_override FROM users WHERE id IN (1, 4, 5) ORDER BY id").Scan(&legacyValues).Error)
		assert.Equal(t, []int{99, 8, 7}, legacyValues)
		assert.True(t, db.Migrator().HasColumn("users", "concurrency_override"))
	})
}

func TestValidateUserConcurrencyGrant(t *testing.T) {
	require.Error(t, ValidateUserConcurrencyGrant(nil))
	require.Error(t, ValidateUserConcurrencyGrant(&UserConcurrencyGrant{UserId: 0, Value: 1}))
	require.Error(t, ValidateUserConcurrencyGrant(&UserConcurrencyGrant{UserId: 1, Value: 0}))
	require.Error(t, ValidateUserConcurrencyGrant(&UserConcurrencyGrant{UserId: 1, Value: -2}))

	before := common.GetTimestamp()
	grant := &UserConcurrencyGrant{UserId: 1, Value: 3, Mode: " OVERRIDE ", Status: "Revoked"}
	require.NoError(t, ValidateUserConcurrencyGrant(grant))
	assert.Equal(t, ModeOverride, grant.Mode)
	assert.Equal(t, StatusRevoked, grant.Status)
	assert.GreaterOrEqual(t, grant.StartsAt, before)
	assert.LessOrEqual(t, grant.StartsAt, common.GetTimestamp())

	defaults := &UserConcurrencyGrant{UserId: 2, Value: 1, Mode: "unknown", Status: "unknown"}
	require.NoError(t, ValidateUserConcurrencyGrant(defaults))
	assert.Equal(t, ModeStack, defaults.Mode)
	assert.Equal(t, StatusActive, defaults.Status)

	require.Error(t, ValidateUserConcurrencyGrant(&UserConcurrencyGrant{UserId: 1, Value: 1, StartsAt: 100, ExpiresAt: 99}))
	require.NoError(t, ValidateUserConcurrencyGrant(&UserConcurrencyGrant{UserId: 1, Value: 1, StartsAt: 100, ExpiresAt: 100}))
	require.NoError(t, ValidateUserConcurrencyGrant(&UserConcurrencyGrant{UserId: 1, Value: 1, StartsAt: 100}))
}

func TestCreateUserConcurrencyGrantTx(t *testing.T) {
	db := setupConcurrencyDB(t)
	require.Error(t, CreateUserConcurrencyGrantTx(nil, &UserConcurrencyGrant{UserId: 1, Value: 1}))
	require.Error(t, CreateUserConcurrencyGrantTx(db, nil))

	var created *UserConcurrencyGrant
	err := db.Transaction(func(tx *gorm.DB) error {
		created = &UserConcurrencyGrant{UserId: 1, Value: 4, Notes: "tx"}
		return CreateUserConcurrencyGrantTx(tx, created)
	})
	require.NoError(t, err)
	require.NotZero(t, created.Id)
	assert.Equal(t, ModeStack, created.Mode)
	assert.Equal(t, StatusActive, created.Status)
	assert.NotZero(t, created.CreatedAt)
	assert.NotZero(t, created.UpdatedAt)
	var stored UserConcurrencyGrant
	require.NoError(t, db.First(&stored, created.Id).Error)
	assert.Equal(t, 4, stored.Value)

	rollbackErr := errors.New("rollback")
	err = db.Transaction(func(tx *gorm.DB) error {
		if createErr := CreateUserConcurrencyGrantTx(tx, &UserConcurrencyGrant{UserId: 2, Value: 9}); createErr != nil {
			return createErr
		}
		return rollbackErr
	})
	require.ErrorIs(t, err, rollbackErr)
	var count int64
	require.NoError(t, db.Model(&UserConcurrencyGrant{}).Where("user_id = ?", 2).Count(&count).Error)
	assert.Zero(t, count)
}

func TestGetActiveUserConcurrencyGrants(t *testing.T) {
	db := setupConcurrencyDB(t)
	now := int64(1000)
	insert := func(grant *UserConcurrencyGrant) {
		t.Helper()
		grant.Mode = ModeStack
		grant.Status = StatusActive
		grant.Value = 1
		require.NoError(t, CreateUserConcurrencyGrantTx(db, grant))
	}
	insert(&UserConcurrencyGrant{UserId: 1, StartsAt: 900, CreatedAt: 10})
	insert(&UserConcurrencyGrant{UserId: 1, StartsAt: 900, ExpiresAt: 1000, CreatedAt: 30})
	insert(&UserConcurrencyGrant{UserId: 1, StartsAt: 900, ExpiresAt: 1001, CreatedAt: 30})
	insert(&UserConcurrencyGrant{UserId: 1, StartsAt: 900, ExpiresAt: 999, CreatedAt: 50})
	insert(&UserConcurrencyGrant{UserId: 1, StartsAt: 1001, CreatedAt: 60})
	require.NoError(t, CreateUserConcurrencyGrantTx(db, &UserConcurrencyGrant{
		UserId: 1, Mode: ModeStack, Value: 1, StartsAt: 900, Status: StatusRevoked,
	}))
	require.NoError(t, CreateUserConcurrencyGrantTx(db, &UserConcurrencyGrant{
		UserId: 1, Mode: ModeStack, Value: 1, StartsAt: 900, Status: StatusExpired,
	}))
	insert(&UserConcurrencyGrant{UserId: 2, StartsAt: 900})

	grants, err := GetActiveUserConcurrencyGrants(1, now)
	require.NoError(t, err)
	require.Len(t, grants, 3)
	assert.Equal(t, int64(30), grants[0].CreatedAt)
	assert.Equal(t, int64(30), grants[1].CreatedAt)
	assert.Greater(t, grants[0].Id, grants[1].Id)
	assert.Equal(t, int64(10), grants[2].CreatedAt)
	_, err = GetActiveUserConcurrencyGrants(0, now)
	require.Error(t, err)
}

func TestComputeUserConcurrencyBenefit(t *testing.T) {
	db := setupConcurrencyDB(t)
	now := int64(1000)
	seed := func(grant *UserConcurrencyGrant) {
		t.Helper()
		require.NoError(t, CreateUserConcurrencyGrantTx(db, grant))
	}
	seed(&UserConcurrencyGrant{UserId: 1, Mode: ModeStack, Value: 2, StartsAt: 900, CreatedAt: 100})
	seed(&UserConcurrencyGrant{UserId: 1, Mode: ModeStack, Value: 3, StartsAt: 900, CreatedAt: 200})
	seed(&UserConcurrencyGrant{UserId: 1, Mode: "unknown", Value: 4, StartsAt: 900, CreatedAt: 300})
	seed(&UserConcurrencyGrant{UserId: 1, Mode: ModeOverride, Value: 9, StartsAt: 900, CreatedAt: 400})
	seed(&UserConcurrencyGrant{UserId: 1, Mode: ModeOverride, Value: 5, StartsAt: 900, CreatedAt: 500})
	seed(&UserConcurrencyGrant{UserId: 1, Mode: ModeOverride, Value: 7, StartsAt: 900, CreatedAt: 600})
	require.NoError(t, db.Create(&UserConcurrencyGrant{
		UserId: 1, Mode: ModeOverride, Value: 0, Status: StatusActive, StartsAt: 900, CreatedAt: 700,
	}).Error)
	require.NoError(t, db.Create(&UserConcurrencyGrant{
		UserId: 1, Mode: ModeStack, Value: -5, Status: StatusActive, StartsAt: 900, CreatedAt: 800,
	}).Error)

	stack, override, err := ComputeUserConcurrencyBenefit(1, OverridePolicyMax, now)
	require.NoError(t, err)
	assert.Equal(t, 9, stack)
	assert.Equal(t, 9, override)
	stack, override, err = ComputeUserConcurrencyBenefit(1, " LATEST ", now)
	require.NoError(t, err)
	assert.Equal(t, 9, stack)
	assert.Equal(t, 7, override)
	_, _, err = ComputeUserConcurrencyBenefit(0, OverridePolicyMax, now)
	require.Error(t, err)
}

func TestUserConcurrencyOverrideStorage(t *testing.T) {
	db := setupConcurrencyDB(t)
	override, err := GetUserConcurrencyOverride(1)
	require.NoError(t, err)
	assert.Nil(t, override)

	require.NoError(t, SetUserConcurrencyOverride(1, intPtr(5)))
	override, err = GetUserConcurrencyOverride(1)
	require.NoError(t, err)
	require.NotNil(t, override)
	assert.Equal(t, 5, *override)

	require.NoError(t, SetUserConcurrencyOverride(1, intPtr(9)))
	override, err = GetUserConcurrencyOverride(1)
	require.NoError(t, err)
	require.NotNil(t, override)
	assert.Equal(t, 9, *override)

	require.NoError(t, SetUserConcurrencyOverride(1, intPtr(0)))
	override, err = GetUserConcurrencyOverride(1)
	require.NoError(t, err)
	assert.Nil(t, override)
	var count int64
	require.NoError(t, db.Model(&UserConcurrencyOverride{}).Where("user_id = ?", 1).Count(&count).Error)
	assert.Zero(t, count)

	require.NoError(t, SetUserConcurrencyOverride(1, intPtr(4)))
	require.NoError(t, SetUserConcurrencyOverride(1, nil))
	override, err = GetUserConcurrencyOverride(1)
	require.NoError(t, err)
	assert.Nil(t, override)
	require.Error(t, SetUserConcurrencyOverride(0, intPtr(1)))
	_, err = GetUserConcurrencyOverride(0)
	require.Error(t, err)
}

func TestUserConcurrencySnapshot(t *testing.T) {
	db := setupConcurrencyDB(t)
	now := int64(2000)

	snapshot, err := BuildUserConcurrencySnapshotFromValues(1, nil, now)
	require.NoError(t, err)
	assert.Equal(t, UserConcurrencySnapshot{
		UserId: 1, GlobalDefault: 2, CodeStackTotal: 0, CodeOverrideValue: 0,
		OverridePolicy: OverridePolicyMax, EffectiveLimit: 2,
	}, *snapshot)

	require.NoError(t, SetUserConcurrencyOverride(1, intPtr(5)))
	snapshot, err = GetUserConcurrencySnapshot(1)
	require.NoError(t, err)
	require.NotNil(t, snapshot.UserOverride)
	assert.Equal(t, 5, *snapshot.UserOverride)
	assert.Equal(t, 5, snapshot.EffectiveLimit)

	require.NoError(t, CreateUserConcurrencyGrantTx(db, &UserConcurrencyGrant{
		UserId: 1, Mode: ModeOverride, Value: 6, StartsAt: now - 10,
	}))
	snapshot, err = BuildUserConcurrencySnapshotFromValues(1, nil, now)
	require.NoError(t, err)
	assert.Equal(t, 6, snapshot.CodeOverrideValue)
	assert.Equal(t, 6, snapshot.EffectiveLimit)

	require.NoError(t, CreateUserConcurrencyGrantTx(db, &UserConcurrencyGrant{
		UserId: 1, Mode: ModeStack, Value: 2, StartsAt: now - 10,
	}))
	require.NoError(t, CreateUserConcurrencyGrantTx(db, &UserConcurrencyGrant{
		UserId: 1, Mode: ModeStack, Value: 3, StartsAt: now - 10,
	}))
	override := 4
	snapshot, err = BuildUserConcurrencySnapshotFromValues(1, &override, now)
	require.NoError(t, err)
	assert.Equal(t, 5, snapshot.CodeStackTotal)
	assert.Equal(t, 6, snapshot.CodeOverrideValue)
	assert.Equal(t, 11, snapshot.EffectiveLimit)

	withSetting(t, Setting{
		Enabled: false, GlobalDefaultConcurrency: 1, CodeOverridePolicy: "LATEST",
		CounterTtlSeconds: 600, QueueWaitMs: 5000,
	})
	snapshot, err = BuildUserConcurrencySnapshotFromValues(2, nil, now)
	require.NoError(t, err)
	assert.Equal(t, OverridePolicyLatest, snapshot.OverridePolicy)
	assert.Equal(t, 1, snapshot.EffectiveLimit)

	snapshot, err = BuildUserConcurrencySnapshot(&model.User{Id: 1}, now)
	require.NoError(t, err)
	require.NotNil(t, snapshot.UserOverride)
	assert.Equal(t, 5, *snapshot.UserOverride)
	_, err = BuildUserConcurrencySnapshot(nil, now)
	require.Error(t, err)
	_, err = BuildUserConcurrencySnapshot(&model.User{Id: 0}, now)
	require.Error(t, err)
	_, err = BuildUserConcurrencySnapshotFromValues(0, nil, now)
	require.Error(t, err)
}

func TestConcurrencySetting(t *testing.T) {
	setupConcurrencyDB(t)
	RegisterConfig()
	registered, ok := config.GlobalConfig.Get(SettingName).(*Setting)
	require.True(t, ok)
	require.NotNil(t, registered)
	assert.False(t, registered.Enabled)
	assert.Equal(t, 2, registered.GlobalDefaultConcurrency)
	assert.Equal(t, "max", registered.CodeOverridePolicy)
	assert.Equal(t, 600, registered.CounterTtlSeconds)
	assert.Equal(t, 5000, registered.QueueWaitMs)
	assert.Equal(t, Setting{false, 2, "max", 600, 5000}, GetSetting())

	withSetting(t, Setting{
		Enabled: true, GlobalDefaultConcurrency: 0, CodeOverridePolicy: " LATEST ",
		CounterTtlSeconds: 0, QueueWaitMs: 0,
	})
	assert.Equal(t, Setting{true, 2, "latest", 600, 5000}, GetSetting())
	common.OptionMapRWMutex.RLock()
	raw := setting
	common.OptionMapRWMutex.RUnlock()
	assert.Equal(t, " LATEST ", raw.CodeOverridePolicy)

	assert.Equal(t, Setting{false, 2, "max", 600, 5000}, NormalizeSetting(Setting{}))
	assert.Equal(t, Setting{true, 7, "latest", 30, 250}, NormalizeSetting(Setting{
		Enabled: true, GlobalDefaultConcurrency: 7, CodeOverridePolicy: "Latest",
		CounterTtlSeconds: 30, QueueWaitMs: 250,
	}))
	assert.Equal(t, 2, NormalizeSetting(Setting{GlobalDefaultConcurrency: math.MaxInt32 + 1}).GlobalDefaultConcurrency)
	assert.Equal(t, 600, NormalizeSetting(Setting{CounterTtlSeconds: 86401}).CounterTtlSeconds)
	assert.Equal(t, 5000, NormalizeSetting(Setting{QueueWaitMs: 60001}).QueueWaitMs)
	assert.Equal(t, "max", NormalizeOverridePolicy("unknown"))
}

func TestConcurrencySettingValidation(t *testing.T) {
	valid := Setting{GlobalDefaultConcurrency: 2, CodeOverridePolicy: "MAX", CounterTtlSeconds: 86400, QueueWaitMs: 60000}
	require.NoError(t, ValidateSetting(valid))
	valid.GlobalDefaultConcurrency = math.MaxInt32
	require.NoError(t, ValidateSetting(valid))

	invalid := []Setting{
		{GlobalDefaultConcurrency: 0, CodeOverridePolicy: "max", CounterTtlSeconds: 600, QueueWaitMs: 5000},
		{GlobalDefaultConcurrency: math.MaxInt32 + 1, CodeOverridePolicy: "max", CounterTtlSeconds: 600, QueueWaitMs: 5000},
		{GlobalDefaultConcurrency: 2, CodeOverridePolicy: "max", CounterTtlSeconds: 0, QueueWaitMs: 5000},
		{GlobalDefaultConcurrency: 2, CodeOverridePolicy: "max", CounterTtlSeconds: 86401, QueueWaitMs: 5000},
		{GlobalDefaultConcurrency: 2, CodeOverridePolicy: "max", CounterTtlSeconds: 600, QueueWaitMs: 0},
		{GlobalDefaultConcurrency: 2, CodeOverridePolicy: "max", CounterTtlSeconds: 600, QueueWaitMs: 60001},
		{GlobalDefaultConcurrency: 2, CodeOverridePolicy: "other", CounterTtlSeconds: 600, QueueWaitMs: 5000},
	}
	for _, candidate := range invalid {
		assert.Error(t, ValidateSetting(candidate))
	}
	require.NoError(t, ValidateGlobalDefaultConcurrency("2"))
	assert.Error(t, ValidateGlobalDefaultConcurrency("0"))
	assert.Error(t, ValidateGlobalDefaultConcurrency("abc"))
	assert.Error(t, ValidateGlobalDefaultConcurrency(strconv.Itoa(math.MaxInt32+1)))
	require.NoError(t, ValidateConcurrencyCounterTtlSeconds("86400"))
	assert.Error(t, ValidateConcurrencyCounterTtlSeconds("86401"))
	require.NoError(t, ValidateConcurrencyQueueWaitMs("60000"))
	assert.Error(t, ValidateConcurrencyQueueWaitMs("60001"))
	require.NoError(t, ValidateConcurrencyCodeOverridePolicy("MAX"))
	require.NoError(t, ValidateConcurrencyCodeOverridePolicy(" latest "))
	assert.Error(t, ValidateConcurrencyCodeOverridePolicy("other"))

	keys, err := config.ConfigToMap(Setting{})
	require.NoError(t, err)
	for _, key := range []string{"enabled", "global_default_concurrency", "code_override_policy", "counter_ttl_seconds", "queue_wait_ms"} {
		_, ok := keys[key]
		assert.True(t, ok, key)
	}
}

type testAPIResponse struct {
	Success bool              `json:"success"`
	Message string            `json:"message"`
	Data    common.RawMessage `json:"data"`
}

func decodeTestResponse(t *testing.T, w *httptest.ResponseRecorder) testAPIResponse {
	t.Helper()
	var response testAPIResponse
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &response))
	return response
}

func callJSONHandler(t *testing.T, method, target, body string, params gin.Params, handler gin.HandlerFunc) testAPIResponse {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	c.Request = httptest.NewRequest(method, target, reader)
	if body != "" {
		c.Request.Header.Set("Content-Type", "application/json")
	}
	c.Params = params
	handler(c)
	return decodeTestResponse(t, w)
}

func TestGetSelfConcurrencyHandler(t *testing.T) {
	db := setupConcurrencyDB(t)
	require.NoError(t, SetUserConcurrencyOverride(7, intPtr(3)))
	require.NoError(t, CreateUserConcurrencyGrantTx(db, &UserConcurrencyGrant{
		UserId: 7, Mode: ModeStack, Value: 2, StartsAt: common.GetTimestamp() - 1,
	}))

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("id", 7)
	GetSelfConcurrency(c)
	response := decodeTestResponse(t, w)
	require.True(t, response.Success, response.Message)
	assert.Empty(t, response.Message)
	var data map[string]any
	require.NoError(t, common.Unmarshal(response.Data, &data))
	assert.Equal(t, float64(7), data["user_id"])
	assert.Equal(t, float64(2), data["global_default"])
	assert.Equal(t, float64(3), data["user_override"])
	assert.Equal(t, float64(2), data["code_stack_total"])
	assert.Equal(t, float64(0), data["code_override_value"])
	assert.Equal(t, "max", data["override_policy"])
	assert.Equal(t, float64(5), data["effective_limit"])

	require.NoError(t, SetUserConcurrencyOverride(7, nil))
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Set("id", 7)
	GetSelfConcurrency(c)
	response = decodeTestResponse(t, w)
	require.True(t, response.Success, response.Message)
	data = nil
	require.NoError(t, common.Unmarshal(response.Data, &data))
	_, hasOverride := data["user_override"]
	assert.False(t, hasOverride)
	assert.Equal(t, float64(4), data["effective_limit"])

	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	GetSelfConcurrency(c)
	response = decodeTestResponse(t, w)
	assert.False(t, response.Success)
	assert.NotEmpty(t, response.Message)
}

func TestRegisterAPIRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	api := engine.Group("/api")
	userRoute := api.Group("/user")
	selfRoute := userRoute.Group("/")
	selfRoute.Use(func(c *gin.Context) { c.Next() })
	selfRoute.GET("/self", func(c *gin.Context) {})
	selfRoute.GET("/self/groups", func(c *gin.Context) {})
	userRoute.GET("/:id", func(c *gin.Context) {})
	require.NotPanics(t, func() { New().RegisterAPIRoutes(api) })
	paths := map[string]bool{}
	for _, route := range engine.Routes() {
		paths[route.Method+" "+route.Path] = true
	}
	for _, expected := range []string{
		"GET /api/user/self/concurrency",
		"GET /api/ext/concurrency/grants",
		"POST /api/ext/concurrency/grants",
		"POST /api/ext/concurrency/grants/:id/revoke",
		"PUT /api/ext/concurrency/users/:id/override",
	} {
		assert.True(t, paths[expected], expected)
	}
	require.NotPanics(t, func() { New().RegisterAPIRoutes(nil) })
}

func TestAdminConcurrencyHandlers(t *testing.T) {
	setupConcurrencyDB(t)
	response := callJSONHandler(t, http.MethodPost, "/api/ext/concurrency/grants",
		`{"user_id":9,"mode":"override","value":6,"notes":"admin"}`, nil, CreateConcurrencyGrant)
	require.True(t, response.Success, response.Message)
	var created UserConcurrencyGrant
	require.NoError(t, common.Unmarshal(response.Data, &created))
	require.NotZero(t, created.Id)
	assert.Equal(t, ModeOverride, created.Mode)
	assert.Equal(t, StatusActive, created.Status)

	response = callJSONHandler(t, http.MethodPost, "/api/ext/concurrency/grants", `{"user_id":9,"value":0}`, nil, CreateConcurrencyGrant)
	assert.False(t, response.Success)
	response = callJSONHandler(t, http.MethodPost, "/api/ext/concurrency/grants", `{bad`, nil, CreateConcurrencyGrant)
	assert.False(t, response.Success)

	response = callJSONHandler(t, http.MethodGet, "/api/ext/concurrency/grants?user_id=9&status=active", "", nil, ListConcurrencyGrants)
	require.True(t, response.Success, response.Message)
	var listed []UserConcurrencyGrant
	require.NoError(t, common.Unmarshal(response.Data, &listed))
	require.Len(t, listed, 1)
	assert.Equal(t, created.Id, listed[0].Id)
	response = callJSONHandler(t, http.MethodGet, "/api/ext/concurrency/grants?user_id=abc", "", nil, ListConcurrencyGrants)
	assert.False(t, response.Success)
	response = callJSONHandler(t, http.MethodGet, "/api/ext/concurrency/grants?user_id=9&status=unknown", "", nil, ListConcurrencyGrants)
	assert.False(t, response.Success)

	params := gin.Params{{Key: "id", Value: strconv.Itoa(created.Id)}}
	response = callJSONHandler(t, http.MethodPost, "/api/ext/concurrency/grants/1/revoke", "", params, RevokeConcurrencyGrant)
	require.True(t, response.Success, response.Message)
	var revoked UserConcurrencyGrant
	require.NoError(t, common.Unmarshal(response.Data, &revoked))
	assert.Equal(t, StatusRevoked, revoked.Status)
	response = callJSONHandler(t, http.MethodPost, "/api/ext/concurrency/grants/9999/revoke", "",
		gin.Params{{Key: "id", Value: "9999"}}, RevokeConcurrencyGrant)
	assert.False(t, response.Success)

	userParams := gin.Params{{Key: "id", Value: "9"}}
	response = callJSONHandler(t, http.MethodPut, "/api/ext/concurrency/users/9/override",
		`{"concurrency_override":4}`, userParams, UpdateUserConcurrencyOverride)
	require.True(t, response.Success, response.Message)
	var snapshot UserConcurrencySnapshot
	require.NoError(t, common.Unmarshal(response.Data, &snapshot))
	require.NotNil(t, snapshot.UserOverride)
	assert.Equal(t, 4, *snapshot.UserOverride)
	assert.Equal(t, 4, snapshot.EffectiveLimit)

	response = callJSONHandler(t, http.MethodPut, "/api/ext/concurrency/users/9/override",
		`{"concurrency_override":null}`, userParams, UpdateUserConcurrencyOverride)
	require.True(t, response.Success, response.Message)
	snapshot = UserConcurrencySnapshot{}
	require.NoError(t, common.Unmarshal(response.Data, &snapshot))
	assert.Nil(t, snapshot.UserOverride)
	assert.Equal(t, 2, snapshot.EffectiveLimit)
	override, err := GetUserConcurrencyOverride(9)
	require.NoError(t, err)
	assert.Nil(t, override)
	response = callJSONHandler(t, http.MethodPut, "/api/ext/concurrency/users/0/override",
		`{"concurrency_override":4}`, gin.Params{{Key: "id", Value: "0"}}, UpdateUserConcurrencyOverride)
	assert.False(t, response.Success)
	response = callJSONHandler(t, http.MethodPut, "/api/ext/concurrency/users/9/override",
		`{bad`, userParams, UpdateUserConcurrencyOverride)
	assert.False(t, response.Success)
}

func TestExpireGrantsAndCleanupTask(t *testing.T) {
	db := setupConcurrencyDB(t)
	require.NoError(t, db.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}))
	now := int64(5000)
	seed := func(userId int, expiresAt int64, status string) *UserConcurrencyGrant {
		t.Helper()
		grant := &UserConcurrencyGrant{UserId: userId, Value: 1, StartsAt: 1, ExpiresAt: expiresAt, Status: status}
		require.NoError(t, CreateUserConcurrencyGrantTx(db, grant))
		return grant
	}
	expired := seed(1, 4999, StatusActive)
	open := seed(1, 0, StatusActive)
	future := seed(1, 5000, StatusActive)
	revoked := seed(2, 100, StatusRevoked)
	affected, err := ExpireUserConcurrencyGrants(now)
	require.NoError(t, err)
	assert.Equal(t, int64(1), affected)
	var reloaded UserConcurrencyGrant
	require.NoError(t, db.First(&reloaded, expired.Id).Error)
	assert.Equal(t, StatusExpired, reloaded.Status)
	assert.Equal(t, now, reloaded.UpdatedAt)
	for _, id := range []int{open.Id, future.Id, revoked.Id} {
		var current UserConcurrencyGrant
		require.NoError(t, db.First(&current, id).Error)
		assert.NotEqual(t, StatusExpired, current.Status)
	}

	task, err := model.CreateSystemTask(CleanupTaskType, nil, nil)
	require.NoError(t, err)
	runnerID := "test-runner"
	claimed, ok, err := model.ClaimSystemTask(task.ID, CleanupTaskType, runnerID, common.GetTimestamp()+3600)
	require.NoError(t, err)
	require.True(t, ok)
	handler := &concurrencyCleanupHandler{}
	assert.Equal(t, CleanupTaskType, handler.Type())
	assert.True(t, handler.Enabled())
	assert.Equal(t, time.Hour, handler.Interval())
	assert.Nil(t, handler.NewPayload())
	handler.Run(context.Background(), claimed, runnerID)
	finished, err := model.GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	require.NotNil(t, finished)
	assert.Equal(t, model.SystemTaskStatusSucceeded, finished.Status)
	var result CleanupResult
	require.NoError(t, common.UnmarshalJsonStr(finished.Result, &result))
	assert.Equal(t, int64(1), result.ExpiredCount)

	stop, err := New().StartJobs(context.Background())
	require.NoError(t, err)
	assert.Nil(t, stop)

	require.NoError(t, db.Migrator().DropTable(&UserConcurrencyGrant{}))
	failedTask, err := model.CreateSystemTask(CleanupTaskType, nil, nil)
	require.NoError(t, err)
	failedClaimed, ok, err := model.ClaimSystemTask(failedTask.ID, CleanupTaskType, runnerID, common.GetTimestamp()+3600)
	require.NoError(t, err)
	require.True(t, ok)
	handler.Run(context.Background(), failedClaimed, runnerID)
	finished, err = model.GetSystemTaskByTaskID(failedTask.TaskID)
	require.NoError(t, err)
	require.NotNil(t, finished)
	assert.Equal(t, model.SystemTaskStatusFailed, finished.Status)
	assert.NotEmpty(t, finished.Error)
}
