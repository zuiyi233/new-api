package egress

import (
	"context"
	"errors"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/ext/channelpolicy"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func setupEgressTest(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&EgressNode{}))
	prevDB, prevNodeName, prevMaster, prevRedis := model.DB, common.NodeName, common.IsMasterNode, common.RedisEnabled
	prevHostname, prevWriter, prevErrWriter := egressHostname, gin.DefaultWriter, gin.DefaultErrorWriter
	model.DB, common.NodeName, common.IsMasterNode, common.RedisEnabled = db, "", false, false
	gin.DefaultWriter, gin.DefaultErrorWriter = io.Discard, io.Discard
	resetEgressTestState()
	t.Cleanup(func() {
		_ = sqlDB.Close()
		model.DB, common.NodeName, common.IsMasterNode, common.RedisEnabled = prevDB, prevNodeName, prevMaster, prevRedis
		egressHostname, gin.DefaultWriter, gin.DefaultErrorWriter = prevHostname, prevWriter, prevErrWriter
		resetEgressTestState()
	})
	return db
}
func resetEgressTestState() {
	ResetEgressRuntimeStateForTest()
	egressConcurrencyLimiter = newEgressMemoryConcurrencyLimiter()
	egressRateLimiter = newEgressMemoryRateLimiter()
}
func testNode(id string, weight int, proxy string) *EgressNode {
	return &EgressNode{Id: id, Name: id, Region: id, Source: EgressNodeSourceManual, ProxyUrl: proxy, Enabled: true, Weight: weight, StickyAllowed: true, FailureCooldownSeconds: 30, CreatedAt: 1}
}
func saveNode(t *testing.T, node *EgressNode) *EgressNode {
	t.Helper()
	require.NoError(t, SaveEgressNode(node))
	return node
}
func testPolicy(t *testing.T, mode string, ids ...string) channelpolicy.ChannelPolicy {
	t.Helper()
	raw, err := common.Marshal(ids)
	require.NoError(t, err)
	return channelpolicy.ChannelPolicy{ChannelId: 1, EgressMode: mode, EgressIDs: string(raw)}
}
func setupPolicyDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupEgressTest(t)
	require.NoError(t, db.AutoMigrate(&channelpolicy.ChannelPolicy{}))
	require.NoError(t, db.Exec("CREATE TABLE channels (id integer primary key, setting text, channel_info text)").Error)
	t.Cleanup(channelpolicy.ResetPolicyCacheForTest)
	return db
}
func savePolicies(t *testing.T, policies ...channelpolicy.ChannelPolicy) {
	t.Helper()
	for i := range policies {
		require.NoError(t, model.DB.Create(&policies[i]).Error)
	}
	require.NoError(t, channelpolicy.RefreshPolicyCache(context.Background()))
}
func newEgressContext(channelID, tokenID, userID int) *gin.Context {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	values := map[constant.ContextKey]int{constant.ContextKeyChannelId: channelID, constant.ContextKeyTokenId: tokenID, constant.ContextKeyUserId: userID}
	for key, value := range values {
		if value > 0 {
			common.SetContextKey(c, key, value)
		}
	}
	return c
}
func withPublicIPURLs(t *testing.T, urls ...string) {
	t.Helper()
	previous := publicIPCheckURLs
	publicIPCheckURLs = urls
	t.Cleanup(func() { publicIPCheckURLs = previous })
}
func assertInflight(t *testing.T, id string, want int64) {
	t.Helper()
	assert.Equal(t, want, getEgressConcurrencyInflight(context.Background(), id))
}
func TestEgressNodeModelAndMigration(t *testing.T) {
	db := setupEgressTest(t)
	require.NoError(t, db.AutoMigrate(&EgressNode{}))
	m := New()
	assert.Equal(t, "egress", m.Name())
	models := m.Models()
	require.Len(t, models, 1)
	assert.IsType(t, &EgressNode{}, models[0])
	assert.Equal(t, []string{"tokyo_node-1", "a-b-c", "", "a-b,c-d"}, []string{
		NormalizeEgressNodeID(" Tokyo_Node 1 "), NormalizeEgressNodeID("A:B/C"), NormalizeEgressNodeID("___"),
		NormalizeEgressNodeIDList([]string{" A B ", "a-b", "", "C:D"}),
	})
	assert.Equal(t, []string{"http://***@example.com:8080", "socks5://127.0.0.1:1080", ""}, []string{
		MaskProxyURL("http://user:pass@example.com:8080"), MaskProxyURL("socks5://127.0.0.1:1080"), MaskProxyURL("  "),
	})
	node := saveNode(t, &EgressNode{Id: " Tokyo_Node 1 ", Name: "Tokyo", ProxyUrl: "socks5://user:pass@127.0.0.1:1080", Enabled: true, StickyAllowed: true, Weight: 100, FailureCooldownSeconds: 30})
	assert.Equal(t, []string{"tokyo_node-1", EgressNodeSourceManual}, []string{node.Id, node.Source})
	assert.Equal(t, []string{"socks5://***@127.0.0.1:1080", node.ProxyUrl}, []string{node.ToView(false).ProxyUrl, node.ToView(true).ProxyUrl})
	require.NoError(t, db.AutoMigrate(&EgressNode{}))
	_, err := GetEgressNodeByID("Tokyo_Node 1")
	require.NoError(t, err)
	nodes, err := ListEgressNodes()
	require.NoError(t, err)
	require.Len(t, nodes, 1)
	now := common.GetTimestamp()
	assert.Equal(t, []bool{false, true, true, false, false}, []bool{
		IsEgressNodeHeartbeatStale(&EgressNode{Source: EgressNodeSourceAutoDiscovered, LastSeenAt: now}),
		IsEgressNodeHeartbeatStale(&EgressNode{Source: EgressNodeSourceAutoDiscovered, LastSeenAt: now - EgressNodeHeartbeatStaleSeconds - 1}),
		IsEgressNodeHeartbeatStale(&EgressNode{Source: EgressNodeSourceAutoDiscovered}),
		IsEgressNodeHeartbeatStale(&EgressNode{Source: EgressNodeSourceManual, LastSeenAt: 1}),
		IsEgressNodeHeartbeatStale(nil),
	})
	common.NodeName = "Node:1"
	assert.Equal(t, "node-1", CurrentEgressNodeID())
	assert.Equal(t, []bool{true, false, true, false}, []bool{
		IsEgressNodeAllowedOnCurrentClusterNode(&EgressNode{AllowedClusterNodeNames: "161, node-1"}),
		IsEgressNodeAllowedOnCurrentClusterNode(&EgressNode{AllowedClusterNodeNames: "161"}),
		IsEgressNodeAllowedOnCurrentClusterNode(&EgressNode{}),
		IsEgressNodeAllowedOnCurrentClusterNode(nil),
	})
	common.NodeName = ""
	egressHostname = func() (string, error) { return "newapi-prod-161.local", nil }
	assert.Equal(t, "newapi-prod-161-local", CurrentEgressNodeID())
	egressHostname = func() (string, error) { return "", errors.New("no hostname") }
	assert.Equal(t, "default-node", CurrentEgressNodeID())
	require.NoError(t, DeleteEgressNode("Tokyo_Node 1"))
	_, err = GetEgressNodeByID("tokyo_node-1")
	require.Error(t, err)
}
func TestRegisterCurrentEgressNodeHeartbeat(t *testing.T) {
	setupEgressTest(t)
	common.NodeName, common.IsMasterNode = "", false
	egressHostname = func() (string, error) { return "newapi-prod-162", nil }
	require.NoError(t, RegisterCurrentEgressNodeHeartbeat())
	node, err := GetEgressNodeByID("newapi-prod-162")
	require.NoError(t, err)
	assert.Equal(t, []any{"newapi-prod-162", "newapi-prod-162", EgressNodeSourceAutoDiscovered, EgressNodeRoleSlave, true, true, 100, 30}, []any{
		node.Name, node.ClusterNodeName, node.Source, node.ClusterRole, node.Enabled, node.StickyAllowed, node.Weight, node.FailureCooldownSeconds,
	})
	common.NodeName, common.IsMasterNode = "161", true
	saveNode(t, &EgressNode{Id: "161", Name: "Custom", Source: EgressNodeSourceManual, Weight: 10, Enabled: true, StickyAllowed: true, LastSeenAt: 1, CreatedAt: 1})
	require.NoError(t, RegisterCurrentEgressNodeHeartbeat())
	node, err = GetEgressNodeByID("161")
	require.NoError(t, err)
	assert.Equal(t, []any{"Custom", EgressNodeSourceAutoDiscovered, EgressNodeRoleMaster, 10}, []any{node.Name, node.Source, node.ClusterRole, node.Weight})
	assert.Greater(t, node.LastSeenAt, int64(1))
}
func TestRegisterExtraEgressNodes(t *testing.T) {
	setupEgressTest(t)
	common.NodeName, common.IsMasterNode = "161", true
	t.Setenv(egressExtraNodesEnv, `[
		{"id":"161-telecom","name":"161 电信出口","region":"电信","allowed_cluster_node_names":["161","162","31"],"proxy_url":"http://172.22.22.161:18081","weight":60,"notes":"dynamic public IP"},
		{"id":"161-unicom","proxy_url":"http://172.22.22.161:18082","weight":40,"sticky_allowed":false}
	]`)
	require.NoError(t, RegisterCurrentEgressNodeHeartbeat())
	telecom, err := GetEgressNodeByID("161-telecom")
	require.NoError(t, err)
	assert.Equal(t, []any{EgressNodeSourceImported, "161 电信出口", "161", EgressNodeRoleMaster, "161,162,31", "http://172.22.22.161:18081", 60, true}, []any{
		telecom.Source, telecom.Name, telecom.ClusterNodeName, telecom.ClusterRole, telecom.AllowedClusterNodeNames, telecom.ProxyUrl, telecom.Weight, telecom.StickyAllowed,
	})
	unicom, err := GetEgressNodeByID("161-unicom")
	require.NoError(t, err)
	assert.Equal(t, []any{40, false}, []any{unicom.Weight, unicom.StickyAllowed})
	saveNode(t, &EgressNode{Id: "local-telecom", Name: "Local Telecom", Source: EgressNodeSourceManual, DetectedPublicIp: "113.13.74.16", LastProbeAt: common.GetTimestamp() - 10, LastProbeSuccess: true, LastProbeStatusCode: 200, Enabled: true, Weight: 10, StickyAllowed: true, CreatedAt: 1})
	t.Setenv(egressExtraNodesEnv, `[{"id":"local-telecom","proxy_url":"http://172.22.22.161:18081","weight":100}]`)
	require.NoError(t, RegisterExtraEgressNodesFromEnv())
	imported, err := GetEgressNodeByID("local-telecom")
	require.NoError(t, err)
	assert.Equal(t, []any{EgressNodeSourceImported, "113.13.74.16", true, 200, 100, int64(1), 30}, []any{
		imported.Source, imported.DetectedPublicIp, imported.LastProbeSuccess, imported.LastProbeStatusCode, imported.Weight, imported.CreatedAt, imported.FailureCooldownSeconds,
	})
	for _, tc := range []struct{ raw, want string }{
		{`{`, "EGRESS_EXTRA_NODES_JSON is invalid"},
		{`[{"proxy_url":"http://x"}]`, "without id"},
		{`[{"id":"x"}]`, "requires proxy_url"},
	} {
		t.Setenv(egressExtraNodesEnv, tc.raw)
		require.ErrorContains(t, RegisterExtraEgressNodesFromEnv(), tc.want)
	}
}
func TestResolveEgressLegacyAndFixed(t *testing.T) {
	setupEgressTest(t)
	legacy, err := ResolveChannelEgress(nil, 1, testPolicy(t, EgressModeDefault), "http://user:pass@example.com:8080")
	require.NoError(t, err)
	assert.Equal(t, []any{"http://user:pass@example.com:8080", "http://***@example.com:8080", EgressFallbackLegacyProxy}, []any{legacy.ProxyURL, legacy.ProxyMasked, legacy.FallbackReason})
	direct, err := ResolveChannelEgress(nil, 1, channelpolicy.ChannelPolicy{}, "")
	require.NoError(t, err)
	assert.Equal(t, []any{"", EgressFallbackDirect}, []any{direct.ProxyURL, direct.FallbackReason})
	saveNode(t, testNode("Tokyo", 100, "socks5://user:pass@127.0.0.1:1080"))
	ignored, err := ResolveChannelEgress(nil, 1, testPolicy(t, EgressModeDefault, "Tokyo"), "http://legacy.example:8080")
	require.NoError(t, err)
	assert.Equal(t, []any{"", "http://legacy.example:8080"}, []any{ignored.EgressID, ignored.ProxyURL})
	_, err = ResolveChannelEgress(nil, 1, testPolicy(t, "bogus"), "")
	require.ErrorContains(t, err, "unsupported egress mode")
	policy := testPolicy(t, EgressModeFixed, "Tokyo")
	policy.EgressRequired = true
	resolution, err := ResolveChannelEgress(nil, 1, policy, "")
	require.NoError(t, err)
	require.NotNil(t, resolution)
	assert.Equal(t, []any{"tokyo", "Tokyo", "socks5://user:pass@127.0.0.1:1080", "socks5://***@127.0.0.1:1080", EgressStrategyFixed}, []any{
		resolution.EgressID, resolution.EgressName, resolution.ProxyURL, resolution.ProxyMasked, resolution.EgressStrategy,
	})
	assert.NotNil(t, resolution.Limit)
	info := BuildEgressAdminInfo(resolution)
	assert.Equal(t, []any{"tokyo", "socks5://***@127.0.0.1:1080"}, []any{info["egress_id"], info["egress_proxy"]})
	ReleaseResolvedEgress(resolution)
	ReleaseResolvedEgress(resolution)
	common.NodeName = "direct"
	saveNode(t, &EgressNode{Id: "direct", Name: "direct", Source: EgressNodeSourceAutoDiscovered, LastSeenAt: common.GetTimestamp(), Enabled: true, Weight: 100, StickyAllowed: true})
	directPolicy := testPolicy(t, EgressModeFixed, "direct")
	directPolicy.EgressRequired = true
	directRes, err := ResolveChannelEgress(nil, 1, directPolicy, "")
	require.NoError(t, err)
	assert.Equal(t, []any{"direct", "", EgressNodeSourceAutoDiscovered}, []any{directRes.EgressID, directRes.ProxyURL, directRes.EgressSource})
}
func TestResolveEgressFixedFailures(t *testing.T) {
	setupEgressTest(t)
	common.NodeName = "tokyo"
	saveNode(t, &EgressNode{Id: "disabled", Name: "disabled", Source: EgressNodeSourceManual, ProxyUrl: "http://127.0.0.1:8001", Enabled: false, Weight: 100, StickyAllowed: true})
	saveNode(t, &EgressNode{Id: "stale", Name: "stale", Source: EgressNodeSourceAutoDiscovered, ProxyUrl: "http://127.0.0.1:8001", LastSeenAt: common.GetTimestamp() - EgressNodeHeartbeatStaleSeconds - 1, Enabled: true, Weight: 100, StickyAllowed: true})
	saveNode(t, &EgressNode{Id: "outside", Name: "outside", Source: EgressNodeSourceManual, ProxyUrl: "http://127.0.0.1:8001", AllowedClusterNodeNames: "161", Enabled: true, Weight: 100, StickyAllowed: true})
	saveNode(t, &EgressNode{Id: "remote-direct", Name: "remote-direct", Source: EgressNodeSourceAutoDiscovered, LastSeenAt: common.GetTimestamp(), Enabled: true, Weight: 100, StickyAllowed: true})
	coolingNode := saveNode(t, testNode("cooling", 100, "http://127.0.0.1:8001"))
	RecordEgressFailure(&EgressResolution{EgressID: "cooling", Node: coolingNode})
	for _, tc := range []struct{ id, reason string }{
		{"disabled", "is disabled"}, {"stale", "heartbeat is stale"}, {"outside", "is not allowed on cluster node"},
		{"cooling", "is cooling down"}, {"remote-direct", "cluster-direct node"},
	} {
		required := testPolicy(t, EgressModeFixed, tc.id)
		required.EgressRequired = true
		_, err := ResolveChannelEgress(nil, 1, required, "http://legacy.example:8080")
		require.ErrorContains(t, err, tc.reason)
		fallback, err := ResolveChannelEgress(nil, 1, testPolicy(t, EgressModeFixed, tc.id), "http://legacy.example:8080")
		require.NoError(t, err)
		assert.Equal(t, []any{"http://legacy.example:8080", EgressFallbackLegacyProxy}, []any{fallback.ProxyURL, fallback.FallbackReason})
	}
	missingRequired := testPolicy(t, EgressModeFixed, "missing")
	missingRequired.EgressRequired = true
	_, err := ResolveChannelEgress(nil, 1, missingRequired, "")
	require.ErrorContains(t, err, "not found")
	missingOptional, err := ResolveChannelEgress(nil, 1, testPolicy(t, EgressModeFixed, "missing"), "http://legacy.example:8080")
	require.NoError(t, err)
	assert.Equal(t, EgressFallbackLegacyProxy, missingOptional.FallbackReason)
	emptyRequired := testPolicy(t, EgressModeFixed)
	emptyRequired.EgressRequired = true
	_, err = ResolveChannelEgress(nil, 1, emptyRequired, "")
	require.ErrorContains(t, err, "requires an egress node")
	busy := testNode("busy", 100, "http://127.0.0.1:8001")
	busy.MaxConcurrency = 1
	saveNode(t, busy)
	busyPolicy := testPolicy(t, EgressModeFixed, "busy")
	busyPolicy.EgressRequired = true
	first, err := ResolveChannelEgress(nil, 1, busyPolicy, "")
	require.NoError(t, err)
	_, err = ResolveChannelEgress(nil, 1, busyPolicy, "")
	require.ErrorContains(t, err, "busy")
	optionalBusy, err := ResolveChannelEgress(nil, 1, testPolicy(t, EgressModeFixed, "busy"), "http://legacy.example:8080")
	require.NoError(t, err)
	assert.Equal(t, EgressFallbackPoolBusy, optionalBusy.FallbackReason)
	ReleaseResolvedEgress(first)
	ReleaseResolvedEgress(first)
	second, err := ResolveChannelEgress(nil, 1, busyPolicy, "")
	require.NoError(t, err)
	ReleaseResolvedEgress(second)
}
func TestResolveEgressPoolStrategies(t *testing.T) {
	setupEgressTest(t)
	common.NodeName = "tokyo"
	saveNode(t, testNode("a", 1, "http://127.0.0.1:8001"))
	saveNode(t, testNode("b", 100, "http://127.0.0.1:8002"))
	saveNode(t, &EgressNode{Id: "stale", Name: "stale", Source: EgressNodeSourceAutoDiscovered, ProxyUrl: "http://127.0.0.1:8003", LastSeenAt: common.GetTimestamp() - EgressNodeHeartbeatStaleSeconds - 1, Enabled: true, Weight: 100, StickyAllowed: true})
	disabled := testNode("disabled", 100, "http://127.0.0.1:8004")
	disabled.Enabled = false
	saveNode(t, disabled)
	outside := testNode("outside", 100, "http://127.0.0.1:8005")
	outside.AllowedClusterNodeNames = "161"
	saveNode(t, outside)
	saveNode(t, &EgressNode{Id: "tokyo", Name: "tokyo", Source: EgressNodeSourceAutoDiscovered, LastSeenAt: common.GetTimestamp(), Enabled: true, Weight: 100, StickyAllowed: true})
	eligible := loadEligibleEgressNodes([]string{"a", "b", "stale", "disabled", "outside", "tokyo", "missing", "a"})
	ids := make([]string, 0, len(eligible))
	for _, node := range eligible {
		ids = append(ids, node.Id)
	}
	assert.Equal(t, []string{"a", "b", "tokyo"}, ids)
	failoverPolicy := testPolicy(t, EgressModePool, "a", "b")
	failoverPolicy.EgressStrategy, failoverPolicy.EgressRequired = EgressStrategyFailover, true
	resolution, err := ResolveChannelEgress(nil, 1, failoverPolicy, "")
	require.NoError(t, err)
	assert.Equal(t, "a", resolution.EgressID)
	flagPolicy := testPolicy(t, EgressModePool, "b", "a")
	flagPolicy.EgressFailoverEnabled, flagPolicy.EgressRequired = true, true
	assert.Equal(t, EgressStrategyFailover, normalizeEgressStrategy(flagPolicy))
	flagPolicy.EgressStrategy = EgressStrategyFixed
	assert.Equal(t, EgressStrategyFailover, normalizeEgressStrategy(flagPolicy))
	resolution, err = ResolveChannelEgress(nil, 1, flagPolicy, "")
	require.NoError(t, err)
	assert.Equal(t, "b", resolution.EgressID)
	stickyCtx := newEgressContext(0, 42, 0)
	stickyPolicy := testPolicy(t, EgressModePool, "a", "b")
	stickyPolicy.EgressStrategy, stickyPolicy.EgressRequired = EgressStrategyStickyConversation, true
	first, err := ResolveChannelEgress(stickyCtx, 1, stickyPolicy, "")
	require.NoError(t, err)
	for range 5 {
		next, err := ResolveChannelEgress(stickyCtx, 1, stickyPolicy, "")
		require.NoError(t, err)
		assert.Equal(t, first.EgressID, next.EgressID)
	}
	assert.Equal(t, []string{"user:7", "token:5", "configured:conv-1", ""}, []string{
		resolveEgressStickyKey(newEgressContext(0, 0, 7), channelpolicy.ChannelPolicy{}),
		resolveEgressStickyKey(newEgressContext(0, 5, 7), channelpolicy.ChannelPolicy{}),
		resolveEgressStickyKey(newEgressContext(0, 5, 7), channelpolicy.ChannelPolicy{EgressStickyKey: " conv-1 "}),
		resolveEgressStickyKey(nil, channelpolicy.ChannelPolicy{}),
	})
	nodes := []*EgressNode{{Id: "a", Weight: 1000, StickyAllowed: false}, {Id: "b", Weight: 1, StickyAllowed: true}}
	assert.Equal(t, "b", stickyEgressOrder(newEgressContext(0, 5, 0), channelpolicy.ChannelPolicy{}, nodes)[0].Id)
	nodeA, nodeB := testNode("health-a", 100, "http://127.0.0.1:8006"), testNode("health-b", 100, "http://127.0.0.1:8007")
	RecordEgressProbeResult(nodeA.Id, http.StatusInternalServerError, errors.New("probe failed"))
	RecordEgressLimitHit(nodeA.Id)
	assert.Less(t, healthWeightedEgressWeight(nodeA), healthWeightedEgressWeight(nodeB))
	assert.Len(t, healthWeightedEgressOrder([]*EgressNode{nodeA, nodeB}), 2)
}
func TestResolveEgressPoolBusyAndWait(t *testing.T) {
	setupEgressTest(t)
	nodeA := testNode("a", 100, "http://127.0.0.1:8001")
	nodeA.MaxRps = 1
	saveNode(t, nodeA)
	nodeB := testNode("b", 1, "http://127.0.0.1:8002")
	nodeB.MaxRps = 1
	saveNode(t, nodeB)
	policy := testPolicy(t, EgressModePool, "a", "b")
	policy.EgressStrategy, policy.EgressRequired = EgressStrategyFailover, true
	first, err := ResolveChannelEgress(nil, 1, policy, "")
	require.NoError(t, err)
	second, err := ResolveChannelEgress(nil, 1, policy, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, []string{first.EgressID, second.EgressID})
	_, err = ResolveChannelEgress(nil, 1, policy, "")
	require.ErrorContains(t, err, "egress pool has no available node")
	assert.Equal(t, []int64{2, 1}, []int64{GetEgressRuntimeStatusForNode(nodeA).LimitHitCount, GetEgressRuntimeStatusForNode(nodeB).LimitHitCount})
	busy := testNode("busy", 100, "http://127.0.0.1:8003")
	busy.MaxConcurrency, busy.QueueWaitMs = 1, 1
	saveNode(t, busy)
	busyRequired := testPolicy(t, EgressModePool, "busy")
	busyRequired.EgressStrategy, busyRequired.EgressRequired = EgressStrategyFailover, true
	held, err := ResolveChannelEgress(nil, 1, busyRequired, "")
	require.NoError(t, err)
	_, err = ResolveChannelEgress(nil, 1, busyRequired, "")
	require.ErrorContains(t, err, "egress pool has no available node")
	optionalBusy, err := ResolveChannelEgress(nil, 1, testPolicy(t, EgressModePool, "busy"), "http://legacy.example:8080")
	require.NoError(t, err)
	assert.Equal(t, []any{"http://legacy.example:8080", EgressFallbackPoolBusy}, []any{optionalBusy.ProxyURL, optionalBusy.FallbackReason})
	busy.QueueWaitMs = 500
	require.NoError(t, SaveEgressNode(busy))
	cancelCtx := newEgressContext(0, 0, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelCtx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(ctx)
	_, err = ResolveChannelEgress(cancelCtx, 1, busyRequired, "")
	require.ErrorIs(t, err, context.Canceled)
	ReleaseResolvedEgress(held)
	noEligible := testPolicy(t, EgressModePool, "missing")
	noEligible.EgressRequired = true
	_, err = ResolveChannelEgress(nil, 1, noEligible, "")
	require.ErrorContains(t, err, "no eligible node")
}
func TestEgressLimiter(t *testing.T) {
	setupEgressTest(t)
	ctx := context.Background()
	ttl := int64(time.Minute / time.Millisecond)
	key := egressConcurrencyKey("a")
	ok1, inflight1 := egressConcurrencyLimiter.acquire(key, "req1", 1, ttl)
	ok2, inflight2 := egressConcurrencyLimiter.acquire(key, "req1", 1, ttl)
	ok3, _ := egressConcurrencyLimiter.acquire(key, "req2", 1, ttl)
	assert.Equal(t, []any{true, int64(1), true, int64(1), false}, []any{ok1, inflight1, ok2, inflight2, ok3})
	egressConcurrencyLimiter.heartbeat(key, "req1", ttl)
	assert.Equal(t, int64(1), egressConcurrencyLimiter.count(key, ttl))
	egressConcurrencyLimiter.release(key, "req1")
	assert.Equal(t, int64(0), egressConcurrencyLimiter.count(key, ttl))
	ok4, _ := egressConcurrencyLimiter.acquire(key, "req2", 1, ttl)
	assert.True(t, ok4)
	rateKey := egressRateLimitKey("a", "second")
	windowMs := int64(time.Second / time.Millisecond)
	allowed, remaining := egressRateLimiter.acquire(rateKey, "r1", 2, windowMs)
	assert.True(t, allowed)
	assert.Equal(t, int64(1), remaining)
	allowed1, _ := egressRateLimiter.acquire(rateKey, "r2", 2, windowMs)
	allowed2, _ := egressRateLimiter.acquire(rateKey, "r1", 2, windowMs)
	allowed3, _ := egressRateLimiter.acquire(rateKey, "r3", 2, windowMs)
	assert.Equal(t, []bool{true, true, false}, []bool{allowed1, allowed2, allowed3})
	assert.Equal(t, int64(2), egressRateLimiter.count(rateKey, windowMs))
	node := testNode("limited", 100, "http://127.0.0.1:8001")
	node.MaxConcurrency, node.MaxRps, node.MaxRpm = 1, 2, 3
	lease, acquired, err := acquireEgressLimits(ctx, node, "req-x")
	require.NoError(t, err)
	require.True(t, acquired)
	assert.Equal(t, []int64{1, 1, 2}, []int64{lease.ConcurrencyInflight, lease.RpsRemaining, lease.RpmRemaining})
	_, acquired, err = acquireEgressLimits(ctx, node, "req-y")
	require.NoError(t, err)
	assert.False(t, acquired)
	lease.Release()
	lease.Release()
	assert.Equal(t, int64(0), getEgressConcurrencyInflight(ctx, "limited"))
	assert.Equal(t, int64(1), getEgressRateWindowCount(ctx, "limited", "second", windowMs))
	lease2, acquired, err := acquireEgressLimits(ctx, node, "req-z")
	require.NoError(t, err)
	assert.True(t, acquired)
	lease2.Release()
	assert.Equal(t, []int{DefaultConcurrencyCounterTtlSeconds, DefaultConcurrencyCounterTtlSeconds}, []int{GetSetting().ConcurrencyCounterTtlSeconds, int(egressConcurrencyTTL() / 1000)})
}
func TestEgressState(t *testing.T) {
	setupEgressTest(t)
	node := testNode("a", 100, "http://127.0.0.1:8001")
	node.MaxConcurrency, node.MaxRps, node.MaxRpm = 2, 2, 3
	saveNode(t, node)
	res := &EgressResolution{EgressID: "a", Node: node}
	RecordEgressSuccess(res)
	RecordEgressSuccess(res)
	RecordEgressLimitHit("A")
	RecordEgressProbeResult("a", http.StatusOK, nil)
	status := GetEgressRuntimeStatusForNode(node)
	assert.Equal(t, []any{int64(2), int64(1), true, http.StatusOK}, []any{status.SuccessCount, status.LimitHitCount, status.LastProbeSuccess, status.LastProbeStatusCode})
	dbNode, err := GetEgressNodeByID("a")
	require.NoError(t, err)
	assert.True(t, dbNode.LastProbeSuccess)
	lease, acquired, err := acquireEgressLimits(context.Background(), dbNode, "state-req")
	require.NoError(t, err)
	require.True(t, acquired)
	status = GetEgressRuntimeStatusForNode(dbNode)
	assert.Equal(t, []int64{1, 1, 1, 1, 1, 2}, []int64{
		status.ConcurrencyInflight, status.ConcurrencyRemaining, status.RpsCurrent, status.RpsRemaining, status.RpmCurrent, status.RpmRemaining,
	})
	lease.Release()
	RecordEgressFailure(res)
	cooling, remaining := IsEgressNodeCooling("a")
	assert.True(t, cooling)
	assert.Greater(t, remaining, int64(0))
	status = GetEgressRuntimeStatus("a")
	assert.Equal(t, []any{true, "cooling", int64(1)}, []any{status.Cooling, status.Status, status.FailureCount})
	ForgetEgressRuntimeState("a")
	status = GetEgressRuntimeStatusForNode(node)
	assert.Equal(t, []any{int64(0), false, "available"}, []any{status.SuccessCount, status.Cooling, status.Status})
	RecordEgressSuccess(res)
	ResetEgressRuntimeStateForTest()
	assert.Equal(t, int64(0), GetEgressRuntimeStatusForNode(node).SuccessCount)
}
func TestEgressProbe(t *testing.T) {
	setupEgressTest(t)
	okServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ip":"203.0.113.9"}`))
	}))
	defer okServer.Close()
	failServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "blocked", http.StatusBadGateway)
	}))
	defer failServer.Close()
	healthNode := saveNode(t, &EgressNode{Id: "health", Name: "health", Source: EgressNodeSourceManual, HealthCheckUrl: okServer.URL, Enabled: true, Weight: 100, StickyAllowed: true, FailureCooldownSeconds: 30})
	result := ProbeEgressNode(context.Background(), healthNode)
	require.True(t, result.Success, result.Error)
	assert.Equal(t, []any{http.StatusOK, "203.0.113.9"}, []any{result.StatusCode, result.DetectedPublicIP})
	updated, err := GetEgressNodeByID("health")
	require.NoError(t, err)
	assert.Equal(t, []any{"203.0.113.9", true, http.StatusOK, ""}, []any{updated.DetectedPublicIp, updated.LastProbeSuccess, updated.LastProbeStatusCode, updated.LastProbeError})
	assert.Equal(t, int64(1), GetEgressRuntimeStatusForNode(healthNode).SuccessCount)
	failNode := saveNode(t, &EgressNode{Id: "fail", Name: "fail", Source: EgressNodeSourceManual, HealthCheckUrl: failServer.URL, Enabled: true, Weight: 100, StickyAllowed: true, FailureCooldownSeconds: 30})
	failResult := ProbeEgressNode(context.Background(), failNode)
	assert.False(t, failResult.Success)
	assert.Contains(t, failResult.Error, "health check returned HTTP 502")
	failedNode, err := GetEgressNodeByID("fail")
	require.NoError(t, err)
	assert.Equal(t, []any{false, http.StatusBadGateway}, []any{failedNode.LastProbeSuccess, failedNode.LastProbeStatusCode})
	cooling, _ := IsEgressNodeCooling("fail")
	assert.True(t, cooling)
	common.NodeName = "node-a"
	saveNode(t, &EgressNode{Id: "node-a", Name: "node-a", Source: EgressNodeSourceAutoDiscovered, LastSeenAt: common.GetTimestamp(), Enabled: true, Weight: 100, StickyAllowed: true, FailureCooldownSeconds: 30})
	withPublicIPURLs(t, failServer.URL, okServer.URL)
	directResult, err := ProbeEgressNodeByID(context.Background(), "node-a")
	require.NoError(t, err)
	require.True(t, directResult.Success, directResult.Error)
	assert.Equal(t, "203.0.113.9", directResult.DetectedPublicIP)
	for _, tc := range []struct {
		body, want string
		wantErr    bool
	}{
		{`{"ip":"203.0.113.1"}`, "203.0.113.1", false}, {"198.51.100.7\n", "198.51.100.7", false}, {"  ", "", false}, {"not an ip {}", "", true},
	} {
		ip, err := parsePublicIPBody([]byte(tc.body))
		if tc.wantErr {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		assert.Equal(t, tc.want, ip)
	}
	saveNode(t, &EgressNode{Id: "node-b", Name: "node-b", Source: EgressNodeSourceAutoDiscovered, LastSeenAt: common.GetTimestamp(), Enabled: true, Weight: 100, StickyAllowed: true})
	_, err = ProbeEgressNodeByID(context.Background(), "node-b")
	require.ErrorContains(t, err, "can only be probed by its own node")
	for _, tc := range []struct {
		node   *EgressNode
		ok     bool
		reason string
	}{
		{&EgressNode{Id: "proxy", Source: EgressNodeSourceManual, ProxyUrl: "socks5://127.0.0.1:1080"}, true, ""},
		{&EgressNode{Id: "proxy", Source: EgressNodeSourceManual, ProxyUrl: "socks5://127.0.0.1:1080", AllowedClusterNodeNames: "161"}, false, "not allowed"},
		{&EgressNode{Id: "manual", Source: EgressNodeSourceManual, HealthCheckUrl: "https://example.com"}, true, ""},
		{&EgressNode{Id: "manual", Source: EgressNodeSourceManual}, false, "requires a proxy or health check URL"},
		{&EgressNode{Id: "node-b", Source: EgressNodeSourceAutoDiscovered, LastSeenAt: common.GetTimestamp()}, false, "can only be probed by its own node"},
		{&EgressNode{Id: "node-a", Source: EgressNodeSourceAutoDiscovered, LastSeenAt: common.GetTimestamp() - EgressNodeHeartbeatStaleSeconds - 1}, false, "heartbeat is stale"},
		{nil, false, "egress node is required"},
	} {
		ok, reason := CanProbeEgressNodeFromCurrentNode(tc.node)
		assert.Equal(t, tc.ok, ok)
		assert.Contains(t, reason, tc.reason)
	}
}
func TestEgressProxyHooks(t *testing.T) {
	setupPolicyDB(t)
	prevResolver, prevAfterDo, prevTaskResolver := service.LocalProxyResolver, service.LocalEgressAfterDo, service.LocalTaskProxyResolver
	New().RegisterEarlyHooks()
	t.Cleanup(func() {
		service.LocalProxyResolver, service.LocalEgressAfterDo, service.LocalTaskProxyResolver = prevResolver, prevAfterDo, prevTaskResolver
	})
	node := testNode("node-a", 100, "http://127.0.0.1:8001")
	node.MaxConcurrency = 1
	saveNode(t, node)
	fixedPolicy := testPolicy(t, EgressModeFixed, "node-a")
	fixedPolicy.ChannelId = 7
	defaultPolicy := testPolicy(t, EgressModeDefault, "node-a")
	defaultPolicy.ChannelId = 9
	missingReq := testPolicy(t, EgressModeFixed, "missing")
	missingReq.ChannelId, missingReq.EgressRequired = 8, true
	missingOpt := testPolicy(t, EgressModeFixed, "missing")
	missingOpt.ChannelId = 10
	savePolicies(t, fixedPolicy, defaultPolicy, missingReq, missingOpt)
	c := newEgressContext(7, 0, 0)
	assert.Equal(t, "http://127.0.0.1:8001", service.LocalProxyResolver(c, "http://legacy:8080"))
	assert.Equal(t, "http://127.0.0.1:8001", service.LocalProxyResolver(c, "http://127.0.0.1:8001"))
	assertInflight(t, "node-a", 1)
	resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok"))}
	service.LocalEgressAfterDo(c, resp, nil)
	assertInflight(t, "node-a", 1)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, "ok", string(body))
	require.NoError(t, resp.Body.Close())
	assertInflight(t, "node-a", 0)
	assert.Equal(t, int64(1), GetEgressRuntimeStatusForNode(node).SuccessCount)
	assert.Equal(t, "http://legacy:8080", service.LocalProxyResolver(newEgressContext(9, 0, 0), "http://legacy:8080"))
	assert.Equal(t, "http://legacy:8080", service.LocalProxyResolver(newEgressContext(999, 0, 0), "http://legacy:8080"))
	assert.Equal(t, "http://legacy:8080", service.LocalProxyResolver(newEgressContext(0, 0, 0), "http://legacy:8080"))
	requiredCtx := newEgressContext(8, 0, 0)
	failClosed := service.LocalProxyResolver(requiredCtx, "http://legacy:8080")
	assert.Equal(t, failClosedEgressProxyURL, failClosed)
	_, err = service.GetHttpClientWithProxy(failClosed)
	require.Error(t, err)
	assert.Nil(t, storedEgressResolution(requiredCtx))
	optionalCtx := newEgressContext(10, 0, 0)
	assert.Equal(t, "http://legacy:8080", service.LocalProxyResolver(optionalCtx, "http://legacy:8080"))
	assert.Equal(t, "http://legacy:8080", service.LocalProxyResolver(optionalCtx, "http://127.0.0.1:8001"))
}
func TestEgressAfterDoAndTaskProxy(t *testing.T) {
	setupPolicyDB(t)
	prevResolver, prevAfterDo, prevTaskResolver := service.LocalProxyResolver, service.LocalEgressAfterDo, service.LocalTaskProxyResolver
	New().RegisterEarlyHooks()
	t.Cleanup(func() {
		service.LocalProxyResolver, service.LocalEgressAfterDo, service.LocalTaskProxyResolver = prevResolver, prevAfterDo, prevTaskResolver
	})
	node := testNode("node-b", 100, "http://127.0.0.1:8002")
	node.MaxConcurrency = 1
	saveNode(t, node)
	fixedPolicy := testPolicy(t, EgressModeFixed, "node-b")
	fixedPolicy.ChannelId = 11
	savePolicies(t, fixedPolicy)
	c := newEgressContext(11, 0, 0)
	require.Equal(t, "http://127.0.0.1:8002", service.LocalProxyResolver(c, "http://legacy"))
	service.LocalEgressAfterDo(c, nil, errors.New("boom"))
	assertInflight(t, "node-b", 0)
	status := GetEgressRuntimeStatusForNode(node)
	assert.Equal(t, []any{int64(1), true}, []any{status.FailureCount, status.Cooling})
	assert.Nil(t, storedEgressResolution(c))
	ForgetEgressRuntimeState("node-b")
	c = newEgressContext(11, 0, 0)
	require.Equal(t, "http://127.0.0.1:8002", service.LocalProxyResolver(c, "http://legacy"))
	resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("stream-body"))}
	service.LocalEgressAfterDo(c, resp, nil)
	buf := make([]byte, 4)
	n, err := resp.Body.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, 4, n)
	assertInflight(t, "node-b", 1)
	_, _ = io.ReadAll(resp.Body)
	assertInflight(t, "node-b", 0)
	require.NoError(t, resp.Body.Close())
	ForgetEgressRuntimeState("node-b")
	c = newEgressContext(11, 0, 0)
	require.Equal(t, "http://127.0.0.1:8002", service.LocalProxyResolver(c, "http://legacy"))
	resp = &http.Response{StatusCode: http.StatusBadGateway, Body: io.NopCloser(strings.NewReader("bad"))}
	service.LocalEgressAfterDo(c, resp, nil)
	assert.True(t, GetEgressRuntimeStatusForNode(node).Cooling)
	assertInflight(t, "node-b", 1)
	require.NoError(t, resp.Body.Close())
	assertInflight(t, "node-b", 0)
	ForgetEgressRuntimeState("node-b")
	c = newEgressContext(11, 0, 0)
	require.Equal(t, "http://127.0.0.1:8002", service.LocalProxyResolver(c, "http://legacy"))
	service.LocalEgressAfterDo(c, &http.Response{StatusCode: http.StatusOK}, nil)
	assertInflight(t, "node-b", 0)
	proxy, release := service.LocalTaskProxyResolver(11, "http://legacy")
	assert.Equal(t, "http://127.0.0.1:8002", proxy)
	assertInflight(t, "node-b", 1)
	release()
	release()
	assertInflight(t, "node-b", 0)
	taskDefault := testPolicy(t, EgressModeDefault)
	taskDefault.ChannelId = 12
	taskRequired := testPolicy(t, EgressModeFixed, "missing")
	taskRequired.ChannelId, taskRequired.EgressRequired = 13, true
	savePolicies(t, taskDefault, taskRequired)
	fallbackProxy, releaseDefault := service.LocalTaskProxyResolver(12, "http://legacy")
	requiredProxy, releaseRequired := service.LocalTaskProxyResolver(13, "http://legacy")
	assert.Equal(t, []string{"http://legacy", failClosedEgressProxyURL}, []string{fallbackProxy, requiredProxy})
	releaseDefault()
	releaseRequired()
}

type egressAPIResponse struct {
	Success bool              `json:"success"`
	Message string            `json:"message"`
	Data    common.RawMessage `json:"data"`
}

func callEgressHandler(t *testing.T, handler gin.HandlerFunc, method, target, body string, params gin.Params) egressAPIResponse {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, target, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = params
	handler(c)
	var resp egressAPIResponse
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
	return resp
}
func decodeEgressData[T any](t *testing.T, resp egressAPIResponse) T {
	t.Helper()
	var out T
	require.NoError(t, common.Unmarshal(resp.Data, &out))
	return out
}
func TestEgressRoutesAndHandlers(t *testing.T) {
	setupEgressTest(t)
	router := gin.New()
	New().RegisterAPIRoutes(router.Group("/api"))
	registered := map[string]bool{}
	for _, route := range router.Routes() {
		registered[route.Method+" "+route.Path] = true
	}
	for _, path := range []string{
		"GET /api/egress-nodes/", "POST /api/egress-nodes/", "POST /api/egress-nodes/heartbeat/current",
		"POST /api/egress-nodes/cleanup/historical", "POST /api/egress-nodes/:id/probe",
		"GET /api/egress-nodes/:id", "PUT /api/egress-nodes/:id", "DELETE /api/egress-nodes/:id",
	} {
		assert.True(t, registered[path], path)
	}
	invalidID := callEgressHandler(t, CreateEgressNode, http.MethodPost, "/api/egress-nodes/", `{"id":"   ","proxy_url":"http://x"}`, nil)
	assert.False(t, invalidID.Success)
	assert.Contains(t, invalidID.Message, "egress node ID is required")
	negative := callEgressHandler(t, CreateEgressNode, http.MethodPost, "/api/egress-nodes/", `{"id":"neg","max_concurrency":-1}`, nil)
	assert.False(t, negative.Success)
	assert.Contains(t, negative.Message, "must not be negative")
	created := callEgressHandler(t, CreateEgressNode, http.MethodPost, "/api/egress-nodes/", `{"id":"Tokyo","proxy_url":"socks5://user:pass@127.0.0.1:1080","weight":0}`, nil)
	require.True(t, created.Success, created.Message)
	view := decodeEgressData[EgressNodeView](t, created)
	assert.Equal(t, []any{"tokyo", true, true, 100, 30, "socks5://***@127.0.0.1:1080", true, "available"}, []any{
		view.Id, view.Enabled, view.StickyAllowed, view.Weight, view.FailureCooldownSeconds, view.ProxyUrl, view.ProxyConfigured, view.RuntimeStatus,
	})
	stored, err := GetEgressNodeByID("tokyo")
	require.NoError(t, err)
	assert.Equal(t, "socks5://user:pass@127.0.0.1:1080", stored.ProxyUrl)
	require.NoError(t, UpdateEgressNodeProbeResult("tokyo", 200, true, "", common.GetTimestamp()))
	updated := callEgressHandler(t, UpdateEgressNode, http.MethodPut, "/api/egress-nodes/tokyo", `{"name":"Tokyo updated","source":"manual","enabled":true,"weight":100}`, gin.Params{{Key: "id", Value: "tokyo"}})
	require.True(t, updated.Success, updated.Message)
	stored, err = GetEgressNodeByID("tokyo")
	require.NoError(t, err)
	assert.Equal(t, []any{"Tokyo updated", "socks5://user:pass@127.0.0.1:1080", true}, []any{stored.Name, stored.ProxyUrl, stored.LastProbeSuccess})
	fetched := callEgressHandler(t, GetEgressNode, http.MethodGet, "/api/egress-nodes/tokyo", "", gin.Params{{Key: "id", Value: "tokyo"}})
	require.True(t, fetched.Success)
	assert.Equal(t, "socks5://***@127.0.0.1:1080", decodeEgressData[EgressNodeView](t, fetched).ProxyUrl)
	listed := callEgressHandler(t, GetEgressNodes, http.MethodGet, "/api/egress-nodes/", "", nil)
	require.True(t, listed.Success)
	require.Len(t, decodeEgressData[[]EgressNodeView](t, listed), 1)
	deleted := callEgressHandler(t, HandleDeleteEgressNode, http.MethodDelete, "/api/egress-nodes/tokyo", "", gin.Params{{Key: "id", Value: "tokyo"}})
	require.True(t, deleted.Success)
	_, err = GetEgressNodeByID("tokyo")
	require.Error(t, err)
}
func TestEgressHandlerCleanupProbeRefresh(t *testing.T) {
	setupEgressTest(t)
	now := common.GetTimestamp()
	saveNode(t, &EgressNode{Id: "a4861368d946", Name: "old", Source: EgressNodeSourceAutoDiscovered, LastSeenAt: now - EgressNodeHeartbeatStaleSeconds - 1, Enabled: true, Weight: 100, StickyAllowed: true})
	saveNode(t, &EgressNode{Id: "161", Name: "161", Source: EgressNodeSourceAutoDiscovered, LastSeenAt: now, Enabled: true, Weight: 100, StickyAllowed: true})
	cleanup := callEgressHandler(t, CleanupHistoricalEgressNodes, http.MethodPost, "/api/egress-nodes/cleanup/historical", `{"ids":["A4861368D946"]}`, nil)
	require.True(t, cleanup.Success, cleanup.Message)
	cleanupData := decodeEgressData[struct {
		Deleted    int      `json:"deleted"`
		DeletedIds []string `json:"deleted_ids"`
	}](t, cleanup)
	assert.Equal(t, []any{1, []string{"a4861368d946"}}, []any{cleanupData.Deleted, cleanupData.DeletedIds})
	rejected := callEgressHandler(t, CleanupHistoricalEgressNodes, http.MethodPost, "/api/egress-nodes/cleanup/historical", `{"ids":["161"]}`, nil)
	assert.False(t, rejected.Success)
	assert.Contains(t, rejected.Message, "historical offline")
	assert.False(t, callEgressHandler(t, CleanupHistoricalEgressNodes, http.MethodPost, "/api/egress-nodes/cleanup/historical", `{"ids":[]}`, nil).Success)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ip":"203.0.113.5"}`))
	}))
	defer server.Close()
	saveNode(t, &EgressNode{Id: "probe-me", Name: "probe-me", Source: EgressNodeSourceManual, HealthCheckUrl: server.URL, Enabled: true, Weight: 100, StickyAllowed: true, FailureCooldownSeconds: 30})
	probed := callEgressHandler(t, HandleProbeEgressNode, http.MethodPost, "/api/egress-nodes/probe-me/probe", "", gin.Params{{Key: "id", Value: "probe-me"}})
	require.True(t, probed.Success, probed.Message)
	probeResult := decodeEgressData[EgressProbeResult](t, probed)
	assert.Equal(t, []any{true, "203.0.113.5"}, []any{probeResult.Success, probeResult.DetectedPublicIP})
	probedNode, err := GetEgressNodeByID("probe-me")
	require.NoError(t, err)
	assert.Equal(t, []any{true, "203.0.113.5"}, []any{probedNode.LastProbeSuccess, probedNode.DetectedPublicIp})
	common.NodeName = "node-x"
	withPublicIPURLs(t, server.URL)
	refreshed := callEgressHandler(t, RefreshCurrentEgressNode, http.MethodPost, "/api/egress-nodes/heartbeat/current", "", nil)
	require.True(t, refreshed.Success, refreshed.Message)
	refreshedView := decodeEgressData[EgressNodeView](t, refreshed)
	assert.Equal(t, []any{"node-x", "203.0.113.5", true}, []any{refreshedView.Id, refreshedView.DetectedPublicIp, refreshedView.LastProbeSuccess})
}
func TestEgressConfigAndJobs(t *testing.T) {
	setupEgressTest(t)
	RegisterConfig()
	assert.NotNil(t, config.GlobalConfig.Get(egressSettingName))
	settings := GetSetting()
	assert.Equal(t, []int{60, 30, 10, 30, 600}, []int{
		settings.ProbeIntervalSeconds, settings.HeartbeatIntervalSeconds, settings.ProbeTimeoutSeconds,
		settings.DefaultFailureCooldownSeconds, settings.ConcurrencyCounterTtlSeconds,
	})
	db := model.DB
	model.DB = nil
	noDBStop, err := New().StartJobs(context.Background())
	require.NoError(t, err)
	assert.Nil(t, noDBStop)
	model.DB = db
	common.NodeName = "job-node"
	stop, err := New().StartJobs(context.Background())
	require.NoError(t, err)
	require.NotNil(t, stop)
	stop()
	stop()
	node, err := GetEgressNodeByID("job-node")
	require.NoError(t, err)
	assert.Equal(t, EgressNodeSourceAutoDiscovered, node.Source)
	handler := newProbeHandler()
	assert.Equal(t, []any{ProbeTaskType, true, 60 * time.Second}, []any{handler.Type(), handler.Enabled(), handler.Interval()})
	assert.Nil(t, handler.NewPayload())
	require.NoError(t, model.DB.AutoMigrate(&model.SystemTask{}, &model.SystemTaskLock{}))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ip":"203.0.113.77"}`))
	}))
	defer server.Close()
	withPublicIPURLs(t, server.URL)
	saveNode(t, &EgressNode{Id: "probe-node", Name: "probe-node", Source: EgressNodeSourceManual, HealthCheckUrl: server.URL, Enabled: true, Weight: 100, StickyAllowed: true, FailureCooldownSeconds: 30})
	task, err := model.CreateSystemTask(ProbeTaskType, nil, nil)
	require.NoError(t, err)
	runnerID := "egress-test-runner"
	claimed, ok, err := model.ClaimSystemTask(task.ID, ProbeTaskType, runnerID, common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, ok)
	handler.Run(context.Background(), claimed, runnerID)
	finished, err := model.GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	require.NotNil(t, finished)
	assert.Equal(t, model.SystemTaskStatusSucceeded, finished.Status)
	result := decodeEgressData[EgressProbeTaskResult](t, egressAPIResponse{Data: common.RawMessage(finished.Result)})
	assert.Equal(t, []int{2, 2, 2, 0}, []int{result.Total, result.Probed, result.Succeeded, result.Failed})
}
