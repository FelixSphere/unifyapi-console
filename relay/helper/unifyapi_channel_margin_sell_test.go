/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package helper

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UNIFYAPI-FORK: the channel margin view's selling price is what billing
// charges. For every group x model, the fraction of list price the margin
// view reports must equal the billed ratio (model ratio x group ratio, as
// ModelPriceHelper computes them) over the catalogue's list ratio. Covers a
// negotiated GroupModelDiscount, a plain group ratio, and the global
// ModelDiscount that is baked into the model ratio.
func TestChannelMarginSellEqualsWhatBillingCharges(t *testing.T) {
	resetPricingState(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":0.85,"Kingdee":1,"Vip User":1}`))
	require.NoError(t, ratio_setting.UpdateModelDiscountByJSONString(`{"glm-5":0.9}`))
	require.NoError(t, ratio_setting.UpdateGroupModelDiscountByJSONString(`{
		"Kingdee": {"claude-opus-4-7":0.8, "claude-sonnet-4-6":0.65, "glm-5":0.88}
	}`))

	cases := []struct {
		group, model string
		want         float64
	}{
		{"Kingdee", "claude-opus-4-7", 0.8},
		{"Kingdee", "claude-sonnet-4-6", 0.65},
		{"Kingdee", "glm-5", 0.88},
		{"Kingdee", "gpt-4.1-mini", 1},
		{"default", "gpt-4.1-mini", 0.85},
		{"default", "glm-5", 0.765},
		{"Vip User", "glm-5", 0.9},
		{"Vip User", "claude-opus-4-7", 1},
	}
	for _, tc := range cases {
		sell, _ := service.CustomerListFraction(tc.group, tc.model)
		got, _ := sell.Float64()
		assert.InDelta(t, tc.want, got, 1e-12, "%s / %s", tc.group, tc.model)

		entry, ok := ratio_setting.CatalogEntryFor(tc.model)
		require.True(t, ok, tc.model)
		ctx, info := billingContextFor(t, tc.model, tc.group)
		info.ChannelMeta = &relaycommon.ChannelMeta{}
		priceData, err := ModelPriceHelper(ctx, info, 1000, &types.TokenCountMeta{})
		require.NoError(t, err, "%s / %s", tc.group, tc.model)
		billed := priceData.ModelRatio * priceData.GroupRatioInfo.GroupRatio / entry.ModelRatio()
		assert.InDelta(t, billed, got, 1e-9, "%s / %s: margin view and billing disagree", tc.group, tc.model)
	}
}
