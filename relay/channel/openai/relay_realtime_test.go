package openai

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// LOCAL-ONLY: the realtime usage aggregation must saturate instead of
// overflowing, and pending usage must never be silently dropped on any close
// path (see flushRealtimePendingUsage).

func TestAddRealtimeUsageSaturates(t *testing.T) {
	dst := &dto.RealtimeUsage{TotalTokens: common.MaxQuota - 1}
	src := &dto.RealtimeUsage{TotalTokens: 10}
	addRealtimeUsage(dst, src)
	assert.Equal(t, common.MaxQuota, dst.TotalTokens)
}

func TestHasRealtimeUsageSeesEveryBillableField(t *testing.T) {
	usage := &dto.RealtimeUsage{OutputTokenDetails: dto.OutputTokenDetails{ReasoningTokens: 7}}
	assert.True(t, hasRealtimeUsage(usage))
	assert.True(t, hasRealtimeUsage(&dto.RealtimeUsage{TotalTokens: 1}))
	assert.False(t, hasRealtimeUsage(&dto.RealtimeUsage{}))
	assert.False(t, hasRealtimeUsage(nil))
}

func TestCloneRealtimeUsageDoesNotShareStorage(t *testing.T) {
	usage := &dto.RealtimeUsage{
		TotalTokens:  100,
		InputTokens:  40,
		OutputTokens: 60,
	}
	clone := cloneRealtimeUsage(usage)
	require.NotNil(t, clone)
	addRealtimeUsage(clone, &dto.RealtimeUsage{TotalTokens: 1})
	assert.Equal(t, 100, usage.TotalTokens)
	assert.Equal(t, 101, clone.TotalTokens)
}

func TestNonEmptyRealtimeUsage(t *testing.T) {
	assert.Nil(t, nonEmptyRealtimeUsage(&dto.RealtimeUsage{}))
	assert.Nil(t, nonEmptyRealtimeUsage(nil))
	assert.Equal(t, 5, nonEmptyRealtimeUsage(&dto.RealtimeUsage{InputTokens: 5}).InputTokens)
}
