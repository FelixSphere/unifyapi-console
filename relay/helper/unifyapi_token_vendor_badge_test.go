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

// UNIFYAPI-FORK: the discount the vendor picker shows on a key must be the
// group_ratio the usage log records for that key's requests. The badge is
// computed by service.CustomerGroupRatio; billing by HandleGroupRatio. If one
// moves without the other, this fails.
func TestVendorBadgeEqualsTheLoggedGroupRatio(t *testing.T) {
	resetPricingState(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":0.85,"Kingdee":1,"Vip User":1}`))
	require.NoError(t, ratio_setting.UpdateGroupModelDiscountByJSONString(`{
		"Kingdee": {"glm-5":0.88, "glm-5.1":0.88, "grok-4.6":0.85, "grok-4.7":0.9}
	}`))
	routable := []string{"glm-5", "glm-5.1", "grok-4.6", "grok-4.7", "gpt-5.4"}

	for _, group := range []string{"Kingdee", "default", "Vip User"} {
		for _, offer := range service.VendorOffersFor(group, routable) {
			for _, modelName := range offer.Models {
				badge := offer.Discount.Ratio
				for _, exception := range offer.Discount.Exceptions {
					if exception.Model == modelName {
						badge = exception.Ratio
					}
				}

				ctx, info := billingContextFor(t, modelName, group)
				info.ChannelMeta = &relaycommon.ChannelMeta{}
				priceData, err := ModelPriceHelper(ctx, info, 1000, &types.TokenCountMeta{})
				require.NoError(t, err, "%s / %s", group, modelName)
				other := service.GenerateTextOtherInfo(ctx, info, priceData.ModelRatio, priceData.GroupRatioInfo.GroupRatio,
					priceData.CompletionRatio, 0, priceData.CacheRatio, priceData.ModelPrice, priceData.GroupRatioInfo.GroupSpecialRatio)
				assert.Equal(t, badge, other["group_ratio"], "%s / %s", group, modelName)
			}
		}
	}

	kingdee := service.VendorOffersFor("Kingdee", routable)
	require.NotEmpty(t, kingdee)
	byId := map[string]service.VendorDiscount{}
	for _, offer := range kingdee {
		byId[offer.Id] = offer.Discount
	}
	assert.Equal(t, 0.88, byId["zai"].Ratio, "Kingdee's GLM contract")
	assert.Equal(t, 1.0, byId["openai"].Ratio, "Kingdee has no gpt contract here, so its group ratio")
	for _, offer := range service.VendorOffersFor("default", routable) {
		assert.Equal(t, service.VendorDiscount{Ratio: 0.85}, offer.Discount, offer.Id)
	}
}
