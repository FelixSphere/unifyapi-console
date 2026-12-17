package vertex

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

func TestVertexGeminiImageModelOnImagesEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)

	info := &relaycommon.RelayInfo{
		RelayMode:       constant.RelayModeImagesGenerations,
		RelayFormat:     types.RelayFormatOpenAIImage,
		OriginModelName: "gemini-3-pro-image",
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gemini-3-pro-image"},
	}
	adaptor := &Adaptor{}
	adaptor.Init(info)

	converted, err := adaptor.ConvertImageRequest(c, info, dto.ImageRequest{Prompt: "a fox", Size: "16:9"})
	require.NoError(t, err)
	body, err := common.Marshal(converted)
	require.NoError(t, err)
	assert.Equal(t, "a fox", gjson.GetBytes(body, "contents.0.parts.0.text").String())
	assert.Equal(t, "16:9", gjson.GetBytes(body, "generationConfig.imageConfig.aspectRatio").String())

	responseBody, err := common.Marshal(dto.GeminiChatResponse{
		Candidates: []dto.GeminiChatCandidate{{
			Content: dto.GeminiChatContent{Role: "model", Parts: []dto.GeminiPart{
				{InlineData: &dto.GeminiInlineData{MimeType: "image/png", Data: "Zm94"}},
			}},
		}},
		UsageMetadata: dto.GeminiUsageMetadata{PromptTokenCount: 4, CandidatesTokenCount: 1120, TotalTokenCount: 1124},
	})
	require.NoError(t, err)

	usage, apiErr := adaptor.DoResponse(c, &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(responseBody))}, info)
	require.Nil(t, apiErr)
	assert.Equal(t, "Zm94", gjson.GetBytes(recorder.Body.Bytes(), "data.0.b64_json").String())
	require.IsType(t, &dto.Usage{}, usage)
	assert.Equal(t, 1120, usage.(*dto.Usage).CompletionTokens)
}
