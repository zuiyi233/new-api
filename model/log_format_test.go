package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestFormatUserLogsStripsQuotaSaturation(t *testing.T) {
	other := common.MapToJsonStr(map[string]interface{}{
		"model_price": 0.004,
		"admin_info": map[string]interface{}{
			"quota_saturation": map[string]interface{}{
				"op":      "QuotaFromDecimal",
				"kind":    "overflow",
				"clamped": common.MaxQuota,
			},
		},
	})
	logs := []*Log{{Other: other}}

	formatUserLogs(logs, 0)

	parsed, err := common.StrToMap(logs[0].Other)
	require.NoError(t, err)
	_, hasAdminInfo := parsed["admin_info"]
	require.False(t, hasAdminInfo)
	require.Contains(t, parsed, "model_price")
}

func TestFormatUserLogsSanitizesStreamStatusForOwner(t *testing.T) {
	other := common.MapToJsonStr(map[string]interface{}{
		"model_price": 0.004,
		"stream_status": map[string]interface{}{
			"status":      "error",
			"end_reason":  "timeout",
			"error_count": 2,
			"end_error":   "sensitive stream end detail",
			"errors":      []string{"first detail", "second detail"},
		},
	})
	logs := []*Log{{Other: other}}

	formatUserLogs(logs, 0)

	parsed, err := common.StrToMap(logs[0].Other)
	require.NoError(t, err)
	streamStatus, ok := parsed["stream_status"].(map[string]interface{})
	require.True(t, ok, "stream_status must be exposed to the log owner")
	require.Equal(t, "error", streamStatus["status"])
	require.Equal(t, "timeout", streamStatus["end_reason"])
	require.Equal(t, float64(2), streamStatus["error_count"])
	require.NotContains(t, streamStatus, "end_error")
	require.NotContains(t, streamStatus, "errors")
}

func TestFormatUserLogsKeepsSafeStreamStatusWhenOnlySubsetPresent(t *testing.T) {
	other := common.MapToJsonStr(map[string]interface{}{
		"stream_status": map[string]interface{}{
			"status":     "ok",
			"end_reason": "done",
		},
	})
	logs := []*Log{{Other: other}}

	formatUserLogs(logs, 0)

	parsed, err := common.StrToMap(logs[0].Other)
	require.NoError(t, err)
	streamStatus, ok := parsed["stream_status"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "ok", streamStatus["status"])
	require.Equal(t, "done", streamStatus["end_reason"])
}
