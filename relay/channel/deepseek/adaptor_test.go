package deepseek

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

func TestGetRequestURLForResponses(t *testing.T) {
	adaptor := &Adaptor{}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://api.deepseek.com"},
		RelayFormat: types.RelayFormatOpenAI,
		RelayMode:   constant.RelayModeResponses,
	}

	url, err := adaptor.GetRequestURL(info)

	require.NoError(t, err)
	require.Equal(t, "https://api.deepseek.com/responses", url)
}

func TestConvertOpenAIResponsesRequestAppliesDeepSeekV4ThinkingSuffix(t *testing.T) {
	tests := []struct {
		name           string
		model          string
		expectedEffort string
	}{
		{name: "max", model: "deepseek-v4-pro-max", expectedEffort: "max"},
		{name: "disabled", model: "deepseek-v4-pro-none", expectedEffort: "none"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{},
			}
			converted, err := (&Adaptor{}).ConvertOpenAIResponsesRequest(nil, info, dto.OpenAIResponsesRequest{
				Model: tt.model,
			})

			require.NoError(t, err)
			request, ok := converted.(dto.OpenAIResponsesRequest)
			require.True(t, ok)
			require.Equal(t, "deepseek-v4-pro", request.Model)
			require.NotNil(t, request.Reasoning)
			require.Equal(t, tt.expectedEffort, request.Reasoning.Effort)
			require.Equal(t, "deepseek-v4-pro", info.UpstreamModelName)
			require.Equal(t, tt.expectedEffort, info.ReasoningEffort)
		})
	}
}

func TestConvertOpenAIResponsesRequestUsesMappedUpstreamModel(t *testing.T) {
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "deepseek-v4-flash-max",
		},
	}
	converted, err := (&Adaptor{}).ConvertOpenAIResponsesRequest(nil, info, dto.OpenAIResponsesRequest{
		Model: "mapped-client-name",
	})

	require.NoError(t, err)
	request, ok := converted.(dto.OpenAIResponsesRequest)
	require.True(t, ok)
	require.Equal(t, "deepseek-v4-flash", request.Model)
	require.NotNil(t, request.Reasoning)
	require.Equal(t, "max", request.Reasoning.Effort)
	require.Equal(t, "deepseek-v4-flash", info.UpstreamModelName)
	require.Equal(t, "max", info.ReasoningEffort)
}
