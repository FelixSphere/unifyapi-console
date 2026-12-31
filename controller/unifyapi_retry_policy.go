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
	"errors"
	"math/rand"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: how the relay loop retries, beyond what upstream's loop did.
//
// Four things, each off unless an option turns it on:
//
//   - a wait between attempts (RetryBackoffBaseMs), doubled per retry with
//     jitter and capped (RetryBackoffMaxMs). The worst case it adds to one
//     request is the sum of the ceilings: base 200 and max 2000 with
//     RetryTimes 2 is at most 200 + 400 = 600 ms on top of the attempts
//     themselves. It never waits for a caller who has gone.
//   - 504 and 524 retried, on another channel only
//     (RetryGatewayTimeoutOnOtherChannel). Upstream excludes them in code
//     because a gateway timeout does not say the origin stopped: a long call
//     may still be running, and billed, at the supplier, and sending it again
//     pays twice for an answer that is likely to time out the same way. Here
//     the request is never sent back to a channel it has used, and it stops
//     with the timeout it got when no other channel can serve.
//   - a neutral 503 in place of a supplier's 401/402/429 once every
//     attempt has failed (MaskUpstreamCredentialErrors). Those statuses are
//     about our key or our quota at the supplier; passed on, they tell the
//     caller to fix their own key or slow down. Not 403: see
//     supplierAccountStatuses.
//
//   - an answer with nothing in it treated as a failed attempt and retried,
//     on another channel only (RetryEmptyAnswerOnOtherChannel). See
//     relay/helper/unifyapi_empty_answer.go.
//
// GroupRetryPolicy overrides the count, the status list, the backoff and
// both of the other-channel switches for one group.

const retryPolicyContextKey = "unifyapi_retry_policy"

// retryPolicyFor resolves the request's policy once and keeps it for the
// loop: an option save in the middle of a request does not change its rules.
func retryPolicyFor(c *gin.Context) operation_setting.RetryPolicy {
	if value, ok := c.Get(retryPolicyContextKey); ok {
		if policy, ok := value.(operation_setting.RetryPolicy); ok {
			return policy
		}
	}
	policy := operation_setting.ResolveRetryPolicy(
		common.GetContextKeyString(c, constant.ContextKeyUsingGroup),
		common.GetContextKeyString(c, constant.ContextKeyUserGroup),
	)
	c.Set(retryPolicyContextKey, policy)
	return policy
}

// mayRetryEmptyAnswer reports whether an attempt that came back empty may be
// followed by another. The policy's status list has no say (a prompt block is
// a 400), the other reasons in shouldRetry not to retry have.
func mayRetryEmptyAnswer(c *gin.Context) bool {
	_, pinned := c.Get("specific_channel_id")
	return !pinned && !clientGone(c) && !service.ShouldSkipRetryAfterChannelAffinityFailure(c)
}

var retryBackoffSleeper atomic.Pointer[func(ctx context.Context, wait time.Duration) bool]

// SetRetryBackoffSleeperForTest replaces the wait between attempts and
// returns the function that restores it. The sleeper reports whether the
// whole wait passed.
func SetRetryBackoffSleeperForTest(sleeper func(ctx context.Context, wait time.Duration) bool) func() {
	previous := retryBackoffSleeper.Swap(&sleeper)
	return func() { retryBackoffSleeper.Store(previous) }
}

// waitBeforeRetry sleeps the policy's backoff before the attempt with this
// retry index. False means the caller went away meanwhile and no attempt
// should follow.
func waitBeforeRetry(c *gin.Context, policy operation_setting.RetryPolicy, retryIndex int) bool {
	wait := policy.Backoff(retryIndex, rand.Float64())
	if wait <= 0 {
		return true
	}
	if clientGone(c) {
		return false
	}
	ctx := c.Request.Context()
	if sleeper := retryBackoffSleeper.Load(); sleeper != nil && *sleeper != nil {
		return (*sleeper)(ctx, wait)
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// supplierAccountStatuses are the upstream statuses that are about OUR
// account at the supplier: 401 (our key), 402 (our balance), 429 (our quota
// or rate there). They count as a channel failure for the circuit breaker,
// and they are what MaskUpstreamCredentialErrors hides from the caller.
//
// 403 is deliberately not one of them. Suppliers use it for moderation
// refusals of the caller's own input (OpenRouter: "Your input was flagged"),
// so counting it would let one caller's flagged prompts open the channel's
// breaker for everyone, and masking it would turn a refusal the caller must
// act on into "503, please retry". A 403 passes through as it is and says
// nothing about the channel.
var supplierAccountStatuses = map[int]struct{}{
	http.StatusUnauthorized:    {},
	http.StatusPaymentRequired: {},
	http.StatusTooManyRequests: {},
}

func isSupplierAccountStatus(status int) bool {
	_, ok := supplierAccountStatuses[status]
	return ok
}

// recordAttemptFailure notes a failed attempt on the request's outcome and
// then tells the channel's circuit breaker. In that order: an adaptor with
// its own HTTP client (Bedrock) only gets its upstream status onto the
// outcome in the first step, and the breaker classifies from the outcome.
func recordAttemptFailure(c *gin.Context, info *relaycommon.RelayInfo, channelId int, err *types.NewAPIError, last bool) {
	noteSLAAttemptFailed(c, info, err, last)
	service.BreakerProbeAttempted(c, channelId)
	model.ReportChannelBreakerResult(channelId, breakerResultOf(common.ExistingSLAOutcome(c), clientGone(c)))
}

// recordAttemptSuccess tells the channel's circuit breaker the attempt
// succeeded.
func recordAttemptSuccess(c *gin.Context, channelId int) {
	service.BreakerProbeAttempted(c, channelId)
	model.ReportChannelBreakerResult(channelId, model.ChannelBreakerSuccess)
}

// breakerResultOf classifies an attempt for the breaker. A failure is the
// supplier's doing: a 5xx, a timeout, a connection or TLS error, or one of
// supplierAccountStatuses. Everything else says nothing about the channel.
func breakerResultOf(outcome *common.SLAOutcome, callerGone bool) model.ChannelBreakerResult {
	if outcome == nil || callerGone {
		return model.ChannelBreakerNeutral
	}
	switch outcome.UpstreamKind() {
	case common.SLAUpstreamTimeout, common.SLAUpstreamConnectError, common.SLAUpstreamTLSError:
		return model.ChannelBreakerFailure
	case common.SLAUpstreamHTTPError:
		status := outcome.UpstreamStatus()
		if status >= http.StatusInternalServerError || isSupplierAccountStatus(status) {
			return model.ChannelBreakerFailure
		}
	}
	return model.ChannelBreakerNeutral
}

const (
	upstreamUnavailableCode    = types.ErrorCode("upstream_unavailable")
	upstreamUnavailableMessage = "The upstream service is temporarily unavailable. Please retry later."
)

// finalErrorIsMaskedSupplierStatus is the one place that decides whether the
// error a request ends with is replaced for the caller: masking is on and
// the last thing an upstream answered this request's current attempt was one
// of supplierAccountStatuses. It is asked when the final attempt's row is
// written and again where the response is written, and both read the same
// outcome, so the row's sla.status and the response cannot disagree, whichever
// branch of the loop the request left by. fromAttempt is false for an answer
// of our own (no channel, a limit), which is never masked.
func finalErrorIsMaskedSupplierStatus(c *gin.Context, fromAttempt bool) bool {
	if !fromAttempt || !operation_setting.MaskUpstreamCredentialErrors() {
		return false
	}
	outcome := common.ExistingSLAOutcome(c)
	return outcome != nil && outcome.UpstreamKind() == common.SLAUpstreamHTTPError && isSupplierAccountStatus(outcome.UpstreamStatus())
}

// maskedUpstreamCredentialError is what the caller is sent in its place. The
// attempt's own log row keeps the supplier's status in other.status_code and
// sla.upstream_status; sla.status is this 503, because that is what was sent.
func maskedUpstreamCredentialError() *types.NewAPIError {
	return types.NewErrorWithStatusCode(errors.New(upstreamUnavailableMessage), upstreamUnavailableCode,
		http.StatusServiceUnavailable, types.ErrOptionWithSkipRetry())
}
