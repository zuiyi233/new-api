package model

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// installLogWriteQueuesForTest swaps both queues, the waiter slots, the
// overflow counters and the retry/backlog globals so tests can drive the
// queue machinery deterministically without sleeping.
func installLogWriteQueuesForTest(t *testing.T, queueSize int, priorityQueueSize int, waiterLimit int) (queue chan func(), priorityQueue chan func()) {
	t.Helper()
	originalQueue := logWriteQueue
	originalPrimary := logWritePrimaryQueue
	originalPriority := logWritePriorityQueue
	originalOnce := logWriteQueueOnce
	originalPending := logWritePending.Load()
	originalOverflowSlots := logWriteOverflowSlots
	originalOverflow := logWriteOverflowCount.Load()
	originalReport := lastLogWriteOverflowReport.Load()
	originalNotify := logWriteBacklogNotify
	originalLastDrain := logWriteBacklogLastDrain.Load()
	queue = make(chan func(), queueSize)
	priorityQueue = make(chan func(), priorityQueueSize)
	logWriteQueue = queue
	logWritePrimaryQueue = queue
	logWritePriorityQueue = priorityQueue
	logWriteOverflowSlots = make(chan struct{}, waiterLimit)
	logWriteBacklogNotify = make(chan struct{}, 1)
	logWriteQueueOnce = &sync.Once{}
	logWriteQueueOnce.Do(func() {})
	t.Cleanup(func() {
		logWriteQueue = originalQueue
		logWritePrimaryQueue = originalPrimary
		logWritePriorityQueue = originalPriority
		logWriteQueueOnce = originalOnce
		logWritePending.Store(originalPending)
		logWriteOverflowSlots = originalOverflowSlots
		logWriteOverflowCount.Store(originalOverflow)
		lastLogWriteOverflowReport.Store(originalReport)
		logWriteBacklogNotify = originalNotify
		logWriteBacklogLastDrain.Store(originalLastDrain)
	})
	return queue, priorityQueue
}

func resetLogWriteMetricsForTest(t *testing.T) {
	t.Helper()
	origEnqueued := logWriteMetricsCounters.Enqueued.Load()
	origDequeued := logWriteMetricsCounters.Dequeued.Load()
	origProcessed := logWriteMetricsCounters.Processed.Load()
	origFailed := logWriteMetricsCounters.Failed.Load()
	origRetried := logWriteMetricsCounters.Retried.Load()
	origOverflow := logWriteMetricsCounters.Overflow.Load()
	origSpilled := logWriteMetricsCounters.Spilled.Load()
	origRecovered := logWriteMetricsCounters.Recovered.Load()
	origClaimLost := logWriteMetricsCounters.ClaimLost.Load()
	logWriteMetricsCounters.Enqueued.Store(0)
	logWriteMetricsCounters.Dequeued.Store(0)
	logWriteMetricsCounters.Processed.Store(0)
	logWriteMetricsCounters.Failed.Store(0)
	logWriteMetricsCounters.Retried.Store(0)
	logWriteMetricsCounters.Overflow.Store(0)
	logWriteMetricsCounters.Spilled.Store(0)
	logWriteMetricsCounters.Recovered.Store(0)
	logWriteMetricsCounters.ClaimLost.Store(0)
	t.Cleanup(func() {
		logWriteMetricsCounters.Enqueued.Store(origEnqueued)
		logWriteMetricsCounters.Dequeued.Store(origDequeued)
		logWriteMetricsCounters.Processed.Store(origProcessed)
		logWriteMetricsCounters.Failed.Store(origFailed)
		logWriteMetricsCounters.Retried.Store(origRetried)
		logWriteMetricsCounters.Overflow.Store(origOverflow)
		logWriteMetricsCounters.Spilled.Store(origSpilled)
		logWriteMetricsCounters.Recovered.Store(origRecovered)
		logWriteMetricsCounters.ClaimLost.Store(origClaimLost)
	})
}

func resetLogWriteBacklogForTest(t *testing.T) {
	t.Helper()
	originalOnce := logWriteBacklogTableOnce
	originalReady := logWriteBacklogTableReady.Load()
	logWriteBacklogTableOnce = &sync.Once{}
	logWriteBacklogTableReady.Store(false)
	t.Cleanup(func() {
		logWriteBacklogTableOnce = originalOnce
		logWriteBacklogTableReady.Store(originalReady)
	})
}

func resetLogWriteRetryPolicyForTest(t *testing.T, policy *logWriteRetryPolicy) {
	t.Helper()
	logWriteRetryPolicyMu.Lock()
	defer logWriteRetryPolicyMu.Unlock()
	original := logWriteRetryPolicyConfig
	logWriteRetryPolicyConfig = policy
	t.Cleanup(func() {
		logWriteRetryPolicyMu.Lock()
		defer logWriteRetryPolicyMu.Unlock()
		logWriteRetryPolicyConfig = original
	})
}

func TestLogWritePriorityQueueDequeuesQuotaFirst(t *testing.T) {
	queue, priorityQueue := installLogWriteQueuesForTest(t, 1, 1, 1)
	resetLogWriteMetricsForTest(t)
	resetLogWriteBacklogForTest(t)

	var mu sync.Mutex
	var executed []string
	done := make(chan struct{})
	record := func(kind string) func() {
		return func() {
			mu.Lock()
			executed = append(executed, kind)
			complete := len(executed) == 2
			mu.Unlock()
			if complete {
				close(done)
			}
		}
	}

	// Ordinary log is queued first, quota log second; the worker must still
	// serve the quota job strictly before the ordinary one.
	require.True(t, enqueueLogWrite("chat", record("chat")))
	require.True(t, enqueueLogWrite("consume", record("consume")))
	require.Len(t, queue, 1)
	require.Len(t, priorityQueue, 1)

	go logWriteWorkerLoop()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not drain both queues")
	}
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []string{"consume", "chat"}, executed, "quota log must be dequeued before the ordinary log")

	snapshot := LogWriteMetricsSnapshot()
	assert.Equal(t, int64(2), snapshot.Enqueued)
	assert.Equal(t, int64(2), snapshot.Dequeued)
}

func TestLogWriteBacklogSpillAndRecover(t *testing.T) {
	_, _ = installLogWriteQueuesForTest(t, 1, 1, 0)
	resetLogWriteMetricsForTest(t)
	resetLogWriteBacklogForTest(t)

	originalLogDB := LOG_DB
	t.Cleanup(func() { LOG_DB = originalLogDB })

	logDB := newLogTestDB(t)
	require.NoError(t, logDB.AutoMigrate(&LogWriteBacklog{}))
	LOG_DB = logDB

	// Fill both queues so the quota enqueue must take the spill path.
	require.True(t, enqueueLogWrite("chat", func() {}))
	require.True(t, enqueueLogWrite("consume", func() {}))

	enqueued := make(chan struct{})
	start := time.Now()
	go func() {
		ok := enqueueLogWriteWithSpill("consume", func() {}, &quotaLogSpillPayload{Kind: "consume", Build: func() *Log {
			return &Log{UserId: 42, Type: LogTypeConsume, Content: "spilled-consume"}
		}})
		if ok {
			close(enqueued)
		}
	}()
	select {
	case <-enqueued:
	case <-time.After(time.Second):
		t.Fatal("spilled quota log enqueue blocked instead of persisting")
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("spilled enqueue took %s, want under 500ms", elapsed)
	}

	var backlogCount int64
	require.NoError(t, LOG_DB.Model(&LogWriteBacklog{}).Count(&backlogCount).Error)
	assert.Equal(t, int64(1), backlogCount, "quota log must be persisted to the backlog on overflow")

	go logWriteWorkerLoop()

	// The worker must serve the queued jobs and recover the spilled row into
	// the main log table.
	deadline := time.Now().Add(2 * time.Second)
	for {
		var logCount int64
		require.NoError(t, LOG_DB.Model(&Log{}).Where("user_id = ?", 42).Count(&logCount).Error)
		if logCount == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not recover the spilled quota log")
		}
		time.Sleep(5 * time.Millisecond)
	}

	var logs []Log
	require.NoError(t, LOG_DB.Where("user_id = ?", 42).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Equal(t, "spilled-consume", logs[0].Content)
	require.NoError(t, LOG_DB.Model(&LogWriteBacklog{}).Count(&backlogCount).Error)
	assert.Equal(t, int64(0), backlogCount, "recovered backlog row must be deleted")

	snapshot := LogWriteMetricsSnapshot()
	assert.Equal(t, int64(1), snapshot.Spilled)
	assert.Equal(t, int64(1), snapshot.Recovered)
	assert.Equal(t, int64(1), snapshot.Processed)
}

func TestLogWriteRetryBackoffWithFakeClock(t *testing.T) {
	resetLogWriteMetricsForTest(t)

	// A database whose log table was dropped: every Create fails.
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Log{}))
	require.NoError(t, db.Migrator().DropTable(&Log{}))

	fakeNow := time.Unix(1_000_000, 0)
	var sleeps []time.Duration
	resetLogWriteRetryPolicyForTest(t, &logWriteRetryPolicy{
		MaxAttempts: 3,
		BaseBackoff: 10 * time.Millisecond,
		Now:         func() time.Time { return fakeNow },
		Sleep:       func(d time.Duration) { sleeps = append(sleeps, d) },
	})

	err = createLogWithRetry(db, &Log{UserId: 1, Type: LogTypeConsume})
	require.Error(t, err, "retry-exhausted write must surface the error")
	assert.Equal(t, []time.Duration{10 * time.Millisecond, 20 * time.Millisecond}, sleeps,
		"backoff must double per retry")

	snapshot := LogWriteMetricsSnapshot()
	assert.Equal(t, int64(2), snapshot.Retried)
	assert.Equal(t, int64(1), snapshot.Failed)
	assert.Equal(t, int64(0), snapshot.Processed)

	// A healthy write records success without retries.
	healthyDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, healthyDB.AutoMigrate(&Log{}))
	require.NoError(t, createLogWithRetry(healthyDB, &Log{UserId: 1, Type: LogTypeConsume}))
	snapshot = LogWriteMetricsSnapshot()
	assert.Equal(t, int64(1), snapshot.Processed)
	assert.Equal(t, int64(1), snapshot.Failed)
}

func TestLogWriteMetricsCounters(t *testing.T) {
	_, priorityQueue := installLogWriteQueuesForTest(t, 1, 1, 1)
	resetLogWriteMetricsForTest(t)
	resetLogWriteBacklogForTest(t)

	originalLogDB := LOG_DB
	t.Cleanup(func() { LOG_DB = originalLogDB })
	logDB := newLogTestDB(t)
	require.NoError(t, logDB.AutoMigrate(&LogWriteBacklog{}))
	LOG_DB = logDB

	// Two ordinary jobs go to the main queue.
	require.True(t, enqueueLogWrite("chat", func() {}))
	require.True(t, enqueueLogWrite("chat", func() {}))
	// Two quota jobs: one queued, one spilled (queues are full).
	require.True(t, enqueueLogWrite("consume", func() {}))
	require.True(t, enqueueLogWriteWithSpill("consume", func() {}, &quotaLogSpillPayload{
		Kind: "consume",
		Build: func() *Log {
			return &Log{UserId: 7, Type: LogTypeConsume}
		},
	}))
	require.Len(t, priorityQueue, 1)
	var backlogCount int64
	require.NoError(t, LOG_DB.Model(&LogWriteBacklog{}).Count(&backlogCount).Error)
	assert.Equal(t, int64(1), backlogCount)

	go logWriteWorkerLoop()

	deadline := time.Now().Add(2 * time.Second)
	for {
		var logCount int64
		require.NoError(t, LOG_DB.Model(&Log{}).Where("user_id = ?", 7).Count(&logCount).Error)
		if logCount == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not recover the spilled log")
		}
		time.Sleep(5 * time.Millisecond)
	}

	var logs []Log
	require.NoError(t, LOG_DB.Where("user_id = ?", 7).Find(&logs).Error)
	require.Len(t, logs, 1)

	snapshot := LogWriteMetricsSnapshot()
	assert.Equal(t, int64(4), snapshot.Enqueued, "enqueued counts queued and spilled jobs")
	assert.Equal(t, int64(3), snapshot.Dequeued, "spilled job never touches the in-memory queue")
	assert.Equal(t, int64(1), snapshot.Processed, "only the recovered backlog row hits the database")
	assert.Equal(t, int64(1), snapshot.Spilled)
	assert.Equal(t, int64(1), snapshot.Recovered)
	assert.Equal(t, uint64(2), snapshot.Overflow, "one chat overflow (async waiter) and one quota overflow (spill)")
}

func TestLogWriteBacklogCorruptRowIsDropped(t *testing.T) {
	_, _ = installLogWriteQueuesForTest(t, 1, 1, 0)
	resetLogWriteMetricsForTest(t)
	resetLogWriteBacklogForTest(t)

	originalLogDB := LOG_DB
	t.Cleanup(func() { LOG_DB = originalLogDB })
	logDB := newLogTestDB(t)
	require.NoError(t, logDB.AutoMigrate(&LogWriteBacklog{}))
	LOG_DB = logDB
	// Simulate a previously enabled spill path: the backlog table exists and
	// the readiness flag is set as it would be after the first spill.
	logWriteBacklogTableReady.Store(true)
	// The idle drain loop is throttled via logWriteBacklogLastDrain; clear any
	// timestamp left by an earlier test so the first non-forced drain runs.
	logWriteBacklogLastDrain.Store(0)

	require.NoError(t, logDB.Create(&LogWriteBacklog{
		Kind:      "consume",
		Payload:   "{not-json",
		CreatedAt: common.GetTimestamp(),
	}).Error)

	go logWriteWorkerLoop()

	deadline := time.Now().Add(2 * time.Second)
	for {
		var backlogCount int64
		require.NoError(t, LOG_DB.Model(&LogWriteBacklog{}).Count(&backlogCount).Error)
		if backlogCount == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not drop the corrupt backlog row")
		}
		time.Sleep(5 * time.Millisecond)
	}

	var backlogCount int64
	require.NoError(t, LOG_DB.Model(&LogWriteBacklog{}).Count(&backlogCount).Error)
	assert.Equal(t, int64(0), backlogCount, "corrupt backlog row must be dropped, not looped")
}

// seedBacklogRowForTest inserts one valid quota backlog row into logDB and
// returns its decoded payload for assertion.
func seedBacklogRowForTest(t *testing.T, logDB *gorm.DB, userID int, content string) {
	t.Helper()
	payload, err := common.Marshal(&Log{UserId: userID, Type: LogTypeConsume, Content: content})
	require.NoError(t, err)
	require.NoError(t, logDB.Create(&LogWriteBacklog{
		Kind:      "consume",
		Payload:   string(payload),
		CreatedAt: common.GetTimestamp(),
	}).Error)
}

func TestLogWriteBacklogRecoveredAfterRestartWithoutNewSpill(t *testing.T) {
	_, _ = installLogWriteQueuesForTest(t, 1, 1, 0)
	resetLogWriteMetricsForTest(t)
	resetLogWriteBacklogForTest(t)

	originalLogDB := LOG_DB
	t.Cleanup(func() { LOG_DB = originalLogDB })
	logDB := newLogTestDB(t)
	require.NoError(t, logDB.AutoMigrate(&LogWriteBacklog{}))
	LOG_DB = logDB

	// Simulate the state left by a previous process: the backlog table exists
	// with rows, but this process has not spilled yet, so the readiness flag
	// is still false.
	seedBacklogRowForTest(t, logDB, 42, "left-over")
	require.False(t, logWriteBacklogTableReady.Load())

	// The first drain attempt must ensure the table and recover the row
	// without any fresh spill.
	maybeDrainLogWriteBacklog(true)

	var logs []Log
	require.NoError(t, LOG_DB.Where("user_id = ?", 42).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Equal(t, "left-over", logs[0].Content)
	var backlogCount int64
	require.NoError(t, LOG_DB.Model(&LogWriteBacklog{}).Count(&backlogCount).Error)
	assert.Equal(t, int64(0), backlogCount, "recovered backlog row must be cleared")

	snapshot := LogWriteMetricsSnapshot()
	assert.Equal(t, int64(0), snapshot.Spilled, "recovery must not require a new spill")
	assert.Equal(t, int64(1), snapshot.Recovered)
	assert.Equal(t, int64(1), snapshot.Processed)
	assert.Equal(t, int64(0), snapshot.Failed)
}

func TestLogWriteBacklogTableEnsuredOnQueueInit(t *testing.T) {
	_, _ = installLogWriteQueuesForTest(t, 1, 1, 0)
	resetLogWriteBacklogForTest(t)

	originalLogDB := LOG_DB
	t.Cleanup(func() { LOG_DB = originalLogDB })
	logDB := newLogTestDB(t)
	require.NoError(t, logDB.AutoMigrate(&LogWriteBacklog{}))
	LOG_DB = logDB
	require.False(t, logWriteBacklogTableReady.Load())

	initLogWriteQueue()

	require.True(t, logWriteBacklogTableReady.Load(),
		"queue init must ensure the backlog table so restart recovery works")
}

func TestLogWriteBacklogDrainTransactionAtomicOnDeleteFailure(t *testing.T) {
	_, _ = installLogWriteQueuesForTest(t, 1, 1, 0)
	resetLogWriteMetricsForTest(t)
	resetLogWriteBacklogForTest(t)
	resetLogWriteRetryPolicyForTest(t, &logWriteRetryPolicy{
		MaxAttempts: 1,
		BaseBackoff: 10 * time.Millisecond,
		Now:         func() time.Time { return time.Unix(1_000_000, 0) },
		Sleep:       func(time.Duration) {},
	})

	originalLogDB := LOG_DB
	t.Cleanup(func() { LOG_DB = originalLogDB })
	logDB := newLogTestDB(t)
	require.NoError(t, logDB.AutoMigrate(&LogWriteBacklog{}))
	// Every backlog delete fails inside the drain transaction.
	logDB.Callback().Delete().Before("gorm:delete").Register("test:block-backlog-delete", func(db *gorm.DB) {
		if _, ok := db.Statement.Dest.(*LogWriteBacklog); ok {
			db.AddError(errors.New("injected: backlog delete failure"))
		}
	})
	LOG_DB = logDB
	seedBacklogRowForTest(t, logDB, 7, "atomic")
	logWriteBacklogTableReady.Store(true)

	maybeDrainLogWriteBacklog(true)

	var logs []Log
	require.NoError(t, LOG_DB.Where("user_id = ?", 7).Find(&logs).Error)
	assert.Empty(t, logs, "the failed transaction must roll back the log insert")
	var backlogCount int64
	require.NoError(t, LOG_DB.Model(&LogWriteBacklog{}).Count(&backlogCount).Error)
	assert.Equal(t, int64(1), backlogCount, "the backlog row must survive for retry")

	snapshot := LogWriteMetricsSnapshot()
	assert.Equal(t, int64(1), snapshot.Failed)
	assert.Equal(t, int64(0), snapshot.Recovered)
	assert.Equal(t, int64(0), snapshot.Processed)
	assert.Equal(t, int64(0), snapshot.Retried)
}

func TestLogWriteBacklogDrainRetryConvergesAfterTransientDeleteFailure(t *testing.T) {
	_, _ = installLogWriteQueuesForTest(t, 1, 1, 0)
	resetLogWriteMetricsForTest(t)
	resetLogWriteBacklogForTest(t)
	var sleeps []time.Duration
	resetLogWriteRetryPolicyForTest(t, &logWriteRetryPolicy{
		MaxAttempts: 2,
		BaseBackoff: 10 * time.Millisecond,
		Now:         func() time.Time { return time.Unix(1_000_000, 0) },
		Sleep:       func(d time.Duration) { sleeps = append(sleeps, d) },
	})

	originalLogDB := LOG_DB
	t.Cleanup(func() { LOG_DB = originalLogDB })
	logDB := newLogTestDB(t)
	require.NoError(t, logDB.AutoMigrate(&LogWriteBacklog{}))
	// The first backlog delete fails, the retried transaction succeeds.
	blockedDeletes := 0
	logDB.Callback().Delete().Before("gorm:delete").Register("test:flaky-backlog-delete", func(db *gorm.DB) {
		if _, ok := db.Statement.Dest.(*LogWriteBacklog); ok && blockedDeletes == 0 {
			blockedDeletes++
			db.AddError(errors.New("injected: transient backlog delete failure"))
		}
	})
	LOG_DB = logDB
	seedBacklogRowForTest(t, logDB, 8, "converged")
	logWriteBacklogTableReady.Store(true)

	maybeDrainLogWriteBacklog(true)

	var logs []Log
	require.NoError(t, LOG_DB.Where("user_id = ?", 8).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Equal(t, "converged", logs[0].Content)
	var backlogCount int64
	require.NoError(t, LOG_DB.Model(&LogWriteBacklog{}).Count(&backlogCount).Error)
	assert.Equal(t, int64(0), backlogCount)
	assert.Equal(t, []time.Duration{10 * time.Millisecond}, sleeps, "one retry with the base backoff")

	snapshot := LogWriteMetricsSnapshot()
	assert.Equal(t, int64(1), snapshot.Retried)
	assert.Equal(t, int64(1), snapshot.Processed)
	assert.Equal(t, int64(1), snapshot.Recovered)
	assert.Equal(t, int64(0), snapshot.Failed)
	assert.Equal(t, int64(0), snapshot.Spilled)
}

// runConcurrentDrainsForTest launches n goroutines that all call
// maybeDrainLogWriteBacklog(true) at the same barrier and waits for all of
// them. force=true skips the 1s throttle and the injected retry policy never
// sleeps, so the whole call is synchronous and deterministic.
func runConcurrentDrainsForTest(t *testing.T, n int) {
	t.Helper()
	barrier := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-barrier
			maybeDrainLogWriteBacklog(true)
		}()
	}
	close(barrier)
	wg.Wait()
}

func TestLogWriteBacklogDualWorkerDrainProducesSingleLog(t *testing.T) {
	_, _ = installLogWriteQueuesForTest(t, 1, 1, 0)
	resetLogWriteMetricsForTest(t)
	resetLogWriteBacklogForTest(t)
	resetLogWriteRetryPolicyForTest(t, &logWriteRetryPolicy{
		MaxAttempts: 2,
		BaseBackoff: 10 * time.Millisecond,
		Now:         func() time.Time { return time.Unix(1_000_000, 0) },
		Sleep:       func(time.Duration) {},
	})

	originalLogDB := LOG_DB
	t.Cleanup(func() { LOG_DB = originalLogDB })
	logDB := newLogTestDB(t)
	require.NoError(t, logDB.AutoMigrate(&LogWriteBacklog{}))
	LOG_DB = logDB
	logWriteBacklogTableReady.Store(true)
	seedBacklogRowForTest(t, logDB, 42, "dual-worker")

	runConcurrentDrainsForTest(t, 2)

	var logs []Log
	require.NoError(t, LOG_DB.Where("user_id = ?", 42).Find(&logs).Error)
	require.Len(t, logs, 1, "two workers racing the same backlog row must produce exactly one log")
	assert.Equal(t, "dual-worker", logs[0].Content)
	var backlogCount int64
	require.NoError(t, LOG_DB.Model(&LogWriteBacklog{}).Count(&backlogCount).Error)
	assert.Zero(t, backlogCount, "the backlog row must be deleted exactly once")

	snapshot := LogWriteMetricsSnapshot()
	assert.Equal(t, int64(1), snapshot.Recovered)
	assert.Equal(t, int64(1), snapshot.Processed)
	assert.Equal(t, int64(0), snapshot.Failed)
	assert.Equal(t, int64(0), snapshot.Retried)
}

func TestLogWriteBacklogStaleWorkerDrainIsSkippedNotFailed(t *testing.T) {
	_, _ = installLogWriteQueuesForTest(t, 1, 1, 0)
	resetLogWriteMetricsForTest(t)
	resetLogWriteBacklogForTest(t)
	resetLogWriteRetryPolicyForTest(t, &logWriteRetryPolicy{
		MaxAttempts: 3,
		BaseBackoff: 10 * time.Millisecond,
		Now:         func() time.Time { return time.Unix(1_000_000, 0) },
		Sleep:       func(time.Duration) {},
	})

	originalLogDB := LOG_DB
	t.Cleanup(func() { LOG_DB = originalLogDB })
	logDB := newLogTestDB(t)
	require.NoError(t, logDB.AutoMigrate(&LogWriteBacklog{}))
	LOG_DB = logDB
	logWriteBacklogTableReady.Store(true)

	payload, err := common.Marshal(&Log{UserId: 7, Type: LogTypeConsume, Content: "claimed-once"})
	require.NoError(t, err)
	stale := &LogWriteBacklog{Id: 1, Kind: "consume", Payload: string(payload)}
	require.NoError(t, logDB.Create(stale).Error)

	// The first worker recovers the row through the drain loop.
	maybeDrainLogWriteBacklog(true)

	// A second worker holding the same row's old in-memory copy (the row is
	// already deleted) must give up safely, not fail.
	var second Log
	require.NoError(t, common.UnmarshalJsonStr(stale.Payload, &second))
	require.ErrorIs(t, createLogAndDeleteBacklogWithRetry(logDB, &second, stale), errLogWriteBacklogClaimLost)

	var logs []Log
	require.NoError(t, LOG_DB.Where("user_id = ?", 7).Find(&logs).Error)
	require.Len(t, logs, 1)
	snapshot := LogWriteMetricsSnapshot()
	assert.Equal(t, int64(1), snapshot.Processed)
	assert.Equal(t, int64(1), snapshot.Recovered)
	assert.Equal(t, int64(1), snapshot.ClaimLost)
	assert.Zero(t, snapshot.Failed, "a claim lost is a normal contention outcome, not a failure")
	assert.Zero(t, snapshot.Retried)
}

func TestLogWriteBacklogMultiWorkerDrainConverges(t *testing.T) {
	_, _ = installLogWriteQueuesForTest(t, 1, 1, 0)
	resetLogWriteMetricsForTest(t)
	resetLogWriteBacklogForTest(t)
	resetLogWriteRetryPolicyForTest(t, &logWriteRetryPolicy{
		MaxAttempts: 2,
		BaseBackoff: 10 * time.Millisecond,
		Now:         func() time.Time { return time.Unix(1_000_000, 0) },
		Sleep:       func(time.Duration) {},
	})

	originalLogDB := LOG_DB
	t.Cleanup(func() { LOG_DB = originalLogDB })
	logDB := newLogTestDB(t)
	require.NoError(t, logDB.AutoMigrate(&LogWriteBacklog{}))
	LOG_DB = logDB
	logWriteBacklogTableReady.Store(true)
	for userID := 100; userID < 104; userID++ {
		seedBacklogRowForTest(t, logDB, userID, fmt.Sprintf("row-%d", userID))
	}

	runConcurrentDrainsForTest(t, 4)

	var logCount int64
	require.NoError(t, LOG_DB.Model(&Log{}).Where("user_id >= ? AND user_id < ?", 100, 104).Count(&logCount).Error)
	require.Equal(t, int64(4), logCount, "each backlog row must be recovered exactly once")
	var backlogCount int64
	require.NoError(t, LOG_DB.Model(&LogWriteBacklog{}).Count(&backlogCount).Error)
	assert.Zero(t, backlogCount, "all workers must converge to an empty backlog")

	snapshot := LogWriteMetricsSnapshot()
	assert.Equal(t, int64(4), snapshot.Recovered)
	assert.Equal(t, int64(4), snapshot.Processed)
	assert.Zero(t, snapshot.Failed)
	assert.Zero(t, snapshot.Retried)
}

func TestLogWriteBacklogDualWorkerRetryWithContention(t *testing.T) {
	_, _ = installLogWriteQueuesForTest(t, 1, 1, 0)
	resetLogWriteMetricsForTest(t)
	resetLogWriteBacklogForTest(t)
	var sleeps []time.Duration
	resetLogWriteRetryPolicyForTest(t, &logWriteRetryPolicy{
		MaxAttempts: 2,
		BaseBackoff: 10 * time.Millisecond,
		Now:         func() time.Time { return time.Unix(1_000_000, 0) },
		Sleep:       func(d time.Duration) { sleeps = append(sleeps, d) },
	})

	originalLogDB := LOG_DB
	t.Cleanup(func() { LOG_DB = originalLogDB })
	logDB := newLogTestDB(t)
	require.NoError(t, logDB.AutoMigrate(&LogWriteBacklog{}))
	// Exactly one backlog delete fails across both workers; the retried
	// delete succeeds and the loser is then decided by the claim.
	var failOnce atomic.Bool
	failOnce.Store(true)
	logDB.Callback().Delete().Before("gorm:delete").Register("test:flaky-backlog-delete", func(db *gorm.DB) {
		if _, ok := db.Statement.Dest.(*LogWriteBacklog); ok && failOnce.CompareAndSwap(true, false) {
			db.AddError(errors.New("injected: transient backlog delete failure"))
		}
	})
	LOG_DB = logDB
	logWriteBacklogTableReady.Store(true)
	seedBacklogRowForTest(t, logDB, 8, "contended")

	runConcurrentDrainsForTest(t, 2)

	var logs []Log
	require.NoError(t, LOG_DB.Where("user_id = ?", 8).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Equal(t, "contended", logs[0].Content)
	var backlogCount int64
	require.NoError(t, LOG_DB.Model(&LogWriteBacklog{}).Count(&backlogCount).Error)
	assert.Zero(t, backlogCount)
	assert.Equal(t, []time.Duration{10 * time.Millisecond}, sleeps, "one retry with the base backoff")

	snapshot := LogWriteMetricsSnapshot()
	assert.Equal(t, int64(1), snapshot.Retried)
	assert.Equal(t, int64(1), snapshot.Processed)
	assert.Equal(t, int64(1), snapshot.Recovered)
	assert.Zero(t, snapshot.Failed)
}
