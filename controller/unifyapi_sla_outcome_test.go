/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// UNIFYAPI-FORK: one final-outcome row per client request, driven through the
// real middleware chain and controller.Relay against upstreams that are
// httptest servers. What is asserted is the `logs` rows an SLA calculator
// would read.

const slaTestKey = "slatestkeyslatestkeyslatestkeyslatestkeyslatestk"

type slaUpstream struct {
	server *httptest.Server
	calls  int
	answer func(w http.ResponseWriter, r *http.Request)
}

func newSLAUpstream(t *testing.T, answer func(w http.ResponseWriter, r *http.Request)) *slaUpstream {
	t.Helper()
	upstream := &slaUpstream{answer: answer}
	upstream.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstream.calls++
		upstream.answer(w, r)
	}))
	t.Cleanup(upstream.server.Close)
	return upstream
}

func slaAnswerOK(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"gpt-4o",` +
		`"choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],` +
		`"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`))
}

func slaAnswerError(status int, body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

type slaFixture struct {
	db     *gorm.DB
	engine *gin.Engine
	userId int
}

// setupSLAFixture serves gpt-4o from the given upstreams, first one at the
// highest priority, so attempt N goes to upstream N.
func setupSLAFixture(t *testing.T, upstreamURLs ...string) *slaFixture {
	t.Helper()
	require.NoError(t, i18n.Init())
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.User{}, &model.Token{}, &model.Tenant{},
		&model.CustomerWallet{}, &model.Channel{}, &model.Ability{}, &model.Log{}, &model.UserSubscription{}, &model.CreditLot{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	// Switched off and left off: the relay's background goroutines read it
	// after the request has returned, so restoring it would race with them,
	// and no test in this binary has a Redis to talk to.
	common.RedisEnabled = false
	previousCache := common.MemoryCacheEnabled
	previousOptions, previousRatios := common.OptionMap, ratio_setting.GroupRatio2JSONString()
	previousErrorLog, previousRetry := constant.ErrorLogEnabled, common.RetryTimes
	previousConsume, previousStreamingTimeout := common.LogConsumeEnabled, constant.StreamingTimeout
	constant.StreamingTimeout = 30
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.MemoryCacheEnabled = false
	common.OptionMap = map[string]string{}
	constant.ErrorLogEnabled = true
	common.LogConsumeEnabled = true
	common.RetryTimes = 2
	restoreWrites := middleware.WriteRefusalRowsSynchronouslyForTest()
	t.Setenv("LOG_SQL_DSN", "")
	require.NoError(t, model.InitLogDB())
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	ratio_setting.InitRatioSettings()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousRatios))
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetMainDatabaseType(previousType)
		common.SetLogDatabaseType(previousLogType)
		common.MemoryCacheEnabled = previousCache
		common.OptionMap = previousOptions
		constant.ErrorLogEnabled, common.RetryTimes = previousErrorLog, previousRetry
		common.LogConsumeEnabled, constant.StreamingTimeout = previousConsume, previousStreamingTimeout
		restoreWrites()
		_ = sqlDB.Close()
	})

	owner := &model.User{Username: "slaowner", Password: "not-a-real-password", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AffCode: "slaowner", AuthVersion: 1, Quota: 100000000}
	require.NoError(t, db.Create(owner).Error)
	require.NoError(t, db.Create(&model.Token{UserId: owner.Id, Key: slaTestKey, Name: "sla", Status: common.TokenStatusEnabled,
		ExpiredTime: -1, UnlimitedQuota: true}).Error)

	weight := uint(100)
	for i, baseURL := range upstreamURLs {
		id := 9401 + i
		priority := int64(100 - 10*i)
		url := baseURL
		require.NoError(t, db.Create(&model.Channel{Id: id, Type: constant.ChannelTypeOpenAI, Key: "upstream-key", Status: common.ChannelStatusEnabled,
			Name: fmt.Sprintf("upstream-%d", i+1), Weight: &weight, Models: "gpt-4o", Group: "default", Priority: &priority, BaseURL: &url}).Error)
		require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "gpt-4o", ChannelId: id, Enabled: true,
			Priority: &priority, Weight: weight}).Error)
	}

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(middleware.RequestId())
	engine.POST("/v1/chat/completions", middleware.TokenAuth(), middleware.Distribute(), func(c *gin.Context) {
		Relay(c, types.RelayFormatOpenAI)
	})
	return &slaFixture{db: db, engine: engine, userId: owner.Id}
}

func (f *slaFixture) send(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	request.RemoteAddr = "10.0.0.1:40000"
	request.Header.Set("Authorization", "Bearer sk-"+slaTestKey)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	f.engine.ServeHTTP(recorder, request)
	return recorder
}

type slaRow struct {
	Type      int
	RequestId string
	ChannelId int
	Content   string
	Other     map[string]any
	SLA       map[string]any
}

func (f *slaFixture) rows(t *testing.T) []slaRow {
	t.Helper()
	var logs []model.Log
	require.NoError(t, f.db.Order("id").Find(&logs).Error)
	rows := make([]slaRow, 0, len(logs))
	for _, log := range logs {
		other, err := common.StrToMap(log.Other)
		require.NoError(t, err)
		sla, _ := other["sla"].(map[string]any)
		rows = append(rows, slaRow{Type: log.Type, RequestId: log.RequestId, ChannelId: log.ChannelId, Content: log.Content, Other: other, SLA: sla})
	}
	return rows
}

func finalRows(rows []slaRow) []slaRow {
	var final []slaRow
	for _, row := range rows {
		if row.SLA != nil && row.SLA["final"] == true {
			final = append(final, row)
		}
	}
	return final
}

var slaLimitedChannelIds atomic.Int64

func init() { slaLimitedChannelIds.Store(9500) }

const slaChatBody = `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`

func TestASuccessWithoutRetryIsOneFinalRow(t *testing.T) {
	upstream := newSLAUpstream(t, slaAnswerOK)
	f := setupSLAFixture(t, upstream.server.URL)

	response := f.send(t, slaChatBody)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())

	rows := f.rows(t)
	require.Len(t, rows, 1)
	row := rows[0]
	assert.Equal(t, model.LogTypeConsume, row.Type)
	require.NotNil(t, row.SLA)
	assert.Equal(t, true, row.SLA["final"])
	assert.EqualValues(t, 200, row.SLA["status"])
	assert.Equal(t, false, row.SLA["stream_error"])
	assert.EqualValues(t, 1, row.SLA["attempts"])
	assert.Equal(t, []any{float64(9401)}, row.SLA["channels"])
	assert.Equal(t, false, row.SLA["switched"])
	assert.EqualValues(t, 200, row.SLA["upstream_status"])
	assert.Equal(t, common.SLAUpstreamOK, row.SLA["upstream_kind"])
	assert.Equal(t, "gpt-4o", row.SLA["upstream_model"])
	assert.Nil(t, row.SLA["refused_by"])
	for _, key := range []string{"total_ms", "upstream_ms", "gateway_ms"} {
		value, ok := row.SLA[key].(float64)
		require.True(t, ok, "%s is a number", key)
		assert.GreaterOrEqual(t, value, float64(0), key)
	}
	assert.LessOrEqual(t, row.SLA["gateway_ms"].(float64)+row.SLA["upstream_ms"].(float64), row.SLA["total_ms"].(float64))
}

func TestASuccessAfterAFailedAttemptOnAnotherChannelIsFinalOnlyOnTheSuccessRow(t *testing.T) {
	failing := newSLAUpstream(t, slaAnswerError(http.StatusInternalServerError, `{"error":{"message":"upstream exploded","type":"server_error"}}`))
	working := newSLAUpstream(t, slaAnswerOK)
	f := setupSLAFixture(t, failing.server.URL, working.server.URL)

	response := f.send(t, slaChatBody)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, 1, failing.calls)
	require.Equal(t, 1, working.calls)

	rows := f.rows(t)
	require.Len(t, rows, 2)
	attempt, success := rows[0], rows[1]
	assert.Equal(t, attempt.RequestId, success.RequestId)

	assert.Equal(t, model.LogTypeError, attempt.Type)
	assert.Equal(t, 9401, attempt.ChannelId)
	require.NotNil(t, attempt.SLA, "the earlier attempt's row says it is not the outcome")
	assert.Equal(t, false, attempt.SLA["final"])
	assert.EqualValues(t, 1, attempt.SLA["attempt"])
	assert.EqualValues(t, 500, attempt.SLA["upstream_status"])
	assert.Equal(t, common.SLAUpstreamHTTPError, attempt.SLA["upstream_kind"])

	assert.Equal(t, model.LogTypeConsume, success.Type)
	assert.Equal(t, 9402, success.ChannelId)
	assert.Equal(t, true, success.SLA["final"])
	assert.EqualValues(t, 200, success.SLA["status"])
	assert.EqualValues(t, 2, success.SLA["attempts"])
	assert.Equal(t, []any{float64(9401), float64(9402)}, success.SLA["channels"])
	assert.Equal(t, true, success.SLA["switched"])
	assert.EqualValues(t, 200, success.SLA["upstream_status"])
	assert.Equal(t, common.SLAUpstreamOK, success.SLA["upstream_kind"])
	assert.Len(t, finalRows(rows), 1)
}

func TestWhenEveryAttemptFailsOnlyTheLastRowIsFinal(t *testing.T) {
	first := newSLAUpstream(t, slaAnswerError(http.StatusInternalServerError, `{"error":{"message":"first is down","type":"server_error"}}`))
	second := newSLAUpstream(t, slaAnswerError(http.StatusBadGateway, `{"error":{"message":"second is down","type":"server_error"}}`))
	f := setupSLAFixture(t, first.server.URL, second.server.URL)

	response := f.send(t, slaChatBody)
	require.Equal(t, http.StatusBadGateway, response.Code, response.Body.String())
	// RetryTimes is 2: three attempts, the third on the lowest priority again.
	require.Equal(t, 1, first.calls)
	require.Equal(t, 2, second.calls)

	rows := f.rows(t)
	require.Len(t, rows, 3)
	for _, row := range rows[:2] {
		assert.Equal(t, model.LogTypeError, row.Type)
		assert.Equal(t, false, row.SLA["final"])
	}
	last := rows[2]
	assert.Equal(t, model.LogTypeError, last.Type)
	assert.Equal(t, true, last.SLA["final"])
	assert.EqualValues(t, 502, last.SLA["status"])
	assert.EqualValues(t, 3, last.SLA["attempts"])
	assert.Equal(t, []any{float64(9401), float64(9402), float64(9402)}, last.SLA["channels"])
	assert.Equal(t, true, last.SLA["switched"])
	assert.EqualValues(t, 502, last.SLA["upstream_status"])
	assert.Equal(t, common.SLAUpstreamHTTPError, last.SLA["upstream_kind"])
	assert.Equal(t, "gpt-4o", last.SLA["upstream_model"])
	assert.Nil(t, last.SLA["refused_by"], "the upstream failed; we did not refuse")
	assert.EqualValues(t, 502, last.SLA["last_upstream_status"], "the same as upstream_status when the last step was sent")
	assert.Equal(t, common.SLAUpstreamHTTPError, last.SLA["last_upstream_kind"])
	assert.Equal(t, false, last.SLA["stream_error"])
	assert.Len(t, finalRows(rows), 1)
}

func TestAnUpstream4xxIsFinalAtOnceAndKeepsNoQuotedRequestText(t *testing.T) {
	upstream := newSLAUpstream(t, slaAnswerError(http.StatusBadRequest,
		`{"error":{"message":"Invalid value: 'please summarise the Alice Example contract'. Supported values are: 'low' and 'high'.","type":"invalid_request_error","code":"invalid_value"}}`))
	f := setupSLAFixture(t, upstream.server.URL)

	response := f.send(t, slaChatBody)
	require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	require.Equal(t, 1, upstream.calls, "a 400 is not retried")
	assert.Contains(t, response.Body.String(), "Alice Example", "the caller still gets the upstream's own words")

	rows := f.rows(t)
	require.Len(t, rows, 1)
	row := rows[0]
	assert.Equal(t, true, row.SLA["final"])
	assert.EqualValues(t, 400, row.SLA["status"])
	assert.EqualValues(t, 1, row.SLA["attempts"])
	assert.EqualValues(t, 400, row.SLA["upstream_status"])
	assert.Equal(t, common.SLAUpstreamHTTPError, row.SLA["upstream_kind"])
	assert.Nil(t, row.SLA["refused_by"])

	assert.NotContains(t, row.Content, "Alice")
	assert.Contains(t, row.Content, "status_code=400")
	assert.Contains(t, row.Content, "'low'", "an enum value is kept")
	assert.EqualValues(t, 400, row.Other["status_code"])
	assert.Equal(t, "invalid_value", row.Other["error_code"])
}

func TestAnUpstreamThatCannotBeReachedIsAConnectError(t *testing.T) {
	gone := newSLAUpstream(t, slaAnswerOK)
	gone.server.Close()
	f := setupSLAFixture(t, gone.server.URL)

	response := f.send(t, slaChatBody)
	require.Equal(t, http.StatusInternalServerError, response.Code, response.Body.String())

	rows := f.rows(t)
	require.Len(t, rows, 3, "a transport failure is retried")
	final := finalRows(rows)
	require.Len(t, final, 1)
	last := final[0]
	assert.Equal(t, rows[2].SLA, last.SLA, "the final row is the last attempt's")
	assert.EqualValues(t, 500, last.SLA["status"])
	assert.EqualValues(t, 3, last.SLA["attempts"])
	assert.Equal(t, false, last.SLA["switched"], "three attempts, one channel")
	assert.Nil(t, last.SLA["upstream_status"], "no HTTP response came back")
	assert.Equal(t, common.SLAUpstreamConnectError, last.SLA["upstream_kind"])
	assert.Equal(t, common.SLAUpstreamConnectError, rows[0].SLA["upstream_kind"])
	assert.NotNil(t, last.SLA["gateway_ms"], "the request was sent, so the time before it is known")
}

func TestACallerWhoHangsUpWhileWeWaitIsClientGone(t *testing.T) {
	reached, release := make(chan struct{}), make(chan struct{})
	upstream := newSLAUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		close(reached)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	t.Cleanup(func() { close(release) })
	f := setupSLAFixture(t, upstream.server.URL)

	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()
	request = request.WithContext(ctx)
	request.RemoteAddr = "10.0.0.1:40000"
	request.Header.Set("Authorization", "Bearer sk-"+slaTestKey)
	request.Header.Set("Content-Type", "application/json")
	go func() {
		<-reached
		cancel()
	}()
	f.engine.ServeHTTP(httptest.NewRecorder(), request)

	rows := f.rows(t)
	require.Len(t, rows, 1, "nobody is waiting, so there is no retry")
	assert.Equal(t, true, rows[0].SLA["final"])
	assert.Equal(t, common.SLAUpstreamClientGone, rows[0].SLA["upstream_kind"])
	assert.Nil(t, rows[0].SLA["upstream_status"])
}

func TestAStreamThatFailsAfterItStartedKeepsStatus200AndSaysStreamError(t *testing.T) {
	upstream := newSLAUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"hel"}}]}` + "\n\n"))
		w.(http.Flusher).Flush()
		_, _ = w.Write([]byte(`data: {"error":{"message":"The server had an error while processing your request","type":"server_error","code":"server_error"}}` + "\n\n"))
		w.(http.Flusher).Flush()
	})
	f := setupSLAFixture(t, upstream.server.URL)

	response := f.send(t, `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	require.Equal(t, http.StatusOK, response.Code, "the 200 was already sent when the stream failed")

	rows := f.rows(t)
	require.Len(t, rows, 1)
	row := rows[0]
	assert.Equal(t, model.LogTypeConsume, row.Type)
	streamStatus, _ := row.Other["stream_status"].(map[string]any)
	require.NotNil(t, streamStatus)
	require.Equal(t, "error", streamStatus["status"], "the existing in-stream detection saw it")
	assert.Equal(t, true, row.SLA["final"])
	assert.EqualValues(t, 200, row.SLA["status"])
	assert.Equal(t, true, row.SLA["stream_error"])
	assert.Equal(t, common.SLAUpstreamOK, row.SLA["upstream_kind"])
}

func TestRequestsWeRefuseInsideTheRelayGetAFinalRowThatSaysWhy(t *testing.T) {
	for _, tc := range []struct {
		name      string
		prepare   func(t *testing.T, f *slaFixture)
		body      string
		status    int
		refusedBy string
	}{
		{
			name:      "a body the relay cannot use",
			body:      `{"model":"gpt-4o","messages":[]}`,
			status:    http.StatusBadRequest,
			refusedBy: common.SLARefusedBadRequest,
		},
		{
			name: "a balance that does not cover the request",
			prepare: func(t *testing.T, f *slaFixture) {
				require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", f.userId).Update("quota", 0).Error)
			},
			body:      slaChatBody,
			status:    http.StatusForbidden,
			refusedBy: common.SLARefusedBalance,
		},
		{
			name: "a prompt our own word filter stops",
			prepare: func(t *testing.T, f *slaFixture) {
				previousEnabled, previousPrompt, previousWords := setting.CheckSensitiveEnabled, setting.CheckSensitiveOnPromptEnabled, setting.SensitiveWords
				setting.CheckSensitiveEnabled, setting.CheckSensitiveOnPromptEnabled = true, true
				setting.SensitiveWords = []string{"forbiddenword"}
				t.Cleanup(func() {
					setting.CheckSensitiveEnabled, setting.CheckSensitiveOnPromptEnabled, setting.SensitiveWords = previousEnabled, previousPrompt, previousWords
				})
			},
			body:      `{"model":"gpt-4o","messages":[{"role":"user","content":"say forbiddenword"}]}`,
			status:    http.StatusInternalServerError,
			refusedBy: common.SLARefusedContentFilter,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := newSLAUpstream(t, slaAnswerOK)
			f := setupSLAFixture(t, upstream.server.URL)
			if tc.prepare != nil {
				tc.prepare(t, f)
			}

			response := f.send(t, tc.body)
			require.Equal(t, tc.status, response.Code, response.Body.String())
			require.Zero(t, upstream.calls, "nothing was sent upstream")

			rows := f.rows(t)
			require.Len(t, rows, 1, "a refusal inside the relay wrote no row before")
			row := rows[0]
			assert.Equal(t, model.LogTypeError, row.Type)
			assert.Equal(t, true, row.Other["rejected"])
			assert.Equal(t, true, row.SLA["final"])
			assert.EqualValues(t, tc.status, row.SLA["status"])
			assert.EqualValues(t, 0, row.SLA["attempts"])
			assert.Equal(t, []any{}, row.SLA["channels"])
			assert.Equal(t, common.SLAUpstreamNotSent, row.SLA["upstream_kind"])
			assert.Nil(t, row.SLA["upstream_status"])
			assert.Nil(t, row.SLA["gateway_ms"], "nothing was sent, so there is no time-before-sending")
			assert.Nil(t, row.SLA["last_upstream_status"], "no attempt was ever sent")
			assert.Nil(t, row.SLA["last_upstream_kind"])
			assert.Equal(t, tc.refusedBy, row.SLA["refused_by"])
			assert.NotContains(t, row.Content, "forbiddenword")
		})
	}
}

func TestARetryThatFindsOnlyAFullChannelIsRefusedByTheChannelLimit(t *testing.T) {
	upstream := newSLAUpstream(t, slaAnswerError(http.StatusInternalServerError, `{"error":{"message":"down","type":"server_error"}}`))
	f := setupSLAFixture(t, upstream.server.URL)
	// The limiter's minute window is process memory keyed by channel id, so
	// the channel gets an id no earlier run of this test has used.
	channelId := int(slaLimitedChannelIds.Add(1))
	require.NoError(t, f.db.Model(&model.Channel{}).Where("id = ?", 9401).
		Updates(map[string]any{"id": channelId, "rate_limit_rpm": 1, "settings": `{"hard_rate_limit":true}`}).Error)
	require.NoError(t, f.db.Model(&model.Ability{}).Where("channel_id = ?", 9401).Update("channel_id", channelId).Error)

	response := f.send(t, slaChatBody)
	require.Equal(t, http.StatusTooManyRequests, response.Code, response.Body.String())
	require.Equal(t, 1, upstream.calls)

	rows := f.rows(t)
	require.Len(t, rows, 2)
	attempt, refusal := rows[0], rows[1]
	assert.Equal(t, false, attempt.SLA["final"], "the client did not receive the 500")
	assert.Equal(t, true, refusal.SLA["final"])
	assert.EqualValues(t, 429, refusal.SLA["status"])
	assert.EqualValues(t, 1, refusal.SLA["attempts"])
	assert.Equal(t, common.SLARefusedRateLimitChannel, refusal.SLA["refused_by"])
	// The final step is our refusal and sent nothing, so the row says that of
	// itself; what attempt 1 got is kept beside it, not mixed into it.
	assert.Equal(t, common.SLAUpstreamNotSent, refusal.SLA["upstream_kind"])
	assert.Nil(t, refusal.SLA["upstream_status"])
	assert.EqualValues(t, 500, refusal.SLA["last_upstream_status"], "the last answer an upstream gave")
	assert.Equal(t, common.SLAUpstreamHTTPError, refusal.SLA["last_upstream_kind"])
	assert.EqualValues(t, 500, attempt.SLA["upstream_status"], "and the attempt's own row still has it")
	assert.Nil(t, refusal.Other["rejected"], "an attempt was made, so this is not a pre-relay refusal")
}

func TestARelayThatPanicsStillWritesItsFinalRow(t *testing.T) {
	upstream := newSLAUpstream(t, func(http.ResponseWriter, *http.Request) {
		// Reached, then the relay blows up reading what it sent: stands in
		// for any nil dereference inside an adaptor.
	})
	f := setupSLAFixture(t, upstream.server.URL)
	engine := gin.New()
	// The same recovery main.go installs, outermost.
	engine.Use(gin.CustomRecovery(func(c *gin.Context, err any) {
		middleware.RecordRelayPanic(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"type": "new_api_panic"}})
	}))
	engine.Use(middleware.RequestId())
	engine.POST("/v1/chat/completions", middleware.TokenAuth(), middleware.Distribute(), func(c *gin.Context) {
		common.SLAOutcomeOf(c).BeginAttempt(9401)
		panic(fmt.Sprintf("nil map while handling prompt %q", "what is the home address of Wanjiru Kamau"))
	})
	f.engine = engine

	response := f.send(t, slaChatBody)
	require.Equal(t, http.StatusInternalServerError, response.Code)

	rows := f.rows(t)
	require.Len(t, rows, 1, "a panic used to leave no row at all")
	row := rows[0]
	assert.Equal(t, model.LogTypeError, row.Type)
	assert.Equal(t, true, row.SLA["final"])
	assert.Equal(t, true, row.SLA["panic"])
	assert.EqualValues(t, 500, row.SLA["status"])
	assert.EqualValues(t, 1, row.SLA["attempts"])
	assert.Equal(t, common.SLAUpstreamNotSent, row.SLA["upstream_kind"])
	assert.Nil(t, row.SLA["refused_by"], "a crash is a fault of ours, not a refusal")
	assert.Equal(t, "panic", row.Other["error_code"])
	assert.Nil(t, row.Other["rejected"])
	assert.Contains(t, row.Content, "status_code=500, panic: nil map while handling prompt")
	assert.NotContains(t, row.Content, "Wanjiru", "what the panic value quoted is not kept")
}

func TestAnOrdinaryRowHasNoPanicKey(t *testing.T) {
	upstream := newSLAUpstream(t, slaAnswerOK)
	f := setupSLAFixture(t, upstream.server.URL)
	require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
	rows := f.rows(t)
	require.Len(t, rows, 1)
	assert.NotContains(t, rows[0].SLA, "panic")
	assert.EqualValues(t, 200, rows[0].SLA["last_upstream_status"])
	assert.Equal(t, common.SLAUpstreamOK, rows[0].SLA["last_upstream_kind"])
}
