package relay

// LOCAL-ONLY: this test pins the local gateway-to-gateway channel adaptors
// (New API / Sub2API), which are local product channels absent from upstream.

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNewAPIChannelAdaptorRegistration pins the producer→registry chain for
// the New API (gateway-to-gateway) channel: channel type maps to its dedicated
// API type, and GetAdaptor must return the New API adaptor for it.
func TestNewAPIChannelAdaptorRegistration(t *testing.T) {
	apiType, ok := common.ChannelType2APIType(constant.ChannelTypeNewAPI)
	require.True(t, ok)
	assert.Equal(t, constant.APITypeNewAPI, apiType)

	adaptor := GetAdaptor(apiType)
	require.NotNil(t, adaptor)
	assert.Equal(t, "newapi", adaptor.GetChannelName())
	assert.Empty(t, adaptor.GetModelList())
}

// TestSub2APIChannelAdaptorRegistration pins the producer→registry chain for
// the Sub2API (subscription gateway) channel: channel type maps to its
// dedicated API type, and GetAdaptor must return the Sub2API adaptor for it.
func TestSub2APIChannelAdaptorRegistration(t *testing.T) {
	apiType, ok := common.ChannelType2APIType(constant.ChannelTypeSub2API)
	require.True(t, ok)
	assert.Equal(t, constant.APITypeSub2API, apiType)

	adaptor := GetAdaptor(apiType)
	require.NotNil(t, adaptor)
	assert.Equal(t, "sub2api", adaptor.GetChannelName())
	assert.Empty(t, adaptor.GetModelList())
}
