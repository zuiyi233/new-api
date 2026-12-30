package egress

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
)

const ProbeTaskType = "ext_egress_probe"

var _ service.ScheduledSystemTaskHandler = (*probeHandler)(nil)

type EgressProbeTaskResult struct {
	Total     int `json:"total"`
	Probed    int `json:"probed"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
}

type probeHandler struct{}

func newProbeHandler() *probeHandler {
	return &probeHandler{}
}

func (*probeHandler) Type() string {
	return ProbeTaskType
}

func (*probeHandler) Enabled() bool {
	return true
}

func (*probeHandler) Interval() time.Duration {
	return egressProbeInterval()
}

func (*probeHandler) NewPayload() any {
	return nil
}

func (h *probeHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	if ctx == nil {
		ctx = context.Background()
	}
	if task == nil {
		common.SysError(common.LogText("egress probe task is nil"))
		return
	}
	result, err := runEgressProbeTask(ctx)
	status := model.SystemTaskStatusSucceeded
	errorMessage := ""
	if err != nil {
		status = model.SystemTaskStatusFailed
		errorMessage = err.Error()
	}
	if finishErr := model.FinishSystemTask(task.TaskID, runnerID, status, result, errorMessage); finishErr != nil {
		common.SysError(common.LogText("egress probe failed to persist task result: %s", finishErr.Error()))
	}
}

func runEgressProbeTask(ctx context.Context) (EgressProbeTaskResult, error) {
	result := EgressProbeTaskResult{}
	if model.DB == nil {
		return result, errors.New("database is not initialized")
	}
	nodes, err := ListEgressNodes()
	if err != nil {
		return result, fmt.Errorf("list egress nodes: %w", err)
	}
	result.Total = len(nodes)
	for i := range nodes {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		node := &nodes[i]
		if !node.Enabled {
			continue
		}
		if ok, _ := CanProbeEgressNodeFromCurrentNode(node); !ok {
			continue
		}
		result.Probed++
		probeResult := ProbeEgressNode(ctx, node)
		if probeResult.Success {
			result.Succeeded++
			continue
		}
		result.Failed++
		common.SysLog(common.LogText("egress probe failed: id=%s status=%d error=%s", probeResult.EgressID, probeResult.StatusCode, probeResult.Error))
	}
	return result, nil
}

func startEgressHeartbeatJob(ctx context.Context) func() {
	jobCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runEgressHeartbeatOnce()
		ticker := time.NewTicker(egressHeartbeatInterval())
		defer ticker.Stop()
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-ticker.C:
				runEgressHeartbeatOnce()
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

func runEgressHeartbeatOnce() {
	if model.DB == nil {
		common.SysLog(common.LogText("egress heartbeat skipped: database is not initialized"))
		return
	}
	if err := RegisterCurrentEgressNodeHeartbeat(); err != nil {
		common.SysLog(common.LogText("failed to register egress node heartbeat: %s", err.Error()))
	}
}
