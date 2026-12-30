package chatlog

import (
	"context"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestChatLogBodyFieldsUseMySQLLongText(t *testing.T) {
	db := &gorm.DB{Config: &gorm.Config{Dialector: mysql.New(mysql.Config{SkipInitializeWithVersion: true})}}
	for _, name := range []string{"RequestBody", "ResponseBody"} {
		field, found := reflect.TypeOf(ChatLog{}).FieldByName(name)
		require.True(t, found, name)
		dataTyper, ok := reflect.New(field.Type).Interface().(interface {
			GormDBDataType(*gorm.DB, *schema.Field) string
		})
		require.True(t, ok, name)
		assert.Equal(t, "longtext", dataTyper.GormDBDataType(db, nil), name)
	}
}

func openChatLogTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func resetChatLogStateForTest(t *testing.T) {
	t.Helper()
	configMu.RLock()
	previousEnabled, previousDir, previousMax := chatLogEnabled, chatLogJSONLDir, chatLogMaxBodySize
	configMu.RUnlock()
	filterMu.RLock()
	previousChannels := maps.Clone(chatLogChannels)
	previousGroups := maps.Clone(chatLogGroups)
	filterMu.RUnlock()
	t.Cleanup(func() {
		configMu.Lock()
		chatLogEnabled, chatLogJSONLDir, chatLogMaxBodySize = previousEnabled, previousDir, previousMax
		configMu.Unlock()
		filterMu.Lock()
		chatLogChannels, chatLogGroups = previousChannels, previousGroups
		filterMu.Unlock()
	})
}

func setupChatLogTestDB(t *testing.T, separateLogDB bool) (*gorm.DB, *gorm.DB) {
	t.Helper()
	resetChatLogStateForTest(t)
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousOptionMap := common.OptionMap
	previousErrorWriter := gin.DefaultErrorWriter

	common.OptionMapRWMutex.Lock()
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	gin.DefaultErrorWriter = io.Discard

	mainDB := openChatLogTestDB(t)
	logDB := mainDB
	if separateLogDB {
		logDB = openChatLogTestDB(t)
	}
	model.DB, model.LOG_DB = mainDB, logDB

	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptionMap
		common.OptionMapRWMutex.Unlock()
		gin.DefaultErrorWriter = previousErrorWriter
	})
	return mainDB, logDB
}

func newChatLogTestContext(method, target, body string) (*gin.Context, *httptest.ResponseRecorder) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		ctx.Request.Header.Set("Content-Type", "application/json")
	}
	return ctx, recorder
}

func TestShouldRecordChatLogFiltersAndEnabled(t *testing.T) {
	setupChatLogTestDB(t, false)
	t.Setenv("CHAT_LOG_ENABLED", "true")
	t.Setenv("CHAT_LOG_JSONL_DIR", t.TempDir())
	t.Setenv("CHAT_LOG_MAX_BODY_BYTES", "")
	InitChatLog()

	assert.True(t, IsChatLogEnabled())
	assert.True(t, ShouldRecordChatLog(10, "default"))

	SetChatLogChannel(10, true)
	SetChatLogChannel(10, true)
	assert.True(t, ShouldRecordChatLog(10, "default"))
	assert.False(t, ShouldRecordChatLog(11, "default"))

	SetChatLogGroup("vip", true)
	assert.True(t, ShouldRecordChatLog(11, "vip"))
	assert.True(t, ShouldRecordChatLog(10, "other"))
	assert.False(t, ShouldRecordChatLog(11, "default"))

	SetChatLogChannel(10, false)
	assert.False(t, ShouldRecordChatLog(10, "default"))
	assert.True(t, ShouldRecordChatLog(11, "vip"))
	SetChatLogGroup("vip", false)
	assert.True(t, ShouldRecordChatLog(99, "anything"))

	common.OptionMapRWMutex.Lock()
	common.OptionMap["ChatLogChannels"] = `[7]`
	common.OptionMap["ChatLogGroups"] = `["vip","__none__"]`
	common.OptionMapRWMutex.Unlock()
	InitChatLog()
	assert.True(t, ShouldRecordChatLog(7, "default"))
	assert.True(t, ShouldRecordChatLog(8, "vip"))
	assert.False(t, ShouldRecordChatLog(8, "default"))

	t.Setenv("CHAT_LOG_ENABLED", "1")
	InitChatLog()
	assert.False(t, IsChatLogEnabled())
	assert.False(t, ShouldRecordChatLog(7, "vip"))
}

func TestSanitizeChatLogBodyUTF8AndTruncation(t *testing.T) {
	resetChatLogStateForTest(t)
	previousErrorWriter := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = io.Discard
	t.Cleanup(func() { gin.DefaultErrorWriter = previousErrorWriter })

	t.Setenv("CHAT_LOG_ENABLED", "false")
	t.Setenv("CHAT_LOG_JSONL_DIR", t.TempDir())
	body := strings.Repeat("猫", 10)

	t.Setenv("CHAT_LOG_MAX_BODY_BYTES", "17")
	InitChatLog()
	got := sanitizeChatLogBody(body)
	assert.True(t, utf8.ValidString(got))
	assert.Equal(t, "猫"+chatLogTruncSuffix, got)
	assert.LessOrEqual(t, len(got), 17)

	assert.Equal(t, "ab", sanitizeChatLogBody(string([]byte{'a', 0xff, 0xfe, 'b'})))

	t.Setenv("CHAT_LOG_MAX_BODY_BYTES", "5")
	InitChatLog()
	got = sanitizeChatLogBody(body)
	assert.True(t, utf8.ValidString(got))
	assert.Equal(t, chatLogTruncSuffix[:5], got)

	t.Setenv("CHAT_LOG_MAX_BODY_BYTES", "0")
	InitChatLog()
	assert.Equal(t, body, sanitizeChatLogBody(body))

	t.Setenv("CHAT_LOG_MAX_BODY_BYTES", "not-a-number")
	assert.Equal(t, defaultChatLogMaxBodySize, getChatLogMaxBodySize())
	InitChatLog()
	assert.Equal(t, body, sanitizeChatLogBody(body))

	t.Setenv("CHAT_LOG_MAX_BODY_BYTES", "-1")
	assert.Equal(t, defaultChatLogMaxBodySize, getChatLogMaxBodySize())
}

func TestRecordChatLogWritesDatabaseAndJSONL(t *testing.T) {
	mainDB, logDB := setupChatLogTestDB(t, true)
	require.NoError(t, logDB.AutoMigrate(&ChatLog{}))

	jsonlDir := t.TempDir()
	t.Setenv("CHAT_LOG_ENABLED", "true")
	t.Setenv("CHAT_LOG_JSONL_DIR", jsonlDir)
	t.Setenv("CHAT_LOG_MAX_BODY_BYTES", "17")
	InitChatLog()

	RecordChatLog(ChatLogParams{
		RequestId:       "req-1",
		UserId:          2,
		TokenId:         3,
		TokenName:       "token-a",
		Group:           "vip",
		OriginModel:     "gpt-origin",
		UpstreamModel:   "gpt-upstream",
		ChannelId:       9,
		ChannelName:     "primary",
		ChannelType:     1,
		IsStream:        true,
		RetryCount:      2,
		UsedChannels:    "9,10",
		ConversionChain: "openai->claude",
		RelayFormat:     "openai",
		RequestBody:     "hello",
		ResponseBody:    strings.Repeat("猫", 10),
		LatencyMs:       123,
	})

	var count int64
	require.NoError(t, logDB.Model(&ChatLog{}).Count(&count).Error)
	assert.EqualValues(t, 1, count)
	assert.False(t, mainDB.Migrator().HasTable(&ChatLog{}))

	var got ChatLog
	require.NoError(t, logDB.First(&got).Error)
	assert.Positive(t, got.Id)
	assert.Positive(t, got.CreatedAt)
	assert.Equal(t, "req-1", got.RequestId)
	assert.Equal(t, 2, got.UserId)
	assert.Equal(t, 3, got.TokenId)
	assert.Equal(t, "token-a", got.TokenName)
	assert.Equal(t, "vip", got.Group)
	assert.Equal(t, "gpt-origin", got.OriginModel)
	assert.Equal(t, "gpt-upstream", got.UpstreamModel)
	assert.Equal(t, 9, got.ChannelId)
	assert.Equal(t, "primary", got.ChannelName)
	assert.Equal(t, 1, got.ChannelType)
	assert.True(t, got.IsStream)
	assert.Equal(t, 2, got.RetryCount)
	assert.Equal(t, "9,10", got.UsedChannels)
	assert.Equal(t, "openai->claude", got.ConversionChain)
	assert.Equal(t, "openai", got.RelayFormat)
	assert.Equal(t, model.LongText("hello"), got.RequestBody)
	assert.Equal(t, model.LongText("猫"+chatLogTruncSuffix), got.ResponseBody)
	assert.EqualValues(t, 123, got.LatencyMs)

	filename := filepath.Join(jsonlDir, "chat_"+time.Unix(got.CreatedAt, 0).Format("2006-01-02")+".jsonl")
	data, err := os.ReadFile(filename)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	require.Len(t, lines, 1)
	var jsonlEntry ChatLog
	require.NoError(t, common.UnmarshalJsonStr(lines[0], &jsonlEntry))
	assert.Equal(t, got.RequestId, jsonlEntry.RequestId)
	assert.Equal(t, got.Group, jsonlEntry.Group)
	assert.Equal(t, got.RequestBody, jsonlEntry.RequestBody)
	assert.Equal(t, got.ResponseBody, jsonlEntry.ResponseBody)
	assert.Equal(t, got.ChannelId, jsonlEntry.ChannelId)

	SetChatLogChannel(999, true)
	RecordChatLog(ChatLogParams{RequestId: "req-filtered", ChannelId: 1, Group: "default"})
	require.NoError(t, logDB.Model(&ChatLog{}).Count(&count).Error)
	assert.EqualValues(t, 1, count)

	blockedDir := filepath.Join(t.TempDir(), "not-a-dir")
	require.NoError(t, os.WriteFile(blockedDir, []byte("x"), 0o600))
	t.Setenv("CHAT_LOG_JSONL_DIR", blockedDir)
	InitChatLog()
	RecordChatLog(ChatLogParams{RequestId: "req-jsonl-failure", Group: "default"})
	require.NoError(t, logDB.Model(&ChatLog{}).Count(&count).Error)
	assert.EqualValues(t, 2, count)
}

func TestQueryChatLogsPaginationFiltersAndOrdering(t *testing.T) {
	_, logDB := setupChatLogTestDB(t, false)
	require.NoError(t, logDB.AutoMigrate(&ChatLog{}))
	rows := []ChatLog{
		{RequestId: "r1", ChannelId: 1, Group: "default", OriginModel: "m1"},
		{RequestId: "r2", ChannelId: 1, Group: "vip", OriginModel: "m2"},
		{RequestId: "r3", ChannelId: 2, Group: "vip", OriginModel: "m1"},
		{RequestId: "r4", ChannelId: 2, Group: "default", OriginModel: "m2"},
		{RequestId: "r5", ChannelId: 1, Group: "default", OriginModel: "m1"},
	}
	for i := range rows {
		rows[i].CreatedAt = int64(1000 + i)
		require.NoError(t, logDB.Create(&rows[i]).Error)
	}

	logs, total, err := QueryChatLogs(1, 2, 0, "", "")
	require.NoError(t, err)
	assert.EqualValues(t, 5, total)
	require.Len(t, logs, 2)
	assert.Equal(t, "r5", logs[0].RequestId)
	assert.Equal(t, "r4", logs[1].RequestId)

	logs, total, err = QueryChatLogs(2, 2, 0, "", "")
	require.NoError(t, err)
	assert.EqualValues(t, 5, total)
	require.Len(t, logs, 2)
	assert.Equal(t, "r3", logs[0].RequestId)
	assert.Equal(t, "r2", logs[1].RequestId)

	logs, total, err = QueryChatLogs(1, 20, 1, "", "")
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	require.Len(t, logs, 3)
	assert.Equal(t, []string{"r5", "r2", "r1"}, []string{logs[0].RequestId, logs[1].RequestId, logs[2].RequestId})

	logs, total, err = QueryChatLogs(1, 20, 0, "vip", "")
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
	require.Len(t, logs, 2)
	assert.Equal(t, "r3", logs[0].RequestId)
	assert.Equal(t, "r2", logs[1].RequestId)

	logs, total, err = QueryChatLogs(1, 20, 1, "default", "m1")
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
	require.Len(t, logs, 2)
	assert.Equal(t, "r5", logs[0].RequestId)
	assert.Equal(t, "r1", logs[1].RequestId)
}

func TestGetChatLogsHandlerResponseShape(t *testing.T) {
	_, logDB := setupChatLogTestDB(t, false)
	require.NoError(t, logDB.AutoMigrate(&ChatLog{}))
	rows := []ChatLog{
		{RequestId: "r1", ChannelId: 1, Group: "default", OriginModel: "m1"},
		{RequestId: "r2", ChannelId: 1, Group: "vip", OriginModel: "m2"},
		{RequestId: "r3", ChannelId: 2, Group: "default", OriginModel: "m1"},
	}
	for i := range rows {
		require.NoError(t, logDB.Create(&rows[i]).Error)
	}

	gin.SetMode(gin.TestMode)
	ctx, recorder := newChatLogTestContext(http.MethodGet, "/api/chat-log/?page=1&page_size=2&channel_id=1", "")
	GetChatLogs(ctx)
	assert.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool       `json:"success"`
		Data    []*ChatLog `json:"data"`
		Total   int64      `json:"total"`
	}
	require.NoError(t, common.UnmarshalJsonStr(recorder.Body.String(), &response))
	assert.True(t, response.Success)
	assert.EqualValues(t, 2, response.Total)
	require.Len(t, response.Data, 2)
	assert.Equal(t, "r2", response.Data[0].RequestId)
	assert.Equal(t, "r1", response.Data[1].RequestId)

	model.DB, model.LOG_DB = nil, nil
	ctx, recorder = newChatLogTestContext(http.MethodGet, "/api/chat-log/", "")
	GetChatLogs(ctx)
	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
	assert.JSONEq(t, `{"success":false,"message":"chat log database is not initialized"}`, recorder.Body.String())
	logs, total, err := QueryChatLogs(1, 20, 0, "", "")
	assert.Nil(t, logs)
	assert.Zero(t, total)
	assert.Error(t, err)
	assert.Error(t, UpdateChatLogFilters([]int{1}, nil))
}

func TestChatLogConfigHandlersPersistOptions(t *testing.T) {
	mainDB, _ := setupChatLogTestDB(t, false)
	require.NoError(t, mainDB.AutoMigrate(&model.Option{}, &model.SystemTask{}))
	t.Setenv("CHAT_LOG_ENABLED", "true")
	t.Setenv("CHAT_LOG_JSONL_DIR", t.TempDir())
	t.Setenv("CHAT_LOG_MAX_BODY_BYTES", "")
	InitChatLog()
	gin.SetMode(gin.TestMode)

	ctx, recorder := newChatLogTestContext(http.MethodGet, "/api/chat-log/config", "")
	GetChatLogConfig(ctx)
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.JSONEq(t, `{"success":true,"channels":[],"groups":[],"enabled":true}`, recorder.Body.String())

	ctx, recorder = newChatLogTestContext(http.MethodPost, "/api/chat-log/config", `{"channels":[2,1],"groups":["vip"," default "]}`)
	UpdateChatLogConfig(ctx)
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.JSONEq(t, `{"success":true,"message":"chat log config updated"}`, recorder.Body.String())

	channels, groups := GetChatLogFilters()
	assert.Equal(t, []int{1, 2}, channels)
	assert.Equal(t, []string{"default", "vip"}, groups)
	assert.True(t, ShouldRecordChatLog(1, "other"))
	assert.True(t, ShouldRecordChatLog(99, "vip"))
	assert.False(t, ShouldRecordChatLog(99, "other"))

	var optionRows []model.Option
	require.NoError(t, mainDB.Find(&optionRows).Error)
	optionValues := make(map[string]string, len(optionRows))
	for _, option := range optionRows {
		optionValues[option.Key] = option.Value
	}
	assert.JSONEq(t, `[1,2]`, optionValues["ChatLogChannels"])
	assert.JSONEq(t, `["default","vip"]`, optionValues["ChatLogGroups"])
	common.OptionMapRWMutex.RLock()
	assert.JSONEq(t, `[1,2]`, common.OptionMap["ChatLogChannels"])
	assert.JSONEq(t, `["default","vip"]`, common.OptionMap["ChatLogGroups"])
	common.OptionMapRWMutex.RUnlock()

	ctx, recorder = newChatLogTestContext(http.MethodGet, "/api/chat-log/config", "")
	GetChatLogConfig(ctx)
	assert.JSONEq(t, `{"success":true,"channels":[1,2],"groups":["default","vip"],"enabled":true}`, recorder.Body.String())

	ctx, recorder = newChatLogTestContext(http.MethodPost, "/api/chat-log/config", "{")
	UpdateChatLogConfig(ctx)
	assert.Equal(t, http.StatusBadRequest, recorder.Code)
	assert.Contains(t, recorder.Body.String(), `"success":false`)
	assert.Contains(t, recorder.Body.String(), `"message":"invalid request: `)

	require.NoError(t, UpdateChatLogFilters(nil, nil))
	channels, groups = GetChatLogFilters()
	assert.NotNil(t, channels)
	assert.NotNil(t, groups)
	assert.Empty(t, channels)
	assert.Empty(t, groups)
	assert.True(t, ShouldRecordChatLog(123, "anything"))
	common.OptionMapRWMutex.RLock()
	assert.Equal(t, "[]", common.OptionMap["ChatLogChannels"])
	assert.Equal(t, "[]", common.OptionMap["ChatLogGroups"])
	common.OptionMapRWMutex.RUnlock()

	t.Setenv("CHAT_LOG_ENABLED", "false")
	InitChatLog()
	ctx, recorder = newChatLogTestContext(http.MethodGet, "/api/chat-log/config", "")
	GetChatLogConfig(ctx)
	assert.JSONEq(t, `{"success":true,"channels":[],"groups":[],"enabled":false}`, recorder.Body.String())
}

func TestModuleMigrateIsIdempotent(t *testing.T) {
	module := New()
	assert.Equal(t, "chatlog", module.Name())
	assert.Nil(t, module.Models())

	t.Run("same main and log database", func(t *testing.T) {
		mainDB, _ := setupChatLogTestDB(t, false)
		for range 2 {
			require.NoError(t, module.Migrate(context.Background(), mainDB))
		}
		assert.True(t, mainDB.Migrator().HasTable(&ChatLog{}))
		assert.True(t, mainDB.Migrator().HasColumn(&ChatLog{}, "group"))
	})

	t.Run("separate log database", func(t *testing.T) {
		mainDB, logDB := setupChatLogTestDB(t, true)
		for range 2 {
			require.NoError(t, module.Migrate(context.Background(), mainDB))
		}
		assert.True(t, logDB.Migrator().HasTable(&ChatLog{}))
		assert.False(t, mainDB.Migrator().HasTable(&ChatLog{}))
	})

	t.Run("nil log database uses transaction", func(t *testing.T) {
		mainDB, _ := setupChatLogTestDB(t, false)
		model.LOG_DB = nil
		for range 2 {
			require.NoError(t, module.Migrate(context.Background(), mainDB))
		}
		assert.True(t, mainDB.Migrator().HasTable(&ChatLog{}))
	})

	t.Run("clickhouse log database skips table creation", func(t *testing.T) {
		mainDB, _ := setupChatLogTestDB(t, false)
		common.SetLogDatabaseType(common.DatabaseTypeClickHouse)
		for range 2 {
			require.NoError(t, module.Migrate(context.Background(), mainDB))
		}
		assert.False(t, mainDB.Migrator().HasTable(&ChatLog{}))
	})
}

func TestModuleRegisterAPIRoutes(t *testing.T) {
	resetChatLogStateForTest(t)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	New().RegisterAPIRoutes(engine.Group("/api"))

	registered := make(map[string]bool, len(engine.Routes()))
	for _, route := range engine.Routes() {
		registered[route.Method+" "+route.Path] = true
	}
	assert.True(t, registered["GET /api/chat-log/"])
	assert.True(t, registered["GET /api/chat-log/config"])
	assert.True(t, registered["POST /api/chat-log/config"])
}
