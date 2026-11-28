package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"

	"github.com/bytedance/gopkg/util/gopool"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	logWriteKindConsume     = "consume"
	logWriteKindTaskBilling = "task_billing"
	logWriteKindChat        = "chat"
)

// isQuotaLogWriteKind reports whether the log write carries billing/quota
// semantics (consume / task_billing). Quota logs get the high-priority queue
// and the overflow persistence spill; ordinary logs keep the legacy path.
func isQuotaLogWriteKind(kind string) bool {
	return kind == logWriteKindConsume || kind == logWriteKindTaskBilling
}

var (
	consumeLogGroups           sync.Map // group_name -> bool
	consumeLogGroupFilterCount atomic.Int64
	logWriteQueue              chan func()
	logWritePrimaryQueue       chan func()
	logWritePriorityQueue      chan func()
	logWriteQueueOnce          *sync.Once = &sync.Once{}
	logWritePending            atomic.Int64
	logWriteOverflowSlots      chan struct{}
	logWriteOverflowCount      atomic.Uint64
	lastLogWriteOverflowReport atomic.Int64
	logWriteBacklogNotify      chan struct{}
	logWriteBacklogTableOnce   *sync.Once = &sync.Once{}
	logWriteBacklogTableReady  atomic.Bool
	logWriteBacklogLastDrain   atomic.Int64
	logWriteRetryPolicyMu      sync.RWMutex
	logWriteRetryPolicyConfig  = defaultLogWriteRetryPolicy()
	logWriteMetricsCounters    logWriteMetrics
)

// logWriteMetrics holds structured counters for the async log write queue.
// They are read through LogWriteMetricsSnapshot.
type logWriteMetrics struct {
	Enqueued  atomic.Int64
	Dequeued  atomic.Int64
	Processed atomic.Int64
	Failed    atomic.Int64
	Retried   atomic.Int64
	Overflow  atomic.Uint64
	Spilled   atomic.Int64
	Recovered atomic.Int64
	ClaimLost atomic.Int64
}

// LogWriteMetricsSnapshotData is a point-in-time copy of the log write queue
// counters, exposed for observability (SysLog reports and tests).
type LogWriteMetricsSnapshotData struct {
	Enqueued  int64
	Dequeued  int64
	Processed int64
	Failed    int64
	Retried   int64
	Overflow  uint64
	Spilled   int64
	Recovered int64
	ClaimLost int64
}

// LogWriteMetricsSnapshot atomically reads all log write queue counters.
func LogWriteMetricsSnapshot() LogWriteMetricsSnapshotData {
	return LogWriteMetricsSnapshotData{
		Enqueued:  logWriteMetricsCounters.Enqueued.Load(),
		Dequeued:  logWriteMetricsCounters.Dequeued.Load(),
		Processed: logWriteMetricsCounters.Processed.Load(),
		Failed:    logWriteMetricsCounters.Failed.Load(),
		Retried:   logWriteMetricsCounters.Retried.Load(),
		Overflow:  logWriteMetricsCounters.Overflow.Load(),
		Spilled:   logWriteMetricsCounters.Spilled.Load(),
		Recovered: logWriteMetricsCounters.Recovered.Load(),
		ClaimLost: logWriteMetricsCounters.ClaimLost.Load(),
	}
}

// logWriteRetryPolicy controls the write-retry loop of the log queue workers.
// Now and Sleep are injectable so tests can advance a fake clock without
// sleeping. Production uses the defaults; tests replace the whole policy
// under logWriteRetryPolicyMu and restore it in cleanup.
type logWriteRetryPolicy struct {
	MaxAttempts int
	BaseBackoff time.Duration
	Now         func() time.Time
	Sleep       func(time.Duration)
}

func defaultLogWriteRetryPolicy() *logWriteRetryPolicy {
	maxAttempts := common.GetEnvOrDefault("LOG_WRITE_RETRY_MAX_ATTEMPTS", 3)
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	baseBackoff := time.Duration(common.GetEnvOrDefault("LOG_WRITE_RETRY_BASE_BACKOFF_MS", 100)) * time.Millisecond
	if baseBackoff < time.Millisecond {
		baseBackoff = time.Millisecond
	}
	return &logWriteRetryPolicy{
		MaxAttempts: maxAttempts,
		BaseBackoff: baseBackoff,
		Now:         time.Now,
		Sleep:       time.Sleep,
	}
}

func logWriteRetryPolicySnapshot() *logWriteRetryPolicy {
	logWriteRetryPolicyMu.RLock()
	defer logWriteRetryPolicyMu.RUnlock()
	return logWriteRetryPolicyConfig
}

// maxLogWriteBackoff caps the exponential backoff so a misconfigured
// attempt count can never overflow the duration or stall a worker forever.
const maxLogWriteBackoff = time.Minute

// logWriteBackoff returns the exponential backoff delay for the nth retry
// (1-based attempt index): Base * 2^(attempt-1), capped at maxLogWriteBackoff.
func logWriteBackoff(policy *logWriteRetryPolicy, attempt int) time.Duration {
	delay := policy.BaseBackoff
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay < 0 || delay > maxLogWriteBackoff {
			return maxLogWriteBackoff
		}
	}
	return delay
}

func initLogWriteQueue() {
	queueSize := common.GetEnvOrDefault("LOG_WRITE_QUEUE_SIZE", 10000)
	if queueSize < 1 {
		queueSize = 1
	}
	priorityQueueSize := common.GetEnvOrDefault("LOG_WRITE_PRIORITY_QUEUE_SIZE", 4096)
	if priorityQueueSize < 1 {
		priorityQueueSize = 1
	}
	workerCount := common.GetEnvOrDefault("LOG_WRITE_WORKERS", 4)
	if workerCount < 1 {
		workerCount = 1
	}
	overflowWaiterLimit := common.GetEnvOrDefault("LOG_WRITE_OVERFLOW_WAITERS", 1024)
	if overflowWaiterLimit < 1 {
		overflowWaiterLimit = 1
	}
	logWriteQueue = make(chan func(), queueSize)
	logWritePrimaryQueue = logWriteQueue
	logWritePriorityQueue = make(chan func(), priorityQueueSize)
	logWriteBacklogNotify = make(chan struct{}, 1)
	// Preseed one drain signal so spilled rows left by a previous process
	// are recovered after a restart.
	logWriteBacklogNotify <- struct{}{}
	// Ensure the backlog table exists up front so rows spilled by a previous
	// process are drained even without a fresh spill to trigger lazy creation.
	ensureLogWriteBacklogTable(LOG_DB)
	logWriteOverflowSlots = make(chan struct{}, overflowWaiterLimit)
	for i := 0; i < workerCount; i++ {
		go logWriteWorkerLoop()
	}
}

// logWriteWorkerLoop is the per-worker dispatch loop: it recovers spilled
// quota logs first, then serves the high-priority (quota) queue strictly
// before the ordinary queue. While blocked it wakes immediately when either
// queue gets work or when a backlog spill signals recovery. The channel
// references are snapshotted at start so tests can swap the package-level
// queues without hijacking running workers.
func logWriteWorkerLoop() {
	queue := logWriteQueue
	priorityQueue := logWritePriorityQueue
	notify := logWriteBacklogNotify
	for {
		maybeDrainLogWriteBacklog(false)
		select {
		case job := <-priorityQueue:
			runLogWriteJob(job)
			continue
		default:
		}
		select {
		case job := <-priorityQueue:
			runLogWriteJob(job)
		case job := <-queue:
			runLogWriteJob(job)
		case <-notify:
			maybeDrainLogWriteBacklog(true)
		}
	}
}

func runLogWriteJob(job func()) {
	logWriteMetricsCounters.Dequeued.Add(1)
	job()
}

func enqueueLogWrite(kind string, job func()) bool {
	return enqueueLogWriteWithSpill(kind, job, nil)
}

// enqueueLogWriteWithSpill enqueues an asynchronous log write. Quota logs
// (consume/task_billing) go to the high-priority queue; when that queue is
// full and a spill payload is provided, the log is persisted to the
// log_write_backlogs table on LOG_DB instead of blocking (and recovered by a
// worker later), so quota logs are never dropped under overflow. Ordinary
// logs keep the legacy waiter/backpressure semantics.
func enqueueLogWriteWithSpill(kind string, job func(), spill *quotaLogSpillPayload) bool {
	logWriteQueueOnce.Do(initLogWriteQueue)
	logWriteMetricsCounters.Enqueued.Add(1)
	logWritePending.Add(1)
	wrappedJob := func() {
		defer logWritePending.Add(-1)
		job()
	}
	target := logWriteQueue
	// The priority queue is only active on the production pairing. Tests swap
	// logWriteQueue directly; when it no longer matches the primary queue the
	// quota routing falls back to the legacy single-queue path so existing
	// queue tests keep their semantics.
	if isQuotaLogWriteKind(kind) && logWritePriorityQueue != nil && logWriteQueue == logWritePrimaryQueue {
		target = logWritePriorityQueue
	}
	select {
	case target <- wrappedJob:
		return true
	default:
		overflow := logWriteOverflowCount.Add(1)
		logWriteMetricsCounters.Overflow.Add(1)
		now := logWriteRetryPolicySnapshot().Now().Unix()
		last := lastLogWriteOverflowReport.Load()
		if now-last >= 10 && lastLogWriteOverflowReport.CompareAndSwap(last, now) {
			snapshot := LogWriteMetricsSnapshot()
			common.SysLog(fmt.Sprintf("log write queue full, %d log jobs waiting asynchronously, latest kind=%s, failed=%d, retried=%d, spilled=%d, recovered=%d",
				overflow, kind, snapshot.Failed, snapshot.Retried, snapshot.Spilled, snapshot.Recovered))
		}
		if isQuotaLogWriteKind(kind) && spillLogWriteToBacklog(LOG_DB, spill) {
			// The log was persisted instead of queued; release the pending
			// slot immediately so WaitLogWritesForTest still converges.
			logWritePending.Add(-1)
			return true
		}
		select {
		case logWriteOverflowSlots <- struct{}{}:
			go func() {
				defer func() { <-logWriteOverflowSlots }()
				target <- wrappedJob
			}()
		default:
			target <- wrappedJob
		}
		return true
	}
}

// logWriteRetry runs fn with the shared retry policy: up to MaxAttempts
// attempts with exponential backoff between them, counting retries and
// failures. fn must be safe to run again on failure; callers guarantee
// per-attempt atomicity (a plain create or a whole transaction).
func logWriteRetry(policy *logWriteRetryPolicy, fn func() error) error {
	var err error
	for attempt := 1; attempt <= policy.MaxAttempts; attempt++ {
		err = fn()
		if err == nil {
			return nil
		}
		if attempt < policy.MaxAttempts {
			logWriteMetricsCounters.Retried.Add(1)
			policy.Sleep(logWriteBackoff(policy, attempt))
		}
	}
	logWriteMetricsCounters.Failed.Add(1)
	return err
}

// createLogWithRetry writes a log to the log database with exponential
// backoff. It never silently swallows the final error: the caller decides
// between spilling (quota logs) and reporting (ordinary logs).
func createLogWithRetry(logDB *gorm.DB, log *Log) error {
	if logDB == nil {
		logWriteMetricsCounters.Failed.Add(1)
		return errors.New("log database is not configured")
	}
	err := logWriteRetry(logWriteRetryPolicySnapshot(), func() error {
		return logDB.Create(log).Error
	})
	if err == nil {
		logWriteMetricsCounters.Processed.Add(1)
		return nil
	}
	return err
}

// errLogWriteBacklogClaimLost reports that a backlog row was already claimed
// (deleted) by another worker. It is the expected outcome of multi-worker
// contention, not a failure: the caller skips the row, with no retry and no
// failed counter increment.
var errLogWriteBacklogClaimLost = errors.New("log write backlog row claimed by another worker")

// createLogAndDeleteBacklogWithRetry recovers one backlog row with
// delete-as-claim semantics: inside a single transaction the backlog row is
// deleted first, and the log is inserted only when the delete hit exactly one
// row. Concurrent workers racing the same row therefore have exactly one
// winner (RowsAffected==1); losers end an empty transaction and get
// errLogWriteBacklogClaimLost, which never enters the retry loop. A crash
// before commit rolls the whole transaction back and leaves the row for the
// next drain.
func createLogAndDeleteBacklogWithRetry(logDB *gorm.DB, log *Log, item *LogWriteBacklog) error {
	if logDB == nil {
		logWriteMetricsCounters.Failed.Add(1)
		return errors.New("log database is not configured")
	}
	claimLost := false
	err := logWriteRetry(logWriteRetryPolicySnapshot(), func() error {
		return logDB.Transaction(func(tx *gorm.DB) error {
			result := tx.Delete(item)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				// The row was already claimed by another worker; end the
				// empty transaction normally so the retry loop is never
				// polluted with a contention loss.
				claimLost = true
				return nil
			}
			return tx.Create(log).Error
		})
	})
	if err != nil {
		return err
	}
	if claimLost {
		logWriteMetricsCounters.ClaimLost.Add(1)
		return errLogWriteBacklogClaimLost
	}
	logWriteMetricsCounters.Processed.Add(1)
	return nil
}

// LogWriteBacklog is the overflow persistence buffer for quota logs
// (consume/task_billing). It lives on LOG_DB so it shares the lifetime and
// transaction semantics of the main log table; the table is created lazily
// on first spill (ClickHouse excluded) and recovered rows are drained by the
// queue workers before any queued job.
type LogWriteBacklog struct {
	Id        int64  `gorm:"primaryKey;autoIncrement"`
	Kind      string `gorm:"type:varchar(32);index"`
	Payload   string `gorm:"type:text"`
	CreatedAt int64  `gorm:"index"`
	Attempts  int    `gorm:"default:0"`
}

// quotaLogSpillPayload carries enough state to rebuild a quota log row
// without the closure: spill happens on the enqueueing goroutine while the
// job closure may never run.
type quotaLogSpillPayload struct {
	Kind  string
	Build func() *Log
}

func ensureLogWriteBacklogTable(logDB *gorm.DB) {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) || logDB == nil {
		return
	}
	logWriteBacklogTableOnce.Do(func() {
		if err := logDB.AutoMigrate(&LogWriteBacklog{}); err != nil {
			common.SysLog("failed to create log write backlog table, overflow persistence disabled: " + err.Error())
			return
		}
		logWriteBacklogTableReady.Store(true)
	})
}

func spillLogWriteToBacklog(logDB *gorm.DB, spill *quotaLogSpillPayload) bool {
	if logDB == nil || common.UsingLogDatabase(common.DatabaseTypeClickHouse) || spill == nil || spill.Build == nil {
		return false
	}
	ensureLogWriteBacklogTable(logDB)
	if !logWriteBacklogTableReady.Load() {
		return false
	}
	payload, err := common.Marshal(spill.Build())
	if err != nil {
		common.SysLog("failed to marshal spilled log: " + err.Error())
		return false
	}
	item := &LogWriteBacklog{
		Kind:      spill.Kind,
		Payload:   string(payload),
		CreatedAt: common.GetTimestamp(),
	}
	if err := logDB.Create(item).Error; err != nil {
		common.SysLog("failed to spill log to backlog: " + err.Error())
		return false
	}
	logWriteMetricsCounters.Spilled.Add(1)
	select {
	case logWriteBacklogNotify <- struct{}{}:
	default:
	}
	return true
}

// maybeDrainLogWriteBacklog recovers spilled quota logs into the main log
// table. force bypasses the one-second throttle used by the idle loop so a
// fresh spill signal is handled immediately. Only a forced drain may create
// the backlog table: the idle-loop path must stay read-only so stale workers
// from earlier tests or queue contexts never touch the database, and the
// forced path covers restart recovery because the queue init preseeded a
// drain signal.
func maybeDrainLogWriteBacklog(force bool) {
	logDB := LOG_DB
	if logDB == nil || common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return
	}
	if !logWriteBacklogTableReady.Load() {
		if !force {
			return
		}
		ensureLogWriteBacklogTable(logDB)
		if !logWriteBacklogTableReady.Load() {
			return
		}
	}
	if !force {
		now := logWriteRetryPolicySnapshot().Now().Unix()
		last := logWriteBacklogLastDrain.Load()
		if last != 0 && now-last < 1 {
			return
		}
		logWriteBacklogLastDrain.Store(now)
	}
	for {
		var item LogWriteBacklog
		if err := logDB.Order("id asc").Limit(1).Find(&item).Error; err != nil {
			common.SysLog("failed to read log write backlog: " + err.Error())
			return
		}
		if item.Id == 0 {
			return
		}
		var log Log
		if err := common.UnmarshalJsonStr(item.Payload, &log); err != nil {
			common.SysLog("failed to decode log write backlog item, dropping it: " + err.Error())
			if err := logDB.Delete(&item).Error; err != nil {
				common.SysLog("failed to delete corrupt backlog item: " + err.Error())
				return
			}
			continue
		}
		if err := createLogAndDeleteBacklogWithRetry(logDB, &log, &item); err != nil {
			if errors.Is(err, errLogWriteBacklogClaimLost) {
				continue
			}
			common.SysLog("failed to recover backlog log: " + err.Error())
			return
		}
		logWriteMetricsCounters.Recovered.Add(1)
	}
}

func WaitLogWritesForTest(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if logWritePending.Load() == 0 {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(time.Millisecond)
	}
}

func parseLogGroupsJSON(value string) ([]string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		value = "[]"
	}
	var groups []string
	if err := common.UnmarshalJsonStr(value, &groups); err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(groups))
	normalized := make([]string, 0, len(groups))
	for _, group := range groups {
		group = strings.TrimSpace(group)
		if group == "" {
			continue
		}
		if _, ok := seen[group]; ok {
			continue
		}
		seen[group] = struct{}{}
		normalized = append(normalized, group)
	}
	slices.Sort(normalized)
	return normalized, nil
}

func setConsumeLogGroup(group string, enabled bool) {
	group = strings.TrimSpace(group)
	if group == "" {
		return
	}
	if enabled {
		if _, loaded := consumeLogGroups.LoadOrStore(group, true); !loaded {
			consumeLogGroupFilterCount.Add(1)
		}
		return
	}
	if _, loaded := consumeLogGroups.LoadAndDelete(group); loaded {
		consumeLogGroupFilterCount.Add(-1)
	}
}

func replaceConsumeLogGroups(groups []string) {
	consumeLogGroups.Range(func(key, _ interface{}) bool {
		consumeLogGroups.Delete(key)
		return true
	})
	consumeLogGroupFilterCount.Store(0)
	for _, group := range groups {
		setConsumeLogGroup(group, true)
	}
}

func UpdateConsumeLogGroups(value string) error {
	groups, err := parseLogGroupsJSON(value)
	if err != nil {
		return fmt.Errorf("parse consume log groups: %w", err)
	}
	replaceConsumeLogGroups(groups)
	normalized, err := common.Marshal(groups)
	if err != nil {
		return fmt.Errorf("marshal consume log groups: %w", err)
	}
	// LOCAL-ADAPT: 本地旧 common.LogConsumeGroups 全局变量未随重建基线恢复,
	// 一律以 common.OptionMap 为唯一事实来源。
	common.OptionMap["LogConsumeGroups"] = string(normalized)
	return nil
}

func ShouldRecordConsumeLog(group string) bool {
	if !common.LogConsumeEnabled {
		return false
	}
	if consumeLogGroupFilterCount.Load() == 0 {
		return true
	}
	_, ok := consumeLogGroups.Load(strings.TrimSpace(group))
	return ok
}

func GetConsumeLogGroups() []string {
	var groups []string
	consumeLogGroups.Range(func(key, _ interface{}) bool {
		if group, ok := key.(string); ok {
			groups = append(groups, group)
		}
		return true
	})
	slices.Sort(groups)
	return groups
}

func applyExplicitLogTextFilter(tx *gorm.DB, column string, value string) (*gorm.DB, error) {
	if value == "" {
		return tx, nil
	}
	if strings.Contains(value, "%") {
		condition, pattern, err := buildLogLikeCondition(column, value)
		if err != nil {
			return nil, err
		}
		return tx.Where(condition, pattern), nil
	}
	return tx.Where(column+" = ?", value), nil
}

// LOCAL-ADAPT: upstream 2035a82ae — ClickHouse LIKE 不认 ESCAPE '!' 子句,
// 本地以 LOG_DB 的数据库类型为准(上游演化后的 UsingLogDatabase 判定)。
func buildLogLikeCondition(column string, value string) (string, string, error) {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		pattern, err := sanitizeClickHouseLikePattern(value)
		if err != nil {
			return "", "", err
		}
		return column + " LIKE ?", pattern, nil
	}

	pattern, err := sanitizeLikePattern(value)
	if err != nil {
		return "", "", err
	}
	return column + " LIKE ? ESCAPE '!'", pattern, nil
}

func sanitizeClickHouseLikePattern(input string) (string, error) {
	input = strings.ReplaceAll(input, `\`, `\\`)
	input = strings.ReplaceAll(input, `_`, `\_`)

	if err := validateLikePattern(input); err != nil {
		return "", err
	}
	return input, nil
}

// idx_logs_token_usage is a covering index for the token usage aggregation:
// it lets type+created_at range scans answer the series/channel/model group
// SUMs from the index alone, without touching the wide content/other columns.
// Without it MySQL prefers a full table scan once a range grows past a few
// percent of the table (measured: a 7-day range was 38s of SQL vs 0.8s after).
//
// idx_logs_user_usage is the user-scoped sibling. Leading with user_id keeps a
// single user's range scan index-only, which idx_logs_token_usage cannot do:
// its user_id column sits behind created_at, so the optimizer answers the same
// filter with an equality lookup on idx_user_id_id plus a clustered-index read
// per row. On the production table that was 531k row lookups for the heaviest
// account (9.1s series, 10.9s model breakdown) because it owns 73% of the
// table; the covering seek answers both in 0.9s and 2.4s. The optimizer will
// not choose it on its own (verified again after ANALYZE TABLE), so
// tokenUsageTable pins it for MySQL user-scoped queries.
type Log struct {
	Id                int    `json:"id" gorm:"index:idx_created_at_id,priority:2;index:idx_user_id_id,priority:2"`
	UserId            int    `json:"user_id" gorm:"index;index:idx_user_id_id,priority:1;index:idx_logs_token_usage,priority:5;index:idx_logs_user_usage,priority:2"`
	CreatedAt         int64  `json:"created_at" gorm:"bigint;index:idx_created_at_id,priority:1;index:idx_created_at_type;index:idx_logs_token_usage,priority:2;index:idx_logs_user_usage,priority:3"`
	Type              int    `json:"type" gorm:"index:idx_created_at_type;index:idx_logs_token_usage,priority:1;index:idx_logs_user_usage,priority:1"`
	Content           string `json:"content"`
	Username          string `json:"username" gorm:"index;index:index_username_model_name,priority:2;default:''"`
	TokenName         string `json:"token_name" gorm:"index;default:''"`
	ModelName         string `json:"model_name" gorm:"index;index:index_username_model_name,priority:1;index:idx_logs_token_usage,priority:4;index:idx_logs_user_usage,priority:4;default:''"`
	Quota             int    `json:"quota" gorm:"default:0;index:idx_logs_token_usage,priority:8;index:idx_logs_user_usage,priority:7"`
	PromptTokens      int    `json:"prompt_tokens" gorm:"default:0;index:idx_logs_token_usage,priority:6;index:idx_logs_user_usage,priority:5"`
	CompletionTokens  int    `json:"completion_tokens" gorm:"default:0;index:idx_logs_token_usage,priority:7;index:idx_logs_user_usage,priority:6"`
	UseTime           int    `json:"use_time" gorm:"default:0"`
	IsStream          bool   `json:"is_stream"`
	ChannelId         int    `json:"channel" gorm:"index;index:idx_logs_token_usage,priority:3"`
	ChannelName       string `json:"channel_name" gorm:"->"`
	TokenId           int    `json:"token_id" gorm:"default:0;index"`
	Group             string `json:"group" gorm:"index"`
	Ip                string `json:"ip" gorm:"index;default:''"`
	RequestId         string `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_logs_request_id;default:''"`
	UpstreamRequestId string `json:"upstream_request_id,omitempty" gorm:"type:varchar(128);index:idx_logs_upstream_request_id;default:''"`
	Other             string `json:"other"`
}

// don't use iota, avoid change log type value
const (
	LogTypeUnknown = 0
	LogTypeTopup   = 1
	LogTypeConsume = 2
	LogTypeManage  = 3
	LogTypeSystem  = 4
	LogTypeError   = 5
	LogTypeRefund  = 6
	LogTypeLogin   = 7
)

func ensureLogRequestId(log *Log) {
	if log != nil && log.RequestId == "" {
		log.RequestId = common.NewRequestId()
	}
}

func createLog(log *Log) error {
	ensureLogRequestId(log)
	return LOG_DB.Create(log).Error
}

func clickHouseLogOrder(prefix string) string {
	return prefix + "created_at desc, " + prefix + "request_id desc"
}

func assignDisplayLogIds(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].Id = startIdx + i + 1
	}
}

// sanitizeStreamStatusForUser reduces the stored stream_status object to the
// safe subset a log owner may see: status, end_reason and error_count.
// end_error and the per-error message list may carry upstream-provided text
// or internal stream diagnostics, so they stay admin-only. The admin path
// (GetAllLogs) does not run formatUserLogs and keeps the full object.
func sanitizeStreamStatusForUser(otherMap map[string]interface{}) {
	raw, ok := otherMap["stream_status"].(map[string]interface{})
	if !ok || raw == nil {
		return
	}
	safe := map[string]interface{}{}
	for _, key := range []string{"status", "end_reason", "error_count"} {
		if v, exists := raw[key]; exists {
			safe[key] = v
		}
	}
	otherMap["stream_status"] = safe
}

func formatUserLogs(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].ChannelName = ""
		// LOCAL-ADAPT: 错误日志内容经上游错误清洗器消毒后再暴露给日志 owner,
		// 防止 provider 原始消息/敏感信息直出(恢复 backup 语义)。
		if logs[i].Type == LogTypeError {
			logs[i].Content = types.SanitizeStoredErrorMessage(logs[i].Content, 0)
		}
		var otherMap map[string]interface{}
		otherMap, _ = common.StrToMap(logs[i].Other)
		if otherMap != nil {
			// Remove admin-only debug fields.
			delete(otherMap, "admin_info")
			// Remove operation-audit details (operator/route info), admin-only.
			delete(otherMap, "audit_info")
			// Expose only the safe subset of stream_status to log owners.
			// end_error/errors may contain upstream-provided message text and
			// internal stream diagnostics; keep them admin-only. The admin
			// GetAllLogs path does not run formatUserLogs and keeps the full
			// stream_status object.
			sanitizeStreamStatusForUser(otherMap)
		}
		logs[i].Other = common.MapToJsonStr(otherMap)
	}
	assignDisplayLogIds(logs, startIdx)
}

// FormatAdminLogs removes root-only diagnostics while retaining operational
// admin_info. Root callers must not pass their results through this formatter.
// LOCAL-ADAPT: upstream 2035a82ae.
func FormatAdminLogs(logs []*Log) {
	for i := range logs {
		logs[i].Other = formatLogOtherJSON(logs[i].Other, logOtherVisibilityAdmin)
	}
}

// FormatRootLogs normalizes legacy metadata into the current scoped shape
// without removing root-only diagnostics. LOCAL-ADAPT: upstream 2035a82ae.
func FormatRootLogs(logs []*Log) {
	for i := range logs {
		logs[i].Other = formatLogOtherJSON(logs[i].Other, logOtherVisibilityRoot)
	}
}

func GetLogByTokenId(tokenId int) (logs []*Log, err error) {
	order := "id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("")
	}
	err = LOG_DB.Model(&Log{}).Where("token_id = ?", tokenId).Order(order).Limit(common.MaxRecentItems).Find(&logs).Error
	formatUserLogs(logs, 0)
	return logs, err
}

func RecordLog(userId int, logType int, content string) {
	if logType == LogTypeConsume && !ShouldRecordConsumeLog("") {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// RecordLogWithAdminInfo stores operator metadata under other.admin_info and
// an optional, user-visible operation descriptor under other.op for localization.
// LOCAL-ADAPT: upstream 2035a82ae + 本地 H-1 分表语义 — LogTypeManage 走独立
// audit_logs 表(operation 分类),调用方必须透传请求 ctx 以获得有效 ActorRole;
// 其余类型沿用旧 Log 表路径,消耗类日志受 consume 日志组过滤。
func RecordLogWithAdminInfo(userId int, logType int, content string, adminInfo *AuditAdminInfo, operation *AuditOperation, request ...*gin.Context) {
	if logType == LogTypeConsume && !ShouldRecordConsumeLog("") {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	if logType == LogTypeManage {
		var c *gin.Context
		if len(request) > 0 {
			c = request[0]
		}
		actorRole := 0
		if c != nil {
			actorRole = c.GetInt("role")
		}
		RecordAuditLog(c, AuditLog{UserId: userId, Username: username, ActorRole: actorRole, Category: AuditCategoryOperation, Content: content, Other: AuditOther{AdminInfo: adminInfo, Op: operation}, Success: true})
		return
	}
	if len(request) > 0 && request[0] != nil {
		log.RequestId = request[0].GetString(common.RequestIdKey)
	}
	if adminInfo != nil || operation != nil {
		data, err := common.Marshal(AuditOther{AdminInfo: adminInfo, Op: operation})
		if err != nil {
			common.SysError("failed to encode log admin info: " + err.Error())
			return
		}
		log.Other = string(data)
	}
	if err := createLog(log); err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// auditAdminExtraFields preserves non-identity operational keys (e.g.
// option_key, option_value_display) root-only in Other.root_info, so the
// typed AdminInfo projection never silently drops them. Ordinary self-view
// and admin projections strip root_info (see GetAuditLogs). Kept for the
// map→typed audit bridging contract exercised by audit_log_test.go.
func auditAdminExtraFields(adminInfo map[string]interface{}) AuditFields {
	extra := make(AuditFields)
	for k, v := range adminInfo {
		switch k {
		case "admin_id", "admin_username", "admin_role", "auth_method":
			continue
		default:
			extra[k] = v
		}
	}
	if len(extra) == 0 {
		return nil
	}
	return extra
}

// toAuditRequestInfo bridges the legacy map-based audit info to the typed struct.
// Kept for the map→typed audit bridging contract exercised by audit_log_test.go.
func toAuditRequestInfo(auditInfo map[string]interface{}) *AuditRequestInfo {
	if len(auditInfo) == 0 {
		return nil
	}
	info := &AuditRequestInfo{}
	if v, ok := auditInfo["method"].(string); ok {
		info.Method = v
	}
	if v, ok := auditInfo["route"].(string); ok {
		info.Route = v
	}
	if v, ok := auditInfo["path"].(string); ok {
		info.Path = v
	}
	if v, ok := auditInfo["status"].(int); ok {
		info.Status = v
	}
	if v, ok := auditInfo["success"].(bool); ok {
		info.Success = v
	}
	if v, ok := auditInfo["params"].(map[string]string); ok {
		info.Params = v
	} else if vm, ok := auditInfo["params"].(map[string]interface{}); ok {
		// Coerce non-string values (e.g. numeric route params) instead of
		// dropping the whole map when callers pass a generic map type.
		params := make(map[string]string, len(vm))
		for k, v := range vm {
			params[k] = fmt.Sprintf("%v", v)
		}
		info.Params = params
	}
	return info
}

// RecordLoginLog writes new login events to the independent audit table.
// LOCAL-ADAPT: upstream 2035a82ae — actorRole 显式入参;username 由调用方传入
// (登录流程已持有用户对象),避免额外的数据库查询。content 为英文兜底文本(供导出);
// action+params 供前端本地化渲染;other 携带 login_method、user_agent 等结构化信息。
func RecordLoginLog(userId, actorRole int, username string, content string, ip string, action string, params map[string]any, other AuditOther, request ...*gin.Context) {
	other.Op = &AuditOperation{Action: action, Params: params}
	var c *gin.Context
	if len(request) > 0 {
		c = request[0]
	}
	RecordAuditLog(c, AuditLog{UserId: userId, Username: username, ActorRole: actorRole, Category: AuditCategoryLogin, Action: action, Content: content, Ip: ip, Other: other, Success: true})
}

// RecordOperationAuditLog writes new operation/security events to the audit table.
// LOCAL-ADAPT: upstream 2035a82ae — logUserId 为日志归属者,管理审计日志应归属实际
// 操作者;目标资源/用户放入 action params。username 内部按 logUserId 查询。
// adminInfo 为操作者身份(*AuditAdminInfo);auditInfo 为路由/方法/结果等中间件兜底信息。
func RecordOperationAuditLog(logUserId, actorRole int, content string, ip string, action string, params map[string]any, adminInfo *AuditAdminInfo, auditInfo *AuditRequestInfo, request ...*gin.Context) {
	username, _ := GetUsernameById(logUserId, false)
	other := AuditOther{
		Op:        &AuditOperation{Action: action, Params: params},
		AdminInfo: adminInfo,
		AuditInfo: auditInfo,
	}
	var c *gin.Context
	if len(request) > 0 {
		c = request[0]
	}
	category := AuditCategoryOperation
	if adminInfo == nil {
		category = AuditCategorySecurity
	}
	status, success := 200, true
	if auditInfo != nil {
		status = auditInfo.Status
		success = auditInfo.Success
	}
	RecordAuditLog(c, AuditLog{UserId: logUserId, Username: username, ActorRole: actorRole, Category: category, Action: action, Content: content, Ip: ip, Status: status, Success: success, Other: other})
}

// LOCAL-ADAPT: upstream 2035a82ae — RecordTopupLog 改走 LogOther 分域写入,
// 充值环境信息保留在 admin 域。
func RecordTopupLog(userId int, content string, callerIp string, paymentMethod string, callbackPaymentMethod string) {
	username, _ := GetUsernameById(userId, false)
	other := NewLogOther()
	other.MergeAdmin(map[string]any{
		"server_ip":               common.GetIp(),
		"node_name":               common.NodeName,
		"caller_ip":               callerIp,
		"payment_method":          paymentMethod,
		"callback_payment_method": callbackPaymentMethod,
		"version":                 common.Version,
	})
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeTopup,
		Content:   content,
		Ip:        callerIp,
		Other:     other.JSONString(),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record topup log: " + err.Error())
	}
}

func getRecordIpLogSettingFromContext(c *gin.Context) (bool, bool) {
	if c == nil {
		return false, false
	}
	settingMap, ok := common.GetContextKeyType[dto.UserSetting](c, constant.ContextKeyUserSetting)
	if !ok {
		return false, false
	}
	return settingMap.RecordIpLog, true
}

func shouldRecordLogIP(c *gin.Context, userId int) bool {
	if needRecordIp, ok := getRecordIpLogSettingFromContext(c); ok {
		return needRecordIp
	}
	settingMap, err := GetUserSetting(userId, false)
	return err == nil && settingMap.RecordIpLog
}

// LOCAL-ADAPT: upstream 2035a82ae — other 改传 *LogOther 分域元数据,日志体
// 仍以 request_id/upstream_request_id 关联;IP 记录保留本地 context 优先快路径。
func RecordErrorLog(c *gin.Context, userId int, channelId int, modelName string, tokenName string, content string, tokenId int, useTimeSeconds int,
	isStream bool, group string, other *LogOther) {
	logger.LogInfo(c, fmt.Sprintf("record error log: userId=%d, channelId=%d, modelName=%s, tokenName=%s, content=%s", userId, channelId, modelName, tokenName, common.LocalLogPreview(content)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	otherStr := other.JSONString()
	needRecordIp := shouldRecordLogIP(c, userId)
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        common.GetTimestamp(),
		Type:             LogTypeError,
		Content:          content,
		PromptTokens:     0,
		CompletionTokens: 0,
		TokenName:        tokenName,
		ModelName:        modelName,
		Quota:            0,
		ChannelId:        channelId,
		TokenId:          tokenId,
		UseTime:          useTimeSeconds,
		IsStream:         isStream,
		Group:            group,
		Ip: func() string {
			if needRecordIp {
				return c.ClientIP()
			}
			return ""
		}(),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	err := createLog(log)
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
}

type RecordConsumeLogParams struct {
	ChannelId         int       `json:"channel_id"`
	PromptTokens      int       `json:"prompt_tokens"`
	CompletionTokens  int       `json:"completion_tokens"`
	ModelName         string    `json:"model_name"`
	TokenName         string    `json:"token_name"`
	Quota             int       `json:"quota"`
	Content           string    `json:"content"`
	TokenId           int       `json:"token_id"`
	UseTimeSeconds    int       `json:"use_time_seconds"`
	IsStream          bool      `json:"is_stream"`
	Group             string    `json:"group"`
	Other             *LogOther `json:"other"`
	RequestId         string    `json:"request_id,omitempty"`
	UpstreamRequestId string    `json:"upstream_request_id,omitempty"`
}

func RecordConsumeLog(c *gin.Context, userId int, params RecordConsumeLogParams) {
	// Request plugin report hooks read what the request settled, whether or
	// not consume logs are kept.
	common.SetContextKey(c, constant.ContextKeyConsumeLog, &params)
	if !ShouldRecordConsumeLog(params.Group) {
		return
	}
	logger.LogDebug(
		c,
		"enqueue consume log: userId=%d, channelId=%d, modelName=%s, quota=%d, group=%s",
		userId,
		params.ChannelId,
		params.ModelName,
		params.Quota,
		params.Group,
	)
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	createdAt := common.GetTimestamp()
	clientIP := c.ClientIP()
	needRecordIp, recordIpSettingKnown := getRecordIpLogSettingFromContext(c)
	logDB := LOG_DB
	buildLog := func(needRecordIP bool) *Log {
		otherStr := params.Other.JSONString()
		log := &Log{
			UserId:           userId,
			Username:         username,
			CreatedAt:        createdAt,
			Type:             LogTypeConsume,
			Content:          params.Content,
			PromptTokens:     params.PromptTokens,
			CompletionTokens: params.CompletionTokens,
			TokenName:        params.TokenName,
			ModelName:        params.ModelName,
			Quota:            params.Quota,
			ChannelId:        params.ChannelId,
			TokenId:          params.TokenId,
			UseTime:          params.UseTimeSeconds,
			IsStream:         params.IsStream,
			Group:            params.Group,
			Ip: func() string {
				if needRecordIP {
					return clientIP
				}
				return ""
			}(),
			RequestId:         requestId,
			UpstreamRequestId: upstreamRequestId,
			Other:             otherStr,
		}
		ensureLogRequestId(log)
		return log
	}
	enqueueLogWriteWithSpill(logWriteKindConsume, func() {
		if !recordIpSettingKnown {
			if settingMap, err := GetUserSetting(userId, false); err == nil && settingMap.RecordIpLog {
				needRecordIp = true
			}
		}
		log := buildLog(needRecordIp)
		if err := createLogWithRetry(logDB, log); err != nil {
			if spillLogWriteToBacklog(logDB, &quotaLogSpillPayload{Kind: logWriteKindConsume, Build: func() *Log { return buildLog(needRecordIp) }}) {
				return
			}
			common.SysLog("failed to record consume log: " + err.Error())
		}
		if common.DataExportEnabled {
			var cacheReadTokens, cacheCreationTokens int
			if params.Other != nil {
				cacheReadTokens, _ = params.Other.public["cache_tokens"].(int)
				// 结算路径已归一化 cache creation 总量；不得再叠加 5m/1h 拆分，
				// 也不得用价格反推 token 数（上游 603a5ceb5 语义）。
				cacheCreationTokens, _ = params.Other.public["cache_write_tokens"].(int)
			}
			gopool.Go(func() {
				LogQuotaData(QuotaDataLogParams{
					UserID:              userId,
					Username:            username,
					ModelName:           params.ModelName,
					Quota:               params.Quota,
					CreatedAt:           createdAt,
					TokenUsed:           params.PromptTokens + params.CompletionTokens,
					CacheReadTokens:     int64(cacheReadTokens),
					CacheCreationTokens: int64(cacheCreationTokens),
					UseGroup:            params.Group,
					TokenID:             params.TokenId,
					ChannelID:           params.ChannelId,
					NodeName:            common.NodeName,
				})
			})
		}
	}, &quotaLogSpillPayload{Kind: logWriteKindConsume, Build: func() *Log { return buildLog(needRecordIp) }})
}

type RecordTaskBillingLogParams struct {
	UserId            int
	LogType           int
	Content           string
	ChannelId         int
	ModelName         string
	Quota             int
	TokenId           int
	Group             string
	Other             *LogOther
	PromptTokens      int
	CompletionTokens  int
	UseTimeSeconds    int
	IsStream          bool
	UpstreamRequestId string
	// RequestId is an optional durable receipt id. Task compensation uses it
	// to make synchronous retries safe after a log insert but before the
	// primary settlement receipt is persisted. It is also used by normal relay
	// compensation, so this helper is not limited to task logs.
	RequestId string
	// NodeName is the node that initiated the task; falls back to the current
	// node when empty. LOCAL-ADAPT: upstream 2035a82ae.
	NodeName string
}

func buildTaskBillingLog(params RecordTaskBillingLogParams) *Log {
	username, _ := GetUsernameById(params.UserId, false)
	tokenName := ""
	if params.TokenId > 0 {
		if token, err := GetTokenById(params.TokenId); err == nil {
			tokenName = token.Name
		}
	}
	return &Log{
		UserId:            params.UserId,
		Username:          username,
		CreatedAt:         common.GetTimestamp(),
		Type:              params.LogType,
		Content:           params.Content,
		PromptTokens:      params.PromptTokens,
		CompletionTokens:  params.CompletionTokens,
		TokenName:         tokenName,
		ModelName:         params.ModelName,
		Quota:             params.Quota,
		ChannelId:         params.ChannelId,
		TokenId:           params.TokenId,
		UseTime:           params.UseTimeSeconds,
		IsStream:          params.IsStream,
		Group:             params.Group,
		RequestId:         strings.TrimSpace(params.RequestId),
		UpstreamRequestId: strings.TrimSpace(params.UpstreamRequestId),
		Other:             params.Other.JSONString(),
	}
}

func recordTaskBillingLogToDB(logDB *gorm.DB, params RecordTaskBillingLogParams) error {
	if logDB == nil {
		return errors.New("log database is not configured")
	}
	log := buildTaskBillingLog(params)
	ensureLogRequestId(log)
	return logDB.Create(log).Error
}

func RecordTaskBillingLog(params RecordTaskBillingLogParams) {
	if params.LogType == LogTypeConsume && !ShouldRecordConsumeLog(params.Group) {
		return
	}
	logDB := LOG_DB
	createdAt := common.GetTimestamp()
	username, _ := GetUsernameById(params.UserId, false)
	nodeName := params.NodeName
	if nodeName == "" {
		nodeName = common.NodeName
	}
	buildSpillLog := func() *Log {
		log := buildTaskBillingLog(params)
		ensureLogRequestId(log)
		return log
	}
	enqueueLogWriteWithSpill(logWriteKindTaskBilling, func() {
		if err := recordTaskBillingLogToDB(logDB, params); err != nil {
			if spillLogWriteToBacklog(logDB, &quotaLogSpillPayload{Kind: logWriteKindTaskBilling, Build: buildSpillLog}) {
				return
			}
			common.SysLog("failed to record task billing log: " + err.Error())
		}
		if params.LogType == LogTypeConsume && common.DataExportEnabled {
			gopool.Go(func() {
				LogQuotaData(QuotaDataLogParams{
					UserID:    params.UserId,
					Username:  username,
					ModelName: params.ModelName,
					Quota:     params.Quota,
					CreatedAt: createdAt,
					UseGroup:  params.Group,
					TokenID:   params.TokenId,
					ChannelID: params.ChannelId,
					NodeName:  nodeName,
				})
			})
		}
	}, &quotaLogSpillPayload{Kind: logWriteKindTaskBilling, Build: buildSpillLog})
}

// RecordTaskBillingLogSync writes a task billing log synchronously and returns
// database errors to the compensation state machine. When RequestId is set,
// an existing row with the same receipt id and type is treated as success so a
// crash after the insert cannot create a duplicate log on retry.
func RecordTaskBillingLogSync(params RecordTaskBillingLogParams) error {
	if params.LogType == LogTypeConsume && !ShouldRecordConsumeLog(params.Group) {
		return nil
	}
	logDB := LOG_DB
	if logDB == nil {
		return errors.New("log database is not configured")
	}
	params.RequestId = strings.TrimSpace(params.RequestId)
	if params.RequestId == "" {
		return recordTaskBillingLogToDB(logDB, params)
	}
	log := buildTaskBillingLog(params)

	return logDB.Transaction(func(tx *gorm.DB) error {
		// Preserve compatibility with logs written before the receipt table was
		// introduced. Only a historical row of the requested type represents a
		// completed receipt; error logs may share the same request ID.
		var existingLog Log
		result := tx.Where("request_id = ? AND type = ?", params.RequestId, params.LogType).
			Limit(1).Find(&existingLog)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected > 0 {
			if existingLog.Type != params.LogType {
				return fmt.Errorf("task billing log receipt %q has log type %d, want %d", params.RequestId, existingLog.Type, params.LogType)
			}
			return ensureTaskBillingLogReceipt(tx, params.RequestId, params.LogType)
		}

		receipt := &TaskBillingLogReceipt{
			ReceiptId: params.RequestId,
			LogType:   params.LogType,
			CreatedAt: common.GetTimestamp(),
		}
		inserted := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(receipt)
		if inserted.Error != nil {
			return inserted.Error
		}
		if inserted.RowsAffected == 0 {
			var existingReceipt TaskBillingLogReceipt
			if err := tx.Where("receipt_id = ?", params.RequestId).First(&existingReceipt).Error; err != nil {
				return err
			}
			if existingReceipt.LogType != params.LogType {
				return fmt.Errorf("task billing log receipt %q has log type %d, want %d", params.RequestId, existingReceipt.LogType, params.LogType)
			}
			var existingLog Log
			result := tx.Where("request_id = ? AND type = ?", params.RequestId, params.LogType).
				Limit(1).Find(&existingLog)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return fmt.Errorf("task billing log receipt %q exists without a log", params.RequestId)
			}
			return nil
		}

		return tx.Create(log).Error
	})
}

func ensureTaskBillingLogReceipt(tx *gorm.DB, receiptID string, logType int) error {
	receipt := &TaskBillingLogReceipt{
		ReceiptId: receiptID,
		LogType:   logType,
		CreatedAt: common.GetTimestamp(),
	}
	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(receipt)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		return nil
	}
	var existing TaskBillingLogReceipt
	if err := tx.Where("receipt_id = ?", receiptID).First(&existing).Error; err != nil {
		return err
	}
	if existing.LogType != logType {
		return fmt.Errorf("task billing log receipt %q has log type %d, want %d", receiptID, existing.LogType, logType)
	}
	return nil
}

// LogFilter is the usage-log search shared by the log list and the log export.
// Username and Channel are administrator filters.
type LogFilter struct {
	Type              int
	StartTimestamp    int64
	EndTimestamp      int64
	ModelName         string
	Username          string
	TokenName         string
	Channel           int
	Group             string
	RequestId         string
	UpstreamRequestId string
}

func (f LogFilter) apply(tx *gorm.DB) (*gorm.DB, error) {
	var err error
	if f.Type != LogTypeUnknown {
		tx = tx.Where("logs.type = ?", f.Type)
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", f.ModelName); err != nil {
		return nil, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.username", f.Username); err != nil {
		return nil, err
	}
	if f.TokenName != "" {
		tx = tx.Where("logs.token_name = ?", f.TokenName)
	}
	if f.RequestId != "" {
		tx = tx.Where("logs.request_id = ?", f.RequestId)
	}
	if f.UpstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", f.UpstreamRequestId)
	}
	if f.StartTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", f.StartTimestamp)
	}
	if f.EndTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", f.EndTimestamp)
	}
	if f.Channel != 0 {
		tx = tx.Where("logs.channel_id = ?", f.Channel)
	}
	if f.Group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", f.Group)
	}
	return tx, nil
}

func GetAllLogs(filter LogFilter, startIdx int, num int) (logs []*Log, total int64, err error) {
	tx, err := filter.apply(LOG_DB)
	if err != nil {
		return nil, 0, err
	}
	err = tx.Model(&Log{}).Count(&total).Error
	if err != nil {
		return nil, 0, err
	}
	order := "logs.created_at desc, logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	err = tx.Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		return nil, 0, err
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		assignDisplayLogIds(logs, startIdx)
	}

	channelIds := types.NewSet[int]()
	for _, log := range logs {
		if log.ChannelId != 0 {
			channelIds.Add(log.ChannelId)
		}
	}

	if channelIds.Len() > 0 {
		var channels []struct {
			Id   int    `gorm:"column:id"`
			Name string `gorm:"column:name"`
		}
		if common.MemoryCacheEnabled {
			// Cache get channel
			for _, channelId := range channelIds.Items() {
				if cacheChannel, err := CacheGetChannel(channelId); err == nil {
					channels = append(channels, struct {
						Id   int    `gorm:"column:id"`
						Name string `gorm:"column:name"`
					}{
						Id:   channelId,
						Name: cacheChannel.Name,
					})
				}
			}
		} else {
			// Bulk query channels from DB
			if err = DB.Table("channels").Select("id, name").Where("id IN ?", channelIds.Items()).Find(&channels).Error; err != nil {
				return logs, total, err
			}
		}
		channelMap := make(map[int]string, len(channels))
		for _, channel := range channels {
			channelMap[channel.Id] = channel.Name
		}
		for i := range logs {
			logs[i].ChannelName = channelMap[logs[i].ChannelId]
		}
	}

	return logs, total, err
}

const logSearchCountLimit = 10000

func GetUserLogs(userId int, filter LogFilter, startIdx int, num int) (logs []*Log, total int64, err error) {
	tx, err := filter.apply(LOG_DB.Where("logs.user_id = ?", userId))
	if err != nil {
		return nil, 0, err
	}
	err = tx.Model(&Log{}).Limit(logSearchCountLimit).Count(&total).Error
	if err != nil {
		common.SysError("failed to count user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}
	order := "logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	err = tx.Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		common.SysError("failed to search user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		assignDisplayLogIds(logs, startIdx)
	}

	formatUserLogs(logs, startIdx)
	return logs, total, err
}

// StreamAllLogs calls fn with each log matching filter, newest first, as an
// administrator with role sees it. Rows are read one at a time, so an export
// never holds the whole result in memory.
func StreamAllLogs(ctx context.Context, filter LogFilter, role int, fn func(*Log) error) error {
	tx, err := filter.apply(LOG_DB.WithContext(ctx))
	if err != nil {
		return err
	}
	visibility := logOtherVisibilityAdmin
	if role >= common.RoleRootUser {
		visibility = logOtherVisibilityRoot
	}
	channelNames := make(map[int]string)
	return streamLogs(tx, "logs.created_at desc, logs.id desc", func(log *Log) error {
		if log.ChannelId != 0 {
			name, ok := channelNames[log.ChannelId]
			if !ok {
				if channel, err := CacheGetChannel(log.ChannelId); err == nil {
					name = channel.Name
				}
				channelNames[log.ChannelId] = name
			}
			log.ChannelName = name
		}
		log.Other = formatLogOtherJSON(log.Other, visibility)
		return fn(log)
	})
}

// StreamUserLogs is StreamAllLogs for one user's own logs, shaped like the
// user log list.
func StreamUserLogs(ctx context.Context, userId int, filter LogFilter, fn func(*Log) error) error {
	tx, err := filter.apply(LOG_DB.WithContext(ctx).Where("logs.user_id = ?", userId))
	if err != nil {
		return err
	}
	count := 0
	return streamLogs(tx, "logs.id desc", func(log *Log) error {
		count++
		log.Id = count
		log.ChannelName = ""
		// LOCAL-ADAPT: 与 formatUserLogs 一致,错误日志内容经清洗器消毒后再导出给日志 owner。
		if log.Type == LogTypeError {
			log.Content = types.SanitizeStoredErrorMessage(log.Content, 0)
		}
		log.Other = formatLogOtherJSON(log.Other, logOtherVisibilityUser)
		return fn(log)
	})
}

func streamLogs(tx *gorm.DB, order string, fn func(*Log) error) error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	rows, err := tx.Model(&Log{}).Order(order).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var log Log
		if err := LOG_DB.ScanRows(rows, &log); err != nil {
			return err
		}
		if err := fn(&log); err != nil {
			return err
		}
	}
	return rows.Err()
}

type Stat struct {
	Quota int `json:"quota"`
	Rpm   int `json:"rpm"`
	Tpm   int `json:"tpm"`
}

// SumUsedQuota sums consume-log quota plus the last-60s RPM/TPM for one filter
// set. A positive userID scopes the query to that user through
// idx_logs_user_usage instead of username: once a single user owns a large share
// of the table, the username lookup costs one clustered-index read per matched
// row (measured 7.1s for a 30-day range on the heaviest production account,
// 0.29s by user_id). The index is pinned only when every remaining filter column
// is part of it, so token/group/channel/model filters keep the optimizer's own
// choice rather than paying a row lookup for a column the index lacks.
func SumUsedQuota(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string, userID int) (stat Stat, err error) {
	table := "logs"
	if userID > 0 && username == "" && tokenName == "" && channel == 0 && group == "" && common.UsingLogDatabase(common.DatabaseTypeMySQL) {
		table = "logs FORCE INDEX(idx_logs_user_usage)"
	}
	tx := LOG_DB.Table(table).Select("COALESCE(sum(quota), 0) quota")

	// 为rpm和tpm创建单独的查询
	rpmTpmQuery := LOG_DB.Table(table).Select("count(*) rpm, COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0) tpm")

	if userID > 0 {
		tx = tx.Where("user_id = ?", userID)
		rpmTpmQuery = rpmTpmQuery.Where("user_id = ?", userID)
	}
	if tx, err = applyExplicitLogTextFilter(tx, "username", username); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "username", username); err != nil {
		return stat, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "token_name", tokenName); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "token_name", tokenName); err != nil {
		return stat, err
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if tx, err = applyExplicitLogTextFilter(tx, "model_name", modelName); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "model_name", modelName); err != nil {
		return stat, err
	}
	if channel != 0 {
		tx = tx.Where("channel_id = ?", channel)
		rpmTpmQuery = rpmTpmQuery.Where("channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where(logGroupCol+" = ?", group)
		rpmTpmQuery = rpmTpmQuery.Where(logGroupCol+" = ?", group)
	}

	tx = tx.Where("type = ?", LogTypeConsume)
	rpmTpmQuery = rpmTpmQuery.Where("type = ?", LogTypeConsume)

	// 只统计最近60秒的rpm和tpm
	rpmTpmQuery = rpmTpmQuery.Where("created_at >= ?", time.Now().Add(-60*time.Second).Unix())

	// 执行查询
	if err := tx.Scan(&stat).Error; err != nil {
		common.SysError("failed to query log stat: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}
	// LOCAL-ADAPT: upstream 8c8c4153d — rpm/tpm 查询只 SELECT rpm,tpm 两列，
	// 直接 Scan(&stat) 会把 stat.Quota 覆盖为零值（GORM 按列名回填缺失列）。
	// 用独立结构体承接后再回填 Rpm/Tpm，保留已查出的 quota 汇总。
	var rateStat struct {
		Rpm int
		Tpm int
	}
	if err := rpmTpmQuery.Scan(&rateStat).Error; err != nil {
		common.SysError("failed to query rpm/tpm stat: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}
	stat.Rpm = rateStat.Rpm
	stat.Tpm = rateStat.Tpm

	return stat, nil
}

func SumUserNetConsumedQuota(userId int, startTimestamp int64, endTimestamp int64) (quota int, err error) {
	tx := LOG_DB.Table("logs").
		Select("COALESCE(SUM(CASE WHEN type = ? THEN quota WHEN type = ? THEN -quota ELSE 0 END), 0)",
			LogTypeConsume,
			LogTypeRefund,
		).
		Where("user_id = ?", userId)

	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at < ?", endTimestamp)
	}

	if err = tx.Scan(&quota).Error; err != nil {
		common.SysError("failed to query user net consumed quota: " + err.Error())
		return 0, errors.New("查询用户消费额度失败")
	}
	if quota < 0 {
		quota = 0
	}
	return quota, nil
}

func SumSiteNetConsumedQuota(startTimestamp int64, endTimestamp int64) (quota int, err error) {
	tx := LOG_DB.Table("logs").
		Select("COALESCE(SUM(CASE WHEN type = ? THEN quota WHEN type = ? THEN -quota ELSE 0 END), 0)",
			LogTypeConsume,
			LogTypeRefund,
		)

	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at < ?", endTimestamp)
	}

	if err = tx.Scan(&quota).Error; err != nil {
		common.SysError("failed to query site net consumed quota: " + err.Error())
		return 0, errors.New("查询全站消费额度失败")
	}
	if quota < 0 {
		quota = 0
	}
	return quota, nil
}

func SumUsedToken(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string) (token int) {
	tx := LOG_DB.Table("logs").Select("COALESCE(SUM(prompt_tokens),0) + COALESCE(SUM(completion_tokens),0)")
	if username != "" {
		tx = tx.Where("username = ?", username)
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if modelName != "" {
		tx = tx.Where("model_name = ?", modelName)
	}
	tx.Where("type = ?", LogTypeConsume).Scan(&token)
	return token
}

// LOCAL-ADAPT: upstream 2035a82ae — 旧版 Raw `SELECT count()` 仅 ClickHouse 语法,
// 在 MySQL/PostgreSQL 上报错;改走 GORM Count 保证三库兼容(COUNT 不受 limit 影响)。
func CountOldLog(ctx context.Context, targetTimestamp int64) (int64, error) {
	var total int64
	if err := LOG_DB.WithContext(ctx).Model(&Log{}).Where("created_at < ?", targetTimestamp).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

// DeleteOldLogBatch 删除一批过期日志,返回本批删除行数(调用方自行循环)。
// LOCAL-ADAPT: upstream 2035a82ae — ClickHouse DELETE 是重 mutation(重写数据 part),
// 逐批 mutation 病理性慢;无论 limit 如何都单条同步删除全部匹配行,计数让调用方的
// 进度循环一轮完成。
func DeleteOldLogBatch(ctx context.Context, targetTimestamp int64, limit int) (int64, error) {
	if limit <= 0 {
		limit = 100
	}
	if nil != ctx.Err() {
		return 0, ctx.Err()
	}

	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		total, err := CountOldLog(ctx, targetTimestamp)
		if err != nil {
			return 0, err
		}
		if total == 0 {
			return 0, nil
		}
		if err := LOG_DB.WithContext(ctx).Exec(
			"ALTER TABLE logs DELETE WHERE created_at < ? SETTINGS mutations_sync = 1",
			targetTimestamp,
		).Error; err != nil {
			return 0, err
		}
		return total, nil
	}

	result := LOG_DB.WithContext(ctx).Where("created_at < ?", targetTimestamp).Limit(limit).Delete(&Log{})
	if nil != result.Error {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}
