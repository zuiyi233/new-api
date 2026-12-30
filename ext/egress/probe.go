package egress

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
	"github.com/QuantumNous/new-api/service"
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

func ProbeEgressNode(ctx context.Context, node *EgressNode) EgressProbeResult {
	result := EgressProbeResult{CheckedAt: common.GetTimestamp()}
	if node == nil {
		result.Error = "egress node is required"
		return result
	}
	result.EgressID = node.Id
	client, err := service.NewProxyHttpClient(strings.TrimSpace(node.ProxyUrl))
	if err != nil {
		result.Error = err.Error()
		RecordEgressProbeResult(node.Id, 0, err)
		RecordEgressFailure(&EgressResolution{EgressID: node.Id, Node: node})
		return result
	}
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, egressProbeTimeout())
	defer cancel()

	targetURL := strings.TrimSpace(node.HealthCheckUrl)
	if targetURL == "" {
		publicIP, statusCode, probeErr := detectPublicIPFromFallbackURLs(probeCtx, client)
		result.StatusCode = statusCode
		if probeErr != nil {
			result.Error = probeErr.Error()
			RecordEgressProbeResult(node.Id, statusCode, probeErr)
			RecordEgressFailure(&EgressResolution{EgressID: node.Id, Node: node})
			return result
		}
		finishEgressProbeSuccess(node, &result, publicIP)
		return result
	}

	statusCode, body, probeErr := egressProbeRequest(probeCtx, client, targetURL)
	result.StatusCode = statusCode
	if probeErr != nil {
		result.Error = probeErr.Error()
		RecordEgressProbeResult(node.Id, statusCode, probeErr)
		RecordEgressFailure(&EgressResolution{EgressID: node.Id, Node: node})
		return result
	}

	publicIP, ipErr := detectEgressPublicIP(probeCtx, client, body, targetURL)
	if ipErr != nil {
		result.Error = ipErr.Error()
		RecordEgressProbeResult(node.Id, statusCode, ipErr)
		RecordEgressFailure(&EgressResolution{EgressID: node.Id, Node: node})
		return result
	}
	finishEgressProbeSuccess(node, &result, publicIP)
	return result
}

func finishEgressProbeSuccess(node *EgressNode, result *EgressProbeResult, publicIP string) {
	if publicIP != "" {
		result.DetectedPublicIP = publicIP
		_ = UpdateEgressNodeDetectedPublicIP(node.Id, publicIP)
	}
	result.Success = true
	RecordEgressProbeResult(node.Id, result.StatusCode, nil)
	RecordEgressSuccess(&EgressResolution{EgressID: node.Id, Node: node})
}

func ProbeEgressNodeByID(ctx context.Context, id string) (EgressProbeResult, error) {
	node, err := GetEgressNodeByID(id)
	if err != nil {
		return EgressProbeResult{}, err
	}
	if ok, reason := CanProbeEgressNodeFromCurrentNode(node); !ok {
		return EgressProbeResult{}, errors.New(reason)
	}
	return ProbeEgressNode(ctx, node), nil
}

func CanProbeEgressNodeFromCurrentNode(node *EgressNode) (bool, string) {
	if node == nil {
		return false, "egress node is required"
	}
	if strings.TrimSpace(node.ProxyUrl) != "" {
		if !IsEgressNodeAllowedOnCurrentClusterNode(node) {
			return false, fmt.Sprintf("egress %s is not allowed on cluster node %s", node.Id, CurrentEgressNodeID())
		}
		return true, ""
	}
	if node.Source == EgressNodeSourceAutoDiscovered {
		if IsEgressNodeHeartbeatStale(node) {
			return false, fmt.Sprintf("cluster-direct egress %s heartbeat is stale", node.Id)
		}
		if NormalizeEgressNodeID(node.Id) == CurrentEgressNodeID() {
			return true, ""
		}
		return false, fmt.Sprintf("cluster-direct egress %s can only be probed by its own node", node.Id)
	}
	if strings.TrimSpace(node.HealthCheckUrl) != "" {
		return true, ""
	}
	return false, "direct manual egress requires a proxy or health check URL before probing"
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

func egressProbeTimeout() time.Duration {
	seconds := GetSetting().ProbeTimeoutSeconds
	if seconds <= 0 {
		return defaultEgressProbeTimeout
	}
	return time.Duration(seconds) * time.Second
}
