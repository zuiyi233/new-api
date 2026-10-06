package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestProbeEgressNodeFallsBackAcrossPublicIPCheckURLs(t *testing.T) {
	setupEgressResolverTestDB(t)

	failingServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "blocked", http.StatusBadGateway)
	}))
	defer failingServer.Close()
	workingServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ip":"203.0.113.9"}`))
	}))
	defer workingServer.Close()

	originalURLs := publicIPCheckURLs
	publicIPCheckURLs = []string{failingServer.URL, workingServer.URL}
	t.Cleanup(func() {
		publicIPCheckURLs = originalURLs
	})
	require.NoError(t, model.SaveEgressNode(&model.EgressNode{
		Id:      "local",
		Name:    "local",
		Enabled: true,
	}))

	result := ProbeEgressNode(context.Background(), &model.EgressNode{
		Id:      "local",
		Enabled: true,
	})

	require.True(t, result.Success)
	require.Equal(t, http.StatusOK, result.StatusCode)
	require.Equal(t, "203.0.113.9", result.DetectedPublicIP)

	node, err := model.GetEgressNodeByID("local")
	require.NoError(t, err)
	require.Equal(t, "203.0.113.9", node.DetectedPublicIp)
	require.Greater(t, node.LastProbeAt, int64(0))
	require.True(t, node.LastProbeSuccess)
	require.Equal(t, http.StatusOK, node.LastProbeStatusCode)
	require.Empty(t, node.LastProbeError)
}

func TestProbeCurrentAutoDiscoveredDirectNodeUsesLocalClient(t *testing.T) {
	setupEgressResolverTestDB(t)
	common.NodeName = "node-a"
	require.NoError(t, model.RegisterCurrentEgressNodeHeartbeat())

	ipServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("198.51.100.7"))
	}))
	defer ipServer.Close()

	originalURLs := publicIPCheckURLs
	publicIPCheckURLs = []string{ipServer.URL}
	t.Cleanup(func() {
		publicIPCheckURLs = originalURLs
	})

	result, err := ProbeEgressNodeByID(context.Background(), "node-a")

	require.NoError(t, err)
	require.True(t, result.Success)
	require.Equal(t, "198.51.100.7", result.DetectedPublicIP)
}

func TestProbeRemoteAutoDiscoveredDirectNodeRejected(t *testing.T) {
	setupEgressResolverTestDB(t)
	common.NodeName = "node-a"
	require.NoError(t, model.SaveEgressNode(&model.EgressNode{
		Id:              "node-b",
		Name:            "node-b",
		Source:          model.EgressNodeSourceAutoDiscovered,
		ClusterNodeName: "node-b",
		Enabled:         true,
		LastSeenAt:      common.GetTimestamp(),
	}))

	_, err := ProbeEgressNodeByID(context.Background(), "node-b")

	require.Error(t, err)
	require.Contains(t, err.Error(), "can only be probed by its own node")
}

func TestCanProbeEgressNodeFromCurrentNode(t *testing.T) {
	setupEgressResolverTestDB(t)
	common.NodeName = "node-a"

	ok, reason := CanProbeEgressNodeFromCurrentNode(&model.EgressNode{
		Id:       "proxy",
		Source:   model.EgressNodeSourceManual,
		ProxyUrl: "socks5://127.0.0.1:1080",
	})
	require.True(t, ok)
	require.Empty(t, reason)

	ok, reason = CanProbeEgressNodeFromCurrentNode(&model.EgressNode{
		Id:             "manual-direct",
		Source:         model.EgressNodeSourceManual,
		HealthCheckUrl: "https://example.com/status",
	})
	require.True(t, ok)
	require.Empty(t, reason)

	ok, reason = CanProbeEgressNodeFromCurrentNode(&model.EgressNode{
		Id:     "manual-direct",
		Source: model.EgressNodeSourceManual,
	})
	require.False(t, ok)
	require.Contains(t, reason, "requires a proxy or health check URL")

	ok, reason = CanProbeEgressNodeFromCurrentNode(&model.EgressNode{
		Id:         "node-b",
		Source:     model.EgressNodeSourceAutoDiscovered,
		LastSeenAt: common.GetTimestamp(),
	})
	require.False(t, ok)
	require.Contains(t, reason, "can only be probed by its own node")

	ok, reason = CanProbeEgressNodeFromCurrentNode(&model.EgressNode{
		Id:         "node-a",
		Source:     model.EgressNodeSourceAutoDiscovered,
		LastSeenAt: common.GetTimestamp() - model.EgressNodeHeartbeatStaleSeconds - 1,
	})
	require.False(t, ok)
	require.Contains(t, reason, "heartbeat is stale")
}
