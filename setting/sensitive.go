package setting

import "strings"

// LOCAL-ADAPT: 提示词（请求侧）敏感词检查已迁移到内置 request-filter 插件
// （model.MigrateSensitiveWords 把旧词表搬进插件实例）。本文件保留的开关与词表
// 只服务于本地二开的"供应商响应污染/敏感内容"扫描（service/completion_sensitive.go
// 与 types/upstream_error_sanitizer.go），不再参与请求准入。

// CheckSensitiveOnCompletionEnabled 是否启用完成输出（上游响应）扫描。
var CheckSensitiveOnCompletionEnabled = false

// StopOnSensitiveEnabled 如果检测到敏感词，是否立刻停止生成，否则替换敏感词
var StopOnSensitiveEnabled = true

// SensitiveIgnoreCase 匹配敏感词时忽略大小写。
var SensitiveIgnoreCase = true

// SensitiveIgnoreWhitespace 匹配敏感词时忽略空格、换行等空白字符。
var SensitiveIgnoreWhitespace = true

// SensitiveIgnorePunctuation 匹配敏感词时忽略常见标点和符号。
var SensitiveIgnorePunctuation = true

// SensitiveNormalizeWidth 将全角英数符号归一化为半角。
var SensitiveNormalizeWidth = true

// SensitiveRemoveZeroWidth 移除零宽字符和控制字符。
var SensitiveRemoveZeroWidth = true

// SensitiveCollapseRepeatedChars 压缩连续重复字符，例如 "通通知群" 可归一化为 "通知群"。
var SensitiveCollapseRepeatedChars = true

// SensitiveMaxRepeatedChars 连续重复字符最多保留数量，默认 1 更适合拦截插字绕过。
var SensitiveMaxRepeatedChars = 1

// SensitiveNormalizeLeet 将常见字母/数字混淆归一化，例如 0->o、@->a、$->s。
var SensitiveNormalizeLeet = true

// SensitiveSimilarityThreshold 归一化后相似度阈值。100 表示只做精确包含匹配。
var SensitiveSimilarityThreshold = 100

// SensitiveSimilarityMinLength 低于该长度的敏感词不做相似度匹配，避免短词误伤。
var SensitiveSimilarityMinLength = 4

// SensitiveRegexEnabled 是否启用自定义正则规则。
var SensitiveRegexEnabled = false

// SensitiveRegexPatterns 自定义正则规则，一行一个。
var SensitiveRegexPatterns []string

// UpstreamMarketingDomains 上游广告域名，一行一个。支持填写根域名或完整 URL。
var UpstreamMarketingDomains []string

// UpstreamMarketingKeywords 上游营销/污染关键词，一行一个。
// 匹配到这些关键词的上游内容会被分类为 503/upstream_service_unavailable（营销污染），
// 而非 429/upstream_rate_limited（真正限流）。
var UpstreamMarketingKeywords []string

// UpstreamTransientKeywords 上游瞬态/限流关键词，一行一个。
// 匹配到这些关键词的中文可疑错误会被分类为 429/upstream_rate_limited（限流），
// 而非 503/upstream_service_unavailable。
var UpstreamTransientKeywords = []string{
	"rate limit",
	"rate_limit",
	"rate limit cooldown",
	"rate_limit_cooldown",
	"too many requests",
	"quota",
	"cooldown",
	"temporarily unavailable",
	"try again later",
	"busy",
	"限流",
	"额度",
	"暂停",
	"停一下",
	"休息",
	"冷却",
	"稍后",
	"晚点",
	"开放",
	"分钟",
	"8点",
}

// SensitiveWords 敏感词：本地完成输出扫描使用的词表；请求准入的词表现在由
// request-filter 插件实例持有。
var SensitiveWords = []string{
	"test_sensitive",
}

func SensitiveWordsToString() string {
	return strings.Join(SensitiveWords, "\n")
}

func SensitiveWordsFromString(s string) {
	SensitiveWords = []string{}
	sw := strings.Split(s, "\n")
	for _, w := range sw {
		w = strings.TrimSpace(w)
		if w != "" {
			SensitiveWords = append(SensitiveWords, w)
		}
	}
}

func SensitiveRegexPatternsToString() string {
	return strings.Join(SensitiveRegexPatterns, "\n")
}

func SensitiveRegexPatternsFromString(s string) {
	SensitiveRegexPatterns = []string{}
	patterns := strings.Split(s, "\n")
	for _, pattern := range patterns {
		pattern = strings.TrimSpace(pattern)
		if pattern != "" {
			SensitiveRegexPatterns = append(SensitiveRegexPatterns, pattern)
		}
	}
}

func UpstreamMarketingDomainsToString() string {
	return strings.Join(UpstreamMarketingDomains, "\n")
}

func UpstreamMarketingDomainsFromString(s string) {
	UpstreamMarketingDomains = []string{}
	domains := strings.Split(s, "\n")
	for _, domain := range domains {
		domain = strings.TrimSpace(domain)
		if domain != "" {
			UpstreamMarketingDomains = append(UpstreamMarketingDomains, domain)
		}
	}
}

func UpstreamMarketingKeywordsToString() string {
	return strings.Join(UpstreamMarketingKeywords, "\n")
}

func UpstreamMarketingKeywordsFromString(s string) {
	UpstreamMarketingKeywords = []string{}
	keywords := strings.Split(s, "\n")
	for _, keyword := range keywords {
		keyword = strings.TrimSpace(keyword)
		if keyword != "" {
			UpstreamMarketingKeywords = append(UpstreamMarketingKeywords, keyword)
		}
	}
}

func UpstreamTransientKeywordsToString() string {
	return strings.Join(UpstreamTransientKeywords, "\n")
}

func UpstreamTransientKeywordsFromString(s string) {
	UpstreamTransientKeywords = []string{}
	keywords := strings.Split(s, "\n")
	for _, keyword := range keywords {
		keyword = strings.TrimSpace(keyword)
		if keyword != "" {
			UpstreamTransientKeywords = append(UpstreamTransientKeywords, keyword)
		}
	}
}

func ShouldCheckCompletionSensitive() bool {
	return CheckSensitiveOnCompletionEnabled
}
