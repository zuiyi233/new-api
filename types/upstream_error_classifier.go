package types

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/types"
)

// LOCAL-ADAPT: 上游 rc41 将错误类型迁至 relaykit/types,本地分类器以别名保持旧引用。
type (
	OpenAIError = types.OpenAIError
	NewAPIError = types.NewAPIError
)

var retryAfterLimitPattern = regexp.MustCompile(`\bplease retry after\b.*\b(rate|limit|request|second|minute|ms|s)\b`)

// UpstreamErrorClass 上游错误的结构化分类，用于反馈到 sticky 调度、决定是否切 key 等。
// 注意：不要把分类器和 client 文案绑定，那是 SanitizeUpstreamErrorMessage 的职责。
type UpstreamErrorClass int

const (
	// UpstreamErrorClassNone 没有可识别为上游限流/不可用的错误。
	UpstreamErrorClassNone UpstreamErrorClass = iota
	// UpstreamErrorClassRateLimitCooldown 上游明确返回 rate_limit_cooldown 之类的限流冷却信号，
	// 通常意味着当前 key 触发了上游强制冷却（30 秒级）。
	UpstreamErrorClassRateLimitCooldown
	// UpstreamErrorClassRateLimited HTTP 429 / too many requests 限流。
	UpstreamErrorClassRateLimited
	// UpstreamErrorClassServiceUnavailable 502/503/504 等暂时不可用。
	UpstreamErrorClassServiceUnavailable
)

// String 用于日志展示与 admin_info。
func (c UpstreamErrorClass) String() string {
	switch c {
	case UpstreamErrorClassRateLimitCooldown:
		return "rate_limit_cooldown"
	case UpstreamErrorClassRateLimited:
		return "rate_limited"
	case UpstreamErrorClassServiceUnavailable:
		return "service_unavailable"
	default:
		return "none"
	}
}

// IsRateLimitCooldown sticky 调度只在 cooldown / rate_limited 时切 key。
func (c UpstreamErrorClass) IsRateLimitCooldown() bool {
	return c == UpstreamErrorClassRateLimitCooldown || c == UpstreamErrorClassRateLimited
}

// rateLimitCooldownCodes 上游用 code 字段明确表达冷却的常见取值。
// 以"包含"匹配，避免上游写成 rate-limit-cooldown / RateLimitCooldown 等大小写/连字符差异。
var rateLimitCooldownCodes = []string{
	"rate_limit_cooldown",
	"rate-limit-cooldown",
	"ratelimitcooldown",
	"key_rate_limited",
	"key_cooldown",
	"upstream_rate_limit_cooldown",
}

// rateLimitedCodes 上游用 code 字段表达"限流"但不一定是 cooldown。
var rateLimitedCodes = []string{
	"rate_limit",
	"rate_limited",
	"rate_limit_exceeded",
	"too_many_requests",
	"requests_rate_limit_exceeded",
	"tokens_rate_limit_exceeded",
}

// rateLimitMessageHints message 文本里出现这些短语，多数是限流类。
// 仅作为辅助，不要把"普通 invalid_request"误归类。
var rateLimitMessageHints = []string{
	"rate limit cooldown",
	"rate_limit_cooldown",
	"rate limit exceeded",
	"rate_limit_exceeded",
	"too many requests",
	"too_many_requests",
	"please retry after",
}

// ClassifyUpstreamError 将上游错误结构化为分类。
//
// 输入：
//   - statusCode：HTTP 状态码（200 也可能是错误，body 里有 error 时调用方负责传 200）
//   - openAIError：解析后的 OpenAI 风格错误对象（可能为 nil）
//
// 优先级：
//  1. code == rate_limit_cooldown / key_cooldown 等 → RateLimitCooldown
//  2. statusCode == 429 → RateLimited
//  3. message 包含 rate limit cooldown 短语 → RateLimitCooldown
//  4. message 包含 rate limit exceeded / too many requests → RateLimited
//  5. statusCode in {502, 503, 504} → ServiceUnavailable
//  6. 其它 → None
//
// 关键规则：普通 invalid_request（status 400 + code=invalid_request + 普通 message）
// 不应被误归类。但 type=invalid_request_error 同时 code=rate_limit_cooldown 时，
// code 优先 → RateLimitCooldown。
func ClassifyUpstreamError(statusCode int, openAIError *OpenAIError) UpstreamErrorClass {
	codeText := ""
	typeText := ""
	message := ""
	if openAIError != nil {
		codeText = strings.ToLower(strings.TrimSpace(stringifyUpstreamErrorCode(openAIError.Code)))
		typeText = strings.ToLower(strings.TrimSpace(openAIError.Type))
		message = strings.ToLower(strings.TrimSpace(openAIError.Message))
	}

	// channel:* 这种是本系统内部分类，不要再当成上游限流处理
	if strings.HasPrefix(codeText, "channel:") {
		return UpstreamErrorClassNone
	}

	if codeText != "" {
		for _, c := range rateLimitCooldownCodes {
			if upstreamCodeMatches(codeText, c) {
				return UpstreamErrorClassRateLimitCooldown
			}
		}
		for _, c := range rateLimitedCodes {
			if codeText == c || strings.Contains(codeText, c) {
				return UpstreamErrorClassRateLimited
			}
		}
	}

	if statusCode == http.StatusTooManyRequests {
		return UpstreamErrorClassRateLimited
	}

	if message != "" {
		for _, hint := range rateLimitMessageHints {
			if strings.Contains(message, hint) {
				if hint == "please retry after" && !retryAfterLimitPattern.MatchString(message) {
					continue
				}
				if strings.Contains(hint, "cooldown") {
					return UpstreamErrorClassRateLimitCooldown
				}
				return UpstreamErrorClassRateLimited
			}
		}
	}

	// 兼容上游把 cooldown 写在 type 里
	if strings.Contains(typeText, "rate_limit") || strings.Contains(typeText, "cooldown") {
		if strings.Contains(typeText, "cooldown") {
			return UpstreamErrorClassRateLimitCooldown
		}
		return UpstreamErrorClassRateLimited
	}

	switch statusCode {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return UpstreamErrorClassServiceUnavailable
	}
	return UpstreamErrorClassNone
}

func upstreamCodeMatches(codeText string, candidate string) bool {
	if codeText == candidate {
		return true
	}
	normalizedCode := strings.NewReplacer("-", "_", ".", "_", " ", "_").Replace(codeText)
	normalizedCandidate := strings.NewReplacer("-", "_", ".", "_", " ", "_").Replace(candidate)
	if normalizedCode == normalizedCandidate {
		return true
	}
	return strings.HasPrefix(normalizedCode, normalizedCandidate+"_")
}

// ClassifyNewAPIError 在已经构造完 NewAPIError 后再做一次分类。
// 多用于 controller.processChannelError 这种"已经有 *NewAPIError"的位置。
func ClassifyNewAPIError(err *NewAPIError) UpstreamErrorClass {
	if err == nil {
		return UpstreamErrorClassNone
	}
	if oe, ok := err.RelayError.(OpenAIError); ok {
		return ClassifyUpstreamError(err.StatusCode, &oe)
	}
	if oep, ok := err.RelayError.(*OpenAIError); ok {
		return ClassifyUpstreamError(err.StatusCode, oep)
	}
	// 没有 OpenAIError，也可以根据 status / 原始消息粗略判断
	fallback := &OpenAIError{
		Message: err.OriginalUpstreamMessage(),
	}
	if fallback.Message == "" && err.Err != nil {
		fallback.Message = err.Err.Error()
	}
	return ClassifyUpstreamError(err.StatusCode, fallback)
}
