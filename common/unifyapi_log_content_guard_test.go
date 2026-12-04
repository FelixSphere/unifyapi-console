/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package common

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStoredErrorTextKeepsTheFailureAndDropsQuotedContent(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
	}{
		{"nothing quoted is left alone",
			"status_code=503, No available channel for model gpt-4o",
			"status_code=503, No available channel for model gpt-4o"},
		{"a transport failure is left alone",
			"Post \"***\": context deadline exceeded (Client.Timeout exceeded while awaiting headers)",
			"Post \"***\": context deadline exceeded (Client.Timeout exceeded while awaiting headers)"},
		{"a quoted value with spaces goes, the parameter name stays",
			"Invalid value for 'reasoning_effort': 'think very hard about my divorce'",
			"Invalid value for 'reasoning_effort': '[redacted 32 chars]'"},
		{"double quotes",
			`Unknown parameter: "max_tokenz". Input was "what is the home address of Wanjiru Kamau"`,
			`Unknown parameter: "max_tokenz". Input was "[redacted 41 chars]"`},
		{"backticks and a model id",
			"The model `gpt-4o-2024-08-06` rejected `summarise this: the patient presented with`",
			"The model `gpt-4o-2024-08-06` rejected `[redacted 42 chars]`"},
		{"text that is not Latin is not an identifier",
			"参数无效: “请帮我写一封辞职信”",
			"参数无效: “[redacted 9 chars]”"},
		{"an apostrophe inside a word is not a quote",
			"The model doesn't support tools and the user's plan can't use it",
			"The model doesn't support tools and the user's plan can't use it"},
		{"a quote that never closes takes the rest with it",
			`Invalid JSON near "my password is hunter2 and`,
			`Invalid JSON near "[redacted 26 chars]`},
		{"a JSON blob echoed back",
			`Provider returned error ({"raw":"{\"error\":{\"message\":\"prompt was: tell me about Ama Owusu\"}}","provider_name":"Alibaba"})`,
			`Provider returned error ({"raw":"[redacted 65 chars]","provider_name":"Alibaba"})`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ScrubErrorTextForStorage(tc.in))
		})
	}
}

func TestStoredErrorTextDropsEncodedDataAndIsBounded(t *testing.T) {
	encoded := strings.Repeat("QUJD", 60)
	scrubbed := ScrubErrorTextForStorage("could not decode image data:image/png;base64," + encoded + " at index 0")
	assert.NotContains(t, scrubbed, "QUJDQUJD")
	assert.Contains(t, scrubbed, "at index 0")

	long := strings.Repeat("the request said many things ", 60)
	bounded := ScrubErrorTextForStorage(long)
	require.Greater(t, len([]rune(long)), StoredErrorTextLimit)
	assert.True(t, strings.HasPrefix(bounded, long[:StoredErrorTextLimit]))
	assert.LessOrEqual(t, len([]rune(bounded)), StoredErrorTextLimit+40)
	assert.Contains(t, bounded, "[truncated ")

	assert.Empty(t, ScrubErrorTextForStorage(""))
}

func TestDebugAloneDoesNotAllowBodiesInTheLog(t *testing.T) {
	previousDebug, previousUnsafe := DebugEnabled, UnsafeBodyLoggingEnabled
	t.Cleanup(func() { DebugEnabled, UnsafeBodyLoggingEnabled = previousDebug, previousUnsafe })

	for _, tc := range []struct {
		debug  bool
		unsafe string
		want   bool
	}{
		{false, "", false},
		{true, "", false},
		{true, "1", false},
		{true, "TRUE", false},
		{false, "true", false},
		{true, "true", true},
	} {
		DebugEnabled = tc.debug
		t.Setenv(UnsafeBodyLoggingEnv, tc.unsafe)
		initUnsafeBodyLogging()
		assert.Equal(t, tc.want, BodyLoggingAllowed(), "DEBUG=%v %s=%q", tc.debug, UnsafeBodyLoggingEnv, tc.unsafe)
	}
}

func TestLogRetentionDaysIsOffOrAtLeastThirty(t *testing.T) {
	assert.Zero(t, LogRetentionDays, "nothing is deleted until an operator sets it")
	for value, want := range map[string]int{"0": 0, "30": 30, "180": 180, " 365 ": 365, "3650": 3650} {
		days, err := ParseLogRetentionDays(value)
		require.NoError(t, err, value)
		assert.Equal(t, want, days)
	}
	// 106752 is the first value at which days*24h no longer fits a
	// time.Duration; the others are past it.
	for _, value := range []string{"1", "29", "-1", "-180", "", "abc", "30.5", "180d", "3651", "106751", "106752", "200000", "999999",
		"9223372036854775807", "99999999999999999999"} {
		_, err := ParseLogRetentionDays(value)
		assert.Error(t, err, "%q must be refused", value)
	}
}

func TestTheRetentionCutoffIsAlwaysWellInThePast(t *testing.T) {
	now := int64(1_796_000_000)

	cutoff, err := LogRetentionCutoff(now, 180)
	require.NoError(t, err)
	assert.Equal(t, now-180*86400, cutoff)
	cutoff, err = LogRetentionCutoff(now, LogRetentionMinDays)
	require.NoError(t, err)
	assert.Equal(t, now-30*86400, cutoff)
	cutoff, err = LogRetentionCutoff(now, LogRetentionMaxDays)
	require.NoError(t, err)
	assert.Equal(t, now-3650*86400, cutoff)

	// Each of these, multiplied out as a time.Duration, wrapped and put the
	// cutoff in the future: "older than the cutoff" was then every row.
	for _, days := range []int{106752, 200000, 999999} {
		wrapped := time.Unix(now, 0).Add(-time.Duration(days) * 24 * time.Hour).Unix()
		require.Greater(t, wrapped, now, "%d days does overflow a Duration", days)
		cutoff, err := LogRetentionCutoff(now, days)
		assert.Error(t, err, "%d days", days)
		assert.Zero(t, cutoff)
	}
	for _, days := range []int{0, 1, 29, -1, -180, 3651, 106751, 1 << 62} {
		cutoff, err := LogRetentionCutoff(now, days)
		assert.Error(t, err, "%d days", days)
		assert.Zero(t, cutoff, "an error never comes with a usable cutoff")
	}
	// A clock so wrong that the cutoff is not a real time deletes nothing.
	_, err = LogRetentionCutoff(86400, 30)
	assert.Error(t, err)
}

func TestALongSentenceWithoutSpacesIsNotMistakenForEncodedData(t *testing.T) {
	sentence := strings.Repeat("模型服务暂时不可用请稍后重试", 6) + "如仍失败请联系服务提供方"
	require.Equal(t, 96, len([]rune(sentence)))
	assert.Equal(t, "status_code=503, "+sentence, ScrubErrorTextForStorage("status_code=503, "+sentence))

	quoted := "参数错误：“" + sentence + "”"
	assert.Equal(t, "参数错误：“[redacted 96 chars]”", ScrubErrorTextForStorage(quoted), "quoted text still goes, whatever the script")

	long := strings.Repeat(sentence, 6)
	assert.LessOrEqual(t, len([]rune(ScrubErrorTextForStorage(long))), StoredErrorTextLimit+40, "and the cut still applies")

	hex := strings.Repeat("deadbeef", 12)
	assert.NotContains(t, ScrubErrorTextForStorage("bad digest "+hex+" at offset 3"), "deadbeefdeadbeef")
	url := "https://example.test/v1/files/" + strings.Repeat("a1b2", 20) + "?sig=abc%2Fdef&x=1#frag"
	assert.NotContains(t, ScrubErrorTextForStorage("could not fetch "+url), "a1b2a1b2")
}
