/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A contract SLA option that does not parse would make every report fail, or
// worse, silently drop a maintenance window; it is refused when saved.
func TestContractSLAOptionsAreCheckedWhenSaved(t *testing.T) {
	cases := []struct {
		key   string
		value string
		ok    bool
	}{
		{SLAContractExclusionWindowsOptionKey, "", true},
		{SLAContractExclusionWindowsOptionKey, `[{"start":"2026-12-03T02:00:00+08:00","end":"2026-12-03T02:30:00+08:00","reason":"db upgrade"}]`, true},
		{SLAContractExclusionWindowsOptionKey, `[{"start":"2026-12-03T02:00:00Z","end":"2026-12-03T03:00:00Z","kind":"customer_attack","groups":["Kingdee"]}]`, true},
		{SLAContractExclusionWindowsOptionKey, `[{"start":"2026-12-03T02:00:00Z","end":"2026-12-03T03:00:00Z","kind":"holiday"}]`, false},
		{SLAContractExclusionWindowsOptionKey, `[{"start":"2026-12-03 02:00","end":"2026-12-03T03:00:00Z"}]`, false},
		{SLAContractExclusionWindowsOptionKey, `[{"start":"2026-12-03T03:00:00Z","end":"2026-12-03T03:00:00Z"}]`, false},
		{SLAContractExclusionWindowsOptionKey, `[{"start":"2026-11-01T00:00:00Z","end":"2026-12-03T00:00:00Z"}]`, false},
		{SLAContractExclusionWindowsOptionKey, `{"start":"x"}`, false},
		{SLAContractUpstreamOutagesOptionKey, `[{"vendor":"Anthropic","start":"2026-12-03T02:00:00Z","end":"2026-12-03T03:00:00Z","source":"https://status.anthropic.com/incidents/1"}]`, true},
		{SLAContractUpstreamOutagesOptionKey, `[{"channel_ids":[12],"start":"2026-12-03T02:00:00Z","end":"2026-12-03T03:00:00Z","source":"https://status.example/1"}]`, true},
		{SLAContractUpstreamOutagesOptionKey, `[{"start":"2026-12-03T02:00:00Z","end":"2026-12-03T03:00:00Z","source":"https://status.example/1"}]`, false},
		{SLAContractUpstreamOutagesOptionKey, `[{"vendor":"openai","start":"2026-12-03T02:00:00Z","end":"2026-12-03T03:00:00Z"}]`, false},
		{SLAContractUTCOffsetOptionKey, "480", true},
		{SLAContractUTCOffsetOptionKey, "-300", true},
		{SLAContractUTCOffsetOptionKey, "481", false},
		{SLAContractUTCOffsetOptionKey, "900", false},
		{SLAContractMonitorEnabledOptionKey, "false", true},
		{SLAContractMonitorEnabledOptionKey, "off", false},
	}
	for _, tc := range cases {
		err := validateOptionValueWithDB(nil, tc.key, tc.value)
		if tc.ok {
			assert.NoError(t, err, "%s=%s", tc.key, tc.value)
		} else {
			assert.Error(t, err, "%s=%s", tc.key, tc.value)
		}
	}
}

func TestAnOutageVendorIsMatchedCaseInsensitively(t *testing.T) {
	outages, err := ParseSLAUpstreamOutages(`[{"vendor":" Anthropic ","start":"2026-12-03T02:00:00+08:00","end":"2026-12-03T02:30:00+08:00","source":"s"}]`)
	require.NoError(t, err)
	require.Len(t, outages, 1)
	assert.Equal(t, "anthropic", outages[0].Vendor)
	assert.EqualValues(t, 1796234400, outages[0].StartTs, "2026-12-02T18:00:00Z")
}
