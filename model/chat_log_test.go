package model

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
)

func resetChatLogFiltersForTest(t *testing.T) {
	t.Helper()

	originalEnabled := chatLogEnabled
	originalChannelCount := chatLogChannelFilterCount.Load()
	originalGroupCount := chatLogGroupFilterCount.Load()
	var originalChannels []int
	var originalGroups []string
	chatLogChannels.Range(func(key, _ interface{}) bool {
		if id, ok := key.(int); ok {
			originalChannels = append(originalChannels, id)
		}
		chatLogChannels.Delete(key)
		return true
	})
	chatLogGroups.Range(func(key, _ interface{}) bool {
		if group, ok := key.(string); ok {
			originalGroups = append(originalGroups, group)
		}
		chatLogGroups.Delete(key)
		return true
	})
	chatLogChannelFilterCount.Store(0)
	chatLogGroupFilterCount.Store(0)

	t.Cleanup(func() {
		chatLogChannels.Range(func(key, _ interface{}) bool {
			chatLogChannels.Delete(key)
			return true
		})
		chatLogGroups.Range(func(key, _ interface{}) bool {
			chatLogGroups.Delete(key)
			return true
		})
		for _, id := range originalChannels {
			chatLogChannels.Store(id, true)
		}
		for _, group := range originalGroups {
			chatLogGroups.Store(group, true)
		}
		chatLogEnabled = originalEnabled
		chatLogChannelFilterCount.Store(originalChannelCount)
		chatLogGroupFilterCount.Store(originalGroupCount)
	})
}

func fileExistsForTest(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestSanitizeChatLogBodyTruncatesAtUTF8Boundary(t *testing.T) {
	originalMax := chatLogMaxBodySize
	defer func() { chatLogMaxBodySize = originalMax }()

	chatLogMaxBodySize = 17
	body := strings.Repeat("猫", 10)

	got := sanitizeChatLogBody(body)
	if !utf8.ValidString(got) {
		t.Fatalf("sanitizeChatLogBody returned invalid UTF-8: %q", got)
	}
	if !strings.HasSuffix(got, chatLogTruncSuffix) {
		t.Fatalf("sanitizeChatLogBody suffix = %q, want %q", got, chatLogTruncSuffix)
	}
	if len(got) > chatLogMaxBodySize {
		t.Fatalf("sanitizeChatLogBody len = %d, want <= %d", len(got), chatLogMaxBodySize)
	}
}

func TestSanitizeChatLogBodyAllowsZeroLimit(t *testing.T) {
	originalMax := chatLogMaxBodySize
	defer func() { chatLogMaxBodySize = originalMax }()

	chatLogMaxBodySize = 0
	body := strings.Repeat("猫", 100)

	got := sanitizeChatLogBody(body)
	if got != body {
		t.Fatalf("sanitizeChatLogBody changed body when limit disabled")
	}
}

func TestShouldRecordChatLogUsesFilterCounters(t *testing.T) {
	resetChatLogFiltersForTest(t)
	chatLogEnabled = true

	if !ShouldRecordChatLog(10, "default") {
		t.Fatal("enabled chat log with no filters should record all requests")
	}

	SetChatLogChannel(10, true)
	SetChatLogChannel(10, true)
	if chatLogChannelFilterCount.Load() != 1 {
		t.Fatalf("duplicate channel filter changed count: %d", chatLogChannelFilterCount.Load())
	}
	if !ShouldRecordChatLog(10, "default") {
		t.Fatal("matching channel filter should record request")
	}
	if ShouldRecordChatLog(11, "default") {
		t.Fatal("non-matching request should not record while channel filter exists")
	}

	SetChatLogGroup("vip", true)
	if !ShouldRecordChatLog(11, "vip") {
		t.Fatal("matching group filter should record request")
	}

	SetChatLogChannel(10, false)
	if chatLogChannelFilterCount.Load() != 0 {
		t.Fatalf("deleted channel filter left count: %d", chatLogChannelFilterCount.Load())
	}
	if ShouldRecordChatLog(11, "default") {
		t.Fatal("non-matching request should not record while group filter exists")
	}
	SetChatLogGroup("vip", false)
	if !ShouldRecordChatLog(11, "default") {
		t.Fatal("no filters should record all requests again")
	}
}

func TestShouldRecordConsumeLogUsesGroupFilters(t *testing.T) {
	originalEnabled := common.LogConsumeEnabled
	originalGroups := GetConsumeLogGroups()
	t.Cleanup(func() {
		common.LogConsumeEnabled = originalEnabled
		replaceConsumeLogGroups(originalGroups)
	})

	common.LogConsumeEnabled = true
	replaceConsumeLogGroups(nil)
	if !ShouldRecordConsumeLog("default") {
		t.Fatal("enabled consume log with no groups should record all requests")
	}

	replaceConsumeLogGroups([]string{"vip"})
	if !ShouldRecordConsumeLog("vip") {
		t.Fatal("matching consume log group should record request")
	}
	if ShouldRecordConsumeLog("default") {
		t.Fatal("non-matching consume log group should not record request")
	}

	common.LogConsumeEnabled = false
	if ShouldRecordConsumeLog("vip") {
		t.Fatal("disabled consume log should not record even when group matches")
	}
}

func TestRecordChatLogReturnsBeforeBodySanitizationWork(t *testing.T) {
	resetChatLogFiltersForTest(t)
	chatLogEnabled = true

	originalMax := chatLogMaxBodySize
	originalJSONLDir := chatLogJSONLDir
	originalDB := LOG_DB
	t.Cleanup(func() {
		chatLogMaxBodySize = originalMax
		chatLogJSONLDir = originalJSONLDir
		LOG_DB = originalDB
	})

	// Make sanitization non-trivial; RecordChatLog should only enqueue work.
	chatLogMaxBodySize = 128
	chatLogJSONLDir = t.TempDir()
	body := strings.Repeat("猫", 512*1024)
	start := time.Now()
	RecordChatLog(ChatLogParams{
		Group:        "default",
		RequestBody:  body,
		ResponseBody: body,
	})
	elapsed := time.Since(start)
	if elapsed > 500*time.Millisecond {
		t.Fatalf("RecordChatLog took %s, want under 500ms", elapsed)
	}
	if !WaitLogWritesForTest(time.Second) {
		t.Fatal("chat log write did not finish")
	}
}

func TestRecordChatLogCapturesJSONLDirWhenEnqueued(t *testing.T) {
	resetChatLogFiltersForTest(t)
	chatLogEnabled = true

	originalJSONLDir := chatLogJSONLDir
	t.Cleanup(func() {
		chatLogJSONLDir = originalJSONLDir
	})

	firstDir := t.TempDir()
	secondDir := t.TempDir()
	chatLogJSONLDir = firstDir

	RecordChatLog(ChatLogParams{
		Group:       "default",
		RequestBody: "request",
	})
	chatLogJSONLDir = secondDir

	if !WaitLogWritesForTest(time.Second) {
		t.Fatal("chat log write did not finish")
	}

	filename := "chat_" + time.Now().Format("2006-01-02") + ".jsonl"
	if !fileExistsForTest(filepath.Join(firstDir, filename)) {
		t.Fatal("chat log was not written to the directory captured at enqueue time")
	}
	if fileExistsForTest(filepath.Join(secondDir, filename)) {
		t.Fatal("chat log was written to the later global directory")
	}
}

func TestEnqueueLogWriteOverflowWaitsAsynchronously(t *testing.T) {
	originalQueue := logWriteQueue
	originalOnce := logWriteQueueOnce
	originalPending := logWritePending.Load()
	originalOverflowSlots := logWriteOverflowSlots
	originalOverflow := logWriteOverflowCount.Load()
	originalReport := lastLogWriteOverflowReport.Load()
	t.Cleanup(func() {
		logWriteQueue = originalQueue
		logWriteQueueOnce = originalOnce
		logWritePending.Store(originalPending)
		logWriteOverflowSlots = originalOverflowSlots
		logWriteOverflowCount.Store(originalOverflow)
		lastLogWriteOverflowReport.Store(originalReport)
	})

	logWriteQueue = make(chan func(), 1)
	logWriteOverflowSlots = make(chan struct{}, 1)
	logWriteQueueOnce = &sync.Once{}
	logWriteQueueOnce.Do(func() {})
	logWriteQueue <- func() {}

	enqueued := make(chan struct{})
	start := time.Now()
	ok := enqueueLogWrite("test", func() {
		close(enqueued)
	})
	elapsed := time.Since(start)

	if !ok {
		t.Fatal("overflow log write should be accepted, not dropped")
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("enqueueLogWrite overflow took %s, want under 500ms", elapsed)
	}

	first := <-logWriteQueue
	first()

	select {
	case queuedJob := <-logWriteQueue:
		queuedJob()
	case <-time.After(time.Second):
		t.Fatal("overflow log write was not queued after capacity became available")
	}

	select {
	case <-enqueued:
	case <-time.After(time.Second):
		t.Fatal("overflow log write job did not run")
	}
}

func TestEnqueueLogWriteOverflowAppliesBackpressureAfterWaiterLimit(t *testing.T) {
	originalQueue := logWriteQueue
	originalOnce := logWriteQueueOnce
	originalPending := logWritePending.Load()
	originalOverflowSlots := logWriteOverflowSlots
	originalOverflow := logWriteOverflowCount.Load()
	originalReport := lastLogWriteOverflowReport.Load()
	t.Cleanup(func() {
		logWriteQueue = originalQueue
		logWriteQueueOnce = originalOnce
		logWritePending.Store(originalPending)
		logWriteOverflowSlots = originalOverflowSlots
		logWriteOverflowCount.Store(originalOverflow)
		lastLogWriteOverflowReport.Store(originalReport)
	})

	logWriteQueue = make(chan func(), 1)
	logWriteOverflowSlots = make(chan struct{}, 1)
	logWriteQueueOnce = &sync.Once{}
	logWriteQueueOnce.Do(func() {})
	logWriteQueue <- func() {}

	firstReturned := make(chan struct{})
	go func() {
		enqueueLogWrite("first-overflow", func() {})
		close(firstReturned)
	}()

	select {
	case <-firstReturned:
	case <-time.After(time.Second):
		t.Fatal("first overflow should return after taking the bounded async waiter slot")
	}

	secondReturned := make(chan struct{})
	go func() {
		enqueueLogWrite("second-overflow", func() {})
		close(secondReturned)
	}()

	select {
	case <-secondReturned:
		t.Fatal("second overflow returned while queue and async waiter slots were full")
	case <-time.After(50 * time.Millisecond):
	}

	(<-logWriteQueue)()
	(<-logWriteQueue)()

	select {
	case <-secondReturned:
	case <-time.After(time.Second):
		t.Fatal("second overflow did not return after queue capacity became available")
	}
}
