// LOCAL-ONLY: task 任务计费持久化结算（2026-09-10)
package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

const (
	taskBillingSettleMaxAttempts = 12
	taskBillingSettleBaseDelay   = 30 * time.Second
	taskBillingSettleMaxDelay    = 15 * time.Minute
	taskBillingSettleScanLimit   = 200
	// Align auto-compensation scan window with admin alert window (30d).
	taskBillingSettleScanWindow = 30 * 24 * time.Hour
	taskBillingSettleClaimLease = 2 * time.Minute
)

// MarkTaskBillingSettleOutcome records settle success or enqueues compensation after
// a durable task insert. Call only after task.Insert succeeded.
//
// Rules:
//   - settleErr == nil → finalizing (the caller must complete visible accounting)
//   - funding already committed → funding_done (+ BillingFundingApplied)
//   - else → pending
//
// Never treat IsFullySettled alone as success when settleErr != nil (token-only
// failures must remain compensatable).
func MarkTaskBillingSettleOutcome(task *model.Task, relayInfo *relaycommon.RelayInfo, actualQuota int, settleErr error) error {
	if task == nil {
		return nil
	}
	preConsumed := 0
	fundingSettled := false
	consumedRecorded := false
	tokenApplied := false
	if relayInfo != nil && relayInfo.Billing != nil {
		// LOCAL-ADAPT: BillingSettler (relay/common) exposes only the core
		// settle/refund contract; the durable BillingSession additions are
		// observed through optional type assertions.
		if session, ok := relayInfo.Billing.(interface{ GetPreConsumedQuota() int }); ok {
			preConsumed = session.GetPreConsumedQuota()
		}
		if session, ok := relayInfo.Billing.(interface{ IsFundingSettled() bool }); ok {
			fundingSettled = session.IsFundingSettled()
		}
		if state, ok := relayInfo.Billing.(interface{ IsConsumedRecorded() bool }); ok {
			consumedRecorded = state.IsConsumedRecorded()
		}
		if state, ok := relayInfo.Billing.(interface{ IsTokenSettled() bool }); ok {
			tokenApplied = state.IsTokenSettled()
		}
	} else if relayInfo != nil {
		// Keep the legacy no-session path aligned with SettleBilling's fallback,
		// which uses FinalPreConsumedQuota as its settlement baseline.
		preConsumed = relayInfo.FinalPreConsumedQuota
	}
	pd := task.PrivateData
	pd.BillingPreConsumed = preConsumed
	pd.BillingSettleQuota = actualQuota

	if settleErr == nil {
		pd.BillingSettleStatus = model.TaskBillingSettleFinalizing
		pd.BillingFundingApplied = true
		pd.BillingConsumeState = model.TaskBillingConsumeStateRecorded
		pd.BillingTokenApplied = true
		pd.BillingLogRecorded = false
		pd.BillingUsageRecorded = false
		pd.BillingSettleLastErr = ""
		pd.BillingSettleNextAt = 0
		task.PrivateData = pd
		return task.Update()
	}

	status := model.TaskBillingSettlePending
	if fundingSettled {
		status = model.TaskBillingSettleFundingDone
		pd.BillingFundingApplied = true
	}
	if consumedRecorded {
		pd.BillingConsumeState = model.TaskBillingConsumeStateRecorded
	}
	if tokenApplied {
		pd.BillingTokenApplied = true
	}
	pd.BillingSettleStatus = status
	pd.BillingSettleAttempts = 0
	pd.BillingSettleLastErr = settleErr.Error()
	pd.BillingSettleNextAt = time.Now().Add(taskBillingSettleBaseDelay).Unix()
	task.PrivateData = pd
	if err := task.Update(); err != nil {
		return err
	}
	common.SysError(fmt.Sprintf(
		"task billing settle pending compensation task_id=%s status=%s funding_applied=%v pre=%d actual=%d err=%s",
		task.TaskID, status, pd.BillingFundingApplied, preConsumed, actualQuota, settleErr.Error(),
	))
	return nil
}

// prepareTaskBillingMetadata records the next settlement target before a
// terminal task status is CAS-committed. This closes the crash window between
// marking SUCCESS/FAILURE and creating the retry candidate. When a submit-time
// settlement is already done and polling discovers a new final target, a new
// phase-scoped receipt is used and the baseline becomes the task's currently
// charged quota; the original receipt remains immutable.
func prepareTaskBillingMetadata(task *model.Task, actualQuota int) error {
	if task == nil {
		return nil
	}
	if !taskHasBilling(task) {
		return nil
	}
	if actualQuota < 0 || actualQuota > common.MaxQuota {
		return fmt.Errorf("task billing actual quota is outside bounds: %d", actualQuota)
	}
	pd := task.PrivateData
	status := task.EffectiveBillingSettleStatus()
	if status == model.TaskBillingSettleDone {
		storedActual := task.BillingSettleQuota
		if storedActual == 0 {
			storedActual = pd.BillingSettleQuota
		}
		if storedActual == actualQuota {
			return nil
		}
		// A task can receive a later token/adaptor adjustment after submit-time
		// settlement. Keep the original receipt immutable and start a new phase.
		pd.BillingPreConsumed = task.Quota
		pd.BillingFundingApplied = false
		pd.BillingTokenApplied = false
		pd.BillingLogRecorded = false
		pd.BillingUsageRecorded = false
		pd.BillingConsumeState = model.TaskBillingConsumeStatePending
		if taskIsSubscription(task) {
			pd.BillingConsumeEventID = "subtask:" + strings.TrimSpace(task.TaskID) + ":final"
		} else {
			pd.BillingConsumeEventID = "task-final:" + strings.TrimSpace(task.TaskID)
		}
		if len(pd.BillingConsumeEventID) > 64 && task.ID > 0 {
			if taskIsSubscription(task) {
				pd.BillingConsumeEventID = fmt.Sprintf("subtask:id-%d:final", task.ID)
			} else {
				pd.BillingConsumeEventID = fmt.Sprintf("task-final:id-%d", task.ID)
			}
		}
	}
	if strings.TrimSpace(pd.BillingConsumeEventID) == "" && !taskIsSubscription(task) && strings.TrimSpace(task.TaskID) != "" {
		pd.BillingConsumeEventID = "task:" + strings.TrimSpace(task.TaskID)
	}
	if pd.BillingPreConsumed == 0 && task.BillingPreConsumed == 0 && task.Quota > 0 {
		pd.BillingPreConsumed = task.Quota
	}
	pd.BillingSettleQuota = actualQuota
	pd.BillingSettleStatus = model.TaskBillingSettlePending
	pd.BillingSettleLastErr = ""
	pd.BillingSettleNextAt = 0
	task.PrivateData = pd
	task.SyncBillingSettleFromPrivateData()
	return nil
}

func taskHasBilling(task *model.Task) bool {
	if task == nil {
		return false
	}
	pd := task.PrivateData
	return taskIsSubscription(task) || pd.BillingSource == BillingSourceWallet ||
		strings.TrimSpace(pd.BillingSettleStatus) != "" ||
		strings.TrimSpace(pd.BillingConsumeEventID) != "" ||
		taskBillingPreConsumed(task) != 0 || task.Quota != 0
}

func settleTaskBillingTarget(ctx context.Context, task *model.Task, actualQuota int) error {
	if task == nil {
		return nil
	}
	if !taskHasBilling(task) {
		return nil
	}
	if err := prepareTaskBillingMetadata(task, actualQuota); err != nil {
		return err
	}
	if task.ID <= 0 {
		return retryTaskBillingSettle(ctx, task)
	}
	if err := task.Update(); err != nil {
		return err
	}
	return retryTaskBillingSettle(ctx, task)
}

// ProcessPendingTaskBillingSettles retries failed submit-time settlements.
// Uses SQL-indexed status + CAS claim lease on billing_settle_next_at.
func ProcessPendingTaskBillingSettles(ctx context.Context) {
	createdAfter := time.Now().Add(-taskBillingSettleScanWindow).Unix()
	tasks, err := model.ListTasksNeedingBillingSettle(taskBillingSettleScanLimit, createdAfter)
	if err != nil {
		logger.LogError(ctx, "list tasks needing billing settle: "+err.Error())
		return
	}
	processed := 0
	for _, task := range tasks {
		if task == nil {
			continue
		}
		if err := retryTaskBillingSettle(ctx, task); err != nil {
			logger.LogWarn(ctx, fmt.Sprintf("task billing settle retry failed task_id=%s: %s", task.TaskID, err.Error()))
		}
		processed++
	}
	if processed > 0 {
		logger.LogInfo(ctx, fmt.Sprintf("task billing settle compensation processed=%d candidates=%d", processed, len(tasks)))
	}
}

func retryTaskBillingSettle(ctx context.Context, task *model.Task) error {
	now := time.Now().Unix()
	claimUntil := time.Now().Add(taskBillingSettleClaimLease).Unix()
	won, err := model.ClaimTaskBillingSettleLease(task.ID, claimUntil, now)
	if err != nil {
		return err
	}
	if !won {
		return nil
	}

	fresh, err := model.GetTaskByID(task.ID)
	if err != nil {
		return err
	}
	task = fresh
	status := task.EffectiveBillingSettleStatus()
	if status != model.TaskBillingSettlePending &&
		status != model.TaskBillingSettleFundingDone &&
		status != model.TaskBillingSettleFinalizing {
		return nil
	}
	fundingApplied := task.EffectiveBillingFundingApplied()
	consumedState := strings.TrimSpace(task.PrivateData.BillingConsumeState)
	consumedRecorded := consumedState == model.TaskBillingConsumeStateRecorded
	tokenApplied := task.PrivateData.BillingTokenApplied
	// Prefer columns for quota math; fall back to private_data via Effective hydrate.
	pre := task.BillingPreConsumed
	if pre == 0 {
		pre = task.PrivateData.BillingPreConsumed
	}
	actual := task.BillingSettleQuota
	if actual == 0 {
		actual = task.PrivateData.BillingSettleQuota
	}
	delta := actual - pre

	if status == model.TaskBillingSettleFinalizing && !fundingApplied {
		return scheduleTaskBillingSettleRetry(task, model.TaskBillingSettlePending,
			fmt.Errorf("finalizing task billing row is missing funding receipt"))
	}

	if fundingApplied && status == model.TaskBillingSettlePending {
		status = model.TaskBillingSettleFundingDone
		task.PrivateData.BillingSettleStatus = status
		task.PrivateData.BillingFundingApplied = true
	}

	if status == model.TaskBillingSettlePending && !fundingApplied {
		if err := taskAdjustFundingAndAffiliate(task, delta, actual); err != nil {
			return scheduleTaskBillingSettleRetry(task, model.TaskBillingSettlePending, err)
		}
		if !taskIsSubscription(task) && strings.TrimSpace(task.PrivateData.BillingConsumeEventID) != "" {
			consumedRecorded = true
			task.PrivateData.BillingConsumeState = model.TaskBillingConsumeStateRecorded
		} else if taskIsSubscription(task) {
			consumedRecorded = true
			task.PrivateData.BillingConsumeState = model.TaskBillingConsumeStateRecorded
		}
		// Persist funding_done BEFORE token step so a crash cannot re-apply funding.
		task.PrivateData.BillingFundingApplied = true
		task.PrivateData.BillingSettleStatus = model.TaskBillingSettleFundingDone
		task.PrivateData.BillingSettleLastErr = ""
		task.PrivateData.BillingPreConsumed = pre
		task.PrivateData.BillingSettleQuota = actual
		if err := task.Update(); err != nil {
			common.SysError(fmt.Sprintf(
				"CRITICAL: funding applied but failed to persist funding_done task_id=%s delta=%d: %s",
				task.TaskID, delta, err.Error(),
			))
			return err
		}
		status = model.TaskBillingSettleFundingDone
		fundingApplied = true
	}

	if !taskIsSubscription(task) && !consumedRecorded {
		eventID := strings.TrimSpace(task.PrivateData.BillingConsumeEventID)
		if eventID == "" {
			// Legacy rows have no stable event ID. Do not replay affiliate
			// consumption blindly; retain an explicit operational signal.
			task.PrivateData.BillingConsumeState = model.TaskBillingConsumeStateUnknown
			consumedRecorded = true
			common.SysError(fmt.Sprintf(
				"task billing consume state unknown; refusing unsafe affiliate replay task_id=%s",
				task.TaskID,
			))
		} else if err := model.SettleAffiliateRebateOnConsumeWithEvent(eventID, task.UserId, actual); err != nil {
			return scheduleTaskBillingSettleRetry(task, model.TaskBillingSettleFundingDone, err)
		} else {
			consumedRecorded = true
			task.PrivateData.BillingConsumeState = model.TaskBillingConsumeStateRecorded
		}
		if err := task.Update(); err != nil {
			return scheduleTaskBillingSettleRetry(task, model.TaskBillingSettleFundingDone, err)
		}
	}

	if status == model.TaskBillingSettleFundingDone || status == model.TaskBillingSettleFinalizing || fundingApplied {
		if !tokenApplied {
			if err := taskAdjustTokenQuota(ctx, task, delta); err != nil {
				return scheduleTaskBillingSettleRetry(task, model.TaskBillingSettleFundingDone, err)
			}
			tokenApplied = true
			task.PrivateData.BillingTokenApplied = true
		}
		// Funding and token receipts are durable, but the task is not complete
		// until quota, log, and usage accounting have also committed. Persist
		// this intermediate state so a crash remains retryable.
		if status != model.TaskBillingSettleFinalizing {
			task.PrivateData.BillingSettleStatus = model.TaskBillingSettleFinalizing
			task.PrivateData.BillingSettleLastErr = ""
			task.PrivateData.BillingSettleNextAt = 0
			task.PrivateData.BillingPreConsumed = pre
			task.PrivateData.BillingSettleQuota = actual
			if err := task.Update(); err != nil {
				return scheduleTaskBillingSettleRetry(task, model.TaskBillingSettleFinalizing, err)
			}
			status = model.TaskBillingSettleFinalizing
		}
	}

	if status == model.TaskBillingSettleFinalizing {
		return finalizeTaskBillingSettle(ctx, task, pre, actual, delta)
	}
	return nil
}

func finalizeTaskBillingSettle(ctx context.Context, task *model.Task, pre int, actual int, delta int) error {
	if task == nil {
		return fmt.Errorf("task is nil")
	}
	if task.Status == model.TaskStatusSuccess {
		task.Quota = actual
		if err := task.UpdateQuota(); err != nil {
			return scheduleTaskBillingSettleRetry(task, model.TaskBillingSettleFinalizing, err)
		}
	}

	logType, logQuota, err := taskBillingSettlementLogDetails(task, pre, actual, delta)
	if err != nil {
		return scheduleTaskBillingSettleRetry(task, model.TaskBillingSettleFinalizing, err)
	}
	if !task.PrivateData.BillingLogRecorded {
		if err := recordTaskBillingSettlement(task, pre, actual, delta); err != nil {
			return scheduleTaskBillingSettleRetry(task, model.TaskBillingSettleFinalizing, err)
		}
		task.PrivateData.BillingLogRecorded = true
		if err := task.Update(); err != nil {
			return scheduleTaskBillingSettleRetry(task, model.TaskBillingSettleFinalizing, err)
		}
	}
	if !task.PrivateData.BillingUsageRecorded {
		// Consume logs add usage; refund logs restore the over-counted usage
		// that was recorded when the task was submitted.
		usageQuota := logQuota
		if logType == model.LogTypeRefund {
			usageQuota = -logQuota
		}
		if err := model.ApplyTaskBillingUsageOnce(task, usageQuota); err != nil {
			return scheduleTaskBillingSettleRetry(task, model.TaskBillingSettleFinalizing, err)
		}
		task.PrivateData.BillingUsageRecorded = true
	}

	task.PrivateData.BillingSettleStatus = model.TaskBillingSettleDone
	task.PrivateData.BillingFundingApplied = true
	task.PrivateData.BillingSettleLastErr = ""
	task.PrivateData.BillingSettleNextAt = 0
	task.PrivateData.BillingPreConsumed = pre
	task.PrivateData.BillingSettleQuota = actual
	if err := task.Update(); err != nil {
		return scheduleTaskBillingSettleRetry(task, model.TaskBillingSettleFinalizing, err)
	}
	logger.LogInfo(ctx, fmt.Sprintf(
		"task billing settle compensation done task_id=%s delta=%d pre=%d actual=%d",
		task.TaskID, delta, pre, actual,
	))
	return nil
}

func taskBillingSettlementLogDetails(task *model.Task, preConsumed int, actual int, delta int) (int, int, error) {
	if task == nil {
		return 0, 0, fmt.Errorf("task is nil")
	}
	logType := 0
	logQuota := 0
	switch {
	case task.Status == model.TaskStatusFailure:
		if delta < 0 {
			logType = model.LogTypeRefund
			logQuota = -delta
		}
	case task.Status == model.TaskStatusSuccess:
		if delta > 0 {
			logType = model.LogTypeConsume
			logQuota = delta
		} else if delta < 0 {
			logType = model.LogTypeRefund
			logQuota = -delta
		}
	default:
		// Submit-time settlement has no terminal polling status. Its original
		// consume log was not written when SettleBilling failed, so recover the
		// full settled amount after compensation completes.
		if actual > 0 {
			logType = model.LogTypeConsume
			logQuota = actual
		}
	}
	if logType == 0 || logQuota <= 0 {
		return 0, 0, nil
	}
	return logType, logQuota, nil
}

func taskBillingLogReceiptID(task *model.Task) string {
	identity := ""
	if task != nil {
		identity = strings.TrimSpace(task.PrivateData.BillingConsumeEventID)
		if identity == "" {
			identity = strings.TrimSpace(task.TaskID)
		}
		if identity == "" && task.ID > 0 {
			identity = fmt.Sprintf("id-%d", task.ID)
		}
	}
	if identity == "" {
		return ""
	}
	receiptID := "task-billing-log:" + identity
	if len(receiptID) <= 64 {
		return receiptID
	}
	if task != nil && task.ID > 0 {
		return fmt.Sprintf("task-billing-log:id-%d", task.ID)
	}
	return ""
}

// recordTaskBillingSettlement writes the observable task billing log
// synchronously. The caller persists BillingLogRecorded only after this
// returns, so a failed write remains in finalizing; RequestId makes a retry
// after an insert/persist crash idempotent.
func recordTaskBillingSettlement(task *model.Task, preConsumed int, actual int, delta int) error {
	logType, logQuota, err := taskBillingSettlementLogDetails(task, preConsumed, actual, delta)
	if err != nil || logType == 0 || logQuota <= 0 {
		return err
	}
	other := taskBillingOther(task)
	other.SetPublic("task_id", task.TaskID)
	other.SetPublic("pre_consumed_quota", preConsumed)
	other.SetPublic("actual_quota", actual)
	content := ""
	switch {
	case task.Status == model.TaskStatusFailure:
		content = task.FailReason
	case task.Status == model.TaskStatusSuccess && delta > 0:
		content = "任务完成补扣费"
	case task.Status == model.TaskStatusSuccess && delta < 0:
		content = "任务完成退还预扣费"
	case task.Status != model.TaskStatusSuccess && task.Status != model.TaskStatusFailure:
		content = "任务提交后结算"
	}
	return model.RecordTaskBillingLogSync(model.RecordTaskBillingLogParams{
		UserId:    task.UserId,
		LogType:   logType,
		Content:   content,
		ChannelId: task.ChannelId,
		ModelName: taskModelName(task),
		Quota:     logQuota,
		TokenId:   task.PrivateData.TokenId,
		Group:     task.Group,
		Other:     other,
		RequestId: taskBillingLogReceiptID(task),
	})
}

func scheduleTaskBillingSettleRetry(task *model.Task, phaseStatus string, cause error) error {
	if task == nil || cause == nil {
		return cause
	}
	if fresh, err := model.GetTaskByID(task.ID); err == nil && fresh != nil {
		task = fresh
	}
	pd := task.PrivateData
	fundingApplied := task.EffectiveBillingFundingApplied() || phaseStatus == model.TaskBillingSettleFundingDone
	if phaseStatus == model.TaskBillingSettleFinalizing {
		pd.BillingFundingApplied = true
		pd.BillingSettleStatus = model.TaskBillingSettleFinalizing
	} else if fundingApplied {
		pd.BillingFundingApplied = true
		pd.BillingSettleStatus = model.TaskBillingSettleFundingDone
	} else {
		pd.BillingSettleStatus = model.TaskBillingSettlePending
	}
	attempts := task.BillingSettleAttempts
	if attempts == 0 {
		attempts = task.PrivateData.BillingSettleAttempts
	}
	pd.BillingSettleAttempts = attempts + 1
	pd.BillingSettleLastErr = cause.Error()
	if pd.BillingSettleAttempts >= taskBillingSettleMaxAttempts {
		pd.BillingSettleStatus = model.TaskBillingSettleAbandoned
		pd.BillingSettleNextAt = 0
		task.PrivateData = pd
		_ = task.Update()
		common.SysError(fmt.Sprintf(
			"CRITICAL: task billing settle abandoned task_id=%s funding_applied=%v attempts=%d last_err=%s",
			task.TaskID, pd.BillingFundingApplied, pd.BillingSettleAttempts, cause.Error(),
		))
		return cause
	}
	shift := pd.BillingSettleAttempts - 1
	if shift < 0 {
		shift = 0
	}
	if shift > 10 {
		shift = 10
	}
	delay := taskBillingSettleBaseDelay * time.Duration(1<<uint(shift))
	if delay > taskBillingSettleMaxDelay {
		delay = taskBillingSettleMaxDelay
	}
	pd.BillingSettleNextAt = time.Now().Add(delay).Unix()
	task.PrivateData = pd
	if err := task.Update(); err != nil {
		return err
	}
	return cause
}

// ValidateTaskBillingSettleAcknowledgement ensures an abandoned task has no
// remaining accounting step before an operator can mark it done. Abandoned is
// an operational state, not a substitute for a durable settlement receipt.
func ValidateTaskBillingSettleAcknowledgement(task *model.Task) error {
	if task == nil {
		return fmt.Errorf("task is nil")
	}
	if task.EffectiveBillingSettleStatus() != model.TaskBillingSettleAbandoned {
		return fmt.Errorf("task settle status is not abandoned")
	}
	if !task.EffectiveBillingFundingApplied() {
		return fmt.Errorf("billing funding receipt is incomplete")
	}
	if !task.PrivateData.BillingTokenApplied {
		return fmt.Errorf("billing token receipt is incomplete")
	}

	consumeState := strings.TrimSpace(task.PrivateData.BillingConsumeState)
	if consumeState != model.TaskBillingConsumeStateRecorded {
		pre := task.BillingPreConsumed
		if pre == 0 {
			pre = task.PrivateData.BillingPreConsumed
		}
		actual := task.BillingSettleQuota
		if actual == 0 {
			actual = task.PrivateData.BillingSettleQuota
		}
		// The legacy unknown marker is only safe when no funding delta existed;
		// no affiliate replay was needed in that case.
		if consumeState != model.TaskBillingConsumeStateUnknown || actual != pre {
			return fmt.Errorf("billing consume receipt is incomplete")
		}
	}
	if !task.PrivateData.BillingLogRecorded {
		return fmt.Errorf("billing log receipt is incomplete")
	}
	if !task.PrivateData.BillingUsageRecorded {
		return fmt.Errorf("billing usage receipt is incomplete")
	}
	return nil
}

// SettleTaskBillingAfterInsert settles submit-time billing and records compensation state.
// Used by RelayTask after durable Insert.
func SettleTaskBillingAfterInsert(c *gin.Context, task *model.Task, relayInfo *relaycommon.RelayInfo, actualQuota int) {
	if task == nil || relayInfo == nil {
		return
	}
	if relayInfo.Billing != nil {
		if err := settleTaskBillingAfterInsertDurable(task, relayInfo, actualQuota); err != nil {
			common.SysError(fmt.Sprintf("settle task billing error after insert task_id=%s: %s", task.TaskID, err.Error()))
			return
		}
		return
	}
	if setter, ok := relayInfo.Billing.(interface{ SetConsumedEventID(string) }); ok {
		setter.SetConsumedEventID(task.PrivateData.BillingConsumeEventID)
	}
	settleErr := SettleBilling(c, relayInfo, actualQuota)
	if markErr := MarkTaskBillingSettleOutcome(task, relayInfo, actualQuota, settleErr); markErr != nil {
		common.SysError(fmt.Sprintf(
			"failed to persist task billing settle outcome task_id=%s: %s (settleErr=%v)",
			task.TaskID, markErr.Error(), settleErr,
		))
	}
	if settleErr != nil {
		common.SysError(fmt.Sprintf("settle task billing error after insert task_id=%s: %s", task.TaskID, settleErr.Error()))
		return
	}
	preConsumed := task.PrivateData.BillingPreConsumed
	if preConsumed == 0 {
		preConsumed = task.BillingPreConsumed
	}
	if err := finalizeTaskBillingSettle(context.Background(), task, preConsumed, actualQuota, actualQuota-preConsumed); err != nil {
		common.SysError(fmt.Sprintf("finalize task billing error after insert task_id=%s: %s", task.TaskID, err.Error()))
	}
}

func settleTaskBillingAfterInsertDurable(task *model.Task, relayInfo *relaycommon.RelayInfo, actualQuota int) error {
	if task == nil || relayInfo == nil || relayInfo.Billing == nil {
		return fmt.Errorf("subscription task billing context is incomplete")
	}
	preConsumed := relayInfo.Billing.GetPreConsumedQuota()
	task.PrivateData.BillingPreConsumed = preConsumed
	task.PrivateData.BillingSettleQuota = actualQuota
	task.SyncBillingSettleFromPrivateData()
	delta := actualQuota - preConsumed
	if err := taskAdjustFundingAndAffiliate(task, delta, actualQuota); err != nil {
		return persistTaskBillingFailure(task, preConsumed, actualQuota, false, false, err)
	}
	task.PrivateData.BillingFundingApplied = true
	task.PrivateData.BillingConsumeState = model.TaskBillingConsumeStateRecorded
	task.PrivateData.BillingSettleStatus = model.TaskBillingSettleFundingDone
	task.PrivateData.BillingSettleLastErr = ""
	task.PrivateData.BillingSettleNextAt = 0
	task.SyncBillingSettleFromPrivateData()
	if err := task.Update(); err != nil {
		return err
	}
	if err := taskAdjustTokenQuota(context.Background(), task, delta); err != nil {
		return persistTaskBillingFailure(task, preConsumed, actualQuota, true, false, err)
	}
	task.PrivateData.BillingTokenApplied = true
	task.PrivateData.BillingSettleStatus = model.TaskBillingSettleFinalizing
	task.PrivateData.BillingFundingApplied = true
	task.PrivateData.BillingSettleLastErr = ""
	task.PrivateData.BillingSettleNextAt = 0
	task.SyncBillingSettleFromPrivateData()
	if err := task.Update(); err != nil {
		return persistTaskBillingFailure(task, preConsumed, actualQuota, true, true, err)
	}
	return finalizeTaskBillingSettle(context.Background(), task, preConsumed, actualQuota, delta)
}

// settleSubscriptionTaskAfterInsert is kept as a narrow compatibility wrapper
// for package callers; all durable task funding sources use the same staged
// receipt state machine now.
func settleSubscriptionTaskAfterInsert(task *model.Task, relayInfo *relaycommon.RelayInfo, actualQuota int) error {
	return settleTaskBillingAfterInsertDurable(task, relayInfo, actualQuota)
}

func persistTaskBillingFailure(task *model.Task, preConsumed int, actualQuota int, fundingApplied bool, tokenApplied bool, cause error) error {
	if task == nil || cause == nil {
		return cause
	}
	pd := task.PrivateData
	pd.BillingPreConsumed = preConsumed
	pd.BillingSettleQuota = actualQuota
	pd.BillingSettleStatus = model.TaskBillingSettlePending
	if fundingApplied {
		pd.BillingSettleStatus = model.TaskBillingSettleFundingDone
	}
	pd.BillingFundingApplied = fundingApplied
	pd.BillingTokenApplied = tokenApplied
	pd.BillingSettleAttempts = 0
	pd.BillingSettleLastErr = cause.Error()
	pd.BillingSettleNextAt = time.Now().Add(taskBillingSettleBaseDelay).Unix()
	if fundingApplied {
		pd.BillingConsumeState = model.TaskBillingConsumeStateRecorded
	}
	task.PrivateData = pd
	if err := task.Update(); err != nil {
		return fmt.Errorf("%w; persist task billing failure: %v", cause, err)
	}
	return cause
}

// RequeueTaskBillingSettle resets abandoned/failed settle for another compensation cycle.
// Resumes from funding_done when BillingFundingApplied is set (avoids double funding).
func RequeueTaskBillingSettle(task *model.Task) error {
	if task == nil {
		return fmt.Errorf("task is nil")
	}
	st := strings.TrimSpace(task.EffectiveBillingSettleStatus())
	if st != model.TaskBillingSettleAbandoned && st != model.TaskBillingSettlePending &&
		st != model.TaskBillingSettleFundingDone && st != model.TaskBillingSettleFinalizing {
		return fmt.Errorf("task settle status %q is not requeueable", st)
	}
	pd := task.PrivateData
	if st == model.TaskBillingSettleFinalizing {
		pd.BillingFundingApplied = true
		pd.BillingSettleStatus = model.TaskBillingSettleFinalizing
	} else if task.EffectiveBillingFundingApplied() || st == model.TaskBillingSettleFundingDone {
		pd.BillingFundingApplied = true
		pd.BillingSettleStatus = model.TaskBillingSettleFundingDone
	} else {
		pd.BillingSettleStatus = model.TaskBillingSettlePending
	}
	pd.BillingSettleAttempts = 0
	pd.BillingSettleNextAt = time.Now().Unix()
	if pd.BillingSettleLastErr != "" {
		pd.BillingSettleLastErr = "requeued: " + pd.BillingSettleLastErr
	} else if task.BillingSettleLastErr != "" {
		pd.BillingSettleLastErr = "requeued: " + task.BillingSettleLastErr
	} else {
		pd.BillingSettleLastErr = "requeued by admin"
	}
	// Preserve pre/actual from columns if private empty.
	if pd.BillingPreConsumed == 0 {
		pd.BillingPreConsumed = task.BillingPreConsumed
	}
	if pd.BillingSettleQuota == 0 {
		pd.BillingSettleQuota = task.BillingSettleQuota
	}
	task.PrivateData = pd
	return task.Update()
}
