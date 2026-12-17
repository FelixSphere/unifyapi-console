package gemini

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"

	"github.com/gin-gonic/gin"
)

// UNIFYAPI: /v1/images/generations for Gemini image-output models
// (generateContent with an IMAGE response modality). Imagen keeps :predict.

func isImagenModel(modelName string) bool {
	return strings.HasPrefix(modelName, "imagen")
}

// IsGenerateContentImageRequest reports whether an images/generations request
// is served by generateContent rather than Imagen's :predict.
func IsGenerateContentImageRequest(info *relaycommon.RelayInfo) bool {
	return info != nil &&
		info.RelayMode == constant.RelayModeImagesGenerations &&
		!isImagenModel(info.UpstreamModelName)
}

func imageAspectRatioFromSize(size string) string {
	size = strings.TrimSpace(size)
	if strings.Contains(size, ":") {
		return size
	}
	switch size {
	case "256x256", "512x512", "1024x1024":
		return "1:1"
	case "1536x1024":
		return "3:2"
	case "1024x1536":
		return "2:3"
	case "1024x1792":
		return "9:16"
	case "1792x1024":
		return "16:9"
	}
	return ""
}

// Gemini image models accept imageSize "1K", "2K" and "4K"; any other
// quality is left to the upstream default rather than guessed.
func generateContentImageSizeFromQuality(quality string) string {
	switch strings.ToLower(strings.TrimSpace(quality)) {
	case "hd", "high", "2k":
		return "2K"
	case "1k":
		return "1K"
	case "4k":
		return "4K"
	}
	return ""
}

func badImageRequest(message string) error {
	return types.NewErrorWithStatusCode(errors.New(message), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
}

func convertImageRequestToGenerateContent(request dto.ImageRequest) (*dto.GeminiChatRequest, error) {
	if strings.TrimSpace(request.Prompt) == "" {
		return nil, badImageRequest("prompt is required")
	}
	// generateContent returns one image per call and candidateCount is not
	// documented for image output, so n > 1 is refused rather than served,
	// and billed, as a single image.
	if request.N != nil && *request.N > 1 {
		return nil, badImageRequest("n > 1 is not supported for this model; send one request per image")
	}
	if request.Stream != nil && *request.Stream {
		return nil, badImageRequest("stream is not supported for this model on /v1/images/generations")
	}
	if len(request.Image) > 0 || len(request.Images) > 0 {
		return nil, badImageRequest("input images are not supported on /v1/images/generations for this model; use /v1/chat/completions")
	}

	geminiRequest := &dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{
			{
				Role:  "user",
				Parts: []dto.GeminiPart{{Text: request.Prompt}},
			},
		},
		GenerationConfig: dto.GeminiChatGenerationConfig{
			ResponseModalities: []string{"TEXT", "IMAGE"},
		},
	}

	imageConfig := map[string]string{}
	if aspectRatio := imageAspectRatioFromSize(request.Size); aspectRatio != "" {
		imageConfig["aspectRatio"] = aspectRatio
	}
	if imageSize := generateContentImageSizeFromQuality(request.Quality); imageSize != "" {
		imageConfig["imageSize"] = imageSize
	}
	if len(imageConfig) > 0 {
		raw, err := common.Marshal(imageConfig)
		if err != nil {
			return nil, err
		}
		geminiRequest.GenerationConfig.ImageConfig = raw
	}

	for _, category := range SafetySettingList {
		geminiRequest.SafetySettings = append(geminiRequest.SafetySettings, dto.GeminiChatSafetySettings{
			Category:  category,
			Threshold: model_setting.GetGeminiSafetySetting(category),
		})
	}
	return geminiRequest, nil
}

// Thought parts carry interim drafts, not the answer, so they are not returned.
// The model's accompanying text is a caption, not a rewritten prompt, so it is
// not offered as revised_prompt.
func generateContentResponseToImageResponse(response *dto.GeminiChatResponse) *dto.ImageResponse {
	imageResponse := &dto.ImageResponse{
		Created: common.GetTimestamp(),
		Data:    []dto.ImageData{},
	}
	for _, candidate := range response.Candidates {
		for _, part := range candidate.Content.Parts {
			if part.Thought || part.InlineData == nil || part.InlineData.Data == "" {
				continue
			}
			if !strings.HasPrefix(part.InlineData.MimeType, "image/") {
				continue
			}
			imageResponse.Data = append(imageResponse.Data, dto.ImageData{B64Json: part.InlineData.Data})
		}
	}
	return imageResponse
}

func noImageError(response *dto.GeminiChatResponse) *types.NewAPIError {
	if response.PromptFeedback != nil && response.PromptFeedback.BlockReason != nil {
		return types.NewOpenAIError(
			errors.New("request blocked by Gemini API: "+*response.PromptFeedback.BlockReason),
			types.ErrorCodePromptBlocked,
			http.StatusBadRequest,
			types.ErrOptionWithSkipRetry(),
		)
	}
	reason := "unknown"
	for _, candidate := range response.Candidates {
		if candidate.FinishReason != nil && *candidate.FinishReason != "" {
			reason = *candidate.FinishReason
			break
		}
	}
	return types.NewOpenAIError(
		fmt.Errorf("no image returned by upstream (finishReason=%s)", reason),
		types.ErrorCodeEmptyResponse,
		http.StatusInternalServerError,
	)
}

// GeminiGenerateContentImageHandler answers an images/generations request
// from a generateContent response. Usage is built exactly as the chat path
// builds it, so an image costs the same through either endpoint.
func GeminiGenerateContentImageHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	service.CloseResponseBodyGracefully(resp)
	logger.LogDebug(c, "Gemini image response body: %d bytes", len(responseBody))

	var geminiResponse dto.GeminiChatResponse
	if err := common.Unmarshal(responseBody, &geminiResponse); err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	imageResponse := generateContentResponseToImageResponse(&geminiResponse)
	if len(imageResponse.Data) == 0 {
		return nil, noImageError(&geminiResponse)
	}

	usage := buildUsageFromGeminiResponse(c, info, &geminiResponse)

	jsonResponse, err := common.Marshal(imageResponse)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.WriteHeader(http.StatusOK)
	_, _ = c.Writer.Write(jsonResponse)
	return &usage, nil
}
