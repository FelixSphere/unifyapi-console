/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package doubao

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

// BytePlus charges Seedance 2.x by the token:
//
//	(input video seconds + output seconds) x width x height x 24 fps / 1024
//
// at a rate that depends on the resolution and on whether a video was sent.
// The catalogue sells 2.5 and 2.6 by the second, and that second is the 720p
// 16:9 one without video input. So a finished task is charged its real tokens
// converted to such seconds, and the reservation is the same formula applied to
// the request. The 2.0 family is sold by the token, at the catalogue price times
// the list rate of the requested resolution over the 480p/720p one.
const (
	tokensPer720pSecond = 1280 * 720 * 24 / 1024

	// ModelPriceHelperPerCall pre-charges a token-priced task as this many
	// tokens; the reservation ratios scale it to the requested video.
	tokensPerDefaultPreCharge = 250000

	// Longest output, and separately the longest total reference video, that
	// the upstream accepts. They stand in for lengths a request cannot tell:
	// duration -1 (also the 2.5/2.6 default) and the input video's own length.
	seedance25MaxSeconds = 30
	seedance20MaxSeconds = 15

	family20 = "seedance-2.0"

	// rateRatio20 is the reservation ratio that carries the requested
	// resolution's token rate to the settlement of a 2.0 task.
	rateRatio20 = "resolution_rate"
)

// seedanceFamily returns the videoPriceTable key of a per-second Seedance
// model, family20 for the token-priced 2.0 names in the catalogue, or "".
func seedanceFamily(name string) string {
	switch name {
	case "seedance-2.0", "seedance2.0-pro", "seedance-2.0-fast", "seedance-2.0-mini":
		return family20
	case "seedance-2.5", "seedance-2.5-flash", "seedance-2.6", "seedance-2.6-flash":
		return name
	}
	id := strings.TrimPrefix(strings.TrimPrefix(name, "doubao-"), "dreamina-")
	switch {
	case id == name:
		return ""
	case strings.HasPrefix(id, "seedance-2-6-flash"):
		return "seedance-2.6-flash"
	case strings.HasPrefix(id, "seedance-2-6"):
		return "seedance-2.6"
	case strings.HasPrefix(id, "seedance-2-5-flash"):
		return "seedance-2.5-flash"
	case strings.HasPrefix(id, "seedance-2-5"):
		return "seedance-2.5"
	}
	return ""
}

func isPerSecondSeedance(family string) bool {
	return family != "" && family != family20
}

// seedanceNativeFields are the ModelArk request fields a caller may send at the
// top level. The FlatKey channel accepts the same ones, so one public request
// means the same video on either channel.
var seedanceNativeFields = []string{"content", "resolution", "ratio", "generate_audio", "camera_fixed", "return_last_frame", "seed", "frames", "watermark", "draft", "omni_reference_task_type", "output_format"}

// liftSeedanceNativeFields moves those fields, and a resolution given as size,
// into the metadata that both the estimate and the upstream body are built from.
func liftSeedanceNativeFields(c *gin.Context) error {
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return err
	}
	if seedanceFamily(req.Model) == "" {
		return nil
	}
	if req.Metadata == nil {
		req.Metadata = map[string]interface{}{}
	}
	if strings.HasPrefix(c.GetHeader("Content-Type"), "application/json") {
		var body map[string]interface{}
		if err := common.UnmarshalBodyReusable(c, &body); err != nil {
			return err
		}
		for _, key := range seedanceNativeFields {
			if value, ok := body[key]; ok && value != nil {
				req.Metadata[key] = value
			}
		}
	}
	if _, ok := req.Metadata["resolution"]; !ok {
		switch size := strings.ToLower(strings.TrimSpace(req.Size)); size {
		case "480p", "720p", "1080p", "4k":
			req.Metadata["resolution"] = size
		}
	}
	c.Set("task_request", req)
	return nil
}

// seedanceTokensPerSecond is the largest 480p shape and the 16:9 shape
// elsewhere; the other aspect ratios are within 1% of it.
func seedanceTokensPerSecond(resolution string) float64 {
	switch normalizeResolution(resolution) {
	case "480p":
		return 864 * 496 * 24 / 1024.0
	case "720p":
		return tokensPer720pSecond
	case "1080p":
		return 1920 * 1080 * 24 / 1024.0
	default:
		return 3840 * 2160 * 24 / 1024.0
	}
}

// normalizeResolution applies the upstream default, 720p for every 2.x model.
func normalizeResolution(resolution string) string {
	if resolution = strings.ToLower(strings.TrimSpace(resolution)); resolution != "" {
		return resolution
	}
	return "720p"
}

// seedanceTokenRate is the list price per million tokens. A resolution the
// model has no price for takes its dearest rate, never a cheaper guess.
func seedanceTokenRate(family, resolution string, hasVideo bool) float64 {
	prices := videoPriceTable[family]
	switch res := normalizeResolution(resolution); res {
	case "480p", "720p", "1080p", "4k":
		if rate, ok := prices[videoPriceKey{is480p: res == "480p", is1080p: res == "1080p", is4k: res == "4k", hasVideo: hasVideo}]; ok {
			return rate
		}
		if res == "480p" {
			return prices[videoPriceKey{hasVideo: hasVideo}]
		}
	}
	dearest := 0.0
	for key, rate := range prices {
		if key.hasVideo == hasVideo {
			dearest = max(dearest, rate)
		}
	}
	return dearest
}

// seedanceRatios prices one second of video against one catalogue second:
// resolution without video input, and what video input changes.
func seedanceRatios(family, resolution string, hasVideo bool) (resolutionRatio, videoRatio float64) {
	plain := seedanceTokenRate(family, resolution, false)
	resolutionRatio = seedanceTokensPerSecond(resolution) * plain / (tokensPer720pSecond * seedanceTokenRate(family, "720p", false))
	videoRatio = 1
	if hasVideo {
		videoRatio = seedanceTokenRate(family, resolution, true) / plain
	}
	return resolutionRatio, videoRatio
}

func seedanceReservation(family, name string, payload *requestPayload) map[string]float64 {
	hasVideo := lo.ContainsBy(payload.Content, func(item ContentItem) bool { return item.Type == "video_url" })
	seconds := 0.0
	if payload.Duration != nil && *payload.Duration > 0 {
		seconds = float64(*payload.Duration)
	}
	if family == family20 {
		return Seedance20Reservation(name, seconds, payload.Resolution, hasVideo)
	}
	if seconds == 0 {
		seconds = seedance25MaxSeconds
	}
	if hasVideo {
		seconds += seedance25MaxSeconds
	}

	resolutionRatio, videoRatio := seedanceRatios(family, payload.Resolution, hasVideo)
	out := map[string]float64{"seconds": seconds}
	if resolutionRatio != 1 {
		out["resolution"] = resolutionRatio
	}
	if hasVideo {
		out["video_input"] = videoRatio
	}
	return out
}

// IsSeedance20 reports whether name is one of the token-priced 2.0 names, on
// whichever channel serves it.
func IsSeedance20(name string) bool {
	return seedanceFamily(name) == family20
}

// seedance20RateRatio is BytePlus's list rate for the resolution over the
// 480p/720p rate the catalogue carries, without video input. Only 2.0 and
// 2.0-pro have rates of their own, 1080p being the dearest. They are not in
// videoPriceTable, where no variant of a token-priced model may exceed its base.
func seedance20RateRatio(name, resolution string) float64 {
	if name != "seedance-2.0" && name != "seedance2.0-pro" {
		return 1
	}
	switch normalizeResolution(resolution) {
	case "480p", "720p":
		return 1
	case "4k":
		return 4.0 / 7.0
	default:
		return 7.7 / 7.0
	}
}

// Seedance20Reservation turns the pre-charge of a token-priced task into the
// tokens of the requested video. A length of 0 is one the request does not
// tell. The rate of a resolution without its own is not a ratio, so that task
// settles at the catalogue price; an unknown resolution reserves the largest
// frame at the dearest rate and settles the same way.
func Seedance20Reservation(name string, seconds float64, resolution string, hasVideo bool) map[string]float64 {
	if !(seconds > 0) {
		seconds = seedance20MaxSeconds
	}
	if hasVideo {
		seconds += seedance20MaxSeconds
	}
	out := map[string]float64{
		"seconds":    seconds,
		"resolution": seedanceTokensPerSecond(resolution) / tokensPerDefaultPreCharge,
	}
	rate := seedance20RateRatio(name, resolution)
	switch normalizeResolution(resolution) {
	case "480p", "720p", "1080p", "4k":
		if rate != 1 {
			out[rateRatio20] = rate
		}
	default:
		out["resolution"] *= rate
	}
	return out
}

// Seedance20Quota is the final charge of a finished 2.0 task at the
// request-time price and the rate of the requested resolution, or 0 when the
// reservation has to stand. The service would settle these tokens too, but times
// all of the reservation's ratios; the others describe a length and a frame the
// tokens already contain.
func Seedance20Quota(bc *model.TaskBillingContext, tokens float64) int {
	if bc == nil || bc.PerCallBilling {
		return 0
	}
	rate := bc.OtherRatios[rateRatio20]
	if rate <= 0 {
		rate = 1
	}
	return settledQuota(tokens * bc.ModelRatio * rate * bc.GroupRatio)
}

func settledQuota(charge float64) int {
	if charge <= 0 {
		return 0
	}
	quota, err := common.QuotaRoundStrict(charge)
	if err != nil {
		common.SysError(err.Error())
		return 0
	}
	return quota
}

// AdjustBillingOnComplete settles a finished Seedance 2.x task on the tokens
// and the resolution the upstream reports, at the request-time price. Returning
// 0 leaves the reservation standing.
func (a *TaskAdaptor) AdjustBillingOnComplete(task *model.Task, result *relaycommon.TaskInfo) int {
	bc := task.PrivateData.BillingContext
	if bc == nil || result.Status != model.TaskStatusSuccess {
		return 0
	}
	var resTask responseTask
	if common.Unmarshal(task.Data, &resTask) != nil {
		return 0
	}
	tokens := float64(resTask.Usage.CompletionTokens)
	if tokens <= 0 {
		tokens = float64(resTask.Usage.TotalTokens)
	}

	family := seedanceFamily(lo.CoalesceOrEmpty(bc.OriginModelName, resTask.Model))
	switch {
	case family == family20:
		return Seedance20Quota(bc, tokens)
	case isPerSecondSeedance(family) && bc.PriceUnit == "second":
		return settledQuota(bc.ModelPrice * seedanceBilledSeconds(family, &resTask, tokens, bc.OtherRatios) * bc.GroupRatio * common.QuotaPerUnit)
	}
	return 0
}

// seedanceBilledSeconds converts a finished task to catalogue seconds, or 0
// when the upstream reported nothing that can be charged with confidence.
func seedanceBilledSeconds(family string, resTask *responseTask, tokens float64, reserved map[string]float64) float64 {
	hasVideo := reserved["video_input"] > 0
	if tokens > 0 && resTask.Resolution != "" {
		return tokens * seedanceTokenRate(family, resTask.Resolution, hasVideo) /
			(tokensPer720pSecond * seedanceTokenRate(family, "720p", false))
	}

	if resTask.Duration <= 0 || resTask.Duration > seedance25MaxSeconds {
		return 0
	}
	// Without tokens the input video's length is unknown, so a task that
	// reserved for one keeps that reservation.
	if hasVideo && reserved["seconds"] > 0 {
		return 0
	}
	units := float64(resTask.Duration)
	if hasVideo {
		units *= reserved["video_input"]
	}
	if resTask.Resolution != "" {
		resolutionRatio, _ := seedanceRatios(family, resTask.Resolution, false)
		units *= resolutionRatio
	} else if ratio := reserved["resolution"]; ratio > 0 {
		units *= ratio
	}
	return units
}
