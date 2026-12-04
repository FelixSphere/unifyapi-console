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
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The errors here are the ones net/http really returns, taken from real
// requests, because the classification has to hold for those and not for
// errors a test invented.
func TestHowAFailedUpstreamRequestIsClassified(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	t.Cleanup(slow.Close)
	_, timeoutErr := (&http.Client{Timeout: 30 * time.Millisecond}).Get(slow.URL)
	require.Error(t, timeoutErr)

	deadline, cancelDeadline := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancelDeadline()
	deadlineRequest, err := http.NewRequestWithContext(deadline, http.MethodGet, slow.URL, nil)
	require.NoError(t, err)
	_, deadlineErr := http.DefaultClient.Do(deadlineRequest)
	require.Error(t, deadlineErr)

	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()
	_, refusedErr := http.Get(closedURL)
	require.Error(t, refusedErr)

	selfSigned := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(selfSigned.Close)
	_, untrustedErr := (&http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{}}}).Get(selfSigned.URL)
	require.Error(t, untrustedErr)

	plain := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(plain.Close)
	_, notTLSErr := (&http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{}}}).Get("https" + plain.URL[len("http"):])
	require.Error(t, notTLSErr)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	cancelledRequest, err := http.NewRequestWithContext(cancelled, http.MethodGet, slow.URL, nil)
	require.NoError(t, err)
	_, cancelledErr := http.DefaultClient.Do(cancelledRequest)
	require.Error(t, cancelledErr)

	assert.Equal(t, SLAUpstreamTimeout, ClassifyUpstreamTransportError(timeoutErr, false), "client timeout")
	assert.Equal(t, SLAUpstreamTimeout, ClassifyUpstreamTransportError(deadlineErr, false), "context deadline")
	assert.Equal(t, SLAUpstreamConnectError, ClassifyUpstreamTransportError(refusedErr, false), "connection refused")
	assert.Equal(t, SLAUpstreamTLSError, ClassifyUpstreamTransportError(untrustedErr, false), "certificate not trusted")
	assert.Equal(t, SLAUpstreamTLSError, ClassifyUpstreamTransportError(notTLSErr, false), "the other end does not speak TLS")
	assert.Equal(t, SLAUpstreamClientGone, ClassifyUpstreamTransportError(cancelledErr, true), "cancelled because the caller left")
	assert.Equal(t, SLAUpstreamConnectError, ClassifyUpstreamTransportError(cancelledErr, false),
		"a cancellation that is not the caller's is not blamed on the caller")
	assert.Equal(t, SLAUpstreamConnectError, ClassifyUpstreamTransportError(errors.New("unexpected EOF"), false))
}

func TestOnlyOneRowOfARequestCanBeFinal(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	outcome := SLAOutcomeOf(c)
	require.Same(t, outcome, SLAOutcomeOf(c), "one outcome per request")

	assert.True(t, outcome.ClaimFinal())
	assert.False(t, outcome.ClaimFinal())
	assert.False(t, (*SLAOutcome)(nil).ClaimFinal(), "no outcome, no final row")
	assert.Nil(t, ExistingSLAOutcome(nil))
}

func TestAnAnswerWeCouldNotUseIsNotCountedAsAnUpstreamSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	outcome := SLAOutcomeOf(c)
	outcome.BeginAttempt(7)
	outcome.UpstreamSent("vendor/model-a")
	outcome.UpstreamAnswered(http.StatusOK, nil, false, 40*time.Millisecond)
	outcome.AttemptFailed("vendor/model-a")

	record := outcome.Record(true, http.StatusInternalServerError, false, "")
	assert.Equal(t, SLAUpstreamBadResponse, record.UpstreamKind)
	require.NotNil(t, record.UpstreamStatus)
	assert.Equal(t, http.StatusOK, *record.UpstreamStatus)
	require.NotNil(t, record.UpstreamMs)
	assert.EqualValues(t, 40, *record.UpstreamMs)
}

func TestAFinalRecordAlwaysCarriesEveryKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	encoded, err := Marshal(SLAOutcomeOf(c).Record(true, http.StatusForbidden, false, SLARefusedAuth))
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, Unmarshal(encoded, &decoded))
	for _, key := range []string{"final", "status", "stream_error", "attempts", "channels", "switched", "upstream_status",
		"upstream_kind", "upstream_model", "total_ms", "upstream_ms", "gateway_ms", "refused_by",
		"last_upstream_status", "last_upstream_kind"} {
		assert.Contains(t, decoded, key)
	}
	assert.Len(t, decoded, 15, "panic appears only on the row of a request that panicked")
	assert.Nil(t, decoded["last_upstream_status"])
	assert.Nil(t, decoded["last_upstream_kind"])
	assert.Equal(t, []any{}, decoded["channels"], "an empty list, not null")
	assert.Nil(t, decoded["upstream_status"])
	assert.Nil(t, decoded["gateway_ms"])
	assert.Equal(t, SLARefusedAuth, decoded["refused_by"])
}

func TestARefusalAfterAnAttemptDescribesItsOwnStepAndKeepsTheAttempt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	outcome := SLAOutcomeOf(c)
	outcome.BeginAttempt(7)
	outcome.UpstreamSent("vendor/model-a")
	outcome.UpstreamAnswered(http.StatusInternalServerError, nil, false, 20*time.Millisecond)
	outcome.AttemptFailed("vendor/model-a")
	outcome.EndedOnOwnStep()

	record := outcome.Record(true, http.StatusTooManyRequests, false, SLARefusedRateLimitChannel)
	assert.Equal(t, SLAUpstreamNotSent, record.UpstreamKind)
	assert.Nil(t, record.UpstreamStatus)
	require.NotNil(t, record.LastUpstreamStatus)
	assert.Equal(t, http.StatusInternalServerError, *record.LastUpstreamStatus)
	require.NotNil(t, record.LastUpstreamKind)
	assert.Equal(t, SLAUpstreamHTTPError, *record.LastUpstreamKind)
	assert.Equal(t, 1, record.Attempts)

	// A transport failure has a kind and no status.
	c, _ = gin.CreateTestContext(httptest.NewRecorder())
	outcome = SLAOutcomeOf(c)
	outcome.BeginAttempt(7)
	outcome.UpstreamSent("vendor/model-a")
	outcome.UpstreamAnswered(0, context.DeadlineExceeded, false, time.Second)
	outcome.BeginAttempt(8) // chosen, then stopped before sending
	record = outcome.Record(true, http.StatusBadRequest, false, SLARefusedBadRequest)
	assert.Equal(t, SLAUpstreamNotSent, record.UpstreamKind)
	assert.Nil(t, record.LastUpstreamStatus)
	require.NotNil(t, record.LastUpstreamKind)
	assert.Equal(t, SLAUpstreamTimeout, *record.LastUpstreamKind)
}
