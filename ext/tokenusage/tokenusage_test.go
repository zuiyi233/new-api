package tokenusage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Anchor timestamps (all UTC):
//
//	1696118400 = 2023-10-01 00:00:00   (month boundary)
//	1698710400 = 2023-10-31 00:00:00
//	1698796800 = 2023-11-01 00:00:00
//	1699833600 = 2023-11-13 00:00:00   (Monday, ISO week start)
//	1699920000 = 2023-11-14 00:00:00   (day boundary)
//	1699999200 = 2023-11-14 22:00:00   (hour boundary)
//	1699977600 = 2023-11-14 16:00:00   (= 2023-11-15 00:00 at UTC+8)

type tokenUsageTestDBs struct {
	mainDB *gorm.DB
	logDB  *gorm.DB
}

func setupTokenUsageTestDB(t *testing.T, channels []model.Channel) tokenUsageTestDBs {
	t.Helper()
	dir := t.TempDir()
	mainDB, err := gorm.Open(sqlite.Open(filepath.Join(dir, "main.db")), &gorm.Config{})
	require.NoError(t, err)
	logDB, err := gorm.Open(sqlite.Open(filepath.Join(dir, "logs.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, mainDB.AutoMigrate(&model.Channel{}, &model.Ability{}))
	require.NoError(t, logDB.AutoMigrate(&model.Log{}))
	for i := range channels {
		require.NoError(t, mainDB.Create(&channels[i]).Error)
	}
	mainSQLDB, err := mainDB.DB()
	require.NoError(t, err)
	logSQLDB, err := logDB.DB()
	require.NoError(t, err)

	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousMemory := common.MemoryCacheEnabled
	model.DB, model.LOG_DB = mainDB, logDB
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.MemoryCacheEnabled = false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.MemoryCacheEnabled = previousMemory
		if previousMemory && previousDB != nil {
			model.InitChannelCache()
		}
		require.NoError(t, mainSQLDB.Close())
		require.NoError(t, logSQLDB.Close())
	})
	return tokenUsageTestDBs{mainDB: mainDB, logDB: logDB}
}

func insertTokenUsageLogs(t *testing.T, db *gorm.DB, logs []model.Log) {
	t.Helper()
	for i := range logs {
		require.NoError(t, db.Create(&logs[i]).Error)
	}
}

func seedTokenUsageHourLogs(t *testing.T, db *gorm.DB) {
	t.Helper()
	insertTokenUsageLogs(t, db, []model.Log{
		{CreatedAt: 1699999300, Type: model.LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 10, CompletionTokens: 5, Quota: 100},
		{CreatedAt: 1699999400, Type: model.LogTypeConsume, ChannelId: 2, ModelName: "claude-3", PromptTokens: 20, CompletionTokens: 15, Quota: 200},
		{CreatedAt: 1700002900, Type: model.LogTypeConsume, ChannelId: 1, ModelName: "claude-3", PromptTokens: 30, CompletionTokens: 25, Quota: 300},
		{CreatedAt: 1700003000, Type: model.LogTypeError, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 999, CompletionTokens: 999, Quota: 999},
	})
}

func tokenUsageHourQuery(granularity string) TokenUsageQuery {
	return TokenUsageQuery{
		StartTimestamp:  1699999200,
		EndTimestamp:    1699999200 + 7199,
		Granularity:     granularity,
		IncludeChannels: true,
	}
}

func assertTokenUsageTotalsMatchSeries(t *testing.T, report *TokenUsageReport) {
	t.Helper()
	var totals TokenUsageTotals
	for _, point := range report.Series {
		totals.PromptTokens += point.PromptTokens
		totals.CompletionTokens += point.CompletionTokens
		totals.TotalTokens += point.TotalTokens
		totals.Requests += point.Requests
		totals.Quota += point.Quota
	}
	assert.Equal(t, totals, report.Totals)
}

func TestTokenUsageHourSeriesTotalsAndBreakdowns(t *testing.T) {
	dbs := setupTokenUsageTestDB(t, []model.Channel{
		{Id: 1, Name: "openai", Key: "k1"},
		{Id: 2, Name: "anthropic", Key: "k2"},
	})
	seedTokenUsageHourLogs(t, dbs.logDB)

	report, err := GetTokenUsageReport(tokenUsageHourQuery(TokenUsageGranularityHour))
	require.NoError(t, err)
	require.NotNil(t, report)

	require.Len(t, report.Series, 2)
	assert.Equal(t, int64(1699999200), report.Series[0].Bucket)
	assert.Equal(t, TokenUsageTotals{PromptTokens: 30, CompletionTokens: 20, TotalTokens: 50, Requests: 2, Quota: 300}, report.Series[0].TokenUsageTotals)
	assert.Equal(t, int64(1700002800), report.Series[1].Bucket)
	assert.Equal(t, TokenUsageTotals{PromptTokens: 30, CompletionTokens: 25, TotalTokens: 55, Requests: 1, Quota: 300}, report.Series[1].TokenUsageTotals)

	// The type=5 log must not leak into any aggregate: exactly the three
	// consume logs are counted, and totals are the sum of the series.
	assert.Equal(t, TokenUsageTotals{PromptTokens: 60, CompletionTokens: 45, TotalTokens: 105, Requests: 3, Quota: 600}, report.Totals)
	assertTokenUsageTotalsMatchSeries(t, report)

	// Channels are ordered by total_tokens descending with resolved names.
	require.Len(t, report.Channels, 2)
	assert.Equal(t, 1, report.Channels[0].ChannelId)
	assert.Equal(t, "openai", report.Channels[0].ChannelName)
	assert.Equal(t, TokenUsageTotals{PromptTokens: 40, CompletionTokens: 30, TotalTokens: 70, Requests: 2, Quota: 400}, report.Channels[0].TokenUsageTotals)
	assert.Equal(t, 2, report.Channels[1].ChannelId)
	assert.Equal(t, "anthropic", report.Channels[1].ChannelName)
	assert.Equal(t, TokenUsageTotals{PromptTokens: 20, CompletionTokens: 15, TotalTokens: 35, Requests: 1, Quota: 200}, report.Channels[1].TokenUsageTotals)

	// Models are ordered by total_tokens descending.
	require.Len(t, report.Models, 2)
	assert.Equal(t, "claude-3", report.Models[0].ModelName)
	assert.Equal(t, TokenUsageTotals{PromptTokens: 50, CompletionTokens: 40, TotalTokens: 90, Requests: 2, Quota: 500}, report.Models[0].TokenUsageTotals)
	assert.Equal(t, "gpt-4", report.Models[1].ModelName)
	assert.Equal(t, TokenUsageTotals{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, Requests: 1, Quota: 100}, report.Models[1].TokenUsageTotals)

	assert.Equal(t, int64(1699999200), report.StartTimestamp)
	assert.Equal(t, int64(1699999200+7199), report.EndTimestamp)
	assert.Equal(t, TokenUsageGranularityHour, report.Granularity)
}

func TestTokenUsageZeroFillBuckets(t *testing.T) {
	dbs := setupTokenUsageTestDB(t, nil)
	insertTokenUsageLogs(t, dbs.logDB, []model.Log{
		{CreatedAt: 1699999200 + 3600 + 60, Type: model.LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 5, CompletionTokens: 3, Quota: 50},
	})

	report, err := GetTokenUsageReport(TokenUsageQuery{
		StartTimestamp:  1699999200,
		EndTimestamp:    1699999200 + 3*3600 - 1,
		Granularity:     TokenUsageGranularityHour,
		IncludeChannels: true,
	})
	require.NoError(t, err)

	require.Len(t, report.Series, 3)
	assert.Equal(t, int64(1699999200), report.Series[0].Bucket)
	assert.Equal(t, TokenUsageTotals{}, report.Series[0].TokenUsageTotals)
	assert.Equal(t, int64(1700002800), report.Series[1].Bucket)
	assert.Equal(t, TokenUsageTotals{PromptTokens: 5, CompletionTokens: 3, TotalTokens: 8, Requests: 1, Quota: 50}, report.Series[1].TokenUsageTotals)
	assert.Equal(t, int64(1700006400), report.Series[2].Bucket)
	assert.Equal(t, TokenUsageTotals{}, report.Series[2].TokenUsageTotals)
	assert.Equal(t, TokenUsageTotals{PromptTokens: 5, CompletionTokens: 3, TotalTokens: 8, Requests: 1, Quota: 50}, report.Totals)
	assertTokenUsageTotalsMatchSeries(t, report)
}

func TestTokenUsageDayWeekMonthBuckets(t *testing.T) {
	cases := []struct {
		name        string
		granularity string
		tz          int
		start       int64
		end         int64
		logs        []model.Log
		wantBuckets []int64
		wantTotals  []TokenUsageTotals
	}{
		{
			name:        "day buckets align to client timezone",
			granularity: TokenUsageGranularityDay,
			tz:          480 * 60,
			start:       1699920000,
			end:         1699920000 + 86399,
			logs: []model.Log{
				{CreatedAt: 1699921800, Type: model.LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 1, CompletionTokens: 1, Quota: 10},
				{CreatedAt: 1699977600, Type: model.LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 2, CompletionTokens: 2, Quota: 20},
			},
			wantBuckets: []int64{1699891200, 1699977600},
			wantTotals: []TokenUsageTotals{
				{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2, Requests: 1, Quota: 10},
				{PromptTokens: 2, CompletionTokens: 2, TotalTokens: 4, Requests: 1, Quota: 20},
			},
		},
		{
			name:        "week merges monday to wednesday into one iso week",
			granularity: TokenUsageGranularityWeek,
			start:       1699833600,
			end:         1699833600 + 3*86400 - 1,
			logs: []model.Log{
				{CreatedAt: 1699833600 + 100, Type: model.LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 10, CompletionTokens: 5, Quota: 100},
				{CreatedAt: 1699833600 + 86400 + 100, Type: model.LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 20, CompletionTokens: 15, Quota: 200},
			},
			wantBuckets: []int64{1699833600},
			wantTotals:  []TokenUsageTotals{{PromptTokens: 30, CompletionTokens: 20, TotalTokens: 50, Requests: 2, Quota: 300}},
		},
		{
			name:        "week with utc+8 puts sunday-utc evening into local monday iso week",
			granularity: TokenUsageGranularityWeek,
			tz:          8 * 3600,
			start:       1699808400,
			end:         1699808400 + 59,
			logs: []model.Log{
				{CreatedAt: 1699808400 + 10, Type: model.LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 7, CompletionTokens: 3, Quota: 70},
			},
			wantBuckets: []int64{1699804800},
			wantTotals:  []TokenUsageTotals{{PromptTokens: 7, CompletionTokens: 3, TotalTokens: 10, Requests: 1, Quota: 70}},
		},
		{
			name:        "month splits october 31 and november 1",
			granularity: TokenUsageGranularityMonth,
			start:       1698710400,
			end:         1698796800 + 86399,
			logs: []model.Log{
				{CreatedAt: 1698710400 + 100, Type: model.LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 10, CompletionTokens: 5, Quota: 100},
				{CreatedAt: 1698796800 + 100, Type: model.LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 20, CompletionTokens: 15, Quota: 200},
			},
			wantBuckets: []int64{1696118400, 1698796800},
			wantTotals: []TokenUsageTotals{
				{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, Requests: 1, Quota: 100},
				{PromptTokens: 20, CompletionTokens: 15, TotalTokens: 35, Requests: 1, Quota: 200},
			},
		},
		{
			name:        "month with utc+8 puts october-31-utc evening into local november",
			granularity: TokenUsageGranularityMonth,
			tz:          8 * 3600,
			start:       1698771600,
			end:         1698771600 + 59,
			logs: []model.Log{
				{CreatedAt: 1698771600 + 10, Type: model.LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 4, CompletionTokens: 2, Quota: 40},
			},
			wantBuckets: []int64{1698768000},
			wantTotals:  []TokenUsageTotals{{PromptTokens: 4, CompletionTokens: 2, TotalTokens: 6, Requests: 1, Quota: 40}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dbs := setupTokenUsageTestDB(t, nil)
			insertTokenUsageLogs(t, dbs.logDB, tc.logs)

			report, err := GetTokenUsageReport(TokenUsageQuery{
				StartTimestamp:  tc.start,
				EndTimestamp:    tc.end,
				Granularity:     tc.granularity,
				TzOffsetSec:     tc.tz,
				IncludeChannels: true,
			})
			require.NoError(t, err)

			require.Len(t, report.Series, len(tc.wantBuckets))
			for i := range tc.wantBuckets {
				assert.Equal(t, tc.wantBuckets[i], report.Series[i].Bucket)
				assert.Equal(t, tc.wantTotals[i], report.Series[i].TokenUsageTotals)
			}
			assert.Equal(t, tc.granularity, report.Granularity)
			assertTokenUsageTotalsMatchSeries(t, report)
		})
	}
}

func seedTokenUsageFilterLogs(t *testing.T, db *gorm.DB) {
	t.Helper()
	insertTokenUsageLogs(t, db, []model.Log{
		{CreatedAt: 1699999200 + 60, Type: model.LogTypeConsume, UserId: 1, Username: "alice", ChannelId: 1, ModelName: "gpt-4", PromptTokens: 10, CompletionTokens: 5, Quota: 100},
		{CreatedAt: 1699999200 + 120, Type: model.LogTypeConsume, UserId: 2, Username: "bob", ChannelId: 1, ModelName: "gpt-4", PromptTokens: 20, CompletionTokens: 7, Quota: 200},
		{CreatedAt: 1700002800 + 60, Type: model.LogTypeConsume, UserId: 1, Username: "alice", ChannelId: 2, ModelName: "claude-3", PromptTokens: 30, CompletionTokens: 25, Quota: 300},
	})
}

func TestTokenUsageFiltersAndBreakdowns(t *testing.T) {
	dbs := setupTokenUsageTestDB(t, []model.Channel{
		{Id: 1, Name: "openai", Key: "k1"},
		{Id: 2, Name: "anthropic", Key: "k2"},
	})
	seedTokenUsageFilterLogs(t, dbs.logDB)

	t.Run("user_id scopes series channels and models", func(t *testing.T) {
		query := tokenUsageHourQuery(TokenUsageGranularityHour)
		query.UserID = 1
		report, err := GetTokenUsageReport(query)
		require.NoError(t, err)

		require.Len(t, report.Series, 2)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, Requests: 1, Quota: 100}, report.Series[0].TokenUsageTotals)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 30, CompletionTokens: 25, TotalTokens: 55, Requests: 1, Quota: 300}, report.Series[1].TokenUsageTotals)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 40, CompletionTokens: 30, TotalTokens: 70, Requests: 2, Quota: 400}, report.Totals)

		require.Len(t, report.Channels, 2)
		assert.Equal(t, 2, report.Channels[0].ChannelId)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 30, CompletionTokens: 25, TotalTokens: 55, Requests: 1, Quota: 300}, report.Channels[0].TokenUsageTotals)
		assert.Equal(t, 1, report.Channels[1].ChannelId)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, Requests: 1, Quota: 100}, report.Channels[1].TokenUsageTotals)

		require.Len(t, report.Models, 2)
		assert.Equal(t, "claude-3", report.Models[0].ModelName)
		assert.Equal(t, "gpt-4", report.Models[1].ModelName)
	})

	t.Run("username filters exactly", func(t *testing.T) {
		query := tokenUsageHourQuery(TokenUsageGranularityHour)
		query.Username = "bob"
		report, err := GetTokenUsageReport(query)
		require.NoError(t, err)

		require.Len(t, report.Series, 2)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 20, CompletionTokens: 7, TotalTokens: 27, Requests: 1, Quota: 200}, report.Series[0].TokenUsageTotals)
		assert.Equal(t, TokenUsageTotals{}, report.Series[1].TokenUsageTotals)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 20, CompletionTokens: 7, TotalTokens: 27, Requests: 1, Quota: 200}, report.Totals)
		require.Len(t, report.Channels, 1)
		assert.Equal(t, 1, report.Channels[0].ChannelId)
		require.Len(t, report.Models, 1)
		assert.Equal(t, "gpt-4", report.Models[0].ModelName)
	})

	t.Run("channel filter keeps all channels in breakdown", func(t *testing.T) {
		query := tokenUsageHourQuery(TokenUsageGranularityHour)
		query.Channel = 1
		report, err := GetTokenUsageReport(query)
		require.NoError(t, err)

		require.Len(t, report.Series, 2)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 30, CompletionTokens: 12, TotalTokens: 42, Requests: 2, Quota: 300}, report.Series[0].TokenUsageTotals)
		assert.Equal(t, TokenUsageTotals{}, report.Series[1].TokenUsageTotals)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 30, CompletionTokens: 12, TotalTokens: 42, Requests: 2, Quota: 300}, report.Totals)

		require.Len(t, report.Channels, 2)
		assert.Equal(t, 2, report.Channels[0].ChannelId)
		assert.Equal(t, int64(55), report.Channels[0].TotalTokens)
		assert.Equal(t, 1, report.Channels[1].ChannelId)
		assert.Equal(t, int64(42), report.Channels[1].TotalTokens)

		require.Len(t, report.Models, 1)
		assert.Equal(t, "gpt-4", report.Models[0].ModelName)
	})

	t.Run("model filter keeps all models in breakdown", func(t *testing.T) {
		query := tokenUsageHourQuery(TokenUsageGranularityHour)
		query.ModelName = "gpt-4"
		report, err := GetTokenUsageReport(query)
		require.NoError(t, err)

		require.Len(t, report.Series, 2)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 30, CompletionTokens: 12, TotalTokens: 42, Requests: 2, Quota: 300}, report.Series[0].TokenUsageTotals)
		assert.Equal(t, TokenUsageTotals{}, report.Series[1].TokenUsageTotals)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 30, CompletionTokens: 12, TotalTokens: 42, Requests: 2, Quota: 300}, report.Totals)

		require.Len(t, report.Channels, 1)
		assert.Equal(t, 1, report.Channels[0].ChannelId)
		assert.Equal(t, int64(42), report.Channels[0].TotalTokens)

		require.Len(t, report.Models, 2)
		assert.Equal(t, "claude-3", report.Models[0].ModelName)
		assert.Equal(t, int64(55), report.Models[0].TotalTokens)
		assert.Equal(t, "gpt-4", report.Models[1].ModelName)
		assert.Equal(t, int64(42), report.Models[1].TotalTokens)
	})
}

func TestTokenUsageLikeFilterSemantics(t *testing.T) {
	dbs := setupTokenUsageTestDB(t, nil)
	insertTokenUsageLogs(t, dbs.logDB, []model.Log{
		{CreatedAt: 1699999200 + 60, Type: model.LogTypeConsume, UserId: 1, Username: "a_b", ChannelId: 1, ModelName: "gpt-4", PromptTokens: 1, CompletionTokens: 1, Quota: 10},
		{CreatedAt: 1699999200 + 120, Type: model.LogTypeConsume, UserId: 2, Username: "a_b2", ChannelId: 1, ModelName: "gpt-4o", PromptTokens: 2, CompletionTokens: 2, Quota: 20},
		{CreatedAt: 1699999200 + 180, Type: model.LogTypeConsume, UserId: 3, Username: "axb", ChannelId: 1, ModelName: "claude-3", PromptTokens: 4, CompletionTokens: 4, Quota: 40},
	})
	base := TokenUsageQuery{StartTimestamp: 1699999200, EndTimestamp: 1699999200 + 3599, Granularity: TokenUsageGranularityHour}

	t.Run("exact match without wildcard", func(t *testing.T) {
		query := base
		query.ModelName = "gpt-4"
		report, err := GetTokenUsageReport(query)
		require.NoError(t, err)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2, Requests: 1, Quota: 10}, report.Totals)
	})

	t.Run("wildcard matches prefix", func(t *testing.T) {
		query := base
		query.ModelName = "gpt-%"
		report, err := GetTokenUsageReport(query)
		require.NoError(t, err)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 3, CompletionTokens: 3, TotalTokens: 6, Requests: 2, Quota: 30}, report.Totals)
	})

	t.Run("underscore is escaped in like", func(t *testing.T) {
		query := base
		query.Username = "a_b%"
		report, err := GetTokenUsageReport(query)
		require.NoError(t, err)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 3, CompletionTokens: 3, TotalTokens: 6, Requests: 2, Quota: 30}, report.Totals)
	})

	t.Run("invalid wildcard patterns are rejected", func(t *testing.T) {
		for _, tc := range []struct {
			pattern string
			wantErr string
		}{
			{"%%", "The search pattern cannot contain consecutive % wildcards"},
			{"a%b%c%", "The search pattern can contain at most 2 % wildcards"},
			{"a%", "Fuzzy search keywords must be at least 2 characters long"},
		} {
			query := base
			query.ModelName = tc.pattern
			report, err := GetTokenUsageReport(query)
			require.Error(t, err)
			assert.Nil(t, report)
			assert.Contains(t, err.Error(), tc.wantErr)
		}
	})
}

func TestTokenUsageSelfOmitsChannels(t *testing.T) {
	dbs := setupTokenUsageTestDB(t, []model.Channel{{Id: 1, Name: "openai", Key: "k1"}})
	seedTokenUsageHourLogs(t, dbs.logDB)

	query := tokenUsageHourQuery(TokenUsageGranularityHour)
	query.IncludeChannels = false
	report, err := GetTokenUsageReport(query)
	require.NoError(t, err)

	// The self endpoint must always report an empty (non-null) channel list.
	require.NotNil(t, report.Channels)
	assert.Empty(t, report.Channels)
	require.NotNil(t, report.Models)
	assert.Len(t, report.Models, 2)
}

func TestTokenUsageChannelNameResolution(t *testing.T) {
	dbs := setupTokenUsageTestDB(t, []model.Channel{{Id: 1, Name: "openai", Key: "k1"}})
	insertTokenUsageLogs(t, dbs.logDB, []model.Log{
		{CreatedAt: 1699999200 + 60, Type: model.LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 10, CompletionTokens: 5, Quota: 100},
		{CreatedAt: 1699999200 + 120, Type: model.LogTypeConsume, ChannelId: 9, ModelName: "gpt-4", PromptTokens: 20, CompletionTokens: 15, Quota: 200},
	})
	query := TokenUsageQuery{
		StartTimestamp:  1699999200,
		EndTimestamp:    1699999200 + 3599,
		Granularity:     TokenUsageGranularityHour,
		IncludeChannels: true,
	}

	report, err := GetTokenUsageReport(query)
	require.NoError(t, err)
	require.Len(t, report.Channels, 2)
	assert.Equal(t, 9, report.Channels[0].ChannelId)
	assert.Equal(t, "channel-9", report.Channels[0].ChannelName)
	assert.Equal(t, 1, report.Channels[1].ChannelId)
	assert.Equal(t, "openai", report.Channels[1].ChannelName)

	previousMemory := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	model.InitChannelCache()
	t.Cleanup(func() {
		common.MemoryCacheEnabled = previousMemory
		model.InitChannelCache()
	})

	report, err = GetTokenUsageReport(query)
	require.NoError(t, err)
	require.Len(t, report.Channels, 2)
	assert.Equal(t, "channel-9", report.Channels[0].ChannelName)
	assert.Equal(t, "openai", report.Channels[1].ChannelName)
}

func TestTokenUsageQueryValidation(t *testing.T) {
	setupTokenUsageTestDB(t, nil)
	previousMaxRangeDays := operation_setting.GetLogSetting().MaxRangeDays
	operation_setting.GetLogSetting().MaxRangeDays = 365
	t.Cleanup(func() {
		operation_setting.GetLogSetting().MaxRangeDays = previousMaxRangeDays
	})

	cases := []struct {
		name    string
		query   TokenUsageQuery
		wantErr string
	}{
		{
			name:    "unsupported granularity",
			query:   TokenUsageQuery{StartTimestamp: 1699999200, EndTimestamp: 1699999200 + 3600, Granularity: "year"},
			wantErr: "granularity must be one of hour, day, week, month",
		},
		{
			name:    "missing start",
			query:   TokenUsageQuery{StartTimestamp: 0, EndTimestamp: 1699999200, Granularity: TokenUsageGranularityHour},
			wantErr: "start_timestamp must be positive",
		},
		{
			name:    "end not after start",
			query:   TokenUsageQuery{StartTimestamp: 1699999200, EndTimestamp: 1699999200, Granularity: TokenUsageGranularityHour},
			wantErr: "end_timestamp must be later",
		},
		{
			name:    "range exceeds max range seconds",
			query:   TokenUsageQuery{StartTimestamp: 1699999200, EndTimestamp: 1699999200 + 366*86400, Granularity: TokenUsageGranularityDay},
			wantErr: "The time range cannot exceed 365 days",
		},
		{
			name:    "hour granularity exceeds 31 days",
			query:   TokenUsageQuery{StartTimestamp: 1699999200, EndTimestamp: 1699999200 + 32*86400, Granularity: TokenUsageGranularityHour},
			wantErr: "The time range for hour granularity cannot exceed 31 days",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report, err := GetTokenUsageReport(tc.query)
			require.Error(t, err)
			assert.Nil(t, report)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}

	t.Run("bucket count exceeds maximum", func(t *testing.T) {
		operation_setting.GetLogSetting().MaxRangeDays = 10001
		t.Cleanup(func() { operation_setting.GetLogSetting().MaxRangeDays = 365 })

		report, err := GetTokenUsageReport(TokenUsageQuery{
			StartTimestamp: 1696118400,
			EndTimestamp:   1696118400 + 10000*86400,
			Granularity:    TokenUsageGranularityDay,
		})
		require.Error(t, err)
		assert.Nil(t, report)
		assert.Contains(t, err.Error(), "The time range spans 10001 buckets, which exceeds the maximum of 10000")
	})

	t.Run("hour granularity at exactly 31 days is accepted", func(t *testing.T) {
		report, err := GetTokenUsageReport(TokenUsageQuery{
			StartTimestamp:  1699999200,
			EndTimestamp:    1699999200 + 31*86400,
			Granularity:     TokenUsageGranularityHour,
			IncludeChannels: true,
		})
		require.NoError(t, err)
		assert.Len(t, report.Series, 745)
		assert.Equal(t, int64(0), report.Totals.Requests)
	})
}

func TestTokenUsageTablePinsUserCoveringIndex(t *testing.T) {
	previousLogType := common.LogDatabaseType()
	t.Cleanup(func() { common.SetLogDatabaseType(previousLogType) })

	cases := []struct {
		name        string
		database    common.DatabaseType
		query       TokenUsageQuery
		wantTableOf string
	}{
		{name: "mysql user scoped", database: common.DatabaseTypeMySQL, query: TokenUsageQuery{UserID: 7}, wantTableOf: "logs FORCE INDEX(idx_logs_user_usage)"},
		{name: "mysql user scoped with model filter", database: common.DatabaseTypeMySQL, query: TokenUsageQuery{UserID: 7, ModelName: "gpt-4"}, wantTableOf: "logs FORCE INDEX(idx_logs_user_usage)"},
		{name: "mysql unscoped", database: common.DatabaseTypeMySQL, query: TokenUsageQuery{}, wantTableOf: "logs"},
		{name: "mysql user scoped with username filter", database: common.DatabaseTypeMySQL, query: TokenUsageQuery{UserID: 7, Username: "someone"}, wantTableOf: "logs"},
		{name: "mysql user scoped with channel filter", database: common.DatabaseTypeMySQL, query: TokenUsageQuery{UserID: 7, Channel: 3}, wantTableOf: "logs"},
		{name: "sqlite user scoped", database: common.DatabaseTypeSQLite, query: TokenUsageQuery{UserID: 7}, wantTableOf: "logs"},
		{name: "postgres user scoped", database: common.DatabaseTypePostgreSQL, query: TokenUsageQuery{UserID: 7}, wantTableOf: "logs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			common.SetLogDatabaseType(tc.database)
			assert.Equal(t, tc.wantTableOf, tokenUsageTable(tc.query))
		})
	}
}

func TestTokenUsageForcedIndexSurvivesQueryBuilder(t *testing.T) {
	setupTokenUsageTestDB(t, nil)
	common.SetLogDatabaseType(common.DatabaseTypeMySQL)

	tx, err := tokenUsageBaseQuery(TokenUsageQuery{
		StartTimestamp: 1,
		EndTimestamp:   2,
		UserID:         7,
	}, true, true)
	require.NoError(t, err)
	statement := tx.Session(&gorm.Session{DryRun: true}).Find(&[]tokenUsageAggRow{}).Statement
	assert.Contains(t, statement.SQL.String(), "FROM logs FORCE INDEX(idx_logs_user_usage)")
}

func sqliteIndexColumns(t *testing.T, db *gorm.DB, indexName string) []string {
	t.Helper()
	rows := make([]struct {
		Name string `gorm:"column:name"`
	}, 0)
	require.NoError(t, db.Raw("PRAGMA index_info('"+indexName+"')").Scan(&rows).Error)
	columns := make([]string, 0, len(rows))
	for _, row := range rows {
		columns = append(columns, row.Name)
	}
	return columns
}

func assertTokenUsageIndexes(t *testing.T, db *gorm.DB) {
	t.Helper()
	migrator := db.Migrator()
	require.True(t, migrator.HasIndex(&tokenUsageLogIndex{}, tokenUsageTokenIndexName))
	require.True(t, migrator.HasIndex(&tokenUsageLogIndex{}, tokenUsageUserIndexName))
	assert.Equal(t, []string{
		"type", "created_at", "channel_id", "model_name",
		"user_id", "prompt_tokens", "completion_tokens", "quota",
	}, sqliteIndexColumns(t, db, tokenUsageTokenIndexName))
	assert.Equal(t, []string{
		"type", "user_id", "created_at", "model_name",
		"prompt_tokens", "completion_tokens", "quota",
	}, sqliteIndexColumns(t, db, tokenUsageUserIndexName))
}

func TestTokenUsageMigrateCreatesCoveringIndexesIdempotently(t *testing.T) {
	m := New()
	assert.Equal(t, "tokenusage", m.Name())
	assert.Nil(t, m.Models())

	t.Run("separate log database", func(t *testing.T) {
		dbs := setupTokenUsageTestDB(t, nil)
		require.NoError(t, dbs.mainDB.Transaction(func(tx *gorm.DB) error {
			return m.Migrate(context.Background(), tx)
		}))
		assertTokenUsageIndexes(t, dbs.logDB)

		require.NoError(t, dbs.mainDB.Transaction(func(tx *gorm.DB) error {
			return m.Migrate(context.Background(), tx)
		}))
		assertTokenUsageIndexes(t, dbs.logDB)
	})

	t.Run("shared log and main database uses transaction", func(t *testing.T) {
		dbs := setupTokenUsageTestDB(t, nil)
		model.LOG_DB = dbs.mainDB
		require.NoError(t, dbs.mainDB.AutoMigrate(&model.Log{}))

		require.NoError(t, dbs.mainDB.Transaction(func(tx *gorm.DB) error {
			return m.Migrate(context.Background(), tx)
		}))
		assertTokenUsageIndexes(t, dbs.mainDB)
	})

	t.Run("nil log database falls back to transaction", func(t *testing.T) {
		dbs := setupTokenUsageTestDB(t, nil)
		model.LOG_DB = nil
		require.NoError(t, dbs.mainDB.AutoMigrate(&model.Log{}))

		require.NoError(t, dbs.mainDB.Transaction(func(tx *gorm.DB) error {
			return m.Migrate(context.Background(), tx)
		}))
		assertTokenUsageIndexes(t, dbs.mainDB)
	})

	t.Run("clickhouse log database skips indexes", func(t *testing.T) {
		dbs := setupTokenUsageTestDB(t, nil)
		common.SetLogDatabaseType(common.DatabaseTypeClickHouse)

		require.NoError(t, dbs.mainDB.Transaction(func(tx *gorm.DB) error {
			return m.Migrate(context.Background(), tx)
		}))
		assert.False(t, dbs.logDB.Migrator().HasIndex(&tokenUsageLogIndex{}, tokenUsageTokenIndexName))
		assert.False(t, dbs.logDB.Migrator().HasIndex(&tokenUsageLogIndex{}, tokenUsageUserIndexName))
	})
}

func newTokenUsageTestContext(rawQuery string, userID int) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/api/log/self/token-usage?"+rawQuery, nil)
	if userID > 0 {
		c.Set("id", userID)
	}
	return c
}

func callTokenUsageHandler(t *testing.T, handler gin.HandlerFunc, rawQuery string, userID int) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/log/token-usage?"+rawQuery, nil)
	if userID > 0 {
		c.Set("id", userID)
	}
	handler(c)
	return recorder
}

type tokenUsageAPIResponse struct {
	Success bool             `json:"success"`
	Message string           `json:"message"`
	Data    TokenUsageReport `json:"data"`
}

func decodeTokenUsageResponse(t *testing.T, recorder *httptest.ResponseRecorder) tokenUsageAPIResponse {
	t.Helper()
	var response tokenUsageAPIResponse
	require.NoError(t, common.UnmarshalJsonStr(recorder.Body.String(), &response))
	return response
}

func TestParseTokenUsageQuery(t *testing.T) {
	t.Run("self fails closed without session user", func(t *testing.T) {
		_, err := parseTokenUsageQuery(newTokenUsageTestContext("start_timestamp=1&end_timestamp=2&granularity=hour", 0), false)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to resolve the signed-in user")
	})

	t.Run("self ignores scope params", func(t *testing.T) {
		query, err := parseTokenUsageQuery(
			newTokenUsageTestContext("start_timestamp=1&end_timestamp=2&granularity=hour&user_id=99&username=someone&channel=3&model_name=gpt-4&tz_offset=9999", 7),
			false,
		)
		require.NoError(t, err)
		assert.Equal(t, 7, query.UserID)
		assert.Empty(t, query.Username)
		assert.Zero(t, query.Channel)
		assert.Equal(t, "gpt-4", query.ModelName)
		assert.False(t, query.IncludeChannels)
		assert.Equal(t, 840*60, query.TzOffsetSec)
	})

	t.Run("admin keeps filters", func(t *testing.T) {
		query, err := parseTokenUsageQuery(
			newTokenUsageTestContext("start_timestamp=1&end_timestamp=2&granularity=hour&user_id=99&username=someone&channel=3&model_name=gpt-4&tz_offset=-9999", 7),
			true,
		)
		require.NoError(t, err)
		assert.Equal(t, 99, query.UserID)
		assert.Equal(t, "someone", query.Username)
		assert.Equal(t, 3, query.Channel)
		assert.Equal(t, "gpt-4", query.ModelName)
		assert.True(t, query.IncludeChannels)
		assert.Equal(t, -840*60, query.TzOffsetSec)
	})
}

func TestTokenUsageHandlers(t *testing.T) {
	dbs := setupTokenUsageTestDB(t, []model.Channel{
		{Id: 1, Name: "openai", Key: "k1"},
		{Id: 2, Name: "anthropic", Key: "k2"},
	})
	insertTokenUsageLogs(t, dbs.logDB, []model.Log{
		{CreatedAt: 1699999300, Type: model.LogTypeConsume, UserId: 1, Username: "alice", ChannelId: 1, ModelName: "gpt-4", PromptTokens: 10, CompletionTokens: 5, Quota: 100},
		{CreatedAt: 1699999400, Type: model.LogTypeConsume, UserId: 2, Username: "bob", ChannelId: 2, ModelName: "claude-3", PromptTokens: 20, CompletionTokens: 15, Quota: 200},
	})
	window := "start_timestamp=1699999200&end_timestamp=1700002799&granularity=hour"

	t.Run("admin returns report with channels", func(t *testing.T) {
		recorder := callTokenUsageHandler(t, GetLogsTokenUsage, window, 0)
		assert.Equal(t, http.StatusOK, recorder.Code)
		response := decodeTokenUsageResponse(t, recorder)
		assert.True(t, response.Success)
		assert.Empty(t, response.Message)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 30, CompletionTokens: 20, TotalTokens: 50, Requests: 2, Quota: 300}, response.Data.Totals)
		require.Len(t, response.Data.Channels, 2)
		assert.Equal(t, 2, response.Data.Channels[0].ChannelId)
		assert.Equal(t, "anthropic", response.Data.Channels[0].ChannelName)
	})

	t.Run("self scopes to session user and omits channels", func(t *testing.T) {
		recorder := callTokenUsageHandler(t, GetLogsSelfTokenUsage, window+"&user_id=2&channel=2", 1)
		assert.Equal(t, http.StatusOK, recorder.Code)
		response := decodeTokenUsageResponse(t, recorder)
		assert.True(t, response.Success)
		assert.Empty(t, response.Message)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, Requests: 1, Quota: 100}, response.Data.Totals)
		assert.NotNil(t, response.Data.Channels)
		assert.Empty(t, response.Data.Channels)
	})

	t.Run("self without session user fails closed", func(t *testing.T) {
		recorder := callTokenUsageHandler(t, GetLogsSelfTokenUsage, window, 0)
		assert.Equal(t, http.StatusOK, recorder.Code)
		response := decodeTokenUsageResponse(t, recorder)
		assert.False(t, response.Success)
		assert.Contains(t, response.Message, "failed to resolve the signed-in user")
	})

	t.Run("invalid query returns api error", func(t *testing.T) {
		recorder := callTokenUsageHandler(t, GetLogsTokenUsage, "start_timestamp=1699999200&end_timestamp=1700002799&granularity=year", 0)
		assert.Equal(t, http.StatusOK, recorder.Code)
		response := decodeTokenUsageResponse(t, recorder)
		assert.False(t, response.Success)
		assert.Contains(t, response.Message, "granularity must be one of hour, day, week, month")
	})
}

func TestRegisterAPIRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	New().RegisterAPIRoutes(engine.Group("/api"))

	routes := make(map[string]bool)
	for _, route := range engine.Routes() {
		routes[route.Method+" "+route.Path] = true
	}
	assert.Equal(t, map[string]bool{
		"GET /api/log/token-usage":      true,
		"GET /api/log/self/token-usage": true,
	}, routes)
}
