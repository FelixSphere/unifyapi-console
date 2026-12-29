package common

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"

	"github.com/stretchr/testify/assert"
)

// The model page shows the first endpoint's sample, so an image model has to
// advertise the image endpoint, and only endpoints that answer.
func TestImageModelsAdvertiseTheImageEndpoint(t *testing.T) {
	image, gemini, openai := constant.EndpointTypeImageGeneration, constant.EndpointTypeGemini, constant.EndpointTypeOpenAI

	for _, model := range []string{"gemini-3.1-flash-image", "gemini-3.1-flash-lite-image", "gemini-3-pro-image", "gemini-nano-banana-3"} {
		for _, channelType := range []int{constant.ChannelTypeGemini, constant.ChannelTypeVertexAi} {
			assert.Equal(t, []constant.EndpointType{image, gemini, openai}, GetEndpointTypesByChannelType(channelType, model), model)
		}
		assert.Equal(t, []constant.EndpointType{image, openai}, GetEndpointTypesByChannelType(constant.ChannelTypeOpenAI, model), model)
	}

	for _, model := range []string{"gpt-image-2", "gpt-image-2.5-flare", "gpt-image-2.6-sunburst"} {
		assert.Equal(t, []constant.EndpointType{image}, GetEndpointTypesByChannelType(constant.ChannelTypeOpenAI, model),
			"%s answers only on the image endpoint", model)
	}
}

func TestTextModelsAreNotTakenForImageModels(t *testing.T) {
	for _, model := range []string{
		"gemini-3.8-flash", "gemini-3.5-flash", "gemini-4-carbon", "gemini-3.1-pro-preview", "gpt-6.3-astra", "gpt-5.6-sol",
		"claude-opus-5-5", "glm-5.3", "kimi-k3.1-pro", "qwen4-max", "minimax-m4", "deepseek-v4-pro",
	} {
		assert.False(t, IsImageGenerationModel(model), model)
	}
}
