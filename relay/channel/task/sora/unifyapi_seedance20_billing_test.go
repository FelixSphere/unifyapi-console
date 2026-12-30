/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package sora

// Rates and token counts are typed by hand (BytePlus list, 24 fps frames), never
// read from the catalogue or the billing code.

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func estimateSeedance20(t *testing.T, priceData types.PriceData, contentType, body string) map[string]float64 {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/videos", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", contentType)
	a := &TaskAdaptor{baseURL: "https://router.flatkey.ai"}
	info := &relaycommon.RelayInfo{
		TaskRelayInfo: &relaycommon.TaskRelayInfo{}, OriginModelName: "seedance-2.0-mini", PriceData: priceData,
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "seedance-2.0-mini"},
	}
	require.Nil(t, a.ValidateRequestAndSetAction(c, info))
	return a.EstimateBilling(c, info)
}

func TestFlatkeySeedance20ReservesTheTokensOfTheRequestedVideo(t *testing.T) {
	const video = `"content":[{"type":"video_url","role":"reference_video","video_url":{"url":"https://example.com/in.mp4"}}]`
	form := "--b\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\nseedance-2.0-mini\r\n--b\r\nContent-Disposition: form-data; name=\"prompt\"\r\n\r\nx\r\n--b\r\nContent-Disposition: form-data; name=\"resolution\"\r\n\r\n1080p\r\n--b--\r\n"
	for name, tc := range map[string]struct {
		contentType, body string
		tokens            float64
	}{
		"480p":                 {body: `{"prompt":"x","resolution":"480p","duration":5}`, tokens: 5 * 10044},
		"720p":                 {body: `{"prompt":"x","resolution":"720p","duration":5}`, tokens: 5 * 21600},
		"1080p":                {body: `{"prompt":"x","size":"1080p","seconds":"5"}`, tokens: 5 * 48600},
		"4k as size":           {body: `{"prompt":"x","size":"4K","seconds":"5"}`, tokens: 5 * 194400},
		"no resolution":        {body: `{"prompt":"x","duration":5}`, tokens: 5 * 21600},
		"no duration":          {body: `{"prompt":"x","resolution":"480p"}`, tokens: 15 * 10044},
		"unknown resolution":   {body: `{"prompt":"x","resolution":"2k","duration":5}`, tokens: 5 * 194400},
		"malformed resolution": {body: `{"prompt":"x","resolution":720,"duration":5}`, tokens: 5 * 194400},
		"reference video":      {body: `{"prompt":"x","resolution":"480p","duration":5,` + video + `}`, tokens: 20 * 10044},
		"absurd duration":      {body: `{"prompt":"x","resolution":"480p","duration":"1e300"}`, tokens: 3600 * 10044},
		"multipart form":       {contentType: "multipart/form-data; boundary=b", body: form, tokens: 15 * 194400},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.contentType == "" {
				tc.contentType = "application/json"
			}
			body := strings.Replace(tc.body, `{"prompt"`, `{"model":"seedance-2.0-mini","prompt"`, 1)
			reserved := 250000.0
			for _, ratio := range estimateSeedance20(t, types.PriceData{}, tc.contentType, body) {
				reserved *= ratio
			}
			assert.InDelta(t, tc.tokens, reserved, 1e-6*tc.tokens)
		})
	}
}

// An operator may still price the family per second; then the per-second
// multipliers are the right ones.
func TestFlatkeySeedance20WithAFixedPriceKeepsThePerSecondRatios(t *testing.T) {
	got := estimateSeedance20(t, types.PriceData{UsePrice: true}, "application/json", `{"model":"seedance-2.0-mini","prompt":"x","resolution":"480p","duration":5}`)
	assert.Equal(t, map[string]float64{"seconds": 5, "resolution": 0.4448}, got)
}

func TestFlatkeySeedance20SettlesTheReportedTokens(t *testing.T) {
	const usage = `{"id":"v","status":"completed","usage":{"completion_tokens":50638,"total_tokens":50638}}`
	reserved := map[string]float64{"seconds": 5, "resolution": 10044.0 / 250000}
	for name, tc := range map[string]struct {
		bc     model.TaskBillingContext
		status string
		data   string
		want   float64
	}{
		"mini":                        {bc: model.TaskBillingContext{OriginModelName: "seedance-2.0-mini", ModelRatio: 1.75, GroupRatio: 1}, data: usage, want: 50638 * 3.5 / 1e6 * 500000},
		"customer at 0.85":            {bc: model.TaskBillingContext{OriginModelName: "seedance-2.0-mini", ModelRatio: 1.75, GroupRatio: 0.85}, data: usage, want: 50638 * 3.5 / 1e6 * 500000 * 0.85},
		"pro":                         {bc: model.TaskBillingContext{OriginModelName: "seedance2.0-pro", ModelRatio: 3.5, GroupRatio: 1}, data: usage, want: 50638 * 7.0 / 1e6 * 500000},
		"total tokens only":           {bc: model.TaskBillingContext{OriginModelName: "seedance-2.0-fast", ModelRatio: 2.8, GroupRatio: 1}, data: `{"usage":{"total_tokens":50638}}`, want: 50638 * 5.6 / 1e6 * 500000},
		"no usage":                    {bc: model.TaskBillingContext{OriginModelName: "seedance-2.0-mini", ModelRatio: 1.75, GroupRatio: 1}, data: `{"status":"completed"}`},
		"negative usage":              {bc: model.TaskBillingContext{OriginModelName: "seedance-2.0-mini", ModelRatio: 1.75, GroupRatio: 1}, data: `{"usage":{"completion_tokens":-5,"total_tokens":-5}}`},
		"usage beyond any real video": {bc: model.TaskBillingContext{OriginModelName: "seedance-2.0-mini", ModelRatio: 1.75, GroupRatio: 1}, data: `{"usage":{"completion_tokens":9000000000000000}}`},
		"failed":                      {bc: model.TaskBillingContext{OriginModelName: "seedance-2.0-mini", ModelRatio: 1.75, GroupRatio: 1}, status: model.TaskStatusFailure, data: usage},
		"fixed price":                 {bc: model.TaskBillingContext{OriginModelName: "seedance-2.0-mini", ModelPrice: 1, GroupRatio: 1, PerCallBilling: true}, data: usage},
		"2.5 is settled at submit":    {bc: model.TaskBillingContext{OriginModelName: "seedance-2.5", ModelPrice: 0.23112, GroupRatio: 1, PerCallBilling: true, PriceUnit: "second"}, data: usage},
	} {
		t.Run(name, func(t *testing.T) {
			tc.bc.OtherRatios = reserved
			task := &model.Task{Data: []byte(tc.data)}
			task.PrivateData.BillingContext = &tc.bc
			if tc.status == "" {
				tc.status = model.TaskStatusSuccess
			}
			assert.InDelta(t, tc.want, (&TaskAdaptor{}).AdjustBillingOnComplete(task, &relaycommon.TaskInfo{Status: tc.status}), 0.51)
		})
	}

	// Tokens in TaskInfo would be charged again by the service, times the ratios.
	result, err := (&TaskAdaptor{}).ParseTaskResult([]byte(usage))
	require.NoError(t, err)
	assert.Zero(t, result.TotalTokens)
	assert.Zero(t, (&TaskAdaptor{}).AdjustBillingOnComplete(&model.Task{Data: []byte(usage)}, result), "a task without a price snapshot")
}
