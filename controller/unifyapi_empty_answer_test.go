/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UNIFYAPI-FORK: an upstream answer with nothing in it, driven through
// TokenAuth -> Distribute -> Relay. Upstream N is the channel attempt N goes to.

func setRetryEmptyAnswer(t *testing.T, on bool) {
	t.Helper()
	options := map[string]string{}
	if on {
		options[operation_setting.OptionGroupRetryPolicy] = `{"default":{"retry_empty_answer":true}}`
	}
	setResilience(t, options)
}

func setupEmptyAnswerFixture(t *testing.T, channelType int, upstreams ...*slaUpstream) *slaFixture {
	t.Helper()
	urls := make([]string, 0, len(upstreams))
	for _, upstream := range upstreams {
		urls = append(urls, upstream.server.URL)
	}
	f := setupSLAFixture(t, urls...)
	require.NoError(t, f.db.Model(&model.Channel{}).Where("1 = 1").Update("type", channelType).Error)
	for path, format := range map[string]types.RelayFormat{
		"/v1/messages":         types.RelayFormatClaude,
		"/v1/responses":        types.RelayFormatOpenAIResponses,
		"/v1beta/models/*path": types.RelayFormatGemini,
	} {
		f.engine.POST(path, middleware.TokenAuth(), middleware.Distribute(), func(c *gin.Context) { Relay(c, format) })
	}
	return f
}

func (f *slaFixture) post(t *testing.T, path string, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.RemoteAddr = "10.0.0.1:40000"
	request.Header.Set("Authorization", "Bearer sk-"+slaTestKey)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	f.engine.ServeHTTP(recorder, request)
	return recorder
}

// charged is what the request took from the user, and what its log rows say.
func (f *slaFixture) charged(t *testing.T) (fromUser int, onRows int) {
	t.Helper()
	var user model.User
	require.NoError(t, f.db.First(&user, f.userId).Error)
	var logs []model.Log
	require.NoError(t, f.db.Find(&logs).Error)
	for _, log := range logs {
		onRows += log.Quota
	}
	return 100000000 - user.Quota, onRows
}

func answerWith(contentType string, body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write([]byte(body))
	}
}

func sse(frames ...string) string {
	return "data: " + strings.Join(frames, "\n\ndata: ") + "\n\n"
}

const (
	openAIStreamBody = `{"model":"gpt-4o","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`
	claudeBody       = `{"model":"gpt-4o","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`
	claudeStreamBody = `{"model":"gpt-4o","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"hi"}]}`
	geminiBody       = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`
	responsesBody    = `{"model":"gpt-4o","input":"hi"}`
	responsesStream  = `{"model":"gpt-4o","input":"hi","stream":true}`
)

var (
	openAIEmpty = answerWith("application/json", `{"id":"chatcmpl-0","object":"chat.completion","created":1,"model":"gpt-4o",`+
		`"choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"content_filter"}],`+
		`"usage":{"prompt_tokens":3000,"completion_tokens":0,"total_tokens":3000}}`)
	openAIStreamEmpty = answerWith("text/event-stream", sse(
		`{"id":"chatcmpl-0","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`,
		`{"id":"chatcmpl-0","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"content_filter"}]}`,
		`{"id":"chatcmpl-0","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[],"usage":{"prompt_tokens":3000,"completion_tokens":0,"total_tokens":3000}}`,
		`[DONE]`))
	openAIStreamGood = answerWith("text/event-stream", sse(
		`{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`,
		`{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"content":"hel"},"finish_reason":null}]}`,
		`{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"content":"lo"},"finish_reason":null}]}`,
		`{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[],"usage":{"prompt_tokens":3000,"completion_tokens":2,"total_tokens":3002}}`,
		`[DONE]`))

	geminiFilteredJSON = `{"candidates":[{"index":0,"content":{"role":"model","parts":[]},"finishReason":"SAFETY"}],"usageMetadata":{"promptTokenCount":3000,"totalTokenCount":3000},"modelVersion":"g"}`
	geminiGoodJSON     = `{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"hello"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3000,"candidatesTokenCount":2,"totalTokenCount":3002},"modelVersion":"g"}`
	geminiNothing      = answerWith("application/json", `{"usageMetadata":{"promptTokenCount":3000,"totalTokenCount":3000}}`)
	geminiBlocked      = answerWith("application/json", `{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"},"usageMetadata":{"promptTokenCount":3000,"totalTokenCount":3000}}`)
	geminiFiltered     = answerWith("application/json", geminiFilteredJSON)
	geminiGood         = answerWith("application/json", geminiGoodJSON)
	geminiStreamEmpty  = answerWith("text/event-stream", sse(geminiFilteredJSON))
	geminiStreamGood   = answerWith("text/event-stream", sse(
		`{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"hel"}]}}],"usageMetadata":{"promptTokenCount":3000,"totalTokenCount":3000},"modelVersion":"g"}`,
		`{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"lo"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3000,"candidatesTokenCount":2,"totalTokenCount":3002},"modelVersion":"g"}`))

	responsesEmptyJSON = `{"id":"resp_0","object":"response","created_at":1,"status":"incomplete","incomplete_details":{"reason":"content_filter"},"model":"gpt-4o","output":[],"usage":{"input_tokens":3000,"output_tokens":0,"total_tokens":3000}}`
	responsesGoodJSON  = `{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"gpt-4o","output":[{"type":"message","id":"m","status":"completed","role":"assistant","content":[{"type":"output_text","text":"hello","annotations":[]}]}],"usage":{"input_tokens":3000,"output_tokens":2,"total_tokens":3002}}`
	responsesStreamOf  = func(delta string, terminal string, final string) func(http.ResponseWriter, *http.Request) {
		return answerWith("text/event-stream", sse(
			`{"type":"response.created","response":{"id":"r","object":"response","status":"in_progress","output":[]}}`,
			`{"type":"response.output_text.delta","delta":"`+delta+`"}`,
			`{"type":"`+terminal+`","response":`+final+`}`))
	}
)

type emptyAnswerCase struct {
	name        string
	channelType int
	path        string
	body        string
	empty       func(http.ResponseWriter, *http.Request)
	good        func(http.ResponseWriter, *http.Request)
	// emptyStatus is what the empty answer comes to when nothing is better.
	emptyStatus int
}

func emptyAnswerCases() []emptyAnswerCase {
	const chat, openAI, gemini = "/v1/chat/completions", constant.ChannelTypeOpenAI, constant.ChannelTypeGemini
	return []emptyAnswerCase{
		{"openai channel, chat", openAI, chat, slaChatBody, openAIEmpty, slaAnswerOK, 200},
		{"openai channel, chat stream", openAI, chat, openAIStreamBody, openAIStreamEmpty, openAIStreamGood, 200},
		{"openai channel, claude client", openAI, "/v1/messages", claudeBody, openAIEmpty, slaAnswerOK, 200},
		{"openai channel, claude client stream", openAI, "/v1/messages", claudeStreamBody, openAIStreamEmpty, openAIStreamGood, 200},
		{"openai channel, responses", openAI, "/v1/responses", responsesBody, answerWith("application/json", responsesEmptyJSON), answerWith("application/json", responsesGoodJSON), 200},
		{"openai channel, responses stream", openAI, "/v1/responses", responsesStream,
			responsesStreamOf("", "response.incomplete", responsesEmptyJSON), responsesStreamOf("hello", "response.completed", responsesGoodJSON), 200},
		{"gemini channel, chat, filtered", gemini, chat, slaChatBody, geminiFiltered, geminiGood, 200},
		{"gemini channel, chat, no candidates", gemini, chat, slaChatBody, geminiNothing, geminiGood, 500},
		{"gemini channel, chat, prompt blocked", gemini, chat, slaChatBody, geminiBlocked, geminiGood, 400},
		{"gemini channel, chat stream", gemini, chat, openAIStreamBody, geminiStreamEmpty, geminiStreamGood, 200},
		{"gemini channel, claude client", gemini, "/v1/messages", claudeBody, geminiFiltered, geminiGood, 200},
		{"gemini channel, claude client stream", gemini, "/v1/messages", claudeStreamBody, geminiStreamEmpty, geminiStreamGood, 200},
		{"gemini channel, native", gemini, "/v1beta/models/gpt-4o:generateContent", geminiBody, geminiFiltered, geminiGood, 200},
		{"gemini channel, native stream", gemini, "/v1beta/models/gpt-4o:streamGenerateContent?alt=sse", geminiBody, geminiStreamEmpty, geminiStreamGood, 200},
		{"gemini channel, responses", gemini, "/v1/responses", responsesBody, geminiFiltered, geminiGood, 200},
		{"gemini channel, responses, prompt blocked", gemini, "/v1/responses", responsesBody, geminiBlocked, geminiGood, 400},
		{"gemini channel, responses stream", gemini, "/v1/responses", responsesStream, geminiStreamEmpty, geminiStreamGood, 200},
	}
}

var perRequestValues = regexp.MustCompile(`(chatcmpl-|resp_|msg_|\(request id: )?20\d{12,}[A-Za-z0-9]*|"(created|created_at|completed_at)":\d+`)

// sameForEveryRequest removes the ids and times the relay itself makes up.
func sameForEveryRequest(body string) string {
	return perRequestValues.ReplaceAllString(body, "#")
}

func sameHeaders(response *httptest.ResponseRecorder) http.Header {
	header := response.Header().Clone()
	header.Del(common.RequestIdKey)
	header.Del("Date")
	return header
}

func TestAnEmptyAnswerMovesOnToAnotherChannel(t *testing.T) {
	for _, tc := range emptyAnswerCases() {
		t.Run(tc.name, func(t *testing.T) {
			setRetryEmptyAnswer(t, true)
			alone := setupEmptyAnswerFixture(t, tc.channelType, newSLAUpstream(t, tc.good))
			want := alone.post(t, tc.path, tc.body)
			require.Equal(t, http.StatusOK, want.Code, want.Body.String())
			require.Contains(t, want.Body.String(), "hel")
			wantCharge, _ := alone.charged(t)
			require.Positive(t, wantCharge)

			first, second := newSLAUpstream(t, tc.empty), newSLAUpstream(t, tc.good)
			f := setupEmptyAnswerFixture(t, tc.channelType, first, second)
			response := f.post(t, tc.path, tc.body)

			assert.Equal(t, http.StatusOK, response.Code)
			assert.Equal(t, sameForEveryRequest(want.Body.String()), sameForEveryRequest(response.Body.String()), "nothing of the empty answer shows")
			assert.Equal(t, want.Header().Get("Content-Type"), response.Header().Get("Content-Type"))
			assert.Equal(t, 1, first.calls)
			assert.Equal(t, 1, second.calls)

			fromUser, onRows := f.charged(t)
			assert.Equal(t, wantCharge, fromUser, "the discarded attempt costs the customer nothing")
			assert.Equal(t, wantCharge, onRows)

			rows := f.rows(t)
			require.Len(t, rows, 2)
			assert.Equal(t, model.LogTypeError, rows[0].Type)
			assert.Equal(t, 9401, rows[0].ChannelId)
			assert.Equal(t, false, rows[0].SLA["final"])
			assert.Contains(t, []any{"empty_response", "prompt_blocked"}, rows[0].Other["error_code"])
			assert.Equal(t, model.LogTypeConsume, rows[1].Type)
			assert.Equal(t, 9402, rows[1].ChannelId)
			assert.Equal(t, true, rows[1].SLA["final"])
			assert.EqualValues(t, 200, rows[1].SLA["status"])
			assert.NotContains(t, rows[1].Other, "reject_reason", "that was the first channel's")
		})
	}
}

func TestWithTheSwitchOffAnEmptyAnswerIsDelivered(t *testing.T) {
	setRetryEmptyAnswer(t, false)
	for _, tc := range emptyAnswerCases() {
		if tc.path == "/v1/responses" && tc.emptyStatus != http.StatusOK {
			continue // already an ordinary error, not retried because it is a 400
		}
		t.Run(tc.name, func(t *testing.T) {
			first, second := newSLAUpstream(t, tc.empty), newSLAUpstream(t, tc.good)
			f := setupEmptyAnswerFixture(t, tc.channelType, first, second)
			response := f.post(t, tc.path, tc.body)
			assert.Equal(t, tc.emptyStatus, response.Code)
			assert.Zero(t, second.calls)
			rows := f.rows(t)
			require.Len(t, rows, 1)
			assert.Equal(t, model.LogTypeConsume, rows[0].Type)
			assert.Equal(t, true, rows[0].SLA["final"])
		})
	}
}

func TestWhenEveryChannelIsEmptyTheClientGetsWhatItGetsToday(t *testing.T) {
	for _, tc := range emptyAnswerCases() {
		t.Run(tc.name, func(t *testing.T) {
			setRetryEmptyAnswer(t, false)
			today := setupEmptyAnswerFixture(t, tc.channelType, newSLAUpstream(t, tc.empty))
			want := today.post(t, tc.path, tc.body)
			require.Equal(t, tc.emptyStatus, want.Code)
			wantCharge, _ := today.charged(t)

			setRetryEmptyAnswer(t, true)
			first, second := newSLAUpstream(t, tc.empty), newSLAUpstream(t, tc.empty)
			f := setupEmptyAnswerFixture(t, tc.channelType, first, second)
			response := f.post(t, tc.path, tc.body)

			assert.Equal(t, 1, first.calls, "a channel that answered empty is not asked again")
			assert.Equal(t, 1, second.calls)
			assert.Equal(t, tc.emptyStatus, response.Code)
			final := finalRows(f.rows(t))
			require.Len(t, final, 1)
			assert.EqualValues(t, tc.emptyStatus, final[0].SLA["status"])
			fromUser, onRows := f.charged(t)
			assert.Equal(t, fromUser, onRows)
			if tc.emptyStatus != http.StatusOK {
				assert.Zero(t, fromUser, "an error is not charged")
				assert.Contains(t, response.Body.String(), `"error"`)
				return
			}
			assert.Equal(t, sameForEveryRequest(want.Body.String()), sameForEveryRequest(response.Body.String()))
			assert.Equal(t, sameHeaders(want), sameHeaders(response))
			assert.Equal(t, 9401, final[0].ChannelId, "the answer sent is the first channel's")
			assert.Equal(t, wantCharge, fromUser, "one answer delivered, one answer charged, as today")
			assert.Equal(t, model.LogTypeConsume, final[0].Type)
			assert.Equal(t, common.SLAUpstreamOK, final[0].SLA["upstream_kind"])
			assert.Equal(t, []any{float64(9401), float64(9402)}, final[0].SLA["channels"])
		})
	}
}

// The contract figures count a final row whose upstream_kind is a failure
// against us, so the caller's own blocked prompt must not become one.
func TestAPromptEveryChannelBlocksIsStillTheCallersInTheContractFigures(t *testing.T) {
	// One retry: the second attempt is the last, and its row the final one.
	setResilience(t, map[string]string{operation_setting.OptionGroupRetryPolicy: `{"default":{"retry_times":1,"retry_empty_answer":true}}`})
	for name, answers := range map[string][2]func(http.ResponseWriter, *http.Request){
		"blocked twice":                {geminiBlocked, geminiBlocked},
		"blocked, then nothing at all": {geminiBlocked, geminiNothing},
		"nothing at all, then blocked": {geminiNothing, geminiBlocked},
	} {
		t.Run(name, func(t *testing.T) {
			f := setupEmptyAnswerFixture(t, constant.ChannelTypeGemini, newSLAUpstream(t, answers[0]), newSLAUpstream(t, answers[1]))
			response := f.send(t, slaChatBody)
			assert.Equal(t, http.StatusBadRequest, response.Code)
			assert.Contains(t, response.Body.String(), "PROHIBITED_CONTENT")
			final := finalRows(f.rows(t))
			require.Len(t, final, 1)
			assert.EqualValues(t, http.StatusBadRequest, final[0].SLA["status"])
			assert.Equal(t, common.SLAUpstreamOK, final[0].SLA["upstream_kind"])
		})
	}
}

func TestAnEmptyAnswerIsBetterThanTheErrorOfALaterChannel(t *testing.T) {
	setRetryEmptyAnswer(t, true)
	first, second := newSLAUpstream(t, openAIEmpty), newSLAUpstream(t, slaAnswerError(http.StatusServiceUnavailable, upstream5xxBody))
	f := setupEmptyAnswerFixture(t, constant.ChannelTypeOpenAI, first, second)
	response := f.send(t, slaChatBody)
	assert.Equal(t, http.StatusOK, response.Code, "no worse than without the switch")
	assert.Contains(t, response.Body.String(), "content_filter")
	assert.Equal(t, 1, first.calls)
	assert.Equal(t, 1, second.calls)
	rows := f.rows(t)
	require.Len(t, rows, 3, "a row per attempt, and the answer sent")
	final := finalRows(rows)
	require.Len(t, final, 1)
	assert.EqualValues(t, 200, final[0].SLA["status"])
	assert.Equal(t, common.SLAUpstreamOK, final[0].SLA["upstream_kind"])
	assert.EqualValues(t, 200, final[0].SLA["upstream_status"])
}

func TestWithNoRetriesLeftAnEmptyAnswerIsDelivered(t *testing.T) {
	setResilience(t, map[string]string{operation_setting.OptionGroupRetryPolicy: `{"default":{"retry_times":0,"retry_empty_answer":true}}`})
	first, second := newSLAUpstream(t, openAIStreamEmpty), newSLAUpstream(t, openAIStreamGood)
	f := setupEmptyAnswerFixture(t, constant.ChannelTypeOpenAI, first, second)
	response := f.send(t, openAIStreamBody)
	assert.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), "content_filter")
	assert.Zero(t, second.calls)
}

func TestANormalAnswerIsByteForByteTheSameWithTheSwitchOn(t *testing.T) {
	for _, tc := range emptyAnswerCases() {
		t.Run(tc.name, func(t *testing.T) {
			var got []*httptest.ResponseRecorder
			for _, on := range []bool{false, true} {
				setRetryEmptyAnswer(t, on)
				f := setupEmptyAnswerFixture(t, tc.channelType, newSLAUpstream(t, tc.good))
				got = append(got, f.post(t, tc.path, tc.body))
			}
			normalize := sameForEveryRequest
			if tc.channelType == constant.ChannelTypeOpenAI && !strings.HasPrefix(tc.path, "/v1/messages") {
				normalize = func(body string) string { return body }
			}
			assert.Equal(t, normalize(got[0].Body.String()), normalize(got[1].Body.String()))
			assert.Equal(t, got[0].Code, got[1].Code)
			assert.Equal(t, sameHeaders(got[0]), sameHeaders(got[1]))
		})
	}
}

// Channel selection from the memory cache, which production uses: the retry
// goes to the best channel left, not one priority further down.
func TestAnEmptyAnswerGoesDownThePrioritiesOneByOne(t *testing.T) {
	setRetryEmptyAnswer(t, true)
	first, second, third := newSLAUpstream(t, openAIEmpty), newSLAUpstream(t, openAIEmpty), newSLAUpstream(t, slaAnswerOK)
	f := setupEmptyAnswerFixture(t, constant.ChannelTypeOpenAI, first, second, third)
	common.MemoryCacheEnabled = true
	model.InitChannelCache()

	response := f.send(t, slaChatBody)
	assert.Contains(t, response.Body.String(), "hello")
	final := finalRows(f.rows(t))
	require.Len(t, final, 1)
	assert.Equal(t, []any{float64(9401), float64(9402), float64(9403)}, final[0].SLA["channels"])
}

// Pings start the response before the outcome is known. The next channel's
// answer has to continue the same stream.
func TestAPingBeforeAnEmptyAnswerDoesNotStopTheFailover(t *testing.T) {
	setRetryEmptyAnswer(t, true)
	general := operation_setting.GetGeneralSetting()
	previous := *general
	general.PingIntervalEnabled, general.PingIntervalSeconds = true, 1
	t.Cleanup(func() { *general = previous })

	first := newSLAUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		time.Sleep(1300 * time.Millisecond)
		openAIStreamEmpty(w, r)
	})
	f := setupEmptyAnswerFixture(t, constant.ChannelTypeOpenAI, first, newSLAUpstream(t, openAIStreamGood))
	response := f.send(t, openAIStreamBody)
	body := response.Body.String()
	assert.Equal(t, http.StatusOK, response.Code)
	assert.True(t, strings.HasPrefix(body, ": PING\n\n"), body)
	assert.NotContains(t, body, "content_filter")
	assert.NotContains(t, body, "chatcmpl-0")
	assert.Contains(t, body, `"content":"lo"`)
	assert.Equal(t, 1, strings.Count(body, "[DONE]"))
}

func TestAnOrdinaryFailureWithTheSwitchOnStillFailsOverToAProperStream(t *testing.T) {
	general := operation_setting.GetGeneralSetting()
	previous := *general
	general.PingIntervalEnabled, general.PingIntervalSeconds = true, 60
	t.Cleanup(func() { *general = previous })

	var got []*httptest.ResponseRecorder
	for _, on := range []bool{false, true} {
		setRetryEmptyAnswer(t, on)
		first := newSLAUpstream(t, slaAnswerError(http.StatusInternalServerError, upstream5xxBody))
		f := setupEmptyAnswerFixture(t, constant.ChannelTypeOpenAI, first, newSLAUpstream(t, openAIStreamGood))
		got = append(got, f.send(t, openAIStreamBody))
	}
	assert.Equal(t, "text/event-stream", got[1].Header().Get("Content-Type"))
	assert.Equal(t, sameHeaders(got[0]), sameHeaders(got[1]))
	assert.Equal(t, got[0].Body.String(), got[1].Body.String())
}

func TestAnotherGroupsEntryDoesNotTurnItOn(t *testing.T) {
	setResilience(t, map[string]string{
		operation_setting.OptionRetryEmptyAnswerOnOtherChannel: "true",
		operation_setting.OptionGroupRetryPolicy:               `{"default":{"retry_empty_answer":false},"Kingdee":{"retry_empty_answer":true}}`,
	})
	second := newSLAUpstream(t, slaAnswerOK)
	f := setupEmptyAnswerFixture(t, constant.ChannelTypeOpenAI, newSLAUpstream(t, openAIEmpty), second)
	f.send(t, slaChatBody)
	assert.Zero(t, second.calls, "the group's own value wins over the global option")
}
