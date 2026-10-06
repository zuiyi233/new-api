// LOCAL-ONLY: egress 本地出口代理节点控制器 (2026-09-10)
package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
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
	nodes, err := model.ListEgressNodes()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	views := make([]model.EgressNodeView, 0, len(nodes))
	for i := range nodes {
		views = append(views, buildEgressNodeView(&nodes[i]))
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    views,
	})
}

func GetEgressNode(c *gin.Context) {
	node, err := model.GetEgressNodeByID(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    buildEgressNodeView(node),
	})
}

func CreateEgressNode(c *gin.Context) {
	req := egressNodeRequest{}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiError(c, err)
		return
	}
	node, err := buildEgressNodeFromRequest(req, nil)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	if err := model.SaveEgressNode(node); err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    buildEgressNodeView(node),
	})
}

func UpdateEgressNode(c *gin.Context) {
	existing, err := model.GetEgressNodeByID(c.Param("id"))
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
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	if err := model.SaveEgressNode(node); err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    buildEgressNodeView(node),
	})
}

func DeleteEgressNode(c *gin.Context) {
	id := c.Param("id")
	if err := model.DeleteEgressNode(id); err != nil {
		common.ApiError(c, err)
		return
	}
	service.ForgetEgressRuntimeState(id)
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
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "请选择要清理的历史出口节点",
		})
		return
	}
	deleted := make([]string, 0, len(targets))

	if err := model.DB.Transaction(func(tx *gorm.DB) error {
		for idx := range targets {
			node, err := resolveEgressNodeCleanupTargetWithDB(tx, targets[idx])
			if err != nil {
				return err
			}
			if !isHistoricalAutoDiscoveredEgressNode(node) {
				return fmt.Errorf("出口节点 %s 不是可批量清理的历史离线节点", targets[idx].normalizedID)
			}
			targets[idx].storedID = node.Id
		}
		for _, target := range targets {
			if err := tx.Delete(&model.EgressNode{}, "id = ?", target.storedID).Error; err != nil {
				return err
			}
			deleted = append(deleted, target.normalizedID)
		}
		return nil
	}); err != nil {
		common.ApiError(c, err)
		return
	}
	for _, target := range targets {
		service.ForgetEgressRuntimeState(target.storedID)
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"deleted_ids": deleted,
			"deleted":     len(deleted),
		},
	})
}

func RefreshCurrentEgressNode(c *gin.Context) {
	if err := model.RegisterCurrentEgressNodeHeartbeat(); err != nil {
		common.ApiError(c, err)
		return
	}
	node, err := model.GetEgressNodeByID(model.CurrentEgressNodeID())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if supported, _ := service.CanProbeEgressNodeFromCurrentNode(node); supported {
		probeCtx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
		defer cancel()
		_ = service.ProbeEgressNode(probeCtx, node)
		if refreshed, refreshErr := model.GetEgressNodeByID(node.Id); refreshErr == nil && refreshed != nil {
			node = refreshed
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    buildEgressNodeView(node),
	})
}

func ProbeEgressNode(c *gin.Context) {
	result, err := service.ProbeEgressNodeByID(c.Request.Context(), c.Param("id"))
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

func buildEgressNodeFromRequest(req egressNodeRequest, existing *model.EgressNode) (*model.EgressNode, error) {
	id := model.NormalizeEgressNodeID(req.Id)
	if existing != nil {
		id = existing.Id
	}
	if id == "" {
		return nil, fmt.Errorf("出口节点 ID 不能为空")
	}
	node := &model.EgressNode{
		Id:                      id,
		Name:                    strings.TrimSpace(req.Name),
		Region:                  strings.TrimSpace(req.Region),
		Source:                  normalizeEgressSource(req.Source),
		ClusterNodeName:         strings.TrimSpace(req.ClusterNodeName),
		ClusterRole:             strings.TrimSpace(req.ClusterRole),
		AllowedClusterNodeNames: model.NormalizeEgressNodeIDList(req.AllowedClusterNodeNames),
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
		if node.AllowedClusterNodeNames == "" {
			node.AllowedClusterNodeNames = existing.AllowedClusterNodeNames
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
		node.Source = model.EgressNodeSourceManual
	}
	if node.Weight <= 0 {
		node.Weight = 100
	}
	if node.FailureCooldownSeconds <= 0 {
		node.FailureCooldownSeconds = 30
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
		return nil, fmt.Errorf("出口节点限制不能为负数")
	}
	return node, nil
}

func normalizeEgressSource(source string) string {
	switch strings.TrimSpace(source) {
	case model.EgressNodeSourceAutoDiscovered:
		return model.EgressNodeSourceAutoDiscovered
	case model.EgressNodeSourceImported:
		return model.EgressNodeSourceImported
	case model.EgressNodeSourceManual:
		return model.EgressNodeSourceManual
	default:
		return ""
	}
}

func buildEgressNodeView(node *model.EgressNode) model.EgressNodeView {
	view := node.ToView(false)
	runtime := service.GetEgressRuntimeStatusForNode(node)
	if !node.Enabled {
		runtime.Status = "disabled"
	} else if model.IsEgressNodeHeartbeatStale(node) {
		runtime.Status = "offline"
	} else if strings.TrimSpace(node.ProxyUrl) == "" && node.Source == model.EgressNodeSourceAutoDiscovered {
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
	view.ProbeSupported, view.ProbeUnsupportedReason = service.CanProbeEgressNodeFromCurrentNode(node)
	return view
}

func normalizeUniqueEgressNodeCleanupTargets(ids []string) []egressNodeCleanupTarget {
	seen := make(map[string]struct{}, len(ids))
	targets := make([]egressNodeCleanupTarget, 0, len(ids))
	for _, raw := range ids {
		normalizedID := model.NormalizeEgressNodeID(raw)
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

func resolveEgressNodeCleanupTarget(target egressNodeCleanupTarget) (*model.EgressNode, error) {
	return resolveEgressNodeCleanupTargetWithDB(model.DB, target)
}

func resolveEgressNodeCleanupTargetWithDB(db *gorm.DB, target egressNodeCleanupTarget) (*model.EgressNode, error) {
	if db == nil {
		db = model.DB
	}
	var txNode model.EgressNode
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

func isHistoricalAutoDiscoveredEgressNode(node *model.EgressNode) bool {
	return node != nil &&
		node.Source == model.EgressNodeSourceAutoDiscovered &&
		model.IsEgressNodeHeartbeatStale(node) &&
		isLegacyAutoDiscoveredEgressNodeID(node.Id)
}

func isLegacyAutoDiscoveredEgressNodeID(id string) bool {
	id = model.NormalizeEgressNodeID(id)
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
