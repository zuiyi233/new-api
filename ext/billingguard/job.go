package billingguard

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
)

const AuditTaskType = "ext_billingguard_audit"

type AuditResult struct {
	CreatedCount int `json:"created_count"`
	Scanned      int `json:"scanned"`
}

var _ service.ScheduledSystemTaskHandler = (*auditHandler)(nil)

type auditHandler struct{}

func newAuditHandler() *auditHandler {
	return &auditHandler{}
}

func (*auditHandler) Type() string {
	return AuditTaskType
}

func (*auditHandler) Enabled() bool {
	return GetSetting().Enabled
}

func (*auditHandler) Interval() time.Duration {
	return time.Duration(GetSetting().AuditIntervalSeconds) * time.Second
}

func (*auditHandler) NewPayload() any {
	return nil
}

func (h *auditHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	if ctx == nil {
		ctx = context.Background()
	}
	if task == nil {
		common.SysError(common.LogText("billing guard audit task is nil"))
		return
	}
	createdCount, scanned, err := AuditRecentFailedRequests(ctx)
	result := AuditResult{CreatedCount: createdCount, Scanned: scanned}
	if err != nil {
		common.SysError(common.LogText("billing guard audit task failed: %s", err.Error()))
		if finishErr := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusFailed, result, err.Error()); finishErr != nil {
			common.SysError(common.LogText("billing guard audit mark failed error: %s", finishErr.Error()))
		}
		return
	}
	if finishErr := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, result, ""); finishErr != nil {
		common.SysError(common.LogText("billing guard audit mark succeeded error: %s", finishErr.Error()))
	}
}
