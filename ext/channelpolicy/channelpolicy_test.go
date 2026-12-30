package channelpolicy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func openPolicyTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func preservePeakSetting(t *testing.T) {
	t.Helper()
	common.OptionMapRWMutex.RLock()
	previous := clonePeakSetting(peakSetting)
	common.OptionMapRWMutex.RUnlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		peakSetting = previous
		common.OptionMapRWMutex.Unlock()
		ReloadPeakSetting()
	})
}

func withPeakSetting(t *testing.T, setting PeakSetting) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	peakSetting = clonePeakSetting(setting)
	common.OptionMapRWMutex.Unlock()
	ReloadPeakSetting()
}

func setupPolicyTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	preservePeakSetting(t)
	db := openPolicyTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.SystemTask{}))
	require.NoError(t, db.Exec("CREATE TABLE channels (id integer primary key, setting text, channel_info text)").Error)

	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedisEnabled := common.RedisEnabled
	previousOptionMap := common.OptionMap
	previousErrorWriter := gin.DefaultErrorWriter

	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	common.OptionMapRWMutex.Lock()
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	gin.DefaultErrorWriter = io.Discard
	ResetForTest()
	ResetPolicyCacheForTest()

	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.RedisEnabled = previousRedisEnabled
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptionMap
		common.OptionMapRWMutex.Unlock()
		gin.DefaultErrorWriter = previousErrorWriter
		ResetForTest()
		ResetPolicyCacheForTest()
	})
	return db
}

func mustLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	location, err := time.LoadLocation(name)
	require.NoError(t, err)
	return location
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := common.Marshal(value)
	require.NoError(t, err)
	return string(data)
}

func intPointer(value int) *int {
	return &value
}

func insertTestChannel(t *testing.T, db *gorm.DB, id int, setting any, info *channelInfoJSON) {
	t.Helper()
	var infoText any
	if info != nil {
		infoText = mustJSON(t, info)
	}
	require.NoError(t, db.Exec("INSERT INTO channels (id, setting, channel_info) VALUES (?, ?, ?)", id, setting, infoText).Error)
}

func createTestPolicy(t *testing.T, db *gorm.DB, policy ChannelPolicy) {
	t.Helper()
	require.NoError(t, db.Create(&policy).Error)
}

func refreshPolicyCache(t *testing.T) {
	t.Helper()
	require.NoError(t, RefreshPolicyCache(context.Background()))
}

func policySyncRevision(t *testing.T) int64 {
	t.Helper()
	revisions, err := model.GetLatestSyncRevisions()
	require.NoError(t, err)
	return revisions[ChannelPolicySyncTopic]
}

type testAPIResponse struct {
	Success bool              `json:"success"`
	Message string            `json:"message"`
	Data    common.RawMessage `json:"data"`
}

func decodeResponseData[T any](t *testing.T, response testAPIResponse) T {
	t.Helper()
	var out T
	require.NoError(t, common.Unmarshal(response.Data, &out))
	return out
}

func callPolicyAPI(t *testing.T, handler gin.HandlerFunc, method, target, body, channelID string) testAPIResponse {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(method, target, strings.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	if channelID != "" {
		ctx.Params = gin.Params{{Key: "channel_id", Value: channelID}}
	}
	handler(ctx)
	var response testAPIResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	return response
}

func newHookContext() *gin.Context {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	return ctx
}

func openAIError(status int, errorType string, code any) *relaytypes.NewAPIError {
	return relaytypes.WithOpenAIError(relaytypes.OpenAIError{Message: "upstream said no", Type: errorType, Code: code}, status)
}

func TestMigrateExtractsLegacyFieldsAndIsIdempotent(t *testing.T) {
	db := setupPolicyTestDB(t)
	settingOne := `{"proxy":"http://127.0.0.1:8080","force_format":true,"schedule":{"enabled":true,"timezone":"Asia/Shanghai","windows":[{"days":[1,2,3,4,5],"start":"09:00","end":"12:00"},{"days":[5],"start":"22:00","end":"02:00"}]},"peak_skip_models":["gpt-4o","deepseek-chat"],"cooldown_seconds":45,"disable_auto_ban_on_429":true,"egress_mode":"pool","egress_ids":["tokyo","us"],"egress_strategy":"weighted_random","egress_sticky_key":"sess","egress_failover_enabled":true,"egress_required":true,"max_concurrency":8,"concurrency_queue_wait_ms":1500,"completion_sensitive_check_enabled":true,"multi_key_egress_id":"mk-egress","multi_key_switch_cooldown_seconds":30,"multi_key_per_key_limit_per_minute":25}`
	settingTwo := `{"cooldown_seconds":0}`
	insertTestChannel(t, db, 1, settingOne, nil)
	insertTestChannel(t, db, 2, settingTwo, nil)
	insertTestChannel(t, db, 3, `{"proxy":"http://x","system_prompt":"hi"}`, nil)
	insertTestChannel(t, db, 4, `not-json`, nil)
	insertTestChannel(t, db, 5, nil, nil)

	require.NoError(t, Migrate(context.Background(), db))
	policy, found, err := findChannelPolicy(db, 1)
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, policy.ScheduleEnabled)
	assert.Equal(t, "Asia/Shanghai", policy.ScheduleTimezone)
	assert.Equal(t, 2, len(unmarshalScheduleWindows(policy.ScheduleWindows)))
	assert.Equal(t, []string{"gpt-4o", "deepseek-chat"}, unmarshalStringList(policy.PeakSkipModels))
	require.NotNil(t, policy.CooldownSeconds)
	assert.Equal(t, 45, *policy.CooldownSeconds)
	assert.True(t, policy.DisableAutoBanOn429)
	assert.Equal(t, "pool", policy.EgressMode)
	assert.Equal(t, []string{"tokyo", "us"}, unmarshalStringList(policy.EgressIDs))
	assert.Equal(t, "weighted_random", policy.EgressStrategy)
	assert.Equal(t, "sess", policy.EgressStickyKey)
	assert.True(t, policy.EgressFailoverEnabled)
	assert.True(t, policy.EgressRequired)
	assert.Equal(t, 8, policy.MaxConcurrency)
	assert.Equal(t, 1500, policy.ConcurrencyQueueWaitMs)
	assert.True(t, policy.CompletionSensitiveCheckEnabled)
	assert.Equal(t, "mk-egress", policy.MultiKeyEgressID)
	assert.Equal(t, 30, policy.MultiKeySwitchCooldownSeconds)
	assert.Equal(t, 25, policy.MultiKeyPerKeyLimitPerMinute)
	assert.Positive(t, policy.UpdatedAt)

	policyTwo, found, err := findChannelPolicy(db, 2)
	require.NoError(t, err)
	require.True(t, found)
	require.NotNil(t, policyTwo.CooldownSeconds)
	assert.Equal(t, 0, *policyTwo.CooldownSeconds)
	assert.Equal(t, "default", policyTwo.EgressMode)
	for _, id := range []int{3, 4, 5} {
		_, exists, err := findChannelPolicy(db, id)
		require.NoError(t, err)
		assert.False(t, exists, "channel %d has no local fields", id)
	}

	require.NoError(t, db.Model(&ChannelPolicy{}).Where("channel_id = ?", 2).Updates(map[string]any{
		"cooldown_seconds": 7,
		"egress_mode":      "fixed",
	}).Error)
	require.NoError(t, Migrate(context.Background(), db))
	policyTwo, found, err = findChannelPolicy(db, 2)
	require.NoError(t, err)
	require.True(t, found)
	require.NotNil(t, policyTwo.CooldownSeconds)
	assert.Equal(t, 7, *policyTwo.CooldownSeconds)
	assert.Equal(t, "fixed", policyTwo.EgressMode)
	var count int64
	require.NoError(t, db.Model(&ChannelPolicy{}).Count(&count).Error)
	assert.Equal(t, int64(2), count)

	var rawOne, rawTwo string
	require.NoError(t, db.Raw("SELECT setting FROM channels WHERE id = 1").Scan(&rawOne).Error)
	require.NoError(t, db.Raw("SELECT setting FROM channels WHERE id = 2").Scan(&rawTwo).Error)
	assert.Equal(t, settingOne, rawOne)
	assert.Equal(t, settingTwo, rawTwo)

	module := New()
	assert.Equal(t, "channelpolicy", module.Name())
	models := module.Models()
	require.Len(t, models, 1)
	assert.IsType(t, &ChannelPolicy{}, models[0])
}

func TestLocalCandidateFilterScheduleAndPeakSkip(t *testing.T) {
	db := setupPolicyTestDB(t)
	require.NoError(t, db.AutoMigrate(&ChannelPolicy{}))
	withPeakSetting(t, PeakSetting{Enabled: false, Timezone: DefaultPeakTimezone, Windows: defaultPeakWindows()})
	weekdays := []int{1, 2, 3, 4, 5}
	createTestPolicy(t, db, ChannelPolicy{
		ChannelId:        1,
		ScheduleEnabled:  true,
		ScheduleTimezone: "Asia/Shanghai",
		ScheduleWindows:  mustJSON(t, []ChannelScheduleWindow{{Days: weekdays, Start: "09:00", End: "12:00"}}),
	})
	createTestPolicy(t, db, ChannelPolicy{
		ChannelId:        2,
		ScheduleEnabled:  true,
		ScheduleTimezone: "UTC",
		ScheduleWindows:  mustJSON(t, []ChannelScheduleWindow{{Days: []int{5}, Start: "22:00", End: "02:00"}}),
	})
	createTestPolicy(t, db, ChannelPolicy{
		ChannelId:        3,
		ScheduleEnabled:  true,
		ScheduleTimezone: "Asia/Shanghai",
		ScheduleWindows:  "[]",
	})
	createTestPolicy(t, db, ChannelPolicy{
		ChannelId:      4,
		PeakSkipModels: mustJSON(t, []string{"gpt-4o"}),
	})
	refreshPolicyCache(t)

	shanghai := mustLocation(t, "Asia/Shanghai")
	ids := []int{1, 2, 3, 4, 5}
	original := slices.Clone(ids)
	assert.Equal(t, []int{1, 3, 4, 5}, LocalCandidateFilter(ids, "other", time.Date(2026, 1, 7, 10, 0, 0, 0, shanghai)))
	assert.Equal(t, original, ids, "input slice must not be mutated")
	assert.Equal(t, []int{3, 4, 5}, LocalCandidateFilter(ids, "other", time.Date(2026, 1, 7, 18, 0, 0, 0, shanghai)))
	assert.Equal(t, []int{2, 3, 4, 5}, LocalCandidateFilter(ids, "other", time.Date(2026, 1, 9, 23, 0, 0, 0, time.UTC)))
	assert.Equal(t, []int{2, 3, 4, 5}, LocalCandidateFilter(ids, "other", time.Date(2026, 1, 10, 1, 30, 0, 0, time.UTC)))
	assert.Equal(t, []int{3, 4, 5}, LocalCandidateFilter(ids, "other", time.Date(2026, 1, 10, 2, 0, 0, 0, time.UTC)))
	assert.Equal(t, []int{3, 4, 5}, LocalCandidateFilter(ids, "other", time.Date(2026, 1, 10, 23, 0, 0, 0, time.UTC)))
	assert.Empty(t, LocalCandidateFilter([]int{2}, "other", time.Date(2026, 1, 7, 10, 0, 0, 0, shanghai)))
	assert.Equal(t, original, ids)

	withPeakSetting(t, PeakSetting{Enabled: true, Timezone: DefaultPeakTimezone, Windows: defaultPeakWindows()})
	peakNow := time.Date(2026, 1, 7, 10, 0, 0, 0, shanghai)
	assert.Equal(t, []int{5}, LocalCandidateFilter([]int{4, 5}, "gpt-4o", peakNow))
	assert.Equal(t, []int{4, 5}, LocalCandidateFilter([]int{4, 5}, "deepseek-chat", peakNow))
	assert.Equal(t, []int{4, 5}, LocalCandidateFilter([]int{4, 5}, "claude-3", peakNow))
	assert.Empty(t, LocalCandidateFilter([]int{4}, "gpt-4o", peakNow), "peak skip has no fallback")
	offPeak := time.Date(2026, 1, 7, 13, 0, 0, 0, shanghai)
	assert.Equal(t, []int{4, 5}, LocalCandidateFilter([]int{4, 5}, "gpt-4o", offPeak))
	withPeakSetting(t, PeakSetting{Enabled: false, Timezone: DefaultPeakTimezone, Windows: defaultPeakWindows()})
	assert.Equal(t, []int{4, 5}, LocalCandidateFilter([]int{4, 5}, "gpt-4o", peakNow))
}

func TestLocalCandidateFilterCooldownHealthPreferenceAndMultiKey(t *testing.T) {
	db := setupPolicyTestDB(t)
	require.NoError(t, db.AutoMigrate(&ChannelPolicy{}))
	withPeakSetting(t, PeakSetting{Enabled: false, Timezone: DefaultPeakTimezone, Windows: defaultPeakWindows()})
	createTestPolicy(t, db, ChannelPolicy{
		ChannelId:        10,
		ScheduleEnabled:  true,
		ScheduleTimezone: "Asia/Shanghai",
		ScheduleWindows:  mustJSON(t, []ChannelScheduleWindow{{Days: []int{1, 2, 3, 4, 5}, Start: "14:00", End: "18:00"}}),
	})
	insertTestChannel(t, db, 10, "{}", &channelInfoJSON{})
	insertTestChannel(t, db, 20, "{}", &channelInfoJSON{
		IsMultiKey:         true,
		MultiKeySize:       3,
		MultiKeyStatusList: map[int]int{1: 2},
	})
	insertTestChannel(t, db, 30, "{}", &channelInfoJSON{})
	refreshPolicyCache(t)

	shanghai := mustLocation(t, "Asia/Shanghai")
	closedNow := time.Date(2026, 1, 7, 10, 0, 0, 0, shanghai)
	openNow := time.Date(2026, 1, 7, 15, 0, 0, 0, shanghai)

	ResetForTest()
	MarkChannelCooldown(10, ChannelCooldownWholeChannel, 60, "test")
	assert.Equal(t, []int{30}, LocalCandidateFilter([]int{10, 30}, "m", openNow))
	MarkChannelCooldown(30, ChannelCooldownWholeChannel, 60, "test")
	assert.Equal(t, []int{10, 30}, LocalCandidateFilter([]int{10, 30}, "m", openNow), "all cooling falls back")

	ResetForTest()
	MarkChannelCooldown(10, ChannelCooldownWholeChannel, 60, "test")
	MarkChannelCooldown(30, ChannelCooldownWholeChannel, 60, "test")
	assert.Equal(t, []int{30}, LocalCandidateFilter([]int{10, 30}, "m", closedNow), "hard schedule exclusion is not resurrected")

	ResetForTest()
	MarkChannelCooldown(20, 0, 60, "test")
	assert.Equal(t, []int{20}, LocalCandidateFilter([]int{20}, "m", openNow))
	MarkChannelCooldown(20, 2, 60, "test")
	assert.Equal(t, []int{30}, LocalCandidateFilter([]int{20, 30}, "m", openNow))
	assert.Equal(t, []int{20}, LocalCandidateFilter([]int{20}, "m", openNow), "all keys cooling falls back")
	ResetForTest()
	MarkChannelCooldown(20, 1, 60, "test")
	assert.Equal(t, []int{20, 30}, LocalCandidateFilter([]int{20, 30}, "m", openNow), "disabled key cooldown is ignored")

	ResetForTest()
	MarkChannelCooldown(20, 0, 60, "test")
	MarkChannelCooldown(20, ChannelCooldownWholeChannel, 60, "test")
	assert.Equal(t, []int{30}, LocalCandidateFilter([]int{20, 30}, "m", openNow), "whole-channel cooldown wins")

	ResetForTest()
	MarkChannelCooldown(99, ChannelCooldownWholeChannel, 60, "test")
	assert.Equal(t, []int{30}, LocalCandidateFilter([]int{99, 30}, "m", openNow))
	assert.Equal(t, []int{99}, LocalCandidateFilter([]int{99}, "m", openNow), "missing metadata is non-multi-key")

	ClearChannelCooldown(20)
	assert.Zero(t, ChannelKeyCooldownRemaining(20, 0))
	assert.Zero(t, ChannelKeyCooldownRemaining(20, ChannelCooldownWholeChannel))
}

func setupHookTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupPolicyTestDB(t)
	require.NoError(t, db.AutoMigrate(&ChannelPolicy{}))
	createTestPolicy(t, db, ChannelPolicy{ChannelId: 1, DisableAutoBanOn429: true, CooldownSeconds: intPointer(15)})
	createTestPolicy(t, db, ChannelPolicy{ChannelId: 2})
	createTestPolicy(t, db, ChannelPolicy{ChannelId: 3, CooldownSeconds: intPointer(0)})
	createTestPolicy(t, db, ChannelPolicy{ChannelId: 4, DisableAutoBanOn429: true, CooldownSeconds: intPointer(30)})
	refreshPolicyCache(t)
	t.Cleanup(ResetForTest)
	return db
}

func TestLocalChannelErrorHookAutoBanExemption(t *testing.T) {
	setupHookTestDB(t)
	cases := []struct {
		name        string
		channelID   int
		status      int
		wantAutoBan bool
	}{
		{"429 exemption disables auto ban", 1, http.StatusTooManyRequests, false},
		{"429 without exemption keeps auto ban", 2, http.StatusTooManyRequests, true},
		{"non-429 ignores exemption", 4, http.StatusInternalServerError, true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			ResetForTest()
			channelError := &relaytypes.ChannelError{ChannelId: testCase.channelID, AutoBan: true}
			LocalChannelErrorHook(newHookContext(), channelError, openAIError(testCase.status, "rate_limit_error", "rate_limit_exceeded"))
			assert.Equal(t, testCase.wantAutoBan, channelError.AutoBan)
			assert.Positive(t, ChannelKeyCooldownRemaining(testCase.channelID, ChannelCooldownWholeChannel))
		})
	}
}

func TestLocalChannelErrorHookTriggerStatusesAndQuota(t *testing.T) {
	setupHookTestDB(t)
	for status, want := range map[int]bool{
		http.StatusTooManyRequests:     true,
		http.StatusInternalServerError: true,
		http.StatusBadGateway:          true,
		http.StatusServiceUnavailable:  true,
		http.StatusGatewayTimeout:      true,
		http.StatusBadRequest:          false,
		http.StatusUnauthorized:        false,
		http.StatusPaymentRequired:     false,
		http.StatusNotFound:            false,
		http.StatusNotImplemented:      false,
	} {
		ResetForTest()
		channelError := &relaytypes.ChannelError{ChannelId: 2, AutoBan: true}
		LocalChannelErrorHook(newHookContext(), channelError, openAIError(status, "server_error", "server_error"))
		assert.Equal(t, want, ChannelKeyCooldownRemaining(2, ChannelCooldownWholeChannel) > 0, "status %d", status)
	}
	quotaCases := []struct {
		name     string
		status   int
		errType  string
		code     any
		wantCool bool
	}{
		{"type insufficient_quota", http.StatusTooManyRequests, "insufficient_quota", "insufficient_quota", false},
		{"rate limit with quota code", http.StatusTooManyRequests, "rate_limit_error", "insufficient_quota", true},
		{"type quota_exceeded", http.StatusTooManyRequests, "quota_exceeded", "quota_exceeded", false},
		{"billing error", http.StatusInternalServerError, "billing_error", "billing_error", false},
		{"code billing hard limit", http.StatusTooManyRequests, "invalid_request_error", "billing_hard_limit_reached", false},
		{"type insufficient quota empty code", http.StatusTooManyRequests, "insufficient_quota", nil, false},
	}
	for _, testCase := range quotaCases {
		ResetForTest()
		channelError := &relaytypes.ChannelError{ChannelId: 2, AutoBan: true}
		LocalChannelErrorHook(newHookContext(), channelError, openAIError(testCase.status, testCase.errType, testCase.code))
		assert.Equal(t, testCase.wantCool, ChannelKeyCooldownRemaining(2, ChannelCooldownWholeChannel) > 0, testCase.name)
	}
}

func TestLocalChannelErrorHookCooldownSecondsAndMultiKey(t *testing.T) {
	setupHookTestDB(t)
	durations := []struct {
		channelID int
		min       time.Duration
		max       time.Duration
	}{
		{1, 13 * time.Second, 15 * time.Second},
		{2, 58 * time.Second, 60 * time.Second},
		{4, 28 * time.Second, 30 * time.Second},
	}
	for _, testCase := range durations {
		ResetForTest()
		LocalChannelErrorHook(newHookContext(), &relaytypes.ChannelError{ChannelId: testCase.channelID}, openAIError(http.StatusTooManyRequests, "rate_limit_error", "rate_limit_exceeded"))
		remaining := ChannelKeyCooldownRemaining(testCase.channelID, ChannelCooldownWholeChannel)
		assert.Greater(t, remaining, testCase.min)
		assert.LessOrEqual(t, remaining, testCase.max)
	}

	ResetForTest()
	LocalChannelErrorHook(newHookContext(), &relaytypes.ChannelError{ChannelId: 3}, openAIError(http.StatusTooManyRequests, "rate_limit_error", "rate_limit_exceeded"))
	assert.Zero(t, ChannelKeyCooldownRemaining(3, ChannelCooldownWholeChannel))

	ResetForTest()
	ctx := newHookContext()
	common.SetContextKey(ctx, constant.ContextKeyChannelIsMultiKey, true)
	common.SetContextKey(ctx, constant.ContextKeyChannelMultiKeyIndex, 2)
	LocalChannelErrorHook(ctx, &relaytypes.ChannelError{ChannelId: 2, IsMultiKey: true}, openAIError(http.StatusTooManyRequests, "rate_limit_error", "rate_limit_exceeded"))
	assert.Positive(t, ChannelKeyCooldownRemaining(2, 2))
	assert.Zero(t, ChannelKeyCooldownRemaining(2, ChannelCooldownWholeChannel))

	ResetForTest()
	LocalChannelErrorHook(newHookContext(), &relaytypes.ChannelError{ChannelId: 2}, openAIError(http.StatusTooManyRequests, "rate_limit_error", "rate_limit_exceeded"))
	assert.Positive(t, ChannelKeyCooldownRemaining(2, ChannelCooldownWholeChannel))
}

func TestLocalChannelErrorHookSkipsNonTransientErrors(t *testing.T) {
	setupHookTestDB(t)
	ResetForTest()
	LocalChannelErrorHook(newHookContext(), &relaytypes.ChannelError{ChannelId: 2}, relaytypes.NewError(errors.New("no enabled keys"), relaytypes.ErrorCodeChannelNoAvailableKey))
	assert.Zero(t, ChannelKeyCooldownRemaining(2, ChannelCooldownWholeChannel))

	canceled := newHookContext()
	requestCtx, cancel := context.WithCancel(canceled.Request.Context())
	cancel()
	canceled.Request = canceled.Request.WithContext(requestCtx)
	LocalChannelErrorHook(canceled, &relaytypes.ChannelError{ChannelId: 2}, relaytypes.NewError(errors.New("dial"), relaytypes.ErrorCodeDoRequestFailed))
	assert.Zero(t, ChannelKeyCooldownRemaining(2, ChannelCooldownWholeChannel))

	ResetForTest()
	LocalChannelErrorHook(newHookContext(), &relaytypes.ChannelError{ChannelId: 2}, relaytypes.NewError(errors.New("dial tcp"), relaytypes.ErrorCodeDoRequestFailed))
	assert.Positive(t, ChannelKeyCooldownRemaining(2, ChannelCooldownWholeChannel))

	ResetForTest()
	channelError := &relaytypes.ChannelError{ChannelId: 99, AutoBan: true}
	LocalChannelErrorHook(newHookContext(), channelError, openAIError(http.StatusTooManyRequests, "rate_limit_error", "rate_limit_exceeded"))
	assert.True(t, channelError.AutoBan)
	assert.Positive(t, ChannelKeyCooldownRemaining(99, ChannelCooldownWholeChannel))

	assert.NotPanics(t, func() {
		LocalChannelErrorHook(newHookContext(), nil, nil)
		LocalChannelErrorHook(newHookContext(), &relaytypes.ChannelError{ChannelId: 2}, nil)
	})
}

const fullPolicyBody = `{"schedule":{"enabled":true,"timezone":"Asia/Shanghai","windows":[{"days":[1,2,3,4,5],"start":"09:00","end":"12:00"}]},"peak_skip_models":["gpt-4o"],"cooldown_seconds":20,"disable_auto_ban_on_429":true,"egress_mode":"pool","egress_ids":["tokyo","us"],"egress_strategy":"weighted_random","egress_sticky_key":"sess","egress_failover_enabled":true,"egress_required":true,"max_concurrency":4,"concurrency_queue_wait_ms":500,"completion_sensitive_check_enabled":true,"multi_key_egress_id":"mk","multi_key_switch_cooldown_seconds":30,"multi_key_per_key_limit_per_minute":20}`

func setupPolicyAPITestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupPolicyTestDB(t)
	require.NoError(t, db.AutoMigrate(&ChannelPolicy{}))
	withPeakSetting(t, PeakSetting{Enabled: false, Timezone: DefaultPeakTimezone, Windows: defaultPeakWindows()})
	return db
}

func TestPolicyAPIGetDefaultAndValidation(t *testing.T) {
	db := setupPolicyAPITestDB(t)
	response := callPolicyAPI(t, GetChannelPolicy, http.MethodGet, "/api/ext/channel-policy/5", "", "5")
	require.True(t, response.Success)
	missing := decodeResponseData[PolicyPayload](t, response)
	assert.Equal(t, 5, missing.ChannelId)
	assert.Equal(t, "default", missing.EgressMode)
	require.NotNil(t, missing.Schedule)
	assert.False(t, missing.Schedule.Enabled)
	assert.NotNil(t, missing.PeakSkipModels)
	assert.NotNil(t, missing.EgressIDs)
	assert.Nil(t, missing.CooldownSeconds)

	invalidBodies := []string{
		`{"cooldown_seconds":-1}`,
		`{"cooldown_seconds":3601}`,
		`{"schedule":{"enabled":true,"timezone":"Mars/Olympus","windows":[]}}`,
		`{"schedule":{"enabled":true,"timezone":"UTC","windows":[{"start":"25:00","end":"26:00"}]}}`,
		`{"schedule":{"enabled":false,"timezone":"UTC","windows":[{"days":[7],"start":"09:00","end":"10:00"}]}}`,
		`{"egress_mode":"bogus"}`,
		`{"egress_strategy":"bogus"}`,
		`{"max_concurrency":-1}`,
		`{"concurrency_queue_wait_ms":-1}`,
		`{"multi_key_switch_cooldown_seconds":-1}`,
		`{"multi_key_per_key_limit_per_minute":-1}`,
		`{"peak_skip_models":["gpt-4o","gpt-4o"]}`,
		`{"peak_skip_models":[""]}`,
		`{"egress_ids":["ok",""]}`,
		`not-json`,
	}
	for _, body := range invalidBodies {
		response := callPolicyAPI(t, UpdateChannelPolicy, http.MethodPut, "/api/ext/channel-policy/5", body, "5")
		assert.False(t, response.Success, body)
	}
	var count int64
	require.NoError(t, db.Model(&ChannelPolicy{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestPolicyAPISaveAndCacheRefresh(t *testing.T) {
	db := setupPolicyAPITestDB(t)
	response := callPolicyAPI(t, UpdateChannelPolicy, http.MethodPut, "/api/ext/channel-policy/5", fullPolicyBody, "5")
	require.True(t, response.Success, response.Message)
	saved := decodeResponseData[PolicyPayload](t, response)
	assert.Equal(t, 5, saved.ChannelId)
	assert.True(t, saved.Schedule.Enabled)
	assert.Equal(t, "Asia/Shanghai", saved.Schedule.Timezone)
	require.Len(t, saved.Schedule.Windows, 1)
	require.NotNil(t, saved.CooldownSeconds)
	assert.Equal(t, 20, *saved.CooldownSeconds)
	assert.True(t, saved.DisableAutoBanOn429)
	assert.Equal(t, "pool", saved.EgressMode)
	assert.Equal(t, []string{"tokyo", "us"}, saved.EgressIDs)
	assert.Equal(t, "weighted_random", saved.EgressStrategy)
	assert.Equal(t, "sess", saved.EgressStickyKey)
	assert.True(t, saved.EgressFailoverEnabled)
	assert.True(t, saved.EgressRequired)
	assert.Equal(t, 4, saved.MaxConcurrency)
	assert.Equal(t, 500, saved.ConcurrencyQueueWaitMs)
	assert.True(t, saved.CompletionSensitiveCheckEnabled)
	assert.Equal(t, "mk", saved.MultiKeyEgressID)
	assert.Equal(t, 30, saved.MultiKeySwitchCooldownSeconds)
	assert.Equal(t, 20, saved.MultiKeyPerKeyLimitPerMinute)
	assert.Positive(t, saved.UpdatedAt)

	stored, found, err := findChannelPolicy(db, 5)
	require.NoError(t, err)
	require.True(t, found)
	require.NotNil(t, stored.CooldownSeconds)
	assert.Equal(t, 20, *stored.CooldownSeconds)
	assert.Equal(t, []string{"gpt-4o"}, unmarshalStringList(stored.PeakSkipModels))

	shanghai := mustLocation(t, "Asia/Shanghai")
	inside := time.Date(2026, 1, 7, 10, 0, 0, 0, shanghai)
	outside := time.Date(2026, 1, 7, 13, 0, 0, 0, shanghai)
	assert.Equal(t, []int{5}, LocalCandidateFilter([]int{5}, "other", inside), "save refreshes cache")
	assert.Empty(t, LocalCandidateFilter([]int{5}, "other", outside))
	withPeakSetting(t, PeakSetting{Enabled: true, Timezone: DefaultPeakTimezone, Windows: defaultPeakWindows()})
	assert.Empty(t, LocalCandidateFilter([]int{5}, "gpt-4o", inside))
	assert.Positive(t, policySyncRevision(t), "save bumps the node sync topic")
}

func TestPolicyAPIUpdateListAndClearCooldown(t *testing.T) {
	db := setupPolicyAPITestDB(t)
	response := callPolicyAPI(t, UpdateChannelPolicy, http.MethodPut, "/api/ext/channel-policy/5", fullPolicyBody, "5")
	require.True(t, response.Success)
	response = callPolicyAPI(t, UpdateChannelPolicy, http.MethodPut, "/api/ext/channel-policy/5", `{"cooldown_seconds":null,"schedule":{"enabled":false,"timezone":"","windows":[]}}`, "5")
	require.True(t, response.Success)
	stored, found, err := findChannelPolicy(db, 5)
	require.NoError(t, err)
	require.True(t, found)
	assert.Nil(t, stored.CooldownSeconds)
	assert.False(t, stored.ScheduleEnabled)
	shanghai := mustLocation(t, "Asia/Shanghai")
	outside := time.Date(2026, 1, 7, 13, 0, 0, 0, shanghai)
	assert.Equal(t, []int{5}, LocalCandidateFilter([]int{5}, "other", outside), "cache refresh clears schedule")

	createTestPolicy(t, db, ChannelPolicy{ChannelId: 6, EgressMode: "fixed"})
	response = callPolicyAPI(t, ListChannelPolicies, http.MethodGet, "/api/ext/channel-policy", "", "")
	require.True(t, response.Success)
	list := decodeResponseData[[]PolicyPayload](t, response)
	assert.Len(t, list, 2)
	assert.Equal(t, 5, list[0].ChannelId)
	assert.Equal(t, 6, list[1].ChannelId)

	MarkChannelCooldown(5, ChannelCooldownWholeChannel, 60, "test")
	assert.Positive(t, ChannelKeyCooldownRemaining(5, ChannelCooldownWholeChannel))
	beforeClear := policySyncRevision(t)
	response = callPolicyAPI(t, ClearChannelPolicyCooldown, http.MethodPost, "/api/ext/channel-policy/5/cooldown/clear", "", "5")
	require.True(t, response.Success)
	assert.Zero(t, ChannelKeyCooldownRemaining(5, ChannelCooldownWholeChannel))
	assert.Greater(t, policySyncRevision(t), beforeClear, "cooldown clear bumps the node sync topic")

	response = callPolicyAPI(t, GetChannelPolicy, http.MethodGet, "/api/ext/channel-policy/abc", "", "abc")
	assert.False(t, response.Success)
}

func TestPeakSettingConfigAndIsPeakAt(t *testing.T) {
	db := setupPolicyTestDB(t)
	New().RegisterConfig()
	require.NotNil(t, config.GlobalConfig.Get(PeakSettingName))

	defaults := Get()
	assert.True(t, defaults.Enabled)
	assert.Equal(t, DefaultPeakTimezone, defaults.Timezone)
	require.Len(t, defaults.Windows, 2)
	assert.Equal(t, []int{1, 2, 3, 4, 5}, defaults.Windows[0].Days)
	assert.Equal(t, "09:00", defaults.Windows[0].Start)
	assert.Equal(t, "12:00", defaults.Windows[0].End)
	assert.Equal(t, "14:00", defaults.Windows[1].Start)
	assert.Equal(t, "18:00", defaults.Windows[1].End)

	shanghai := mustLocation(t, "Asia/Shanghai")
	assert.True(t, IsPeakAt(time.Date(2026, 1, 7, 10, 0, 0, 0, shanghai)))
	assert.False(t, IsPeakAt(time.Date(2026, 1, 7, 12, 0, 0, 0, shanghai)))
	assert.True(t, IsPeakAt(time.Date(2026, 1, 7, 14, 0, 0, 0, shanghai)))
	assert.False(t, IsPeakAt(time.Date(2026, 1, 7, 18, 0, 0, 0, shanghai)))
	assert.False(t, IsPeakAt(time.Date(2026, 1, 10, 10, 0, 0, 0, shanghai)))
	assert.True(t, IsPeakAt(time.Date(2026, 1, 7, 2, 0, 0, 0, time.UTC)))
	assert.False(t, IsPeakAt(time.Date(2026, 1, 7, 5, 0, 0, 0, time.UTC)))

	registered := config.GlobalConfig.Get(PeakSettingName)
	require.NoError(t, config.UpdateConfigFromMap(registered, map[string]string{"enabled": "false"}))
	assert.False(t, IsPeakAt(time.Date(2026, 1, 7, 10, 0, 0, 0, shanghai)))
	require.NoError(t, config.UpdateConfigFromMap(registered, map[string]string{
		"enabled":  "true",
		"timezone": "UTC",
		"windows":  `[{"days":[1,2,3,4,5],"start":"09:00","end":"12:00"}]`,
	}))
	updated := Get()
	assert.Equal(t, "UTC", updated.Timezone)
	assert.True(t, IsPeakAt(time.Date(2026, 1, 7, 10, 0, 0, 0, time.UTC)))
	assert.False(t, IsPeakAt(time.Date(2026, 1, 7, 10, 0, 0, 0, shanghai)))

	assert.NoError(t, ValidatePeakSetting(defaults))
	assert.NoError(t, Validate(defaults))
	assert.Error(t, ValidatePeakSetting(PeakSetting{Enabled: true, Timezone: "", Windows: nil}))
	assert.Error(t, ValidatePeakSetting(PeakSetting{Enabled: true, Timezone: "Mars/Olympus"}))
	assert.Error(t, ValidatePeakSetting(PeakSetting{Enabled: true, Timezone: "UTC", Windows: []ChannelScheduleWindow{{Start: "25:00", End: "26:00"}}}))
	assert.Error(t, ValidatePeakSetting(PeakSetting{Enabled: true, Timezone: "UTC", Windows: []ChannelScheduleWindow{{Days: []int{7}, Start: "09:00", End: "10:00"}}}))
	assert.NoError(t, ValidateTimezone(" Asia/Shanghai "))
	assert.Error(t, ValidateTimezone(""))
	assert.NoError(t, ValidateWindowsJSON(`[{"start":"09:00","end":"12:00"}]`))
	assert.Error(t, ValidateWindowsJSON(`not json`))

	beforePeakUpdate := policySyncRevision(t)
	response := callPolicyAPI(t, UpdatePeakSetting, http.MethodPut, "/api/ext/channel-policy/peak-setting", `{"enabled":false,"timezone":"UTC","windows":[{"days":[1,2,3,4,5],"start":"09:00","end":"12:00"}]}`, "")
	require.True(t, response.Success, response.Message)
	apiSetting := decodeResponseData[PeakSetting](t, response)
	assert.False(t, apiSetting.Enabled)
	assert.Equal(t, "UTC", apiSetting.Timezone)
	assert.False(t, IsPeakAt(time.Date(2026, 1, 7, 10, 0, 0, 0, time.UTC)))
	var storedOption model.Option
	require.NoError(t, db.Where(&model.Option{Key: PeakSettingOptionEnabled}).First(&storedOption).Error)
	assert.Equal(t, "false", storedOption.Value)
	assert.Greater(t, policySyncRevision(t), beforePeakUpdate, "peak setting save bumps the node sync topic")

	beforeInvalidPeakUpdate := policySyncRevision(t)
	response = callPolicyAPI(t, UpdatePeakSetting, http.MethodPut, "/api/ext/channel-policy/peak-setting", `{"enabled":true,"timezone":"Mars/Olympus","windows":[]}`, "")
	assert.False(t, response.Success)
	assert.Equal(t, "UTC", Get().Timezone)
	assert.Equal(t, beforeInvalidPeakUpdate, policySyncRevision(t), "rejected peak setting does not bump the topic")
}

func TestModuleRegistersHooksJobsAndRoutes(t *testing.T) {
	db := setupPolicyTestDB(t)
	require.NoError(t, db.AutoMigrate(&ChannelPolicy{}))
	withPeakSetting(t, PeakSetting{Enabled: false, Timezone: DefaultPeakTimezone, Windows: defaultPeakWindows()})
	createTestPolicy(t, db, ChannelPolicy{
		ChannelId:           7,
		ScheduleEnabled:     true,
		ScheduleTimezone:    "Asia/Shanghai",
		ScheduleWindows:     mustJSON(t, []ChannelScheduleWindow{{Days: []int{1, 2, 3, 4, 5}, Start: "09:00", End: "12:00"}}),
		DisableAutoBanOn429: true,
	})
	previousFilter := model.LocalCandidateFilter
	previousErrorHook := service.LocalChannelErrorHook
	t.Cleanup(func() {
		model.LocalCandidateFilter = previousFilter
		service.LocalChannelErrorHook = previousErrorHook
	})

	New().RegisterEarlyHooks()
	shanghai := mustLocation(t, "Asia/Shanghai")
	assert.Empty(t, model.LocalCandidateFilter([]int{7}, "m", time.Date(2026, 1, 7, 13, 0, 0, 0, shanghai)))
	assert.Equal(t, []int{7}, model.LocalCandidateFilter([]int{7}, "m", time.Date(2026, 1, 7, 10, 0, 0, 0, shanghai)))

	channelError := &relaytypes.ChannelError{ChannelId: 7, AutoBan: true}
	service.LocalChannelErrorHook(newHookContext(), channelError, openAIError(http.StatusTooManyRequests, "rate_limit_error", "rate_limit_exceeded"))
	assert.False(t, channelError.AutoBan)

	stop, err := New().StartJobs(context.Background())
	require.NoError(t, err)
	require.NotNil(t, stop)
	done := make(chan struct{})
	go func() {
		stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("StartJobs stop did not return")
	}

	engine := gin.New()
	New().RegisterAPIRoutes(engine.Group("/api"))
	routes := make(map[string]bool, len(engine.Routes()))
	for _, route := range engine.Routes() {
		routes[route.Method+" "+route.Path] = true
	}
	assert.True(t, routes["GET /api/ext/channel-policy"])
	assert.True(t, routes["GET /api/ext/channel-policy/peak-setting"])
	assert.True(t, routes["PUT /api/ext/channel-policy/peak-setting"])
	assert.True(t, routes["GET /api/ext/channel-policy/:channel_id"])
	assert.True(t, routes["PUT /api/ext/channel-policy/:channel_id"])
	assert.True(t, routes["POST /api/ext/channel-policy/:channel_id/cooldown/clear"])
}

func TestCooldownClearPropagatesAcrossNodesViaRedisMarker(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	require.NoError(t, client.Ping(context.Background()).Err())
	previousEnabled, previousRDB := common.RedisEnabled, common.RDB
	common.RedisEnabled, common.RDB = true, client
	t.Cleanup(func() {
		common.RedisEnabled, common.RDB = previousEnabled, previousRDB
		ResetForTest()
		_ = client.Close()
	})
	ResetForTest()

	MarkChannelCooldown(42, ChannelCooldownWholeChannel, 60, "first")
	require.Eventually(t, func() bool {
		return server.HGet(channelCooldownRedisKey, channelCooldownField(42, ChannelCooldownWholeChannel)) != ""
	}, time.Second, 10*time.Millisecond)
	assert.Positive(t, ChannelKeyCooldownRemaining(42, ChannelCooldownWholeChannel))

	clearAt := time.Now().Add(time.Millisecond).UnixNano()
	server.HDel(channelCooldownRedisKey, channelCooldownField(42, ChannelCooldownWholeChannel))
	server.HSet(channelCooldownRedisKey, channelCooldownClearField(42), strconv.FormatInt(clearAt, 10))
	RefreshCooldownCacheFromRedis()
	assert.Zero(t, ChannelKeyCooldownRemaining(42, ChannelCooldownWholeChannel))

	time.Sleep(2 * time.Millisecond)
	MarkChannelCooldown(42, ChannelCooldownWholeChannel, 60, "after-clear")
	require.Eventually(t, func() bool {
		return server.HGet(channelCooldownRedisKey, channelCooldownField(42, ChannelCooldownWholeChannel)) != ""
	}, time.Second, 10*time.Millisecond)
	RefreshCooldownCacheFromRedis()
	assert.Positive(t, ChannelKeyCooldownRemaining(42, ChannelCooldownWholeChannel))
}

func TestCooldownClearMarkerWithRealRedis(t *testing.T) {
	redisURL := strings.TrimSpace(os.Getenv("EXT_REDIS_TEST_URL"))
	if redisURL == "" {
		t.Skip("EXT_REDIS_TEST_URL not set")
	}
	opts, err := redis.ParseURL(redisURL)
	require.NoError(t, err)
	require.NotZero(t, opts.DB, "EXT_REDIS_TEST_URL must select a dedicated non-zero Redis DB")
	setupPolicyTestDB(t)
	client := redis.NewClient(opts)
	require.NoError(t, client.Ping(context.Background()).Err())
	previousEnabled, previousRDB := common.RedisEnabled, common.RDB
	common.RedisEnabled, common.RDB = true, client
	t.Cleanup(func() {
		common.RedisEnabled, common.RDB = previousEnabled, previousRDB
		ResetForTest()
		_ = client.Close()
	})
	ResetForTest()
	ctx := context.Background()
	require.NoError(t, client.Del(ctx, channelCooldownRedisKey).Err())
	t.Cleanup(func() { _ = client.Del(context.Background(), channelCooldownRedisKey).Err() })

	const channelID = 424242
	MarkChannelCooldown(channelID, ChannelCooldownWholeChannel, 60, "real-redis-first")
	require.Eventually(t, func() bool {
		raw, err := client.HGet(ctx, channelCooldownRedisKey, channelCooldownField(channelID, ChannelCooldownWholeChannel)).Result()
		return err == nil && raw != ""
	}, 2*time.Second, 10*time.Millisecond)
	assert.Positive(t, ChannelKeyCooldownRemaining(channelID, ChannelCooldownWholeChannel))

	ClearChannelCooldown(channelID)
	require.Eventually(t, func() bool {
		raw, err := client.HGet(ctx, channelCooldownRedisKey, channelCooldownClearField(channelID)).Result()
		return err == nil && raw != ""
	}, 2*time.Second, 10*time.Millisecond)
	exists, err := client.HExists(ctx, channelCooldownRedisKey, channelCooldownField(channelID, ChannelCooldownWholeChannel)).Result()
	require.NoError(t, err)
	assert.False(t, exists)
	assert.Zero(t, ChannelKeyCooldownRemaining(channelID, ChannelCooldownWholeChannel))

	clearRaw, err := client.HGet(ctx, channelCooldownRedisKey, channelCooldownClearField(channelID)).Result()
	require.NoError(t, err)
	clearedAt, err := strconv.ParseInt(clearRaw, 10, 64)
	require.NoError(t, err)
	stale := channelCooldownMark{until: time.Now().Add(60 * time.Second).Unix(), markedAt: clearedAt - int64(time.Second)}
	require.NoError(t, client.HSet(ctx, channelCooldownRedisKey, channelCooldownField(channelID+1, ChannelCooldownWholeChannel), encodeChannelCooldownValue(stale)).Err())
	require.NoError(t, client.HSet(ctx, channelCooldownRedisKey, channelCooldownClearField(channelID+1), strconv.FormatInt(clearedAt, 10)).Err())
	RefreshCooldownCacheFromRedis()
	assert.Zero(t, ChannelKeyCooldownRemaining(channelID+1, ChannelCooldownWholeChannel), "stale remote mark older than clear marker must be ignored")

	time.Sleep(2 * time.Millisecond)
	MarkChannelCooldown(channelID, ChannelCooldownWholeChannel, 60, "real-redis-after-clear")
	require.Eventually(t, func() bool {
		raw, err := client.HGet(ctx, channelCooldownRedisKey, channelCooldownField(channelID, ChannelCooldownWholeChannel)).Result()
		return err == nil && raw != ""
	}, 2*time.Second, 10*time.Millisecond)
	RefreshCooldownCacheFromRedis()
	assert.Positive(t, ChannelKeyCooldownRemaining(channelID, ChannelCooldownWholeChannel))

	const remoteChannelID = 424243
	MarkChannelCooldown(remoteChannelID, ChannelCooldownWholeChannel, 60, "remote-clear-target")
	require.Eventually(t, func() bool {
		raw, err := client.HGet(ctx, channelCooldownRedisKey, channelCooldownField(remoteChannelID, ChannelCooldownWholeChannel)).Result()
		return err == nil && raw != ""
	}, 2*time.Second, 10*time.Millisecond)
	assert.Positive(t, ChannelKeyCooldownRemaining(remoteChannelID, ChannelCooldownWholeChannel))
	remoteClearAt := time.Now().Add(time.Millisecond).UnixNano()
	require.NoError(t, client.HDel(ctx, channelCooldownRedisKey, channelCooldownField(remoteChannelID, ChannelCooldownWholeChannel)).Err())
	require.NoError(t, client.HSet(ctx, channelCooldownRedisKey, channelCooldownClearField(remoteChannelID), strconv.FormatInt(remoteClearAt, 10)).Err())
	RefreshCooldownCacheFromRedis()
	assert.Zero(t, ChannelKeyCooldownRemaining(remoteChannelID, ChannelCooldownWholeChannel))
	time.Sleep(2 * time.Millisecond)
	MarkChannelCooldown(remoteChannelID, ChannelCooldownWholeChannel, 60, "remote-after-clear")
	require.Eventually(t, func() bool {
		raw, err := client.HGet(ctx, channelCooldownRedisKey, channelCooldownField(remoteChannelID, ChannelCooldownWholeChannel)).Result()
		return err == nil && raw != ""
	}, 2*time.Second, 10*time.Millisecond)
	RefreshCooldownCacheFromRedis()
	assert.Positive(t, ChannelKeyCooldownRemaining(remoteChannelID, ChannelCooldownWholeChannel))
}

const channelPolicySyncTestHelperEnv = "CHANNELPOLICY_SYNC_TEST_HELPER"

func TestChannelPolicySyncTopicReloadsCachesThroughNodeSync(t *testing.T) {
	if os.Getenv(channelPolicySyncTestHelperEnv) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestChannelPolicySyncTopicReloadsCachesThroughNodeSync$", "-test.v")
		cmd.Env = append(os.Environ(), channelPolicySyncTestHelperEnv+"=1")
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, string(output))
		assert.Contains(t, string(output), "--- PASS: TestChannelPolicySyncTopicReloadsCachesThroughNodeSync")
		return
	}

	db := setupPolicyTestDB(t)
	require.NoError(t, db.AutoMigrate(&ChannelPolicy{}, &model.SystemInstance{}))
	withPeakSetting(t, PeakSetting{Enabled: false, Timezone: DefaultPeakTimezone, Windows: defaultPeakWindows()})
	previousNodeName := common.NodeName
	previousFilter := model.LocalCandidateFilter
	previousErrorHook := service.LocalChannelErrorHook
	common.NodeName = "node-sync-test"
	t.Cleanup(func() {
		common.NodeName = previousNodeName
		model.LocalCandidateFilter = previousFilter
		service.LocalChannelErrorHook = previousErrorHook
	})

	New().RegisterEarlyHooks()
	status, err := service.GetNodeSyncStatus()
	require.NoError(t, err)
	topics := make([]string, 0, len(status.Topics))
	for _, topic := range status.Topics {
		topics = append(topics, topic.Topic)
	}
	assert.Contains(t, topics, ChannelPolicySyncTopic)

	createTestPolicy(t, db, ChannelPolicy{ChannelId: 8, DisableAutoBanOn429: true})
	windows := `[{"days":[1,2,3,4,5],"start":"09:00","end":"12:00"}]`
	for key, value := range map[string]string{
		PeakSettingOptionEnabled:  "true",
		PeakSettingOptionTimezone: "UTC",
		PeakSettingOptionWindows:  windows,
	} {
		require.NoError(t, db.Save(&model.Option{Key: key, Value: value}).Error)
	}
	require.Nil(t, policyForChannel(8), "policy cache is stale before node sync")
	assert.Equal(t, DefaultPeakTimezone, Get().Timezone, "peak setting is stale before node sync")

	model.BumpSyncTopic(ChannelPolicySyncTopic)
	var tasks []model.SystemTask
	require.NoError(t, db.Where("type = ?", model.SyncTaskType(ChannelPolicySyncTopic)).Find(&tasks).Error)
	require.Len(t, tasks, 1)
	assert.Equal(t, model.SystemTaskStatusPending, tasks[0].Status)
	assert.JSONEq(t, `{"node":"node-sync-test"}`, tasks[0].Payload)

	service.StartNodeSync()
	require.Eventually(t, func() bool {
		return service.NodeSyncStates()[ChannelPolicySyncTopic].AppliedAt != 0 &&
			policyForChannel(8) != nil && Get().Timezone == "UTC"
	}, 10*time.Second, 50*time.Millisecond)

	policy, found := LookupChannelPolicy(8)
	require.True(t, found)
	assert.True(t, policy.DisableAutoBanOn429)
	updated := Get()
	assert.True(t, updated.Enabled)
	assert.Equal(t, "UTC", updated.Timezone)
	require.Len(t, updated.Windows, 1)
	assert.True(t, IsPeakAt(time.Date(2026, 1, 7, 10, 0, 0, 0, time.UTC)))
	common.OptionMapRWMutex.RLock()
	assert.Equal(t, "UTC", common.OptionMap[PeakSettingOptionTimezone])
	common.OptionMapRWMutex.RUnlock()
	require.Eventually(t, func() bool {
		instances, err := model.ListSystemInstances()
		return err == nil && len(instances) > 0
	}, 5*time.Second, 20*time.Millisecond)
}
