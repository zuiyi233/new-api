package egress

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

type egressNodeRuntimeState struct {
	CooldownUntil       int64
	SuccessCount        int64
	FailureCount        int64
	LimitHitCount       int64
	LastProbeAt         int64
	LastProbeSuccess    bool
	LastProbeStatusCode int
	LastProbeError      string
}

type EgressRuntimeStatus struct {
	Status                   string `json:"status"`
	Cooling                  bool   `json:"cooling"`
	CooldownRemainingSeconds int64  `json:"cooldown_remaining_seconds"`
	SuccessCount             int64  `json:"success_count"`
	FailureCount             int64  `json:"failure_count"`
	LimitHitCount            int64  `json:"limit_hit_count"`
	ConcurrencyInflight      int64  `json:"concurrency_inflight"`
	ConcurrencyRemaining     int64  `json:"concurrency_remaining"`
	RpsCurrent               int64  `json:"rps_current"`
	RpsRemaining             int64  `json:"rps_remaining"`
	RpmCurrent               int64  `json:"rpm_current"`
	RpmRemaining             int64  `json:"rpm_remaining"`
	LastProbeAt              int64  `json:"last_probe_at"`
	LastProbeSuccess         bool   `json:"last_probe_success"`
	LastProbeStatusCode      int    `json:"last_probe_status_code"`
	LastProbeError           string `json:"last_probe_error"`
}

type egressRuntimeStateStore struct {
	mu    sync.Mutex
	state map[string]egressNodeRuntimeState
}

var egressRuntimeState = &egressRuntimeStateStore{
	state: make(map[string]egressNodeRuntimeState),
}

func RecordEgressSuccess(resolution *EgressResolution) {
	if resolution == nil || resolution.EgressID == "" {
		return
	}
	if common.RedisEnabled && common.RDB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		key := egressStatsKey(resolution.EgressID)
		_ = common.RDB.HIncrBy(ctx, key, "success", 1).Err()
		_ = common.RDB.Expire(ctx, key, 24*time.Hour).Err()
		return
	}
	egressRuntimeState.mu.Lock()
	defer egressRuntimeState.mu.Unlock()
	state := egressRuntimeState.state[resolution.EgressID]
	state.SuccessCount++
	egressRuntimeState.state[resolution.EgressID] = state
}

func RecordEgressFailure(resolution *EgressResolution) {
	if resolution == nil || resolution.EgressID == "" {
		return
	}
	cooldownSeconds := GetSetting().DefaultFailureCooldownSeconds
	if resolution.Node != nil && resolution.Node.FailureCooldownSeconds > 0 {
		cooldownSeconds = resolution.Node.FailureCooldownSeconds
	}
	until := time.Now().Add(time.Duration(cooldownSeconds) * time.Second).Unix()
	if common.RedisEnabled && common.RDB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = common.RDB.HIncrBy(ctx, egressStatsKey(resolution.EgressID), "failure", 1).Err()
		_ = common.RDB.Set(ctx, egressCooldownKey(resolution.EgressID), until, time.Duration(cooldownSeconds)*time.Second).Err()
		_ = common.RDB.Expire(ctx, egressStatsKey(resolution.EgressID), 24*time.Hour).Err()
		return
	}
	egressRuntimeState.mu.Lock()
	defer egressRuntimeState.mu.Unlock()
	state := egressRuntimeState.state[resolution.EgressID]
	state.FailureCount++
	state.CooldownUntil = until
	egressRuntimeState.state[resolution.EgressID] = state
}

func RecordEgressLimitHit(egressID string) {
	egressID = NormalizeEgressNodeID(egressID)
	if egressID == "" {
		return
	}
	now := time.Now().Unix()
	if common.RedisEnabled && common.RDB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		key := egressStatsKey(egressID)
		_ = common.RDB.HIncrBy(ctx, key, "limit_hit", 1).Err()
		_ = common.RDB.HSet(ctx, key, "last_limit_hit_at", now).Err()
		_ = common.RDB.Expire(ctx, key, 24*time.Hour).Err()
		return
	}
	egressRuntimeState.mu.Lock()
	defer egressRuntimeState.mu.Unlock()
	state := egressRuntimeState.state[egressID]
	state.LimitHitCount++
	egressRuntimeState.state[egressID] = state
}

func RecordEgressProbeResult(egressID string, statusCode int, probeErr error) {
	egressID = NormalizeEgressNodeID(egressID)
	if egressID == "" {
		return
	}
	now := time.Now().Unix()
	success := probeErr == nil && statusCode >= 200 && statusCode < 300
	errMessage := ""
	if probeErr != nil {
		errMessage = probeErr.Error()
	}
	_ = UpdateEgressNodeProbeResult(egressID, statusCode, success, errMessage, now)
	if common.RedisEnabled && common.RDB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		key := egressStatsKey(egressID)
		values := map[string]any{
			"last_probe_at":          now,
			"last_probe_success":     boolToInt64(success),
			"last_probe_status_code": statusCode,
			"last_probe_error":       errMessage,
		}
		_ = common.RDB.HSet(ctx, key, values).Err()
		_ = common.RDB.Expire(ctx, key, 24*time.Hour).Err()
		return
	}
	egressRuntimeState.mu.Lock()
	defer egressRuntimeState.mu.Unlock()
	state := egressRuntimeState.state[egressID]
	state.LastProbeAt = now
	state.LastProbeSuccess = success
	state.LastProbeStatusCode = statusCode
	state.LastProbeError = errMessage
	egressRuntimeState.state[egressID] = state
}

func IsEgressNodeCooling(id string) (bool, int64) {
	id = NormalizeEgressNodeID(id)
	if id == "" {
		return false, 0
	}
	now := time.Now().Unix()
	if common.RedisEnabled && common.RDB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		raw, err := common.RDB.Get(ctx, egressCooldownKey(id)).Result()
		if err != nil || raw == "" {
			return false, 0
		}
		var until int64
		if _, scanErr := fmt.Sscan(raw, &until); scanErr != nil {
			return false, 0
		}
		if until <= now {
			return false, 0
		}
		return true, until - now
	}
	egressRuntimeState.mu.Lock()
	defer egressRuntimeState.mu.Unlock()
	state := egressRuntimeState.state[id]
	if state.CooldownUntil <= now {
		return false, 0
	}
	return true, state.CooldownUntil - now
}

func GetEgressRuntimeStatus(id string) EgressRuntimeStatus {
	id = NormalizeEgressNodeID(id)
	node, err := GetEgressNodeByID(id)
	if err == nil && node != nil {
		return GetEgressRuntimeStatusForNode(node)
	}
	return getEgressRuntimeStatus(id, nil)
}

func GetEgressRuntimeStatusForNode(node *EgressNode) EgressRuntimeStatus {
	if node == nil {
		return EgressRuntimeStatus{Status: "unknown"}
	}
	return getEgressRuntimeStatus(node.Id, node)
}

func getEgressRuntimeStatus(id string, node *EgressNode) EgressRuntimeStatus {
	id = NormalizeEgressNodeID(id)
	status := EgressRuntimeStatus{Status: "available"}
	if id == "" {
		status.Status = "unknown"
		return status
	}
	cooling, remaining := IsEgressNodeCooling(id)
	status.Cooling = cooling
	status.CooldownRemainingSeconds = remaining
	if cooling {
		status.Status = "cooling"
	}
	if node != nil {
		status.LastProbeAt = node.LastProbeAt
		status.LastProbeSuccess = node.LastProbeSuccess
		status.LastProbeStatusCode = node.LastProbeStatusCode
		status.LastProbeError = node.LastProbeError
		status.fillLimitUsage(node)
	}
	if common.RedisEnabled && common.RDB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		values, err := common.RDB.HGetAll(ctx, egressStatsKey(id)).Result()
		if err == nil {
			status.SuccessCount = parseInt64MapValue(values, "success")
			status.FailureCount = parseInt64MapValue(values, "failure")
			status.LimitHitCount = parseInt64MapValue(values, "limit_hit")
			status.LastProbeAt = parseInt64MapValue(values, "last_probe_at")
			status.LastProbeSuccess = parseInt64MapValue(values, "last_probe_success") == 1
			status.LastProbeStatusCode = int(parseInt64MapValue(values, "last_probe_status_code"))
			status.LastProbeError = values["last_probe_error"]
		}
		return status
	}
	egressRuntimeState.mu.Lock()
	defer egressRuntimeState.mu.Unlock()
	state := egressRuntimeState.state[id]
	status.SuccessCount = state.SuccessCount
	status.FailureCount = state.FailureCount
	status.LimitHitCount = state.LimitHitCount
	status.LastProbeAt = state.LastProbeAt
	status.LastProbeSuccess = state.LastProbeSuccess
	status.LastProbeStatusCode = state.LastProbeStatusCode
	status.LastProbeError = state.LastProbeError
	return status
}

func (status *EgressRuntimeStatus) fillLimitUsage(node *EgressNode) {
	if status == nil || node == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if node.MaxConcurrency > 0 {
		status.ConcurrencyInflight = getEgressConcurrencyInflight(ctx, node.Id)
		status.ConcurrencyRemaining = remainingLimit(node.MaxConcurrency, status.ConcurrencyInflight)
	}
	if node.MaxRps > 0 {
		status.RpsCurrent = getEgressRateWindowCount(ctx, node.Id, "second", int64(time.Second/time.Millisecond))
		status.RpsRemaining = remainingLimit(node.MaxRps, status.RpsCurrent)
	}
	if node.MaxRpm > 0 {
		status.RpmCurrent = getEgressRateWindowCount(ctx, node.Id, "minute", int64(time.Minute/time.Millisecond))
		status.RpmRemaining = remainingLimit(node.MaxRpm, status.RpmCurrent)
	}
}

func egressStatsKey(id string) string {
	return fmt.Sprintf("egress:%s:stats", NormalizeEgressNodeID(id))
}

func egressCooldownKey(id string) string {
	return fmt.Sprintf("egress:%s:cooldown_until", NormalizeEgressNodeID(id))
}

func parseInt64MapValue(values map[string]string, key string) int64 {
	var out int64
	_, _ = fmt.Sscan(values[key], &out)
	return out
}

func boolToInt64(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

func remainingLimit(limit int, current int64) int64 {
	if limit <= 0 {
		return 0
	}
	remaining := int64(limit) - current
	if remaining < 0 {
		return 0
	}
	return remaining
}

func ForgetEgressRuntimeState(id string) {
	id = NormalizeEgressNodeID(id)
	if id == "" {
		return
	}
	if common.RedisEnabled && common.RDB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = common.RDB.Del(ctx, egressStatsKey(id), egressCooldownKey(id)).Err()
		return
	}
	egressRuntimeState.mu.Lock()
	defer egressRuntimeState.mu.Unlock()
	delete(egressRuntimeState.state, id)
}

func ResetEgressRuntimeStateForTest() {
	egressRuntimeState.mu.Lock()
	defer egressRuntimeState.mu.Unlock()
	egressRuntimeState.state = make(map[string]egressNodeRuntimeState)
}
