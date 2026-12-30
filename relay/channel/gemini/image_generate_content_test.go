package gemini

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func imageRelayInfo(relayMode int, model string) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		RelayMode:       relayMode,
		RelayFormat:     types.RelayFormatOpenAIImage,
		OriginModelName: model,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: model,
			ChannelBaseUrl:    "https://upstream.example",
		},
	}
}

func imageTestContext() (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	return c, recorder
}

func convertImageForModel(t *testing.T, model string, request dto.ImageRequest) []byte {
	t.Helper()
	c, _ := imageTestContext()
	converted, err := (&Adaptor{}).ConvertImageRequest(c, imageRelayInfo(constant.RelayModeImagesGenerations, model), request)
	require.NoError(t, err)
	body, err := common.Marshal(converted)
	require.NoError(t, err)
	return body
}

func TestConvertImageRequestGeminiImageModelUsesGenerateContent(t *testing.T) {
	body := convertImageForModel(t, "gemini-nano-banana-3", dto.ImageRequest{
		Model:  "gemini-nano-banana-3",
		Prompt: "a lighthouse at dusk",
		N:      common.GetPointer(uint(1)),
		Size:   "1792x1024",
	})

	assert.Equal(t, "user", gjson.GetBytes(body, "contents.0.role").String())
	assert.Equal(t, "a lighthouse at dusk", gjson.GetBytes(body, "contents.0.parts.0.text").String())
	assert.Equal(t, `["TEXT","IMAGE"]`, gjson.GetBytes(body, "generationConfig.responseModalities").Raw)
	assert.Equal(t, "16:9", gjson.GetBytes(body, "generationConfig.imageConfig.aspectRatio").String())
	assert.False(t, gjson.GetBytes(body, "generationConfig.imageConfig.imageSize").Exists())
	assert.False(t, gjson.GetBytes(body, "generationConfig.maxOutputTokens").Exists())
	assert.False(t, gjson.GetBytes(body, "generationConfig.candidateCount").Exists())
	assert.False(t, gjson.GetBytes(body, "instances").Exists())
	assert.False(t, gjson.GetBytes(body, "parameters").Exists())
}

func TestConvertImageRequestGeminiImageModelSizeAndQuality(t *testing.T) {
	cases := []struct {
		size, quality, aspectRatio, imageSize string
	}{
		{size: "21:9", aspectRatio: "21:9"},
		{size: " 4:5 ", aspectRatio: "4:5"},
		{size: "1024x1024", aspectRatio: "1:1"},
		{size: "1024x1536", aspectRatio: "2:3"},
		{size: "1024x1792", quality: "hd", aspectRatio: "9:16", imageSize: "2K"},
		{quality: "4K", imageSize: "4K"},
		{quality: "standard"},
		{size: "800x600"},
	}
	for _, tc := range cases {
		body := convertImageForModel(t, "gemini-3-pro-image", dto.ImageRequest{
			Prompt:  "p",
			Size:    tc.size,
			Quality: tc.quality,
		})
		assert.Equal(t, tc.aspectRatio, gjson.GetBytes(body, "generationConfig.imageConfig.aspectRatio").String(), "size %q", tc.size)
		assert.Equal(t, tc.imageSize, gjson.GetBytes(body, "generationConfig.imageConfig.imageSize").String(), "quality %q", tc.quality)
	}
}

func TestConvertImageRequestGeminiImageModelRejectsWhatItCannotServe(t *testing.T) {
	cases := map[string]dto.ImageRequest{
		"n>1":    {Prompt: "p", N: common.GetPointer(uint(2))},
		"stream": {Prompt: "p", Stream: common.GetPointer(true)},
		"mask":   {Prompt: "p", Image: []byte(`"` + inputPNG + `"`), Mask: []byte(`"` + inputPNG + `"`)},
		"prompt": {Prompt: "  "},
	}
	for name, request := range cases {
		c, _ := imageTestContext()
		_, err := (&Adaptor{}).ConvertImageRequest(c, imageRelayInfo(constant.RelayModeImagesGenerations, "gemini-3.1-flash-image"), request)
		require.Error(t, err, name)
		apiErr := types.NewError(err, types.ErrorCodeConvertRequestFailed)
		assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode, name)
	}
}

func TestConvertImageRequestGeminiImageModelParamOverrideApplies(t *testing.T) {
	body := convertImageForModel(t, "gemini-nano-banana-3", dto.ImageRequest{Prompt: "p", Size: "1:1"})
	override := map[string]interface{}{
		"operations": []interface{}{
			map[string]interface{}{"path": "generationConfig.maxOutputTokens", "mode": "delete"},
			map[string]interface{}{"path": "generationConfig.temperature", "mode": "set", "value": 0.5},
		},
	}
	out, err := relaycommon.ApplyParamOverride(body, override, nil)
	require.NoError(t, err)
	assert.False(t, gjson.GetBytes(out, "generationConfig.maxOutputTokens").Exists())
	assert.Equal(t, 0.5, gjson.GetBytes(out, "generationConfig.temperature").Float())
	assert.Equal(t, "1:1", gjson.GetBytes(out, "generationConfig.imageConfig.aspectRatio").String())
}

func TestGetRequestURLGeminiImageModelOnImagesEndpoint(t *testing.T) {
	url, err := (&Adaptor{}).GetRequestURL(imageRelayInfo(constant.RelayModeImagesGenerations, "gemini-nano-banana-3"))
	require.NoError(t, err)
	assert.Regexp(t, `/models/gemini-nano-banana-3:generateContent$`, url)

	url, err = (&Adaptor{}).GetRequestURL(imageRelayInfo(constant.RelayModeImagesGenerations, "imagen-4.0-generate-001"))
	require.NoError(t, err)
	assert.Regexp(t, `/models/imagen-4.0-generate-001:predict$`, url)
}

func TestConvertImageRequestImagenUnchanged(t *testing.T) {
	cases := []struct {
		size, aspectRatio string
	}{
		{"", "1:1"},
		{"512x512", "1:1"},
		{"1536x1024", "3:2"},
		{"1024x1536", "2:3"},
		{"1024x1792", "9:16"},
		{"1792x1024", "16:9"},
		{"3:4", "3:4"},
		{"800x600", "1:1"},
	}
	for _, tc := range cases {
		c, _ := imageTestContext()
		converted, err := (&Adaptor{}).ConvertImageRequest(c, imageRelayInfo(constant.RelayModeImagesGenerations, "imagen-4.0-generate-001"), dto.ImageRequest{
			Prompt:  "p",
			N:       common.GetPointer(uint(3)),
			Size:    tc.size,
			Quality: "hd",
		})
		require.NoError(t, err)
		assert.Equal(t, dto.GeminiImageRequest{
			Instances: []dto.GeminiImageInstance{{Prompt: "p"}},
			Parameters: dto.GeminiImageParameters{
				SampleCount:      3,
				AspectRatio:      tc.aspectRatio,
				PersonGeneration: "allow_adult",
				ImageSize:        "2K",
			},
		}, converted, "size %q", tc.size)
	}
}

func TestConvertImageRequestNonImagenEditStillRefused(t *testing.T) {
	c, _ := imageTestContext()
	_, err := (&Adaptor{}).ConvertImageRequest(c, imageRelayInfo(constant.RelayModeImagesEdits, "gemini-nano-banana-3"), dto.ImageRequest{Prompt: "p"})
	require.Error(t, err)
}

func generateContentImageResponseBody(t *testing.T) []byte {
	t.Helper()
	stop := "STOP"
	body, err := common.Marshal(dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			FinishReason: &stop,
			Content: dto.GeminiChatContent{
				Role: "model",
				Parts: []dto.GeminiPart{
					{Text: "thinking about composition", Thought: true},
					{Thought: true, InlineData: &dto.GeminiInlineData{MimeType: "image/png", Data: "ZHJhZnQ="}},
					{Text: "Here is your lighthouse."},
					{InlineData: &dto.GeminiInlineData{MimeType: "image/png", Data: "ZmluYWw="}},
				},
			},
		}},
		UsageMetadata: dto.GeminiUsageMetadata{
			PromptTokenCount:     12,
			CandidatesTokenCount: 1300,
			ThoughtsTokenCount:   200,
			TotalTokenCount:      1512,
			CandidatesTokensDetails: []dto.GeminiPromptTokensDetails{
				{Modality: "TEXT", TokenCount: 10},
				{Modality: "IMAGE", TokenCount: 1290},
			},
		},
	})
	require.NoError(t, err)
	return body
}

func TestDoResponseGeminiImageModelReturnsOpenAIImages(t *testing.T) {
	body := generateContentImageResponseBody(t)
	info := imageRelayInfo(constant.RelayModeImagesGenerations, "gemini-nano-banana-3")

	c, recorder := imageTestContext()
	usage, apiErr := (&Adaptor{}).DoResponse(c, &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}, info)
	require.Nil(t, apiErr)

	assert.Equal(t, http.StatusOK, recorder.Code)
	out := recorder.Body.Bytes()
	assert.Equal(t, int64(1), gjson.GetBytes(out, "data.#").Int())
	assert.Equal(t, "ZmluYWw=", gjson.GetBytes(out, "data.0.b64_json").String())
	assert.Empty(t, gjson.GetBytes(out, "data.0.revised_prompt").String())
	assert.Greater(t, gjson.GetBytes(out, "created").Int(), int64(0))

	chatC, _ := imageTestContext()
	chatInfo := imageRelayInfo(constant.RelayModeChatCompletions, "gemini-nano-banana-3")
	chatInfo.RelayFormat = types.RelayFormatOpenAI
	chatUsage, chatErr := GeminiChatHandler(chatC, chatInfo, &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))})
	require.Nil(t, chatErr)

	imageUsage, ok := usage.(*dto.Usage)
	require.True(t, ok)
	assert.Equal(t, chatUsage, imageUsage, "an image must be billed the same through images/generations as through chat")
	assert.Equal(t, 12, imageUsage.PromptTokens)
	assert.Equal(t, 1500, imageUsage.CompletionTokens)
}

func TestDoResponseGeminiImageModelWithoutImageIsAnError(t *testing.T) {
	finish := "IMAGE_SAFETY"
	body, err := common.Marshal(dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			FinishReason: &finish,
			Content:      dto.GeminiChatContent{Role: "model", Parts: []dto.GeminiPart{{Text: "I can't draw that."}}},
		}},
		UsageMetadata: dto.GeminiUsageMetadata{PromptTokenCount: 5, CandidatesTokenCount: 6, TotalTokenCount: 11},
	})
	require.NoError(t, err)

	c, _ := imageTestContext()
	usage, apiErr := (&Adaptor{}).DoResponse(c, &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}, imageRelayInfo(constant.RelayModeImagesGenerations, "gemini-3-pro-image"))
	require.NotNil(t, apiErr)
	assert.Nil(t, usage)
	assert.Contains(t, apiErr.Error(), "IMAGE_SAFETY")
}
