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
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: how the relay loop retries, beyond what upstream's loop did.
//
// Three things, each off unless an option turns it on:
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
//   - a neutral 503 in place of a supplier's 401/402/403/429 once every
//     attempt has failed (MaskUpstreamCredentialErrors). Those statuses are
//     about our key or our quota at the supplier; passed on, they tell the
//     caller to fix their own key or slow down.
//
// GroupRetryPolicy overrides the count, the status list and the backoff for
// one group.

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

// reportAttemptToBreaker tells the channel's circuit breaker what the attempt
// came to. A failure is the supplier's doing: a 5xx, a timeout, a connection
// or TLS error, or a 401/402/403/429, which is our credential or quota there.
// Everything else says nothing about the channel.
func reportAttemptToBreaker(c *gin.Context, channelId int, err *types.NewAPIError) {
	if err == nil {
		model.ReportChannelBreakerResult(channelId, model.ChannelBreakerSuccess)
		return
	}
	model.ReportChannelBreakerResult(channelId, breakerResultOf(common.ExistingSLAOutcome(c), clientGone(c)))
}

func breakerResultOf(outcome *common.SLAOutcome, callerGone bool) model.ChannelBreakerResult {
	if outcome == nil || callerGone {
		return model.ChannelBreakerNeutral
	}
	switch outcome.UpstreamKind() {
	case common.SLAUpstreamTimeout, common.SLAUpstreamConnectError, common.SLAUpstreamTLSError:
		return model.ChannelBreakerFailure
	case common.SLAUpstreamHTTPError:
		status := outcome.UpstreamStatus()
		if status >= http.StatusInternalServerError || isUpstreamCredentialStatus(status) {
			return model.ChannelBreakerFailure
		}
	}
	return model.ChannelBreakerNeutral
}

func isUpstreamCredentialStatus(status int) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusTooManyRequests:
		return true
	}
	return false
}

const (
	upstreamUnavailableCode    = types.ErrorCode("upstream_unavailable")
	upstreamUnavailableMessage = "The upstream service is temporarily unavailable. Please retry later."
	maskedCredentialErrorKey   = "unifyapi_masked_upstream_credential_error"
)

// shouldMaskUpstreamCredentialError reports whether the attempt that just
// failed, being the last, ends in a supplier's 401/402/403/429 that the
// caller should not be shown.
func shouldMaskUpstreamCredentialError(c *gin.Context) bool {
	if !operation_setting.MaskUpstreamCredentialErrors() {
		return false
	}
	outcome := common.ExistingSLAOutcome(c)
	return outcome != nil && outcome.UpstreamKind() == common.SLAUpstreamHTTPError && isUpstreamCredentialStatus(outcome.UpstreamStatus())
}

// maskedUpstreamCredentialError is what the caller is sent in its place. The
// attempt's own log row keeps the supplier's status in other.status_code and
// sla.upstream_status; sla.status is this 503, because that is what was sent.
func maskedUpstreamCredentialError() *types.NewAPIError {
	return types.NewErrorWithStatusCode(errors.New(upstreamUnavailableMessage), upstreamUnavailableCode,
		http.StatusServiceUnavailable, types.ErrOptionWithSkipRetry())
}
