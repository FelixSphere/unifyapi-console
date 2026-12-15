/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/require"
)

// Reconcile and the vendor statement cost a merged channel's models at their
// own rates, and its other models at the channel's.
func TestReconcileAndStatementsResolveModelCostKeys(t *testing.T) {
	require.NoError(t, ratio_setting.UpdateChannelCostRatioByJSONString(`{"7":0.8,"7:gpt-4o":0.6}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateChannelCostRatioByJSONString(`{}`)) })

	rows := []model.UsageRow{
		{Model: "gpt-4o", ChannelID: 7, ChannelName: "merged", ChannelBaseURL: "https://example.test", Requests: 1, PromptTokens: 1_000_000},
		{Model: "gpt-4o-mini", ChannelID: 7, ChannelName: "merged", ChannelBaseURL: "https://example.test", Requests: 1, PromptTokens: 1_000_000},
	}
	report := Reconcile(rows, GroupByModel)
	byModel := map[string]float64{}
	for _, line := range report.Lines {
		byModel[line.Key] = line.CostUSD
	}
	listMini, ok := ratio_setting.ListPriceUSD("gpt-4o-mini", ratio_setting.TokenUsage{PromptTokens: 1_000_000})
	require.True(t, ok)
	require.InDelta(t, 2.50*0.6, byModel["gpt-4o"], 1e-9)
	require.InDelta(t, listMini*0.8, byModel["gpt-4o-mini"], 1e-9)

	statements := BuildStatements(rows, StatementKindVendor, "2026-12-01", "2026-12-31")
	require.Len(t, statements, 1)
	ratios := map[string]float64{}
	for _, line := range statements[0].Lines {
		ratios[line.Model] = line.CostRatio
	}
	require.InDelta(t, 0.6, ratios["gpt-4o"], 1e-9)
	require.InDelta(t, 0.8, ratios["gpt-4o-mini"], 1e-9)
}
