/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

// UNIFYAPI-FORK: our own accounts' usage in the profit report. The rule under
// test: profit is customers' profit only, and what our own use costs is shown,
// never hidden and never turned into revenue.

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const ownUserID = 9001

func setInternalUsers(t *testing.T, ids string) {
	t.Helper()
	require.NoError(t, operation_setting.UpdateInternalUserIds(ids))
	t.Cleanup(func() { require.NoError(t, operation_setting.UpdateInternalUserIds("")) })
}

// ownUsageRows: gpt-4o lists at $2.50 in and $10 out per 1M tokens, so 1M in
// plus 100k out costs $3.50. The customer and our own account share a pricing
// group, a channel and a model; a second model is used only by us.
func ownUsageRows() []model.UsageRow {
	return []model.UsageRow{
		{Model: "gpt-4o", ChannelID: 1, ChannelBaseURL: "https://api.openai.com", UserID: 5, BillingGroup: "Acme", UserGroup: "Acme", Day: "2026-12-01",
			Requests: 2, PromptTokens: 1_000_000, CompletionTokens: 100_000, Quota: usdToQuota(10)},
		{Model: "gpt-4o", ChannelID: 1, ChannelBaseURL: "https://api.openai.com", UserID: ownUserID, BillingGroup: "Acme", UserGroup: "Acme", Day: "2026-12-01",
			Requests: 3, PromptTokens: 2_000_000, CompletionTokens: 200_000, Quota: usdToQuota(40)},
		{Model: "claude-opus-4-8", ChannelID: 1, ChannelBaseURL: "https://api.openai.com", UserID: ownUserID, BillingGroup: "Acme", UserGroup: "Acme", Day: "2026-12-02",
			Requests: 1, PromptTokens: 1_000_000, Quota: usdToQuota(50)},
	}
}

func TestOwnUsageIsCostAndNeverProfit(t *testing.T) {
	setInternalUsers(t, "9001")
	report := Reconcile(ownUsageRows(), GroupByModel)
	require.Len(t, report.Lines, 2)

	shared := report.Lines[0]
	assert.Equal(t, "gpt-4o", shared.Key)
	assert.EqualValues(t, 2, shared.Requests, "customers' requests only")
	assert.EqualValues(t, 1_000_000, shared.PromptTokens)
	assert.EqualValues(t, 100_000, shared.CompletionTokens)
	assert.InDelta(t, 10, shared.RevenueUSD, 1e-9)
	assert.InDelta(t, 3.5, shared.CostUSD, 1e-9)
	assert.InDelta(t, 6.5, shared.MarginUSD, 1e-9)
	assert.InDelta(t, 65, shared.MarginPct, 1e-9)
	assert.EqualValues(t, 3, shared.InternalRequests)
	assert.InDelta(t, 7, shared.InternalCostUSD, 1e-9)
	assert.InDelta(t, -0.5, shared.NetMarginUSD, 1e-9)

	ours := report.Lines[1]
	assert.Equal(t, "claude-opus-4-8", ours.Key, "a line only we used still appears")
	assert.Zero(t, ours.RevenueUSD)
	assert.Zero(t, ours.MarginUSD)
	assert.InDelta(t, 5, ours.InternalCostUSD, 1e-9)
	assert.InDelta(t, -5, ours.NetMarginUSD, 1e-9)

	assert.InDelta(t, 10, report.Total.RevenueUSD, 1e-9)
	assert.InDelta(t, 3.5, report.Total.CostUSD, 1e-9)
	assert.InDelta(t, 6.5, report.Total.MarginUSD, 1e-9)
	assert.InDelta(t, 12, report.Total.InternalCostUSD, 1e-9)
	assert.EqualValues(t, 4, report.Total.InternalRequests)
	assert.InDelta(t, -5.5, report.Total.NetMarginUSD, 1e-9)
	assert.Empty(t, report.LossMakers, "customers lose us nothing here")
}

// Every breakdown folds the same rows, so the totals must not depend on it.
func TestOwnUsageTotalsAgreeAcrossDimensions(t *testing.T) {
	setInternalUsers(t, "9001")
	for _, groupBy := range []GroupBy{GroupByModel, GroupByChannel, GroupByCustomer, GroupByUserTier, GroupByDay, GroupByVendor} {
		total := Reconcile(ownUsageRows(), groupBy).Total
		assert.InDelta(t, 6.5, total.MarginUSD, 1e-9, "group_by=%s", groupBy)
		assert.InDelta(t, 12, total.InternalCostUSD, 1e-9, "group_by=%s", groupBy)
	}
}

func TestOwnUsageIsNotPartOfARealCustomer(t *testing.T) {
	setInternalUsers(t, "9001")
	report := Reconcile(ownUsageRows(), GroupByCustomer)
	require.Len(t, report.Lines, 2)

	assert.Equal(t, "Acme", report.Lines[0].Label)
	assert.InDelta(t, 10, report.Lines[0].RevenueUSD, 1e-9)
	assert.Zero(t, report.Lines[0].InternalRequests)
	assert.Zero(t, report.Lines[0].InternalCostUSD)

	assert.Equal(t, "Internal (own use)", report.Lines[1].Label)
	assert.Zero(t, report.Lines[1].RevenueUSD)
	assert.InDelta(t, 12, report.Lines[1].InternalCostUSD, 1e-9)
}

// With the option empty the report is what it always was: every account is a
// customer and the new fields add nothing.
func TestAnEmptyInternalListCountsEveryoneAsACustomer(t *testing.T) {
	setInternalUsers(t, "")
	report := Reconcile(ownUsageRows(), GroupByCustomer)
	require.Len(t, report.Lines, 1)
	line := report.Lines[0]
	assert.Equal(t, "Acme", line.Label)
	assert.EqualValues(t, 6, line.Requests)
	assert.InDelta(t, 100, line.RevenueUSD, 1e-9)
	assert.InDelta(t, 15.5, line.CostUSD, 1e-9)
	assert.InDelta(t, 84.5, line.MarginUSD, 1e-9)
	assert.InDelta(t, 84.5, line.NetMarginUSD, 1e-9)
	assert.Zero(t, line.InternalRequests)
	assert.Zero(t, line.InternalCostUSD)
}

// A supplier invoices us for our own requests too. Comparing only the
// customers' share would report a false overcharge.
func TestVendorInvoiceIsComparedWithOwnUsageIncluded(t *testing.T) {
	setInternalUsers(t, "9001")
	variances := CompareVendorInvoices(Reconcile(ownUsageRows(), GroupByVendor), map[string]float64{"openai": 15.5})
	require.Len(t, variances, 1)
	assert.InDelta(t, 15.5, variances[0].ModelledUSD, 1e-9)
	assert.Equal(t, "reconciled", variances[0].Verdict)
}

func TestUnpricedOwnUsageIsReportedApart(t *testing.T) {
	setInternalUsers(t, "9001")
	require.NoError(t, ratio_setting.UpdateChannelCostRatioByJSONString(`{"1": 1}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateChannelCostRatioByJSONString(`{}`)) })

	report := Reconcile([]model.UsageRow{
		{Model: "own-use-unknown-model", ChannelID: 1, UserID: ownUserID, Requests: 4, PromptTokens: 1000, Quota: usdToQuota(3)},
	}, GroupByModel)
	require.Len(t, report.Lines, 1)
	assert.Zero(t, report.Lines[0].UnpricedRequests, "no customer margin is overstated by it")
	assert.EqualValues(t, 4, report.Lines[0].InternalUnpricedRequests)
	assert.Equal(t, []string{"own-use-unknown-model"}, report.Lines[0].InternalUnpricedModels)
	assert.EqualValues(t, 4, report.Total.InternalUnpricedRequests)

	alerts := EvaluateReconcileAlerts(report, DefaultAlertThresholds())
	require.Len(t, alerts, 1)
	assert.Equal(t, "unpriced-own-use", alerts[0].Kind)
	assert.Equal(t, AlertWarning, alerts[0].Severity)
}

// Our own use must not raise a margin finding, even with no revenue floor to
// hide it, while a customer's loss on the same report still does.
func TestMarginAlertsJudgeCustomersOnly(t *testing.T) {
	setInternalUsers(t, "9001")
	require.NoError(t, ratio_setting.UpdateChannelCostRatioByJSONString(`{"1": 1}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateChannelCostRatioByJSONString(`{}`)) })
	thresholds := DefaultAlertThresholds()
	thresholds.MinRevenueUSD = 0

	assert.Empty(t, EvaluateReconcileAlerts(Reconcile(ownUsageRows(), GroupByModel), thresholds))

	rows := append(ownUsageRows(), model.UsageRow{
		Model: "claude-opus-4-8", ChannelID: 1, UserID: 5, Requests: 1, PromptTokens: 1_000_000, Quota: usdToQuota(2),
	})
	report := Reconcile(rows, GroupByModel)
	alerts := EvaluateReconcileAlerts(report, thresholds)
	require.Len(t, alerts, 1)
	assert.Equal(t, "loss-making", alerts[0].Kind)
	assert.InDelta(t, -3, alerts[0].MarginUSD, 1e-9, "the customer's loss, without our own use added to it")
	require.Len(t, report.LossMakers, 1)
}

func TestOwnUsageFieldsAreEncoded(t *testing.T) {
	setInternalUsers(t, "9001")
	encoded, err := common.Marshal(Reconcile(ownUsageRows(), GroupByModel).Total)
	require.NoError(t, err)
	for _, field := range []string{`"internal_requests":4`, `"internal_cost_usd":12`, `"net_margin_usd":-5.5`} {
		assert.Contains(t, string(encoded), field)
	}
}
