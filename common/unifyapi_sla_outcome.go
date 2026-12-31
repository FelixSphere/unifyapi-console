/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package common

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: what one client request came to, for the `other.sla` object
// on its log row.
//
// A customer contract makes our own `logs` rows the basis of the SLA: per
// model, per five minutes, failed / valid requests. Before this, a request
// that failed after two retries left three type-5 rows and nothing said which
// one the client received, how many attempts there were or how long we spent
// before the first upstream call. SLAOutcome is carried on the gin context
// for the life of the request and is rendered onto the row that is already
// being written, so it costs no extra database round trip.
const (
	// RequestReceivedAtKey holds the time the RequestId middleware saw the
	// request, the earliest point every route shares.
	RequestReceivedAtKey = "unifyapi_request_received_at"
	slaOutcomeContextKey = "unifyapi_sla_outcome"
)

// Values of sla.upstream_kind: how the last upstream attempt ended.
const (
	SLAUpstreamOK           = "ok"            // the upstream answered below 400 and we relayed it
	SLAUpstreamHTTPError    = "http_error"    // the upstream answered 400 or above
	SLAUpstreamBadResponse  = "bad_response"  // the upstream answered below 400 but we could not use the answer
	SLAUpstreamTimeout      = "timeout"       // no response headers before a deadline
	SLAUpstreamConnectError = "connect_error" // DNS, refused, reset, EOF: no HTTP response and not a timeout
	SLAUpstreamTLSError     = "tls_error"     // the TLS handshake or certificate check failed
	SLAUpstreamClientGone   = "client_gone"   // the caller hung up while we waited for headers
	SLAUpstreamNotSent      = "not_sent"      // nothing was sent upstream
)

// SLAStatusClientClosed is sla.status for a request whose caller had gone
// before we answered: nginx's 499, "client closed request". The error the
// relay then writes goes to a closed connection, so the 5xx it carries was
// never received by anyone and is not a 5xx returned by the platform.
// other.status_code keeps the status the relay produced.
const SLAStatusClientClosed = 499

// Values of sla.refused_by: why we answered without sending anything upstream.
const (
	SLARefusedAuth             = "auth"
	SLARefusedBalance          = "balance"
	SLARefusedBadRequest       = "bad_request"
	SLARefusedRateLimitUser    = "rate_limit_user"
	SLARefusedRateLimitChannel = "rate_limit_channel"
	SLARefusedContentFilter    = "content_filter"
	SLARefusedOverload         = "overload"
	SLARefusedNoChannel        = "no_channel"
	// Reserved. Nothing sets it yet: a maintenance window has no
	// representation in the gateway.
	SLARefusedMaintenance = "maintenance"
	// A request surge protection shed: see unifyapi_surge.go.
	SLARefusedDegraded = "degraded"
)

// SLARecord is the `other.sla` object of a final row. Every key but panic is
// always present so a success row and a failure row have the same shape; a
// value that does not apply is null.
type SLARecord struct {
	Final          bool    `json:"final"`
	Status         int     `json:"status"`
	StreamError    bool    `json:"stream_error"`
	Attempts       int     `json:"attempts"`
	Channels       []int   `json:"channels"`
	Switched       bool    `json:"switched"`
	UpstreamStatus *int    `json:"upstream_status"`
	UpstreamKind   string  `json:"upstream_kind"`
	UpstreamModel  *string `json:"upstream_model"`
	TotalMs        int64   `json:"total_ms"`
	UpstreamMs     *int64  `json:"upstream_ms"`
	GatewayMs      *int64  `json:"gateway_ms"`
	RefusedBy      *string `json:"refused_by"`
	// The last attempt that was actually sent upstream. They equal
	// upstream_status / upstream_kind unless the request ended on a step of
	// our own after an earlier attempt, e.g. a retry that found no channel.
	LastUpstreamStatus *int    `json:"last_upstream_status"`
	LastUpstreamKind   *string `json:"last_upstream_kind"`
	// Panic is present, and true, only on the row written for a request that
	// ended in a recovered panic.
	Panic bool `json:"panic,omitempty"`
	// Degraded and Surge: surge protection found this request's user (or
	// group) and model in a surge when it arrived. Surge is the evidence and
	// is on every final row of such a request; Degraded is true only when
	// the request then failed upstream or was shed for the surge (see
	// slaDegraded). Both are absent outside a detected surge.
	Degraded bool      `json:"degraded,omitempty"`
	Surge    *SLASurge `json:"surge,omitempty"`
	// BreakerSkipped: channels selection left out for this request because
	// their circuit breaker was open. Admin-only, like channels.
	BreakerSkipped []int `json:"breaker_skipped,omitempty"`
}

// SLAAttemptRecord is the `other.sla` object of an attempt's error row that is
// not what the client received, because another attempt followed it.
type SLAAttemptRecord struct {
	Final          bool    `json:"final"`
	Attempt        int     `json:"attempt"`
	UpstreamStatus *int    `json:"upstream_status"`
	UpstreamKind   string  `json:"upstream_kind"`
	UpstreamModel  *string `json:"upstream_model"`
}

type SLAOutcome struct {
	mu             sync.Mutex
	start          time.Time
	firstSentAt    time.Time
	upstreamWait   time.Duration
	channels       []int
	upstreamStatus int
	upstreamKind   string
	upstreamModel  string
	finalClaimed   bool
	// What the last attempt that reached an upstream came to; never reset.
	lastSentStatus int
	lastSentKind   string
	surge          *SLASurge
	// The stream ended because the caller left, not because it failed.
	streamEndedByCaller bool
	breakerSkipped      []int
	// The caller's request context was already done when the final error
	// row was written: nobody received the error.
	callerGone bool
}

// SLAOutcomeOf returns the request's outcome, creating it on first use.
func SLAOutcomeOf(c *gin.Context) *SLAOutcome {
	if c == nil {
		return nil
	}
	if existing := ExistingSLAOutcome(c); existing != nil {
		return existing
	}
	start, ok := c.Get(RequestReceivedAtKey)
	startTime, isTime := start.(time.Time)
	if !ok || !isTime || startTime.IsZero() {
		startTime = time.Now()
	}
	outcome := &SLAOutcome{start: startTime, upstreamKind: SLAUpstreamNotSent}
	c.Set(slaOutcomeContextKey, outcome)
	return outcome
}

// ExistingSLAOutcome returns the outcome only if the relay started one, so a
// path that shares relay code without being a client request (a channel test,
// task billing) adds nothing to its rows.
func ExistingSLAOutcome(c *gin.Context) *SLAOutcome {
	if c == nil {
		return nil
	}
	value, ok := c.Get(slaOutcomeContextKey)
	if !ok {
		return nil
	}
	outcome, _ := value.(*SLAOutcome)
	return outcome
}

// BeginAttempt records that a channel was chosen for the next attempt.
func (o *SLAOutcome) BeginAttempt(channelId int) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.channels = append(o.channels, channelId)
	o.upstreamStatus = 0
	o.upstreamKind = SLAUpstreamNotSent
	o.upstreamModel = ""
}

// UpstreamSent marks the moment the attempt's request leaves for the
// upstream. The first one ends the time counted as gateway_ms.
func (o *SLAOutcome) UpstreamSent(upstreamModel string) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.firstSentAt.IsZero() {
		o.firstSentAt = time.Now()
	}
	o.upstreamModel = upstreamModel
}

// UpstreamAnswered records how the wait for response headers ended.
func (o *SLAOutcome) UpstreamAnswered(status int, err error, clientGone bool, waited time.Duration) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.upstreamWait += waited
	defer func() { o.lastSentStatus, o.lastSentKind = o.upstreamStatus, o.upstreamKind }()
	if err != nil {
		o.upstreamStatus = 0
		o.upstreamKind = ClassifyUpstreamTransportError(err, clientGone)
		return
	}
	o.upstreamStatus = status
	if status >= 400 {
		o.upstreamKind = SLAUpstreamHTTPError
		return
	}
	o.upstreamKind = SLAUpstreamOK
}

// EndedOnOwnStep is called when the request ends with an answer of our own
// on a step that sent nothing: before any attempt, or after one when the next
// channel could not be chosen. The final row then describes that step, and
// the attempt before it is kept in last_upstream_*.
func (o *SLAOutcome) EndedOnOwnStep() {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.upstreamStatus = 0
	o.upstreamKind = SLAUpstreamNotSent
}

// SLAAttemptState is how one attempt stood, kept so the request can end on
// that attempt after later ones came to nothing.
type SLAAttemptState struct {
	upstreamStatus int
	upstreamKind   string
	upstreamModel  string
}

// CurrentAttempt returns how the current attempt stands.
func (o *SLAOutcome) CurrentAttempt() SLAAttemptState {
	if o == nil {
		return SLAAttemptState{}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return SLAAttemptState{upstreamStatus: o.upstreamStatus, upstreamKind: o.upstreamKind, upstreamModel: o.upstreamModel}
}

// EndOnAttempt makes an earlier attempt the one the final row describes: the
// client is sent what that attempt came to. last_upstream_* and the list of
// channels still say what was sent after it.
func (o *SLAOutcome) EndOnAttempt(state SLAAttemptState) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.upstreamStatus, o.upstreamKind, o.upstreamModel = state.upstreamStatus, state.upstreamKind, state.upstreamModel
}

// AttemptFailed is called when an attempt ended in an error. An attempt whose
// upstream answered below 400 failed on what came back, not on the status.
func (o *SLAOutcome) AttemptFailed(upstreamModel string) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.upstreamKind == SLAUpstreamOK {
		o.upstreamKind = SLAUpstreamBadResponse
		o.lastSentKind = SLAUpstreamBadResponse
	}
	if o.upstreamModel == "" {
		o.upstreamModel = upstreamModel
	}
}

// AttemptReportedUpstreamStatus covers an adaptor that does not go through
// the shared HTTP client (AWS Bedrock's SDK): the error is the only record
// that the upstream was reached.
func (o *SLAOutcome) AttemptReportedUpstreamStatus(status int) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.upstreamKind != SLAUpstreamNotSent {
		return
	}
	o.upstreamStatus = status
	o.upstreamKind = SLAUpstreamHTTPError
	o.lastSentStatus, o.lastSentKind = status, SLAUpstreamHTTPError
}

// UpstreamKind is how the current attempt stands.
func (o *SLAOutcome) UpstreamKind() string {
	if o == nil {
		return SLAUpstreamNotSent
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.upstreamKind
}

// Attempts is the number of channels tried so far.
func (o *SLAOutcome) Attempts() int {
	if o == nil {
		return 0
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.channels)
}

// ClaimFinal reports true exactly once per request: the row that takes it is
// the one marked final.
func (o *SLAOutcome) ClaimFinal() bool {
	if o == nil {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.finalClaimed {
		return false
	}
	o.finalClaimed = true
	return true
}

// FinalClaimed reports whether a row has already been marked final.
func (o *SLAOutcome) FinalClaimed() bool {
	if o == nil {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.finalClaimed
}

// Record renders the outcome for the row the client's response corresponds
// to. status is the HTTP status the client was sent.
func (o *SLAOutcome) Record(final bool, status int, streamError bool, refusedBy string) *SLARecord {
	if o == nil {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	record := &SLARecord{
		Final:        final,
		Status:       status,
		StreamError:  streamError,
		Attempts:     len(o.channels),
		Channels:     append([]int{}, o.channels...),
		UpstreamKind: o.upstreamKind,
		TotalMs:      time.Since(o.start).Milliseconds(),
	}
	distinct := map[int]struct{}{}
	for _, id := range o.channels {
		distinct[id] = struct{}{}
	}
	record.Switched = len(distinct) > 1
	// A success through an adaptor with its own client never passed
	// UpstreamAnswered; the response itself says the upstream answered.
	if status < 400 && record.UpstreamKind == SLAUpstreamNotSent && len(o.channels) > 0 {
		record.UpstreamKind = SLAUpstreamOK
	}
	if o.upstreamStatus > 0 {
		record.UpstreamStatus = GetPointer(o.upstreamStatus)
	}
	if o.upstreamModel != "" {
		record.UpstreamModel = GetPointer(o.upstreamModel)
	}
	if !o.firstSentAt.IsZero() {
		record.GatewayMs = GetPointer(o.firstSentAt.Sub(o.start).Milliseconds())
		record.UpstreamMs = GetPointer(o.upstreamWait.Milliseconds())
	}
	if refusedBy != "" {
		record.RefusedBy = GetPointer(refusedBy)
	}
	if len(o.breakerSkipped) > 0 {
		record.BreakerSkipped = append([]int{}, o.breakerSkipped...)
	}
	if o.surge != nil && final {
		evidence := *o.surge
		record.Surge = &evidence
		record.Degraded = slaDegraded(record.UpstreamKind, o.upstreamStatus, streamError, o.streamEndedByCaller, refusedBy)
	}
	// UNIFYAPI-FORK: an error answered to nobody is recorded as 499, not as
	// the 5xx the relay wrote to the closed connection. upstream_kind still
	// says what the attempt came to.
	if status >= 400 && (o.callerGone || record.UpstreamKind == SLAUpstreamClientGone) {
		record.Status = SLAStatusClientClosed
	}
	if o.lastSentStatus > 0 {
		record.LastUpstreamStatus = GetPointer(o.lastSentStatus)
	}
	if o.lastSentKind != "" {
		record.LastUpstreamKind = GetPointer(o.lastSentKind)
	} else if record.UpstreamKind == SLAUpstreamOK {
		// The adaptor-with-its-own-client success, as above.
		record.LastUpstreamKind = GetPointer(SLAUpstreamOK)
	}
	return record
}

// AttemptRecord renders the current attempt for an error row that another
// attempt will follow.
func (o *SLAOutcome) AttemptRecord() *SLAAttemptRecord {
	if o == nil {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	record := &SLAAttemptRecord{Attempt: len(o.channels), UpstreamKind: o.upstreamKind}
	if o.upstreamStatus > 0 {
		record.UpstreamStatus = GetPointer(o.upstreamStatus)
	}
	if o.upstreamModel != "" {
		record.UpstreamModel = GetPointer(o.upstreamModel)
	}
	return record
}

// ClassifyUpstreamTransportError names why no HTTP response came back.
//
// The order matters: a TLS handshake that timed out is a timeout, and a
// cancelled context is the caller's doing only when the caller is gone.
func ClassifyUpstreamTransportError(err error, clientGone bool) string {
	if clientGone {
		return SLAUpstreamClientGone
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return SLAUpstreamTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return SLAUpstreamTimeout
	}
	var (
		recordHeader tls.RecordHeaderError
		certVerify   *tls.CertificateVerificationError
		unknownCA    x509.UnknownAuthorityError
		hostname     x509.HostnameError
		certInvalid  x509.CertificateInvalidError
	)
	if errors.As(err, &recordHeader) || errors.As(err, &certVerify) || errors.As(err, &unknownCA) ||
		errors.As(err, &hostname) || errors.As(err, &certInvalid) {
		return SLAUpstreamTLSError
	}
	text := err.Error()
	// The last is net/http's wording for a plain-HTTP answer to a TLS hello.
	if strings.Contains(text, "tls: ") || strings.Contains(text, "x509: ") || strings.Contains(text, "HTTP response to HTTPS client") {
		return SLAUpstreamTLSError
	}
	return SLAUpstreamConnectError
}

// slaDegraded decides sla.degraded for a request that arrived during a
// detected surge. It is judged on what happened upstream, never on the status
// the client was sent (which masking can replace):
//
//   - we shed it for the surge (refused_by degraded), or
//   - the upstream attempt failed with a 5xx, a 429, a timeout or a
//     connection/TLS error, or
//   - the upstream answered and its stream then failed while the caller was
//     still there.
//
// Not degraded: a success, a caller who hung up (before or during the
// stream), a caller's own 4xx, a content refusal, a supplier's 401/402/403
// (our credentials there, not load), and any other refusal of ours.
func slaDegraded(upstreamKind string, upstreamStatus int, streamError bool, streamEndedByCaller bool, refusedBy string) bool {
	if refusedBy != "" {
		return refusedBy == SLARefusedDegraded
	}
	switch upstreamKind {
	case SLAUpstreamTimeout, SLAUpstreamConnectError, SLAUpstreamTLSError:
		return true
	case SLAUpstreamHTTPError:
		return upstreamStatus >= 500 || upstreamStatus == 429
	case SLAUpstreamOK:
		return streamError && !streamEndedByCaller
	}
	return false
}

// NoteStreamEndedByCaller records that the stream ended because the caller
// left. sla.stream_error still says the stream did not end normally; it is
// not a failure of the upstream.
func (o *SLAOutcome) NoteStreamEndedByCaller() {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.streamEndedByCaller = true
}

// CallerLeftBeforeNextAttempt records that the request ended between two
// attempts because the caller went away: the final step sent nothing and
// answered nobody. What the last attempt got stays in last_upstream_*.
func (o *SLAOutcome) CallerLeftBeforeNextAttempt() {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.upstreamStatus = 0
	o.upstreamKind = SLAUpstreamClientGone
}

// NoteCallerGone records that the caller's request context was done when the
// request's final error row was written, so the error reached nobody.
func (o *SLAOutcome) NoteCallerGone() {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.callerGone = true
}

// NoteSurge records that surge protection found the request inside a surge.
func (o *SLAOutcome) NoteSurge(evidence *SLASurge) {
	if o == nil || evidence == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.surge = evidence
}

// SetBreakerSkipped records the channels selection has left out so far.
func (o *SLAOutcome) SetBreakerSkipped(channelIds []int) {
	if o == nil || len(channelIds) == 0 {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.breakerSkipped = append(o.breakerSkipped[:0], channelIds...)
}

// UpstreamStatus is the HTTP status the current attempt's upstream answered
// with, or 0 when it gave none.
func (o *SLAOutcome) UpstreamStatus() int {
	if o == nil {
		return 0
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.upstreamStatus
}
