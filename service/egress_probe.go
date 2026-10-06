// LOCAL-ONLY: egress 本地出口节点探测 (2026-09-10)
package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const (
	defaultEgressProbeTimeout = 10 * time.Second
	defaultPublicIPCheckURL   = "https://api.ipify.org?format=json"
)

var publicIPCheckURLs = []string{
	defaultPublicIPCheckURL,
	"https://ifconfig.me/ip",
	"https://icanhazip.com",
}

type EgressProbeResult struct {
	EgressID         string `json:"egress_id"`
	Success          bool   `json:"success"`
	StatusCode       int    `json:"status_code"`
	DetectedPublicIP string `json:"detected_public_ip,omitempty"`
	Error            string `json:"error,omitempty"`
	CheckedAt        int64  `json:"checked_at"`
}

func ProbeEgressNode(ctx context.Context, node *model.EgressNode) EgressProbeResult {
	result := EgressProbeResult{CheckedAt: common.GetTimestamp()}
	if node == nil {
		result.Error = "egress node is required"
		return result
	}
	result.EgressID = node.Id
	client, err := NewProxyHttpClient(strings.TrimSpace(node.ProxyUrl))
	if err != nil {
		result.Error = err.Error()
		RecordEgressProbeResult(node.Id, 0, err)
		RecordEgressFailure(&EgressResolution{EgressID: node.Id, Node: node})
		return result
	}
	probeCtx, cancel := context.WithTimeout(ctx, defaultEgressProbeTimeout)
	defer cancel()

	targetURL := strings.TrimSpace(node.HealthCheckUrl)
	if targetURL == "" {
		publicIP, statusCode, err := detectPublicIPFromFallbackURLs(probeCtx, client)
		result.StatusCode = statusCode
		if err != nil {
			result.Error = err.Error()
			RecordEgressProbeResult(node.Id, statusCode, err)
			RecordEgressFailure(&EgressResolution{EgressID: node.Id, Node: node})
			return result
		}
		if publicIP != "" {
			result.DetectedPublicIP = publicIP
			_ = model.UpdateEgressNodeDetectedPublicIP(node.Id, publicIP)
		}
		result.Success = true
		RecordEgressProbeResult(node.Id, statusCode, nil)
		return result
	}
	statusCode, body, err := egressProbeRequest(probeCtx, client, targetURL)
	result.StatusCode = statusCode
	if err != nil {
		result.Error = err.Error()
		RecordEgressProbeResult(node.Id, statusCode, err)
		RecordEgressFailure(&EgressResolution{EgressID: node.Id, Node: node})
		return result
	}

	publicIP, ipErr := detectEgressPublicIP(probeCtx, client, body, targetURL)
	if ipErr != nil {
		result.Error = ipErr.Error()
		RecordEgressProbeResult(node.Id, statusCode, ipErr)
		return result
	}
	if publicIP != "" {
		result.DetectedPublicIP = publicIP
		_ = model.UpdateEgressNodeDetectedPublicIP(node.Id, publicIP)
	}
	result.Success = true
	RecordEgressProbeResult(node.Id, statusCode, nil)
	return result
}

func ProbeEgressNodeByID(ctx context.Context, id string) (EgressProbeResult, error) {
	node, err := model.GetEgressNodeByID(id)
	if err != nil {
		return EgressProbeResult{}, err
	}
	if ok, reason := CanProbeEgressNodeFromCurrentNode(node); !ok {
		return EgressProbeResult{}, errors.New(reason)
	}
	return ProbeEgressNode(ctx, node), nil
}

func CanProbeEgressNodeFromCurrentNode(node *model.EgressNode) (bool, string) {
	if node == nil {
		return false, "egress node is required"
	}
	if strings.TrimSpace(node.ProxyUrl) != "" {
		if !model.IsEgressNodeAllowedOnCurrentClusterNode(node) {
			return false, fmt.Sprintf("egress %s is not allowed on cluster node %s", node.Id, model.CurrentEgressNodeID())
		}
		return true, ""
	}
	if node.Source == model.EgressNodeSourceAutoDiscovered {
		if model.IsEgressNodeHeartbeatStale(node) {
			return false, fmt.Sprintf("cluster-direct egress %s heartbeat is stale", node.Id)
		}
		if model.NormalizeEgressNodeID(node.Id) == model.CurrentEgressNodeID() {
			return true, ""
		}
		return false, fmt.Sprintf("cluster-direct egress %s can only be probed by its own node", node.Id)
	}
	if strings.TrimSpace(node.HealthCheckUrl) != "" {
		return true, ""
	}
	return false, "direct manual egress requires a proxy or health check URL before probing"
}

func StartEgressNodeProbeTask() {
	StartEgressNodeProbeTaskWithContext(context.Background())
}

func StartEgressNodeProbeTaskWithContext(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			nodes, err := model.ListEgressNodes()
			if err != nil {
				common.SysLog("failed to list egress nodes for probe: " + err.Error())
				continue
			}
			for i := range nodes {
				if !nodes[i].Enabled {
					continue
				}
				if strings.TrimSpace(nodes[i].ProxyUrl) == "" &&
					strings.TrimSpace(nodes[i].HealthCheckUrl) == "" &&
					!isCurrentAutoDiscoveredDirectNode(&nodes[i]) {
					continue
				}
				if !model.IsEgressNodeAllowedOnCurrentClusterNode(&nodes[i]) {
					continue
				}
				result := ProbeEgressNode(ctx, &nodes[i])
				if !result.Success {
					common.SysLog(fmt.Sprintf("egress probe failed: id=%s status=%d error=%s", result.EgressID, result.StatusCode, result.Error))
				}
			}
		}
	}()
}

func egressProbeRequest(ctx context.Context, client *http.Client, targetURL string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return 0, nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return resp.StatusCode, body, fmt.Errorf("health check returned HTTP %d", resp.StatusCode)
	}
	return resp.StatusCode, body, nil
}

func detectEgressPublicIP(ctx context.Context, client *http.Client, firstBody []byte, firstURL string) (string, error) {
	if firstURL == defaultPublicIPCheckURL {
		return parsePublicIPBody(firstBody)
	}
	if publicIP, err := parsePublicIPBody(firstBody); err == nil && publicIP != "" {
		return publicIP, nil
	}
	publicIP, _, err := detectPublicIPFromFallbackURLs(ctx, client)
	return publicIP, err
}

func detectPublicIPFromFallbackURLs(ctx context.Context, client *http.Client) (string, int, error) {
	var lastStatusCode int
	var lastErr error
	for _, targetURL := range publicIPCheckURLs {
		targetURL = strings.TrimSpace(targetURL)
		if targetURL == "" {
			continue
		}
		statusCode, body, err := egressProbeRequest(ctx, client, targetURL)
		lastStatusCode = statusCode
		if err != nil {
			lastErr = err
			continue
		}
		publicIP, parseErr := parsePublicIPBody(body)
		if parseErr != nil {
			lastErr = parseErr
			continue
		}
		return publicIP, statusCode, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no public ip check url configured")
	}
	return "", lastStatusCode, lastErr
}

func parsePublicIPBody(body []byte) (string, error) {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return "", nil
	}
	var payload struct {
		IP string `json:"ip"`
	}
	if err := common.DecodeJson(bytes.NewReader(body), &payload); err == nil && strings.TrimSpace(payload.IP) != "" {
		return strings.TrimSpace(payload.IP), nil
	}
	text := strings.TrimSpace(string(body))
	if len(text) > 64 || strings.ContainsAny(text, " \n\r\t{}[]\"") {
		return "", fmt.Errorf("public ip response is not recognized")
	}
	return text, nil
}
