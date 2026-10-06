// LOCAL-ADAPT: 敏感词检测增强(全角/leet 归一化、相似度、正则、零宽剥离),
// 在上游 rc41 简单版之上叠加本地 hunk (3C-4)。
package service

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting"
)

var (
	normalizedSensitiveWordsCache sync.Map
	sensitiveInitialRuneCache     sync.Map
	sensitiveRegexCache           sync.Map
)

func CheckSensitiveMessages(messages []dto.Message) ([]string, error) {
	if len(messages) == 0 {
		return nil, nil
	}

	for _, message := range messages {
		arrayContent := message.ParseContent()
		for _, m := range arrayContent {
			if m.Type == "image_url" {
				// TODO: check image url
				continue
			}
			// 检查 text 是否为空
			if m.Text == "" {
				continue
			}
			if ok, words := SensitiveWordContains(m.Text); ok {
				return words, errors.New("sensitive words detected")
			}
		}
	}
	return nil, nil
}

func CheckSensitiveText(text string) (bool, []string) {
	return SensitiveWordContains(text)
}

func normalizeFullWidthRune(r rune) rune {
	if r == 0x3000 {
		return ' '
	}
	if r >= 0xFF01 && r <= 0xFF5E {
		return r - 0xFEE0
	}
	return r
}

func normalizeLeetRune(r rune) rune {
	if !setting.SensitiveNormalizeLeet {
		return r
	}
	switch r {
	case '0':
		return 'o'
	case '1', '!', '|':
		return 'i'
	case '3':
		return 'e'
	case '4', '@':
		return 'a'
	case '5', '$':
		return 's'
	case '7':
		return 't'
	default:
		return r
	}
}

func normalizeSensitiveMatchText(text string) string {
	var builder strings.Builder
	builder.Grow(len(text))
	var previous rune
	repeatCount := 0
	maxRepeatedChars := setting.SensitiveMaxRepeatedChars
	if maxRepeatedChars < 1 {
		maxRepeatedChars = 1
	}
	for _, r := range text {
		if setting.SensitiveNormalizeWidth {
			r = normalizeFullWidthRune(r)
		}
		if setting.SensitiveIgnoreCase {
			r = unicode.ToLower(r)
		}
		r = normalizeLeetRune(r)
		if setting.SensitiveRemoveZeroWidth && (unicode.IsControl(r) || unicode.In(r, unicode.Cf)) {
			continue
		}
		if setting.SensitiveIgnoreWhitespace && unicode.IsSpace(r) {
			continue
		}
		if setting.SensitiveIgnorePunctuation && (unicode.IsPunct(r) || unicode.IsSymbol(r)) {
			continue
		}
		if setting.SensitiveCollapseRepeatedChars {
			if r == previous {
				repeatCount++
				if repeatCount > maxRepeatedChars {
					continue
				}
			} else {
				previous = r
				repeatCount = 1
			}
		}
		builder.WriteRune(r)
	}
	return builder.String()
}

func normalizedSensitiveWords() []string {
	key := sensitiveNormalizationCacheKey(setting.SensitiveWords)
	if key != "" {
		if cached, ok := normalizedSensitiveWordsCache.Load(key); ok {
			if words, ok := cached.([]string); ok {
				return words
			}
		}
	}
	words := make([]string, 0, len(setting.SensitiveWords))
	for _, word := range setting.SensitiveWords {
		normalized := normalizeSensitiveMatchText(word)
		if normalized != "" {
			words = append(words, normalized)
		}
	}
	if key != "" {
		if actual, loaded := normalizedSensitiveWordsCache.LoadOrStore(key, words); loaded {
			if cached, ok := actual.([]string); ok {
				return cached
			}
		}
	}
	return words
}

func normalizedSensitiveInitialRunes() map[rune]struct{} {
	key := sensitiveNormalizationCacheKey(setting.SensitiveWords)
	if key == "" {
		return nil
	}
	if cached, ok := sensitiveInitialRuneCache.Load(key); ok {
		if runes, ok := cached.(map[rune]struct{}); ok {
			return runes
		}
	}
	runes := make(map[rune]struct{})
	for _, word := range normalizedSensitiveWords() {
		for _, r := range word {
			runes[r] = struct{}{}
			break
		}
	}
	if actual, loaded := sensitiveInitialRuneCache.LoadOrStore(key, runes); loaded {
		if cached, ok := actual.(map[rune]struct{}); ok {
			return cached
		}
	}
	return runes
}

func containsSensitiveInitialRune(text string) bool {
	initialRunes := normalizedSensitiveInitialRunes()
	if len(initialRunes) == 0 {
		return false
	}
	for _, r := range text {
		if _, ok := initialRunes[r]; ok {
			return true
		}
	}
	return false
}

func sensitiveNormalizationCacheKey(words []string) string {
	if len(words) == 0 {
		return ""
	}
	parts := make([]string, 0, len(words)+8)
	parts = append(parts,
		boolCachePart(setting.SensitiveIgnoreCase),
		boolCachePart(setting.SensitiveIgnoreWhitespace),
		boolCachePart(setting.SensitiveIgnorePunctuation),
		boolCachePart(setting.SensitiveNormalizeWidth),
		boolCachePart(setting.SensitiveRemoveZeroWidth),
		boolCachePart(setting.SensitiveCollapseRepeatedChars),
		boolCachePart(setting.SensitiveNormalizeLeet),
		string(rune(setting.SensitiveMaxRepeatedChars)),
	)
	parts = append(parts, words...)
	return strings.Join(parts, "\x00")
}

func boolCachePart(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

func levenshteinDistance(a string, b string) int {
	ar := []rune(a)
	br := []rune(b)
	if len(ar) == 0 {
		return len(br)
	}
	if len(br) == 0 {
		return len(ar)
	}

	prev := make([]int, len(br)+1)
	curr := make([]int, len(br)+1)
	for j := range prev {
		prev[j] = j
	}

	for i, ra := range ar {
		curr[0] = i + 1
		for j, rb := range br {
			cost := 0
			if ra != rb {
				cost = 1
			}
			curr[j+1] = min(
				curr[j]+1,
				prev[j+1]+1,
				prev[j]+cost,
			)
		}
		prev, curr = curr, prev
	}
	return prev[len(br)]
}

func similarityPercent(a string, b string) int {
	maxLen := max(utf8.RuneCountInString(a), utf8.RuneCountInString(b))
	if maxLen == 0 {
		return 100
	}
	return (maxLen - levenshteinDistance(a, b)) * 100 / maxLen
}

func containsSimilarSensitiveWord(text string, words []string, threshold int) (bool, []string) {
	if threshold <= 0 || threshold > 100 {
		threshold = 100
	}
	if threshold >= 100 {
		return false, nil
	}

	textRunes := []rune(text)
	matched := make([]string, 0)
	seen := make(map[string]struct{})
	for _, word := range words {
		wordRunes := []rune(word)
		wordLen := len(wordRunes)
		if wordLen == 0 || len(textRunes) == 0 {
			continue
		}
		if wordLen < setting.SensitiveSimilarityMinLength {
			continue
		}
		minLen := max(1, wordLen*threshold/100)
		maxLen := min(len(textRunes), wordLen+(wordLen*(100-threshold)+99)/100)
		for windowLen := minLen; windowLen <= maxLen; windowLen++ {
			for start := 0; start+windowLen <= len(textRunes); start++ {
				window := string(textRunes[start : start+windowLen])
				if similarityPercent(window, word) >= threshold {
					if _, ok := seen[word]; !ok {
						seen[word] = struct{}{}
						matched = append(matched, word)
					}
					break
				}
			}
			if _, ok := seen[word]; ok {
				break
			}
		}
	}
	slices.Sort(matched)
	return len(matched) > 0, matched
}

func containsRegexSensitiveWord(text string) (bool, []string) {
	if !setting.SensitiveRegexEnabled || len(setting.SensitiveRegexPatterns) == 0 {
		return false, nil
	}
	matched := make([]string, 0)
	for _, pattern := range compiledSensitiveRegexPatterns(setting.SensitiveRegexPatterns) {
		if pattern.re.MatchString(text) {
			matched = append(matched, pattern.raw)
		}
	}
	return len(matched) > 0, matched
}

type compiledSensitiveRegexPattern struct {
	raw string
	re  *regexp.Regexp
}

func compiledSensitiveRegexPatterns(patterns []string) []compiledSensitiveRegexPattern {
	key := strings.Join(patterns, "\x00")
	if key == "" {
		return nil
	}
	if cached, ok := sensitiveRegexCache.Load(key); ok {
		if compiled, ok := cached.([]compiledSensitiveRegexPattern); ok {
			return compiled
		}
	}
	compiled := make([]compiledSensitiveRegexPattern, 0, len(patterns))
	for _, pattern := range patterns {
		re, err := regexp.Compile(pattern)
		if err != nil {
			continue
		}
		compiled = append(compiled, compiledSensitiveRegexPattern{raw: pattern, re: re})
	}
	if actual, loaded := sensitiveRegexCache.LoadOrStore(key, compiled); loaded {
		if cached, ok := actual.([]compiledSensitiveRegexPattern); ok {
			return cached
		}
	}
	return compiled
}

// SensitiveWordContains 是否包含敏感词，返回是否包含敏感词和敏感词列表
func SensitiveWordContains(text string) (bool, []string) {
	if len(setting.SensitiveWords) == 0 {
		return containsRegexSensitiveWord(text)
	}
	if len(text) == 0 {
		return false, nil
	}
	if ok, words := containsRegexSensitiveWord(text); ok {
		return true, words
	}
	normalizedText := normalizeSensitiveMatchText(text)
	if normalizedText == "" {
		return false, nil
	}
	if setting.SensitiveSimilarityThreshold >= 100 && !containsSensitiveInitialRune(normalizedText) {
		return false, nil
	}
	checkText := text
	if setting.SensitiveIgnoreCase {
		checkText = strings.ToLower(text)
	}
	if ok, words := AcSearch(checkText, setting.SensitiveWords, true); ok {
		return true, words
	}

	// Some upstream suppliers intentionally insert spaces or punctuation into
	// notice text. Match a normalized copy as well so "公 益 token" can be
	// blocked by a configured keyword such as "公益token" or "公益 token".
	if normalizedText == "" || normalizedText == checkText {
		return containsSimilarSensitiveWord(
			normalizedText,
			normalizedSensitiveWords(),
			setting.SensitiveSimilarityThreshold,
		)
	}
	normalizedWords := normalizedSensitiveWords()
	if ok, words := AcSearch(normalizedText, normalizedWords, true); ok {
		return true, words
	}
	return containsSimilarSensitiveWord(
		normalizedText,
		normalizedWords,
		setting.SensitiveSimilarityThreshold,
	)
}

// SensitiveWordReplace 敏感词替换，返回是否包含敏感词和替换后的文本
func SensitiveWordReplace(text string, returnImmediately bool) (bool, []string, string) {
	if len(setting.SensitiveWords) == 0 {
		return false, nil, text
	}
	checkText := strings.ToLower(text)
	m := getOrBuildAC(setting.SensitiveWords)
	hits := m.MultiPatternSearch([]rune(checkText), returnImmediately)
	if len(hits) > 0 {
		words := make([]string, 0, len(hits))
		var builder strings.Builder
		builder.Grow(len(text))
		lastPos := 0

		for _, hit := range hits {
			pos := hit.Pos
			word := string(hit.Word)
			builder.WriteString(text[lastPos:pos])
			builder.WriteString("**###**")
			lastPos = pos + len(word)
			words = append(words, word)
		}
		builder.WriteString(text[lastPos:])
		return true, words, builder.String()
	}
	return false, nil, text
}
