package gemini

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// A 1x1 PNG, bare and as a data URI, and a data URI of another type.
const (
	inputPNG     = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	inputPNGURI  = "data:image/png;base64," + inputPNG
	inputWebpURI = "data:image/webp;base64,UklGRg=="
)

func TestGeminiImagesEndpointSendsInputImages(t *testing.T) {
	cases := []struct {
		name          string
		image, images string
		mimeTypes     []string
	}{
		{name: "data uri", image: `"` + inputPNGURI + `"`, mimeTypes: []string{"image/png"}},
		{name: "bare base64", image: `"` + inputPNG + `"`, mimeTypes: []string{"image/png"}},
		{name: "array keeps its order", image: `["` + inputPNGURI + `","` + inputWebpURI + `"]`, mimeTypes: []string{"image/png", "image/webp"}},
		{name: "image_url string", images: `[{"image_url":"` + inputPNGURI + `"}]`, mimeTypes: []string{"image/png"}},
		{name: "image_url object", images: `[{"type":"image_url","image_url":{"url":"` + inputPNGURI + `"}}]`, mimeTypes: []string{"image/png"}},
		{name: "b64_json object", image: `{"b64_json":"` + inputPNG + `"}`, mimeTypes: []string{"image/png"}},
		{name: "image then images", image: `"` + inputWebpURI + `"`, images: `["` + inputPNGURI + `"]`, mimeTypes: []string{"image/webp", "image/png"}},
	}
	for _, tc := range cases {
		body := convertImageForModel(t, "gemini-nano-banana-3", dto.ImageRequest{
			Prompt: "make it night",
			Image:  json.RawMessage(tc.image),
			Images: json.RawMessage(tc.images),
		})
		parts := gjson.GetBytes(body, "contents.0.parts").Array()
		require.Len(t, parts, len(tc.mimeTypes)+1, tc.name)
		assert.Equal(t, "make it night", parts[0].Get("text").String(), tc.name)
		for i, mimeType := range tc.mimeTypes {
			assert.Equal(t, mimeType, parts[i+1].Get("inlineData.mimeType").String(), tc.name)
			assert.NotContains(t, parts[i+1].Get("inlineData.data").String(), "data:", tc.name)
			assert.NotEmpty(t, parts[i+1].Get("inlineData.data").String(), tc.name)
		}
	}
}

func TestGeminiImagesEndpointTreatsEmptyImageFieldsAsText(t *testing.T) {
	for _, empty := range []string{`null`, `""`, `[]`, `{}`, ` null `, `[""]`} {
		body := convertImageForModel(t, "gemini-3.1-flash-image", dto.ImageRequest{
			Prompt: "p",
			Image:  json.RawMessage(empty),
			Images: json.RawMessage(empty),
		})
		assert.Len(t, gjson.GetBytes(body, "contents.0.parts").Array(), 1, "image %s", empty)
	}
}

func TestGeminiImagesEndpointNamesTheBadInputImage(t *testing.T) {
	cases := map[string]string{
		`"not an image"`:                     "input image 1 could not be read",
		`["` + inputPNGURI + `","%%%"]`:      "input image 2 could not be read",
		`"data:application/pdf;base64,JVBE"`: `type "application/pdf"`,
		`[{"file_id":"file-1"}]`:             "file_id is not supported",
		`[{"something":"else"}]`:             "image must be a URL",
		`42`:                                 "image must be a URL",
	}
	for image, message := range cases {
		c, _ := imageTestContext()
		_, err := (&Adaptor{}).ConvertImageRequest(c, imageRelayInfo(constant.RelayModeImagesGenerations, "gemini-nano-banana-3"), dto.ImageRequest{
			Prompt: "p",
			Image:  json.RawMessage(image),
		})
		require.ErrorContains(t, err, message, image)
		apiErr := types.NewError(err, types.ErrorCodeConvertRequestFailed)
		assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode, image)
		assert.True(t, types.IsSkipRetryError(apiErr), image)
	}
}
