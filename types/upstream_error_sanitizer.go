package types

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"unicode"

	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting"
)

const (
	upstreamRateLimitedMessage        = "喵呜AI 当前请求量较高，请稍后再试。更多服务状态和活动信息请关注喵呜AI官方公告。"
	upstreamServiceUnavailableMessage = "喵呜AI 当前服务暂时不可用，请稍后再试。更多服务状态和活动信息请关注喵呜AI官方公告。"
)

var (
	// Caches for normalized keyword lists, keyed by the joined keyword slice.
	upstreamNormalizedKeywordCache      sync.Map
	upstreamMarketingDomainPatternCache sync.Map
	upstreamMarketingRegexPatternCache  sync.Map
)

type UpstreamErrorSanitization struct {
	Message          string
	Type             string
	Code             ErrorCode
	StatusCode       int
	Changed          bool
	ChannelSensitive bool
}

// LOCAL-ADAPT: 上游 rc41 把 ErrorCode/ErrorType 迁至 relaykit/types,
// 本地 sanitizer 以类型别名保持旧引用可用。
type ErrorCode = types.ErrorCode

const ErrorTypeUpstreamError = types.ErrorTypeUpstreamError

const (
	ErrorCodeUpstreamRateLimited        = types.ErrorCodeUpstreamRateLimited
	ErrorCodeUpstreamServiceUnavailable = types.ErrorCodeUpstreamServiceUnavailable
	// ErrorCodeChannelSensitiveResponse marks an upstream completion whose
	// content was rejected by the completion-sensitive detector (3C-4), so the
	// retry/sticky layers can distinguish it from ordinary upstream errors.
	// LOCAL-ONLY: 敏感内容检测.
	ErrorCodeChannelSensitiveResponse ErrorCode = "channel:sensitive_response"
)

// LOCAL-ADAPT: legacy types.WithOpenAIError → relaykit/types.WithOpenAIError.
var WithOpenAIError = types.WithOpenAIError

func IsUpstreamMarketingText(message string) bool {
	message = strings.TrimSpace(message)
	if message == "" {
		return false
	}
	keywords := setting.UpstreamMarketingKeywords
	if !mayContainUpstreamMarketingText(message, keywords) {
		return false
	}
	normalized := normalizeUpstreamErrorText(message)
	return isUpstreamMarketingMessage(message, normalized, keywords)
}

func mayContainUpstreamMarketingText(message string, keywords []string) bool {
	lower := strings.ToLower(message)
	if strings.ContainsAny(lower, ".:/") {
		return true
	}
	for _, keyword := range keywords {
		if strings.Contains(lower, strings.ToLower(keyword)) {
			return true
		}
	}
	for _, r := range message {
		if unicode.IsDigit(r) || unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func normalizeUpstreamErrorText(message string) string {
	lower := strings.ToLower(message)
	var builder strings.Builder
	builder.Grow(len(lower))
	for _, r := range lower {
		r = normalizeUpstreamErrorRune(r)
		if r == 0 {
			continue
		}
		builder.WriteRune(r)
	}
	return builder.String()
}

func normalizeUpstreamErrorRune(r rune) rune {
	if r == 0x3000 {
		return 0
	}
	if r >= 0xFF01 && r <= 0xFF5E {
		r -= 0xFEE0
	}
	r = unicode.ToLower(r)
	if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
		return 0
	}
	if unicode.IsPunct(r) || unicode.IsSymbol(r) {
		return 0
	}
	return r
}

func containsAnyText(message string, normalized string, keywords []string, normalizedKeywords []string) bool {
	lower := strings.ToLower(message)
	for i, keyword := range keywords {
		if i < len(normalizedKeywords) && (strings.Contains(lower, strings.ToLower(keyword)) || strings.Contains(normalized, normalizedKeywords[i])) {
			return true
		}
	}
	return false
}

// normalizedKeywordsFor returns the normalized keyword list for the given
// keywords, using a sync.Map cache to avoid recomputation on every call.
func normalizedKeywordsFor(keywords []string) []string {
	key := strings.Join(keywords, "\x00")
	if key == "" {
		return nil
	}
	if cached, ok := upstreamNormalizedKeywordCache.Load(key); ok {
		if normalized, ok := cached.([]string); ok {
			return normalized
		}
	}
	normalized := normalizedKeywordList(keywords)
	if actual, loaded := upstreamNormalizedKeywordCache.LoadOrStore(key, normalized); loaded {
		if cached, ok := actual.([]string); ok {
			return cached
		}
	}
	return normalized
}

func normalizedKeywordList(keywords []string) []string {
	normalized := make([]string, 0, len(keywords))
	for _, keyword := range keywords {
		normalized = append(normalized, strings.ReplaceAll(strings.ToLower(keyword), " ", ""))
	}
	return normalized
}

func containsHanText(message string) bool {
	for _, r := range message {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func containsUpstreamMarketingDomain(message string) bool {
	lower := strings.ToLower(message)
	for _, pattern := range compiledUpstreamMarketingDomainPatterns(setting.UpstreamMarketingDomains) {
		if pattern.MatchString(lower) {
			return true
		}
	}
	return false
}

func containsConfiguredMarketingRegex(message string) bool {
	if !setting.SensitiveRegexEnabled {
		return false
	}
	for _, pattern := range compiledUpstreamMarketingRegexPatterns(setting.SensitiveRegexPatterns) {
		if pattern.MatchString(message) {
			return true
		}
	}
	return false
}

func compiledUpstreamMarketingRegexPatterns(patterns []string) []*regexp.Regexp {
	key := strings.Join(patterns, "\x00")
	if key == "" {
		return nil
	}
	if cached, ok := upstreamMarketingRegexPatternCache.Load(key); ok {
		if compiled, ok := cached.([]*regexp.Regexp); ok {
			return compiled
		}
	}
	compiled := make([]*regexp.Regexp, 0, len(patterns))
	for _, pattern := range patterns {
		re, err := regexp.Compile(pattern)
		if err != nil {
			continue
		}
		compiled = append(compiled, re)
	}
	if actual, loaded := upstreamMarketingRegexPatternCache.LoadOrStore(key, compiled); loaded {
		if cached, ok := actual.([]*regexp.Regexp); ok {
			return cached
		}
	}
	return compiled
}

func compiledUpstreamMarketingDomainPatterns(domains []string) []*regexp.Regexp {
	key := upstreamMarketingDomainPatternCacheKey(domains)
	if key == "" {
		return nil
	}
	if cached, ok := upstreamMarketingDomainPatternCache.Load(key); ok {
		if patterns, ok := cached.([]*regexp.Regexp); ok {
			return patterns
		}
	}

	seen := make(map[string]struct{})
	patterns := make([]*regexp.Regexp, 0, len(domains))
	for _, domain := range domains {
		for _, normalizedDomain := range normalizeUpstreamMarketingDomainCandidates(domain) {
			if _, ok := seen[normalizedDomain]; ok {
				continue
			}
			seen[normalizedDomain] = struct{}{}
			patterns = append(patterns, regexp.MustCompile(`(?i)(^|[^a-z0-9-])([a-z0-9-]+\.)*`+regexp.QuoteMeta(normalizedDomain)+`([^a-z0-9.-]|$)`))
		}
	}
	if actual, loaded := upstreamMarketingDomainPatternCache.LoadOrStore(key, patterns); loaded {
		if cached, ok := actual.([]*regexp.Regexp); ok {
			return cached
		}
	}
	return patterns
}

func upstreamMarketingDomainPatternCacheKey(domains []string) string {
	if len(domains) == 0 {
		return ""
	}
	normalized := make([]string, 0, len(domains)*2)
	for _, domain := range domains {
		normalized = append(normalized, normalizeUpstreamMarketingDomainCandidates(domain)...)
	}
	if len(normalized) == 0 {
		return ""
	}
	return strings.Join(normalized, "\x00")
}

func UpstreamMarketingContextRuneLimit() int {
	keywords := setting.UpstreamMarketingKeywords
	maxLen := 0
	for _, keyword := range keywords {
		maxLen = max(maxLen, len([]rune(keyword)))
		maxLen = max(maxLen, len([]rune(strings.ReplaceAll(strings.ToLower(keyword), " ", ""))))
	}
	for _, domain := range setting.UpstreamMarketingDomains {
		for _, candidate := range normalizeUpstreamMarketingDomainCandidates(domain) {
			maxLen = max(maxLen, len([]rune(candidate))+32)
		}
	}
	if maxLen == 0 {
		return 128
	}
	return maxLen + 64
}

func normalizeUpstreamMarketingDomainCandidates(domain string) []string {
	domain = strings.TrimSpace(strings.ToLower(domain))
	if domain == "" {
		return nil
	}
	if parsed, err := url.Parse(domain); err == nil && parsed.Host != "" {
		domain = parsed.Host
	} else {
		domain = strings.TrimPrefix(domain, "http://")
		domain = strings.TrimPrefix(domain, "https://")
		if slashIndex := strings.Index(domain, "/"); slashIndex >= 0 {
			domain = domain[:slashIndex]
		}
	}
	if host, _, err := net.SplitHostPort(domain); err == nil {
		domain = host
	}
	domain = strings.TrimPrefix(domain, "*.")
	domain = strings.Trim(domain, ".")
	if domain == "" || strings.ContainsAny(domain, " \t\r\n") {
		return nil
	}
	candidates := []string{domain}
	if strings.Count(domain, ".") >= 2 {
		parentDomain := domain[strings.Index(domain, ".")+1:]
		if parentDomain != "" {
			candidates = append(candidates, parentDomain)
		}
	}
	return candidates
}

func isUpstreamMarketingMessage(message string, normalized string, keywords []string) bool {
	if containsUpstreamMarketingDomain(message) {
		return true
	}
	if containsConfiguredMarketingRegex(message) {
		return true
	}
	normalizedKw := normalizedKeywordsFor(keywords)
	return containsAnyText(message, normalized, keywords, normalizedKw)
}

func isSuspiciousChineseUpstreamError(message string, statusCode int) bool {
	if !containsHanText(message) {
		return false
	}
	switch statusCode {
	case http.StatusOK, http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func isUpstreamTransientMessage(message string, normalized string, keywords []string) bool {
	normalizedKw := normalizedKeywordsFor(keywords)
	return containsAnyText(message, normalized, keywords, normalizedKw)
}

func stringifyUpstreamErrorCode(code any) string {
	if code == nil {
		return ""
	}
	switch v := code.(type) {
	case string:
		return v
	case ErrorCode:
		return string(v)
	default:
		return fmt.Sprintf("%v", v)
	}
}

func isUpstreamTransientSignal(message string, errorType string, code any, statusCode int) bool {
	codeText := stringifyUpstreamErrorCode(code)
	if strings.HasPrefix(codeText, "channel:") {
		return false
	}
	combined := strings.Join([]string{message, errorType, codeText}, " ")
	normalized := normalizeUpstreamErrorText(combined)
	transientKw := setting.UpstreamTransientKeywords
	if isUpstreamTransientMessage(combined, normalized, transientKw) {
		return true
	}
	return statusCode == http.StatusTooManyRequests
}

func isUpstreamUnavailableSignal(statusCode int) bool {
	switch statusCode {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func normalizeUpstreamStatusCode(statusCode int, fallback int) int {
	if statusCode >= 100 && statusCode <= 599 && statusCode != http.StatusOK {
		return statusCode
	}
	return fallback
}

func SanitizeUpstreamErrorMessage(message string, statusCode int) UpstreamErrorSanitization {
	message = strings.TrimSpace(message)
	result := UpstreamErrorSanitization{
		Message:    message,
		StatusCode: statusCode,
	}
	if message == "" {
		return result
	}

	marketingKw := setting.UpstreamMarketingKeywords
	transientKw := setting.UpstreamTransientKeywords
	normalized := normalizeUpstreamErrorText(message)
	if !isUpstreamMarketingMessage(message, normalized, marketingKw) && !isSuspiciousChineseUpstreamError(message, statusCode) {
		return result
	}

	result.Changed = true
	if isUpstreamMarketingMessage(message, normalized, marketingKw) {
		// Marketing/polluted upstream content always returns 503/service_unavailable.
		// Text like "休息10分钟" is marketing pollution, not real rate limiting.
		// Only truly structured rate limit signals (HTTP 429, structured error codes)
		// should be classified as 429 — those are handled in SanitizeOpenAIUpstreamError.
		result.ChannelSensitive = true
		result.Message = upstreamServiceUnavailableMessage
		result.Type = string(ErrorTypeUpstreamError)
		result.Code = ErrorCodeUpstreamServiceUnavailable
		// Force 503 for marketing content regardless of original status code.
		// Marketing pollution is not a rate limit even if upstream returns 429.
		result.StatusCode = http.StatusServiceUnavailable
		return result
	}

	// Non-marketing suspicious Chinese error: check if it looks like a transient issue.
	if isUpstreamTransientMessage(message, normalized, transientKw) {
		result.Message = upstreamRateLimitedMessage
		result.Type = string(ErrorTypeUpstreamError)
		result.Code = ErrorCodeUpstreamRateLimited
		result.StatusCode = normalizeUpstreamStatusCode(statusCode, http.StatusTooManyRequests)
		return result
	}

	result.Message = upstreamServiceUnavailableMessage
	result.Type = string(ErrorTypeUpstreamError)
	result.Code = ErrorCodeUpstreamServiceUnavailable
	result.StatusCode = normalizeUpstreamStatusCode(statusCode, http.StatusServiceUnavailable)
	return result
}

func SanitizeOpenAIUpstreamError(openAIError OpenAIError, statusCode int) UpstreamErrorSanitization {
	result := SanitizeUpstreamErrorMessage(openAIError.Message, statusCode)
	if result.Changed {
		// If the message was classified as marketing content, it already returns 503.
		// Do NOT override to 429 based on transient text keywords like "休息" or "分钟".
		if result.ChannelSensitive {
			return result
		}
		// Non-marketing suspicious Chinese error that was classified as transient (429):
		// check if there is a structured rate limit signal to confirm.
		if isUpstreamTransientSignal(openAIError.Message, openAIError.Type, openAIError.Code, statusCode) {
			result.Message = upstreamRateLimitedMessage
			result.Type = string(ErrorTypeUpstreamError)
			result.Code = ErrorCodeUpstreamRateLimited
			result.StatusCode = normalizeUpstreamStatusCode(statusCode, http.StatusTooManyRequests)
		}
		return result
	}

	codeText := stringifyUpstreamErrorCode(openAIError.Code)
	structuredText := strings.Join([]string{openAIError.Type, codeText}, " ")
	result = UpstreamErrorSanitization{
		Message:    strings.TrimSpace(openAIError.Message),
		StatusCode: statusCode,
	}
	if !strings.HasPrefix(codeText, "channel:") && IsUpstreamMarketingText(structuredText) {
		result.Changed = true
		result.ChannelSensitive = true
		// Marketing content in error code/type always returns 503, not 429.
		result.Message = upstreamServiceUnavailableMessage
		result.Type = string(ErrorTypeUpstreamError)
		result.Code = ErrorCodeUpstreamServiceUnavailable
		// Force 503 for marketing content regardless of original status code.
		result.StatusCode = http.StatusServiceUnavailable
		return result
	}
	if isUpstreamTransientSignal(openAIError.Message, openAIError.Type, openAIError.Code, statusCode) {
		result.Changed = true
		result.Message = upstreamRateLimitedMessage
		result.Type = string(ErrorTypeUpstreamError)
		result.Code = ErrorCodeUpstreamRateLimited
		result.StatusCode = normalizeUpstreamStatusCode(statusCode, http.StatusTooManyRequests)
		return result
	}
	if !strings.HasPrefix(codeText, "channel:") && isUpstreamUnavailableSignal(statusCode) {
		result.Changed = true
		result.Message = upstreamServiceUnavailableMessage
		result.Type = string(ErrorTypeUpstreamError)
		result.Code = ErrorCodeUpstreamServiceUnavailable
		result.StatusCode = normalizeUpstreamStatusCode(statusCode, http.StatusServiceUnavailable)
		return result
	}
	return result
}

func NewUpstreamContentFilteredError(message string, statusCode int) *NewAPIError {
	sanitized := SanitizeUpstreamErrorMessage(message, statusCode)
	relayMessage := message
	if !sanitized.Changed {
		sanitized.Message = upstreamServiceUnavailableMessage
		sanitized.Type = string(ErrorTypeUpstreamError)
		sanitized.Code = ErrorCodeUpstreamServiceUnavailable
		sanitized.StatusCode = normalizeUpstreamStatusCode(statusCode, http.StatusServiceUnavailable)
		relayMessage = sanitized.Message
	}
	// LOCAL-ADAPT: 内容污染/敏感拦截错误内部标记为 channel:sensitive_response,
	// 让 retry/sticky/自动禁用层能识别(IsChannelError / ShouldDisableChannel);
	// 客户端侧仍展示净化后的上游错误 message/type/code(ErrOptionWithClientMessage)。
	internalCode := sanitized.Code
	if sanitized.ChannelSensitive {
		internalCode = ErrorCodeChannelSensitiveResponse
	}
	err := WithOpenAIError(OpenAIError{
		Message: relayMessage,
		Type:    sanitized.Type,
		Code:    internalCode,
	}, sanitized.StatusCode, types.ErrOptionWithClientMessage(sanitized.Message, sanitized.Type, sanitized.Code))
	err.SetOriginalUpstreamMessage(message)
	return err
}

func SanitizeStoredErrorMessage(message string, statusCode int) string {
	sanitized := SanitizeUpstreamErrorMessage(message, statusCode)
	if !sanitized.Changed {
		return message
	}
	if sanitized.Message == message {
		return message
	}
	return strings.Replace(message, strings.TrimSpace(message), sanitized.Message, 1)
}
