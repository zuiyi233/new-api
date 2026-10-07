package controller

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const taskBillingAlertScanWindow = 30 * 24 * time.Hour

type taskBillingSettleAlertDTO struct {
	ID                    int64  `json:"id"`
	TaskID                string `json:"task_id"`
	UserId                int    `json:"user_id"`
	ChannelId             int    `json:"channel_id"`
	Platform              string `json:"platform"`
	Action                string `json:"action"`
	Status                string `json:"status"`
	Quota                 int    `json:"quota"`
	CreatedAt             int64  `json:"created_at"`
	BillingSettleStatus   string `json:"billing_settle_status"`
	BillingPreConsumed    int    `json:"billing_pre_consumed"`
	BillingSettleQuota    int    `json:"billing_settle_quota"`
	BillingSettleAttempts int    `json:"billing_settle_attempts"`
	BillingSettleNextAt   int64  `json:"billing_settle_next_at"`
	BillingSettleLastErr  string `json:"billing_settle_last_err"`
	BillingFundingApplied bool   `json:"billing_funding_applied"`
	BillingSource         string `json:"billing_source,omitempty"`
	SubscriptionId        int    `json:"subscription_id,omitempty"`
	TokenId               int    `json:"token_id,omitempty"`
}

func taskToBillingSettleAlertDTO(t *model.Task) taskBillingSettleAlertDTO {
	if t == nil {
		return taskBillingSettleAlertDTO{}
	}
	pd := t.PrivateData
	status := t.EffectiveBillingSettleStatus()
	pre := t.BillingPreConsumed
	if pre == 0 {
		pre = pd.BillingPreConsumed
	}
	quota := t.BillingSettleQuota
	if quota == 0 {
		quota = pd.BillingSettleQuota
	}
	attempts := t.BillingSettleAttempts
	if attempts == 0 {
		attempts = pd.BillingSettleAttempts
	}
	nextAt := t.BillingSettleNextAt
	if nextAt == 0 {
		nextAt = pd.BillingSettleNextAt
	}
	lastErr := t.BillingSettleLastErr
	if lastErr == "" {
		lastErr = pd.BillingSettleLastErr
	}
	return taskBillingSettleAlertDTO{
		ID:                    t.ID,
		TaskID:                t.TaskID,
		UserId:                t.UserId,
		ChannelId:             t.ChannelId,
		Platform:              string(t.Platform),
		Action:                t.Action,
		Status:                string(t.Status),
		Quota:                 t.Quota,
		CreatedAt:             t.CreatedAt,
		BillingSettleStatus:   status,
		BillingPreConsumed:    pre,
		BillingSettleQuota:    quota,
		BillingSettleAttempts: attempts,
		BillingSettleNextAt:   nextAt,
		BillingSettleLastErr:  lastErr,
		BillingFundingApplied: t.EffectiveBillingFundingApplied(),
		BillingSource:         pd.BillingSource,
		SubscriptionId:        pd.SubscriptionId,
		TokenId:               pd.TokenId,
	}
}

// GetTaskBillingSettleAlerts returns settle compensation alerts with true SQL pagination.
// Admin only. Query: status=abandoned|pending|all (default abandoned), page, page_size.
//
// When does a row appear?
// Only for async task submit (video/Suno/etc.): Insert succeeded but SettleBilling failed
// (e.g. DB/token error after pre-consume). Normal chat/completions never write here.
// Successful settles mark done and do not show as abandoned.
func GetTaskBillingSettleAlerts(c *gin.Context) {
	statusFilter := c.DefaultQuery("status", model.TaskBillingSettleAbandoned)
	pageInfo := common.GetPageQuery(c)
	if page, err := strconv.Atoi(c.Query("page")); err == nil && page > 0 {
		pageInfo.Page = page
	}
	limit := pageInfo.GetPageSize()
	if limit <= 0 {
		limit = 20
	}
	offset := pageInfo.GetStartIdx()
	createdAfter := time.Now().Add(-taskBillingAlertScanWindow).Unix()

	var statuses []string
	switch statusFilter {
	case "pending":
		statuses = []string{
			model.TaskBillingSettlePending,
			model.TaskBillingSettleFundingDone,
			model.TaskBillingSettleFinalizing,
		}
	case "all":
		statuses = []string{
			model.TaskBillingSettlePending,
			model.TaskBillingSettleFundingDone,
			model.TaskBillingSettleFinalizing,
			model.TaskBillingSettleAbandoned,
		}
	default:
		statuses = []string{model.TaskBillingSettleAbandoned}
	}

	tasks, total, err := model.ListTasksByBillingSettleStatusPaged(statuses, createdAfter, offset, limit, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	abandonedCount, errAb := model.CountTasksByBillingSettleStatus(createdAfter, model.TaskBillingSettleAbandoned)
	pendingCount, errPe := model.CountTasksByBillingSettleStatus(
		createdAfter,
		model.TaskBillingSettlePending,
		model.TaskBillingSettleFundingDone,
		model.TaskBillingSettleFinalizing,
	)
	if errAb != nil {
		common.ApiError(c, errAb)
		return
	}
	if errPe != nil {
		common.ApiError(c, errPe)
		return
	}

	items := make([]taskBillingSettleAlertDTO, 0, len(tasks))
	for _, t := range tasks {
		items = append(items, taskToBillingSettleAlertDTO(t))
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(items)
	common.ApiSuccess(c, gin.H{
		"page":             pageInfo.GetPage(),
		"page_size":        pageInfo.GetPageSize(),
		"total":            total,
		"items":            items,
		"abandoned_count":  abandonedCount,
		"pending_count":    pendingCount,
		"status_filter":    statusFilter,
		"scan_window_days": int(taskBillingAlertScanWindow.Hours() / 24),
		// Help operators understand empty lists are normal when settle never fails.
		"trigger_hint": "Only async task submits with failed post-insert settle appear here. Chat/completions never create these alerts.",
	})
}

// RetryTaskBillingSettleAlert re-queues an abandoned (or failed) settle for compensation.
func RetryTaskBillingSettleAlert(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "invalid task id"})
		return
	}
	task, err := model.GetTaskByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) || err.Error() == "task not found" {
			c.JSON(http.StatusOK, gin.H{"success": false, "message": "task not found"})
			return
		}
		common.ApiError(c, err)
		return
	}
	if err := service.RequeueTaskBillingSettle(task); err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": err.Error()})
		return
	}
	service.ProcessPendingTaskBillingSettles(c.Request.Context())
	updated, _ := model.GetTaskByID(id)
	common.ApiSuccess(c, taskToBillingSettleAlertDTO(updated))
}

// AckTaskBillingSettleAlert marks abandoned settle as operator-acknowledged (done).
// Body optional: { "note": "manual reconcile", "force": false }
func AckTaskBillingSettleAlert(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "invalid task id"})
		return
	}
	var req struct {
		Note  string `json:"note"`
		Force bool   `json:"force"`
	}
	_ = c.ShouldBindJSON(&req)

	task, err := model.GetTaskByID(id)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "task not found"})
		return
	}
	st := task.EffectiveBillingSettleStatus()
	switch st {
	case model.TaskBillingSettleAbandoned:
		if err := service.ValidateTaskBillingSettleAcknowledgement(task); err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "cannot acknowledge abandoned settlement: " + err.Error(),
			})
			return
		}
	case model.TaskBillingSettlePending, model.TaskBillingSettleFundingDone, model.TaskBillingSettleFinalizing:
		// These states still have retryable accounting work. Do not let force=true
		// bypass the durable log/usage finalizer and mark the task done.
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "only abandoned alerts can be acknowledged; retry is required while settlement is open",
		})
		return
	default:
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "task has no open settle alert"})
		return
	}
	pd := task.PrivateData
	pd.BillingSettleStatus = model.TaskBillingSettleDone
	pd.BillingSettleNextAt = 0
	if req.Note != "" {
		pd.BillingSettleLastErr = "acked: " + req.Note
	} else {
		pd.BillingSettleLastErr = "acked by admin"
	}
	task.PrivateData = pd
	if err := task.Update(); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, taskToBillingSettleAlertDTO(task))
}
