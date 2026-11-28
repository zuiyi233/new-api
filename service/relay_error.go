package service

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
)

// DecideRelayRetry is the single retry decision for relay attempts. The reason
// is recorded in the request policy decision events of the log details.
func DecideRelayRetry(c *gin.Context, err *types.NewAPIError, retryTimes int) PolicyDecision {
	if err == nil {
		return PolicyDecision{Action: "stop", Reason: "request_completed", Source: "system"}
	}
	if ShouldSkipRetryAfterChannelAffinityFailure(c) {
		source := RequestPolicy(c).SessionModeSource
		if source == "" {
			source = "session_rule"
		}
		return PolicyDecision{Action: "stop", Reason: "strict_session", Source: source}
	}
	if GetChannelConstraints(c).SuppressesRetry() {
		return PolicyDecision{Action: "stop", Reason: "pinned_channel", Source: "channel_constraint"}
	}
	if types.IsChannelError(err) {
		return PolicyDecision{Action: "retry", Reason: "channel_error", Source: "system"}
	}
	if types.IsSkipRetryError(err) {
		return PolicyDecision{Action: "stop", Reason: "non_retryable_error", Source: "system"}
	}
	if retryTimes <= 0 {
		return PolicyDecision{Action: "stop", Reason: "attempt_budget_exhausted", Source: "global"}
	}
	code := err.StatusCode
	if code >= 200 && code < 300 {
		return PolicyDecision{Action: "stop", Reason: "system_retry_exclusion", Source: "system"}
	}
	if code < 100 || code > 599 {
		return PolicyDecision{Action: "retry", Reason: "unrecognized_status", Source: "system"}
	}
	if operation_setting.IsAlwaysSkipRetryCode(err.GetErrorCode()) || operation_setting.IsAlwaysSkipRetryStatusCode(code) {
		return PolicyDecision{Action: "stop", Reason: "system_retry_exclusion", Source: "system"}
	}
	if operation_setting.ShouldRetryByStatusCode(code) {
		return PolicyDecision{Action: "retry", Reason: "retry_status_matched", Source: "global"}
	}
	return PolicyDecision{Action: "stop", Reason: "status_not_retryable", Source: "global"}
}

func ShouldRetryRelayError(c *gin.Context, openaiErr *types.NewAPIError, retryTimes int) bool {
	return DecideRelayRetry(c, openaiErr, retryTimes).Action == "retry"
}

// channelCooldownTriggerStatuses lists upstream statuses that mean the upstream
// is momentarily saturated rather than the request being wrong. A cooldown is
// only armed for these, so client-side rejections never sideline a channel.
var channelCooldownTriggerStatuses = map[int]struct{}{
	http.StatusTooManyRequests:     {},
	http.StatusInternalServerError: {},
	http.StatusBadGateway:          {},
	http.StatusServiceUnavailable:  {},
	http.StatusGatewayTimeout:      {},
}

// quotaExhaustionErrorTypes are upstream error types that describe a real
// account-level quota or billing failure. They are not transient, so a short
// cooldown would only delay the inevitable while hiding the problem from the
// auto-ban path.
var quotaExhaustionErrorTypes = map[string]struct{}{
	"insufficient_quota":         {},
	"quota_exceeded":             {},
	"billing_error":              {},
	"billing_hard_limit_reached": {},
}

// applyChannelCooldown arms the short cooldown after a transient upstream
// failure. For a multi-key channel the failing key is cooled alone, so the
// other keys of the same channel keep serving.
// LOCAL-ONLY: 渠道短冷却本地增量.
func applyChannelCooldown(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError, reason string) {
	if !shouldCooldownChannel(c, err) {
		return
	}
	seconds := common.ChannelCooldownSeconds
	// The selected channel's settings are already on the context; reading them
	// here avoids a cache lookup or database round trip on the error path.
	if channelSetting, ok := common.GetContextKeyType[kitdto.ChannelSettings](c, constant.ContextKeyChannelSetting); ok {
		seconds = channelSetting.EffectiveCooldownSeconds(seconds)
	}
	if seconds <= 0 {
		return
	}

	keyIndex := model.ChannelCooldownWholeChannel
	if channelError.IsMultiKey && common.GetContextKeyBool(c, constant.ContextKeyChannelIsMultiKey) {
		keyIndex = common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex)
	}
	model.MarkChannelCooldown(channelError.ChannelId, keyIndex, seconds, reason)
}

// ShouldSkipAutoBanForRateLimit honors the per-channel exemption that keeps a
// rate-limited channel in rotation. A 429 is a temporary capacity signal: the
// short cooldown already removes the channel from routing for the configured
// window, while a permanent automatic disable would need manual recovery.
// LOCAL-ONLY: 429 自动禁用豁免本地增量.
func ShouldSkipAutoBanForRateLimit(c *gin.Context, err *types.NewAPIError) bool {
	if err == nil || err.StatusCode != http.StatusTooManyRequests {
		return false
	}
	channelSetting, ok := common.GetContextKeyType[kitdto.ChannelSettings](c, constant.ContextKeyChannelSetting)
	return ok && channelSetting.DisableAutoBanOn429
}

func shouldCooldownChannel(c *gin.Context, err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	// A client disconnect is not an upstream failure.
	if c != nil && c.Request != nil && c.Request.Context().Err() != nil {
		return false
	}
	// Local channel-state errors (no usable key, channel disabled, ...) are a
	// consequence of the cooldown or of an already-disabled channel.
	if types.IsChannelError(err) {
		return false
	}
	if isQuotaExhaustionError(err) {
		return false
	}
	if _, triggers := channelCooldownTriggerStatuses[err.StatusCode]; triggers {
		return true
	}
	if err.GetErrorCode() == types.ErrorCodeDoRequestFailed {
		return true
	}
	return hosttypes.ClassifyNewAPIError(err).IsRateLimitCooldown()
}

func isQuotaExhaustionError(err *types.NewAPIError) bool {
	if err == nil {
		return false
	}
	openAIError := err.ToOpenAIError()
	_, exhausted := quotaExhaustionErrorTypes[strings.ToLower(strings.TrimSpace(openAIError.Type))]
	return exhausted
}

// ProcessChannelError records channel failures and, when the channel is
// configured to auto-ban, disables it. Upstream addresses set on the context
// are masked out of every reported reason.
// LOCAL-ADAPT: upstream 19d435e7f (variadic upstream addresses; local keeps
// fmt.Sprintf in place of common.LogText).
func ProcessChannelError(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError, relayInfo *relaycommon.RelayInfo) {
	if err == nil {
		return
	}
	upstreamURLs := common.UpstreamAddresses(c)
	logger.LogError(c, fmt.Sprintf("channel error (channel #%d, status code: %d): %s", channelError.ChannelId, err.StatusCode, common.LocalLogPreview(err.MaskSensitiveErrorWithStatusCode(upstreamURLs...))))
	if ShouldDisableChannel(err) && channelError.AutoBan && !ShouldSkipAutoBanForRateLimit(c, err) {
		reason := err.MaskSensitiveErrorWithStatusCode(upstreamURLs...)
		gopool.Go(func() {
			DisableChannel(channelError, reason)
		})
	}
	applyChannelCooldown(c, channelError, err, err.MaskSensitiveErrorWithStatusCode(upstreamURLs...))

	RecordRelayErrorLog(c, channelError.ChannelId, err, relayInfo)
}

// RecordRelayErrorLog writes the error log of a failed relay request when
// error logs are on. channelId is 0 for a request that reached no channel.
func RecordRelayErrorLog(c *gin.Context, channelId int, err *types.NewAPIError, relayInfo *relaycommon.RelayInfo) {
	if !constant.ErrorLogEnabled || !types.IsRecordErrorLog(err) {
		return
	}
	userId := c.GetInt("id")
	tokenName := c.GetString("token_name")
	modelName := c.GetString("original_model")
	tokenId := c.GetInt("token_id")
	userGroup := c.GetString("group")
	other := model.NewLogOther()
	if c.Request != nil && c.Request.URL != nil {
		other.SetPublic("request_path", c.Request.URL.Path)
	}
	other.SetPublic("error_type", err.GetErrorType())
	other.SetPublic("error_code", err.GetErrorCode())
	other.SetPublic("status_code", err.StatusCode)
	AppendRelayLogAdminInfo(c, relayInfo, other)
	appendRequestPluginRecord(relayInfo, other)
	AppendResponseModelLogInfo(relayInfo, other)
	AppendTaskPluginContextAuditInfo(c, other)
	startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
	if startTime.IsZero() {
		startTime = time.Now()
	}
	useTimeSeconds := int(time.Since(startTime).Seconds())
	model.RecordErrorLog(c, userId, channelId, modelName, tokenName, err.MaskSensitiveErrorWithStatusCode(common.UpstreamAddresses(c)...), tokenId, useTimeSeconds, common.GetContextKeyBool(c, constant.ContextKeyIsStream), userGroup, other)
}
