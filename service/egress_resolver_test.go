package service

import (
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupEgressResolverTestDB(t *testing.T) {
	t.Helper()
	originalDB := model.DB
	originalRedisEnabled := common.RedisEnabled
	originalNodeName := common.NodeName
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.EgressNode{}))
	model.DB = db
	common.RedisEnabled = false
	channelConcurrencyLimiter = newChannelMemoryConcurrencyLimiter()
	egressRateLimiter = newEgressMemoryRateLimiter()
	egressRuntimeState = &egressRuntimeStateStore{state: make(map[string]egressNodeRuntimeState)}
	t.Cleanup(func() {
		model.DB = originalDB
		common.RedisEnabled = originalRedisEnabled
		common.NodeName = originalNodeName
		channelConcurrencyLimiter = newChannelMemoryConcurrencyLimiter()
		egressRateLimiter = newEgressMemoryRateLimiter()
		egressRuntimeState = &egressRuntimeStateStore{state: make(map[string]egressNodeRuntimeState)}
	})
}

func saveTestEgressNode(t *testing.T, id string, weight int, proxy string) *model.EgressNode {
	t.Helper()
	node := &model.EgressNode{
		Id:        id,
		Name:      id,
		Region:    id,
		ProxyUrl:  proxy,
		Enabled:   true,
		Weight:    weight,
		Source:    model.EgressNodeSourceManual,
		CreatedAt: 1,
	}
	require.NoError(t, model.SaveEgressNode(node))
	return node
}

func TestLoadEligibleEgressNodesSkipsNodeOutsideAllowedClusterScope(t *testing.T) {
	setupEgressResolverTestDB(t)
	common.NodeName = "tokyo"
	node := saveTestEgressNode(t, "local-telecom", 100, "http://172.22.22.161:18081")
	node.AllowedClusterNodeNames = "161,162,31"
	require.NoError(t, model.SaveEgressNode(node))

	nodes := loadEligibleEgressNodes([]string{"local-telecom"})

	require.Empty(t, nodes)
}

func TestResolveChannelEgressLegacyProxy(t *testing.T) {
	resolution, err := ResolveChannelEgress(dto.ChannelSettings{
		Proxy: "http://user:pass@example.com:8080",
	})

	require.NoError(t, err)
	require.Equal(t, "http://user:pass@example.com:8080", resolution.ProxyURL)
	require.Equal(t, "http://***@example.com:8080", resolution.ProxyMasked)
	require.Equal(t, EgressFallbackLegacyProxy, resolution.FallbackReason)
}

func TestResolveChannelEgressLegacyDirect(t *testing.T) {
	resolution, err := ResolveChannelEgress(dto.ChannelSettings{})

	require.NoError(t, err)
	require.Empty(t, resolution.ProxyURL)
	require.Equal(t, EgressFallbackDirect, resolution.FallbackReason)
}

func TestResolveChannelEgressDefaultModeIgnoresEgressIds(t *testing.T) {
	setupEgressResolverTestDB(t)
	saveTestEgressNode(t, "tokyo", 100, "http://127.0.0.1:8001")

	resolution, err := ResolveChannelEgress(dto.ChannelSettings{
		Proxy:      "http://legacy.example:8080",
		EgressMode: EgressModeDefault,
		EgressIds:  []string{"tokyo"},
	})

	require.NoError(t, err)
	require.Empty(t, resolution.EgressID)
	require.Equal(t, "http://legacy.example:8080", resolution.ProxyURL)
	require.Equal(t, EgressFallbackLegacyProxy, resolution.FallbackReason)
}

func TestApplyResolvedEgressOnlyMutatesReturnedSetting(t *testing.T) {
	setupEgressResolverTestDB(t)
	saveTestEgressNode(t, "tokyo", 100, "http://127.0.0.1:8001")

	defaultSetting := dto.ChannelSettings{
		Proxy:      "http://legacy.example:8080",
		EgressMode: EgressModeDefault,
	}
	fixedSetting := dto.ChannelSettings{
		EgressMode:     EgressModeFixed,
		EgressIds:      []string{"tokyo"},
		EgressRequired: true,
	}

	defaultResolution, err := ResolveChannelEgress(defaultSetting)
	require.NoError(t, err)
	fixedResolution, err := ResolveChannelEgress(fixedSetting)
	require.NoError(t, err)

	defaultResolved := ApplyResolvedEgressToSetting(defaultSetting, defaultResolution)
	fixedResolved := ApplyResolvedEgressToSetting(fixedSetting, fixedResolution)

	require.Equal(t, "http://legacy.example:8080", defaultResolved.Proxy)
	require.Empty(t, defaultResolved.MultiKeyEgressID)
	require.Equal(t, "http://127.0.0.1:8001", fixedResolved.Proxy)
	require.Equal(t, "tokyo", fixedResolved.MultiKeyEgressID)
	require.Empty(t, fixedSetting.Proxy)
	require.Empty(t, fixedSetting.MultiKeyEgressID)
}

func TestResolveChannelEgressFixedNode(t *testing.T) {
	setupEgressResolverTestDB(t)
	require.NoError(t, model.SaveEgressNode(&model.EgressNode{
		Id:        "Tokyo",
		Name:      "东京出口",
		Region:    "Tokyo",
		ProxyUrl:  "socks5://user:pass@127.0.0.1:1080",
		Enabled:   true,
		Weight:    100,
		Source:    model.EgressNodeSourceManual,
		CreatedAt: 1,
	}))

	resolution, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModeFixed,
		EgressIds:      []string{"Tokyo"},
		EgressRequired: true,
	})

	require.NoError(t, err)
	require.Equal(t, "tokyo", resolution.EgressID)
	require.Equal(t, "东京出口", resolution.EgressName)
	require.Equal(t, "socks5://user:pass@127.0.0.1:1080", resolution.ProxyURL)
	require.Equal(t, "socks5://***@127.0.0.1:1080", resolution.ProxyMasked)
}

func TestResolveChannelEgressFixedMissingFallback(t *testing.T) {
	setupEgressResolverTestDB(t)

	resolution, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode: EgressModeFixed,
		EgressIds:  []string{"missing"},
		Proxy:      "http://127.0.0.1:8080",
	})

	require.NoError(t, err)
	require.Equal(t, "http://127.0.0.1:8080", resolution.ProxyURL)
	require.Equal(t, EgressFallbackLegacyProxy, resolution.FallbackReason)
}

func TestResolveChannelEgressFixedMissingRequired(t *testing.T) {
	setupEgressResolverTestDB(t)

	_, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModeFixed,
		EgressIds:      []string{"missing"},
		EgressRequired: true,
	})

	require.Error(t, err)
}

func TestResolveChannelEgressFixedCurrentClusterDirectNode(t *testing.T) {
	setupEgressResolverTestDB(t)
	common.NodeName = "tokyo"
	require.NoError(t, model.SaveEgressNode(&model.EgressNode{
		Id:         "tokyo",
		Name:       "Tokyo",
		Region:     "Tokyo",
		Enabled:    true,
		Weight:     100,
		Source:     model.EgressNodeSourceAutoDiscovered,
		LastSeenAt: common.GetTimestamp(),
		CreatedAt:  1,
	}))

	resolution, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModeFixed,
		EgressIds:      []string{"tokyo"},
		EgressRequired: true,
	})

	require.NoError(t, err)
	require.Equal(t, "tokyo", resolution.EgressID)
	require.Empty(t, resolution.ProxyURL)
	require.Equal(t, model.EgressNodeSourceAutoDiscovered, resolution.EgressSource)
}

func TestResolveChannelEgressFixedRemoteClusterDirectNodeRequiredFails(t *testing.T) {
	setupEgressResolverTestDB(t)
	common.NodeName = "local-telecom"
	require.NoError(t, model.SaveEgressNode(&model.EgressNode{
		Id:         "tokyo",
		Name:       "Tokyo",
		Region:     "Tokyo",
		Enabled:    true,
		Weight:     100,
		Source:     model.EgressNodeSourceAutoDiscovered,
		LastSeenAt: common.GetTimestamp(),
		CreatedAt:  1,
	}))

	_, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModeFixed,
		EgressIds:      []string{"tokyo"},
		EgressRequired: true,
	})

	require.Error(t, err)
	require.Contains(t, err.Error(), "cluster-direct node")
}

func TestResolveChannelEgressFixedStaleAutoDiscoveredNodeRequiredFails(t *testing.T) {
	setupEgressResolverTestDB(t)
	common.NodeName = "tokyo"
	require.NoError(t, model.SaveEgressNode(&model.EgressNode{
		Id:         "tokyo",
		Name:       "Tokyo",
		Region:     "Tokyo",
		Enabled:    true,
		Weight:     100,
		Source:     model.EgressNodeSourceAutoDiscovered,
		LastSeenAt: common.GetTimestamp() - model.EgressNodeHeartbeatStaleSeconds - 1,
		CreatedAt:  1,
	}))

	_, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModeFixed,
		EgressIds:      []string{"tokyo"},
		EgressRequired: true,
	})

	require.Error(t, err)
	require.Contains(t, err.Error(), "heartbeat is stale")
}

func TestResolveChannelEgressPoolSkipsStaleAutoDiscoveredNode(t *testing.T) {
	setupEgressResolverTestDB(t)
	common.NodeName = "tokyo"
	require.NoError(t, model.SaveEgressNode(&model.EgressNode{
		Id:         "tokyo",
		Name:       "Tokyo",
		Region:     "Tokyo",
		Enabled:    true,
		Weight:     100,
		Source:     model.EgressNodeSourceAutoDiscovered,
		LastSeenAt: common.GetTimestamp() - model.EgressNodeHeartbeatStaleSeconds - 1,
		CreatedAt:  1,
	}))
	saveTestEgressNode(t, "proxy", 1, "http://127.0.0.1:8001")

	resolution, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModePool,
		EgressStrategy: EgressStrategyFailover,
		EgressIds:      []string{"tokyo", "proxy"},
		EgressRequired: true,
	})

	require.NoError(t, err)
	require.Equal(t, "proxy", resolution.EgressID)
}

func TestResolveChannelEgressPoolWeightedRandomDistribution(t *testing.T) {
	setupEgressResolverTestDB(t)
	saveTestEgressNode(t, "a", 1, "http://127.0.0.1:8001")
	saveTestEgressNode(t, "b", 3, "http://127.0.0.1:8002")

	counts := map[string]int{}
	for i := 0; i < 1000; i++ {
		resolution, err := ResolveChannelEgress(dto.ChannelSettings{
			EgressMode:     EgressModePool,
			EgressStrategy: EgressStrategyWeightedRandom,
			EgressIds:      []string{"a", "b"},
			EgressRequired: true,
		})
		require.NoError(t, err)
		counts[resolution.EgressID]++
	}

	require.Greater(t, counts["b"], counts["a"]*2)
	require.Less(t, counts["b"], counts["a"]*5)
}

func TestResolveChannelEgressPoolStickyUsesStableToken(t *testing.T) {
	setupEgressResolverTestDB(t)
	saveTestEgressNode(t, "a", 1, "http://127.0.0.1:8001")
	saveTestEgressNode(t, "b", 1, "http://127.0.0.1:8002")

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(nil)
	c.Request, _ = http.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	common.SetContextKey(c, constant.ContextKeyTokenId, 42)

	first, err := ResolveChannelEgressWithContext(c, dto.ChannelSettings{
		EgressMode:     EgressModePool,
		EgressStrategy: EgressStrategyStickyConversation,
		EgressIds:      []string{"a", "b"},
		EgressRequired: true,
	})
	require.NoError(t, err)

	for i := 0; i < 20; i++ {
		resolution, err := ResolveChannelEgressWithContext(c, dto.ChannelSettings{
			EgressMode:     EgressModePool,
			EgressStrategy: EgressStrategyStickyConversation,
			EgressIds:      []string{"a", "b"},
			EgressRequired: true,
		})
		require.NoError(t, err)
		require.Equal(t, first.EgressID, resolution.EgressID)
	}
}

func TestResolveChannelEgressPoolFailoverSkipsCoolingNode(t *testing.T) {
	setupEgressResolverTestDB(t)
	nodeA := saveTestEgressNode(t, "a", 100, "http://127.0.0.1:8001")
	saveTestEgressNode(t, "b", 1, "http://127.0.0.1:8002")
	RecordEgressFailure(&EgressResolution{EgressID: "a", Node: nodeA})

	resolution, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModePool,
		EgressStrategy: EgressStrategyFailover,
		EgressIds:      []string{"a", "b"},
		EgressRequired: true,
	})

	require.NoError(t, err)
	require.Equal(t, "b", resolution.EgressID)
}

func TestResolveChannelEgressPoolFailoverFlagUsesConfiguredOrder(t *testing.T) {
	setupEgressResolverTestDB(t)
	saveTestEgressNode(t, "a", 1, "http://127.0.0.1:8001")
	saveTestEgressNode(t, "b", 100, "http://127.0.0.1:8002")

	for i := 0; i < 20; i++ {
		resolution, err := ResolveChannelEgress(dto.ChannelSettings{
			EgressMode:            EgressModePool,
			EgressIds:             []string{"a", "b"},
			EgressFailoverEnabled: true,
			EgressRequired:        true,
		})
		require.NoError(t, err)
		require.Equal(t, "a", resolution.EgressID)
		ReleaseResolvedEgress(resolution)
	}
}

func TestResolveChannelEgressFixedRequiredBusyFails(t *testing.T) {
	setupEgressResolverTestDB(t)
	node := saveTestEgressNode(t, "a", 100, "http://127.0.0.1:8001")
	node.MaxConcurrency = 1
	require.NoError(t, model.SaveEgressNode(node))

	first, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModeFixed,
		EgressIds:      []string{"a"},
		EgressRequired: true,
	})
	require.NoError(t, err)
	defer ReleaseResolvedEgress(first)

	_, err = ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModeFixed,
		EgressIds:      []string{"a"},
		EgressRequired: true,
	})

	require.Error(t, err)
	require.Contains(t, err.Error(), "busy")
}

func TestResolveChannelEgressPoolRpmLimitExcludesBusyNode(t *testing.T) {
	setupEgressResolverTestDB(t)
	nodeA := saveTestEgressNode(t, "a", 100, "http://127.0.0.1:8001")
	nodeA.MaxRpm = 1
	require.NoError(t, model.SaveEgressNode(nodeA))
	saveTestEgressNode(t, "b", 1, "http://127.0.0.1:8002")

	first, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModePool,
		EgressStrategy: EgressStrategyFailover,
		EgressIds:      []string{"a", "b"},
		EgressRequired: true,
	})
	require.NoError(t, err)
	require.Equal(t, "a", first.EgressID)

	second, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:      EgressModePool,
		EgressStrategy:  EgressStrategyFailover,
		EgressIds:       []string{"a", "b"},
		EgressRequired:  true,
		EgressStickyKey: strconv.Itoa(1),
	})
	require.NoError(t, err)
	require.Equal(t, "b", second.EgressID)
}

func TestResolveChannelEgressPoolRpsLimitExcludesBusyNode(t *testing.T) {
	setupEgressResolverTestDB(t)
	nodeA := saveTestEgressNode(t, "a", 100, "http://127.0.0.1:8001")
	nodeA.MaxRps = 1
	require.NoError(t, model.SaveEgressNode(nodeA))
	saveTestEgressNode(t, "b", 1, "http://127.0.0.1:8002")

	first, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModePool,
		EgressStrategy: EgressStrategyFailover,
		EgressIds:      []string{"a", "b"},
		EgressRequired: true,
	})
	require.NoError(t, err)
	require.Equal(t, "a", first.EgressID)

	second, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModePool,
		EgressStrategy: EgressStrategyFailover,
		EgressIds:      []string{"a", "b"},
		EgressRequired: true,
	})
	require.NoError(t, err)
	require.Equal(t, "b", second.EgressID)
}

func TestResolveChannelEgressPoolAllLimitedReturnsClearError(t *testing.T) {
	setupEgressResolverTestDB(t)
	nodeA := saveTestEgressNode(t, "a", 100, "http://127.0.0.1:8001")
	nodeA.MaxRps = 1
	require.NoError(t, model.SaveEgressNode(nodeA))
	nodeB := saveTestEgressNode(t, "b", 1, "http://127.0.0.1:8002")
	nodeB.MaxRps = 1
	require.NoError(t, model.SaveEgressNode(nodeB))

	first, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModePool,
		EgressStrategy: EgressStrategyFailover,
		EgressIds:      []string{"a", "b"},
		EgressRequired: true,
	})
	require.NoError(t, err)
	require.Equal(t, "a", first.EgressID)

	second, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModePool,
		EgressStrategy: EgressStrategyFailover,
		EgressIds:      []string{"a", "b"},
		EgressRequired: true,
	})
	require.NoError(t, err)
	require.Equal(t, "b", second.EgressID)

	_, err = ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModePool,
		EgressStrategy: EgressStrategyFailover,
		EgressIds:      []string{"a", "b"},
		EgressRequired: true,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "egress pool has no available node")
	require.Equal(t, int64(2), GetEgressRuntimeStatusForNode(nodeA).LimitHitCount)
	require.Equal(t, int64(1), GetEgressRuntimeStatusForNode(nodeB).LimitHitCount)
}

func TestResolveChannelEgressPoolWaitsForReleasedConcurrency(t *testing.T) {
	setupEgressResolverTestDB(t)
	node := saveTestEgressNode(t, "a", 100, "http://127.0.0.1:8001")
	node.MaxConcurrency = 1
	node.QueueWaitMs = 500
	require.NoError(t, model.SaveEgressNode(node))

	first, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModePool,
		EgressStrategy: EgressStrategyFailover,
		EgressIds:      []string{"a"},
		EgressRequired: true,
	})
	require.NoError(t, err)

	go func() {
		time.Sleep(80 * time.Millisecond)
		ReleaseResolvedEgress(first)
	}()

	startedAt := time.Now()
	second, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModePool,
		EgressStrategy: EgressStrategyFailover,
		EgressIds:      []string{"a"},
		EgressRequired: true,
	})
	require.NoError(t, err)
	defer ReleaseResolvedEgress(second)
	require.Equal(t, "a", second.EgressID)
	require.GreaterOrEqual(t, time.Since(startedAt), 50*time.Millisecond)
}

func TestResolveChannelEgressPoolQueueWaitHonorsCancellation(t *testing.T) {
	setupEgressResolverTestDB(t)
	node := saveTestEgressNode(t, "a", 100, "http://127.0.0.1:8001")
	node.MaxConcurrency = 1
	node.QueueWaitMs = 500
	require.NoError(t, model.SaveEgressNode(node))

	first, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModePool,
		EgressStrategy: EgressStrategyFailover,
		EgressIds:      []string{"a"},
		EgressRequired: true,
	})
	require.NoError(t, err)
	defer ReleaseResolvedEgress(first)

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Request, _ = http.NewRequestWithContext(ctx, http.MethodPost, "/v1/chat/completions", nil)

	_, err = ResolveChannelEgressWithContext(c, dto.ChannelSettings{
		EgressMode:     EgressModePool,
		EgressStrategy: EgressStrategyFailover,
		EgressIds:      []string{"a"},
		EgressRequired: true,
	})
	require.ErrorIs(t, err, context.Canceled)
}

func TestReleaseResolvedEgressIsIdempotentAndFreesConcurrency(t *testing.T) {
	setupEgressResolverTestDB(t)
	node := saveTestEgressNode(t, "a", 100, "http://127.0.0.1:8001")
	node.MaxConcurrency = 1
	require.NoError(t, model.SaveEgressNode(node))

	first, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModeFixed,
		EgressIds:      []string{"a"},
		EgressRequired: true,
	})
	require.NoError(t, err)
	ReleaseResolvedEgress(first)
	ReleaseResolvedEgress(first)

	second, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModeFixed,
		EgressIds:      []string{"a"},
		EgressRequired: true,
	})
	require.NoError(t, err)
	defer ReleaseResolvedEgress(second)
	require.Equal(t, "a", second.EgressID)
}

func TestResolveChannelEgressNoRedisFallbackUsesMemoryLimiter(t *testing.T) {
	setupEgressResolverTestDB(t)
	require.False(t, common.RedisEnabled)
	node := saveTestEgressNode(t, "a", 100, "http://127.0.0.1:8001")
	node.MaxRps = 1
	require.NoError(t, model.SaveEgressNode(node))

	first, err := ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModeFixed,
		EgressIds:      []string{"a"},
		EgressRequired: true,
	})
	require.NoError(t, err)
	require.Equal(t, "a", first.EgressID)

	_, err = ResolveChannelEgress(dto.ChannelSettings{
		EgressMode:     EgressModeFixed,
		EgressIds:      []string{"a"},
		EgressRequired: true,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "busy")
}

func TestResolveChannelEgressHealthWeightedAvoidsProbeFailedNode(t *testing.T) {
	setupEgressResolverTestDB(t)
	nodeA := saveTestEgressNode(t, "a", 100, "http://127.0.0.1:8001")
	saveTestEgressNode(t, "b", 100, "http://127.0.0.1:8002")
	RecordEgressProbeResult(nodeA.Id, http.StatusInternalServerError, strconv.ErrSyntax)
	RecordEgressLimitHit(nodeA.Id)

	counts := map[string]int{}
	for i := 0; i < 500; i++ {
		resolution, err := ResolveChannelEgress(dto.ChannelSettings{
			EgressMode:     EgressModePool,
			EgressStrategy: EgressStrategyHealthWeighted,
			EgressIds:      []string{"a", "b"},
			EgressRequired: true,
		})
		require.NoError(t, err)
		counts[resolution.EgressID]++
	}

	require.Greater(t, counts["b"], counts["a"]*2)
}
