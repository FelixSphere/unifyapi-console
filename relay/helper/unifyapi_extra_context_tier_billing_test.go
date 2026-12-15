package helper

// UNIFYAPI-FORK: a customer price on an admin-added model with a context tier
// reaches the bill. HandleGroupRatio swaps the group ratio for the contract
// and modelPriceHelperTiered regenerates the expression at list price; this
// proves both hold for an extra, not only for a compiled row.

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestACustomerPriceOnATieredExtraIsBilled(t *testing.T) {
	resetPricingState(t)
	previous := ratio_setting.ExtraModels2JSONString()
	require.NoError(t, ratio_setting.UpdateExtraModelsByJSONString(`{"gpt-6.2-sol":{
		"input_usd":2,"output_usd":10,"cache_read_usd":0.1,"cache_write_usd":2.5,"vendor":"openai",
		"context_tier":{"threshold_tokens":272000,"input_usd":4,"output_usd":15,"cache_read_usd":0.2,"cache_write_usd":5}}}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateExtraModelsByJSONString(previous)) })
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"Kingdee":1}`))
	require.NoError(t, ratio_setting.UpdateGroupModelDiscountByJSONString(`{"Kingdee":{"gpt-6.2-sol":0.8}}`))

	preConsume := func(group string, prompt, maxTokens int) int {
		t.Helper()
		ctx, info := billingContextFor(t, "gpt-6.2-sol", group)
		priceData, err := ModelPriceHelper(ctx, info, prompt, &types.TokenCountMeta{MaxTokens: maxTokens})
		require.NoError(t, err)
		require.NotNil(t, info.TieredBillingSnapshot, "a tiered extra must bill by expression")
		return priceData.QuotaToPreConsume
	}

	// 100K in / 100K out under the threshold: $0.20 + $1.00 = $1.20 at list,
	// 600,000 quota at 500,000 per dollar. The contract is 80% of that.
	assert.Equal(t, 600_000, preConsume("default", 100_000, 100_000), "no contract: list price")
	assert.Equal(t, 480_000, preConsume("Kingdee", 100_000, 100_000), "contract 0.8 of list")

	// 300K in / 100K out is past 272K: $1.20 + $1.50 = $2.70 at list, and
	// 80% of that is $2.16.
	assert.Equal(t, 1_080_000, preConsume("Kingdee", 300_000, 100_000), "contract applies to the long-context tier too")

	// A global discount must not stack under the contract.
	require.NoError(t, ratio_setting.UpdateModelDiscountByJSONString(`{"gpt-6.2-sol":0.5}`))
	assert.Equal(t, 480_000, preConsume("Kingdee", 100_000, 100_000))
	assert.Equal(t, 300_000, preConsume("default", 100_000, 100_000), "without a contract the global discount applies")
}
