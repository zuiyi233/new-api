package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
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
//	1699920000 = 2023-11-14 00:00:00   (Tuesday, day boundary)
//	1699999200 = 2023-11-14 22:00:00   (hour boundary)
//	1699977600 = 2023-11-14 16:00:00   (= 2023-11-15 00:00 at UTC+8)

// setupTokenUsageTestDB swaps LOG_DB for a fresh in-memory log database and
// DB for a fresh main database carrying the channels table, restoring both on
// cleanup, mirroring the LOG_DB swap pattern of log_test.go.
func setupTokenUsageTestDB(t *testing.T, channels []Channel) {
	t.Helper()
	originalLogDB := LOG_DB
	originalDB := DB
	LOG_DB = newLogTestDB(t)
	mainDB := newLogTestDB(t)
	if err := mainDB.AutoMigrate(&Channel{}); err != nil {
		t.Fatalf("failed to migrate channel table: %v", err)
	}
	for i := range channels {
		if err := mainDB.Create(&channels[i]).Error; err != nil {
			t.Fatalf("failed to create channel: %v", err)
		}
	}
	DB = mainDB
	t.Cleanup(func() {
		LOG_DB = originalLogDB
		DB = originalDB
	})
}

func insertTokenUsageLogs(t *testing.T, logs []Log) {
	t.Helper()
	for i := range logs {
		if err := LOG_DB.Create(&logs[i]).Error; err != nil {
			t.Fatalf("failed to create log: %v", err)
		}
	}
}

// seedTokenUsageHourLogs writes the shared hour-window fixture: three consume
// logs across two hours on two channels and two models, plus one type=5
// (LogTypeError) log that must be excluded from every aggregate.
func seedTokenUsageHourLogs(t *testing.T) {
	t.Helper()
	insertTokenUsageLogs(t, []Log{
		{CreatedAt: 1699999300, Type: LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 10, CompletionTokens: 5, Quota: 100},
		{CreatedAt: 1699999400, Type: LogTypeConsume, ChannelId: 2, ModelName: "claude-3", PromptTokens: 20, CompletionTokens: 15, Quota: 200},
		{CreatedAt: 1700002900, Type: LogTypeConsume, ChannelId: 1, ModelName: "claude-3", PromptTokens: 30, CompletionTokens: 25, Quota: 300},
		{CreatedAt: 1700003000, Type: LogTypeError, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 999, CompletionTokens: 999, Quota: 999},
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

func TestTokenUsageHourSeriesAndTotals(t *testing.T) {
	setupTokenUsageTestDB(t, []Channel{{Id: 1, Name: "openai"}, {Id: 2, Name: "anthropic"}})
	seedTokenUsageHourLogs(t)

	report, err := GetTokenUsageReport(tokenUsageHourQuery(TokenUsageGranularityHour))
	require.NoError(t, err)

	require.Len(t, report.Series, 2)
	assert.Equal(t, int64(1699999200), report.Series[0].Bucket)
	assert.Equal(t, int64(30), report.Series[0].PromptTokens)
	assert.Equal(t, int64(20), report.Series[0].CompletionTokens)
	assert.Equal(t, int64(50), report.Series[0].TotalTokens)
	assert.Equal(t, int64(2), report.Series[0].Requests)
	assert.Equal(t, int64(300), report.Series[0].Quota)
	assert.Equal(t, int64(1700002800), report.Series[1].Bucket)
	assert.Equal(t, int64(30), report.Series[1].PromptTokens)
	assert.Equal(t, int64(25), report.Series[1].CompletionTokens)
	assert.Equal(t, int64(55), report.Series[1].TotalTokens)
	assert.Equal(t, int64(1), report.Series[1].Requests)
	assert.Equal(t, int64(300), report.Series[1].Quota)

	// The type=5 log must not leak into any aggregate: exactly the three
	// consume logs are counted.
	assert.Equal(t, TokenUsageTotals{
		PromptTokens:     60,
		CompletionTokens: 45,
		TotalTokens:      105,
		Requests:         3,
		Quota:            600,
	}, report.Totals)

	// Totals are the sum of the series, never an extra query.
	assert.Equal(t, TokenUsageTotals{
		PromptTokens:     report.Series[0].PromptTokens + report.Series[1].PromptTokens,
		CompletionTokens: report.Series[0].CompletionTokens + report.Series[1].CompletionTokens,
		TotalTokens:      report.Series[0].TotalTokens + report.Series[1].TotalTokens,
		Requests:         report.Series[0].Requests + report.Series[1].Requests,
		Quota:            report.Series[0].Quota + report.Series[1].Quota,
	}, report.Totals)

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
	assert.Equal(t, "hour", report.Granularity)
}

func TestTokenUsageSelfOmitsChannels(t *testing.T) {
	setupTokenUsageTestDB(t, []Channel{{Id: 1, Name: "openai"}})
	seedTokenUsageHourLogs(t)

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

// The self endpoint filters on user_id (covered by idx_logs_token_usage); the
// admin endpoint may still filter on the denormalized username.
func TestTokenUsageFiltersByUser(t *testing.T) {
	setupTokenUsageTestDB(t, nil)
	insertTokenUsageLogs(t, []Log{
		{CreatedAt: 1699999200 + 60, Type: LogTypeConsume, UserId: 1, Username: "alice", ChannelId: 1, ModelName: "gpt-4", PromptTokens: 10, CompletionTokens: 5, Quota: 100},
		{CreatedAt: 1699999200 + 120, Type: LogTypeConsume, UserId: 2, Username: "bob", ChannelId: 1, ModelName: "gpt-4", PromptTokens: 20, CompletionTokens: 7, Quota: 200},
	})
	base := TokenUsageQuery{
		StartTimestamp: 1699999200,
		EndTimestamp:   1699999200 + 3599,
		Granularity:    TokenUsageGranularityHour,
	}

	byID := base
	byID.UserID = 1
	report, err := GetTokenUsageReport(byID)
	require.NoError(t, err)
	assert.Equal(t, TokenUsageTotals{
		PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, Requests: 1, Quota: 100,
	}, report.Totals)

	byName := base
	byName.Username = "bob"
	report, err = GetTokenUsageReport(byName)
	require.NoError(t, err)
	assert.Equal(t, TokenUsageTotals{
		PromptTokens: 20, CompletionTokens: 7, TotalTokens: 27, Requests: 1, Quota: 200,
	}, report.Totals)
}

// The aggregation only stays an index-only scan while idx_logs_token_usage
// keeps its column order; a wrong gorm priority would silently ship an index
// the planner cannot use for the range. SQLite mirrors the same AutoMigrate
// path used by every dialect.
func TestLogTokenUsageCoveringIndex(t *testing.T) {
	setupTokenUsageTestDB(t, nil)
	rows := make([]struct {
		Name string `gorm:"column:name"`
	}, 0)
	require.NoError(t, LOG_DB.Raw("PRAGMA index_info('idx_logs_token_usage')").Scan(&rows).Error)

	columns := make([]string, 0, len(rows))
	for _, row := range rows {
		columns = append(columns, row.Name)
	}
	assert.Equal(t, []string{
		"type", "created_at", "channel_id", "model_name",
		"user_id", "prompt_tokens", "completion_tokens", "quota",
	}, columns)

	// The user-scoped sibling must lead with user_id, because tokenUsageTable
	// pins it by name on MySQL for queries that filter by user. If the declared
	// order ever drifts from the index MySQL built, the self endpoint silently
	// falls back to a 9s plan with no error to notice.
	require.NoError(t, LOG_DB.Raw("PRAGMA index_info('idx_logs_user_usage')").Scan(&rows).Error)
	columns = columns[:0]
	for _, row := range rows {
		columns = append(columns, row.Name)
	}
	assert.Equal(t, []string{
		"type", "user_id", "created_at", "model_name",
		"prompt_tokens", "completion_tokens", "quota",
	}, columns)
}

// TestTokenUsageTablePinsUserCoveringIndex covers the MySQL-only FROM source
// switch: a user-scoped query must name the covering index, and every other
// case must stay a plain table so non-MySQL dialects never receive MySQL
// syntax they cannot parse.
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

// TestTokenUsageForcedIndexSurvivesTheBuilder runs the real query builder in
// dry-run mode: the hint has to reach the SQL verbatim. If gorm ever starts
// quoting the table name, MySQL would receive `logs FORCE INDEX(...)` as a
// single identifier and the self endpoint would fail outright.
func TestTokenUsageForcedIndexSurvivesTheBuilder(t *testing.T) {
	setupTokenUsageTestDB(t, nil)
	previousLogType := common.LogDatabaseType()
	t.Cleanup(func() { common.SetLogDatabaseType(previousLogType) })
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

func TestTokenUsageZeroFillBuckets(t *testing.T) {
	setupTokenUsageTestDB(t, nil)
	insertTokenUsageLogs(t, []Log{
		{CreatedAt: 1699999200 + 3600 + 60, Type: LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 5, CompletionTokens: 3, Quota: 50},
	})

	report, err := GetTokenUsageReport(TokenUsageQuery{
		StartTimestamp:  1699999200,
		EndTimestamp:    1699999200 + 3*3600 - 1,
		Granularity:     TokenUsageGranularityHour,
		IncludeChannels: true,
	})
	require.NoError(t, err)

	// Three hours with data only in the middle: leading and trailing buckets
	// are zero-filled, and they still sum into the totals.
	require.Len(t, report.Series, 3)
	assert.Equal(t, int64(1699999200), report.Series[0].Bucket)
	assert.Equal(t, TokenUsageTotals{}, report.Series[0].TokenUsageTotals)
	assert.Equal(t, int64(1700002800), report.Series[1].Bucket)
	assert.Equal(t, TokenUsageTotals{PromptTokens: 5, CompletionTokens: 3, TotalTokens: 8, Requests: 1, Quota: 50}, report.Series[1].TokenUsageTotals)
	assert.Equal(t, int64(1700006400), report.Series[2].Bucket)
	assert.Equal(t, TokenUsageTotals{}, report.Series[2].TokenUsageTotals)
	assert.Equal(t, TokenUsageTotals{PromptTokens: 5, CompletionTokens: 3, TotalTokens: 8, Requests: 1, Quota: 50}, report.Totals)
}

func TestTokenUsageTimezoneDayBucket(t *testing.T) {
	setupTokenUsageTestDB(t, nil)
	// 1699921800 = 2023-11-14 00:30 UTC = 2023-11-14 08:30 at UTC+8.
	// 1699977600 = 2023-11-14 16:00 UTC = 2023-11-15 00:00 at UTC+8, so it
	// falls into the local next-day midnight bucket.
	insertTokenUsageLogs(t, []Log{
		{CreatedAt: 1699921800, Type: LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 1, CompletionTokens: 1, Quota: 10},
		{CreatedAt: 1699977600, Type: LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 2, CompletionTokens: 2, Quota: 20},
	})

	report, err := GetTokenUsageReport(TokenUsageQuery{
		StartTimestamp:  1699920000,
		EndTimestamp:    1699920000 + 86399,
		Granularity:     TokenUsageGranularityDay,
		TzOffsetSec:     480 * 60,
		IncludeChannels: true,
	})
	require.NoError(t, err)

	require.Len(t, report.Series, 2)
	assert.Equal(t, int64(1699891200), report.Series[0].Bucket) // local 2023-11-14 00:00
	assert.Equal(t, int64(1), report.Series[0].Requests)
	assert.Equal(t, int64(1699977600), report.Series[1].Bucket) // local 2023-11-15 00:00
	assert.Equal(t, int64(1), report.Series[1].Requests)
	assert.Equal(t, int64(2), report.Totals.Requests)
}

func TestTokenUsageWeekAndMonthRollup(t *testing.T) {
	setupTokenUsageTestDB(t, nil)
	cases := []struct {
		name        string
		granularity string
		tz          int
		start       int64
		end         int64
		logs        []Log
		wantBuckets []int64
		wantTotals  []TokenUsageTotals
	}{
		{
			name:        "week merges monday to wednesday into one iso week",
			granularity: TokenUsageGranularityWeek,
			tz:          0,
			start:       1699833600, // Monday 2023-11-13 00:00 UTC
			end:         1699833600 + 3*86400 - 1,
			logs: []Log{
				{CreatedAt: 1699833600 + 100, Type: LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 10, CompletionTokens: 5, Quota: 100},
				{CreatedAt: 1699833600 + 86400 + 100, Type: LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 20, CompletionTokens: 15, Quota: 200},
			},
			wantBuckets: []int64{1699833600}, // Monday local midnight
			wantTotals:  []TokenUsageTotals{{PromptTokens: 30, CompletionTokens: 20, TotalTokens: 50, Requests: 2, Quota: 300}},
		},
		{
			name:        "month splits october 31 and november 1",
			granularity: TokenUsageGranularityMonth,
			tz:          0,
			start:       1698710400, // 2023-10-31 00:00 UTC
			end:         1698796800 + 86399,
			logs: []Log{
				{CreatedAt: 1698710400 + 100, Type: LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 10, CompletionTokens: 5, Quota: 100},
				{CreatedAt: 1698796800 + 100, Type: LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 20, CompletionTokens: 15, Quota: 200},
			},
			wantBuckets: []int64{1696118400, 1698796800}, // 2023-10-01, 2023-11-01
			wantTotals: []TokenUsageTotals{
				{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, Requests: 1, Quota: 100},
				{PromptTokens: 20, CompletionTokens: 15, TotalTokens: 35, Requests: 1, Quota: 200},
			},
		},
		{
			name:        "week with utc+8 puts sunday-utc evening into the local monday iso week",
			granularity: TokenUsageGranularityWeek,
			tz:          8 * 3600,
			start:       1699808400, // Sunday 2023-11-12 17:00 UTC = Monday 2023-11-13 01:00 UTC+8
			end:         1699808400 + 59,
			logs: []Log{
				{CreatedAt: 1699808400 + 10, Type: LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 7, CompletionTokens: 3, Quota: 70},
			},
			// 1699804800 = Monday 2023-11-13 00:00 UTC+8 (vs 1699228800 for the UTC week of Sunday Nov 12)
			wantBuckets: []int64{1699804800},
			wantTotals:  []TokenUsageTotals{{PromptTokens: 7, CompletionTokens: 3, TotalTokens: 10, Requests: 1, Quota: 70}},
		},
		{
			name:        "month with utc+8 puts october-31-utc evening into local november",
			granularity: TokenUsageGranularityMonth,
			tz:          8 * 3600,
			start:       1698771600, // 2023-10-31 17:00 UTC = 2023-11-01 01:00 UTC+8
			end:         1698771600 + 59,
			logs: []Log{
				{CreatedAt: 1698771600 + 10, Type: LogTypeConsume, ChannelId: 1, ModelName: "gpt-4", PromptTokens: 4, CompletionTokens: 2, Quota: 40},
			},
			// 1698768000 = 2023-11-01 00:00 UTC+8 (vs 1696118400 = 2023-10-01 for the UTC month)
			wantBuckets: []int64{1698768000},
			wantTotals:  []TokenUsageTotals{{PromptTokens: 4, CompletionTokens: 2, TotalTokens: 6, Requests: 1, Quota: 40}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			insertTokenUsageLogs(t, tc.logs)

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
		})
	}
}

func TestTokenUsageBreakdownIgnoresOwnFilter(t *testing.T) {
	setupTokenUsageTestDB(t, []Channel{{Id: 1, Name: "openai"}, {Id: 2, Name: "anthropic"}})
	seedTokenUsageHourLogs(t)

	t.Run("channel filter keeps all channels in breakdown", func(t *testing.T) {
		query := tokenUsageHourQuery(TokenUsageGranularityHour)
		query.Channel = 1
		report, err := GetTokenUsageReport(query)
		require.NoError(t, err)

		// The series applies the channel filter: only channel 1 logs.
		require.Len(t, report.Series, 2)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, Requests: 1, Quota: 100}, report.Series[0].TokenUsageTotals)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 30, CompletionTokens: 25, TotalTokens: 55, Requests: 1, Quota: 300}, report.Series[1].TokenUsageTotals)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 40, CompletionTokens: 30, TotalTokens: 70, Requests: 2, Quota: 400}, report.Totals)

		// The channel breakdown ignores the channel filter: both channels.
		require.Len(t, report.Channels, 2)
		assert.Equal(t, 1, report.Channels[0].ChannelId)
		assert.Equal(t, int64(70), report.Channels[0].TotalTokens)
		assert.Equal(t, 2, report.Channels[1].ChannelId)
		assert.Equal(t, int64(35), report.Channels[1].TotalTokens)
	})

	t.Run("model filter keeps all models in breakdown", func(t *testing.T) {
		query := tokenUsageHourQuery(TokenUsageGranularityHour)
		query.ModelName = "gpt-4"
		report, err := GetTokenUsageReport(query)
		require.NoError(t, err)

		// The series applies the model filter: only gpt-4 logs, and the
		// second hour of the window is zero-filled.
		require.Len(t, report.Series, 2)
		assert.Equal(t, int64(1699999200), report.Series[0].Bucket)
		assert.Equal(t, TokenUsageTotals{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, Requests: 1, Quota: 100}, report.Series[0].TokenUsageTotals)
		assert.Equal(t, int64(1700002800), report.Series[1].Bucket)
		assert.Equal(t, TokenUsageTotals{}, report.Series[1].TokenUsageTotals)

		// The model breakdown ignores the model filter: both models.
		require.Len(t, report.Models, 2)
		assert.Equal(t, "claude-3", report.Models[0].ModelName)
		assert.Equal(t, int64(90), report.Models[0].TotalTokens)
		assert.Equal(t, "gpt-4", report.Models[1].ModelName)
		assert.Equal(t, int64(15), report.Models[1].TotalTokens)
	})
}

func TestTokenUsageValidation(t *testing.T) {
	setupTokenUsageTestDB(t, nil)
	// Pin the global log-setting singleton so the max-range case does not
	// depend on whatever a previous test (or the operator's config) left there.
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

	t.Run("hour granularity at exactly 31 days is accepted", func(t *testing.T) {
		report, err := GetTokenUsageReport(TokenUsageQuery{
			StartTimestamp:  1699999200,
			EndTimestamp:    1699999200 + 31*86400,
			Granularity:     TokenUsageGranularityHour,
			IncludeChannels: true,
		})
		require.NoError(t, err)
		// 744 hours plus the bucket holding end_timestamp.
		assert.Len(t, report.Series, 745)
		assert.Equal(t, int64(0), report.Totals.Requests)
	})
}
