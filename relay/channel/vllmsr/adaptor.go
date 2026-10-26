package vllmsr

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const upstreamModelPrefix = "vllm-sr/"

// systemOneRequest is the upstream /v1/systemone body. questions must be the
// client's raw bytes: the decision backend reads member order and per-question
// criteria exactly as written. A top-level instructions field is rejected by
// the upstream with 400, so no such field exists here.
type systemOneRequest struct {
	Model     string          `json:"model"`
	State     string          `json:"state"`
	Questions json.RawMessage `json:"questions"`
	Images    json.RawMessage `json:"images,omitempty"`
	Videos    json.RawMessage `json:"videos,omitempty"`
}

type Adaptor struct{}

const missingQuestionsMessage = "vllm-sr is a decision channel: the chat completions request body must include a \"questions\" object with at least one question (instructions only belong inside each question, not at the top level). Example: {\"questions\":{\"decision\":{\"type\":\"choice\",\"criteria\":{\"yes\":\"affirm\",\"no\":\"negate\"}}}}"

// usableQuestions reports whether the client supplied a non-empty questions
// object. nil, empty, "null" and "{}" all count as absent; the adaptor rejects
// them explicitly instead of fabricating a default question.
func usableQuestions(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var questions map[string]any
	if err := common.Unmarshal(raw, &questions); err != nil {
		return false
	}
	return len(questions) > 0
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	baseUrl := info.ChannelBaseUrl
	if baseUrl == "" {
		baseUrl = "https://decision.vllm-sr.ai"
	}
	// Normalize an admin-supplied base URL down to the bare origin, then append
	// the vendored identity path. Handles both "…/v1" and trailing "/" forms.
	baseUrl = strings.TrimSuffix(baseUrl, "/")
	baseUrl = strings.TrimSuffix(baseUrl, "/v1")
	return baseUrl + "/v1/systemone", nil
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	channel.SetupApiRequestHeader(info, c, req)
	req.Set("Authorization", fmt.Sprintf("Bearer %s", info.ApiKey))
	req.Set("User-Agent", "NewAPI-vLLMSR-Adaptor/1.0")
	return nil
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	if request.IsStream(nil) {
		return nil, types.NewErrorWithStatusCode(errors.New("vllm-sr is a decision channel: streaming is not supported, the upstream /v1/systemone endpoint returns a single JSON decision payload"), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	if !usableQuestions(request.Questions) {
		return nil, types.NewErrorWithStatusCode(errors.New(missingQuestionsMessage), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}

	// Every message (system/user/assistant alike) is folded into one state text
	// in conversation order; the decision backend sees the full context.
	var stateParts []string
	for _, m := range request.Messages {
		stateParts = append(stateParts, m.Role+": "+m.StringContent())
	}

	return &systemOneRequest{
		Model:     upstreamModelPrefix + strings.TrimPrefix(request.Model, upstreamModelPrefix),
		State:     strings.Join(stateParts, "\n"),
		Questions: request.Questions,
		Images:    request.Images,
		Videos:    request.Videos,
	}, nil
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return nil, errors.New("not implemented")
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	return nil, errors.New("not implemented")
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	return nil, errors.New("not implemented")
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	return nil, errors.New("not implemented")
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	return nil, errors.New("not implemented")
}

func (a *Adaptor) ConvertClaudeRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest) (any, error) {
	return nil, errors.New("not implemented")
}

func (a *Adaptor) ConvertGeminiRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) (any, error) {
	return nil, errors.New("not implemented")
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	return channel.DoApiRequest(a, c, info, requestBody)
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	if resp == nil {
		return nil, types.NewError(errors.New("upstream response is nil"), types.ErrorCodeBadResponseBody)
	}
	defer service.CloseResponseBodyGracefully(resp)

	responseBody, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, types.NewError(readErr, types.ErrorCodeBadResponseBody)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, types.NewError(
			fmt.Errorf("vllm-sr upstream returned status %d: %s", resp.StatusCode, string(responseBody)),
			types.ErrorCodeBadResponseStatusCode,
		)
	}

	var raw map[string]any
	if unmarshalErr := common.Unmarshal(responseBody, &raw); unmarshalErr != nil {
		return nil, types.NewError(unmarshalErr, types.ErrorCodeBadResponseBody)
	}

	// answers is the decision payload; it is part of the upstream contract and
	// missing it is an upstream defect, so fail loudly instead of echoing a
	// fallback object.
	answers := raw["answers"]
	if answers == nil {
		return nil, types.NewError(errors.New("vllm-sr upstream response is missing the \"answers\" object"), types.ErrorCodeBadResponseBody)
	}

	answersBytes, marshalErr := common.Marshal(answers)
	if marshalErr != nil {
		return nil, types.NewError(marshalErr, types.ErrorCodeBadResponseBody)
	}

	var openaiResp dto.TextResponse
	openaiResp.Id = fmt.Sprintf("vllmsr-%d", common.GetTimestamp())
	openaiResp.Created = common.GetTimestamp()
	openaiResp.Object = "chat.completion"
	openaiResp.Model = info.UpstreamModelName
	openaiResp.Choices = []dto.OpenAITextResponseChoice{
		{
			Index: 0,
			Message: dto.Message{
				Role:    "assistant",
				Content: string(answersBytes),
			},
			FinishReason: "stop",
		},
	}

	// Parse usage before writing the client response: a malformed upstream
	// usage block must fail the relay explicitly instead of settling as a
	// free zero-usage request. usage.output_tokens is always 0 upstream (a
	// pure probability header), so the settleable quantity is input_tokens.
	parsedUsage := &dto.Usage{}
	if rawUsage, ok := raw["usage"]; ok && rawUsage != nil {
		usageBytes, marshalUsageErr := common.Marshal(rawUsage)
		if marshalUsageErr != nil {
			return nil, types.NewError(fmt.Errorf("vllm-sr upstream returned malformed usage: %v", marshalUsageErr), types.ErrorCodeBadResponseBody)
		}
		var upstreamUsage dto.Usage
		if unmarshalUsageErr := common.Unmarshal(usageBytes, &upstreamUsage); unmarshalUsageErr != nil {
			return nil, types.NewError(fmt.Errorf("vllm-sr upstream returned malformed usage: %v", unmarshalUsageErr), types.ErrorCodeBadResponseBody)
		}
		parsedUsage.PromptTokens = upstreamUsage.InputTokens
		parsedUsage.CompletionTokens = upstreamUsage.OutputTokens
		parsedUsage.TotalTokens = upstreamUsage.InputTokens
	}

	openaiResp.Usage = *parsedUsage
	c.JSON(http.StatusOK, openaiResp)
	return parsedUsage, nil
}

func (a *Adaptor) GetModelList() []string {
	return []string{"d3-turbo", "d3", "d3-ultra", "d3-flash", "d3-mini", "d3-nano", "d3-lite", "d3-edge"}
}

func (a *Adaptor) GetChannelName() string {
	return "vLLM-SR"
}
