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

// The margin view resolves cost with LookupChannelModelCost and reconcile
// with GetChannelModelCostRatio. They must agree whenever a cost is
// registered, and the lookup must say so when none is.
func TestChannelCostLookupAgreesWithReconcile(t *testing.T) {
	previous := ChannelCostRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, UpdateChannelCostRatioByJSONString(previous)) })
	require.NoError(t, UpdateChannelCostRatioByJSONString(`{"412":0.7,"412:claude-opus-4-7":0.6,"430:gemini-3-pro":0.6}`))

	cases := []struct {
		channel    int
		model      string
		ratio      float64
		source     string
		registered bool
	}{
		{412, "claude-opus-4-7", 0.6, "model", true},
		{412, "claude-sonnet-4-6", 0.7, "channel", true},
		{430, "gemini-3-pro-nothinking", 0.6, "model", true},
		{430, "gemini-3-flash", 0, "", false},
		{999, "gpt-4.1-mini", 0, "", false},
	}
	for _, tc := range cases {
		ratio, source, ok := LookupChannelModelCost(tc.channel, tc.model)
		assert.Equal(t, tc.registered, ok, "%d / %s", tc.channel, tc.model)
		assert.Equal(t, tc.source, source, "%d / %s", tc.channel, tc.model)
		assert.Equal(t, tc.ratio, ratio, "%d / %s", tc.channel, tc.model)
		if ok {
			assert.Equal(t, GetChannelModelCostRatio(tc.channel, tc.model), ratio, "%d / %s", tc.channel, tc.model)
		} else {
			assert.Equal(t, 1.0, GetChannelModelCostRatio(tc.channel, tc.model), "reconcile still assumes list")
		}
	}
}
