/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// isolateRefusalCounts gives the test its own counter and keeps the flusher
// goroutine from starting; the test flushes by hand.
func isolateRefusalCounts(t *testing.T) {
	t.Helper()
	previousCounts, previousFlusher := refusalCounts, startRefusalCountFlusher
	refusalCounts = &refusalCounter{}
	startRefusalCountFlusher = func() {}
	t.Cleanup(func() { refusalCounts, startRefusalCountFlusher = previousCounts, previousFlusher })
}

func slaOf(t *testing.T, row model.Log) map[string]any {
	t.Helper()
	other, err := common.StrToMap(row.Other)
	require.NoError(t, err)
	sla, ok := other["sla"].(map[string]any)
	require.True(t, ok, "the row carries other.sla")
	return sla
}

func TestARefusalBeforeTheRelayIsTheRequestsFinalRowAndSaysWhy(t *testing.T) {
	for _, tc := range []struct {
		name, key, clientIP, body string
		status                    int
		refusedBy                 string
	}{
		{"the key's IP allow list", rejectedLogFencedKey, rejectedLogStrangerIP, `{"model":"gpt-4o","messages":[]}`,
			http.StatusForbidden, common.SLARefusedAuth},
		{"a model we serve with no channel for this caller", rejectedLogOwnerKey, rejectedLogAllowedIP, `{"model":"claude-held","messages":[]}`,
			http.StatusServiceUnavailable, common.SLARefusedNoChannel},
		{"a model name we do not serve", rejectedLogOwnerKey, rejectedLogAllowedIP, `{"model":"no-such-model","messages":[]}`,
			http.StatusBadRequest, common.SLARefusedBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupRejectedLogFixture(t)
			isolateRefusalCounts(t)
			require.Equal(t, tc.status, f.send(t, http.MethodPost, "/v1/chat/completions", tc.key, tc.clientIP, tc.body, ""))

			rows := f.logs(t)
			require.Len(t, rows, 1)
			sla := slaOf(t, rows[0])
			assert.Equal(t, true, sla["final"])
			assert.EqualValues(t, tc.status, sla["status"])
			assert.Equal(t, tc.refusedBy, sla["refused_by"])
			assert.EqualValues(t, 0, sla["attempts"])
			assert.Equal(t, common.SLAUpstreamNotSent, sla["upstream_kind"])
			assert.Nil(t, sla["upstream_status"])
			assert.Nil(t, sla["upstream_model"])
		})
	}
}

func TestWhichRefusalEachStatusAndCodeIs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		status int
		code   string
		want   string
	}{
		{http.StatusUnauthorized, "", common.SLARefusedAuth},
		{http.StatusForbidden, "access_denied", common.SLARefusedAuth},
		{http.StatusForbidden, "insufficient_user_quota", common.SLARefusedBalance},
		{http.StatusConflict, "insufficient_user_quota", common.SLARefusedBalance},
		{http.StatusForbidden, "pre_consume_token_quota_failed", common.SLARefusedBalance},
		{http.StatusBadRequest, "invalid_request", common.SLARefusedBadRequest},
		{http.StatusRequestEntityTooLarge, "read_request_body_failed", common.SLARefusedBadRequest},
		{http.StatusBadRequest, "model_not_found", common.SLARefusedBadRequest},
		{http.StatusServiceUnavailable, "model_not_found", common.SLARefusedNoChannel},
		{http.StatusInternalServerError, "get_channel_failed", common.SLARefusedNoChannel},
		{http.StatusTooManyRequests, "", common.SLARefusedRateLimitUser},
		{http.StatusTooManyRequests, "user_rate_limit_exceeded", common.SLARefusedRateLimitUser},
		{http.StatusTooManyRequests, "rate_limit_exceeded", common.SLARefusedRateLimitChannel},
		{http.StatusInternalServerError, "sensitive_words_detected", common.SLARefusedContentFilter},
		{http.StatusServiceUnavailable, "server_busy", common.SLARefusedOverload},
		{http.StatusServiceUnavailable, "system_cpu_overloaded", common.SLARefusedOverload},
		// A 5xx of our own that is none of the above is a fault, not a refusal.
		{http.StatusInternalServerError, "", ""},
		{http.StatusInternalServerError, "count_token_failed", ""},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		assert.Equal(t, tc.want, SLARefusedBy(c, tc.status, tc.code), "%d %q", tc.status, tc.code)
	}
}

// The Claude-format channel refusal carries no code, so the two limits are
// told apart by what the limiter noted.
func TestAChannelLimitRefusalSaysWhoseLimitItWasOnTheMessagesAPIToo(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, path, nil)
		hard := ChannelHardRateLimitedError(c, "claude-fable-5")
		assert.Equal(t, common.SLARefusedRateLimitChannel, SLARefusedBy(c, hard.StatusCode, string(hard.GetErrorCode())), path)

		c, _ = gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, path, nil)
		user := ChannelUserRateLimitedError(c, "claude-fable-5")
		assert.Equal(t, common.SLARefusedRateLimitUser, SLARefusedBy(c, user.StatusCode, string(user.GetErrorCode())), path)
	}
}

func TestRefusalsPastTheRowCapAreCountedAndWrittenAsOneRow(t *testing.T) {
	f := setupRejectedLogFixture(t)
	isolateRefusalCounts(t)
	now := time.Date(2026, 12, 3, 10, 0, 30, 0, time.UTC)
	previousClock := rejectedRequestLogClock
	rejectedRequestLogClock = func() time.Time { return now }
	t.Cleanup(func() { rejectedRequestLogClock = previousClock })
	var fenced model.Token
	require.NoError(t, f.db.Where("name = ?", "fenced").First(&fenced).Error)
	rejectedRequestLogs = &rejectedRequestLogLimiter{window: now.Unix() / 60, counts: map[int]int{fenced.Id: rejectedRequestLogsPerTokenPerMinute - 1}}

	for i := 0; i < 4; i++ {
		require.Equal(t, http.StatusForbidden, f.send(t, http.MethodPost, "/v1/chat/completions", rejectedLogFencedKey,
			rejectedLogStrangerIP, `{"model":"gpt-4o"}`, ""))
	}
	require.Len(t, f.logs(t), 1, "one row under the cap; the other three are not written per request")

	flushRefusalCounts()
	rows := f.logs(t)
	require.Len(t, rows, 2, "and they are not lost: one row stands for all three")
	summary := rows[1]
	assert.Equal(t, model.LogTypeError, summary.Type)
	assert.Equal(t, f.userId, summary.UserId)
	assert.Equal(t, fenced.Id, summary.TokenId)
	assert.Equal(t, "3 requests refused without a row of their own (HTTP 403)", summary.Content)
	sla := slaOf(t, summary)
	assert.Equal(t, false, sla["final"], "a count is not a request")
	assert.Equal(t, true, sla["aggregate"])
	assert.EqualValues(t, 3, sla["count"])
	assert.EqualValues(t, http.StatusForbidden, sla["status"])
	assert.Equal(t, common.SLARefusedAuth, sla["refused_by"])
	assert.EqualValues(t, 60, sla["window_s"])

	flushRefusalCounts()
	assert.Len(t, f.logs(t), 2, "a flush with nothing counted writes nothing")
}

func TestOverloadRefusalsBeforeAuthAreCountedNotLoggedPerRequest(t *testing.T) {
	f := setupRejectedLogFixture(t)
	isolateRefusalCounts(t)
	withRelayLimit(t, 1, func() {
		engine := gin.New()
		engine.POST("/v1/chat/completions", func(c *gin.Context) {
			// One request already holds the only permit.
			inFlightRelays.Add(1)
			defer inFlightRelays.Add(-1)
			RelayConcurrencyLimit()(c)
		})
		for i := 0; i < 5; i++ {
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
			require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
		}
	})
	require.Empty(t, f.logs(t), "the overload path writes nothing while it is refusing")

	flushRefusalCounts()
	rows := f.logs(t)
	require.Len(t, rows, 1)
	assert.Zero(t, rows[0].UserId, "no key was read, so the row has no owner")
	assert.Empty(t, rows[0].ModelName, "nor was the body, so it has no model")
	sla := slaOf(t, rows[0])
	assert.Equal(t, false, sla["final"])
	assert.Equal(t, true, sla["aggregate"])
	assert.EqualValues(t, 5, sla["count"])
	assert.EqualValues(t, http.StatusServiceUnavailable, sla["status"])
	assert.Equal(t, common.SLARefusedOverload, sla["refused_by"])
	other, err := common.StrToMap(rows[0].Other)
	require.NoError(t, err)
	assert.Equal(t, "server_busy", other["error_code"])
}

func TestTheRefusalCounterCannotGrowWithTheCallersModelNames(t *testing.T) {
	isolateRefusalCounts(t)
	for i := 0; i < refusalCountMaxKeys+250; i++ {
		refusalCounts.add(refusalCountKey{userId: 1, tokenId: 1, model: fmt.Sprintf("invented-model-%d", i),
			status: http.StatusBadRequest, code: "model_not_found", refusedBy: common.SLARefusedBadRequest})
	}
	counts := refusalCounts.drain()
	assert.Len(t, counts, refusalCountMaxKeys+1, "everything past the cap folds into one key")
	total := 0
	for _, count := range counts {
		total += count
	}
	assert.Equal(t, refusalCountMaxKeys+250, total, "and nothing is dropped from the count")
	assert.Equal(t, 250, counts[refusalCountKey{status: http.StatusBadRequest, code: refusalCountOverflow, refusedBy: common.SLARefusedBadRequest}])
}

func TestNoRefusalCountRowsWhenErrorRowsAreOff(t *testing.T) {
	f := setupRejectedLogFixture(t)
	isolateRefusalCounts(t)
	constant.ErrorLogEnabled = false
	countOverloadRefusal("server_busy")
	flushRefusalCounts()
	assert.Empty(t, f.logs(t))
}

func TestRecordingAPanicNeverPanicsAndOnlyWritesForARelayRequest(t *testing.T) {
	f := setupRejectedLogFixture(t)
	isolateRefusalCounts(t)
	gin.SetMode(gin.TestMode)

	assert.NotPanics(t, func() { RecordRelayPanic(nil, "boom") })

	bare, _ := gin.CreateTestContext(httptest.NewRecorder())
	assert.NotPanics(t, func() { RecordRelayPanic(bare, "boom") }, "a context with no request")

	notRelay, _ := gin.CreateTestContext(httptest.NewRecorder())
	notRelay.Request = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	RecordRelayPanic(notRelay, "boom")
	assert.Empty(t, f.logs(t), "a panic outside the relay has no outcome and writes no usage-log row")

	relay, _ := gin.CreateTestContext(httptest.NewRecorder())
	relay.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	common.SLAOutcomeOf(relay)
	// A write that itself blows up must not escape the recover handler.
	previousWrite := runRejectedRequestLogWrite
	runRejectedRequestLogWrite = func(func()) { panic("the log write failed") }
	assert.NotPanics(t, func() { RecordRelayPanic(relay, "boom") })
	runRejectedRequestLogWrite = previousWrite

	again, _ := gin.CreateTestContext(httptest.NewRecorder())
	again.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	common.SLAOutcomeOf(again)
	RecordRelayPanic(again, "boom")
	RecordRelayPanic(again, "boom")
	rows := f.logs(t)
	require.Len(t, rows, 1, "one final row, however often the handler is reached")
	assert.Equal(t, true, slaOf(t, rows[0])["panic"])
}

func TestTheUnwiredRelayPanicMiddlewareWritesTheRowToo(t *testing.T) {
	f := setupRejectedLogFixture(t)
	isolateRefusalCounts(t)
	engine := gin.New()
	engine.POST("/v1/chat/completions", RelayPanicRecover(), func(c *gin.Context) {
		common.SLAOutcomeOf(c)
		panic("boom")
	})
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
	require.Equal(t, http.StatusInternalServerError, recorder.Code)
	rows := f.logs(t)
	require.Len(t, rows, 1)
	sla := slaOf(t, rows[0])
	assert.Equal(t, true, sla["final"])
	assert.Equal(t, true, sla["panic"])
	assert.EqualValues(t, http.StatusInternalServerError, sla["status"])
}
