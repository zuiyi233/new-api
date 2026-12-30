package egress

import (
	"context"
	"fmt"
	"hash/fnv"
	"math/rand"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/ext/channelpolicy"

	"github.com/gin-gonic/gin"
)

const (
	EgressModeDefault = "default"
	EgressModeFixed   = "fixed"
	EgressModePool    = "pool"

	EgressStrategyFixed              = "fixed"
	EgressStrategyWeightedRandom     = "weighted_random"
	EgressStrategyStickyConversation = "sticky_conversation"
	EgressStrategyFailover           = "failover"
	EgressStrategyHealthWeighted     = "health_weighted"

	EgressFallbackNone        = ""
	EgressFallbackLegacyProxy = "legacy_proxy"
	EgressFallbackDirect      = "direct"
	EgressFallbackPoolBusy    = "pool_busy"
)

type EgressResolution struct {
	EgressID       string                      `json:"egress_id,omitempty"`
	EgressName     string                      `json:"egress_name,omitempty"`
	EgressRegion   string                      `json:"egress_region,omitempty"`
	EgressSource   string                      `json:"egress_source,omitempty"`
	EgressStrategy string                      `json:"egress_strategy,omitempty"`
	ProxyURL       string                      `json:"-"`
	ProxyMasked    string                      `json:"proxy_masked,omitempty"`
	FallbackReason string                      `json:"fallback_reason,omitempty"`
	Limit          *EgressLimitLease           `json:"-"`
	Node           *EgressNode                 `json:"-"`
	Policy         channelpolicy.ChannelPolicy `json:"-"`
}

func ResolveChannelEgress(c *gin.Context, channelID int, policy channelpolicy.ChannelPolicy, fallbackProxy string) (*EgressResolution, error) {
	mode := strings.ToLower(strings.TrimSpace(policy.EgressMode))
	if mode == "" {
		mode = EgressModeDefault
	}
	switch mode {
	case EgressModeDefault:
		return resolveLegacyProxy(fallbackProxy, policy), nil
	case EgressModeFixed:
		return resolveFixedEgress(c, policy, fallbackProxy)
	case EgressModePool:
		return resolvePoolEgress(c, policy, fallbackProxy)
	default:
		return nil, fmt.Errorf("unsupported egress mode: %s", mode)
	}
}

func parseEgressPolicyIDs(policy channelpolicy.ChannelPolicy) []string {
	raw := strings.TrimSpace(policy.EgressIDs)
	if raw == "" {
		return nil
	}
	var ids []string
	if err := common.UnmarshalJsonStr(raw, &ids); err != nil {
		common.SysLog(common.LogText("egress: invalid egress_ids for channel #%d: %s", policy.ChannelId, err.Error()))
		return nil
	}
	return ids
}

func ReleaseResolvedEgress(resolution *EgressResolution) {
	if resolution == nil || resolution.Limit == nil {
		return
	}
	resolution.Limit.Release()
}

func BuildEgressAdminInfo(resolution *EgressResolution) map[string]any {
	if resolution == nil {
		return nil
	}
	info := map[string]any{}
	if resolution.EgressID != "" {
		info["egress_id"] = resolution.EgressID
	}
	if resolution.EgressName != "" {
		info["egress_name"] = resolution.EgressName
	}
	if resolution.EgressRegion != "" {
		info["egress_region"] = resolution.EgressRegion
	}
	if resolution.EgressSource != "" {
		info["egress_source"] = resolution.EgressSource
	}
	if resolution.EgressStrategy != "" {
		info["egress_strategy"] = resolution.EgressStrategy
	}
	if resolution.ProxyMasked != "" {
		info["egress_proxy"] = resolution.ProxyMasked
	}
	if resolution.FallbackReason != "" {
		info["egress_fallback_reason"] = resolution.FallbackReason
	}
	if len(info) == 0 {
		return nil
	}
	return info
}

func resolveLegacyProxy(fallbackProxy string, policy channelpolicy.ChannelPolicy) *EgressResolution {
	proxy := strings.TrimSpace(fallbackProxy)
	if proxy == "" {
		return &EgressResolution{
			FallbackReason: EgressFallbackDirect,
			Policy:         policy,
		}
	}
	return &EgressResolution{
		ProxyURL:       proxy,
		ProxyMasked:    MaskProxyURL(proxy),
		FallbackReason: EgressFallbackLegacyProxy,
		Policy:         policy,
	}
}

func resolveFixedEgress(c *gin.Context, policy channelpolicy.ChannelPolicy, fallbackProxy string) (*EgressResolution, error) {
	ids := parseEgressPolicyIDs(policy)
	if len(ids) == 0 {
		if policy.EgressRequired {
			return nil, fmt.Errorf("fixed egress requires an egress node")
		}
		return resolveLegacyProxy(fallbackProxy, policy), nil
	}
	id := NormalizeEgressNodeID(ids[0])
	if id == "" {
		return nil, fmt.Errorf("fixed egress id is empty")
	}
	node, err := GetEgressNodeByID(id)
	if err != nil {
		if policy.EgressRequired {
			return nil, fmt.Errorf("fixed egress %s not found: %w", id, err)
		}
		return resolveLegacyProxy(fallbackProxy, policy), nil
	}
	if reason := fixedEgressUnavailableReason(node); reason != nil {
		if policy.EgressRequired {
			return nil, reason
		}
		return resolveLegacyProxy(fallbackProxy, policy), nil
	}
	resolution, err := buildNodeResolution(c, policy, node, EgressStrategyFixed)
	if err != nil {
		if policy.EgressRequired {
			return nil, err
		}
		return resolveLegacyProxy(fallbackProxy, policy), nil
	}
	if resolution == nil {
		if policy.EgressRequired {
			return nil, fmt.Errorf("fixed egress %s is busy", id)
		}
		fallback := resolveLegacyProxy(fallbackProxy, policy)
		fallback.FallbackReason = EgressFallbackPoolBusy
		return fallback, nil
	}
	return resolution, nil
}

func fixedEgressUnavailableReason(node *EgressNode) error {
	if !node.Enabled {
		return fmt.Errorf("fixed egress %s is disabled", node.Id)
	}
	if IsEgressNodeHeartbeatStale(node) {
		return fmt.Errorf("fixed egress %s heartbeat is stale", node.Id)
	}
	if !IsEgressNodeAllowedOnCurrentClusterNode(node) {
		return fmt.Errorf("fixed egress %s is not allowed on cluster node %s", node.Id, CurrentEgressNodeID())
	}
	if cooling, remaining := IsEgressNodeCooling(node.Id); cooling {
		return fmt.Errorf("fixed egress %s is cooling down for %d seconds", node.Id, remaining)
	}
	if strings.TrimSpace(node.ProxyUrl) == "" && !isCurrentAutoDiscoveredDirectNode(node) {
		return fmt.Errorf("fixed egress %s is a cluster-direct node and is not the current node", node.Id)
	}
	return nil
}

func resolvePoolEgress(c *gin.Context, policy channelpolicy.ChannelPolicy, fallbackProxy string) (*EgressResolution, error) {
	nodes := loadEligibleEgressNodes(parseEgressPolicyIDs(policy))
	if len(nodes) == 0 {
		if policy.EgressRequired {
			return nil, fmt.Errorf("egress pool has no eligible node")
		}
		return resolveLegacyProxy(fallbackProxy, policy), nil
	}

	strategy := normalizeEgressStrategy(policy)
	ordered := orderEgressNodes(c, policy, nodes, strategy)
	waitMs := maxEgressQueueWaitMs(ordered)
	deadline := time.Now().Add(time.Duration(waitMs) * time.Millisecond)
	for {
		for _, node := range ordered {
			resolution, err := buildNodeResolution(c, policy, node, strategy)
			if err != nil {
				return nil, err
			}
			if resolution != nil {
				return resolution, nil
			}
		}
		if waitMs <= 0 || time.Now().After(deadline) {
			if policy.EgressRequired {
				return nil, fmt.Errorf("egress pool has no available node")
			}
			fallback := resolveLegacyProxy(fallbackProxy, policy)
			fallback.FallbackReason = EgressFallbackPoolBusy
			return fallback, nil
		}
		timer := time.NewTimer(egressPoolPollInterval(waitMs))
		select {
		case <-requestContext(c).Done():
			if !timer.Stop() {
				<-timer.C
			}
			return nil, requestContext(c).Err()
		case <-timer.C:
		}
		ordered = orderEgressNodes(c, policy, nodes, strategy)
	}
}

func buildNodeResolution(c *gin.Context, policy channelpolicy.ChannelPolicy, node *EgressNode, strategy string) (*EgressResolution, error) {
	if node == nil {
		return nil, nil
	}
	proxy := strings.TrimSpace(node.ProxyUrl)
	if proxy == "" && !isCurrentAutoDiscoveredDirectNode(node) {
		return nil, nil
	}
	lease, acquired, err := acquireEgressLimits(requestContext(c), node, requestIDFromContext(c))
	if err != nil {
		return nil, err
	}
	if !acquired {
		RecordEgressLimitHit(node.Id)
		return nil, nil
	}
	return &EgressResolution{
		EgressID:       node.Id,
		EgressName:     node.Name,
		EgressRegion:   node.Region,
		EgressSource:   node.Source,
		EgressStrategy: strategy,
		ProxyURL:       proxy,
		ProxyMasked:    MaskProxyURL(proxy),
		Limit:          lease,
		Node:           node,
		Policy:         policy,
	}, nil
}

func loadEligibleEgressNodes(ids []string) []*EgressNode {
	nodes := make([]*EgressNode, 0, len(ids))
	seen := map[string]bool{}
	for _, rawID := range ids {
		id := NormalizeEgressNodeID(rawID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		node, err := GetEgressNodeByID(id)
		if err != nil || node == nil {
			continue
		}
		if !node.Enabled {
			continue
		}
		if IsEgressNodeHeartbeatStale(node) {
			continue
		}
		if strings.TrimSpace(node.ProxyUrl) == "" && !isCurrentAutoDiscoveredDirectNode(node) {
			continue
		}
		if !IsEgressNodeAllowedOnCurrentClusterNode(node) {
			continue
		}
		if cooling, _ := IsEgressNodeCooling(node.Id); cooling {
			continue
		}
		nodes = append(nodes, node)
	}
	return nodes
}

func isCurrentAutoDiscoveredDirectNode(node *EgressNode) bool {
	if node == nil {
		return false
	}
	return node.Source == EgressNodeSourceAutoDiscovered &&
		strings.TrimSpace(node.ProxyUrl) == "" &&
		!IsEgressNodeHeartbeatStale(node) &&
		NormalizeEgressNodeID(node.Id) == CurrentEgressNodeID()
}

func normalizeEgressStrategy(policy channelpolicy.ChannelPolicy) string {
	strategy := strings.TrimSpace(policy.EgressStrategy)
	if policy.EgressFailoverEnabled && (strategy == "" || strategy == EgressStrategyFixed) {
		return EgressStrategyFailover
	}
	switch strategy {
	case EgressStrategyWeightedRandom:
		return EgressStrategyWeightedRandom
	case EgressStrategyStickyConversation:
		return EgressStrategyStickyConversation
	case EgressStrategyFailover:
		return EgressStrategyFailover
	case EgressStrategyHealthWeighted:
		return EgressStrategyHealthWeighted
	case EgressStrategyFixed:
		return EgressStrategyFixed
	default:
		return EgressStrategyWeightedRandom
	}
}

func orderEgressNodes(c *gin.Context, policy channelpolicy.ChannelPolicy, nodes []*EgressNode, strategy string) []*EgressNode {
	switch strategy {
	case EgressStrategyFailover:
		return append([]*EgressNode(nil), nodes...)
	case EgressStrategyStickyConversation:
		return stickyEgressOrder(c, policy, nodes)
	case EgressStrategyHealthWeighted:
		return healthWeightedEgressOrder(nodes)
	default:
		return weightedEgressOrder(nodes)
	}
}

func weightedEgressOrder(nodes []*EgressNode) []*EgressNode {
	remaining := append([]*EgressNode(nil), nodes...)
	ordered := make([]*EgressNode, 0, len(remaining))
	for len(remaining) > 0 {
		total := 0
		for _, node := range remaining {
			total += normalizedEgressWeight(node)
		}
		if total <= 0 {
			rand.Shuffle(len(remaining), func(i, j int) {
				remaining[i], remaining[j] = remaining[j], remaining[i]
			})
			return append(ordered, remaining...)
		}
		pick := rand.Intn(total)
		acc := 0
		selected := 0
		for i, node := range remaining {
			acc += normalizedEgressWeight(node)
			if pick < acc {
				selected = i
				break
			}
		}
		ordered = append(ordered, remaining[selected])
		remaining = append(remaining[:selected], remaining[selected+1:]...)
	}
	return ordered
}

func healthWeightedEgressOrder(nodes []*EgressNode) []*EgressNode {
	remaining := append([]*EgressNode(nil), nodes...)
	ordered := make([]*EgressNode, 0, len(remaining))
	for len(remaining) > 0 {
		total := 0
		for _, node := range remaining {
			total += healthWeightedEgressWeight(node)
		}
		if total <= 0 {
			return append(ordered, weightedEgressOrder(remaining)...)
		}
		pick := rand.Intn(total)
		acc := 0
		selected := 0
		for i, node := range remaining {
			acc += healthWeightedEgressWeight(node)
			if pick < acc {
				selected = i
				break
			}
		}
		ordered = append(ordered, remaining[selected])
		remaining = append(remaining[:selected], remaining[selected+1:]...)
	}
	return ordered
}

func stickyEgressOrder(c *gin.Context, policy channelpolicy.ChannelPolicy, nodes []*EgressNode) []*EgressNode {
	stickyKey := resolveEgressStickyKey(c, policy)
	if stickyKey == "" {
		return weightedEgressOrder(nodes)
	}
	total := 0
	for _, node := range nodes {
		if !node.StickyAllowed {
			continue
		}
		total += normalizedEgressWeight(node)
	}
	if total <= 0 {
		return weightedEgressOrder(nodes)
	}
	pick := int(hashString64(stickyKey) % uint64(total))
	acc := 0
	selected := -1
	for i, node := range nodes {
		if !node.StickyAllowed {
			continue
		}
		acc += normalizedEgressWeight(node)
		if pick < acc {
			selected = i
			break
		}
	}
	if selected < 0 {
		return weightedEgressOrder(nodes)
	}
	ordered := []*EgressNode{nodes[selected]}
	for i, node := range nodes {
		if i != selected {
			ordered = append(ordered, node)
		}
	}
	return ordered
}

func resolveEgressStickyKey(c *gin.Context, policy channelpolicy.ChannelPolicy) string {
	if configured := strings.TrimSpace(policy.EgressStickyKey); configured != "" {
		return "configured:" + configured
	}
	if c == nil {
		return ""
	}
	if tokenID := common.GetContextKeyInt(c, constant.ContextKeyTokenId); tokenID > 0 {
		return fmt.Sprintf("token:%d", tokenID)
	}
	if userID := common.GetContextKeyInt(c, constant.ContextKeyUserId); userID > 0 {
		return fmt.Sprintf("user:%d", userID)
	}
	return ""
}

func normalizedEgressWeight(node *EgressNode) int {
	if node == nil || node.Weight <= 0 {
		return 1
	}
	return node.Weight
}

func healthWeightedEgressWeight(node *EgressNode) int {
	base := normalizedEgressWeight(node)
	if node == nil {
		return 1
	}
	status := GetEgressRuntimeStatusForNode(node)
	score := 100
	if status.LastProbeAt > 0 && !status.LastProbeSuccess {
		score -= 50
	}
	if status.FailureCount > status.SuccessCount {
		score -= 25
	}
	if status.LimitHitCount > 0 && status.LimitHitCount >= status.SuccessCount+status.FailureCount {
		score -= 20
	}
	score -= limitUsagePenalty(status.ConcurrencyInflight, node.MaxConcurrency)
	score -= limitUsagePenalty(status.RpsCurrent, node.MaxRps)
	score -= limitUsagePenalty(status.RpmCurrent, node.MaxRpm)
	if score < 10 {
		score = 10
	}
	weighted := base * score / 100
	if weighted < 1 {
		return 1
	}
	return weighted
}

func limitUsagePenalty(current int64, limit int) int {
	if limit <= 0 || current <= 0 {
		return 0
	}
	usagePercent := int(current * 100 / int64(limit))
	switch {
	case usagePercent >= 100:
		return 60
	case usagePercent >= 90:
		return 45
	case usagePercent >= 75:
		return 30
	case usagePercent >= 50:
		return 15
	default:
		return 0
	}
}

func hashString64(value string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(value))
	return h.Sum64()
}

func maxEgressQueueWaitMs(nodes []*EgressNode) int {
	waitMs := 0
	for _, node := range nodes {
		if node == nil {
			continue
		}
		if node.MaxConcurrency <= 0 && node.MaxRps <= 0 && node.MaxRpm <= 0 {
			continue
		}
		if node.QueueWaitMs > waitMs {
			waitMs = node.QueueWaitMs
		}
	}
	return waitMs
}

func egressPoolPollInterval(waitMs int) time.Duration {
	if waitMs <= 0 {
		return 50 * time.Millisecond
	}
	pollMs := waitMs / 20
	if pollMs < 30 {
		pollMs = 30
	}
	if pollMs > 200 {
		pollMs = 200
	}
	return time.Duration(pollMs) * time.Millisecond
}

func requestContext(c *gin.Context) context.Context {
	if c != nil && c.Request != nil && c.Request.Context() != nil {
		return c.Request.Context()
	}
	return context.Background()
}

func requestIDFromContext(c *gin.Context) string {
	if c == nil {
		return common.GetUUID()
	}
	if requestID := c.GetString(common.RequestIdKey); requestID != "" {
		return requestID
	}
	return common.GetUUID()
}
