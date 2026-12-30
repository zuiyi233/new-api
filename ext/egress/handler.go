package egress

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type egressNodeRequest struct {
	Id                      string   `json:"id"`
	Name                    string   `json:"name"`
	Region                  string   `json:"region"`
	Source                  string   `json:"source"`
	ClusterNodeName         string   `json:"cluster_node_name"`
	ClusterRole             string   `json:"cluster_role"`
	AllowedClusterNodeNames []string `json:"allowed_cluster_node_names"`
	DetectedPublicIp        string   `json:"detected_public_ip"`
	ProxyUrl                *string  `json:"proxy_url"`
	Enabled                 *bool    `json:"enabled"`
	Weight                  int      `json:"weight"`
	MaxConcurrency          int      `json:"max_concurrency"`
	MaxRps                  int      `json:"max_rps"`
	MaxRpm                  int      `json:"max_rpm"`
	QueueWaitMs             int      `json:"queue_wait_ms"`
	FailureCooldownSeconds  int      `json:"failure_cooldown_seconds"`
	HealthCheckUrl          string   `json:"health_check_url"`
	StickyAllowed           *bool    `json:"sticky_allowed"`
	Notes                   string   `json:"notes"`
}

type egressNodeCleanupRequest struct {
	Ids []string `json:"ids"`
}

type egressNodeCleanupTarget struct {
	rawID        string
	normalizedID string
	storedID     string
}

func GetEgressNodes(c *gin.Context) {
	nodes, err := ListEgressNodes()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	views := make([]EgressNodeView, 0, len(nodes))
	for i := range nodes {
		views = append(views, buildEgressNodeView(&nodes[i]))
	}
	common.ApiSuccess(c, views)
}

func GetEgressNode(c *gin.Context) {
	node, err := GetEgressNodeByID(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, buildEgressNodeView(node))
}

func CreateEgressNode(c *gin.Context) {
	req := egressNodeRequest{}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiError(c, err)
		return
	}
	node, err := buildEgressNodeFromRequest(req, nil)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := SaveEgressNode(node); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, buildEgressNodeView(node))
}

func UpdateEgressNode(c *gin.Context) {
	existing, err := GetEgressNodeByID(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	req := egressNodeRequest{}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiError(c, err)
		return
	}
	req.Id = existing.Id
	node, err := buildEgressNodeFromRequest(req, existing)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := SaveEgressNode(node); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, buildEgressNodeView(node))
}

func HandleDeleteEgressNode(c *gin.Context) {
	id := c.Param("id")
	if err := DeleteEgressNode(id); err != nil {
		common.ApiError(c, err)
		return
	}
	ForgetEgressRuntimeState(id)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
}

func CleanupHistoricalEgressNodes(c *gin.Context) {
	req := egressNodeCleanupRequest{}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiError(c, err)
		return
	}
	targets := normalizeUniqueEgressNodeCleanupTargets(req.Ids)
	if len(targets) == 0 {
		common.ApiError(c, errors.New("select historical egress nodes to clean up"))
		return
	}
	db, err := egressDB()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	deleted := make([]string, 0, len(targets))
	err = db.Transaction(func(tx *gorm.DB) error {
		for idx := range targets {
			node, err := resolveEgressNodeCleanupTargetWithDB(tx, targets[idx])
			if err != nil {
				return err
			}
			if !isHistoricalAutoDiscoveredEgressNode(node) {
				return fmt.Errorf("egress node %s is not a historical offline node that can be cleaned up", targets[idx].normalizedID)
			}
			targets[idx].storedID = node.Id
		}
		for _, target := range targets {
			if err := tx.Delete(&EgressNode{}, "id = ?", target.storedID).Error; err != nil {
				return err
			}
			deleted = append(deleted, target.normalizedID)
		}
		return nil
	})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	for _, target := range targets {
		ForgetEgressRuntimeState(target.storedID)
	}
	common.ApiSuccess(c, gin.H{
		"deleted_ids": deleted,
		"deleted":     len(deleted),
	})
}

func RefreshCurrentEgressNode(c *gin.Context) {
	if err := RegisterCurrentEgressNodeHeartbeat(); err != nil {
		common.ApiError(c, err)
		return
	}
	node, err := GetEgressNodeByID(CurrentEgressNodeID())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if supported, _ := CanProbeEgressNodeFromCurrentNode(node); supported {
		probeCtx, cancel := context.WithTimeout(requestContext(c), 12*time.Second)
		defer cancel()
		_ = ProbeEgressNode(probeCtx, node)
		if refreshed, refreshErr := GetEgressNodeByID(node.Id); refreshErr == nil && refreshed != nil {
			node = refreshed
		}
	}
	common.ApiSuccess(c, buildEgressNodeView(node))
}

func HandleProbeEgressNode(c *gin.Context) {
	result, err := ProbeEgressNodeByID(requestContext(c), c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": result.Success,
		"message": result.Error,
		"data":    result,
	})
}

func buildEgressNodeFromRequest(req egressNodeRequest, existing *EgressNode) (*EgressNode, error) {
	id := NormalizeEgressNodeID(req.Id)
	if existing != nil {
		id = existing.Id
	}
	if id == "" {
		return nil, errors.New("egress node ID is required")
	}
	node := &EgressNode{
		Id:                      id,
		Name:                    strings.TrimSpace(req.Name),
		Region:                  strings.TrimSpace(req.Region),
		Source:                  normalizeEgressSource(req.Source),
		ClusterNodeName:         strings.TrimSpace(req.ClusterNodeName),
		ClusterRole:             strings.TrimSpace(req.ClusterRole),
		AllowedClusterNodeNames: NormalizeEgressNodeIDList(req.AllowedClusterNodeNames),
		DetectedPublicIp:        strings.TrimSpace(req.DetectedPublicIp),
		Enabled:                 true,
		Weight:                  req.Weight,
		MaxConcurrency:          req.MaxConcurrency,
		MaxRps:                  req.MaxRps,
		MaxRpm:                  req.MaxRpm,
		QueueWaitMs:             req.QueueWaitMs,
		FailureCooldownSeconds:  req.FailureCooldownSeconds,
		HealthCheckUrl:          strings.TrimSpace(req.HealthCheckUrl),
		StickyAllowed:           true,
		Notes:                   strings.TrimSpace(req.Notes),
	}
	if existing != nil {
		node.CreatedAt = existing.CreatedAt
		node.LastSeenAt = existing.LastSeenAt
		node.LastProbeAt = existing.LastProbeAt
		node.LastProbeSuccess = existing.LastProbeSuccess
		node.LastProbeStatusCode = existing.LastProbeStatusCode
		node.LastProbeError = existing.LastProbeError
		if node.AllowedClusterNodeNames == "" {
			node.AllowedClusterNodeNames = existing.AllowedClusterNodeNames
		}
		if node.DetectedPublicIp == "" {
			node.DetectedPublicIp = existing.DetectedPublicIp
		}
		node.Enabled = existing.Enabled
		node.StickyAllowed = existing.StickyAllowed
		if node.Name == "" {
			node.Name = existing.Name
		}
		if node.Source == "" {
			node.Source = existing.Source
		}
		node.ProxyUrl = existing.ProxyUrl
	}
	if node.Name == "" {
		node.Name = id
	}
	if node.Source == "" {
		node.Source = EgressNodeSourceManual
	}
	if node.Weight <= 0 {
		node.Weight = 100
	}
	if node.FailureCooldownSeconds <= 0 {
		node.FailureCooldownSeconds = defaultEgressFailureCooldownSeconds()
	}
	if req.ProxyUrl != nil {
		node.ProxyUrl = strings.TrimSpace(*req.ProxyUrl)
	}
	if req.Enabled != nil {
		node.Enabled = *req.Enabled
	}
	if req.StickyAllowed != nil {
		node.StickyAllowed = *req.StickyAllowed
	}
	if node.MaxConcurrency < 0 || node.MaxRps < 0 || node.MaxRpm < 0 || node.QueueWaitMs < 0 {
		return nil, errors.New("egress node limits must not be negative")
	}
	return node, nil
}

func normalizeEgressSource(source string) string {
	switch strings.TrimSpace(source) {
	case EgressNodeSourceAutoDiscovered:
		return EgressNodeSourceAutoDiscovered
	case EgressNodeSourceImported:
		return EgressNodeSourceImported
	case EgressNodeSourceManual:
		return EgressNodeSourceManual
	default:
		return ""
	}
}

func buildEgressNodeView(node *EgressNode) EgressNodeView {
	view := node.ToView(false)
	runtime := GetEgressRuntimeStatusForNode(node)
	if !node.Enabled {
		runtime.Status = "disabled"
	} else if IsEgressNodeHeartbeatStale(node) {
		runtime.Status = "offline"
	} else if strings.TrimSpace(node.ProxyUrl) == "" && node.Source == EgressNodeSourceAutoDiscovered {
		runtime.Status = "cluster_direct"
	} else if strings.TrimSpace(node.ProxyUrl) == "" {
		runtime.Status = "missing_proxy"
	} else if runtime.Status == "" {
		runtime.Status = "available"
	}
	view.RuntimeStatus = runtime.Status
	view.Cooling = runtime.Cooling
	view.CooldownRemainingSeconds = runtime.CooldownRemainingSeconds
	view.SuccessCount = runtime.SuccessCount
	view.FailureCount = runtime.FailureCount
	view.LimitHitCount = runtime.LimitHitCount
	view.ConcurrencyInflight = runtime.ConcurrencyInflight
	view.ConcurrencyRemaining = runtime.ConcurrencyRemaining
	view.RpsCurrent = runtime.RpsCurrent
	view.RpsRemaining = runtime.RpsRemaining
	view.RpmCurrent = runtime.RpmCurrent
	view.RpmRemaining = runtime.RpmRemaining
	view.LastProbeAt = runtime.LastProbeAt
	view.LastProbeSuccess = runtime.LastProbeSuccess
	view.LastProbeStatusCode = runtime.LastProbeStatusCode
	view.LastProbeError = runtime.LastProbeError
	view.ProbeSupported, view.ProbeUnsupportedReason = CanProbeEgressNodeFromCurrentNode(node)
	return view
}

func normalizeUniqueEgressNodeCleanupTargets(ids []string) []egressNodeCleanupTarget {
	seen := make(map[string]struct{}, len(ids))
	targets := make([]egressNodeCleanupTarget, 0, len(ids))
	for _, raw := range ids {
		normalizedID := NormalizeEgressNodeID(raw)
		if normalizedID == "" {
			continue
		}
		if _, ok := seen[normalizedID]; ok {
			continue
		}
		seen[normalizedID] = struct{}{}
		targets = append(targets, egressNodeCleanupTarget{
			rawID:        strings.TrimSpace(raw),
			normalizedID: normalizedID,
		})
	}
	return targets
}

func resolveEgressNodeCleanupTargetWithDB(db *gorm.DB, target egressNodeCleanupTarget) (*EgressNode, error) {
	if db == nil {
		db = model.DB
	}
	var txNode EgressNode
	if target.normalizedID != "" {
		if txErr := db.Where("id = ?", target.normalizedID).First(&txNode).Error; txErr == nil {
			return &txNode, nil
		} else if !errors.Is(txErr, gorm.ErrRecordNotFound) {
			return nil, txErr
		}
	}
	rawID := strings.TrimSpace(target.rawID)
	if rawID == "" {
		return nil, gorm.ErrRecordNotFound
	}
	if txErr := db.Where("id = ?", rawID).First(&txNode).Error; txErr != nil {
		return nil, txErr
	}
	return &txNode, nil
}

func isHistoricalAutoDiscoveredEgressNode(node *EgressNode) bool {
	return node != nil &&
		node.Source == EgressNodeSourceAutoDiscovered &&
		IsEgressNodeHeartbeatStale(node) &&
		isLegacyAutoDiscoveredEgressNodeID(node.Id)
}

func isLegacyAutoDiscoveredEgressNodeID(id string) bool {
	id = NormalizeEgressNodeID(id)
	if id == "default-node" {
		return true
	}
	if len(id) != 12 && len(id) != 64 {
		return false
	}
	for _, ch := range id {
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}
