package dto

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdvancedCustomIncomingPathVideosEndpointType(t *testing.T) {
	endpointType, ok := advancedCustomEndpointTypeFromIncomingPath("/v1/videos")
	require.True(t, ok)
	assert.Equal(t, types.EndpointTypeOpenAIVideo, endpointType)
}

func TestAdvancedCustomSupportedEndpointTypesForModelVideos(t *testing.T) {
	config := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/videos",
				UpstreamPath: "/v1/videos",
			},
		},
	}
	require.NoError(t, config.Validate())

	assert.Equal(t, []types.EndpointType{
		types.EndpointTypeOpenAIVideo,
	}, config.SupportedEndpointTypesForModel("sora-2"))
}

func TestAdvancedCustomSupportedEndpointTypesForModelVideosWithOtherRoutes(t *testing.T) {
	config := &AdvancedCustomConfig{
		Routes: []AdvancedCustomRoute{
			{
				IncomingPath: "/v1/chat/completions",
				UpstreamPath: "/v1/chat/completions",
				Models:       []string{"gpt-4o"},
			},
			{
				IncomingPath: "/v1/videos",
				UpstreamPath: "/v1/videos",
				Models:       []string{"sora-2"},
			},
			{
				IncomingPath: "/v1/videos",
				UpstreamPath: "/v1/videos",
				Models:       []string{"sora-2-pro"},
			},
		},
	}
	require.NoError(t, config.Validate())

	assert.Equal(t, []types.EndpointType{
		types.EndpointTypeOpenAIVideo,
	}, config.SupportedEndpointTypesForModel("sora-2"))
	assert.Equal(t, []types.EndpointType{
		types.EndpointTypeOpenAIVideo,
	}, config.SupportedEndpointTypesForModel("sora-2-pro"))
	assert.Equal(t, []types.EndpointType{
		types.EndpointTypeOpenAI,
	}, config.SupportedEndpointTypesForModel("gpt-4o"))
}
