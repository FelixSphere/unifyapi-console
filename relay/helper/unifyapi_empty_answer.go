/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package helper

import (
	"bytes"
	"fmt"
	"maps"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: an upstream answer with nothing in it is a failed attempt.
//
// Suppliers answer 200 with no text, no tool call and no output tokens, most
// often with finish_reason content_filter, for a request another channel
// answers normally. The relay delivered that as a success. With
// retry_empty_answer (GroupRetryPolicy) or RetryEmptyAnswerOnOtherChannel on,
// the attempt fails instead and the request goes to a channel it has not used.
//
// It works on the bytes for the client, not in the vendor handlers, so one
// place covers every channel type and stream and whole-body answers alike:
//
//   - each attempt writes through an answerGate, which holds what it is given
//     for as long as that is known to be empty. The first frame that is not
//     goes out at once together with what was held, and from then on the gate
//     only passes bytes through. No real content waits.
//   - keep-alive pings pass a holding gate. They commit the 200 and the SSE
//     headers, which is no obstacle: another attempt continues the same stream.
//   - RejectEmptyAnswer, called between the response and its settlement,
//     decides. A rejected attempt is never settled, so it is not charged.
//   - a rejected answer is kept (the first, normally), with what is needed to settle it. If
//     no channel does better, the client is sent exactly those bytes: what it
//     would have received without this.
//
// Without the option none of this is created and every call below is a no-op.

const emptyAnswerGuardKey = "unifyapi_empty_answer_guard"

// maxHeldAnswerBytes bounds what one request holds. The Responses format
// repeats the caller's instructions and tools in every envelope, so an empty
// answer can be large; past this it is delivered.
const maxHeldAnswerBytes = 1 << 20

// EmptyAnswerGuard is one request's. All methods accept nil.
type EmptyAnswerGuard struct {
	client gin.ResponseWriter
	gate   *answerGate

	attempts       int
	headersBefore  http.Header
	keysBefore     map[string]any
	responseBefore relaycommon.ResponseState
	discarded      bool
	// blockedAttempt is how a prompt block stood before the relay recorded
	// the attempt as failed. See KeepBlockVerdict.
	blockedAttempt *common.SLAAttemptState

	rejected *failedAnswer
	fallback *failedAnswer
}

// failedAnswer is an empty attempt the request may still have to end on:
// either the bytes it had for the client, or an error.
type failedAnswer struct {
	err *types.NewAPIError

	status  int
	header  http.Header
	body    []byte
	settle  func()
	attempt int
	info    relaycommon.AttemptState
	keys    map[string]any
	sla     common.SLAAttemptState
}

// NewEmptyAnswerGuard returns nil for a format whose answers are not judged.
func NewEmptyAnswerGuard(c *gin.Context, info *relaycommon.RelayInfo) *EmptyAnswerGuard {
	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		if info.RelayMode != relayconstant.RelayModeChatCompletions && info.RelayMode != relayconstant.RelayModeCompletions {
			return nil
		}
	case types.RelayFormatClaude, types.RelayFormatGemini, types.RelayFormatOpenAIResponses:
	default:
		return nil
	}
	guard := &EmptyAnswerGuard{client: c.Writer}
	c.Set(emptyAnswerGuardKey, guard)
	return guard
}

func emptyAnswerGuardOf(c *gin.Context) *EmptyAnswerGuard {
	if value, ok := c.Get(emptyAnswerGuardKey); ok {
		guard, _ := value.(*EmptyAnswerGuard)
		return guard
	}
	return nil
}

// RetriesEmptyAnswer reports whether this request fails over on an empty
// answer, for a handler that would otherwise write its own error.
func RetriesEmptyAnswer(c *gin.Context) bool {
	guard := emptyAnswerGuardOf(c)
	return guard != nil && guard.gate != nil
}

// BeginAttempt puts the gate in front of the client for one attempt.
func (g *EmptyAnswerGuard) BeginAttempt(c *gin.Context, info *relaycommon.RelayInfo) {
	if g == nil {
		return
	}
	g.attempts++
	g.discarded, g.rejected, g.blockedAttempt = false, nil, nil
	g.headersBefore = g.client.Header().Clone()
	g.keysBefore = maps.Clone(c.Keys)
	g.responseBefore = info.ResponseState()
	g.gate = &answerGate{ResponseWriter: g.client, format: info.RelayFormat, holding: true}
	c.Writer = g.gate
}

// Close takes the gate away, for a request that ends in a panic: what the
// recovery handler writes must reach the client.
func (g *EmptyAnswerGuard) Close(c *gin.Context) {
	if g == nil || g.gate == nil {
		return
	}
	if g.gate.holding {
		g.restoreHeaders()
	}
	g.gate = nil
	c.Writer = g.client
}

// RejectEmptyAnswer is called with a successful response before it is
// settled. An error means the answer had nothing in it and nothing of it
// reached the client; settle is then kept for the case where the request ends
// on this answer after all, and must not be run by the caller.
func RejectEmptyAnswer(c *gin.Context, info *relaycommon.RelayInfo, usage *dto.Usage, settle func()) *types.NewAPIError {
	guard := emptyAnswerGuardOf(c)
	if guard == nil || guard.gate == nil || !guard.gate.holding {
		return nil
	}
	reason, empty := guard.gate.emptyAnswer(info, usage)
	if !empty || requestContextDone(c) {
		guard.gate.release()
		return nil
	}
	guard.rejected = guard.captureAttempt(c, info)
	guard.rejected.status = guard.gate.Status()
	guard.rejected.header = guard.client.Header().Clone()
	guard.rejected.body = guard.gate.held.Bytes()
	guard.rejected.settle = settle

	promptTokens := 0
	if usage != nil {
		promptTokens = max(usage.PromptTokens, usage.InputTokens)
	}
	if reason == "" {
		reason = "none"
	}
	return types.NewErrorWithStatusCode(
		fmt.Errorf("the upstream returned an empty answer (finish_reason %s, %d prompt tokens, 0 completion tokens)", reason, promptTokens),
		types.ErrorCodeEmptyResponse, http.StatusBadGateway)
}

func (g *EmptyAnswerGuard) captureAttempt(c *gin.Context, info *relaycommon.RelayInfo) *failedAnswer {
	return &failedAnswer{
		attempt: g.attempts,
		info:    info.AttemptState(),
		keys:    maps.Clone(c.Keys),
		sla:     common.ExistingSLAOutcome(c).CurrentAttempt(),
	}
}

// EndAttempt takes the gate away again. It reports whether the attempt failed
// because its answer was empty, which is retried on an unused channel
// whatever the policy's status list says.
func (g *EmptyAnswerGuard) EndAttempt(c *gin.Context, info *relaycommon.RelayInfo, err *types.NewAPIError) bool {
	if g == nil || g.gate == nil {
		return false
	}
	gate := g.gate
	g.gate = nil
	c.Writer = g.client
	if err == nil {
		gate.release()
		return false
	}
	if !gate.holding {
		return false
	}
	// An attempt that failed before it wrote anything leaves the request as
	// it does without the option.
	if g.rejected != nil || gate.held.Len() > 0 {
		g.discarded = true
		g.restoreHeaders()
	}

	answer := g.rejected
	if answer == nil {
		code := err.GetErrorCode()
		if code != types.ErrorCodeEmptyResponse && code != types.ErrorCodePromptBlocked {
			return false
		}
		answer = g.captureAttempt(c, info)
		answer.err = err
		g.discarded = true
		if code == types.ErrorCodePromptBlocked {
			g.blockedAttempt = &answer.sla
		}
	}
	if g.fallback == nil || answer.replaces(g.fallback) {
		g.fallback = answer
	}
	return true
}

// replaces decides which of two empty answers the request ends on. The first
// is what the client would have received without the option, so it stays,
// except that a server error gives way to anything later, and one prompt
// block to the next (the same verdict, and the log row of the last attempt
// can then be the final one).
func (a *failedAnswer) replaces(earlier *failedAnswer) bool {
	if earlier.isServerError() {
		return true
	}
	return earlier.err != nil && a.err != nil && !a.isServerError()
}

func (a *failedAnswer) isServerError() bool {
	return a.err != nil && a.err.StatusCode >= http.StatusInternalServerError
}

func (g *EmptyAnswerGuard) restoreHeaders() {
	header := g.client.Header()
	clear(header)
	maps.Copy(header, g.headersBefore)
}

// KeepBlockVerdict is called once the attempt is recorded as failed. A prompt
// block is a verdict the upstream gave properly; recorded as an unusable
// upstream answer, the final row would count the caller's own blocked prompt
// as our failure.
func (g *EmptyAnswerGuard) KeepBlockVerdict(c *gin.Context) {
	if g != nil && g.blockedAttempt != nil {
		common.ExistingSLAOutcome(c).EndOnAttempt(*g.blockedAttempt)
	}
}

// ForgetAttempt removes what a discarded attempt left on the request, so the
// next one starts as the first did: an unsent first chunk, no search call to
// bill, no reject reason.
func (g *EmptyAnswerGuard) ForgetAttempt(c *gin.Context, info *relaycommon.RelayInfo) {
	if g == nil || !g.discarded {
		return
	}
	c.Keys = maps.Clone(g.keysBefore)
	info.RestoreResponseState(g.responseBefore)
}

// FinalRowElsewhere reports whether the request, were it to end now, would
// end on something other than the attempt that just failed, whose error row
// is then not the final one.
func (g *EmptyAnswerGuard) FinalRowElsewhere() bool {
	return g != nil && g.fallback != nil && (g.fallback.err == nil || g.fallback.attempt != g.attempts)
}

// Settle ends a request no channel answered better. With no empty answer to
// fall back to it returns err as it is. Otherwise the client is sent that
// answer and nil is returned, or its error is returned to be reported.
func (g *EmptyAnswerGuard) Settle(c *gin.Context, info *relaycommon.RelayInfo, err *types.NewAPIError) (result *types.NewAPIError, fellBack bool) {
	if g == nil || g.fallback == nil || err == nil || requestContextDone(c) {
		return err, false
	}
	answer := g.fallback
	g.fallback = nil
	usedChannels, _ := c.Get("use_channel")
	c.Keys = maps.Clone(answer.keys)
	c.Set("use_channel", usedChannels)
	info.RestoreAttemptState(answer.info)
	outcome := common.ExistingSLAOutcome(c)
	outcome.EndOnAttempt(answer.sla)
	if answer.err != nil {
		if answer.err.GetErrorCode() != types.ErrorCodePromptBlocked {
			outcome.AttemptFailed(info.UpstreamModelName)
		}
		return answer.err, true
	}
	info.LastError = nil
	header := g.client.Header()
	clear(header)
	maps.Copy(header, answer.header)
	g.client.WriteHeader(answer.status)
	_, _ = g.client.Write(answer.body)
	_ = FlushWriter(c)
	answer.settle()
	return nil, true
}

// answerGate is the client's writer for one attempt. Response writes of one
// attempt are serialized by their callers, pings included, so it has no lock.
type answerGate struct {
	gin.ResponseWriter
	format  types.RelayFormat
	holding bool

	status int
	held   bytes.Buffer
	// read is how much of held has been judged.
	read     int
	wholeDoc bool
	finish   []string
	pinged   bool
}

// Unwrap lets http.ResponseController reach the connection's deadlines.
func (w *answerGate) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *answerGate) WriteHeader(code int) {
	if !w.holding {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	if code > 0 {
		w.status = code
	}
}

func (w *answerGate) WriteHeaderNow() {
	if !w.holding {
		w.ResponseWriter.WriteHeaderNow()
	}
}

func (w *answerGate) Status() int {
	if w.holding && w.status > 0 {
		return w.status
	}
	return w.ResponseWriter.Status()
}

func (w *answerGate) Size() int {
	if w.holding && w.held.Len() > 0 {
		return max(w.ResponseWriter.Size(), 0) + w.held.Len()
	}
	return w.ResponseWriter.Size()
}

func (w *answerGate) Written() bool {
	return w.ResponseWriter.Written() || (w.holding && w.held.Len() > 0)
}

func (w *answerGate) WriteString(s string) (int, error) {
	if !w.holding {
		return w.ResponseWriter.WriteString(s)
	}
	return w.Write([]byte(s))
}

func (w *answerGate) Write(data []byte) (int, error) {
	if !w.holding {
		return w.ResponseWriter.Write(data)
	}
	if bytes.HasPrefix(data, []byte(":")) {
		w.pinged = true
		return w.ResponseWriter.Write(data)
	}
	w.held.Write(data)
	if !w.stillEmpty(false) || w.held.Len() > maxHeldAnswerBytes {
		return len(data), w.release()
	}
	return len(data), nil
}

func (w *answerGate) Flush() {
	if w.holding && !w.pinged && !w.stillEmpty(true) {
		_ = w.release()
	}
	if !w.holding || w.pinged {
		w.pinged = false
		w.ResponseWriter.Flush()
	}
}

// release sends what was held and stops holding.
func (w *answerGate) release() error {
	if !w.holding {
		return nil
	}
	w.holding = false
	if w.status > 0 {
		w.ResponseWriter.WriteHeader(w.status)
	}
	if w.held.Len() == 0 {
		return nil
	}
	_, err := w.ResponseWriter.Write(w.held.Bytes())
	w.held = bytes.Buffer{}
	return err
}

// stillEmpty judges the complete lines not judged yet, and with atEnd also a
// last one without its newline. A whole JSON document is judged at the end.
func (w *answerGate) stillEmpty(atEnd bool) bool {
	if w.read == 0 && !w.wholeDoc {
		start := bytes.TrimLeft(w.held.Bytes(), " \r\n\t")
		w.wholeDoc = len(start) > 0 && start[0] == '{'
	}
	if w.wholeDoc {
		return true
	}
	for w.read < w.held.Len() {
		rest := w.held.Bytes()[w.read:]
		end := bytes.IndexByte(rest, '\n')
		if end < 0 {
			if !atEnd {
				return true
			}
			end = len(rest) - 1
		}
		line := strings.TrimSpace(string(rest[:end+1]))
		w.read += end + 1
		if payload, ok := strings.CutPrefix(line, "data:"); ok {
			if !w.note(payload) {
				return false
			}
		} else if line != "" && !strings.HasPrefix(line, "event:") && !strings.HasPrefix(line, "id:") {
			return false
		}
	}
	return true
}

func (w *answerGate) note(payload string) bool {
	finish, empty := emptyFrame(w.format, payload)
	w.finish = append(w.finish, finish...)
	return empty
}

// emptyAnswer judges the whole answer once the handler is done with it.
func (w *answerGate) emptyAnswer(info *relaycommon.RelayInfo, usage *dto.Usage) (reason string, empty bool) {
	if w.Status() != http.StatusOK {
		return "", false
	}
	if usage != nil && (usage.CompletionTokens > 0 || usage.OutputTokens > 0 || usage.CompletionTokenDetails.ReasoningTokens > 0) {
		return "", false
	}
	// A stream that was cut off or timed out is a different failure, with its
	// own report to the client.
	if !info.StreamStatus.IsNormalEnd() {
		return "", false
	}
	if w.held.Len() == 0 {
		return "", info.IsStream
	}
	if !w.stillEmpty(true) || (w.wholeDoc && !w.note(w.held.String())) {
		return "", false
	}
	return emptyFinish(w.finish, callerSetStops(info.Request), info.GetFinalRequestRelayFormat() == types.RelayFormatClaude)
}

func callerSetStops(request dto.Request) bool {
	switch r := request.(type) {
	case *dto.GeneralOpenAIRequest:
		return r.Stop != nil
	case *dto.ClaudeRequest:
		return len(r.StopSequences) > 0
	case *dto.GeminiChatRequest:
		return len(r.GenerationConfig.StopSequences) > 0
	}
	return false
}
