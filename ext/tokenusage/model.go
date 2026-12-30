package tokenusage

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
)

const (
	TokenUsageGranularityHour  = "hour"
	TokenUsageGranularityDay   = "day"
	TokenUsageGranularityWeek  = "week"
	TokenUsageGranularityMonth = "month"

	tokenUsageHourBucketSeconds = 3600
	tokenUsageDayBucketSeconds  = 86400
	tokenUsageMaxBuckets        = 10000
	tokenUsageMaxHourRangeDays  = 31

	// tokenUsageBucketExprFmt aligns created_at into local-time buckets with
	// only addition and modulo, so one expression serves SQLite, MySQL,
	// PostgreSQL and ClickHouse: no DATE_FORMAT / date_trunc / toStartOfHour /
	// division. Parameters, in order: tzOffsetSec, tzOffsetSec, bucketSizeSec,
	// tzOffsetSec (the tz offset appears three times, so the format reuses
	// %[1]d). The values are server-computed int64s and gorm v1.25.12's
	// Group() accepts no bind args, so the rendered expression with inlined
	// integers is written out in full in both SELECT and GROUP BY.
	tokenUsageBucketExprFmt = "(created_at + %[1]d) - ((created_at + %[1]d) %% %[2]d) - %[1]d"

	tokenUsageAggColumns = "COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens, " +
		"COALESCE(SUM(completion_tokens), 0) AS completion_tokens, " +
		"COUNT(*) AS requests, " +
		"COALESCE(SUM(quota), 0) AS quota"
)

// TokenUsageQuery is one token usage aggregation request. TzOffsetSec is the
// client UTC offset in seconds (east positive) used to align time buckets.
// IncludeChannels controls whether the channel breakdown is computed at all:
// channel ids and names are administrator-level information, so the self
// endpoint leaves it off and always reports an empty channel list.
type TokenUsageQuery struct {
	StartTimestamp  int64
	EndTimestamp    int64
	Granularity     string
	TzOffsetSec     int
	ModelName       string
	Channel         int
	UserID          int
	Username        string
	IncludeChannels bool
}

type TokenUsageTotals struct {
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
	Requests         int64 `json:"requests"`
	Quota            int64 `json:"quota"`
}

type TokenUsageSeriesPoint struct {
	Bucket int64 `json:"bucket"`
	TokenUsageTotals
}

type TokenUsageChannel struct {
	ChannelId   int    `json:"channel_id"`
	ChannelName string `json:"channel_name"`
	TokenUsageTotals
}

type TokenUsageModel struct {
	ModelName string `json:"model_name"`
	TokenUsageTotals
}

type TokenUsageReport struct {
	StartTimestamp int64                   `json:"start_timestamp"`
	EndTimestamp   int64                   `json:"end_timestamp"`
	Granularity    string                  `json:"granularity"`
	Totals         TokenUsageTotals        `json:"totals"`
	Series         []TokenUsageSeriesPoint `json:"series"`
	Channels       []TokenUsageChannel     `json:"channels"`
	Models         []TokenUsageModel       `json:"models"`
}

// tokenUsageAggRow receives the shared aggregate columns of the series,
// channel and model queries. Aggregates are int64 because SUM over the
// ClickHouse Int32 quota column overflows int32.
type tokenUsageAggRow struct {
	PromptTokens     int64  `gorm:"column:prompt_tokens"`
	CompletionTokens int64  `gorm:"column:completion_tokens"`
	Requests         int64  `gorm:"column:requests"`
	Quota            int64  `gorm:"column:quota"`
	Bucket           int64  `gorm:"column:bucket"`
	ChannelId        int    `gorm:"column:channel_id"`
	ModelName        string `gorm:"column:model_name"`
}

func validateTokenUsageQuery(q TokenUsageQuery) (int64, error) {
	var bucketSize int64
	switch q.Granularity {
	case TokenUsageGranularityHour:
		bucketSize = tokenUsageHourBucketSeconds
	case TokenUsageGranularityDay, TokenUsageGranularityWeek, TokenUsageGranularityMonth:
		// Week and month are not bucketed in SQL: daily buckets are queried
		// and merged in Go so the rollup can follow ISO weeks (Monday start)
		// and calendar months on every supported database.
		bucketSize = tokenUsageDayBucketSeconds
	default:
		return 0, errors.New("granularity must be one of hour, day, week, month")
	}
	if q.StartTimestamp <= 0 || q.EndTimestamp <= q.StartTimestamp {
		return 0, errors.New("start_timestamp must be positive and end_timestamp must be later than start_timestamp")
	}
	maxRange := operation_setting.GetLogSetting().MaxRangeSeconds()
	if q.EndTimestamp-q.StartTimestamp > maxRange {
		return 0, fmt.Errorf("The time range cannot exceed %d days", maxRange/(24*60*60))
	}
	if q.Granularity == TokenUsageGranularityHour && q.EndTimestamp-q.StartTimestamp > tokenUsageMaxHourRangeDays*24*60*60 {
		return 0, fmt.Errorf("The time range for hour granularity cannot exceed %d days", tokenUsageMaxHourRangeDays)
	}
	bucketCount := (q.EndTimestamp-q.StartTimestamp)/bucketSize + 1
	if bucketCount > tokenUsageMaxBuckets {
		return 0, fmt.Errorf("The time range spans %d buckets, which exceeds the maximum of %d", bucketCount, tokenUsageMaxBuckets)
	}
	return bucketSize, nil
}

// tokenUsageBucketOf mirrors tokenUsageBucketExpr in Go, for zero-fill and
// week/month rollup boundaries.
func tokenUsageBucketOf(ts int64, tzOffsetSec int64, bucketSize int64) int64 {
	return (ts + tzOffsetSec) - ((ts + tzOffsetSec) % bucketSize) - tzOffsetSec
}

// tokenUsageTable returns the FROM source of the aggregation queries. On MySQL
// a user-scoped query is pinned to idx_logs_user_usage, because the optimizer
// prefers the narrow idx_user_id_id equality lookup even though the covering
// index is strictly cheaper: it answers the same filter with one clustered-index
// read per matched row, which on the production table meant 531k reads for
// the heaviest account (measured 9.1s for the series and 10.9s for the model
// breakdown over 30 days) against 0.9s and 2.4s index-only. The covering index
// always wins for this shape because user_id is its second column, so every user
// still gets a precise (type, user_id, created_at) range instead of a scan.
// Other dialects get the plain table: their planners choose correctly, and
// FORCE INDEX is MySQL-only syntax.
//
// The pin is skipped when a filter column outside the index is set (username,
// channel): forcing the plan there would add a row lookup per match, which is
// the exact cost the hint exists to avoid, and the optimizer would have picked
// the narrow index for it. model_name is part of the index, so a model filter
// keeps the covered plan.
func tokenUsageTable(q TokenUsageQuery) string {
	covered := q.UserID > 0 && q.Channel == 0 && q.Username == ""
	if covered && common.UsingLogDatabase(common.DatabaseTypeMySQL) {
		return "logs FORCE INDEX(idx_logs_user_usage)"
	}
	return "logs"
}

// tokenUsageBaseQuery filters consume logs in the requested window.
// applyChannel/applyModel keep the breakdown queries from filtering on their
// own dimension: channels ignore the channel filter, models ignore the model
// filter.
func tokenUsageBaseQuery(q TokenUsageQuery, applyChannel bool, applyModel bool) (*gorm.DB, error) {
	tx := model.LOG_DB.Table(tokenUsageTable(q)).
		Where("type = ?", model.LogTypeConsume).
		Where("created_at >= ? AND created_at <= ?", q.StartTimestamp, q.EndTimestamp)
	var err error
	if applyModel && q.ModelName != "" {
		if tx, err = applyExplicitLogTextFilter(tx, "model_name", q.ModelName); err != nil {
			return nil, err
		}
	}
	if q.Username != "" {
		if tx, err = applyExplicitLogTextFilter(tx, "username", q.Username); err != nil {
			return nil, err
		}
	}
	if q.UserID > 0 {
		tx = tx.Where("user_id = ?", q.UserID)
	}
	if applyChannel && q.Channel != 0 {
		tx = tx.Where("channel_id = ?", q.Channel)
	}
	return tx, nil
}

// GetTokenUsageReport aggregates consume logs from the log database into a
// time series plus channel and model breakdowns. The series applies every
// filter, channels ignore the channel filter, models ignore the model filter.
// Totals are summed from the series in Go, never queried separately.
func GetTokenUsageReport(q TokenUsageQuery) (*TokenUsageReport, error) {
	bucketSize, err := validateTokenUsageQuery(q)
	if err != nil {
		return nil, err
	}
	tzOffset := int64(q.TzOffsetSec)
	bucketExpr := fmt.Sprintf(tokenUsageBucketExprFmt, tzOffset, bucketSize)

	seriesRows := make([]tokenUsageAggRow, 0)
	seriesTx, err := tokenUsageBaseQuery(q, true, true)
	if err != nil {
		return nil, err
	}
	err = seriesTx.
		Select(tokenUsageAggColumns + ", " + bucketExpr + " AS bucket").
		Group(bucketExpr).
		Order("bucket").
		Scan(&seriesRows).Error
	if err != nil {
		return nil, err
	}

	series := buildTokenUsageSeries(seriesRows, q, bucketSize)

	report := &TokenUsageReport{
		StartTimestamp: q.StartTimestamp,
		EndTimestamp:   q.EndTimestamp,
		Granularity:    q.Granularity,
		Series:         series,
		Channels:       make([]TokenUsageChannel, 0),
		Models:         make([]TokenUsageModel, 0),
	}
	for _, point := range series {
		report.Totals.PromptTokens += point.PromptTokens
		report.Totals.CompletionTokens += point.CompletionTokens
		report.Totals.TotalTokens += point.TotalTokens
		report.Totals.Requests += point.Requests
		report.Totals.Quota += point.Quota
	}

	if q.IncludeChannels {
		if report.Channels, err = getTokenUsageChannels(q); err != nil {
			return nil, err
		}
	}
	if report.Models, err = getTokenUsageModels(q); err != nil {
		return nil, err
	}
	return report, nil
}

// buildTokenUsageSeries zero-fills missing buckets in ascending order and, for
// week and month, merges the daily buckets in Go using the client timezone.
func buildTokenUsageSeries(rows []tokenUsageAggRow, q TokenUsageQuery, bucketSize int64) []TokenUsageSeriesPoint {
	tzOffset := int64(q.TzOffsetSec)
	firstBucket := tokenUsageBucketOf(q.StartTimestamp, tzOffset, bucketSize)
	lastBucket := tokenUsageBucketOf(q.EndTimestamp, tzOffset, bucketSize)

	valuesByBucket := make(map[int64]*TokenUsageTotals, len(rows))
	for i := range rows {
		valuesByBucket[rows[i].Bucket] = &TokenUsageTotals{
			PromptTokens:     rows[i].PromptTokens,
			CompletionTokens: rows[i].CompletionTokens,
			TotalTokens:      rows[i].PromptTokens + rows[i].CompletionTokens,
			Requests:         rows[i].Requests,
			Quota:            rows[i].Quota,
		}
	}

	series := make([]TokenUsageSeriesPoint, 0, int((lastBucket-firstBucket)/bucketSize)+1)
	for bucket := firstBucket; bucket <= lastBucket; bucket += bucketSize {
		point := TokenUsageSeriesPoint{Bucket: bucket}
		if values, ok := valuesByBucket[bucket]; ok {
			point.TokenUsageTotals = *values
		}
		series = append(series, point)
	}

	if q.Granularity == TokenUsageGranularityWeek || q.Granularity == TokenUsageGranularityMonth {
		return rollupTokenUsageDailySeries(series, q.Granularity, q.TzOffsetSec)
	}
	return series
}

// rollupTokenUsageDailySeries merges ascending local-midnight daily buckets
// into ISO weeks (Monday start) or calendar months in the client timezone.
func rollupTokenUsageDailySeries(series []TokenUsageSeriesPoint, granularity string, tzOffsetSec int) []TokenUsageSeriesPoint {
	loc := time.FixedZone("token-usage-tz", tzOffsetSec)
	rolled := make([]TokenUsageSeriesPoint, 0, len(series))
	for _, point := range series {
		t := time.Unix(point.Bucket, 0).In(loc)
		year, month, day := t.Date()
		var groupStart int64
		switch granularity {
		case TokenUsageGranularityWeek:
			daysSinceMonday := (int(t.Weekday()) + 6) % 7
			groupStart = time.Date(year, month, day-daysSinceMonday, 0, 0, 0, 0, loc).Unix()
		case TokenUsageGranularityMonth:
			groupStart = time.Date(year, month, 1, 0, 0, 0, 0, loc).Unix()
		}
		if len(rolled) > 0 && rolled[len(rolled)-1].Bucket == groupStart {
			last := &rolled[len(rolled)-1]
			last.PromptTokens += point.PromptTokens
			last.CompletionTokens += point.CompletionTokens
			last.TotalTokens += point.TotalTokens
			last.Requests += point.Requests
			last.Quota += point.Quota
			continue
		}
		rolled = append(rolled, TokenUsageSeriesPoint{Bucket: groupStart, TokenUsageTotals: point.TokenUsageTotals})
	}
	return rolled
}

func getTokenUsageChannels(q TokenUsageQuery) ([]TokenUsageChannel, error) {
	tx, err := tokenUsageBaseQuery(q, false, true)
	if err != nil {
		return nil, err
	}
	rows := make([]tokenUsageAggRow, 0)
	err = tx.
		Select("channel_id AS channel_id, " + tokenUsageAggColumns).
		Group("channel_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	channels := make([]TokenUsageChannel, 0, len(rows))
	for i := range rows {
		channels = append(channels, TokenUsageChannel{
			ChannelId:        rows[i].ChannelId,
			TokenUsageTotals: tokenUsageTotalsOf(rows[i]),
		})
	}
	if err := fillTokenUsageChannelNames(channels); err != nil {
		return nil, err
	}
	slices.SortFunc(channels, func(a, b TokenUsageChannel) int {
		if c := cmp.Compare(b.TotalTokens, a.TotalTokens); c != 0 {
			return c
		}
		return cmp.Compare(a.ChannelId, b.ChannelId)
	})
	return channels, nil
}

func getTokenUsageModels(q TokenUsageQuery) ([]TokenUsageModel, error) {
	tx, err := tokenUsageBaseQuery(q, true, false)
	if err != nil {
		return nil, err
	}
	rows := make([]tokenUsageAggRow, 0)
	err = tx.
		Select("model_name AS model_name, " + tokenUsageAggColumns).
		Group("model_name").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	models := make([]TokenUsageModel, 0, len(rows))
	for i := range rows {
		models = append(models, TokenUsageModel{
			ModelName:        rows[i].ModelName,
			TokenUsageTotals: tokenUsageTotalsOf(rows[i]),
		})
	}
	slices.SortFunc(models, func(a, b TokenUsageModel) int {
		if c := cmp.Compare(b.TotalTokens, a.TotalTokens); c != 0 {
			return c
		}
		return cmp.Compare(a.ModelName, b.ModelName)
	})
	return models, nil
}

func tokenUsageTotalsOf(row tokenUsageAggRow) TokenUsageTotals {
	return TokenUsageTotals{
		PromptTokens:     row.PromptTokens,
		CompletionTokens: row.CompletionTokens,
		TotalTokens:      row.PromptTokens + row.CompletionTokens,
		Requests:         row.Requests,
		Quota:            row.Quota,
	}
}

// fillTokenUsageChannelNames resolves channel names from the cache or the
// main database, following fillFlowChannelNames; deleted channels fall back
// to the "channel-<id>" label.
func fillTokenUsageChannelNames(channels []TokenUsageChannel) error {
	channelIDSet := make(map[int]struct{})
	channelIDs := make([]int, 0)
	for _, channel := range channels {
		if channel.ChannelId == 0 {
			continue
		}
		if _, ok := channelIDSet[channel.ChannelId]; ok {
			continue
		}
		channelIDSet[channel.ChannelId] = struct{}{}
		channelIDs = append(channelIDs, channel.ChannelId)
	}
	if len(channelIDs) == 0 {
		return nil
	}

	channelNameByID := make(map[int]string, len(channelIDs))
	if common.MemoryCacheEnabled {
		for _, channelID := range channelIDs {
			if channel, err := model.CacheGetChannel(channelID); err == nil {
				channelNameByID[channelID] = channel.Name
			}
		}
	} else {
		var dbChannels []struct {
			Id   int    `gorm:"column:id"`
			Name string `gorm:"column:name"`
		}
		if err := model.DB.Table("channels").Select("id, name").Where("id IN ?", channelIDs).Find(&dbChannels).Error; err != nil {
			return err
		}
		for _, channel := range dbChannels {
			channelNameByID[channel.Id] = channel.Name
		}
	}
	for i := range channels {
		if name := channelNameByID[channels[i].ChannelId]; name != "" {
			channels[i].ChannelName = name
			continue
		}
		if channels[i].ChannelId > 0 {
			channels[i].ChannelName = fmt.Sprintf("channel-%d", channels[i].ChannelId)
		}
	}
	return nil
}
