package gemini

import (
	"encoding/json"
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

// Image input types Gemini documents. Anything else is refused here, where the
// reason can be named, instead of coming back as a vague upstream error.
var geminiInputImageTypes = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/jpg":  true,
	"image/webp": true,
	"image/heic": true,
	"image/heif": true,
}

// isEmptyJSON treats null, "", [] and {} as an absent field: clients that
// serialise every field of a struct send them on plain text requests.
func isEmptyJSON(raw json.RawMessage) bool {
	switch strings.TrimSpace(string(raw)) {
	case "", "null", `""`, "[]", "{}":
		return true
	}
	return false
}

// inputImageRefs reads the shapes clients use for input images: a string, an
// object, or an array of either. A string is an http(s) URL, a data URI or
// bare base64; an object names one of them as image_url, url or b64_json.
func inputImageRefs(raw json.RawMessage) ([]string, error) {
	if isEmptyJSON(raw) {
		return nil, nil
	}
	invalid := badImageRequest("image must be a URL, a data URI, base64 data, or an array of them")
	var value any
	if err := common.Unmarshal(raw, &value); err != nil {
		return nil, invalid
	}
	var refs []string
	var collect func(v any) error
	collect = func(v any) error {
		switch item := v.(type) {
		case nil:
			return nil
		case string:
			if item = strings.TrimSpace(item); item != "" {
				refs = append(refs, item)
			}
			return nil
		case []any:
			for _, element := range item {
				if err := collect(element); err != nil {
					return err
				}
			}
			return nil
		case map[string]any:
			if _, ok := item["file_id"]; ok {
				return badImageRequest("file_id is not supported for input images; send a URL or base64 data")
			}
			for _, key := range []string{"image_url", "url", "b64_json"} {
				if nested, ok := item[key]; ok {
					return collect(nested)
				}
			}
		}
		return invalid
	}
	if err := collect(value); err != nil {
		return nil, err
	}
	return refs, nil
}

func inputImageParts(c *gin.Context, request dto.ImageRequest) ([]dto.GeminiPart, error) {
	var parts []dto.GeminiPart
	for _, raw := range []json.RawMessage{request.Image, request.Images} {
		refs, err := inputImageRefs(raw)
		if err != nil {
			return nil, err
		}
		for _, ref := range refs {
			position := len(parts) + 1
			data, mimeType, err := service.GetBase64Data(c, types.NewFileSourceFromData(ref, ""), "loading input image for Gemini")
			if err != nil {
				return nil, badImageRequest(fmt.Sprintf("input image %d could not be read: %s", position, err.Error()))
			}
			if !geminiInputImageTypes[strings.ToLower(mimeType)] {
				return nil, badImageRequest(fmt.Sprintf("input image %d is not a supported image (type %q); use PNG, JPEG, WebP or HEIC", position, mimeType))
			}
			parts = append(parts, dto.GeminiPart{InlineData: &dto.GeminiInlineData{MimeType: mimeType, Data: data}})
		}
	}
	return parts, nil
}

func convertImageRequestToGenerateContent(c *gin.Context, request dto.ImageRequest) (*dto.GeminiChatRequest, error) {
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
	if !isEmptyJSON(request.Mask) {
		return nil, badImageRequest("mask is not supported for this model; describe the area to change in the prompt")
	}
	parts := []dto.GeminiPart{{Text: request.Prompt}}
	imageParts, err := inputImageParts(c, request)
	if err != nil {
		return nil, err
	}
	parts = append(parts, imageParts...)

	geminiRequest := &dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{
			{
				Role:  "user",
				Parts: parts,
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
