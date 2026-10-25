package service

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/stretchr/testify/assert"
)

// LOCAL-ADAPT (vllm-sr): the chat→responses upgrade policy must never route
// vllm-sr chat requests through the Responses converter, even when an admin
// enables the policy globally or names channel type 64 explicitly.
func TestShouldChatCompletionsUseResponsesPolicyExemptsVLLMSR(t *testing.T) {
	for _, tt := range []struct {
		name        string
		policy      model_setting.ChatCompletionsToResponsesPolicy
		channelType int
		model       string
		expected    bool
	}{
		{
			name: "policy disabled leaves everyone alone",
			policy: model_setting.ChatCompletionsToResponsesPolicy{
				Enabled:       false,
				AllChannels:   true,
				ModelPatterns: []string{"d3-.*"},
			},
			channelType: constant.ChannelTypeVLLMSR,
			model:       "d3-turbo",
			expected:    false,
		},
		{
			name: "global all-channels policy skips vllm-sr",
			policy: model_setting.ChatCompletionsToResponsesPolicy{
				Enabled:       true,
				AllChannels:   true,
				ModelPatterns: []string{"d3-.*"},
			},
			channelType: constant.ChannelTypeVLLMSR,
			model:       "d3-turbo",
			expected:    false,
		},
		{
			name: "explicit vllm-sr channel type still skipped",
			policy: model_setting.ChatCompletionsToResponsesPolicy{
				Enabled:       true,
				ChannelTypes:  []int{constant.ChannelTypeVLLMSR},
				ModelPatterns: []string{".*"},
			},
			channelType: constant.ChannelTypeVLLMSR,
			model:       "d3",
			expected:    false,
		},
		{
			name: "other channels keep converting",
			policy: model_setting.ChatCompletionsToResponsesPolicy{
				Enabled:       true,
				AllChannels:   true,
				ModelPatterns: []string{"gpt-5.*"},
			},
			channelType: constant.ChannelTypeOpenAI,
			model:       "gpt-5.2",
			expected:    true,
		},
		{
			name: "pattern mismatch does not convert",
			policy: model_setting.ChatCompletionsToResponsesPolicy{
				Enabled:       true,
				AllChannels:   true,
				ModelPatterns: []string{"gpt-5.*"},
			},
			channelType: constant.ChannelTypeOpenAI,
			model:       "gpt-4.1",
			expected:    false,
		},
		{
			name: "channel id list does not hit vllm-sr",
			policy: model_setting.ChatCompletionsToResponsesPolicy{
				Enabled:       true,
				ChannelIDs:    []int{7},
				ModelPatterns: []string{".*"},
			},
			channelType: constant.ChannelTypeVLLMSR,
			model:       "d3-turbo",
			expected:    false,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result := ShouldChatCompletionsUseResponsesPolicy(tt.policy, 0, tt.channelType, tt.model)
			assert.Equal(t, tt.expected, result)
		})
	}
}
