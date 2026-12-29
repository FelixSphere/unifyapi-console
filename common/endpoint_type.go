package common

import "github.com/QuantumNous/new-api/constant"

// GetEndpointTypesByChannelType 获取渠道最优先端点类型（所有的渠道都支持 OpenAI 端点）
func GetEndpointTypesByChannelType(channelType int, modelName string) []constant.EndpointType {
	var endpointTypes []constant.EndpointType
	switch channelType {
	case constant.ChannelTypeJina:
		endpointTypes = []constant.EndpointType{constant.EndpointTypeJinaRerank}
	//case constant.ChannelTypeMidjourney, constant.ChannelTypeMidjourneyPlus:
	//	endpointTypes = []constant.EndpointType{constant.EndpointTypeMidjourney}
	//case constant.ChannelTypeSunoAPI:
	//	endpointTypes = []constant.EndpointType{constant.EndpointTypeSuno}
	//case constant.ChannelTypeKling:
	//	endpointTypes = []constant.EndpointType{constant.EndpointTypeKling}
	//case constant.ChannelTypeJimeng:
	//	endpointTypes = []constant.EndpointType{constant.EndpointTypeJimeng}
	case constant.ChannelTypeAws:
		fallthrough
	case constant.ChannelTypeAnthropic:
		endpointTypes = []constant.EndpointType{constant.EndpointTypeAnthropic, constant.EndpointTypeOpenAI}
	case constant.ChannelTypeVertexAi:
		fallthrough
	case constant.ChannelTypeGemini:
		endpointTypes = []constant.EndpointType{constant.EndpointTypeGemini, constant.EndpointTypeOpenAI}
	case constant.ChannelTypeOpenRouter: // OpenRouter 只支持 OpenAI 端点
		endpointTypes = []constant.EndpointType{constant.EndpointTypeOpenAI}
	case constant.ChannelTypeXai:
		endpointTypes = []constant.EndpointType{constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse}
	case constant.ChannelTypeSora:
		endpointTypes = []constant.EndpointType{constant.EndpointTypeOpenAIVideo}
	case constant.ChannelTypeTypeSafe: // TypeSafe 只服务 System One 端点，没有 chat
		endpointTypes = []constant.EndpointType{constant.EndpointTypeSystemOne}
	case constant.ChannelTypeSub2API, constant.ChannelTypeNewAPI:
		endpointTypes = []constant.EndpointType{
			constant.EndpointTypeOpenAI,
			constant.EndpointTypeOpenAIResponse,
			constant.EndpointTypeOpenAIResponseCompact,
			constant.EndpointTypeAnthropic,
			constant.EndpointTypeGemini,
			constant.EndpointTypeOpenAIAlphaSearch,
		}
	case constant.ChannelTypeCodex:
		endpointTypes = []constant.EndpointType{
			constant.EndpointTypeOpenAIResponse,
			constant.EndpointTypeOpenAIResponseCompact,
			constant.EndpointTypeOpenAIAlphaSearch,
		}
	default:
		if IsOpenAIResponseOnlyModel(modelName) {
			endpointTypes = []constant.EndpointType{constant.EndpointTypeOpenAIResponse}
		} else {
			endpointTypes = []constant.EndpointType{constant.EndpointTypeOpenAI}
		}
	}
	if IsImageGenerationModel(modelName) {
		// add to first
		endpointTypes = append([]constant.EndpointType{constant.EndpointTypeImageGeneration}, endpointTypes...)
	}
	// UNIFYAPI-FORK: same reason as the video branch below. Metadata only.
	if IsImageOnlyModel(modelName) {
		endpointTypes = []constant.EndpointType{constant.EndpointTypeImageGeneration}
	}
	// UNIFYAPI-FORK: a video-generation model has no chat endpoint, so replace
	// the list rather than prepending to it the way the image branch above
	// does. Same defect #204 fixed for TypeSafe, reached through the model
	// instead of the channel type: GET /api/pricing told every customer that
	// MiniMax-H3 and seedance-2.5 support `["openai"]`, so a benchmark and a
	// customer both called chat/completions and got a 400 -- for MiniMax-H3
	// from OpenRouter ("is a video generation model"), for seedance-2.5 from
	// the supplier's own instance.
	//
	// Both models work, and were verified working on 2026-09-25 through
	// POST /v1/videos in production: an unknown model name is rejected there
	// with model_not_found BEFORE the seconds check, so reaching
	// invalid_seconds proves the name resolved to a routable video channel.
	// Channel type 20 has a task adaptor (taskopenrouter), so this claim is
	// one we can actually serve.
	//
	// Metadata only, like #204: nothing on the relay path reads it.
	if IsVideoGenerationModel(modelName) {
		endpointTypes = []constant.EndpointType{constant.EndpointTypeOpenAIVideo}
	}
	return endpointTypes
}
