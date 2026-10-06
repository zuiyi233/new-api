// LOCAL-ONLY: 敏感内容检测-完成输出扫描 (3C-4, backup 恢复+适配).
package service

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting"
	hosttypes "github.com/QuantumNous/new-api/types"
)

func UpstreamContentPollutionError(text string) *types.NewAPIError {
	return hosttypes.NewUpstreamContentFilteredError(text, http.StatusOK)
}

func CompletionSensitiveError(words []string) *types.NewAPIError {
	clientMsg := "喵呜AI 已拦截异常供应商响应。当前请求暂时无法完成，请稍后重试或切换其他模型。"
	msg := clientMsg
	if len(words) > 0 {
		msg = fmt.Sprintf("completion sensitive words detected: %s", strings.Join(words, ", "))
	}
	return types.NewOpenAIError(
		errors.New(msg),
		hosttypes.ErrorCodeChannelSensitiveResponse,
		http.StatusBadGateway,
		types.ErrOptionWithClientMessage(clientMsg, string(hosttypes.ErrorTypeUpstreamError), hosttypes.ErrorCodeUpstreamServiceUnavailable),
	)
}

func CheckCompletionSensitiveText(text string, channelEnabled bool) *types.NewAPIError {
	if !channelEnabled {
		return nil
	}
	if hosttypes.IsUpstreamMarketingText(text) {
		return UpstreamContentPollutionError(text)
	}
	if !setting.StopOnSensitiveEnabled {
		return nil
	}
	if ok, words := CheckSensitiveText(text); ok {
		return CompletionSensitiveError(words)
	}
	return nil
}

func ReplaceCompletionSensitiveText(text string, channelEnabled bool) (bool, []string, string) {
	if !channelEnabled {
		return false, nil, text
	}
	return SensitiveWordReplace(text, false)
}

type CompletionSensitiveStreamInspector struct {
	enabled          bool
	tail             string
	contextRuneLimit int
}

func NewCompletionSensitiveStreamInspector(channelEnabled bool) *CompletionSensitiveStreamInspector {
	return &CompletionSensitiveStreamInspector{
		enabled:          channelEnabled,
		contextRuneLimit: completionSensitiveContextRuneLimit(),
	}
}

func (i *CompletionSensitiveStreamInspector) CheckDelta(delta string) *types.NewAPIError {
	if i == nil || !i.enabled || delta == "" {
		return nil
	}
	probe := i.tail + delta
	if sensitiveErr := CheckCompletionSensitiveText(probe, true); sensitiveErr != nil {
		return sensitiveErr
	}
	i.tail = lastRunes(probe, i.contextRuneLimit)
	return nil
}

func completionSensitiveContextRuneLimit() int {
	maxLen := hosttypes.UpstreamMarketingContextRuneLimit()
	for _, word := range setting.SensitiveWords {
		maxLen = max(maxLen, utf8.RuneCountInString(word))
		normalized := normalizeSensitiveMatchText(word)
		maxLen = max(maxLen, utf8.RuneCountInString(normalized))
	}
	for _, pattern := range setting.SensitiveRegexPatterns {
		maxLen = max(maxLen, utf8.RuneCountInString(pattern))
	}
	if maxLen < 128 {
		maxLen = 128
	}
	return maxLen + 64
}

func lastRunes(text string, limit int) string {
	if limit <= 0 {
		return text
	}
	count := 0
	for idx := len(text); idx > 0; {
		_, size := utf8.DecodeLastRuneInString(text[:idx])
		idx -= size
		count++
		if count >= limit {
			return text[idx:]
		}
	}
	return text
}
