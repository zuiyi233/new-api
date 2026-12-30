package checkin

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
)

const (
	RecoveryTaskType              = "ext_checkin_recovery"
	recoveryTaskInterval          = time.Minute
	recoveryBatchSize             = 100
	checkinSettingRefreshInterval = 5 * time.Second
)

type RecoveryTaskResult struct {
	Scanned   int `json:"scanned"`
	Processed int `json:"processed"`
	Failed    int `json:"failed"`
}

type recoveryHandler struct{}

var _ service.ScheduledSystemTaskHandler = (*recoveryHandler)(nil)

func newRecoveryHandler() *recoveryHandler {
	return &recoveryHandler{}
}

func (*recoveryHandler) Type() string {
	return RecoveryTaskType
}

func (*recoveryHandler) Enabled() bool {
	return true
}

func (*recoveryHandler) Interval() time.Duration {
	return recoveryTaskInterval
}

func (*recoveryHandler) NewPayload() any {
	return nil
}

func (h *recoveryHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	if ctx == nil {
		ctx = context.Background()
	}
	if task == nil {
		common.SysError(common.LogText("checkin recovery task is nil"))
		return
	}
	result, err := runCheckinRecovery(ctx)
	if err != nil {
		common.SysError(common.LogText("checkin recovery task failed: %s", err.Error()))
		if finishErr := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusFailed, result, err.Error()); finishErr != nil {
			common.SysError(common.LogText("checkin recovery task mark failed error: %s", finishErr.Error()))
		}
		return
	}
	if finishErr := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, result, ""); finishErr != nil {
		common.SysError(common.LogText("checkin recovery task mark succeeded error: %s", finishErr.Error()))
	}
}

func runCheckinRecovery(ctx context.Context) (RecoveryTaskResult, error) {
	var result RecoveryTaskResult
	if err := ctx.Err(); err != nil {
		return result, err
	}
	rows, err := listPendingCheckinExtRows(model.DB, 0, recoveryBatchSize)
	if err != nil {
		return result, err
	}
	result.Scanned = len(rows)
	var failures []string
	for i := range rows {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if err := reconcileCheckinExtRow(rows[i].CheckinId); err != nil {
			result.Failed++
			failures = append(failures, err.Error())
			common.SysError(common.LogText("checkin recovery row failed: checkinId=%d err=%s",
				rows[i].CheckinId, err.Error()))
			continue
		}
		result.Processed++
	}
	if len(failures) > 0 {
		return result, errors.New(strings.Join(failures, "; "))
	}
	return result, nil
}

func startCheckinSettingRefresh(ctx context.Context) func() {
	jobCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(checkinSettingRefreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-ticker.C:
				if err := RefreshCheckinSetting(); err != nil && jobCtx.Err() == nil {
					common.SysError(common.LogText("checkin: periodic checkin_setting refresh failed: %s", err.Error()))
				}
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

func StartJobs(ctx context.Context) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	service.RegisterSystemTaskHandler(newRecoveryHandler())
	return startCheckinSettingRefresh(ctx), nil
}
