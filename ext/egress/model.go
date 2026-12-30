package egress

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	EgressNodeSourceAutoDiscovered = "auto_discovered"
	EgressNodeSourceManual         = "manual"
	EgressNodeSourceImported       = "imported"

	EgressNodeRoleMaster = "master"
	EgressNodeRoleSlave  = "slave"

	defaultEgressNodeID             = "default-node"
	EgressNodeHeartbeatStaleSeconds = 120

	egressExtraNodesEnv = "EGRESS_EXTRA_NODES_JSON"
)

var egressHostname = os.Hostname

type extraEgressNodeConfig struct {
	Id                      string   `json:"id"`
	Name                    string   `json:"name"`
	Region                  string   `json:"region"`
	ClusterNodeName         string   `json:"cluster_node_name"`
	ClusterRole             string   `json:"cluster_role"`
	AllowedClusterNodeNames []string `json:"allowed_cluster_node_names"`
	ProxyUrl                string   `json:"proxy_url"`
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

// EgressNode matches the production egress_nodes schema. Defaults are assigned
// explicitly by the node constructors and handlers rather than relying on the
// database defaults.
type EgressNode struct {
	Id                      string `json:"id" gorm:"primaryKey;type:varchar(64)"`
	Name                    string `json:"name" gorm:"type:varchar(128);not null;default:''"`
	Region                  string `json:"region" gorm:"type:varchar(64);not null;default:''"`
	Source                  string `json:"source" gorm:"type:varchar(32);not null;default:'manual';index"`
	ClusterNodeName         string `json:"cluster_node_name" gorm:"type:varchar(128);not null;default:'';index"`
	ClusterRole             string `json:"cluster_role" gorm:"type:varchar(32);not null;default:''"`
	AllowedClusterNodeNames string `json:"allowed_cluster_node_names" gorm:"type:text"`
	LastSeenAt              int64  `json:"last_seen_at" gorm:"bigint;default:0;index"`
	DetectedPublicIp        string `json:"detected_public_ip" gorm:"type:varchar(64);not null;default:''"`
	LastProbeAt             int64  `json:"last_probe_at" gorm:"bigint;default:0;index"`
	LastProbeSuccess        bool   `json:"last_probe_success" gorm:"default:false"`
	LastProbeStatusCode     int    `json:"last_probe_status_code" gorm:"default:0"`
	LastProbeError          string `json:"last_probe_error" gorm:"type:text"`
	ProxyUrl                string `json:"proxy_url,omitempty" gorm:"type:text"`
	Enabled                 bool   `json:"enabled" gorm:"default:true;index"`
	Weight                  int    `json:"weight" gorm:"default:100"`
	MaxConcurrency          int    `json:"max_concurrency" gorm:"default:0"`
	MaxRps                  int    `json:"max_rps" gorm:"default:0"`
	MaxRpm                  int    `json:"max_rpm" gorm:"default:0"`
	QueueWaitMs             int    `json:"queue_wait_ms" gorm:"default:0"`
	FailureCooldownSeconds  int    `json:"failure_cooldown_seconds" gorm:"default:30"`
	HealthCheckUrl          string `json:"health_check_url" gorm:"type:text"`
	StickyAllowed           bool   `json:"sticky_allowed" gorm:"default:true"`
	Notes                   string `json:"notes" gorm:"type:text"`
	CreatedAt               int64  `json:"created_at" gorm:"bigint;default:0"`
	UpdatedAt               int64  `json:"updated_at" gorm:"bigint;default:0"`
}

func (EgressNode) TableName() string {
	return "egress_nodes"
}

type EgressNodeView struct {
	Id                       string `json:"id"`
	Name                     string `json:"name"`
	Region                   string `json:"region"`
	Source                   string `json:"source"`
	ClusterNodeName          string `json:"cluster_node_name"`
	ClusterRole              string `json:"cluster_role"`
	AllowedClusterNodeNames  string `json:"allowed_cluster_node_names"`
	LastSeenAt               int64  `json:"last_seen_at"`
	DetectedPublicIp         string `json:"detected_public_ip"`
	ProxyConfigured          bool   `json:"proxy_configured"`
	ProxyUrl                 string `json:"proxy_url,omitempty"`
	Enabled                  bool   `json:"enabled"`
	Weight                   int    `json:"weight"`
	MaxConcurrency           int    `json:"max_concurrency"`
	MaxRps                   int    `json:"max_rps"`
	MaxRpm                   int    `json:"max_rpm"`
	QueueWaitMs              int    `json:"queue_wait_ms"`
	FailureCooldownSeconds   int    `json:"failure_cooldown_seconds"`
	HealthCheckUrl           string `json:"health_check_url"`
	StickyAllowed            bool   `json:"sticky_allowed"`
	Notes                    string `json:"notes"`
	CreatedAt                int64  `json:"created_at"`
	UpdatedAt                int64  `json:"updated_at"`
	RuntimeStatus            string `json:"runtime_status"`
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
	ProbeSupported           bool   `json:"probe_supported"`
	ProbeUnsupportedReason   string `json:"probe_unsupported_reason"`
}

func egressDB() (*gorm.DB, error) {
	if model.DB == nil {
		return nil, errors.New("database is not initialized")
	}
	return model.DB, nil
}

func NormalizeEgressNodeID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range strings.ToLower(id) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' || r == ':' || r == '.' || r == '/' || r == '\\' {
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-_")
}

func NormalizeEgressNodeIDList(ids []string) string {
	seen := make(map[string]struct{}, len(ids))
	normalized := make([]string, 0, len(ids))
	for _, rawID := range ids {
		id := NormalizeEgressNodeID(rawID)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		normalized = append(normalized, id)
	}
	return strings.Join(normalized, ",")
}

func IsEgressNodeAllowedOnCurrentClusterNode(node *EgressNode) bool {
	if node == nil {
		return false
	}
	allowed := strings.TrimSpace(node.AllowedClusterNodeNames)
	if allowed == "" {
		return true
	}
	currentID := CurrentEgressNodeID()
	for rawID := range strings.SplitSeq(allowed, ",") {
		if NormalizeEgressNodeID(rawID) == currentID {
			return true
		}
	}
	return false
}

func CurrentEgressNodeID() string {
	id := NormalizeEgressNodeID(common.NodeName)
	if id != "" {
		return id
	}
	if hostname, err := egressHostname(); err == nil {
		id = NormalizeEgressNodeID(hostname)
		if id != "" {
			return id
		}
	}
	return defaultEgressNodeID
}

func MaskProxyURL(proxyURL string) string {
	proxyURL = strings.TrimSpace(proxyURL)
	if proxyURL == "" {
		return ""
	}
	if at := strings.LastIndex(proxyURL, "@"); at >= 0 {
		schemeEnd := strings.Index(proxyURL, "://")
		if schemeEnd >= 0 && schemeEnd+3 < at {
			return proxyURL[:schemeEnd+3] + "***@" + proxyURL[at+1:]
		}
	}
	return proxyURL
}

func IsEgressNodeHeartbeatStale(node *EgressNode) bool {
	if node == nil || node.Source != EgressNodeSourceAutoDiscovered {
		return false
	}
	if node.LastSeenAt <= 0 {
		return true
	}
	return common.GetTimestamp()-node.LastSeenAt > EgressNodeHeartbeatStaleSeconds
}

func (node *EgressNode) ToView(includeSecret bool) EgressNodeView {
	view := EgressNodeView{
		Id:                      node.Id,
		Name:                    node.Name,
		Region:                  node.Region,
		Source:                  node.Source,
		ClusterNodeName:         node.ClusterNodeName,
		ClusterRole:             node.ClusterRole,
		AllowedClusterNodeNames: node.AllowedClusterNodeNames,
		LastSeenAt:              node.LastSeenAt,
		DetectedPublicIp:        node.DetectedPublicIp,
		LastProbeAt:             node.LastProbeAt,
		LastProbeSuccess:        node.LastProbeSuccess,
		LastProbeStatusCode:     node.LastProbeStatusCode,
		LastProbeError:          node.LastProbeError,
		ProxyConfigured:         strings.TrimSpace(node.ProxyUrl) != "",
		Enabled:                 node.Enabled,
		Weight:                  node.Weight,
		MaxConcurrency:          node.MaxConcurrency,
		MaxRps:                  node.MaxRps,
		MaxRpm:                  node.MaxRpm,
		QueueWaitMs:             node.QueueWaitMs,
		FailureCooldownSeconds:  node.FailureCooldownSeconds,
		HealthCheckUrl:          node.HealthCheckUrl,
		StickyAllowed:           node.StickyAllowed,
		Notes:                   node.Notes,
		CreatedAt:               node.CreatedAt,
		UpdatedAt:               node.UpdatedAt,
	}
	if includeSecret {
		view.ProxyUrl = node.ProxyUrl
	} else {
		view.ProxyUrl = MaskProxyURL(node.ProxyUrl)
	}
	return view
}

func ListEgressNodes() ([]EgressNode, error) {
	db, err := egressDB()
	if err != nil {
		return []EgressNode{}, err
	}
	nodes := make([]EgressNode, 0)
	err = db.Order("source asc, id asc").Find(&nodes).Error
	return nodes, err
}

func GetEgressNodeByID(id string) (*EgressNode, error) {
	id = NormalizeEgressNodeID(id)
	if id == "" {
		return nil, errors.New("egress id is required")
	}
	db, err := egressDB()
	if err != nil {
		return nil, err
	}
	var node EgressNode
	if err := db.Where("id = ?", id).First(&node).Error; err != nil {
		return nil, err
	}
	return &node, nil
}

func GetEgressNodeByRawID(id string) (*EgressNode, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("egress id is required")
	}
	db, err := egressDB()
	if err != nil {
		return nil, err
	}
	var node EgressNode
	if err := db.Where("id = ?", id).First(&node).Error; err != nil {
		return nil, err
	}
	return &node, nil
}

func SaveEgressNode(node *EgressNode) error {
	if node == nil {
		return errors.New("egress node is required")
	}
	node.Id = NormalizeEgressNodeID(node.Id)
	if node.Id == "" {
		return errors.New("egress id is required")
	}
	if strings.TrimSpace(node.Source) == "" {
		node.Source = EgressNodeSourceManual
	}
	db, err := egressDB()
	if err != nil {
		return err
	}
	now := common.GetTimestamp()
	if node.CreatedAt == 0 {
		node.CreatedAt = now
	}
	node.UpdatedAt = now
	values := egressNodeSaveValues(node)
	updates := maps.Clone(values)
	delete(updates, "id")
	return db.Model(&EgressNode{}).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "id"}},
			DoUpdates: clause.Assignments(updates),
		}).
		Create(values).Error
}

func egressNodeSaveValues(node *EgressNode) map[string]any {
	return map[string]any{
		"id":                         node.Id,
		"name":                       node.Name,
		"region":                     node.Region,
		"source":                     node.Source,
		"cluster_node_name":          node.ClusterNodeName,
		"cluster_role":               node.ClusterRole,
		"allowed_cluster_node_names": node.AllowedClusterNodeNames,
		"last_seen_at":               node.LastSeenAt,
		"detected_public_ip":         node.DetectedPublicIp,
		"last_probe_at":              node.LastProbeAt,
		"last_probe_success":         node.LastProbeSuccess,
		"last_probe_status_code":     node.LastProbeStatusCode,
		"last_probe_error":           node.LastProbeError,
		"proxy_url":                  node.ProxyUrl,
		"enabled":                    node.Enabled,
		"weight":                     node.Weight,
		"max_concurrency":            node.MaxConcurrency,
		"max_rps":                    node.MaxRps,
		"max_rpm":                    node.MaxRpm,
		"queue_wait_ms":              node.QueueWaitMs,
		"failure_cooldown_seconds":   node.FailureCooldownSeconds,
		"health_check_url":           node.HealthCheckUrl,
		"sticky_allowed":             node.StickyAllowed,
		"notes":                      node.Notes,
		"created_at":                 node.CreatedAt,
		"updated_at":                 node.UpdatedAt,
	}
}

func DeleteEgressNode(id string) error {
	id = NormalizeEgressNodeID(id)
	if id == "" {
		return errors.New("egress id is required")
	}
	db, err := egressDB()
	if err != nil {
		return err
	}
	return db.Delete(&EgressNode{}, "id = ?", id).Error
}

func UpdateEgressNodeDetectedPublicIP(id string, detectedPublicIP string) error {
	id = NormalizeEgressNodeID(id)
	if id == "" {
		return errors.New("egress id is required")
	}
	db, err := egressDB()
	if err != nil {
		return err
	}
	now := common.GetTimestamp()
	return db.Model(&EgressNode{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"detected_public_ip": strings.TrimSpace(detectedPublicIP),
			"updated_at":         now,
		}).Error
}

func UpdateEgressNodeProbeResult(id string, statusCode int, success bool, probeError string, checkedAt int64) error {
	id = NormalizeEgressNodeID(id)
	if id == "" {
		return errors.New("egress id is required")
	}
	db, err := egressDB()
	if err != nil {
		return err
	}
	now := common.GetTimestamp()
	if checkedAt <= 0 {
		checkedAt = now
	}
	return db.Model(&EgressNode{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"last_probe_at":          checkedAt,
			"last_probe_success":     success,
			"last_probe_status_code": statusCode,
			"last_probe_error":       strings.TrimSpace(probeError),
			"updated_at":             now,
		}).Error
}

func RegisterCurrentEgressNodeHeartbeat() error {
	if model.DB == nil {
		return nil
	}
	if err := registerCurrentDirectEgressNode(); err != nil {
		return err
	}
	return RegisterExtraEgressNodesFromEnv()
}

func registerCurrentDirectEgressNode() error {
	id := CurrentEgressNodeID()
	role := EgressNodeRoleSlave
	if common.IsMasterNode {
		role = EgressNodeRoleMaster
	}
	now := common.GetTimestamp()
	nodeName := friendlyCurrentNodeName(id)
	node := EgressNode{
		Id:                     id,
		Name:                   nodeName,
		Region:                 "",
		Source:                 EgressNodeSourceAutoDiscovered,
		ClusterNodeName:        nodeName,
		ClusterRole:            role,
		LastSeenAt:             now,
		Enabled:                true,
		Weight:                 100,
		FailureCooldownSeconds: defaultEgressFailureCooldownSeconds(),
		StickyAllowed:          true,
		CreatedAt:              now,
		UpdatedAt:              now,
	}
	existing, err := GetEgressNodeByID(id)
	if err == nil && existing != nil {
		updates := map[string]any{
			"source":            EgressNodeSourceAutoDiscovered,
			"cluster_node_name": nodeName,
			"cluster_role":      role,
			"last_seen_at":      now,
			"updated_at":        now,
		}
		if strings.TrimSpace(existing.Name) == "" {
			updates["name"] = nodeName
		}
		return model.DB.Model(&EgressNode{}).Where("id = ?", id).Updates(updates).Error
	}
	return SaveEgressNode(&node)
}

func RegisterExtraEgressNodesFromEnv() error {
	raw := strings.TrimSpace(os.Getenv(egressExtraNodesEnv))
	if raw == "" {
		return nil
	}
	configs := make([]extraEgressNodeConfig, 0)
	if err := common.UnmarshalJsonStr(raw, &configs); err != nil {
		return fmt.Errorf("%s is invalid: %w", egressExtraNodesEnv, err)
	}
	for _, config := range configs {
		if err := upsertExtraEgressNode(config); err != nil {
			return err
		}
	}
	return nil
}

func upsertExtraEgressNode(config extraEgressNodeConfig) error {
	id := NormalizeEgressNodeID(config.Id)
	if id == "" {
		return fmt.Errorf("%s contains an egress node without id", egressExtraNodesEnv)
	}
	proxyURL := strings.TrimSpace(config.ProxyUrl)
	if proxyURL == "" {
		return fmt.Errorf("%s node %s requires proxy_url", egressExtraNodesEnv, id)
	}
	now := common.GetTimestamp()
	nodeName := strings.TrimSpace(config.Name)
	if nodeName == "" {
		nodeName = id
	}
	clusterNodeName := strings.TrimSpace(config.ClusterNodeName)
	if clusterNodeName == "" {
		clusterNodeName = friendlyCurrentNodeName(CurrentEgressNodeID())
	}
	clusterRole := strings.TrimSpace(config.ClusterRole)
	if clusterRole == "" {
		clusterRole = EgressNodeRoleSlave
		if common.IsMasterNode {
			clusterRole = EgressNodeRoleMaster
		}
	}
	enabled := true
	if config.Enabled != nil {
		enabled = *config.Enabled
	}
	weight := config.Weight
	if weight <= 0 {
		weight = 100
	}
	failureCooldownSeconds := config.FailureCooldownSeconds
	if failureCooldownSeconds <= 0 {
		failureCooldownSeconds = defaultEgressFailureCooldownSeconds()
	}
	stickyAllowed := true
	if config.StickyAllowed != nil {
		stickyAllowed = *config.StickyAllowed
	}
	updates := map[string]any{
		"name":                       nodeName,
		"region":                     strings.TrimSpace(config.Region),
		"source":                     EgressNodeSourceImported,
		"cluster_node_name":          clusterNodeName,
		"cluster_role":               clusterRole,
		"allowed_cluster_node_names": NormalizeEgressNodeIDList(config.AllowedClusterNodeNames),
		"last_seen_at":               now,
		"proxy_url":                  proxyURL,
		"enabled":                    enabled,
		"weight":                     weight,
		"max_concurrency":            max(config.MaxConcurrency, 0),
		"max_rps":                    max(config.MaxRps, 0),
		"max_rpm":                    max(config.MaxRpm, 0),
		"queue_wait_ms":              max(config.QueueWaitMs, 0),
		"failure_cooldown_seconds":   failureCooldownSeconds,
		"health_check_url":           strings.TrimSpace(config.HealthCheckUrl),
		"sticky_allowed":             stickyAllowed,
		"notes":                      strings.TrimSpace(config.Notes),
		"updated_at":                 now,
	}
	insertValues := map[string]any{
		"id":         id,
		"created_at": now,
	}
	for key, value := range updates {
		insertValues[key] = value
	}
	return model.DB.Model(&EgressNode{}).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "id"}},
			DoUpdates: clause.Assignments(updates),
		}).
		Create(insertValues).Error
}

func friendlyCurrentNodeName(id string) string {
	if strings.TrimSpace(common.NodeName) != "" {
		return common.NodeName
	}
	if hostname, err := egressHostname(); err == nil && strings.TrimSpace(hostname) != "" {
		return hostname
	}
	return id
}
