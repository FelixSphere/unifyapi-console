package sora

import (
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

// FlatKey uses the OpenAI video lifecycle but Seedance's native content array.
// https://flatkey.ai/models/seedance-2.5
func isFlatkeySeedance(base, model string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return false
	}
	if !strings.EqualFold(u.Host, "router.flatkey.ai") && !strings.EqualFold(u.Host, "console.flatkey.ai") {
		return false
	}
	return strings.HasPrefix(model, "seedance-") || strings.HasPrefix(model, "doubao-seedance-") || strings.HasPrefix(model, "dreamina-seedance-")
}

func normalizeFlatkeySeedance(body map[string]interface{}, req relaycommon.TaskSubmitReq) {
	// Native fields can be supplied directly by API clients or through metadata
	// in the dashboard test. Never flatten arbitrary metadata into routing fields.
	for _, key := range []string{"content", "resolution", "ratio", "generate_audio", "camera_fixed", "return_last_frame", "seed", "frames", "watermark", "draft", "omni_reference_task_type", "output_format"} {
		if _, exists := body[key]; !exists {
			if value, ok := req.Metadata[key]; ok {
				body[key] = value
			}
		}
	}
	content, ok := body["content"].([]interface{})
	if !ok && body["content"] != nil {
		return
	} // Keep malformed native input for upstream validation.
	hasText := false
	for _, item := range content {
		if entry, ok := item.(map[string]interface{}); ok && entry["type"] == "text" {
			hasText = true
		}
	}
	if !hasText && strings.TrimSpace(req.Prompt) != "" {
		content = append(content, map[string]interface{}{"type": "text", "text": req.Prompt})
	}
	for _, image := range req.Images {
		content = append(content, map[string]interface{}{"type": "image_url", "image_url": map[string]interface{}{"url": image}})
	}
	body["content"] = content
	if _, exists := body["resolution"]; !exists {
		switch strings.ToLower(strings.TrimSpace(req.Size)) {
		case "480p", "720p", "1080p":
			body["resolution"] = strings.ToLower(strings.TrimSpace(req.Size))
		}
	}
	// Match the same seconds-before-duration precedence used by EstimateBilling.
	if req.Seconds != "" {
		if seconds, err := strconv.Atoi(req.Seconds); err == nil && seconds > 0 {
			body["duration"] = seconds
		}
	} else if req.Duration > 0 {
		body["duration"] = req.Duration
	}
	for _, key := range []string{"prompt", "images", "image", "input_reference", "metadata", "seconds"} {
		delete(body, key)
	}
	if _, exists := body["resolution"]; exists {
		delete(body, "size")
	}
}

// FlatKey bills Seedance per second at a price that depends on the output
// resolution. Measured on 2026-12-17 with 5 s seedance-2.5 videos: 480p
// 257000, 720p 577800, 1080p 1421550 quota at list (seedance-2.5-flash
// shows the same 480p/720p step). The catalogue price is
// the 720p second, so these are multipliers on it, rounded up so a request is
// never billed below what FlatKey charges for it. Audio and aspect ratio did
// not change the charge.
var flatkeySeedanceResolutionRatio = map[string]float64{
	"480p":  0.4448,
	"720p":  1,
	"1080p": 2.4603,
}

const (
	flatkeySeedanceDefaultResolution = "720p"
	flatkeySeedanceDefaultSeconds    = 5
	flatkeySeedanceMaxResolution     = 2.4603
)

// flatkeySeedanceBody is the JSON body exactly as it will be sent upstream, or
// nil when the request is not readable JSON.
func flatkeySeedanceBody(c *gin.Context, req relaycommon.TaskSubmitReq) map[string]interface{} {
	if !strings.HasPrefix(c.GetHeader("Content-Type"), "application/json") {
		return nil
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return nil
	}
	raw, err := storage.Bytes()
	if err != nil {
		return nil
	}
	var body map[string]interface{}
	if err := common.Unmarshal(raw, &body); err != nil {
		return nil
	}
	normalizeFlatkeySeedance(body, req)
	return body
}

// flatkeySeedanceBillingRatios reads resolution and duration from the sent
// body, so the estimate and FlatKey's charge are computed from the same fields.
func flatkeySeedanceBillingRatios(c *gin.Context, req relaycommon.TaskSubmitReq) map[string]float64 {
	body := flatkeySeedanceBody(c, req)
	if body == nil {
		return nil
	}

	resolution := flatkeySeedanceDefaultResolution
	if value, ok := body["resolution"].(string); ok && strings.TrimSpace(value) != "" {
		resolution = strings.ToLower(strings.TrimSpace(value))
	}
	ratio, known := flatkeySeedanceResolutionRatio[resolution]
	if !known {
		ratio = flatkeySeedanceMaxResolution
	}

	seconds := flatkeySeedanceDefaultSeconds
	switch value := body["duration"].(type) {
	case int:
		seconds = value
	case float64:
		seconds = int(math.Ceil(value))
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
			seconds = parsed
		}
	}

	return map[string]float64{
		"seconds":    float64(seconds),
		"resolution": ratio,
	}
}
