package oidcidp

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
)

const CleanupTaskType = "ext_oidcidp_cleanup"

var _ service.ScheduledSystemTaskHandler = (*cleanupHandler)(nil)

type cleanupHandler struct{}

func (*cleanupHandler) Type() string {
	return CleanupTaskType
}

func (*cleanupHandler) Enabled() bool {
	return GetSetting().Enabled
}

func (*cleanupHandler) Interval() time.Duration {
	return GetSetting().cleanupInterval()
}

func (*cleanupHandler) NewPayload() any {
	return nil
}

func (*cleanupHandler) Run(_ context.Context, task *model.SystemTask, runnerID string) {
	if task == nil {
		common.SysError(common.LogText("oidc cleanup task is nil"))
		return
	}
	result, err := CleanupExpiredOIDCProviderData(time.Now())
	if err != nil {
		common.SysError(common.LogText("oidc cleanup failed: %s", err.Error()))
		if finishErr := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusFailed, nil, err.Error()); finishErr != nil {
			common.SysError(common.LogText("oidc cleanup mark failed error: %s", finishErr.Error()))
		}
		return
	}
	if finishErr := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, result, ""); finishErr != nil {
		common.SysError(common.LogText("oidc cleanup mark succeeded error: %s", finishErr.Error()))
	}
}
