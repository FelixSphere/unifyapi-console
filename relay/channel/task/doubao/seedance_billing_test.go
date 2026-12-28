/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package doubao

// Every price below is typed from BytePlus's public list, read 2026-12-28
// (https://docs.byteplus.com/en/docs/ModelArk/model-pricing), and never read
// from videoPriceTable: a wrong rate in the table has to fail here.

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type listRate struct {
	model, resolution string
	plain, withVideo  float64
}

var listRates = []listRate{
	{"seedance-2.6", "720p", 11.70, 7.00},
	{"seedance-2.6", "1080p", 12.80, 7.70},
	{"seedance-2.6", "4k", 5.20, 3.20},
	{"seedance-2.6-flash", "480p", 5.20, 3.20},
	{"seedance-2.6-flash", "720p", 4.70, 2.80},
	{"seedance-2.6-flash", "1080p", 4.20, 2.50},
	{"seedance-2.5-flash", "480p", 7.00, 4.30},
	{"seedance-2.5-flash", "720p", 7.00, 4.30},
	{"seedance-2.5", "480p", 10.70, 6.40},
	{"seedance-2.5", "720p", 10.70, 6.40},
	{"seedance-2.5", "1080p", 11.70, 7.00},
	{"seedance-2.5", "4k", 4.70, 2.90},
	{"dreamina-seedance-2-5-260628", "1080p", 11.70, 7.00},
	{"doubao-seedance-2-5-260628", "4k", 4.70, 2.90},
}

// 16:9 frames of the 2.5 and 2.6 series.
var pixels = map[string]float64{"480p": 854 * 480, "720p": 1280 * 720, "1080p": 1920 * 1080, "4k": 3840 * 2160}

// What ModelArk reports as the model of a task sent under each public name.
var upstreamIDs = map[string]string{
	"seedance-2.6":                 "dreamina-seedance-2-6-261215",
	"seedance-2.6-flash":           "dreamina-seedance-2-6-flash-261215",
	"seedance-2.5":                 "dreamina-seedance-2-5-260628",
	"seedance-2.5-flash":           "dreamina-seedance-2-5-flash-261115",
	"dreamina-seedance-2-5-260628": "dreamina-seedance-2-5-260628",
	"doubao-seedance-2-5-260628":   "dreamina-seedance-2-5-260628",
}

func tokensFor(resolution string, seconds float64) int {
	return int(pixels[resolution] * seconds * 24 / 1024)
}

func pinQuotaPerUnit(t *testing.T) {
	t.Helper()
	saved := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = saved })
}

// estimateBody runs a public JSON request through validation and the estimate.
func estimateBody(t *testing.T, modelName, body string) map[string]float64 {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/videos", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	info := &relaycommon.RelayInfo{TaskRelayInfo: &relaycommon.TaskRelayInfo{}, OriginModelName: modelName}
	a := &TaskAdaptor{}
	require.Nil(t, a.ValidateRequestAndSetAction(c, info))
	return a.EstimateBilling(c, info)
}

// reservedUSD is what the relay pre-charges at group ratio 1.
func reservedUSD(t *testing.T, modelName string, ratios map[string]float64) float64 {
	t.Helper()
	entry, ok := ratio_setting.CatalogEntryFor(modelName)
	require.True(t, ok, "%s is not in the catalogue", modelName)
	usd := entry.PerCallUSD
	if entry.PriceUnit != "second" {
		usd = entry.InputUSD / 4 // ModelPriceHelperPerCall reserves 250000 tokens
	}
	for _, ratio := range ratios {
		usd *= ratio
	}
	return usd
}

func finishedTask(t *testing.T, modelName string, ratios map[string]float64, groupRatio float64, data string) *model.Task {
	t.Helper()
	entry, ok := ratio_setting.CatalogEntryFor(modelName)
	require.True(t, ok, "%s is not in the catalogue", modelName)
	task := &model.Task{Data: []byte(data)}
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		PriceUnit: entry.PriceUnit, PerCallBilling: entry.PriceUnit == "second",
		ModelPrice: entry.PerCallUSD, ModelRatio: entry.InputUSD / 2,
		GroupRatio: groupRatio, OtherRatios: ratios, OriginModelName: modelName,
	}
	return task
}

var succeeded = &relaycommon.TaskInfo{Status: model.TaskStatusSuccess}

func TestSeedanceSettlesTheReportedTokensAtTheListRate(t *testing.T) {
	pinQuotaPerUnit(t)
	for _, tc := range listRates {
		for _, video := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%s/video=%v", tc.model, tc.resolution, video), func(t *testing.T) {
				rate, seconds, content := tc.plain, 7.0, `[]`
				if video {
					// 7 s generated from a 6 s reference video.
					rate, seconds = tc.withVideo, 13
					content = `[{"type":"video_url","role":"reference_video","video_url":{"url":"https://example.com/in.mp4"}}]`
				}
				ratios := estimateBody(t, tc.model, fmt.Sprintf(
					`{"model":%q,"prompt":"x","resolution":%q,"seconds":"7","content":%s}`, tc.model, tc.resolution, content))

				tokens := tokensFor(tc.resolution, seconds)
				list := float64(tokens) * rate / 1e6
				assert.GreaterOrEqual(t, reservedUSD(t, tc.model, ratios), list*0.999999, "reserved less than the video costs")

				for _, groupRatio := range []float64{1, 0.5} {
					task := finishedTask(t, tc.model, ratios, groupRatio, fmt.Sprintf(
						`{"model":%q,"status":"succeeded","resolution":%q,"duration":7,"usage":{"completion_tokens":%d}}`, upstreamIDs[tc.model], tc.resolution, tokens))
					got := (&TaskAdaptor{}).AdjustBillingOnComplete(task, succeeded)
					assert.InDelta(t, list*groupRatio*500000, got, 1)
				}
			})
		}
	}
}

// The per-second examples on BytePlus's price page, 16:9 without video input.
func TestSeedanceReservationMatchesThePublishedExamples(t *testing.T) {
	for _, tc := range []struct {
		model, resolution string
		usdPerSecond      float64
	}{
		{"seedance-2.6", "720p", 0.253}, {"seedance-2.6", "1080p", 0.622}, {"seedance-2.6", "4k", 1.011},
		{"seedance-2.6-flash", "720p", 0.102}, {"seedance-2.6-flash", "1080p", 0.204},
		{"seedance-2.5", "720p", 0.231}, {"seedance-2.5", "1080p", 0.569}, {"seedance-2.5", "4k", 0.914},
		{"seedance-2.5-flash", "480p", 0.070}, {"seedance-2.5-flash", "720p", 0.151},
	} {
		got := reservedUSD(t, tc.model, estimateBody(t, tc.model, fmt.Sprintf(
			`{"model":%q,"prompt":"x","resolution":%q,"duration":10}`, tc.model, tc.resolution)))
		assert.InDelta(t, tc.usdPerSecond*10, got, 0.006, "%s %s", tc.model, tc.resolution)
	}
}

func TestSeedanceEstimateReadsWhatIsSent(t *testing.T) {
	const at1080p = 48600 * 11.7 / (21600 * 10.7)
	const videoInput = `[{"type":"video_url","role":"reference_video","video_url":{"url":"https://example.com/in.mp4"}}]`
	for name, tc := range map[string]struct {
		body string
		want map[string]float64
	}{
		"defaults: 720p, model picks the length": {`{"model":"seedance-2.5","prompt":"x"}`, map[string]float64{"seconds": 30}},
		"720p is the catalogue second":           {`{"model":"seedance-2.5","prompt":"x","size":"720p","seconds":"5"}`, map[string]float64{"seconds": 5}},
		"size":                                   {`{"model":"seedance-2.5","prompt":"x","size":"1080P","seconds":"5"}`, map[string]float64{"seconds": 5, "resolution": at1080p}},
		"top-level resolution":                   {`{"model":"seedance-2.5","prompt":"x","resolution":"1080p","duration":5}`, map[string]float64{"seconds": 5, "resolution": at1080p}},
		"metadata":                               {`{"model":"seedance-2.5","prompt":"x","metadata":{"resolution":"1080p","duration":5}}`, map[string]float64{"seconds": 5, "resolution": at1080p}},
		"resolution outranks size":               {`{"model":"seedance-2.5","prompt":"x","resolution":"1080p","size":"480p","duration":5}`, map[string]float64{"seconds": 5, "resolution": at1080p}},
		"duration -1 with a video reserves both": {`{"model":"seedance-2.5","prompt":"x","ratio":"adaptive","omni_reference_task_type":"edit","content":` + videoInput + `,"metadata":{"duration":-1}}`, map[string]float64{"seconds": 60, "video_input": 6.4 / 10.7}},
		"unknown resolution reserves the most":   {`{"model":"seedance-2.5","prompt":"x","resolution":"8k","duration":5}`, map[string]float64{"seconds": 5, "resolution": 9 * 11.7 / 10.7}},
	} {
		t.Run(name, func(t *testing.T) {
			got := estimateBody(t, "seedance-2.5", tc.body)
			require.Len(t, got, len(tc.want), "%v", got)
			for key, want := range tc.want {
				assert.InDelta(t, want, got[key], 1e-9, key)
			}
		})
	}
}

func TestSeedanceSettlesWhatTheUpstreamMadeNotWhatWasAsked(t *testing.T) {
	pinQuotaPerUnit(t)
	reserved := estimateBody(t, "seedance-2.5", `{"model":"seedance-2.5","prompt":"x --resolution 4k"}`)
	for name, tc := range map[string]struct {
		data string
		want int
	}{
		// 5 s of 4k: 972000 tokens x $4.70/M.
		"another resolution": {`{"status":"succeeded","resolution":"4k","duration":5,"usage":{"completion_tokens":972000}}`, 2284200},
		"total tokens only":  {`{"status":"succeeded","resolution":"4k","duration":5,"usage":{"total_tokens":972000}}`, 2284200},
		// No usage: 5 s x $0.91368.
		"no usage":           {`{"status":"succeeded","resolution":"4k","duration":5}`, 2284200},
		"unknown resolution": {`{"status":"succeeded","resolution":"8k","duration":5,"usage":{"completion_tokens":100000}}`, 585000},
		"nothing reported":   {`{"status":"succeeded"}`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			task := finishedTask(t, "seedance-2.5", reserved, 1, tc.data)
			assert.Equal(t, tc.want, (&TaskAdaptor{}).AdjustBillingOnComplete(task, succeeded))
			assert.Zero(t, (&TaskAdaptor{}).AdjustBillingOnComplete(task, &relaycommon.TaskInfo{Status: model.TaskStatusFailure}))
		})
	}

	// The length of the input video is unknown without usage, so charging the
	// output alone would be below list: the reservation stands.
	withVideo := map[string]float64{"seconds": 60, "video_input": 6.4 / 10.7}
	task := finishedTask(t, "seedance-2.5", withVideo, 1, `{"status":"succeeded","resolution":"720p","duration":5}`)
	assert.Zero(t, (&TaskAdaptor{}).AdjustBillingOnComplete(task, succeeded))
}

// The 2.0 family keeps its flat catalogue price per token. The reservation
// ratios size the pre-charge and must not multiply the settled tokens.
func TestSeedance20ReservesTheRequestedVideoAndSettlesFlatTokens(t *testing.T) {
	pinQuotaPerUnit(t)
	for _, tc := range []struct {
		model, body    string
		reservedTokens float64
		tokens         int
		wantQuota      int // tokens x catalogue USD/M x 0.5
		listUSD        float64
	}{
		{"seedance-2.0", `{"model":"seedance-2.0","prompt":"x","duration":5}`, 108000, 108000, 472500, 0.756},
		{"seedance-2.0", `{"model":"seedance-2.0","prompt":"x","resolution":"1080p","duration":5}`, 243000, 243000, 1063125, 1.8711},
		{"seedance-2.0", `{"model":"seedance-2.0","prompt":"x","resolution":"4k","duration":15}`, 2916000, 2916000, 12757500, 11.664},
		{"seedance-2.0-fast", `{"model":"seedance-2.0-fast","prompt":"x"}`, 324000, 108000, 378000, 0.6048},
		{"seedance-2.0-mini", `{"model":"seedance-2.0-mini","prompt":"x","resolution":"480p","duration":4}`, 40176, 40176, 87885, 0.140616},
	} {
		ratios := estimateBody(t, tc.model, tc.body)
		entry, ok := ratio_setting.CatalogEntryFor(tc.model)
		require.True(t, ok)
		assert.InDelta(t, tc.reservedTokens*entry.InputUSD/1e6, reservedUSD(t, tc.model, ratios), 1e-9, tc.body)

		task := finishedTask(t, tc.model, ratios, 1, fmt.Sprintf(`{"status":"succeeded","usage":{"completion_tokens":%d}}`, tc.tokens))
		got := (&TaskAdaptor{}).AdjustBillingOnComplete(task, succeeded)
		assert.Equal(t, tc.wantQuota, got, tc.body)
		assert.GreaterOrEqual(t, float64(got)/500000, tc.listUSD, tc.body)
	}
}

func TestSeedance26AndFlashFollowTheSameRequestRules(t *testing.T) {
	for _, name := range []string{"seedance-2.6", "seedance-2.6-flash", "seedance-2.5-flash", "dreamina-seedance-2-6-261215"} {
		for _, duration := range []int{3, 31} {
			_, err := (&TaskAdaptor{}).convertToRequestPayload(&relaycommon.TaskSubmitReq{Model: name, Prompt: "x", Duration: duration})
			require.Error(t, err, "%s %d s", name, duration)
		}
		_, err := (&TaskAdaptor{}).convertToRequestPayload(&relaycommon.TaskSubmitReq{Model: name, Prompt: "x", Metadata: map[string]any{"omni_reference_task_type": "edit"}})
		require.Error(t, err, "%s: edit without a reference video", name)
	}
}

// Older models never read these fields from the top level; that stays so.
func TestOlderDoubaoModelsKeepTheirRequestShape(t *testing.T) {
	got := estimateBody(t, "doubao-seedance-2-0-260128", `{"model":"doubao-seedance-2-0-260128","prompt":"x","resolution":"1080p"}`)
	assert.Empty(t, got)
	got = estimateBody(t, "doubao-seedance-2-0-260128", `{"model":"doubao-seedance-2-0-260128","prompt":"x","metadata":{"resolution":"1080p"}}`)
	assert.Equal(t, map[string]float64{"video_input": 51.0 / 46.0}, got)
}
