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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRetryEmptyAnswerIsOffUntilTheOptionOrTheGroupTurnsItOn(t *testing.T) {
	ResetResilienceOptionsForTest()
	t.Cleanup(ResetResilienceOptionsForTest)
	set := func(key string, value string) {
		handled, err := UpdateResilienceOption(key, value)
		require.True(t, handled)
		require.NoError(t, err)
	}

	assert.False(t, ResolveRetryPolicy("Kingdee").RetryEmptyAnswer)
	assert.Equal(t, "false", ResilienceOptionDefaults()[OptionRetryEmptyAnswerOnOtherChannel])

	set(OptionGroupRetryPolicy, `{"Kingdee":{"retry_empty_answer":true},"Chinhin":{"retry_times":3}}`)
	assert.True(t, ResolveRetryPolicy("Kingdee").RetryEmptyAnswer)
	assert.False(t, ResolveRetryPolicy("Chinhin").RetryEmptyAnswer)

	set(OptionRetryEmptyAnswerOnOtherChannel, "true")
	assert.True(t, ResolveRetryPolicy("Chinhin").RetryEmptyAnswer)
	set(OptionGroupRetryPolicy, `{"Chinhin":{"retry_empty_answer":false}}`)
	assert.False(t, ResolveRetryPolicy("Chinhin").RetryEmptyAnswer)

	assert.Error(t, ValidateResilienceOption(OptionGroupRetryPolicy, `{"Kingdee":{"retry_empty_answers":true}}`), "a misspelt field is refused")
	assert.Error(t, ValidateResilienceOption(OptionRetryEmptyAnswerOnOtherChannel, "yes"))
}
