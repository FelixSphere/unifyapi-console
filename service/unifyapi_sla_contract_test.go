/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Each row is shaped as the relay writes it (other.sla since v0.1.206) and
// goes through SLAContractRowFromLog, so the table exercises the parsing too.
func TestClassifySLAContractRowFollowsTheContract(t *testing.T) {
	consume, failure := model.LogTypeConsume, model.LogTypeError
	cases := []struct {
		clause  string
		typ     int
		other   string
		want    string
		content string
	}{
		// Valid Request
		{"valid: answered", consume,
			`{"sla":{"final":true,"status":200,"attempts":1,"upstream_kind":"ok","upstream_status":200,"stream_error":false,"refused_by":null}}`, SLAClassOk, ""},
		{"valid: answered after a retry on another channel", consume,
			`{"sla":{"final":true,"status":200,"attempts":2,"switched":true,"upstream_kind":"ok","upstream_status":200}}`, SLAClassOk, ""},
		{"valid: an in-stream refusal by the model is still an answer", consume,
			`{"sla":{"final":true,"status":200,"upstream_kind":"ok","upstream_status":200,"stream_error":false},"reject_reason":"refusal"}`, SLAClassOk, ""},

		// Valid Request exclusions
		{"not valid: failed authentication", failure,
			`{"status_code":401,"error_code":"access_denied","sla":{"final":true,"status":401,"upstream_kind":"not_sent","refused_by":"auth"}}`, SLAClassInvalidAuth, ""},
		{"not valid: arrears", failure,
			`{"status_code":403,"error_code":"insufficient_user_quota","sla":{"final":true,"status":403,"upstream_kind":"not_sent","refused_by":"balance"}}`, SLAClassInvalidBalance, ""},
		{"not valid: incorrect parameters, refused by us", failure,
			`{"status_code":400,"sla":{"final":true,"status":400,"upstream_kind":"not_sent","refused_by":"bad_request"}}`, SLAClassInvalidRequest, ""},
		{"not valid: incorrect parameters, refused by the upstream", failure,
			`{"status_code":400,"sla":{"final":true,"status":400,"upstream_kind":"http_error","upstream_status":400,"refused_by":null}}`, SLAClassInvalidRequest, ""},
		{"not valid: request too large", failure,
			`{"status_code":413,"sla":{"final":true,"status":413,"upstream_kind":"http_error","upstream_status":413}}`, SLAClassInvalidRequest, ""},

		// Failed Request
		{"failed: upstream 5xx", failure,
			`{"status_code":502,"sla":{"final":true,"status":502,"attempts":3,"upstream_kind":"http_error","upstream_status":502}}`, SLAClassFailedUpstreamError, ""},
		{"failed: upstream timeout", failure,
			`{"status_code":504,"sla":{"final":true,"status":504,"upstream_kind":"timeout","upstream_status":null}}`, SLAClassFailedUpstreamError, ""},
		{"failed: upstream unreachable", failure,
			`{"status_code":500,"sla":{"final":true,"status":500,"upstream_kind":"connect_error","upstream_status":null}}`, SLAClassFailedUpstreamError, ""},
		{"failed: upstream answered 200 with nothing usable", failure,
			`{"status_code":500,"sla":{"final":true,"status":500,"upstream_kind":"bad_response","upstream_status":200}}`, SLAClassFailedUpstreamError, ""},
		{"failed (3.3): our supplier's 429 passed on is not the user's limit", failure,
			`{"status_code":429,"sla":{"final":true,"status":429,"upstream_kind":"http_error","upstream_status":429}}`, SLAClassFailedUpstreamRefused, ""},
		{"failed (3.3): supplier 401 masked as 503", failure,
			`{"status_code":401,"sla":{"final":true,"status":503,"upstream_kind":"http_error","upstream_status":401}}`, SLAClassFailedUpstreamRefused, ""},
		{"failed (3.3): supplier 402, our balance there", failure,
			`{"status_code":402,"sla":{"final":true,"status":402,"upstream_kind":"http_error","upstream_status":402}}`, SLAClassFailedUpstreamRefused, ""},
		{"failed: no available channel", failure,
			`{"status_code":503,"error_code":"model_not_found","sla":{"final":true,"status":503,"upstream_kind":"not_sent","refused_by":"no_channel"}}`, SLAClassFailedNoChannel, ""},
		{"failed: our concurrency cap or load shedding", failure,
			`{"status_code":503,"sla":{"final":true,"status":503,"upstream_kind":"not_sent","refused_by":"overload"}}`, SLAClassFailedPlatform, ""},
		{"failed: our channel capacity limit is not the user's flow control", failure,
			`{"status_code":429,"sla":{"final":true,"status":429,"upstream_kind":"not_sent","refused_by":"rate_limit_channel"}}`, SLAClassFailedPlatform, ""},
		{"failed: a panic in the relay", failure,
			`{"status_code":500,"error_code":"panic","sla":{"final":true,"status":500,"upstream_kind":"not_sent","refused_by":null,"panic":true}}`, SLAClassFailedPlatform, ""},
		{"failed: the stream broke after its 200", consume,
			`{"sla":{"final":true,"status":200,"upstream_kind":"ok","stream_error":true},"stream_status":{"status":"error","end_reason":"timeout"}}`, SLAClassFailedStreamBroken, ""},

		// Failed Request exclusions
		{"excluded (1): refused for maintenance", failure,
			`{"status_code":503,"sla":{"final":true,"status":503,"upstream_kind":"not_sent","refused_by":"maintenance"}}`, SLAClassMaintenance, ""},
		{"excluded (3): our word filter", failure,
			`{"status_code":400,"error_code":"sensitive_words_detected","sla":{"final":true,"status":400,"upstream_kind":"not_sent","refused_by":"content_filter"}}`, SLAClassContentFilter, ""},
		{"excluded (3): Anthropic's cyber-safety refusal, a 403 with its signature", failure,
			`{"status_code":403,"sla":{"final":true,"status":403,"upstream_kind":"http_error","upstream_status":403}}`, SLAClassContentFilter,
			"status_code=403, This request has been flagged for possible cybersecurity risk"},
		{"excluded (3): OpenAI's content policy refusal, signature in error_code", failure,
			`{"status_code":403,"error_code":"content_policy_violation","sla":{"final":true,"status":403,"upstream_kind":"http_error","upstream_status":403}}`, SLAClassContentFilter, ""},
		{"excluded (3): Google's safety block, signature in admin_info.upstream_error", failure,
			`{"status_code":403,"admin_info":{"upstream_error":"promptFeedback blockReason: SAFETY"},"sla":{"final":true,"status":403,"upstream_kind":"http_error","upstream_status":403}}`, SLAClassContentFilter, ""},
		{"failed (3.3): a 403 without a content-filter signature is our supplier account", failure,
			`{"status_code":403,"sla":{"final":true,"status":403,"upstream_kind":"http_error","upstream_status":403}}`, SLAClassFailedUpstreamRefused,
			"status_code=403, Your organization has been disabled"},
		{"failed (3.3): a 403 that merely mentions safety is an account review, not a content filter", failure,
			`{"status_code":403,"sla":{"final":true,"status":403,"upstream_kind":"http_error","upstream_status":403}}`, SLAClassFailedUpstreamRefused,
			"status_code=403, Your account is under safety review"},
		{"failed (3.3): a 403 that merely mentions moderation", failure,
			`{"status_code":403,"sla":{"final":true,"status":403,"upstream_kind":"http_error","upstream_status":403}}`, SLAClassFailedUpstreamRefused,
			"status_code=403, Organization flagged by moderation team"},
		{"failed (3.3): a region block is ours", failure,
			`{"status_code":403,"sla":{"final":true,"status":403,"upstream_kind":"http_error","upstream_status":403}}`, SLAClassFailedUpstreamRefused,
			"status_code=403, Request not allowed: unsupported_country_region_territory"},
		{"failed (3.3): an upstream 4xx that is not a parameter error", failure,
			`{"status_code":409,"sla":{"final":true,"status":409,"upstream_kind":"http_error","upstream_status":409}}`, SLAClassFailedUpstreamRefused, ""},
		{"failed: a per-user limit we set is not a threshold the user set", failure,
			`{"status_code":429,"sla":{"final":true,"status":429,"upstream_kind":"not_sent","refused_by":"rate_limit_user"}}`, SLAClassUserRateLimit, ""},
		{"failed: a refusal of ours no rule recognises", failure,
			`{"status_code":405,"sla":{"final":true,"status":405,"upstream_kind":"not_sent","refused_by":null}}`, SLAClassFailedPlatform, ""},
		{"excluded (6): burst traffic shed by surge protection", failure,
			`{"status_code":429,"error_code":"surge_protection","sla":{"final":true,"status":429,"upstream_kind":"not_sent","refused_by":"degraded"}}`, SLAClassBurst, ""},

		// Neither: nobody received an answer
		{"client closed: recorded as 499", failure,
			`{"status_code":500,"sla":{"final":true,"status":499,"upstream_kind":"client_gone","last_upstream_kind":"client_gone"}}`, SLAClassClientClosed, ""},
		{"client closed: a row from before 499, status 500 with client_gone", failure,
			`{"status_code":500,"sla":{"final":true,"status":500,"upstream_kind":"client_gone","last_upstream_kind":"client_gone"}}`, SLAClassClientClosed, ""},
		{"failed: the upstream failed after the caller left, recorded as 499", failure,
			`{"status_code":502,"sla":{"final":true,"status":499,"upstream_kind":"http_error","upstream_status":502}}`, SLAClassFailedUpstreamError, ""},
		{"failed: the upstream timed out after the caller left", failure,
			`{"status_code":504,"sla":{"final":true,"status":499,"upstream_kind":"timeout","upstream_status":null}}`, SLAClassFailedUpstreamError, ""},
		// A caller who left wins only when nothing on our side had failed.
		{"failed: no channel for the retry, then the caller left", failure,
			`{"status_code":503,"sla":{"final":true,"status":499,"upstream_kind":"not_sent","refused_by":"no_channel","last_upstream_kind":"http_error","last_upstream_status":502}}`, SLAClassFailedNoChannel, ""},
		{"failed: the caller left during the backoff after an upstream 429", failure,
			`{"status_code":429,"sla":{"final":true,"status":499,"upstream_kind":"client_gone","upstream_status":null,"last_upstream_kind":"http_error","last_upstream_status":429}}`, SLAClassFailedUpstreamRefused, ""},
		{"failed: the caller left during the backoff after an upstream 502", failure,
			`{"status_code":502,"sla":{"final":true,"status":499,"upstream_kind":"client_gone","last_upstream_kind":"http_error","last_upstream_status":502}}`, SLAClassFailedUpstreamError, ""},
		{"failed: the caller left during the backoff after a timeout", failure,
			`{"status_code":504,"sla":{"final":true,"status":499,"upstream_kind":"client_gone","last_upstream_kind":"timeout"}}`, SLAClassFailedUpstreamError, ""},
		{"failed: an upstream 429 the caller did not wait for", failure,
			`{"status_code":429,"sla":{"final":true,"status":499,"upstream_kind":"http_error","upstream_status":429}}`, SLAClassFailedUpstreamRefused, ""},
		{"failed: overload, and the caller had gone", failure,
			`{"status_code":503,"sla":{"final":true,"status":499,"upstream_kind":"not_sent","refused_by":"overload"}}`, SLAClassFailedPlatform, ""},
		{"failed: our channel capacity limit, and the caller had gone", failure,
			`{"status_code":429,"sla":{"final":true,"status":499,"upstream_kind":"not_sent","refused_by":"rate_limit_channel"}}`, SLAClassFailedPlatform, ""},
		{"failed: a connection error, and the caller had gone", failure,
			`{"status_code":500,"sla":{"final":true,"status":499,"upstream_kind":"connect_error"}}`, SLAClassFailedUpstreamError, ""},
		{"failed: a TLS error, and the caller had gone", failure,
			`{"status_code":500,"sla":{"final":true,"status":499,"upstream_kind":"tls_error"}}`, SLAClassFailedUpstreamError, ""},
		{"failed: an unusable answer, and the caller had gone", failure,
			`{"status_code":500,"sla":{"final":true,"status":499,"upstream_kind":"bad_response","upstream_status":200}}`, SLAClassFailedUpstreamError, ""},
		{"not valid: the caller's own bad request, then it left", failure,
			`{"status_code":400,"sla":{"final":true,"status":499,"upstream_kind":"client_gone","last_upstream_kind":"http_error","last_upstream_status":400}}`, SLAClassInvalidRequest, ""},
		{"not valid: an auth refusal is the caller's, whether or not it stayed", failure,
			`{"status_code":401,"sla":{"final":true,"status":499,"upstream_kind":"not_sent","refused_by":"auth"}}`, SLAClassInvalidAuth, ""},
		{"client closed: the caller left mid-stream", consume,
			`{"sla":{"final":true,"status":200,"upstream_kind":"ok","stream_error":true},"stream_status":{"status":"error","end_reason":"client_gone"}}`, SLAClassClientClosed, ""},

		// Not a request, or not classifiable
		{"an attempt followed by another is not a request", failure,
			`{"status_code":502,"sla":{"final":false,"attempt":1,"upstream_status":502,"upstream_kind":"http_error"}}`, "", ""},
		{"a row from before other.sla", failure, `{"status_code":500}`, SLAClassUntracked, ""},
		{"a row whose other does not parse", consume, `{"sla":{"final":tru`, SLAClassUntracked, ""},
	}
	for _, tc := range cases {
		t.Run(tc.clause, func(t *testing.T) {
			row, ok := SLAContractRowFromLog(model.SLAContractLogRow{Type: tc.typ, GroupName: "Kingdee", TokenId: 7, ModelName: "gpt-5", Content: tc.content, Other: tc.other})
			require.True(t, ok)
			assert.Equal(t, tc.want, ClassifySLAContractRow(row))
		})
	}
}

func TestEveryClassIsInTheTableAndHasACounter(t *testing.T) {
	var bucket model.SLAContractCounts
	for _, info := range SLAContractClasses {
		assert.NotNil(t, bucket.Counter(info.Class), info.Class)
		assert.NotEmpty(t, info.Clause, info.Class)
		if info.Failed {
			assert.True(t, info.Valid, "%s: a failed request is a valid one", info.Class)
			assert.Contains(t, slaFailedClasses, info.Class, "%s: counted as failed and movable by an exclusion", info.Class)
		}
	}
}

func TestContentFilterSignatures(t *testing.T) {
	cases := []struct {
		code, errType, text string
		want                bool
	}{
		{"", "", "This request has been flagged for possible cybersecurity risk", true},
		{"", "", "Output blocked by content filtering policy", true},
		{"content_policy_violation", "", "", true},
		{"", "Content_Filter", "", true},
		{"moderation_blocked", "", "", true},
		{"", "", `{"promptFeedback":{"blockReason":"SAFETY"}}`, true},
		{"", "", "candidates[0].finishReason = SAFETY", true},
		{"", "", "The response was blocked due to safety settings", true},
		{"", "", "The response was filtered due to the prompt triggering Azure OpenAI's content management policy", true},
		{"sensitive_words_detected", "", "", true},
		// Bare words are not signatures: suppliers use them for account reviews.
		{"", "", "Your account is under safety review and has been suspended", false},
		{"", "", "Organization flagged by moderation team; access disabled", false},
		{"", "", "Your organization has been disabled", false},
		{"", "", "Permission denied: Consumer has been suspended", false},
		{"", "", "unsupported_country_region_territory", false},
		{"permission_denied", "", "API key revoked", false},
		{"", "", "", false},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, HasContentFilterSignature(tc.code, tc.errType, tc.text), "%q %q %q", tc.code, tc.errType, tc.text)
	}
}

func TestOnlyCustomerRelayRowsAreRead(t *testing.T) {
	sla := `{"sla":{"final":true,"status":200,"upstream_kind":"ok"}}`
	cases := []struct {
		name string
		row  model.SLAContractLogRow
		ok   bool
	}{
		{"a customer's request", model.SLAContractLogRow{Type: model.LogTypeConsume, GroupName: "Kingdee", TokenId: 7, Other: sla}, true},
		{"a channel test has no key", model.SLAContractLogRow{Type: model.LogTypeConsume, GroupName: "Kingdee", TokenName: "模型测试", Other: `{}`}, false},
		{"the admin playground", model.SLAContractLogRow{Type: model.LogTypeConsume, GroupName: "Kingdee", TokenId: 7, TokenName: "playground-Kingdee", Other: sla}, false},
		{"a refusal before the key was read has no group", model.SLAContractLogRow{Type: model.LogTypeError, Other: `{"sla":{"final":false,"aggregate":true,"count":3,"status":503}}`}, false},
		{"a top-up", model.SLAContractLogRow{Type: model.LogTypeTopup, GroupName: "Kingdee", TokenId: 7}, false},
	}
	for _, tc := range cases {
		_, ok := SLAContractRowFromLog(tc.row)
		assert.Equal(t, tc.ok, ok, tc.name)
	}
}

func setupSLAContractDB(t *testing.T) *gorm.DB {
	t.Helper()
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.Option{}, &model.SLAContractBucket{}))
	// From the first row: a first start backfills only the current month,
	// and these tests write earlier months.
	require.NoError(t, db.Create(&model.Option{Key: model.SLAContractCursorOptionKey, Value: "0"}).Error)
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMain, previousLog)
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

var utc8 = time.FixedZone("UTC+08:00", 8*3600)

const (
	slaOK        = `{"sla":{"final":true,"status":200,"attempts":1,"channels":[9137],"upstream_kind":"ok","upstream_status":200,"upstream_model":"secret-upstream-model"}}`
	sla502       = `{"status_code":502,"channel_id":9137,"channel_name":"Secret Supplier","sla":{"final":true,"status":502,"attempts":1,"channels":[9137],"upstream_kind":"http_error","upstream_status":502,"upstream_model":"secret-upstream-model"}}`
	slaOverload  = `{"status_code":503,"sla":{"final":true,"status":503,"upstream_kind":"not_sent","refused_by":"overload"}}`
	slaBadParams = `{"status_code":400,"sla":{"final":true,"status":400,"upstream_kind":"not_sent","refused_by":"bad_request"}}`
)

type slaLogBatch struct {
	model   string
	at      time.Time
	channel int
	other   string
	n       int
}

func writeSLALogs(t *testing.T, db *gorm.DB, group string, batches ...slaLogBatch) {
	t.Helper()
	for _, b := range batches {
		for i := 0; i < b.n; i++ {
			typ := model.LogTypeError
			if strings.Contains(b.other, `"status":200`) {
				typ = model.LogTypeConsume
			}
			require.NoError(t, db.Create(&model.Log{
				Type: typ, CreatedAt: b.at.Unix(), ModelName: b.model, Group: group,
				TokenId: 7, TokenName: "prod", ChannelId: b.channel, Other: b.other,
			}).Error)
		}
	}
}

func aggregateAll(t *testing.T, now time.Time) {
	t.Helper()
	for i := 0; i < 20; i++ {
		before, _, _ := model.LoadSLAContractCursor()
		after, _, err := AggregateSLAContract(now)
		require.NoError(t, err)
		if after == before && i > 0 {
			return
		}
	}
}

func modelResult(t *testing.T, result *SLAContractResult, name string) SLAContractModelResult {
	t.Helper()
	for _, m := range result.Models {
		if m.Model == name {
			return m
		}
	}
	t.Fatalf("model %s not in result", name)
	return SLAContractModelResult{}
}

// February 2026 in UTC+8: 28 days, 8064 windows.
func TestAvailabilityIsTheContractFormulaExactly(t *testing.T) {
	db := setupSLAContractDB(t)
	at := time.Date(2026, 2, 10, 10, 0, 30, 0, utc8)
	writeSLALogs(t, db, "Kingdee",
		// One window: 4 answered, 1 upstream 5xx, 2 bad requests (not valid).
		slaLogBatch{"gpt-5", at, 9137, slaOK, 4},
		slaLogBatch{"gpt-5", at, 9137, sla502, 1},
		slaLogBatch{"gpt-5", at, 0, slaBadParams, 2},
		// A window with fewer than 5 valid requests is deemed 0 however bad.
		slaLogBatch{"gpt-5", at.Add(time.Hour), 9137, sla502, 4},
		// Another model, another window: 3 failed of 6.
		slaLogBatch{"claude-sonnet-4-5", at, 0, slaOverload, 3},
		slaLogBatch{"claude-sonnet-4-5", at, 9137, slaOK, 3},
		// 2026-01-31 23:59 UTC is 2026-02-01 07:59 in UTC+8: February.
		slaLogBatch{"gpt-5", time.Date(2026, 1, 31, 23, 59, 0, 0, time.UTC), 9137, slaOK, 1},
		// 2026-01-31 23:59 in UTC+8 is January: not counted.
		slaLogBatch{"gpt-5", time.Date(2026, 1, 31, 23, 59, 0, 0, utc8), 9137, sla502, 1},
	)
	now := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	aggregateAll(t, now)

	result, err := ComputeSLAContract("Kingdee", "2026-02", "", SLAContractOptions{UTCOffsetMinutes: 480}, now)
	require.NoError(t, err)
	assert.EqualValues(t, 8064, result.Period.WindowsTotal)
	assert.True(t, result.Period.Complete)

	gpt := modelResult(t, result, "gpt-5")
	assert.EqualValues(t, 4+1+4+1, gpt.Valid)
	assert.EqualValues(t, 1+4, gpt.Failed)
	assert.EqualValues(t, 2, gpt.Counts[SLAClassInvalidRequest])
	assert.EqualValues(t, 1, gpt.WindowsWithMinValid)
	// 1 - (1/5) / 8064 = 0.999975198412698...
	assert.Equal(t, "0.200000000", gpt.SumErrorRates)
	assert.Equal(t, "99.997520", gpt.AvailabilityPercent)
	assert.True(t, gpt.MeetsCommitment)
	require.Len(t, gpt.FailureWindows, 2)
	assert.Equal(t, "2026-02-10T10:00:00+08:00", gpt.FailureWindows[0].Start)
	assert.Equal(t, "20.000000", gpt.FailureWindows[0].ErrorRatePercent)
	assert.Equal(t, map[string]int64{SLAClassFailedUpstreamError: 1}, gpt.FailureWindows[0].Reasons)
	assert.False(t, gpt.FailureWindows[1].Counted, "4 valid requests: deemed 0")
	assert.Equal(t, "0.000000", gpt.FailureWindows[1].ErrorRatePercent)

	claude := modelResult(t, result, "claude-sonnet-4-5")
	// 1 - (1/2) / 8064 = 0.99993799603...
	assert.Equal(t, "99.993800", claude.AvailabilityPercent)
	assert.Equal(t, map[string]int64{SLAClassFailedPlatform: 3}, claude.FailureWindows[0].Reasons)
}

// 0.5 percentage points of a 31-day month is 44.64 windows at 100%: 44 full
// windows keep the commitment, 45 break it.
func TestTheCommitmentIsComparedExactly(t *testing.T) {
	db := setupSLAContractDB(t)
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, utc8)
	for i := 0; i < 45; i++ {
		writeSLALogs(t, db, "Kingdee", slaLogBatch{"gpt-5", start.Add(time.Duration(i) * 5 * time.Minute), 9137, sla502, 5})
	}
	now := time.Date(2026, 4, 2, 0, 0, 0, 0, time.UTC)
	aggregateAll(t, now)

	result, err := ComputeSLAContract("Kingdee", "2026-03", "", SLAContractOptions{UTCOffsetMinutes: 480}, now)
	require.NoError(t, err)
	gpt := modelResult(t, result, "gpt-5")
	assert.Equal(t, "45.000000000", gpt.SumErrorRates)
	assert.Equal(t, "99.495968", gpt.AvailabilityPercent)
	assert.False(t, gpt.MeetsCommitment)

	opts := SLAContractOptions{UTCOffsetMinutes: 480, Windows: mustWindows(t,
		`[{"start":"2026-03-01T03:40:00+08:00","end":"2026-03-01T03:45:00+08:00","kind":"maintenance","reason":"database upgrade"}]`)}
	result, err = ComputeSLAContract("Kingdee", "2026-03", "", opts, now)
	require.NoError(t, err)
	gpt = modelResult(t, result, "gpt-5")
	assert.Equal(t, "44.000000000", gpt.SumErrorRates)
	assert.Equal(t, "99.507168", gpt.AvailabilityPercent)
	assert.True(t, gpt.MeetsCommitment)
}

func mustWindows(t *testing.T, raw string) []model.SLAExclusionWindow {
	t.Helper()
	windows, err := model.ParseSLAExclusionWindows(raw)
	require.NoError(t, err)
	return windows
}

func mustOutages(t *testing.T, raw string) []model.SLAUpstreamOutage {
	t.Helper()
	outages, err := model.ParseSLAUpstreamOutages(raw)
	require.NoError(t, err)
	return outages
}

func TestExclusionWindowsMoveFailuresButKeepTheRequestsValid(t *testing.T) {
	db := setupSLAContractDB(t)
	at := time.Date(2026, 2, 10, 10, 2, 0, 0, utc8)
	writeSLALogs(t, db, "Kingdee",
		slaLogBatch{"claude-sonnet-4-5", at, 9137, slaOK, 5},
		slaLogBatch{"claude-sonnet-4-5", at, 9137, sla502, 3},
		slaLogBatch{"claude-sonnet-4-5", at, 0, slaOverload, 2},
		slaLogBatch{"gpt-5", at, 4242, slaOK, 5},
		slaLogBatch{"gpt-5", at, 4242, sla502, 2},
		slaLogBatch{"gpt-5", at, 9137, sla502, 1},
	)
	now := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	aggregateAll(t, now)

	t.Run("a published vendor outage excuses that vendor's upstream failures, not our own", func(t *testing.T) {
		opts := SLAContractOptions{UTCOffsetMinutes: 480, Outages: mustOutages(t,
			`[{"vendor":"Anthropic","start":"2026-02-10T10:00:00+08:00","end":"2026-02-10T10:05:00+08:00","source":"https://status.anthropic.com/incidents/x"}]`)}
		result, err := ComputeSLAContract("Kingdee", "2026-02", "", opts, now)
		require.NoError(t, err)
		claude := modelResult(t, result, "claude-sonnet-4-5")
		assert.EqualValues(t, 10, claude.Valid, "excused failures are still valid requests")
		assert.EqualValues(t, 2, claude.Failed, "the overload was ours")
		assert.Equal(t, map[string]int64{model.SLAExclusionUpstreamOutage: 3}, claude.ExcludedFailures)
		gpt := modelResult(t, result, "gpt-5")
		assert.EqualValues(t, 3, gpt.Failed, "another vendor's models are untouched")
		require.Len(t, result.Exclusions, 1)
		assert.Equal(t, []string{"claude-sonnet-4-5"}, result.Exclusions[0].Models)
	})

	t.Run("a supplier's outage excuses only the failures on its channels", func(t *testing.T) {
		opts := SLAContractOptions{UTCOffsetMinutes: 480, Outages: mustOutages(t,
			`[{"channel_ids":[4242],"start":"2026-02-10T10:00:00+08:00","end":"2026-02-10T10:05:00+08:00","source":"https://status.example/1"}]`)}
		result, err := ComputeSLAContract("Kingdee", "2026-02", "", opts, now)
		require.NoError(t, err)
		gpt := modelResult(t, result, "gpt-5")
		assert.EqualValues(t, 1, gpt.Failed, "the failure on channel 9137 still counts")
		assert.EqualValues(t, 2, gpt.ExcludedFailures[model.SLAExclusionUpstreamOutage])
		assert.EqualValues(t, 5, modelResult(t, result, "claude-sonnet-4-5").Failed)
	})

	t.Run("a span that only partly covers a window excuses nothing in it", func(t *testing.T) {
		opts := SLAContractOptions{UTCOffsetMinutes: 480,
			Windows: mustWindows(t, `[{"start":"2026-02-10T10:01:00+08:00","end":"2026-02-10T10:30:00+08:00"}]`),
			Outages: mustOutages(t, `[{"vendor":"anthropic","start":"2026-02-10T09:00:00+08:00","end":"2026-02-10T10:04:00+08:00","source":"s"}]`)}
		result, err := ComputeSLAContract("Kingdee", "2026-02", "", opts, now)
		require.NoError(t, err)
		assert.EqualValues(t, 5, modelResult(t, result, "claude-sonnet-4-5").Failed)
		assert.EqualValues(t, 3, modelResult(t, result, "gpt-5").Failed)
		assert.Empty(t, result.Exclusions)
	})

	t.Run("maintenance excuses every failure in a window it covers, for the groups it names", func(t *testing.T) {
		opts := SLAContractOptions{UTCOffsetMinutes: 480, Windows: mustWindows(t,
			`[{"start":"2026-02-10T10:00:00+08:00","end":"2026-02-10T10:30:00+08:00","groups":["Kingdee"],"models":["claude-sonnet-4-5"]}]`)}
		result, err := ComputeSLAContract("Kingdee", "2026-02", "", opts, now)
		require.NoError(t, err)
		claude := modelResult(t, result, "claude-sonnet-4-5")
		assert.EqualValues(t, 0, claude.Failed)
		assert.EqualValues(t, 5, claude.ExcludedFailures[model.SLAExclusionMaintenance])
		assert.EqualValues(t, 3, modelResult(t, result, "gpt-5").Failed)

		other, err := ComputeSLAContract("Kingdee", "2026-02", "", SLAContractOptions{UTCOffsetMinutes: 480, Windows: mustWindows(t,
			`[{"start":"2026-02-10T10:00:00+08:00","end":"2026-02-10T10:30:00+08:00","groups":["SomeoneElse"]}]`)}, now)
		require.NoError(t, err)
		assert.EqualValues(t, 5, modelResult(t, other, "claude-sonnet-4-5").Failed)
	})
}

func TestTheCustomerReportNamesNoUpstream(t *testing.T) {
	db := setupSLAContractDB(t)
	at := time.Date(2026, 2, 10, 10, 2, 0, 0, utc8)
	writeSLALogs(t, db, "Kingdee",
		slaLogBatch{"gpt-5", at, 9137, slaOK, 5},
		slaLogBatch{"gpt-5", at, 9137, sla502, 2},
		slaLogBatch{"gpt-5", at.Add(time.Hour), 9137, sla502, 1},
	)
	now := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	aggregateAll(t, now)
	opts := SLAContractOptions{UTCOffsetMinutes: 480, Outages: mustOutages(t,
		`[{"vendor":"openai","channel_ids":[9137],"start":"2026-02-10T11:00:00+08:00","end":"2026-02-10T11:10:00+08:00","source":"https://status.secret-supplier.example/i/1"}]`)}
	result, err := ComputeSLAContract("Kingdee", "2026-02", "", opts, now)
	require.NoError(t, err)

	report := BuildSLAContractCustomerReport(result)
	asJSON, err := common.Marshal(report)
	require.NoError(t, err)
	asCSV, err := SLAContractCustomerReportCSV(report)
	require.NoError(t, err)
	for name, body := range map[string]string{"json": string(asJSON), "csv": string(asCSV)} {
		for _, secret := range []string{"9137", "secret-upstream-model", "Secret Supplier", "secret-supplier.example", "status.", "openai", "channel", "upstream_model", "base_url", "vendor"} {
			assert.NotContains(t, body, secret, "%s report leaks %q", name, secret)
		}
		assert.Contains(t, body, "gpt-5", "%s: the customer's own model name", name)
		assert.Contains(t, body, "published_global_provider_outage", name)
	}
	require.Len(t, report.Models, 1)
	assert.EqualValues(t, 2, report.Models[0].FailedRequests, "the outage excused the 11:02 failure")
	assert.Equal(t, "2026-02-10T10:05:00+08:00", report.Models[0].FailureWindows[0].End)
}

func TestSLAAlertsAtTheirThresholds(t *testing.T) {
	db := setupSLAContractDB(t)
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, utc8)
	// 10 days into March: 2880 windows elapsed.
	now := start.Add(10 * 24 * time.Hour)
	failedWindows := func(group string, n int, valid int, failed int, offset time.Duration) {
		for i := 0; i < n; i++ {
			at := start.Add(offset + time.Duration(i)*5*time.Minute)
			writeSLALogs(t, db, group, slaLogBatch{"gpt-5", at, 9137, slaOK, valid - failed}, slaLogBatch{"gpt-5", at, 9137, sla502, failed})
		}
	}
	// 1 - 5/2880 = 99.826%: fine. 1 - 6/2880 = 99.79%: warning.
	// 1 - 15/2880 = 99.479%: critical.
	failedWindows("Fine", 5, 5, 5, 0)
	failedWindows("Warn", 6, 5, 5, 0)
	failedWindows("Crit", 15, 5, 5, 0)
	// The last day: one window at exactly 5% (not above), one at 10%.
	failedWindows("Windows", 1, 20, 1, 9*24*time.Hour+time.Hour)
	failedWindows("Windows", 1, 20, 2, 9*24*time.Hour+2*time.Hour)
	aggregateAll(t, now.Add(time.Minute))

	opts := SLAContractOptions{UTCOffsetMinutes: 480}
	_, results, err := SLAContractMonth("2026-03", opts, now)
	require.NoError(t, err)
	kinds := map[string][]string{}
	for _, result := range results {
		for _, alert := range EvaluateSLAContractAlerts(result, DefaultSLAAlertThresholds(), now.Add(-24*time.Hour).Unix()) {
			kinds[result.Group] = append(kinds[result.Group], string(alert.Severity)+":"+alert.Kind)
		}
	}
	assert.Empty(t, kinds["Fine"], "99.826% to date, and its bad windows were not in the last day")
	assert.Contains(t, kinds["Warn"], "warning:sla-below-warning")
	assert.Contains(t, kinds["Crit"], "critical:sla-below-commitment")
	assert.Equal(t, []string{"warning:sla-window-error-rate"}, kinds["Windows"])
}

func TestAggregatorCountsEachRowOnce(t *testing.T) {
	db := setupSLAContractDB(t)
	now := time.Date(2026, 2, 20, 0, 0, 0, 0, time.UTC)
	at := now.Add(-time.Hour)
	writeSLALogs(t, db, "Kingdee", slaLogBatch{"gpt-5", at, 9137, slaOK, 3}, slaLogBatch{"gpt-5", at, 9137, sla502, 1})
	// A refusal counter row stands for count requests.
	require.NoError(t, db.Create(&model.Log{Type: model.LogTypeError, CreatedAt: at.Unix(), ModelName: "gpt-5", Group: "Kingdee", TokenId: 7,
		Other: `{"rejected":true,"status_code":429,"sla":{"final":false,"aggregate":true,"count":40,"status":429,"refused_by":"rate_limit_user"}}`}).Error)
	// Too young to be read yet.
	writeSLALogs(t, db, "Kingdee", slaLogBatch{"gpt-5", now.Add(-5 * time.Second), 9137, slaOK, 1})

	_, _, err := AggregateSLAContract(now)
	require.NoError(t, err)
	_, _, err = AggregateSLAContract(now)
	require.NoError(t, err)

	rows, err := model.SumSLAContractWindows("Kingdee", "", 0, now.Unix()+3600)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.EqualValues(t, 3, rows[0].Ok)
	assert.EqualValues(t, 1, rows[0].FailedUpstreamError)
	assert.EqualValues(t, 40, rows[0].UserRateLimit)

	_, _, err = AggregateSLAContract(now.Add(time.Minute))
	require.NoError(t, err)
	rows, err = model.SumSLAContractWindows("Kingdee", "", 0, now.Unix()+3600)
	require.NoError(t, err)
	var ok int64
	for _, r := range rows {
		ok += r.Ok
	}
	assert.EqualValues(t, 4, ok, "the young row is counted once it settles")
}

// Refusals sent before the key was read, and the refusal counter's overflow,
// name no customer. They are counted for the operator and never added to a
// customer's figure.
func TestUnattributedPlatformRefusalsAreShownButBelongToNoCustomer(t *testing.T) {
	db := setupSLAContractDB(t)
	at := time.Date(2026, 2, 10, 10, 2, 0, 0, utc8)
	writeSLALogs(t, db, "Kingdee", slaLogBatch{"gpt-5", at, 9137, slaOK, 5})
	for _, other := range []string{
		`{"rejected":true,"status_code":503,"error_code":"server_busy","sla":{"final":false,"aggregate":true,"count":7,"status":503,"upstream_kind":"not_sent","refused_by":"overload","window_s":60}}`,
		`{"rejected":true,"status_code":503,"error_code":"refusal_counter_overflow","sla":{"final":false,"aggregate":true,"count":3,"status":503,"upstream_kind":"not_sent","refused_by":"no_channel","window_s":60}}`,
		// An overflow of the caller's own refusals is not platform shedding.
		`{"rejected":true,"status_code":401,"error_code":"refusal_counter_overflow","sla":{"final":false,"aggregate":true,"count":11,"status":401,"upstream_kind":"not_sent","refused_by":"auth","window_s":60}}`,
	} {
		require.NoError(t, db.Create(&model.Log{Type: model.LogTypeError, CreatedAt: at.Unix(), Other: other}).Error)
	}
	now := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	aggregateAll(t, now)

	overview, err := BuildSLAContractOverview("2026-02", now)
	require.NoError(t, err)
	assert.EqualValues(t, 10, overview.UnattributedRefusals)
	require.Len(t, overview.Unattributed, 1)
	assert.Equal(t, "2026-02-10T10:00:00+08:00", overview.Unattributed[0].Start)
	assert.Equal(t, map[string]int64{SLAClassFailedPlatform: 7, SLAClassFailedNoChannel: 3}, overview.Unattributed[0].Reasons)
	require.Len(t, overview.Rows, 1, "no customer line for the empty group")
	assert.Equal(t, "Kingdee", overview.Rows[0].Group)
	assert.EqualValues(t, 0, overview.Rows[0].Failed)

	_, err = ComputeSLAContract("", "2026-02", "", SLAContractOptions{UTCOffsetMinutes: 480}, now)
	assert.Error(t, err, "nobody can ask for the empty group's figure")
}

func TestRollupStalenessIsCursorLagAndTickAgeNotTheLastRowsAge(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	running := SLAContractAggregatorState{Running: true, StartedAt: now.Unix() - 86400, LastSuccessAt: now.Unix() - 60,
		// A quiet hour: the last row read is two hours old.
		DataThroughTs: now.Unix() - 7200}
	cases := []struct {
		name  string
		in    SLARollupInputs
		check string
		alert bool
	}{
		{"a quiet hour with the cursor at the end is not stale", SLARollupInputs{IsMaster: true, State: running, MaxLogId: 500, Cursor: 500}, "ok", false},
		{"rows far past the cursor are stale", SLARollupInputs{IsMaster: true, State: running, MaxLogId: 500 + slaRollupMaxLagRows + 1, Cursor: 500}, "behind", true},
		{"no completed tick for over an hour is stale",
			SLARollupInputs{IsMaster: true, State: SLAContractAggregatorState{Running: true, StartedAt: now.Unix() - 86400, LastSuccessAt: now.Unix() - 3601}, MaxLogId: 10, Cursor: 10}, "behind", true},
		{"just started, no tick yet",
			SLARollupInputs{IsMaster: true, State: SLAContractAggregatorState{Running: true, StartedAt: now.Unix() - 30}, MaxLogId: 900, Cursor: 0}, "pending", false},
		{"started long ago and never completed a tick",
			SLARollupInputs{IsMaster: true, State: SLAContractAggregatorState{Running: true, StartedAt: now.Unix() - 7200, LastError: "boom"}}, "behind", true},
		{"not the master node", SLARollupInputs{IsMaster: false, State: running}, "skipped", false},
		{"aggregator switched off", SLARollupInputs{IsMaster: true}, "skipped", false},
	}
	for _, tc := range cases {
		check, alert := EvaluateSLARollupHealth(tc.in, now)
		assert.True(t, strings.HasPrefix(check, tc.check), "%s: %s", tc.name, check)
		assert.Equal(t, tc.alert, alert != nil, tc.name)
	}
}
