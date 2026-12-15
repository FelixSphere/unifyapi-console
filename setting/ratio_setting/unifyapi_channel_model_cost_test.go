/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package ratio_setting

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tables operators have today: channel keys only. Every model on every
// channel must cost exactly what GetChannelCostRatio said before.
func TestChannelKeysAloneCostEveryModelAsBefore(t *testing.T) {
	withCleanChannelCosts(t)
	for _, table := range []string{`{}`, `{"7":0.8}`, `{"7":0.8,"8":1.2,"9":0.65}`} {
		require.NoError(t, UpdateChannelCostRatioByJSONString(table))
		for _, id := range []int{0, 7, 8, 9, 999} {
			for _, model := range []string{"", "gpt-4o", "claude-sonnet-4-5", "7"} {
				assert.Equal(t, GetChannelCostRatio(id), GetChannelModelCostRatio(id, model), "%s channel %d model %q", table, id, model)
				before, beforeOK := ListPriceUSD(model, TokenUsage{PromptTokens: 1_000_000, CompletionTokens: 500_000})
				after, afterOK := UpstreamCostUSD(model, id, TokenUsage{PromptTokens: 1_000_000, CompletionTokens: 500_000})
				assert.Equal(t, beforeOK, afterOK)
				assert.Equal(t, before*GetChannelCostRatio(id), after, "%s channel %d model %q", table, id, model)
			}
		}
	}
}

func TestAModelKeyWinsOverItsChannelForThatModelOnly(t *testing.T) {
	withCleanChannelCosts(t)
	require.NoError(t, UpdateChannelCostRatioByJSONString(`{"7":0.8,"7:gpt-4o":0.6,"8:gpt-4o":0.5}`))

	assert.InDelta(t, 0.6, GetChannelModelCostRatio(7, "gpt-4o"), 1e-9)
	assert.InDelta(t, 0.8, GetChannelModelCostRatio(7, "gpt-4o-mini"), 1e-9, "other models keep the channel's")
	assert.InDelta(t, 0.8, GetChannelModelCostRatio(7, ""), 1e-9)
	assert.InDelta(t, 0.8, GetChannelCostRatio(7), 1e-9, "the channel-wide answer is unchanged")
	assert.InDelta(t, 0.5, GetChannelModelCostRatio(8, "gpt-4o"), 1e-9, "a model key needs no channel key")
	assert.InDelta(t, 1, GetChannelModelCostRatio(8, "gpt-4o-mini"), 1e-9)
	assert.InDelta(t, 1, GetChannelModelCostRatio(70, "gpt-4o"), 1e-9, "7:gpt-4o is not a prefix of channel 70")

	cost, ok := UpstreamCostUSD("gpt-4o", 7, TokenUsage{PromptTokens: 1_000_000})
	require.True(t, ok)
	assert.InDelta(t, 2.50*0.6, cost, 1e-9)

	assert.Equal(t, map[string]float64{"gpt-4o": 0.6}, GetChannelModelCostRatios(7))
	assert.Nil(t, GetChannelModelCostRatios(9))
}

func TestChannelCostValidationAcceptsModelKeys(t *testing.T) {
	assert.Empty(t, ValidateChannelCostRatios(map[string]float64{"7": 0.8, "7:gpt-4o": 0.6, "7:openai/gpt-4o:free": 0.5}))
	for _, bad := range []string{"7:", "x:gpt-4o", ":gpt-4o", "7: "} {
		problems := ValidateChannelCostRatios(map[string]float64{bad: 0.5})
		require.Len(t, problems, 1, bad)
		assert.Contains(t, problems[0].Error(), "keyed by numeric channel id", bad)
	}
	require.Len(t, ValidateChannelCostRatios(map[string]float64{"7:gpt-4o": 0}), 1, "the bounds apply to model keys too")
	require.Len(t, ValidateChannelCostRatios(map[string]float64{"7:gpt-4o": 9}), 1)
}

// A Gemini request is logged as "<model>-nothinking" when that variant is
// priced; it is still costed under the key written for the requested model.
func TestARenamedNoThinkingRequestIsCostedUnderTheRequestedModel(t *testing.T) {
	withCleanChannelCosts(t)
	require.NoError(t, UpdateChannelCostRatioByJSONString(`{"7":0.8,"7:gemini-x":0.6,"7:gemini-y-nothinking":0.5}`))
	assert.InDelta(t, 0.6, GetChannelModelCostRatio(7, "gemini-x-nothinking"), 1e-9)
	assert.InDelta(t, 0.5, GetChannelModelCostRatio(7, "gemini-y-nothinking"), 1e-9, "an exact key still wins")
	assert.InDelta(t, 0.8, GetChannelModelCostRatio(7, "gemini-z-nothinking"), 1e-9)
}
