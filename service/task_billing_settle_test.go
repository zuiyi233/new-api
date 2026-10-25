package service

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func getUserUsedQuota(t *testing.T, id int) int {
	t.Helper()
	var user model.User
	require.NoError(t, model.DB.Select("used_quota").Where("id = ?", id).First(&user).Error)
	return user.UsedQuota
}

// Uses package TestMain DB (task_billing_test.go). Do not replace model.DB here.

func TestMarkTaskBillingSettleOutcome_SuccessMarksFinalizing(t *testing.T) {
	truncate(t)

	task := &model.Task{
		TaskID:    "task_ok",
		UserId:    1,
		Quota:     100,
		Status:    model.TaskStatusSubmitted,
		CreatedAt: time.Now().Unix(),
	}
	require.NoError(t, task.Insert())

	// A successful funding/token settlement still needs visible accounting
	// finalization before the durable task receipt can become done.
	require.NoError(t, MarkTaskBillingSettleOutcome(task, nil, 100, nil))

	var got model.Task
	require.NoError(t, model.DB.Where("task_id = ?", "task_ok").First(&got).Error)
	assert.Equal(t, model.TaskBillingSettleFinalizing, got.PrivateData.BillingSettleStatus)
	assert.Equal(t, model.TaskBillingSettleFinalizing, got.BillingSettleStatus)
	assert.Equal(t, 100, got.PrivateData.BillingSettleQuota)
	assert.Equal(t, 100, got.BillingSettleQuota)
}

func TestSettleTaskBillingAfterInsertFinalizesVisibleAccounting(t *testing.T) {
	truncate(t)
	seedUser(t, 23, 900) // the original pre-consume already held 100 quota
	seedChannel(t, 24)

	const (
		eventID     = "task:initial-durable-finalization"
		preConsumed = 100
		actualQuota = 125
	)
	task := &model.Task{
		TaskID:    "task_initial_durable_finalization",
		UserId:    23,
		ChannelId: 24,
		Quota:     actualQuota,
		Status:    model.TaskStatusNotStart,
		CreatedAt: time.Now().Unix(),
		Properties: model.Properties{
			OriginModelName: "test-model",
		},
		PrivateData: model.TaskPrivateData{
			BillingSource:         BillingSourceWallet,
			BillingSettleStatus:   model.TaskBillingSettlePending,
			BillingPreConsumed:    preConsumed,
			BillingSettleQuota:    actualQuota,
			BillingConsumeEventID: eventID,
			BillingConsumeState:   model.TaskBillingConsumeStatePending,
		},
	}
	require.NoError(t, task.Insert())

	info := &relaycommon.RelayInfo{
		UserId:        23,
		BillingSource: BillingSourceWallet,
		Billing:       &mockBilling{pre: preConsumed},
	}
	SettleTaskBillingAfterInsert(nil, task, info, actualQuota)

	var got model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&got).Error)
	assert.Equal(t, model.TaskBillingSettleDone, got.EffectiveBillingSettleStatus())
	assert.True(t, got.PrivateData.BillingLogRecorded)
	assert.True(t, got.PrivateData.BillingUsageRecorded)
	assert.Equal(t, 875, getUserQuota(t, 23))
	var user model.User
	require.NoError(t, model.DB.Select("used_quota", "request_count").Where("id = ?", 23).First(&user).Error)
	assert.Equal(t, 125, user.UsedQuota)
	assert.Equal(t, 1, user.RequestCount)

	var channel model.Channel
	require.NoError(t, model.DB.Select("used_quota").Where("id = ?", 24).First(&channel).Error)
	assert.Equal(t, int64(125), channel.UsedQuota)

	var logs []model.Log
	require.NoError(t, model.LOG_DB.Where("request_id = ?", "task-billing-log:"+eventID).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Equal(t, model.LogTypeConsume, logs[0].Type)
	assert.Equal(t, 125, logs[0].Quota)
}

func TestMarkTaskBillingSettleOutcome_FailureEnqueuesPending(t *testing.T) {
	truncate(t)

	task := &model.Task{
		TaskID:    "task_fail",
		UserId:    1,
		Quota:     50,
		Status:    model.TaskStatusSubmitted,
		CreatedAt: time.Now().Unix(),
	}
	require.NoError(t, task.Insert())

	require.NoError(t, MarkTaskBillingSettleOutcome(task, nil, 50, assert.AnError))

	var got model.Task
	require.NoError(t, model.DB.Where("task_id = ?", "task_fail").First(&got).Error)
	assert.Equal(t, model.TaskBillingSettlePending, got.PrivateData.BillingSettleStatus)
	assert.Equal(t, model.TaskBillingSettlePending, got.BillingSettleStatus)
	assert.Equal(t, 50, got.PrivateData.BillingSettleQuota)
	assert.Equal(t, 50, got.BillingSettleQuota)
	assert.False(t, got.PrivateData.BillingFundingApplied)
	assert.False(t, got.BillingFundingApplied)
	assert.NotEmpty(t, got.PrivateData.BillingSettleLastErr)
	assert.NotEmpty(t, got.BillingSettleLastErr)
	assert.Greater(t, got.PrivateData.BillingSettleNextAt, int64(0))
	assert.Greater(t, got.BillingSettleNextAt, int64(0))
}

// mockBilling implements relaycommon.BillingSettler for mark-outcome tests.
type mockBilling struct {
	pre            int
	fundingSettled bool
	fullySettled   bool
}

func (m *mockBilling) Settle(int) error         { return nil }
func (m *mockBilling) Refund(*gin.Context)      {}
func (m *mockBilling) NeedsRefund() bool        { return false }
func (m *mockBilling) GetPreConsumedQuota() int { return m.pre }
func (m *mockBilling) IsFundingSettled() bool   { return m.fundingSettled }
func (m *mockBilling) IsFullySettled() bool     { return m.fullySettled }
func (m *mockBilling) Reserve(int) error        { return nil }

func (m *mockBilling) ReserveBeforeSubmit(int) error { return nil }

func TestMarkTaskBillingSettleOutcome_TokenFailAfterFundingIsFundingDone(t *testing.T) {
	truncate(t)

	task := &model.Task{
		TaskID:    "task_fund_done",
		UserId:    1,
		Quota:     80,
		Status:    model.TaskStatusSubmitted,
		CreatedAt: time.Now().Unix(),
	}
	require.NoError(t, task.Insert())

	info := &relaycommon.RelayInfo{
		Billing: &mockBilling{pre: 50, fundingSettled: true, fullySettled: true}, // fullySettled true must NOT force done
	}
	// Simulate token-only settle error after funding committed.
	require.NoError(t, MarkTaskBillingSettleOutcome(task, info, 80, assert.AnError))

	var got model.Task
	require.NoError(t, model.DB.Where("task_id = ?", "task_fund_done").First(&got).Error)
	assert.Equal(t, model.TaskBillingSettleFundingDone, got.PrivateData.BillingSettleStatus)
	assert.True(t, got.PrivateData.BillingFundingApplied)
	assert.Equal(t, 50, got.PrivateData.BillingPreConsumed)
	assert.Equal(t, 80, got.PrivateData.BillingSettleQuota)
}

func TestRequeueTaskBillingSettle_PreservesFundingApplied(t *testing.T) {
	truncate(t)

	task := &model.Task{
		TaskID:    "task_requeue_fund",
		UserId:    1,
		CreatedAt: time.Now().Unix(),
		PrivateData: model.TaskPrivateData{
			BillingSettleStatus:   model.TaskBillingSettleAbandoned,
			BillingFundingApplied: true,
			BillingPreConsumed:    10,
			BillingSettleQuota:    10,
			BillingSettleAttempts: 12,
			BillingSettleLastErr:  "token fail",
		},
	}
	require.NoError(t, task.Insert())

	var stored model.Task
	require.NoError(t, model.DB.Where("task_id = ?", "task_requeue_fund").First(&stored).Error)
	require.NoError(t, RequeueTaskBillingSettle(&stored))

	var got model.Task
	require.NoError(t, model.DB.Where("task_id = ?", "task_requeue_fund").First(&got).Error)
	assert.Equal(t, model.TaskBillingSettleFundingDone, got.PrivateData.BillingSettleStatus)
	assert.True(t, got.PrivateData.BillingFundingApplied)
	assert.Equal(t, 0, got.PrivateData.BillingSettleAttempts)
}

func TestRetryTaskBillingSettle_DeltaZeroCompletes(t *testing.T) {
	truncate(t)
	seedUser(t, 9, 1000)

	task := &model.Task{
		TaskID:    "task_retry0",
		UserId:    9,
		Quota:     0,
		Status:    model.TaskStatusSubmitted,
		CreatedAt: time.Now().Unix(),
		PrivateData: model.TaskPrivateData{
			BillingSettleStatus: model.TaskBillingSettlePending,
			BillingPreConsumed:  10,
			BillingSettleQuota:  10, // delta 0
			BillingSettleNextAt: time.Now().Unix() - 1,
		},
	}
	require.NoError(t, task.Insert())

	require.NoError(t, retryTaskBillingSettle(context.Background(), task))

	var got model.Task
	require.NoError(t, model.DB.Where("task_id = ?", "task_retry0").First(&got).Error)
	assert.Equal(t, model.TaskBillingSettleDone, got.PrivateData.BillingSettleStatus)
}

func TestRetryTaskBillingSettleLegacyWithoutEventDoesNotRepeatWalletDelta(t *testing.T) {
	truncate(t)
	seedUser(t, 12, 900) // already reduced by the original pre-consume

	task := &model.Task{
		TaskID:    "task_legacy_missing_event",
		UserId:    12,
		Status:    model.TaskStatusSubmitted,
		CreatedAt: time.Now().Unix(),
		PrivateData: model.TaskPrivateData{
			BillingSource:       BillingSourceWallet,
			BillingSettleStatus: model.TaskBillingSettlePending,
			BillingPreConsumed:  100,
			BillingSettleQuota:  120,
			BillingSettleNextAt: time.Now().Unix() - 1,
		},
	}
	require.NoError(t, task.Insert())

	require.Error(t, retryTaskBillingSettle(context.Background(), task))
	assert.Equal(t, 900, getUserQuota(t, 12), "legacy compensation without an event must not reapply wallet delta")

	var got model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&got).Error)
	assert.Equal(t, model.TaskBillingSettlePending, got.EffectiveBillingSettleStatus())
	assert.Contains(t, got.PrivateData.BillingSettleLastErr, "event id missing")
}

func TestRetryTaskBillingSettleAffiliateEventIsDurableAndIdempotent(t *testing.T) {
	truncate(t)
	rebateSetting := operation_setting.GetAffiliateRebateSetting()
	originalRebateSetting := *rebateSetting
	*rebateSetting = operation_setting.AffiliateRebateSetting{
		Enabled:                       true,
		Ratio:                         0.1,
		MinTopupQuota:                 0,
		RequiredConsumeRatio:          0.5,
		MaxRewardCountPerInvitee:      0,
		MaxRewardedInviteesPerInviter: 0,
	}
	t.Cleanup(func() {
		*rebateSetting = originalRebateSetting
	})

	const (
		inviterID   = 10
		inviteeID   = 11
		preConsumed = 100
		actualQuota = 120
		eventID     = "task:durable-affiliate"
	)
	require.NoError(t, model.DB.Create(&model.User{
		Id:       inviterID,
		Username: "durable_inviter",
		AffCode:  "durable-inviter",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, model.DB.Create(&model.User{
		Id:        inviteeID,
		Username:  "durable_invitee",
		AffCode:   "durable-invitee",
		InviterId: inviterID,
		Quota:     900, // already reduced by the original pre-consume
		Status:    common.UserStatusEnabled,
	}).Error)
	require.NoError(t, model.DB.Transaction(func(tx *gorm.DB) error {
		return model.RegisterAffiliateRebateTopupTx(tx, inviteeID, model.AffiliateRebateSourceTopUp, "task-durable-topup", 1000)
	}))

	task := &model.Task{
		TaskID:    eventID,
		UserId:    inviteeID,
		Quota:     preConsumed,
		Status:    model.TaskStatusSubmitted,
		CreatedAt: time.Now().Unix(),
		PrivateData: model.TaskPrivateData{
			BillingSource:         BillingSourceWallet,
			BillingPreConsumed:    preConsumed,
			BillingSettleQuota:    actualQuota,
			BillingSettleStatus:   model.TaskBillingSettlePending,
			BillingSettleNextAt:   time.Now().Unix() - 1,
			BillingConsumeEventID: eventID,
			BillingConsumeState:   model.TaskBillingConsumeStatePending,
		},
	}
	require.NoError(t, task.Insert())

	require.NoError(t, retryTaskBillingSettle(context.Background(), task))
	var first model.Task
	require.NoError(t, model.DB.Where("task_id = ?", eventID).First(&first).Error)
	assert.Equal(t, model.TaskBillingSettleDone, first.EffectiveBillingSettleStatus())
	assert.Equal(t, model.TaskBillingConsumeStateRecorded, first.PrivateData.BillingConsumeState)
	assert.Equal(t, 880, getUserQuota(t, inviteeID))

	var firstReceipt model.AffiliateRebateConsumeReceipt
	require.NoError(t, model.DB.Where("event_id = ?", eventID).First(&firstReceipt).Error)
	assert.Equal(t, actualQuota, firstReceipt.ConsumeQuota)

	// Simulate a crash after the wallet/affiliate transaction committed but
	// before the task status was persisted. The same event receipt must make
	// the second compensation a no-op for the wallet delta.
	first.PrivateData.BillingSettleStatus = model.TaskBillingSettlePending
	first.PrivateData.BillingSettleNextAt = time.Now().Unix() - 1
	first.PrivateData.BillingSettleAttempts = 0
	first.PrivateData.BillingFundingApplied = false
	first.PrivateData.BillingConsumeState = model.TaskBillingConsumeStatePending
	require.NoError(t, first.Update())

	require.NoError(t, retryTaskBillingSettle(context.Background(), &first))
	assert.Equal(t, 880, getUserQuota(t, inviteeID), "replaying the same event must not charge the wallet twice")
	var receiptCount int64
	require.NoError(t, model.DB.Model(&model.AffiliateRebateConsumeReceipt{}).
		Where("event_id = ?", eventID).Count(&receiptCount).Error)
	assert.Equal(t, int64(1), receiptCount)
}

func TestRetryTaskBillingSettleFinalizingCompletesVisibleAccounting(t *testing.T) {
	truncate(t)
	seedUser(t, 20, 900) // pre-consume already reduced the wallet by 100
	seedChannel(t, 21)

	const (
		eventID     = "task:finalizing-accounting"
		preConsumed = 100
		actualQuota = 125
	)
	task := &model.Task{
		TaskID:    "task_finalizing_accounting",
		UserId:    20,
		ChannelId: 21,
		Status:    model.TaskStatusSuccess,
		CreatedAt: time.Now().Unix(),
		Properties: model.Properties{
			OriginModelName: "test-model",
		},
		PrivateData: model.TaskPrivateData{
			BillingSource:         BillingSourceWallet,
			BillingSettleStatus:   model.TaskBillingSettlePending,
			BillingPreConsumed:    preConsumed,
			BillingSettleQuota:    actualQuota,
			BillingSettleNextAt:   time.Now().Unix() - 1,
			BillingConsumeEventID: eventID,
			BillingConsumeState:   model.TaskBillingConsumeStatePending,
		},
	}
	require.NoError(t, task.Insert())

	require.NoError(t, retryTaskBillingSettle(context.Background(), task))

	var got model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&got).Error)
	assert.Equal(t, model.TaskBillingSettleDone, got.EffectiveBillingSettleStatus())
	assert.True(t, got.PrivateData.BillingLogRecorded)
	assert.True(t, got.PrivateData.BillingUsageRecorded)
	assert.Equal(t, actualQuota, got.Quota)
	assert.Equal(t, 875, getUserQuota(t, 20), "funding delta and visible usage must both be applied")

	var user model.User
	require.NoError(t, model.DB.Select("used_quota", "request_count").Where("id = ?", 20).First(&user).Error)
	assert.Equal(t, 25, user.UsedQuota)
	assert.Equal(t, 1, user.RequestCount)
	var channel model.Channel
	require.NoError(t, model.DB.Select("used_quota").Where("id = ?", 21).First(&channel).Error)
	assert.Equal(t, int64(25), channel.UsedQuota)

	var logs []model.Log
	require.NoError(t, model.LOG_DB.Where("request_id = ?", "task-billing-log:"+eventID).Find(&logs).Error)
	require.Len(t, logs, 1)
	assert.Equal(t, model.LogTypeConsume, logs[0].Type)
	assert.Equal(t, 25, logs[0].Quota)

	// Replaying after a crash between the visible writes and the final task
	// update must not duplicate the log or either usage counter.
	got.PrivateData.BillingSettleStatus = model.TaskBillingSettlePending
	got.PrivateData.BillingSettleNextAt = time.Now().Unix() - 1
	got.PrivateData.BillingSettleAttempts = 0
	got.PrivateData.BillingFundingApplied = false
	got.PrivateData.BillingConsumeState = model.TaskBillingConsumeStatePending
	require.NoError(t, got.Update())
	require.NoError(t, retryTaskBillingSettle(context.Background(), &got))

	assert.Equal(t, 875, getUserQuota(t, 20))
	require.NoError(t, model.DB.Select("used_quota", "request_count").Where("id = ?", 20).First(&user).Error)
	assert.Equal(t, 25, user.UsedQuota)
	assert.Equal(t, 1, user.RequestCount)
	require.NoError(t, model.DB.Select("used_quota").Where("id = ?", 21).First(&channel).Error)
	assert.Equal(t, int64(25), channel.UsedQuota)
	require.NoError(t, model.LOG_DB.Where("request_id = ?", "task-billing-log:"+eventID).Find(&logs).Error)
	assert.Len(t, logs, 1)
}

func TestRetryTaskBillingSettleLogFailureStaysFinalizing(t *testing.T) {
	truncate(t)
	seedUser(t, 22, 1000)

	originalLogDB := model.LOG_DB
	badLogDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	model.LOG_DB = badLogDB // no logs table: synchronous write must fail visibly
	t.Cleanup(func() {
		model.LOG_DB = originalLogDB
	})

	task := &model.Task{
		TaskID:    "task_finalizing_log_failure",
		UserId:    22,
		Status:    model.TaskStatusSuccess,
		CreatedAt: time.Now().Unix(),
		PrivateData: model.TaskPrivateData{
			BillingSettleStatus:   model.TaskBillingSettleFinalizing,
			BillingFundingApplied: true,
			BillingTokenApplied:   true,
			BillingPreConsumed:    100,
			BillingSettleQuota:    120,
			BillingSettleNextAt:   time.Now().Unix() - 1,
			BillingConsumeEventID: "task:finalizing-log-failure",
			BillingConsumeState:   model.TaskBillingConsumeStateRecorded,
		},
	}
	require.NoError(t, task.Insert())

	err = retryTaskBillingSettle(context.Background(), task)
	require.Error(t, err)

	var got model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&got).Error)
	assert.Equal(t, model.TaskBillingSettleFinalizing, got.EffectiveBillingSettleStatus())
	assert.False(t, got.PrivateData.BillingLogRecorded)
	assert.False(t, got.PrivateData.BillingUsageRecorded)
	assert.Contains(t, got.PrivateData.BillingSettleLastErr, "no such table")
	assert.Equal(t, 0, getUserUsedQuota(t, 22))
}

func TestScheduleTaskBillingSettleRetry_ExhaustedFinalizingRemainsUnacknowledgeable(t *testing.T) {
	truncate(t)
	task := &model.Task{
		TaskID:    "task_finalizing_retry_exhausted",
		UserId:    23,
		Status:    model.TaskStatusSuccess,
		CreatedAt: time.Now().Unix(),
		PrivateData: model.TaskPrivateData{
			BillingSettleStatus:   model.TaskBillingSettleFinalizing,
			BillingFundingApplied: true,
			BillingTokenApplied:   true,
			BillingConsumeState:   model.TaskBillingConsumeStateRecorded,
			BillingLogRecorded:    false,
			BillingUsageRecorded:  false,
			BillingSettleAttempts: taskBillingSettleMaxAttempts - 1,
			BillingSettleNextAt:   time.Now().Unix() - 1,
			BillingPreConsumed:    100,
			BillingSettleQuota:    120,
		},
	}
	require.NoError(t, task.Insert())

	require.Error(t, scheduleTaskBillingSettleRetry(task, model.TaskBillingSettleFinalizing, assert.AnError))

	var got model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&got).Error)
	assert.Equal(t, model.TaskBillingSettleAbandoned, got.EffectiveBillingSettleStatus())
	assert.True(t, got.PrivateData.BillingFundingApplied)
	assert.True(t, got.PrivateData.BillingTokenApplied)
	assert.False(t, got.PrivateData.BillingLogRecorded)
	assert.False(t, got.PrivateData.BillingUsageRecorded)
	assert.Error(t, ValidateTaskBillingSettleAcknowledgement(&got))
}

func TestApplyTaskBillingUsageOnceRejectsQuotaOverflow(t *testing.T) {
	truncate(t)
	seedUser(t, 24, 1000)
	task := &model.Task{
		TaskID:    "task_usage_quota_overflow",
		UserId:    24,
		Status:    model.TaskStatusSuccess,
		CreatedAt: time.Now().Unix(),
	}
	require.NoError(t, task.Insert())

	require.Error(t, model.ApplyTaskBillingUsageOnce(task, common.MaxQuota+1))
	assert.Equal(t, 0, getUserUsedQuota(t, 24))

	var got model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&got).Error)
	assert.False(t, got.PrivateData.BillingUsageRecorded)
}

func TestApplyTaskBillingUsageOnceRejectsUserNearQuotaLimit(t *testing.T) {
	truncate(t)
	require.NoError(t, model.DB.Create(&model.User{
		Id:        25,
		Username:  "usage_near_limit",
		Quota:     1000,
		UsedQuota: common.MaxQuota,
		Status:    common.UserStatusEnabled,
	}).Error)
	task := &model.Task{
		TaskID:    "task_usage_user_near_limit",
		UserId:    25,
		Status:    model.TaskStatusSuccess,
		CreatedAt: time.Now().Unix(),
	}
	require.NoError(t, task.Insert())

	require.Error(t, model.ApplyTaskBillingUsageOnce(task, 1))

	var user model.User
	require.NoError(t, model.DB.Where("id = ?", 25).First(&user).Error)
	assert.Equal(t, common.MaxQuota, user.UsedQuota)
	assert.Equal(t, 0, user.RequestCount)
}

func TestApplyTaskBillingUsageOnceRejectsChannelOverflowAndRollsBackUser(t *testing.T) {
	truncate(t)
	seedUser(t, 26, 1000)
	require.NoError(t, model.DB.Create(&model.Channel{
		Id:        26,
		Name:      "usage_near_limit",
		Key:       "usage-near-limit",
		UsedQuota: math.MaxInt64,
		Status:    common.ChannelStatusEnabled,
	}).Error)
	task := &model.Task{
		TaskID:    "task_usage_channel_near_limit",
		UserId:    26,
		ChannelId: 26,
		Status:    model.TaskStatusSuccess,
		CreatedAt: time.Now().Unix(),
	}
	require.NoError(t, task.Insert())

	require.Error(t, model.ApplyTaskBillingUsageOnce(task, 1))
	assert.Equal(t, 0, getUserUsedQuota(t, 26), "channel overflow must roll back the user usage update")

	var channel model.Channel
	require.NoError(t, model.DB.Where("id = ?", 26).First(&channel).Error)
	assert.Equal(t, int64(math.MaxInt64), channel.UsedQuota)
}

func TestListTasksNeedingBillingSettle(t *testing.T) {
	truncate(t)
	seedUser(t, 1, 100)

	now := time.Now().Unix()
	pending := &model.Task{
		TaskID: "task_list_p", UserId: 1, CreatedAt: now, Status: model.TaskStatusSubmitted,
		PrivateData: model.TaskPrivateData{BillingSettleStatus: model.TaskBillingSettlePending},
	}
	done := &model.Task{
		TaskID: "task_list_d", UserId: 1, CreatedAt: now, Status: model.TaskStatusSubmitted,
		PrivateData: model.TaskPrivateData{BillingSettleStatus: model.TaskBillingSettleDone},
	}
	finalizing := &model.Task{
		TaskID: "task_list_f", UserId: 1, CreatedAt: now, Status: model.TaskStatusSubmitted,
		PrivateData: model.TaskPrivateData{
			BillingSettleStatus: model.TaskBillingSettleFinalizing,
			BillingSettleNextAt: now - 1,
		},
	}
	require.NoError(t, pending.Insert())
	require.NoError(t, done.Insert())
	require.NoError(t, finalizing.Insert())

	list, err := model.ListTasksNeedingBillingSettle(10, now-3600)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.ElementsMatch(t, []string{"task_list_p", "task_list_f"}, []string{list[0].TaskID, list[1].TaskID})
	assert.Contains(t, []string{model.TaskBillingSettlePending, model.TaskBillingSettleFinalizing}, list[0].BillingSettleStatus)
	assert.Contains(t, []string{model.TaskBillingSettlePending, model.TaskBillingSettleFinalizing}, list[1].BillingSettleStatus)

	// True SQL pagination counts by column (not in-memory filter).
	n, err := model.CountTasksByBillingSettleStatus(now-3600, model.TaskBillingSettlePending)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	nDone, err := model.CountTasksByBillingSettleStatus(now-3600, model.TaskBillingSettleDone)
	require.NoError(t, err)
	assert.Equal(t, 1, nDone)
	nFinalizing, err := model.CountTasksByBillingSettleStatus(now-3600, model.TaskBillingSettleFinalizing)
	require.NoError(t, err)
	assert.Equal(t, 1, nFinalizing)

	won, err := model.ClaimTaskBillingSettleLease(finalizing.ID, now+60, now)
	require.NoError(t, err)
	assert.True(t, won)
}

func TestBackfillTaskBillingSettleColumns(t *testing.T) {
	truncate(t)
	now := time.Now().Unix()
	// Simulate legacy row: private_data has status, columns empty (raw SQL / partial write).
	task := &model.Task{
		TaskID: "task_bf", UserId: 1, CreatedAt: now, Status: model.TaskStatusSubmitted,
		PrivateData: model.TaskPrivateData{
			BillingSettleStatus:   model.TaskBillingSettleAbandoned,
			BillingSettleAttempts: 12,
			BillingSettleLastErr:  "legacy",
			BillingSettleQuota:    7,
		},
	}
	require.NoError(t, task.Insert())
	// Clear columns to mimic pre-migration rows that only had JSON.
	require.NoError(t, model.DB.Model(task).Updates(map[string]interface{}{
		"billing_settle_status":   "",
		"billing_settle_attempts": 0,
		"billing_settle_quota":    0,
		"billing_settle_last_err": "",
	}).Error)

	n, err := model.BackfillTaskBillingSettleColumns(50)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, n, 1)

	var got model.Task
	require.NoError(t, model.DB.Where("task_id = ?", "task_bf").First(&got).Error)
	assert.Equal(t, model.TaskBillingSettleAbandoned, got.BillingSettleStatus)
	assert.Equal(t, 12, got.BillingSettleAttempts)
	assert.Equal(t, 7, got.BillingSettleQuota)
	assert.Equal(t, "legacy", got.BillingSettleLastErr)
}
