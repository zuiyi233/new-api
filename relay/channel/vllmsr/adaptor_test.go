package vllmsr

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func testRelayInfo(model string) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl:    "https://decision.vllm-sr.ai",
			ApiKey:            "test-key",
			UpstreamModelName: model,
		},
	}
}

func convertForTest(t *testing.T, request *dto.GeneralOpenAIRequest) []byte {
	t.Helper()
	converted, err := (&Adaptor{}).ConvertOpenAIRequest(nil, testRelayInfo(request.Model), request)
	require.NoError(t, err)
	encoded, err := common.Marshal(converted)
	require.NoError(t, err)
	return encoded
}

func questionsRequest(model string) *dto.GeneralOpenAIRequest {
	request := &dto.GeneralOpenAIRequest{
		Model:    model,
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
	}
	request.Questions = []byte(`{"decision":{"type":"choice","criteria":{"yes":"affirm","no":"negate"}}}`)
	return request
}

func TestConvertOpenAIRequestStateJoinsAllRolesInOrder(t *testing.T) {
	request := &dto.GeneralOpenAIRequest{
		Model: "d3-turbo",
		Messages: []dto.Message{
			{Role: "system", Content: "You are a risk judge."},
			{Role: "user", Content: "Is this dangerous?"},
			{Role: "assistant", Content: "Let me check."},
			{Role: "user", Content: []any{map[string]any{"type": "text", "text": "Second user part."}}},
		},
	}
	request.Questions = []byte(`{"decision":{"type":"choice","criteria":{"yes":"affirm","no":"negate"}}}`)

	encoded := convertForTest(t, request)

	// All roles participate, in conversation order, one "role: content" line each.
	assert.Equal(t, "system: You are a risk judge.\nuser: Is this dangerous?\nassistant: Let me check.\nuser: Second user part.",
		gjson.GetBytes(encoded, "state").String())
}

func TestConvertOpenAIRequestQuestionsPassthroughPreservesMemberOrder(t *testing.T) {
	// Member order is deliberately non-alphabetical: the upstream decision
	// backend reads questions as written, so the forwarded bytes must be the
	// client's raw JSON, not a re-encoded map.
	const questions = `{"z_first":{"type":"choice","criteria":{"yes":"affirm","no":"negate"}},"a_second":{"type":"score","criteria":["low","high"]}}`
	request := questionsRequest("d3-turbo")
	request.Questions = []byte(questions)

	encoded := convertForTest(t, request)

	assert.Equal(t, questions, gjson.GetBytes(encoded, "questions").Raw)
}

func TestConvertOpenAIRequestRejectsMissingOrEmptyQuestions(t *testing.T) {
	for _, tt := range []struct {
		name      string
		questions string
	}{
		{name: "nil"},
		{name: "empty object", questions: `{}`},
		{name: "null", questions: `null`},
		{name: "array instead of object", questions: `[]`},
		{name: "invalid json", questions: `{"decision":`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			request := &dto.GeneralOpenAIRequest{
				Model:    "d3-turbo",
				Messages: []dto.Message{{Role: "user", Content: "hi"}},
			}
			if tt.questions != "" {
				request.Questions = []byte(tt.questions)
			}
			converted, err := (&Adaptor{}).ConvertOpenAIRequest(nil, testRelayInfo("d3-turbo"), request)
			require.Nil(t, converted)
			require.Error(t, err)
			var apiErr *types.NewAPIError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
			assert.True(t, types.IsSkipRetryError(apiErr))
			assert.Contains(t, err.Error(), "questions")
			assert.Contains(t, err.Error(), "decision channel")
		})
	}
}

func TestConvertOpenAIRequestModelPrefixIsIdempotent(t *testing.T) {
	for _, tt := range []struct {
		name     string
		model    string
		expected string
	}{
		{name: "bare name", model: "d3-turbo", expected: "vllm-sr/d3-turbo"},
		{name: "already prefixed", model: "vllm-sr/d3-turbo", expected: "vllm-sr/d3-turbo"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			encoded := convertForTest(t, questionsRequest(tt.model))
			assert.Equal(t, tt.expected, gjson.GetBytes(encoded, "model").String())
		})
	}
}

func TestConvertOpenAIRequestRejectsStream(t *testing.T) {
	request := questionsRequest("d3-turbo")
	request.Stream = lo.ToPtr(true)
	converted, err := (&Adaptor{}).ConvertOpenAIRequest(nil, testRelayInfo("d3-turbo"), request)
	require.Nil(t, converted)
	require.Error(t, err)
	var apiErr *types.NewAPIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	assert.True(t, types.IsSkipRetryError(apiErr))
	assert.Contains(t, err.Error(), "stream")
}

func TestConvertOpenAIRequestForwardsImagesAndVideosVerbatim(t *testing.T) {
	request := questionsRequest("d3-ultra")
	const images = `["data:image/png;base64,AAAA"]`
	const videos = `["data:video/mp4;base64,BBBB"]`
	request.Images = []byte(images)
	request.Videos = []byte(videos)

	encoded := convertForTest(t, request)

	assert.Equal(t, images, gjson.GetBytes(encoded, "images").Raw)
	assert.Equal(t, videos, gjson.GetBytes(encoded, "videos").Raw)

	// Optional fields stay absent when unset.
	requestNoMedia := questionsRequest("d3-ultra")
	encodedNoMedia := convertForTest(t, requestNoMedia)
	assert.False(t, gjson.GetBytes(encodedNoMedia, "images").Exists())
	assert.False(t, gjson.GetBytes(encodedNoMedia, "videos").Exists())
}

func TestGetRequestURLNormalizesBase(t *testing.T) {
	adaptor := &Adaptor{}
	for _, tt := range []struct {
		name     string
		base     string
		expected string
	}{
		{name: "default", base: "", expected: "https://decision.vllm-sr.ai/v1/systemone"},
		{name: "bare origin", base: "https://decision.vllm-sr.ai", expected: "https://decision.vllm-sr.ai/v1/systemone"},
		{name: "with v1 suffix", base: "https://decision.vllm-sr.ai/v1", expected: "https://decision.vllm-sr.ai/v1/systemone"},
		{name: "trailing slash", base: "https://decision.vllm-sr.ai/", expected: "https://decision.vllm-sr.ai/v1/systemone"},
		{name: "trailing slash with v1", base: "https://decision.vllm-sr.ai/v1/", expected: "https://decision.vllm-sr.ai/v1/systemone"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			info := testRelayInfo("d3-turbo")
			info.ChannelBaseUrl = tt.base
			url, err := adaptor.GetRequestURL(info)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, url)
		})
	}
}

func TestDoResponseMapsDecisionPayloadAndUsage(t *testing.T) {
	const upstreamBody = `{"answers":{"decision":{"type":"choice","choice":"yes","probabilities":{"yes":0.85,"no":0.15},"confidence":0.9}},"model":"d3-turbo","usage":{"input_tokens":123,"output_tokens":0}}`
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(upstreamBody))}

	usage, apiErr := (&Adaptor{}).DoResponse(c, resp, testRelayInfo("d3-turbo"))
	require.Nil(t, apiErr)

	parsedUsage, ok := usage.(*dto.Usage)
	require.True(t, ok)
	assert.Equal(t, 123, parsedUsage.PromptTokens)
	assert.Equal(t, 0, parsedUsage.CompletionTokens)
	assert.Equal(t, 123, parsedUsage.TotalTokens)

	assert.Equal(t, http.StatusOK, recorder.Code)
	var out dto.TextResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &out))
	assert.Equal(t, "chat.completion", out.Object)
	assert.True(t, strings.HasPrefix(out.Id, "vllmsr-"))
	assert.Equal(t, "d3-turbo", out.Model)
	require.Len(t, out.Choices, 1)
	assert.Equal(t, "stop", out.Choices[0].FinishReason)
	assert.Equal(t, "assistant", out.Choices[0].Message.Role)
	// The mapped usage must also be visible in the client response body.
	assert.Equal(t, 123, out.Usage.PromptTokens)
	assert.Equal(t, 0, out.Usage.CompletionTokens)
	assert.Equal(t, 123, out.Usage.TotalTokens)
	content, ok := out.Choices[0].Message.Content.(string)
	require.True(t, ok)
	// The answers object becomes the assistant message content verbatim.
	assert.JSONEq(t, `{"decision":{"type":"choice","choice":"yes","probabilities":{"yes":0.85,"no":0.15},"confidence":0.9}}`, content)
}

func TestDoResponseErrors(t *testing.T) {
	adaptor := &Adaptor{}
	t.Run("missing answers", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"model":"d3-turbo","usage":{"input_tokens":1}}`))}
		usage, apiErr := adaptor.DoResponse(c, resp, testRelayInfo("d3-turbo"))
		assert.Nil(t, usage)
		require.NotNil(t, apiErr)
		assert.Contains(t, apiErr.Error(), "answers")
	})
	t.Run("malformed usage fails before any client write", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"answers":{"q":{"type":"noul","noul":"yes","probabilities":{"yes":0.9}}},"usage":{"input_tokens":"123"}}`))}
		usage, apiErr := adaptor.DoResponse(c, resp, testRelayInfo("d3-turbo"))
		assert.Nil(t, usage)
		require.NotNil(t, apiErr)
		assert.Contains(t, apiErr.Error(), "malformed usage")
		// httptest recorder defaults Code to 200, so the no-client-write
		// evidence is an empty body.
		assert.Empty(t, recorder.Body.Bytes())
	})
	t.Run("non 2xx status", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		resp := &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader(`{"error":"bad questions"}`))}
		usage, apiErr := adaptor.DoResponse(c, resp, testRelayInfo("d3-turbo"))
		assert.Nil(t, usage)
		require.NotNil(t, apiErr)
		assert.Contains(t, apiErr.Error(), "400")
	})
	t.Run("nil response", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		usage, apiErr := adaptor.DoResponse(c, nil, testRelayInfo("d3-turbo"))
		assert.Nil(t, usage)
		require.NotNil(t, apiErr)
	})
}
