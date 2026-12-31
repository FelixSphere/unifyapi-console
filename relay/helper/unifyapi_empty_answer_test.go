/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package helper

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UNIFYAPI-FORK: what counts as an empty answer, per client format. Each case
// is what a handler wrote for the client and the usage it returned.

func TestWhatCountsAsAnEmptyAnswer(t *testing.T) {
	chat := func(message string, finish string) string {
		return `{"id":"1","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant",` + message + `},"finish_reason":"` + finish + `"}],"usage":{"prompt_tokens":9,"completion_tokens":0,"total_tokens":9}}`
	}
	chunk := func(delta string, finish string) string {
		return `data: {"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":` + delta + `,"finish_reason":` + finish + `}]}` + "\n\n"
	}
	claude := func(content string, stop string) string {
		return `{"id":"1","type":"message","role":"assistant","model":"m","content":` + content + `,"stop_reason":"` + stop + `","stop_sequence":null,"usage":{"input_tokens":9,"output_tokens":0}}`
	}
	gemini := func(parts string, finish string) string {
		return `{"candidates":[{"index":0,"content":{"role":"model","parts":` + parts + `},"finishReason":"` + finish + `"}],"usageMetadata":{"promptTokenCount":9,"totalTokenCount":9}}`
	}
	responses := func(output string, status string, details string) string {
		return `{"id":"1","object":"response","status":"` + status + `","incomplete_details":` + details + `,"instructions":"Be kind.","tools":[{"type":"function","name":"f"}],"output":` + output + `,"usage":{"input_tokens":9,"output_tokens":0}}`
	}
	openAI, claudeFormat, geminiFormat, responsesFormat := types.RelayFormat(types.RelayFormatOpenAI), types.RelayFormat(types.RelayFormatClaude), types.RelayFormat(types.RelayFormatGemini), types.RelayFormat(types.RelayFormatOpenAIResponses)

	cases := []struct {
		name     string
		format   types.RelayFormat
		written  string
		usage    dto.Usage
		request  dto.Request
		upstream types.RelayFormat
		empty    bool
	}{
		{name: "chat, null content, content_filter", format: openAI, written: chat(`"content":null`, "content_filter"), empty: true},
		{name: "chat, empty content, stop, empty extras", format: openAI, written: chat(`"content":"","refusal":null,"annotations":[],"tool_calls":[]`, "stop"), empty: true},
		{name: "chat, no choices at all", format: openAI, written: `{"id":"1","object":"chat.completion","choices":[],"usage":{"completion_tokens":0}}`, empty: true},
		{name: "chat, text", format: openAI, written: chat(`"content":"hi"`, "stop")},
		{name: "chat, structured output in parsed", format: openAI, written: chat(`"content":"","parsed":{"a":1}`, "stop")},
		{name: "chat, reasoning only", format: openAI, written: chat(`"content":"","reasoning_content":"hmm"`, "stop")},
		{name: "chat, tool call only", format: openAI, written: chat(`"content":null,"tool_calls":[{"id":"c","type":"function","function":{"name":"f","arguments":"{}"}}]`, "tool_calls")},
		{name: "chat, a refusal the model wrote", format: openAI, written: chat(`"content":null,"refusal":"I cannot help."`, "stop")},
		{name: "chat, audio", format: openAI, written: chat(`"content":null,"audio":{"id":"a","data":"UklG"}`, "stop")},
		{name: "chat, images", format: openAI, written: chat(`"content":"","images":[{"image_url":{"url":"data:image/png;base64,AA"}}]`, "stop")},
		{name: "chat, a field nobody has met", format: openAI, written: chat(`"content":"","hologram":"x"`, "stop")},
		{name: "chat, max_tokens reached", format: openAI, written: chat(`"content":""`, "length")},
		{name: "chat, a finish reason nobody has met", format: openAI, written: chat(`"content":""`, "tired")},
		{name: "chat, the usage has output tokens", format: openAI, written: chat(`"content":""`, "stop"), usage: dto.Usage{CompletionTokens: 3}},
		{name: "chat, the usage has reasoning tokens", format: openAI, written: chat(`"content":""`, "stop"),
			usage: dto.Usage{CompletionTokenDetails: dto.OutputTokenDetails{ReasoningTokens: 40}}},
		{name: "chat, plain stop and the caller set stop sequences", format: openAI, written: chat(`"content":""`, "stop"), request: &dto.GeneralOpenAIRequest{Stop: "END"}},
		{name: "chat, filtered although the caller set stop sequences", format: openAI, written: chat(`"content":""`, "content_filter"), request: &dto.GeneralOpenAIRequest{Stop: "END"}, empty: true},
		{name: "chat, n of 2 with one empty choice", format: openAI,
			written: `{"choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"content_filter"},{"index":1,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`},
		{name: "chat, n of 2 both empty", format: openAI, empty: true,
			written: `{"choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"content_filter"},{"index":1,"message":{"role":"assistant","content":""},"finish_reason":"stop"}]}`},
		{name: "chat, an error body", format: openAI, written: `{"error":{"message":"no"},"choices":[]}`},
		{name: "legacy completion, no text", format: openAI, written: `{"object":"text_completion","choices":[{"index":0,"text":"","logprobs":null,"finish_reason":"stop"}]}`, empty: true},
		{name: "legacy completion, text", format: openAI, written: `{"object":"text_completion","choices":[{"index":0,"text":"hi","finish_reason":"stop"}]}`},

		{name: "chat stream, role chunk then content_filter", format: openAI, empty: true,
			written: chunk(`{"role":"assistant","content":""}`, "null") + chunk(`{}`, `"content_filter"`) + `data: {"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":0}}` + "\n\n" + "data: [DONE]\n\n"},
		{name: "chat stream, only DONE", format: openAI, written: "data: [DONE]\n\n", empty: true},
		{name: "chat stream, an error frame", format: openAI, written: chunk(`{"role":"assistant"}`, "null") + `data: {"error":{"message":"cut off"}}` + "\n\n"},
		{name: "chat stream, thinking until max_tokens", format: openAI, written: chunk(`{"role":"assistant","content":""}`, "null") + chunk(`{}`, `"length"`) + "data: [DONE]\n\n"},

		{name: "claude, no blocks, end_turn", format: claudeFormat, written: claude(`[]`, "end_turn"), empty: true},
		{name: "claude, an empty text block", format: claudeFormat, written: claude(`[{"type":"text","text":""}]`, "end_turn"), empty: true},
		{name: "claude, a filter of another vendor's shown as refusal", format: claudeFormat, written: claude(`[]`, "refusal"), upstream: openAI, empty: true},
		{name: "claude, the model's own refusal", format: claudeFormat, written: claude(`[]`, "refusal"), upstream: claudeFormat},
		{name: "claude, stop sequence", format: claudeFormat, written: claude(`[]`, "stop_sequence")},
		{name: "claude, max_tokens", format: claudeFormat, written: claude(`[]`, "max_tokens")},
		{name: "claude, tool use", format: claudeFormat, written: claude(`[{"type":"tool_use","id":"t","name":"f","input":{}}]`, "tool_use")},
		{name: "claude, redacted thinking", format: claudeFormat, written: claude(`[{"type":"redacted_thinking","data":"x"}]`, "end_turn")},
		{name: "claude stream, nothing in it", format: claudeFormat, empty: true,
			written: "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"content\":[],\"usage\":{\"output_tokens\":1}}}\n\n" +
				"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
				"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
				"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":0}}\n\n" +
				"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"},

		{name: "gemini, no parts, SAFETY", format: geminiFormat, written: gemini(`[]`, "SAFETY"), empty: true},
		{name: "gemini, prompt blocked", format: geminiFormat, written: `{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"},"usageMetadata":{"promptTokenCount":9}}`, empty: true},
		{name: "gemini, an empty text part, STOP", format: geminiFormat, written: gemini(`[{"text":""}]`, "STOP"), empty: true},
		{name: "gemini, MAX_TOKENS", format: geminiFormat, written: gemini(`[]`, "MAX_TOKENS")},
		{name: "gemini, STOP and the caller set stop sequences", format: geminiFormat, written: gemini(`[]`, "STOP"),
			request: &dto.GeminiChatRequest{GenerationConfig: dto.GeminiChatGenerationConfig{StopSequences: []string{"END"}}}},
		{name: "gemini, function call", format: geminiFormat, written: gemini(`[{"functionCall":{"name":"f","args":{}}}]`, "STOP")},
		{name: "gemini, image", format: geminiFormat, written: gemini(`[{"inlineData":{"mimeType":"image/png","data":"AA"}}]`, "STOP")},
		{name: "gemini, thought tokens", format: geminiFormat, written: `{"candidates":[{"content":{"parts":[]},"finishReason":"STOP"}],"usageMetadata":{"thoughtsTokenCount":50}}`},

		{name: "responses, no output, completed", format: responsesFormat, written: responses(`[]`, "completed", "null"), empty: true},
		{name: "responses, an empty message, filtered", format: responsesFormat, empty: true,
			written: responses(`[{"type":"message","id":"m","status":"completed","role":"assistant","content":[{"type":"output_text","text":"","annotations":[]}]}]`, "incomplete", `{"reason":"content_filter"}`)},
		{name: "responses, max_output_tokens", format: responsesFormat, written: responses(`[]`, "incomplete", `{"reason":"max_output_tokens"}`)},
		{name: "responses, a background response still queued", format: responsesFormat, written: responses(`[]`, "queued", "null")},
		{name: "responses, reasoning kept encrypted", format: responsesFormat, written: responses(`[{"type":"reasoning","id":"r","summary":[],"encrypted_content":"gAAA"}]`, "completed", "null")},
		{name: "responses, function call", format: responsesFormat, written: responses(`[{"type":"function_call","name":"f","arguments":"{}"}]`, "completed", "null")},
		{name: "responses stream, nothing in it", format: responsesFormat, empty: true,
			written: "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"object\":\"response\",\"status\":\"in_progress\",\"output\":[]}}\n\n" +
				"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":" + responses(`[]`, "completed", "null") + "}\n\n"},

		{name: "not JSON", format: openAI, written: "hello"},
	}
	gin.SetMode(gin.TestMode)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			info := &relaycommon.RelayInfo{RelayFormat: tc.format, RelayMode: relayconstant.RelayModeChatCompletions, IsStream: true,
				Request: tc.request, FinalRequestRelayFormat: tc.upstream}
			guard := NewEmptyAnswerGuard(c, info)
			require.NotNil(t, guard)
			guard.BeginAttempt(c, info)
			_, err := c.Writer.WriteString(tc.written)
			require.NoError(t, err)

			settled := 0
			rejection := RejectEmptyAnswer(c, info, &tc.usage, func() { settled++ })
			assert.Zero(t, settled, "the caller settles, or nobody")
			if !tc.empty {
				require.Nil(t, rejection)
				assert.Equal(t, tc.written, recorder.Body.String())
				return
			}
			require.NotNil(t, rejection)
			assert.Equal(t, types.ErrorCodeEmptyResponse, rejection.GetErrorCode())
			assert.Equal(t, http.StatusBadGateway, rejection.StatusCode)
			assert.Empty(t, recorder.Body.String())
			assert.True(t, guard.EndAttempt(c, info, rejection))

			result, fellBack := guard.Settle(c, info, rejection)
			assert.True(t, fellBack)
			assert.Nil(t, result)
			assert.Equal(t, tc.written, recorder.Body.String(), "with nothing better the client gets this answer after all")
			assert.Equal(t, 1, settled)
		})
	}
}

// The first frame with something in it must leave at once, with the frames
// held before it, and pings must pass while the gate holds.
func TestTheGateHoldsOnlyLeadingEmptyFrames(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAI, RelayMode: relayconstant.RelayModeChatCompletions, IsStream: true}
	NewEmptyAnswerGuard(c, info).BeginAttempt(c, info)

	SetEventStreamHeaders(c)
	role := `{"choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`
	require.NoError(t, StringData(c, role))
	assert.Empty(t, recorder.Body.String())
	assert.False(t, recorder.Flushed)

	require.NoError(t, PingData(c))
	assert.Equal(t, ": PING\n\n", recorder.Body.String())
	assert.True(t, recorder.Flushed)
	assert.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))

	recorder.Flushed = false
	word := `{"choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":null}]}`
	c.Render(-1, common.CustomEvent{Data: "data: " + word})
	require.NoError(t, FlushWriter(c))
	assert.Equal(t, ": PING\n\ndata: "+role+"\n\ndata: "+word+"\n\n", recorder.Body.String())
	assert.True(t, recorder.Flushed)

	last := `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
	require.NoError(t, StringData(c, last))
	assert.Contains(t, recorder.Body.String(), last, "nothing is held once content has been sent")
}
