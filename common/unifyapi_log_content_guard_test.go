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
	for value, want := range map[string]int{"0": 0, "30": 30, "180": 180, " 365 ": 365} {
		days, err := ParseLogRetentionDays(value)
		require.NoError(t, err, value)
		assert.Equal(t, want, days)
	}
	for _, value := range []string{"1", "29", "-1", "-180", "", "abc", "30.5", "180d"} {
		_, err := ParseLogRetentionDays(value)
		assert.Error(t, err, "%q must be refused", value)
	}
}
