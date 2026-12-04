/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package common

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var surgeRuleRequests = SurgeRule{Factor: 1.2, WindowSeconds: 180, Floor: 100}

func admitN(d *SurgeDetector, key string, rule SurgeRule, enforce bool, now time.Time, n int) (admitted int, last *SLASurge) {
	for i := 0; i < n; i++ {
		evidence, ok := d.Admit(key, rule, enforce, now)
		if ok {
			admitted++
		}
		if evidence != nil {
			last = evidence
		}
	}
	return admitted, last
}

func TestGrowthPastTheFactorIsASurgeOnlyAboveTheFloor(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	for _, tc := range []struct {
		name      string
		prev      int
		cur       int
		surgeFrom int // the request of the current window that is the first inside a surge; 0 for never
	}{
		{"2 becoming 5 is below the floor", 2, 5, 0},
		{"40 becoming 100 reaches the floor but not past it", 40, 100, 0},
		{"40 becoming 101 is past the floor and 2.5x", 40, 101, 101},
		{"500 becoming 600 is exactly 1.2x", 500, 600, 0},
		{"500 becoming 601 is over 1.2x", 500, 601, 601},
		{"1000 becoming 1100 is growth within the factor", 1000, 1100, 0},
		{"nothing before and 150 now", 0, 150, 101},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := NewSurgeDetector(start.Add(-time.Hour))
			admitN(d, "k", surgeRuleRequests, false, start, tc.prev)
			now := start.Add(180 * time.Second)
			first := 0
			for i := 1; i <= tc.cur; i++ {
				evidence, admitted := d.Admit("k", surgeRuleRequests, false, now)
				require.True(t, admitted, "marking never refuses")
				if evidence != nil && first == 0 {
					first = i
					assert.Equal(t, SLASurge{Rule: SurgeRuleGrowth, Metric: "requests", Prev: int64(tc.prev), Cur: int64(i), Factor: 1.2,
						Floor: 100, WindowSeconds: 180, RequestsLastMinute: int64(i)}, *evidence)
				}
			}
			assert.Equal(t, tc.surgeFrom, first)
		})
	}
}

func TestLimitingAdmitsUpToTheAllowedLevelAndCountsOnlyWhatItAdmits(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	d := NewSurgeDetector(start.Add(-time.Hour))
	// The window before is traffic that was only watched.
	admitN(d, "k", surgeRuleRequests, false, start, 500)

	second := start.Add(180 * time.Second)
	admitted, evidence := admitN(d, "k", surgeRuleRequests, true, second, 900)
	assert.Equal(t, 600, admitted, "1.2 x 500")
	require.NotNil(t, evidence)
	assert.EqualValues(t, 500, evidence.Prev)
	assert.EqualValues(t, 601, evidence.Cur)

	third := second.Add(180 * time.Second)
	admitted, _ = admitN(d, "k", surgeRuleRequests, true, third, 2000)
	assert.Equal(t, 720, admitted, "1.2 x the 600 that were let through, not x the 900 that arrived")

	admitted, _ = admitN(d, "other", surgeRuleRequests, true, third, 150)
	assert.Equal(t, 100, admitted, "another subject has its own windows; from nothing it gets the floor")
}

func TestGrowthIsNotJudgedUntilTwoWindowsHaveBeenWatched(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	d := NewSurgeDetector(start)

	admitted, evidence := admitN(d, "k", surgeRuleRequests, true, start.Add(10*time.Second), 5000)
	assert.Equal(t, 5000, admitted, "just after a restart nothing is known about the window before")
	assert.Nil(t, evidence)

	admitted, evidence = admitN(d, "k", surgeRuleRequests, true, start.Add(359*time.Second), 5000)
	assert.Equal(t, 5000, admitted)
	assert.Nil(t, evidence)

	admitted, evidence = admitN(d, "k", surgeRuleRequests, true, start.Add(360*time.Second), 7000)
	assert.Equal(t, 1000, admitted, "from then on prev is a measurement: 1.2 x 5000 allows 6000, and 5000 are already in this window")
	require.NotNil(t, evidence)
	assert.EqualValues(t, 5000, evidence.Prev)
	assert.EqualValues(t, 6001, evidence.Cur)
}

func TestTheWindowsSlideSoAnOldBurstStopsCounting(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	d := NewSurgeDetector(start.Add(-time.Hour))
	admitN(d, "k", surgeRuleRequests, false, start, 300)

	_, evidence := admitN(d, "k", surgeRuleRequests, false, start.Add(360*time.Second), 1)
	assert.Nil(t, evidence)
	evidence, _ = d.Admit("k", surgeRuleRequests, false, start.Add(360*time.Second))
	assert.Nil(t, evidence, "six minutes on, the burst is in neither window")
}

func TestTheCeilingRuleIsRequestsInTheLastMinute(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	rule := SurgeRule{Factor: 1.2, WindowSeconds: 180, Floor: 1000000, MaxRequestsPerMinute: 30}
	d := NewSurgeDetector(start.Add(-time.Hour))

	admitted, evidence := admitN(d, "k", rule, true, start, 40)
	assert.Equal(t, 30, admitted)
	require.NotNil(t, evidence)
	assert.Equal(t, SurgeRuleCeiling, evidence.Rule)
	assert.EqualValues(t, 31, evidence.RequestsLastMinute)
	assert.EqualValues(t, 30, evidence.Ceiling)

	admitted, _ = admitN(d, "k", rule, true, start.Add(61*time.Second), 10)
	assert.Equal(t, 10, admitted, "a minute later the ceiling has room again")
}

func TestWithTokensAsTheMetricTheWindowsHoldCompletedUsage(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	rule := SurgeRule{Factor: 1.2, WindowSeconds: 180, Floor: 10000, CountTokens: true}
	d := NewSurgeDetector(start.Add(-time.Hour))
	d.AddTokens("k", 180, 50000, start)

	now := start.Add(180 * time.Second)
	d.AddTokens("k", 180, 60000, now)
	evidence, admitted := d.Admit("k", rule, true, now)
	assert.Nil(t, evidence, "60000 is exactly 1.2 x 50000")
	assert.True(t, admitted)

	d.AddTokens("k", 180, 1, now)
	evidence, admitted = d.Admit("k", rule, true, now)
	require.NotNil(t, evidence)
	assert.False(t, admitted)
	assert.Equal(t, "tokens", evidence.Metric)
	assert.EqualValues(t, 50000, evidence.Prev)
	assert.EqualValues(t, 60001, evidence.Cur)
}

func TestAQueueHoldsNoMoreThanItsLength(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	d := NewSurgeDetector(now)
	assert.True(t, d.EnterQueue("k", 180, 2, now))
	assert.True(t, d.EnterQueue("k", 180, 2, now))
	assert.False(t, d.EnterQueue("k", 180, 2, now))
	d.LeaveQueue("k")
	assert.True(t, d.EnterQueue("k", 180, 2, now))
}

func TestDegradedIsJudgedOnWhatHappenedUpstreamInsideASurge(t *testing.T) {
	evidence := &SLASurge{Rule: SurgeRuleGrowth, Metric: "requests", Prev: 500, Cur: 601, Factor: 1.2, Floor: 100, WindowSeconds: 180, Mode: "mark"}
	timeout := &timeoutError{}
	for _, tc := range []struct {
		name         string
		surging      bool
		sent         bool
		upstream     int
		transportErr error
		callerGone   bool
		status       int // what the client was sent
		streamError  bool
		streamLeft   bool
		refusedBy    string
		degraded     bool
	}{
		{name: "a 503 from upstream", surging: true, sent: true, upstream: 503, status: 503, degraded: true},
		{name: "the same 503 outside a surge", sent: true, upstream: 503, status: 503},
		{name: "an upstream 429", surging: true, sent: true, upstream: 429, status: 429, degraded: true},
		{name: "an upstream 429 masked to 503 is still the upstream's 429", surging: true, sent: true, upstream: 429, status: 503, degraded: true},
		{name: "an upstream timeout", surging: true, sent: true, transportErr: timeout, status: 500, degraded: true},
		{name: "a connection error", surging: true, sent: true, transportErr: assert.AnError, status: 500, degraded: true},
		{name: "a stream the upstream broke", surging: true, sent: true, upstream: 200, status: 200, streamError: true, degraded: true},
		{name: "a success", surging: true, sent: true, upstream: 200, status: 200},
		{name: "a stream the caller walked away from", surging: true, sent: true, upstream: 200, status: 200, streamError: true, streamLeft: true},
		{name: "a caller who hung up while we waited", surging: true, sent: true, transportErr: assert.AnError, callerGone: true, status: 500},
		{name: "the caller's own 400 from upstream", surging: true, sent: true, upstream: 400, status: 400},
		{name: "a supplier's content refusal as 403", surging: true, sent: true, upstream: 403, status: 403},
		{name: "our key refused by the supplier, 401", surging: true, sent: true, upstream: 401, status: 401},
		{name: "that 401 masked to 503 does not become degraded", surging: true, sent: true, upstream: 401, status: 503},
		{name: "our balance at the supplier, 402", surging: true, sent: true, upstream: 402, status: 503},
		{name: "a request we shed for the surge", surging: true, status: 429, refusedBy: SLARefusedDegraded, degraded: true},
		{name: "a request a channel limit refused", surging: true, status: 429, refusedBy: SLARefusedRateLimitChannel},
		{name: "a request the user's own limit refused", surging: true, status: 429, refusedBy: SLARefusedRateLimitUser},
		{name: "a bad request", surging: true, status: 400, refusedBy: SLARefusedBadRequest},
		{name: "our word filter", surging: true, status: 400, refusedBy: SLARefusedContentFilter},
		{name: "an empty balance", surging: true, status: 403, refusedBy: SLARefusedBalance},
		{name: "a shed with no surge detected", status: 429, refusedBy: SLARefusedDegraded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outcome := &SLAOutcome{start: time.Now(), upstreamKind: SLAUpstreamNotSent}
			if tc.surging {
				outcome.NoteSurge(evidence)
			}
			if tc.sent {
				outcome.BeginAttempt(1)
				outcome.UpstreamSent("m")
				outcome.UpstreamAnswered(tc.upstream, tc.transportErr, tc.callerGone, time.Millisecond)
			}
			if tc.streamLeft {
				outcome.NoteStreamEndedByCaller()
			}
			record := outcome.Record(true, tc.status, tc.streamError, tc.refusedBy)
			assert.Equal(t, tc.degraded, record.Degraded)
			assert.Equal(t, tc.streamError, record.StreamError, "stream_error keeps its own meaning")
			if tc.surging {
				require.NotNil(t, record.Surge, "the evidence is on every final row of a request that arrived in a surge")
				assert.Equal(t, *evidence, *record.Surge)
			} else {
				assert.Nil(t, record.Surge)
			}

			encoded, err := Marshal(record)
			require.NoError(t, err)
			if !tc.surging {
				assert.NotContains(t, string(encoded), `"degraded":`)
				assert.NotContains(t, string(encoded), `"surge":`)
			}
			assert.NotContains(t, string(encoded), "breaker_skipped")
		})
	}
}

type timeoutError struct{}

func (*timeoutError) Error() string   { return "i/o timeout" }
func (*timeoutError) Timeout() bool   { return true }
func (*timeoutError) Temporary() bool { return true }

func TestACallerWhoLeavesBetweenAttemptsEndsTheRequestAsClientGone(t *testing.T) {
	outcome := &SLAOutcome{start: time.Now(), upstreamKind: SLAUpstreamNotSent}
	outcome.NoteSurge(&SLASurge{Rule: SurgeRuleGrowth})
	outcome.BeginAttempt(1)
	outcome.UpstreamSent("m")
	outcome.UpstreamAnswered(502, nil, false, time.Millisecond)
	outcome.CallerLeftBeforeNextAttempt()

	record := outcome.Record(true, 502, false, "")
	assert.Equal(t, SLAUpstreamClientGone, record.UpstreamKind)
	assert.Nil(t, record.UpstreamStatus)
	require.NotNil(t, record.LastUpstreamStatus)
	assert.Equal(t, 502, *record.LastUpstreamStatus, "what the supplier said stays")
	assert.False(t, record.Degraded)
}
