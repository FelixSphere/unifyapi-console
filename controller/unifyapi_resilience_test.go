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
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UNIFYAPI-FORK: retry policy, circuit breaker and surge protection, driven
// through TokenAuth -> Distribute -> Relay against httptest upstreams. The
// fixture is the SLA one: upstream N is the channel attempt N goes to.

func setResilience(t *testing.T, options map[string]string) {
	t.Helper()
	operation_setting.ResetResilienceOptionsForTest()
	t.Cleanup(operation_setting.ResetResilienceOptionsForTest)
	for key, value := range options {
		handled, err := operation_setting.UpdateResilienceOption(key, value)
		require.True(t, handled, key)
		require.NoError(t, err, key)
	}
}

func setRetryStatusCodes(t *testing.T, codes string) {
	t.Helper()
	previous := operation_setting.AutomaticRetryStatusCodesToString()
	require.NoError(t, operation_setting.AutomaticRetryStatusCodesFromString(codes))
	t.Cleanup(func() { require.NoError(t, operation_setting.AutomaticRetryStatusCodesFromString(previous)) })
}

// recordBackoff replaces the wait between attempts with one that returns at
// once and keeps what it was asked to wait.
func recordBackoff(t *testing.T, callerStays bool) *[]time.Duration {
	t.Helper()
	var waits []time.Duration
	restore := SetRetryBackoffSleeperForTest(func(_ context.Context, wait time.Duration) bool {
		waits = append(waits, wait)
		return callerStays
	})
	t.Cleanup(restore)
	return &waits
}

const upstream5xxBody = `{"error":{"message":"upstream exploded","type":"server_error"}}`

func TestWithEveryOptionAtItsDefaultTheRelayRetriesAsItDidBefore(t *testing.T) {
	setResilience(t, nil)
	waits := recordBackoff(t, true)

	t.Run("an upstream 429 moves to the next channel with no wait", func(t *testing.T) {
		first := newSLAUpstream(t, slaAnswerError(http.StatusTooManyRequests, `{"error":{"message":"slow down","type":"rate_limit_error"}}`))
		second := newSLAUpstream(t, slaAnswerOK)
		f := setupSLAFixture(t, first.server.URL, second.server.URL)

		response := f.send(t, slaChatBody)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		assert.Equal(t, 1, first.calls)
		assert.Equal(t, 1, second.calls)
		for _, row := range f.rows(t) {
			for _, key := range []string{"degraded", "surge", "breaker_skipped"} {
				assert.NotContains(t, row.SLA, key)
			}
		}
	})

	t.Run("a 504 is not retried", func(t *testing.T) {
		first := newSLAUpstream(t, slaAnswerError(http.StatusGatewayTimeout, upstream5xxBody))
		second := newSLAUpstream(t, slaAnswerOK)
		f := setupSLAFixture(t, first.server.URL, second.server.URL)

		response := f.send(t, slaChatBody)
		assert.Equal(t, http.StatusGatewayTimeout, response.Code)
		assert.Zero(t, second.calls)
	})

	t.Run("a supplier's 401 on every channel reaches the caller as it is", func(t *testing.T) {
		first := newSLAUpstream(t, slaAnswerError(http.StatusUnauthorized, `{"error":{"message":"bad key","type":"authentication_error"}}`))
		f := setupSLAFixture(t, first.server.URL)

		response := f.send(t, slaChatBody)
		assert.Equal(t, http.StatusUnauthorized, response.Code)
		assert.Equal(t, 3, first.calls, "RetryTimes 2 is three attempts")
	})

	assert.Empty(t, *waits, "RetryBackoffBaseMs 0 never waits")
	assert.Empty(t, model.ChannelBreakerStates(), "the breaker counted nothing")
}

func TestBackoffWaitsBetweenAttemptsWithinItsBounds(t *testing.T) {
	setResilience(t, map[string]string{
		operation_setting.OptionRetryBackoffBaseMs: "100",
		operation_setting.OptionRetryBackoffMaxMs:  "150",
	})
	waits := recordBackoff(t, true)
	upstreams := []*slaUpstream{
		newSLAUpstream(t, slaAnswerError(http.StatusInternalServerError, upstream5xxBody)),
		newSLAUpstream(t, slaAnswerError(http.StatusInternalServerError, upstream5xxBody)),
		newSLAUpstream(t, slaAnswerOK),
	}
	f := setupSLAFixture(t, upstreams[0].server.URL, upstreams[1].server.URL, upstreams[2].server.URL)

	response := f.send(t, slaChatBody)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Len(t, *waits, 2, "one wait before each retry, none before the first attempt")
	assert.GreaterOrEqual(t, (*waits)[0], 50*time.Millisecond)
	assert.LessOrEqual(t, (*waits)[0], 100*time.Millisecond)
	assert.GreaterOrEqual(t, (*waits)[1], 75*time.Millisecond, "200 ms doubled, capped at 150")
	assert.LessOrEqual(t, (*waits)[1], 150*time.Millisecond)
}

func TestACallerWhoLeavesDuringTheBackoffGetsNoFurtherAttempt(t *testing.T) {
	setResilience(t, map[string]string{operation_setting.OptionRetryBackoffBaseMs: "100"})
	waits := recordBackoff(t, false)
	first := newSLAUpstream(t, slaAnswerError(http.StatusInternalServerError, upstream5xxBody))
	second := newSLAUpstream(t, slaAnswerOK)
	f := setupSLAFixture(t, first.server.URL, second.server.URL)

	f.send(t, slaChatBody)
	assert.Len(t, *waits, 1)
	assert.Zero(t, second.calls)
	final := finalRows(f.rows(t))
	require.Len(t, final, 1, "the request still has exactly one final row")
	assert.Equal(t, common.SLAUpstreamClientGone, final[0].SLA["upstream_kind"], "the final step sent nothing: the caller had left")
	assert.Nil(t, final[0].SLA["upstream_status"])
	assert.EqualValues(t, http.StatusInternalServerError, final[0].SLA["last_upstream_status"], "what the supplier answered the attempt before stays")
	assert.Equal(t, common.SLAUpstreamHTTPError, final[0].SLA["last_upstream_kind"])
}

func TestAStatusListOfOnly5xxSendsACallers4xxStraightBack(t *testing.T) {
	setResilience(t, nil)
	setRetryStatusCodes(t, "500-599")
	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound, http.StatusTooManyRequests} {
		first := newSLAUpstream(t, slaAnswerError(status, `{"error":{"message":"no","type":"invalid_request_error"}}`))
		second := newSLAUpstream(t, slaAnswerOK)
		f := setupSLAFixture(t, first.server.URL, second.server.URL)

		response := f.send(t, slaChatBody)
		assert.Equal(t, status, response.Code)
		assert.Equal(t, 1, first.calls)
		assert.Zero(t, second.calls, "status %d is not retried", status)
	}

	first := newSLAUpstream(t, slaAnswerError(http.StatusBadGateway, upstream5xxBody))
	second := newSLAUpstream(t, slaAnswerOK)
	f := setupSLAFixture(t, first.server.URL, second.server.URL)
	assert.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
	assert.Equal(t, 1, second.calls, "a 502 still is")
}

func TestAGatewayTimeoutIsRetriedOnAnotherChannelOnlyWhenConfigured(t *testing.T) {
	setResilience(t, map[string]string{operation_setting.OptionRetryGatewayTimeoutOnOtherChannel: "true"})
	setRetryStatusCodes(t, "500-599")

	t.Run("another channel can serve", func(t *testing.T) {
		first := newSLAUpstream(t, slaAnswerError(http.StatusGatewayTimeout, upstream5xxBody))
		second := newSLAUpstream(t, slaAnswerOK)
		f := setupSLAFixture(t, first.server.URL, second.server.URL)

		response := f.send(t, slaChatBody)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		assert.Equal(t, 1, first.calls)
		assert.Equal(t, 1, second.calls)
	})

	t.Run("every other channel has also timed out", func(t *testing.T) {
		first := newSLAUpstream(t, slaAnswerError(http.StatusGatewayTimeout, upstream5xxBody))
		second := newSLAUpstream(t, slaAnswerError(524, upstream5xxBody))
		f := setupSLAFixture(t, first.server.URL, second.server.URL)

		response := f.send(t, slaChatBody)
		assert.Equal(t, 524, response.Code, "the caller gets the last timeout")
		assert.Equal(t, 1, first.calls, "the request is never sent back to a channel that may still be working on it")
		assert.Equal(t, 1, second.calls)
		assert.Len(t, finalRows(f.rows(t)), 1)
	})

	t.Run("a later channel fails another way and nothing unused is left", func(t *testing.T) {
		first := newSLAUpstream(t, slaAnswerError(http.StatusGatewayTimeout, upstream5xxBody))
		second := newSLAUpstream(t, slaAnswerError(http.StatusBadGateway, upstream5xxBody))
		f := setupSLAFixture(t, first.server.URL, second.server.URL)

		response := f.send(t, slaChatBody)
		assert.Equal(t, http.StatusBadGateway, response.Code, "the latest upstream answer, not a no-channel error of ours")
		assert.Equal(t, 1, first.calls)
		assert.Equal(t, 1, second.calls, "after a timeout no channel is tried twice")
		assert.Len(t, finalRows(f.rows(t)), 1)
	})

	t.Run("the only channel", func(t *testing.T) {
		only := newSLAUpstream(t, slaAnswerError(http.StatusGatewayTimeout, upstream5xxBody))
		f := setupSLAFixture(t, only.server.URL)

		response := f.send(t, slaChatBody)
		assert.Equal(t, http.StatusGatewayTimeout, response.Code)
		assert.Equal(t, 1, only.calls)
		final := finalRows(f.rows(t))
		require.Len(t, final, 1)
		assert.EqualValues(t, http.StatusGatewayTimeout, final[0].SLA["status"])
	})
}

func TestAGroupRetryPolicyAppliesToItsGroupAndLeavesTheOthersAlone(t *testing.T) {
	answer500 := slaAnswerError(http.StatusInternalServerError, upstream5xxBody)

	setResilience(t, map[string]string{operation_setting.OptionGroupRetryPolicy: `{"default":{"retry_times":0}}`})
	first, second := newSLAUpstream(t, answer500), newSLAUpstream(t, slaAnswerOK)
	f := setupSLAFixture(t, first.server.URL, second.server.URL)
	assert.Equal(t, http.StatusInternalServerError, f.send(t, slaChatBody).Code)
	assert.Zero(t, second.calls, "the fixture's user is in group default, which may not retry")
	final := finalRows(f.rows(t))
	require.Len(t, final, 1)
	assert.EqualValues(t, 1, final[0].SLA["attempts"])

	setResilience(t, map[string]string{operation_setting.OptionGroupRetryPolicy: `{"Kingdee":{"retry_times":0}}`})
	first, second = newSLAUpstream(t, answer500), newSLAUpstream(t, slaAnswerOK)
	f = setupSLAFixture(t, first.server.URL, second.server.URL)
	assert.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code, "another group's entry changes nothing here")
	assert.Equal(t, 1, second.calls)
}

func TestMaskingReplacesASuppliersCredentialErrorOnlyAfterEveryChannelFailed(t *testing.T) {
	setResilience(t, map[string]string{operation_setting.OptionMaskUpstreamCredentialErrors: "true"})
	supplier401 := slaAnswerError(http.StatusUnauthorized, `{"error":{"message":"Incorrect API key provided: sk-supplier","type":"authentication_error"}}`)
	supplier429 := slaAnswerError(http.StatusTooManyRequests, `{"error":{"message":"You exceeded your current quota","type":"insufficient_quota"}}`)

	t.Run("every channel fails on our credentials", func(t *testing.T) {
		first, second := newSLAUpstream(t, supplier401), newSLAUpstream(t, supplier429)
		f := setupSLAFixture(t, first.server.URL, second.server.URL)

		response := f.send(t, slaChatBody)
		assert.Equal(t, http.StatusServiceUnavailable, response.Code)
		assert.Contains(t, response.Body.String(), `"code":"upstream_unavailable"`)
		assert.Contains(t, response.Body.String(), "temporarily unavailable")
		assert.NotContains(t, response.Body.String(), "quota")
		assert.NotContains(t, response.Body.String(), "API key")
		assert.Equal(t, 1, first.calls)
		assert.Equal(t, 2, second.calls, "the 401 and the 429 each moved on to the next attempt first")

		final := finalRows(f.rows(t))
		require.Len(t, final, 1)
		assert.EqualValues(t, http.StatusServiceUnavailable, final[0].SLA["status"], "what the client was sent")
		assert.EqualValues(t, http.StatusTooManyRequests, final[0].SLA["upstream_status"], "what the supplier said stays on the row")
		assert.EqualValues(t, http.StatusTooManyRequests, final[0].Other["status_code"])
	})

	t.Run("the request left the loop by the gateway-timeout fallback", func(t *testing.T) {
		setResilience(t, map[string]string{
			operation_setting.OptionMaskUpstreamCredentialErrors:      "true",
			operation_setting.OptionRetryGatewayTimeoutOnOtherChannel: "true",
		})
		setRetryStatusCodes(t, "401-407,409-499,500-599")
		first := newSLAUpstream(t, slaAnswerError(http.StatusGatewayTimeout, upstream5xxBody))
		second := newSLAUpstream(t, supplier429)
		f := setupSLAFixture(t, first.server.URL, second.server.URL)

		response := f.send(t, slaChatBody)
		assert.Equal(t, http.StatusServiceUnavailable, response.Code, response.Body.String())
		assert.Contains(t, response.Body.String(), `"code":"upstream_unavailable"`)
		assert.NotContains(t, response.Body.String(), "quota")
		assert.Equal(t, 1, second.calls)
		final := finalRows(f.rows(t))
		require.Len(t, final, 1)
		assert.EqualValues(t, http.StatusServiceUnavailable, final[0].SLA["status"])
		assert.EqualValues(t, http.StatusTooManyRequests, final[0].SLA["upstream_status"])
	})

	t.Run("a supplier's 403 is a refusal of the caller's input and passes through", func(t *testing.T) {
		flagged := slaAnswerError(http.StatusForbidden, `{"error":{"message":"Your input was flagged by moderation","type":"moderation"}}`)
		first, second := newSLAUpstream(t, flagged), newSLAUpstream(t, flagged)
		f := setupSLAFixture(t, first.server.URL, second.server.URL)

		response := f.send(t, slaChatBody)
		assert.Equal(t, http.StatusForbidden, response.Code)
		assert.Contains(t, response.Body.String(), "flagged by moderation")
		final := finalRows(f.rows(t))
		require.Len(t, final, 1)
		assert.EqualValues(t, http.StatusForbidden, final[0].SLA["status"])
	})

	t.Run("a later channel serves", func(t *testing.T) {
		first, second := newSLAUpstream(t, supplier401), newSLAUpstream(t, slaAnswerOK)
		f := setupSLAFixture(t, first.server.URL, second.server.URL)
		assert.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
	})

	t.Run("an ordinary upstream failure is not rewritten", func(t *testing.T) {
		only := newSLAUpstream(t, slaAnswerError(http.StatusBadGateway, upstream5xxBody))
		f := setupSLAFixture(t, only.server.URL)
		response := f.send(t, slaChatBody)
		assert.Equal(t, http.StatusBadGateway, response.Code)
		assert.NotContains(t, response.Body.String(), "upstream_unavailable")
	})

	t.Run("nor the caller's own bad request", func(t *testing.T) {
		only := newSLAUpstream(t, slaAnswerError(http.StatusBadRequest, `{"error":{"message":"max_tokens too large","type":"invalid_request_error"}}`))
		f := setupSLAFixture(t, only.server.URL)
		response := f.send(t, slaChatBody)
		assert.Equal(t, http.StatusBadRequest, response.Code)
		assert.Contains(t, response.Body.String(), "max_tokens too large")
	})

	t.Run("with the option off the supplier's status goes through", func(t *testing.T) {
		setResilience(t, nil)
		first, second := newSLAUpstream(t, supplier401), newSLAUpstream(t, supplier429)
		f := setupSLAFixture(t, first.server.URL, second.server.URL)
		response := f.send(t, slaChatBody)
		assert.Equal(t, http.StatusTooManyRequests, response.Code)
		final := finalRows(f.rows(t))
		require.Len(t, final, 1)
		assert.EqualValues(t, http.StatusTooManyRequests, final[0].SLA["status"])
	})
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// useBreaker turns the breaker on for a fixture: the breaker lives in the
// channel cache's selection, so the cache is switched on and loaded.
func useBreaker(t *testing.T, options map[string]string) *fakeClock {
	t.Helper()
	merged := map[string]string{
		operation_setting.OptionChannelBreakerEnabled:             "true",
		operation_setting.OptionChannelBreakerConsecutiveFailures: "2",
		operation_setting.OptionChannelBreakerCooldownSeconds:     "30",
	}
	for key, value := range options {
		merged[key] = value
	}
	setResilience(t, merged)
	clock := &fakeClock{now: time.Unix(1_800_000_000, 0)}
	model.ResetChannelBreakers()
	restoreClock := model.SetChannelBreakerClockForTest(clock.Now)
	common.MemoryCacheEnabled = true
	model.InitChannelCache()
	t.Cleanup(func() {
		// Before the fixture's own cleanup takes the log database away.
		model.WaitForChannelBreakerLogWrites()
		restoreClock()
		model.ResetChannelBreakers()
	})
	return clock
}

func lastRow(t *testing.T, f *slaFixture) slaRow {
	t.Helper()
	// The newest row of a request: a breaker transition's system row is
	// written off the request's goroutine and can land after it.
	rows := f.rows(t)
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].SLA != nil {
			return rows[i]
		}
	}
	require.FailNow(t, "no request row")
	return slaRow{}
}

func TestAChannelThatKeepsFailingIsSkippedUntilAProbeSucceeds(t *testing.T) {
	primaryAnswer := slaAnswerError(http.StatusInternalServerError, upstream5xxBody)
	primary := newSLAUpstream(t, func(w http.ResponseWriter, r *http.Request) { primaryAnswer(w, r) })
	backup := newSLAUpstream(t, slaAnswerOK)
	f := setupSLAFixture(t, primary.server.URL, backup.server.URL)
	clock := useBreaker(t, nil)

	for i := 0; i < 2; i++ {
		require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
	}
	require.Equal(t, 2, primary.calls, "each request paid a failed attempt on the primary first")
	require.Equal(t, 2, backup.calls)

	response := f.send(t, slaChatBody)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, 2, primary.calls, "the open channel is not tried")
	assert.Equal(t, 3, backup.calls)
	row := lastRow(t, f)
	assert.Equal(t, model.LogTypeConsume, row.Type)
	assert.EqualValues(t, 1, row.SLA["attempts"])
	assert.Equal(t, []any{float64(9402)}, row.SLA["channels"])
	assert.Equal(t, []any{float64(9401)}, row.SLA["breaker_skipped"])

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	GetChannelBreakerStates(ctx)
	var listed struct {
		Data struct {
			Enabled bool                        `json:"enabled"`
			States  []model.ChannelBreakerState `json:"states"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &listed))
	assert.True(t, listed.Data.Enabled)
	require.Len(t, listed.Data.States, 2)
	assert.Equal(t, 9401, listed.Data.States[0].ChannelId)
	assert.Equal(t, model.ChannelBreakerOpen, listed.Data.States[0].State)
	assert.Equal(t, 2, listed.Data.States[0].ConsecutiveFailures)
	assert.Equal(t, model.ChannelBreakerClosed, listed.Data.States[1].State)

	require.Eventually(t, func() bool {
		var count int64
		f.db.Model(&model.Log{}).Where("type = ? AND channel_id = ?", model.LogTypeSystem, 9401).Count(&count)
		return count == 1
	}, 2*time.Second, 10*time.Millisecond, "the transition leaves one system row naming the channel")

	// The primary recovers, but nothing tries it until the cool-down is over.
	primaryAnswer = slaAnswerOK
	require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
	assert.Equal(t, 2, primary.calls)

	clock.Advance(30 * time.Second)
	require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
	assert.Equal(t, 3, primary.calls, "one real request probes it")
	assert.Equal(t, []any{float64(9401)}, lastRow(t, f).SLA["channels"])
	for _, state := range model.ChannelBreakerStates() {
		assert.Equal(t, model.ChannelBreakerClosed, state.State, "channel %d", state.ChannelId)
	}
}

func TestAProbeThatFailsReopensAndTheRequestStillSucceedsOnTheBackup(t *testing.T) {
	primary := newSLAUpstream(t, slaAnswerError(http.StatusBadGateway, upstream5xxBody))
	backup := newSLAUpstream(t, slaAnswerOK)
	f := setupSLAFixture(t, primary.server.URL, backup.server.URL)
	clock := useBreaker(t, nil)
	for i := 0; i < 2; i++ {
		require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
	}

	clock.Advance(30 * time.Second)
	require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code, "the probe failed and the retry reached the backup")
	assert.Equal(t, 3, primary.calls)
	states := model.ChannelBreakerStates()
	require.Equal(t, 9401, states[0].ChannelId)
	assert.Equal(t, model.ChannelBreakerOpen, states[0].State)
	assert.Equal(t, 60, states[0].CooldownSeconds)
}

func TestAnOpenBreakerOnTheOnlyChannelStillSendsItTheRequests(t *testing.T) {
	only := newSLAUpstream(t, slaAnswerError(http.StatusServiceUnavailable, upstream5xxBody))
	f := setupSLAFixture(t, only.server.URL)
	useBreaker(t, map[string]string{operation_setting.OptionGroupRetryPolicy: `{"default":{"retry_times":0}}`})

	for i := 0; i < 4; i++ {
		response := f.send(t, slaChatBody)
		assert.Equal(t, http.StatusServiceUnavailable, response.Code, "the upstream's answer, not a refusal of ours")
	}
	assert.Equal(t, 4, only.calls)
	assert.Equal(t, model.ChannelBreakerOpen, model.ChannelBreakerStates()[0].State)
	assert.NotContains(t, lastRow(t, f).SLA, "breaker_skipped")
}

func TestACallersOwn4xxDoesNotOpenTheBreaker(t *testing.T) {
	only := newSLAUpstream(t, slaAnswerError(http.StatusBadRequest, `{"error":{"message":"bad input","type":"invalid_request_error"}}`))
	backup := newSLAUpstream(t, slaAnswerOK)
	f := setupSLAFixture(t, only.server.URL, backup.server.URL)
	useBreaker(t, nil)

	for i := 0; i < 5; i++ {
		assert.Equal(t, http.StatusBadRequest, f.send(t, slaChatBody).Code)
	}
	assert.Equal(t, 5, only.calls)
	assert.Empty(t, model.ChannelBreakerStates())
}

func TestASuppliersModerationRefusalAs403DoesNotOpenTheBreakerForEveryone(t *testing.T) {
	flagged := newSLAUpstream(t, slaAnswerError(http.StatusForbidden, `{"error":{"message":"Your input was flagged by moderation","type":"moderation"}}`))
	backup := newSLAUpstream(t, slaAnswerOK)
	f := setupSLAFixture(t, flagged.server.URL, backup.server.URL)
	useBreaker(t, map[string]string{operation_setting.OptionGroupRetryPolicy: `{"default":{"retry_times":0}}`})

	for i := 0; i < 5; i++ {
		assert.Equal(t, http.StatusForbidden, f.send(t, slaChatBody).Code)
	}
	assert.Equal(t, 5, flagged.calls, "one caller's flagged prompts never took the channel away from the others")
	assert.Empty(t, model.ChannelBreakerStates())
}

func TestTheStatusesThatAreAboutOurAccountAtTheSupplier(t *testing.T) {
	for status, ours := range map[int]bool{401: true, 402: true, 429: true, 403: false, 400: false, 404: false, 500: false} {
		assert.Equal(t, ours, isSupplierAccountStatus(status), "status %d", status)
	}
}

func TestARequestRefusedBeforeItsAttemptGivesTheProbeSlotBack(t *testing.T) {
	primaryAnswer := slaAnswerError(http.StatusInternalServerError, upstream5xxBody)
	primary := newSLAUpstream(t, func(w http.ResponseWriter, r *http.Request) { primaryAnswer(w, r) })
	backup := newSLAUpstream(t, slaAnswerOK)
	f := setupSLAFixture(t, primary.server.URL, backup.server.URL)
	clock := useBreaker(t, nil)
	for i := 0; i < 2; i++ {
		require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
	}
	require.Equal(t, model.ChannelBreakerOpen, model.ChannelBreakerStates()[0].State)
	primaryAnswer = slaAnswerOK
	clock.Advance(30 * time.Second)

	previousEnabled, previousPrompt, previousWords := setting.CheckSensitiveEnabled, setting.CheckSensitiveOnPromptEnabled, setting.SensitiveWords
	setting.CheckSensitiveEnabled, setting.CheckSensitiveOnPromptEnabled = true, true
	setting.SensitiveWords = []string{"forbiddenword"}
	t.Cleanup(func() {
		setting.CheckSensitiveEnabled, setting.CheckSensitiveOnPromptEnabled, setting.SensitiveWords = previousEnabled, previousPrompt, previousWords
	})
	// Selection hands this request the half-open primary, and the word
	// filter then refuses it before anything is sent.
	refused := f.send(t, `{"model":"gpt-4o","messages":[{"role":"user","content":"say forbiddenword"}]}`)
	require.Equal(t, http.StatusBadRequest, refused.Code)
	require.Equal(t, 2, primary.calls)
	states := model.ChannelBreakerStates()
	require.Equal(t, model.ChannelBreakerHalfOpen, states[0].State)
	assert.Zero(t, states[0].ProbesInFlight, "it never attempted the channel, so it holds no slot")

	require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
	assert.Equal(t, 3, primary.calls, "the next request probes at once instead of waiting out the slot's timeout")
	assert.Equal(t, model.ChannelBreakerClosed, model.ChannelBreakerStates()[0].State)
}

func TestAFailureOfAnAdaptorWithItsOwnClientReachesTheBreaker(t *testing.T) {
	setResilience(t, map[string]string{
		operation_setting.OptionChannelBreakerEnabled:             "true",
		operation_setting.OptionChannelBreakerConsecutiveFailures: "2",
	})
	model.ResetChannelBreakers()
	previousCache := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() {
		model.WaitForChannelBreakerLogWrites()
		common.MemoryCacheEnabled = previousCache
		model.ResetChannelBreakers()
	})

	// Bedrock's SDK is its own HTTP client: nothing passes UpstreamAnswered,
	// and the status is only known from the error the adaptor returns.
	for i := 0; i < 2; i++ {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		common.SLAOutcomeOf(ctx).BeginAttempt(7701)
		bedrockErr := types.NewErrorWithStatusCode(errors.New("ThrottlingException: too many requests"), types.ErrorCodeAwsInvokeError, http.StatusServiceUnavailable)
		recordAttemptFailure(ctx, nil, 7701, bedrockErr, true)
	}
	states := model.ChannelBreakerStates()
	require.Len(t, states, 1, "the failures were counted")
	assert.Equal(t, 7701, states[0].ChannelId)
	assert.Equal(t, model.ChannelBreakerOpen, states[0].State)
}

func TestDisablingAChannelClearsItsBreakerWhenTheCacheIsRebuilt(t *testing.T) {
	primary := newSLAUpstream(t, slaAnswerError(http.StatusInternalServerError, upstream5xxBody))
	backup := newSLAUpstream(t, slaAnswerOK)
	f := setupSLAFixture(t, primary.server.URL, backup.server.URL)
	useBreaker(t, nil)
	for i := 0; i < 2; i++ {
		require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
	}
	require.Equal(t, 9401, model.ChannelBreakerStates()[0].ChannelId)
	require.Equal(t, model.ChannelBreakerOpen, model.ChannelBreakerStates()[0].State)

	require.NoError(t, f.db.Model(&model.Channel{}).Where("id = ?", 9401).Update("status", common.ChannelStatusManuallyDisabled).Error)
	model.InitChannelCache()

	for _, state := range model.ChannelBreakerStates() {
		assert.NotEqual(t, 9401, state.ChannelId, "a disabled channel is no longer listed as open")
	}
}

// useSurge names the fixture's group in SurgeProtection with a floor of 2
// requests per 3 minutes, on a clock the test moves. The detector is told it
// has been watching for an hour, so prev is a measurement.
func useSurge(t *testing.T, group string, settings string) *fakeClock {
	t.Helper()
	setResilience(t, map[string]string{
		operation_setting.OptionSurgeProtection:  `{"enabled":true,"groups":{"` + group + `":` + settings + `}}`,
		operation_setting.OptionGroupRetryPolicy: `{"default":{"retry_times":0}}`,
	})
	clock := &fakeClock{now: time.Unix(1_800_000_000, 0)}
	restore := common.SetSurgeClockForTest(clock.Now)
	common.Surge.Reset(clock.Now().Add(-time.Hour))
	t.Cleanup(func() {
		restore()
		common.Surge.Reset(time.Now())
	})
	return clock
}

func TestMarkModeLeavesTrafficAloneAndStampsOnlyTheFailuresInsideTheSurge(t *testing.T) {
	answer := slaAnswerOK
	upstream := newSLAUpstream(t, func(w http.ResponseWriter, r *http.Request) { answer(w, r) })
	f := setupSLAFixture(t, upstream.server.URL)
	useSurge(t, "default", `{"mode":"mark","floor":2}`)

	for i := 0; i < 4; i++ {
		require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code, "marking never refuses")
	}
	rows := f.rows(t)
	require.Len(t, rows, 4)
	for i, row := range rows {
		assert.NotContains(t, row.SLA, "degraded", "a success is never degraded")
		if i < 2 {
			assert.NotContains(t, row.SLA, "surge", "requests 1 and 2 are within the floor")
			continue
		}
		surge, ok := row.SLA["surge"].(map[string]any)
		require.True(t, ok, "request %d arrived inside the surge", i+1)
		assert.Equal(t, "growth", surge["rule"])
		assert.EqualValues(t, 0, surge["prev"])
		assert.EqualValues(t, i+1, surge["cur"])
		assert.EqualValues(t, 1.2, surge["factor"])
		assert.EqualValues(t, 2, surge["floor"])
	}

	answer = slaAnswerError(http.StatusServiceUnavailable, upstream5xxBody)
	require.Equal(t, http.StatusServiceUnavailable, f.send(t, slaChatBody).Code)
	failed := lastRow(t, f)
	assert.Equal(t, true, failed.SLA["degraded"], "it failed upstream while its user and model were surging")
	assert.EqualValues(t, 5, failed.SLA["surge"].(map[string]any)["cur"])
	assert.Nil(t, failed.SLA["refused_by"])
}

func TestInsideASurgeACallerLeavingMidStreamIsNotDegradedButABrokenStreamIs(t *testing.T) {
	firstChunk := `data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"hel"}}]}` + "\n\n"
	streamBody := `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`

	t.Run("the caller hangs up after the first chunk", func(t *testing.T) {
		started, release := make(chan struct{}), make(chan struct{})
		calls := 0
		upstream := newSLAUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls <= 2 {
				slaAnswerOK(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(firstChunk))
			w.(http.Flusher).Flush()
			close(started)
			select {
			case <-r.Context().Done():
			case <-release:
			}
		})
		t.Cleanup(func() { close(release) })
		f := setupSLAFixture(t, upstream.server.URL)
		useSurge(t, "default", `{"mode":"mark","floor":2}`)
		for i := 0; i < 2; i++ {
			require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
		}

		request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(streamBody))
		ctx, cancel := context.WithCancel(request.Context())
		defer cancel()
		request = request.WithContext(ctx)
		request.RemoteAddr = "10.0.0.1:40000"
		request.Header.Set("Authorization", "Bearer sk-"+slaTestKey)
		request.Header.Set("Content-Type", "application/json")
		go func() {
			<-started
			time.Sleep(50 * time.Millisecond)
			cancel()
		}()
		f.engine.ServeHTTP(httptest.NewRecorder(), request)

		row := lastRow(t, f)
		streamStatus, _ := row.Other["stream_status"].(map[string]any)
		require.NotNil(t, streamStatus, "the request got as far as streaming: %v", row.Other)
		require.Equal(t, "client_gone", streamStatus["end_reason"])
		require.Contains(t, row.SLA, "surge", "it arrived inside the surge")
		assert.NotContains(t, row.SLA, "degraded", "a caller leaving is never degradation")
	})

	t.Run("the upstream breaks the stream", func(t *testing.T) {
		calls := 0
		upstream := newSLAUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls <= 2 {
				slaAnswerOK(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(firstChunk))
			w.(http.Flusher).Flush()
			_, _ = w.Write([]byte(`data: {"error":{"message":"The server had an error","type":"server_error","code":"server_error"}}` + "\n\n"))
			w.(http.Flusher).Flush()
		})
		f := setupSLAFixture(t, upstream.server.URL)
		useSurge(t, "default", `{"mode":"mark","floor":2}`)
		for i := 0; i < 2; i++ {
			require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
		}

		require.Equal(t, http.StatusOK, f.send(t, streamBody).Code)
		row := lastRow(t, f)
		require.Equal(t, true, row.SLA["stream_error"])
		assert.Equal(t, true, row.SLA["degraded"])
	})
}

func TestInsideASurgeACredentialErrorOrAContentRefusalIsNotDegraded(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		sent   int
	}{
		{"our key refused by the supplier, masked to 503", http.StatusUnauthorized, `{"error":{"message":"bad key","type":"authentication_error"}}`, http.StatusServiceUnavailable},
		{"a moderation refusal", http.StatusForbidden, `{"error":{"message":"Your input was flagged","type":"moderation"}}`, http.StatusForbidden},
		{"the caller's bad request", http.StatusBadRequest, `{"error":{"message":"bad input","type":"invalid_request_error"}}`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer := slaAnswerOK
			upstream := newSLAUpstream(t, func(w http.ResponseWriter, r *http.Request) { answer(w, r) })
			f := setupSLAFixture(t, upstream.server.URL)
			useSurge(t, "default", `{"mode":"mark","floor":2}`)
			handled, err := operation_setting.UpdateResilienceOption(operation_setting.OptionMaskUpstreamCredentialErrors, "true")
			require.True(t, handled)
			require.NoError(t, err)
			for i := 0; i < 2; i++ {
				require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
			}

			answer = slaAnswerError(tc.status, tc.body)
			require.Equal(t, tc.sent, f.send(t, slaChatBody).Code)
			row := lastRow(t, f)
			require.Contains(t, row.SLA, "surge")
			assert.NotContains(t, row.SLA, "degraded")
		})
	}
}

func TestAFailureOutsideASurgeOrInAnotherGroupIsNeverMarkedDegraded(t *testing.T) {
	failing := slaAnswerError(http.StatusServiceUnavailable, upstream5xxBody)

	t.Run("the group is watched but is within the floor", func(t *testing.T) {
		upstream := newSLAUpstream(t, failing)
		f := setupSLAFixture(t, upstream.server.URL)
		useSurge(t, "default", `{"mode":"mark","floor":100}`)
		for i := 0; i < 5; i++ {
			require.Equal(t, http.StatusServiceUnavailable, f.send(t, slaChatBody).Code)
		}
		for _, row := range f.rows(t) {
			assert.NotContains(t, row.SLA, "degraded")
			assert.NotContains(t, row.SLA, "surge")
		}
	})

	t.Run("another group is watched", func(t *testing.T) {
		upstream := newSLAUpstream(t, failing)
		f := setupSLAFixture(t, upstream.server.URL)
		useSurge(t, "Kingdee", `{"mode":"limit","floor":1}`)
		for i := 0; i < 5; i++ {
			require.Equal(t, http.StatusServiceUnavailable, f.send(t, slaChatBody).Code, "limit on Kingdee refuses nobody in default")
		}
		for _, row := range f.rows(t) {
			assert.NotContains(t, row.SLA, "degraded")
		}
	})
}

func TestLimitModeRefusesTheExcessWith429AndSaysDegraded(t *testing.T) {
	upstream := newSLAUpstream(t, slaAnswerOK)
	f := setupSLAFixture(t, upstream.server.URL)
	clock := useSurge(t, "default", `{"mode":"limit","floor":2,"retry_after_seconds":7}`)

	for i := 0; i < 2; i++ {
		require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
	}
	response := f.send(t, slaChatBody)
	require.Equal(t, http.StatusTooManyRequests, response.Code, response.Body.String())
	assert.Equal(t, "7", response.Header().Get("Retry-After"))
	assert.Contains(t, response.Body.String(), `"code":"surge_protection"`)
	assert.Equal(t, 2, upstream.calls, "the refused request was not sent upstream")

	row := lastRow(t, f)
	assert.Equal(t, model.LogTypeError, row.Type)
	assert.Equal(t, true, row.SLA["final"])
	assert.Equal(t, common.SLARefusedDegraded, row.SLA["refused_by"])
	assert.Equal(t, true, row.SLA["degraded"])
	surge := row.SLA["surge"].(map[string]any)
	assert.EqualValues(t, 0, surge["prev"])
	assert.EqualValues(t, 3, surge["cur"])
	assert.Equal(t, "limit", surge["mode"])

	// Three minutes on, the 2 admitted are the window before: 1.2 x 2 is
	// 2.4, so 2 pass (the floor) and the third is over both.
	clock.Advance(180 * time.Second)
	for i := 0; i < 2; i++ {
		require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
	}
	assert.Equal(t, http.StatusTooManyRequests, f.send(t, slaChatBody).Code)
}

func TestQueueModeHoldsARequestThenAdmitsOrRefusesIt(t *testing.T) {
	t.Run("the surge passes while it waits", func(t *testing.T) {
		upstream := newSLAUpstream(t, slaAnswerOK)
		f := setupSLAFixture(t, upstream.server.URL)
		clock := useSurge(t, "default", `{"mode":"queue","floor":2,"queue_max_wait_ms":500}`)
		restore := service.SetSurgeQueueSleeperForTest(func(_ *gin.Context, _ time.Duration) bool {
			clock.Advance(181 * time.Second)
			return true
		})
		t.Cleanup(restore)
		for i := 0; i < 2; i++ {
			require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
		}

		require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code, "held, then sent")
		assert.Equal(t, 3, upstream.calls)
		row := lastRow(t, f)
		assert.NotContains(t, row.SLA, "degraded", "it was delayed, not failed")
		surge := row.SLA["surge"].(map[string]any)
		assert.Equal(t, "queue", surge["mode"])
		assert.EqualValues(t, 181000, surge["queued_ms"])
	})

	t.Run("the wait runs out", func(t *testing.T) {
		upstream := newSLAUpstream(t, slaAnswerOK)
		f := setupSLAFixture(t, upstream.server.URL)
		clock := useSurge(t, "default", `{"mode":"queue","floor":2,"queue_max_wait_ms":250}`)
		var waited []time.Duration
		restore := service.SetSurgeQueueSleeperForTest(func(_ *gin.Context, wait time.Duration) bool {
			waited = append(waited, wait)
			clock.Advance(wait)
			return true
		})
		t.Cleanup(restore)
		for i := 0; i < 2; i++ {
			require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
		}

		response := f.send(t, slaChatBody)
		require.Equal(t, http.StatusTooManyRequests, response.Code)
		assert.Equal(t, []time.Duration{100 * time.Millisecond, 100 * time.Millisecond, 50 * time.Millisecond}, waited,
			"re-checked every 100 ms and never held past queue_max_wait_ms")
		assert.Equal(t, 2, upstream.calls)
		row := lastRow(t, f)
		assert.Equal(t, common.SLARefusedDegraded, row.SLA["refused_by"])
		assert.Equal(t, true, row.SLA["degraded"])
		assert.EqualValues(t, 250, row.SLA["surge"].(map[string]any)["queued_ms"])
	})

	t.Run("the queue is full", func(t *testing.T) {
		upstream := newSLAUpstream(t, slaAnswerOK)
		f := setupSLAFixture(t, upstream.server.URL)
		clock := useSurge(t, "default", `{"mode":"queue","floor":2,"queue_max_length":1}`)
		slept := false
		restore := service.SetSurgeQueueSleeperForTest(func(_ *gin.Context, wait time.Duration) bool {
			slept = true
			clock.Advance(wait)
			return true
		})
		t.Cleanup(restore)
		for i := 0; i < 2; i++ {
			require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code)
		}
		require.True(t, common.Surge.EnterQueue("u:"+itoa(f.userId)+"|gpt-4o", 180, 1, clock.Now()), "someone is already waiting")

		assert.Equal(t, http.StatusTooManyRequests, f.send(t, slaChatBody).Code)
		assert.False(t, slept, "refused at once rather than queued behind a full queue")
	})
}

func TestWithTokensAsTheMetricCompletedUsageFeedsTheWindow(t *testing.T) {
	upstream := newSLAUpstream(t, slaAnswerOK)
	f := setupSLAFixture(t, upstream.server.URL)
	clock := useSurge(t, "default", `{"mode":"limit","metric":"tokens","floor":4}`)

	require.Equal(t, http.StatusOK, f.send(t, slaChatBody).Code, "nothing has completed yet, so there is no usage to judge")
	// The upstream's answer reports 5 tokens; they are counted when the
	// consume row is written.
	key := "u:" + itoa(f.userId) + "|gpt-4o"
	require.Eventually(t, func() bool {
		evidence, _ := common.Surge.Admit(key, common.SurgeRule{Factor: 1.2, WindowSeconds: 180, Floor: 4, CountTokens: true}, true, clock.Now())
		return evidence != nil && evidence.Cur == 5
	}, 2*time.Second, 10*time.Millisecond)

	response := f.send(t, slaChatBody)
	require.Equal(t, http.StatusTooManyRequests, response.Code, response.Body.String())
	surge := lastRow(t, f).SLA["surge"].(map[string]any)
	assert.Equal(t, "tokens", surge["metric"])
	assert.EqualValues(t, 5, surge["cur"])
	assert.Equal(t, 1, upstream.calls)
}

func itoa(n int) string {
	return common.Interface2String(n)
}
