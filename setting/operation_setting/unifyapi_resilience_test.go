/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package operation_setting

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setResilienceOption(t *testing.T, key string, value string) {
	t.Helper()
	handled, err := UpdateResilienceOption(key, value)
	require.True(t, handled)
	require.NoError(t, err)
}

func resetResilience(t *testing.T) {
	t.Helper()
	ResetResilienceOptionsForTest()
	previousRanges, previousRetry := AutomaticRetryStatusCodeRanges, common.RetryTimes
	t.Cleanup(func() {
		ResetResilienceOptionsForTest()
		AutomaticRetryStatusCodeRanges, common.RetryTimes = previousRanges, previousRetry
	})
}

func TestWithNoOptionSetTheRetryPolicyIsWhatItWasBefore(t *testing.T) {
	resetResilience(t)
	common.RetryTimes = 2

	policy := ResolveRetryPolicy("Kingdee", "default")
	assert.Equal(t, 2, policy.RetryTimes)
	assert.Zero(t, policy.Backoff(1, 0.99), "no wait between attempts")
	assert.Zero(t, policy.Backoff(2, 0.99))
	for code := 100; code <= 599; code++ {
		assert.Equal(t, ShouldRetryByStatusCode(code), policy.ShouldRetryStatus(code), "status %d", code)
	}
	assert.False(t, policy.ShouldRetryStatus(504))
	assert.False(t, policy.ShouldRetryStatus(524))
	assert.False(t, MaskUpstreamCredentialErrors())
	assert.False(t, GetChannelBreakerConfig().Enabled)
	_, _, watched := SurgeConfigForGroups("Kingdee", "default")
	assert.False(t, watched)
}

func TestBackoffDoublesPerRetryStaysWithinItsBoundsAndIsCapped(t *testing.T) {
	policy := RetryPolicy{BackoffBaseMs: 200, BackoffMaxMs: 1000}
	for _, tc := range []struct {
		retryIndex int
		ceiling    time.Duration
	}{
		{1, 200 * time.Millisecond},
		{2, 400 * time.Millisecond},
		{3, 800 * time.Millisecond},
		{4, 1000 * time.Millisecond},
		{9, 1000 * time.Millisecond},
	} {
		assert.Equal(t, tc.ceiling, policy.BackoffCeiling(tc.retryIndex), "retry %d", tc.retryIndex)
		assert.Equal(t, tc.ceiling/2, policy.Backoff(tc.retryIndex, 0), "least jitter waits half the ceiling")
		assert.Equal(t, tc.ceiling, policy.Backoff(tc.retryIndex, 1), "most jitter waits the ceiling, never more")
		assert.Equal(t, tc.ceiling*3/4, policy.Backoff(tc.retryIndex, 0.5))
	}
	assert.Zero(t, policy.Backoff(0, 0.5), "nothing waits before the first attempt")
	assert.Equal(t, 300*time.Millisecond, RetryPolicy{BackoffBaseMs: 300, BackoffMaxMs: 100}.BackoffCeiling(3),
		"a cap below the base is the base")
}

func TestAStatusListOfOnly5xxRetriesNo4xx(t *testing.T) {
	resetResilience(t)
	require.NoError(t, AutomaticRetryStatusCodesFromString("500-599"))

	policy := ResolveRetryPolicy("default")
	for _, code := range []int{400, 401, 403, 404, 429, 499} {
		assert.False(t, policy.ShouldRetryStatus(code), "status %d", code)
	}
	for _, code := range []int{500, 502, 503} {
		assert.True(t, policy.ShouldRetryStatus(code), "status %d", code)
	}
	assert.False(t, policy.ShouldRetryStatus(504), "listed, but the gateway-timeout option is off")

	setResilienceOption(t, OptionRetryGatewayTimeoutOnOtherChannel, "true")
	policy = ResolveRetryPolicy("default")
	assert.True(t, policy.ShouldRetryStatus(504))
	assert.True(t, policy.ShouldRetryStatus(524))

	require.NoError(t, AutomaticRetryStatusCodesFromString("500-503"))
	assert.False(t, ResolveRetryPolicy("default").ShouldRetryStatus(504), "the option only lets the list decide; the list still has to name it")
}

func TestAGroupRetryPolicyOverridesOnlyItsGroupAndOnlyTheFieldsItNames(t *testing.T) {
	resetResilience(t)
	common.RetryTimes = 2
	require.NoError(t, AutomaticRetryStatusCodesFromString("401-407,409-499,500-503"))
	setResilienceOption(t, OptionRetryBackoffBaseMs, "100")
	setResilienceOption(t, OptionRetryBackoffMaxMs, "800")
	setResilienceOption(t, OptionGroupRetryPolicy,
		`{"Kingdee":{"retry_times":4,"retry_status_codes":"429,500-599","backoff_base_ms":250,"retry_gateway_timeout_on_other_channel":true},"quiet":{"retry_times":0}}`)

	kingdee := ResolveRetryPolicy("Kingdee", "default")
	assert.Equal(t, 4, kingdee.RetryTimes)
	assert.Equal(t, 250, kingdee.BackoffBaseMs)
	assert.Equal(t, 800, kingdee.BackoffMaxMs, "a field the entry leaves out is the global option")
	assert.False(t, kingdee.ShouldRetryStatus(403))
	assert.True(t, kingdee.ShouldRetryStatus(429))
	assert.True(t, kingdee.ShouldRetryStatus(504))

	assert.Zero(t, ResolveRetryPolicy("quiet").RetryTimes)

	other := ResolveRetryPolicy("default")
	assert.Equal(t, 2, other.RetryTimes)
	assert.Equal(t, 100, other.BackoffBaseMs)
	assert.True(t, other.ShouldRetryStatus(403), "everyone else keeps the global list")
	assert.False(t, other.ShouldRetryStatus(504))

	assert.Equal(t, 4, ResolveRetryPolicy("auto", "Kingdee").RetryTimes, "the first group with an entry decides")
}

func TestOptionValuesThatWouldSilentlyDoNothingAreRefused(t *testing.T) {
	resetResilience(t)
	for key, value := range map[string]string{
		OptionGroupRetryPolicy:              `{"Kingdee":{"retry_time":4}}`,
		OptionRetryBackoffBaseMs:            "-1",
		OptionRetryBackoffMaxMs:             "600000",
		OptionChannelBreakerEnabled:         "yes",
		OptionChannelBreakerHalfOpenProbes:  "0",
		OptionChannelBreakerWindowSeconds:   "1",
		OptionMaskUpstreamCredentialErrors:  "1",
		OptionChannelBreakerMinRequests:     "0",
		OptionChannelBreakerCooldownSeconds: "0",
	} {
		assert.Error(t, ValidateResilienceOption(key, value), "%s=%s", key, value)
	}
	for _, value := range []string{
		`{"enabled":true,"groups":{"Kingdee":{"mode":"shed"}}}`,
		`{"enabled":true,"groups":{"Kingdee":{"factor":0.5}}}`,
		`{"enabled":true,"groups":{"Kingdee":{"flor":10}}}`,
		`{"enable":true}`,
		`{"enabled":true,"groups":{"Kingdee":{"window_seconds":5}}}`,
		`not json`,
	} {
		assert.Error(t, ValidateResilienceOption(OptionSurgeProtection, value), value)
	}
	assert.NoError(t, ValidateResilienceOption("SomeOtherOption", "anything"), "not ours to judge")

	handled, err := UpdateResilienceOption(OptionGroupRetryPolicy, `{"Kingdee":{"retry_times":99}}`)
	assert.True(t, handled)
	assert.Error(t, err)
	assert.Equal(t, common.RetryTimes, ResolveRetryPolicy("Kingdee").RetryTimes, "a refused value leaves the setting as it was")
}

func TestSurgeProtectionAppliesOnlyToNamedGroupsAndFillsItsDefaults(t *testing.T) {
	resetResilience(t)
	setResilienceOption(t, OptionSurgeProtection, `{"enabled":true,"groups":{"Kingdee":{},"bulk":{"mode":"queue","scope":"group","metric":"tokens","factor":2,"floor":5000}}}`)

	cfg, group, ok := SurgeConfigForGroups("auto", "Kingdee")
	require.True(t, ok)
	assert.Equal(t, "Kingdee", group)
	assert.Equal(t, SurgeGroupConfig{Mode: SurgeModeMark, Scope: SurgeScopeUser, Metric: SurgeMetricRequests, Factor: 1.2,
		WindowSeconds: 180, Floor: 100, RetryAfterSeconds: 10, QueueMaxWaitMs: 2000, QueueMaxLength: 50}, cfg,
		"enabling a group without a mode only marks: 1.2x per 3 minutes above 100 requests")

	bulk, _, ok := SurgeConfigForGroups("bulk")
	require.True(t, ok)
	assert.Equal(t, SurgeModeQueue, bulk.Mode)
	assert.EqualValues(t, 5000, bulk.Floor)

	_, _, ok = SurgeConfigForGroups("default")
	assert.False(t, ok, "a group that is not named is never touched")

	setResilienceOption(t, OptionSurgeProtection, `{"enabled":false,"groups":{"Kingdee":{"mode":"limit"}}}`)
	_, _, ok = SurgeConfigForGroups("Kingdee")
	assert.False(t, ok, "the master switch is off")
}

func TestAGroupRetryPolicyIsCappedInAttemptsAndInTotalWait(t *testing.T) {
	resetResilience(t)
	common.RetryTimes = 2

	assert.NoError(t, ValidateResilienceOption(OptionGroupRetryPolicy, `{"Kingdee":{"retry_times":5,"backoff_base_ms":500,"backoff_max_ms":2000}}`),
		"500 + 1000 + 2000 + 2000 + 2000 = 7.5 s")
	assert.Error(t, ValidateResilienceOption(OptionGroupRetryPolicy, `{"Kingdee":{"retry_times":6}}`))
	assert.Error(t, ValidateResilienceOption(OptionGroupRetryPolicy, `{"Kingdee":{"retry_times":3,"backoff_base_ms":4000,"backoff_max_ms":8000}}`),
		"4 + 8 + 8 = 20 s is over the 10 s a request may wait in all")
	assert.Error(t, ValidateResilienceOption(OptionGroupRetryPolicy, `{"Kingdee":{"backoff_base_ms":6000,"backoff_max_ms":6000}}`),
		"the global RetryTimes of 2 applies to an entry that names none: 12 s")

	// Accepted against the options of the day, then the global backoff grows.
	setResilienceOption(t, OptionGroupRetryPolicy, `{"Kingdee":{"retry_times":5}}`)
	setResilienceOption(t, OptionRetryBackoffBaseMs, "5000")
	setResilienceOption(t, OptionRetryBackoffMaxMs, "30000")
	policy := ResolveRetryPolicy("Kingdee")
	assert.Equal(t, 5, policy.RetryTimes)
	assert.LessOrEqual(t, policy.WorstCaseBackoff(), 10*time.Second, "the group's waits are cut back rather than trusted")
	assert.Positive(t, policy.WorstCaseBackoff())
	assert.Equal(t, 5000, ResolveRetryPolicy("default").BackoffBaseMs, "the global options themselves are not capped by this")
}
