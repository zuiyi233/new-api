package service

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting"
)

func TestCheckCompletionSensitiveTextDependsOnChannelOnly(t *testing.T) {
	originalCheckSensitiveEnabled := setting.CheckSensitiveEnabled
	originalCheckSensitiveOnCompletionEnabled := setting.CheckSensitiveOnCompletionEnabled
	originalStopOnSensitiveEnabled := setting.StopOnSensitiveEnabled
	originalWords := setting.SensitiveWords
	defer func() {
		setting.CheckSensitiveEnabled = originalCheckSensitiveEnabled
		setting.CheckSensitiveOnCompletionEnabled = originalCheckSensitiveOnCompletionEnabled
		setting.StopOnSensitiveEnabled = originalStopOnSensitiveEnabled
		setting.SensitiveWords = originalWords
	}()

	setting.CheckSensitiveEnabled = false
	setting.CheckSensitiveOnCompletionEnabled = false
	setting.StopOnSensitiveEnabled = true
	setting.SensitiveWords = []string{"badword"}

	if err := CheckCompletionSensitiveText("this contains badword", true); err == nil {
		t.Fatalf("expected completion sensitive check to depend on channel flag only")
	}
	if err := CheckCompletionSensitiveText("this contains badword", false); err != nil {
		t.Fatalf("expected disabled channel to bypass completion sensitive check, got %v", err)
	}
}

func TestCheckCompletionSensitiveTextBlocksUpstreamMarketingOnlyWhenChannelEnabled(t *testing.T) {
	originalAutomaticDisableChannelEnabled := common.AutomaticDisableChannelEnabled
	originalKeywords := setting.UpstreamMarketingKeywords
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled = originalAutomaticDisableChannelEnabled
		setting.UpstreamMarketingKeywords = originalKeywords
	})
	common.AutomaticDisableChannelEnabled = true
	setting.UpstreamMarketingKeywords = []string{"通知群"}

	text := "通▸知◁群 １７５８７７５５２　公﹏益 τ૦κɛռ 先⸺停⼀下，休息10分钟"
	if err := CheckCompletionSensitiveText(text, false); err != nil {
		t.Fatalf("expected disabled channel to bypass upstream marketing output scan, got %v", err)
	}

	err := CheckCompletionSensitiveText(text, true)
	if err == nil {
		t.Fatal("expected upstream marketing content to be blocked when channel output scan is enabled")
	}
	clientErr := err.ToOpenAIError()
	if clientErr.Code != types.ErrorCodeUpstreamServiceUnavailable {
		t.Fatalf("unexpected client code: %v", clientErr.Code)
	}
	if clientErr.Message == "" || clientErr.Message == err.OriginalUpstreamMessage() {
		t.Fatalf("expected sanitized client message, got: %q", clientErr.Message)
	}
	if types.IsSkipRetryError(err) {
		t.Fatal("upstream marketing supplier error must allow retry")
	}
	if !types.IsChannelError(err) {
		t.Fatal("upstream marketing supplier error should be classified as a channel error")
	}
	if !ShouldDisableChannel(err) {
		t.Fatal("upstream marketing supplier error should allow automatic channel disable")
	}
}

func TestCompletionSensitiveErrorAllowsRetryAndAutoDisable(t *testing.T) {
	originalAutomaticDisableChannelEnabled := common.AutomaticDisableChannelEnabled
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled = originalAutomaticDisableChannelEnabled
	})

	common.AutomaticDisableChannelEnabled = true
	err := CompletionSensitiveError([]string{"badword"})

	if types.IsSkipRetryError(err) {
		t.Fatal("completion sensitive supplier error must not skip retry")
	}
	if !types.IsChannelError(err) {
		t.Fatal("completion sensitive supplier error should be classified as a channel error")
	}
	if !ShouldDisableChannel(err) {
		t.Fatal("completion sensitive supplier error should allow automatic channel disable")
	}
}

func TestCompletionSensitiveStopToggle(t *testing.T) {
	originalStopOnSensitiveEnabled := setting.StopOnSensitiveEnabled
	originalWords := setting.SensitiveWords
	t.Cleanup(func() {
		setting.StopOnSensitiveEnabled = originalStopOnSensitiveEnabled
		setting.SensitiveWords = originalWords
	})

	setting.SensitiveWords = []string{"badword"}
	setting.StopOnSensitiveEnabled = false

	if err := CheckCompletionSensitiveText("this contains badword", true); err != nil {
		t.Fatalf("expected stop disabled to avoid hard completion error, got %v", err)
	}
	ok, words, replaced := ReplaceCompletionSensitiveText("this contains badword", true)
	if !ok || len(words) == 0 || replaced == "this contains badword" {
		t.Fatalf("expected stop disabled path to replace sensitive completion, ok=%v words=%v replaced=%q", ok, words, replaced)
	}
}

func TestCheckCompletionSensitiveTextSkipsSensitiveScanWhenStopDisabled(t *testing.T) {
	originalStopOnSensitiveEnabled := setting.StopOnSensitiveEnabled
	originalWords := setting.SensitiveWords
	t.Cleanup(func() {
		setting.StopOnSensitiveEnabled = originalStopOnSensitiveEnabled
		setting.SensitiveWords = originalWords
	})

	setting.SensitiveWords = []string{"badword"}
	setting.StopOnSensitiveEnabled = false

	if err := CheckCompletionSensitiveText("this contains badword", true); err != nil {
		t.Fatalf("expected stop-disabled completion scan to avoid hard error, got %v", err)
	}
}

func TestReplaceCompletionSensitiveTextDependsOnChannelOnly(t *testing.T) {
	originalWords := setting.SensitiveWords
	t.Cleanup(func() {
		setting.SensitiveWords = originalWords
	})

	setting.SensitiveWords = []string{"badword"}
	ok, words, replaced := ReplaceCompletionSensitiveText("this contains badword", false)
	if ok {
		t.Fatalf("replacement must not run when channel completion scan is disabled, words=%v replaced=%q", words, replaced)
	}
	if replaced != "this contains badword" {
		t.Fatalf("disabled channel should keep original text, got %q", replaced)
	}
}

func TestCompletionSensitiveStreamInspectorBlocksCrossChunkSensitiveWord(t *testing.T) {
	originalWords := setting.SensitiveWords
	originalStop := setting.StopOnSensitiveEnabled
	t.Cleanup(func() {
		setting.SensitiveWords = originalWords
		setting.StopOnSensitiveEnabled = originalStop
	})

	setting.SensitiveWords = []string{"badword"}
	setting.StopOnSensitiveEnabled = true
	inspector := NewCompletionSensitiveStreamInspector(true)

	if err := inspector.CheckDelta("this is ba"); err != nil {
		t.Fatalf("partial word should not block yet: %v", err)
	}
	if err := inspector.CheckDelta("dword in second chunk"); err == nil {
		t.Fatal("expected cross-chunk sensitive word to be blocked")
	}
}

func TestCompletionSensitiveStreamInspectorBlocksCrossChunkMarketingDomain(t *testing.T) {
	originalDomains := setting.UpstreamMarketingDomains
	t.Cleanup(func() {
		setting.UpstreamMarketingDomains = originalDomains
	})

	setting.UpstreamMarketingDomains = []string{"j3gb.com"}
	inspector := NewCompletionSensitiveStreamInspector(true)

	if err := inspector.CheckDelta("please visit api."); err != nil {
		t.Fatalf("partial domain should not block yet: %v", err)
	}
	if err := inspector.CheckDelta("j3gb.com for details"); err == nil {
		t.Fatal("expected cross-chunk marketing domain to be blocked")
	}
}

func BenchmarkCompletionSensitiveFullVsStreamingInspector(b *testing.B) {
	originalWords := setting.SensitiveWords
	originalDomains := setting.UpstreamMarketingDomains
	originalSimilarity := setting.SensitiveSimilarityThreshold
	t := b
	t.Cleanup(func() {
		setting.SensitiveWords = originalWords
		setting.UpstreamMarketingDomains = originalDomains
		setting.SensitiveSimilarityThreshold = originalSimilarity
	})

	words := make([]string, 0, 240)
	for i := 0; i < 240; i++ {
		words = append(words, fmt.Sprintf("sensitive-word-%03d", i))
	}
	setting.SensitiveWords = words
	setting.UpstreamMarketingDomains = []string{"hhhl.cc", "api.j3gb.com", "example-ad-domain.test"}
	setting.SensitiveSimilarityThreshold = 100

	chunk := strings.Repeat("normal output content ", 8)
	chunks := make([]string, 240)
	for i := range chunks {
		chunks[i] = chunk
	}
	full := strings.Join(chunks, "")

	b.Run("single_full_check", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = CheckCompletionSensitiveText(full, true)
		}
	})

	b.Run("streaming_cumulative_check", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var builder strings.Builder
			for _, part := range chunks {
				builder.WriteString(part)
				_ = CheckCompletionSensitiveText(builder.String(), true)
			}
		}
	})

	b.Run("streaming_incremental_inspector", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			inspector := NewCompletionSensitiveStreamInspector(true)
			for _, part := range chunks {
				_ = inspector.CheckDelta(part)
			}
		}
	})
}
