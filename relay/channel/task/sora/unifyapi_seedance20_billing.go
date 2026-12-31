/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package sora

import (
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
)

// seedance20Reservation reserves the tokens of the requested video. The
// per-second multipliers of flatkeySeedanceBillingRatios do not apply here:
// on a token price they multiply a fixed 250000-token pre-charge.
func seedance20Reservation(c *gin.Context, name string, req relaycommon.TaskSubmitReq) map[string]float64 {
	body := flatkeySeedanceBody(c, req)
	readable := body != nil
	if !readable {
		body = map[string]interface{}{}
		normalizeFlatkeySeedance(body, req)
	}

	resolution, isText := body["resolution"].(string)
	switch {
	case !isText && (body["resolution"] != nil || !readable):
		resolution = "unknown"
	case resolution == "" && strings.EqualFold(strings.TrimSpace(req.Size), "4k"):
		resolution = "4k"
	}

	seconds := 0.0
	switch value := body["duration"].(type) {
	case int:
		seconds = float64(value)
	case float64:
		seconds = value
	case string:
		seconds, _ = strconv.ParseFloat(strings.TrimSpace(value), 64)
	}

	hasVideo := false
	content, _ := body["content"].([]interface{})
	for _, item := range content {
		if entry, ok := item.(map[string]interface{}); ok && entry["type"] == "video_url" {
			hasVideo = true
		}
	}
	return doubao.Seedance20Reservation(name, min(seconds, relaycommon.MaxTaskDurationSeconds), resolution, hasVideo)
}

// AdjustBillingOnComplete settles a finished Seedance 2.0 task on the tokens
// the upstream reports. Without usage, and for every other model, it returns 0
// and the reservation stands. ParseTaskResult leaves TotalTokens empty on
// purpose: the service would multiply those tokens by the reservation's ratios.
func (a *TaskAdaptor) AdjustBillingOnComplete(task *model.Task, result *relaycommon.TaskInfo) int {
	bc := task.PrivateData.BillingContext
	if bc == nil || result.Status != model.TaskStatusSuccess || !doubao.IsSeedance20(bc.OriginModelName) {
		return 0
	}
	var finished struct {
		Usage struct {
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if common.Unmarshal(task.Data, &finished) != nil {
		return 0
	}
	tokens := finished.Usage.CompletionTokens
	if tokens <= 0 {
		tokens = finished.Usage.TotalTokens
	}
	return doubao.Seedance20Quota(bc, float64(tokens))
}
