package ratio_setting

// UNIFYAPI-FORK: an admin-added model can carry a long-context tier.
//
// gpt-6.1-terra, gpt-6.2-sol, gpt-6.2-astra and gpt-6.3-astra went on sale
// with hand-written billing expressions because ExtraModel could not say
// "more past 272K". That kept them out of Customer model prices, and every
// per-customer price saved for them was dropped on the next options reload.
// These tests pin that the same prices, entered as extras, bill exactly what
// production bills today and can carry a customer price.

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The four extras as the operator is to enter them, and the expressions
// production bills them with today, both typed by hand from the price list
// rather than derived from each other.
const tieredOpenAIExtras = `{
	"gpt-6.1-terra": {"input_usd":1,"output_usd":5,"cache_read_usd":0.05,"cache_write_usd":1.25,"vendor":"openai",
		"context_tier":{"threshold_tokens":272000,"input_usd":2,"output_usd":7.5,"cache_read_usd":0.1,"cache_write_usd":2.5}},
	"gpt-6.2-sol": {"input_usd":2,"output_usd":10,"cache_read_usd":0.1,"cache_write_usd":2.5,"vendor":"openai",
		"context_tier":{"threshold_tokens":272000,"input_usd":4,"output_usd":15,"cache_read_usd":0.2,"cache_write_usd":5}},
	"gpt-6.2-astra": {"input_usd":8,"output_usd":40,"cache_read_usd":0.4,"cache_write_usd":10,"vendor":"openai",
		"context_tier":{"threshold_tokens":272000,"input_usd":16,"output_usd":60,"cache_read_usd":0.8,"cache_write_usd":20}},
	"gpt-6.3-astra": {"input_usd":8,"output_usd":40,"cache_read_usd":0.4,"cache_write_usd":10,"vendor":"openai",
		"context_tier":{"threshold_tokens":272000,"input_usd":16,"output_usd":60,"cache_read_usd":0.8,"cache_write_usd":20}}
}`

var productionTieredExprs = map[string]string{
	"gpt-6.1-terra": `len <= 272000 ? tier("standard", p * 1 + c * 5 + cr * 0.05 + cc * 1.25) : tier("long_context", p * 2 + c * 7.5 + cr * 0.1 + cc * 2.5)`,
	"gpt-6.2-sol":   `len <= 272000 ? tier("standard", p * 2 + c * 10 + cr * 0.1 + cc * 2.5) : tier("long_context", p * 4 + c * 15 + cr * 0.2 + cc * 5)`,
	"gpt-6.2-astra": `len <= 272000 ? tier("standard", p * 8 + c * 40 + cr * 0.4 + cc * 10) : tier("long_context", p * 16 + c * 60 + cr * 0.8 + cc * 20)`,
	"gpt-6.3-astra": `len <= 272000 ? tier("standard", p * 8 + c * 40 + cr * 0.4 + cc * 10) : tier("long_context", p * 16 + c * 60 + cr * 0.8 + cc * 20)`,
}

func TestTieredExtrasBillTheProductionExpression(t *testing.T) {
	for model := range productionTieredExprs {
		_, catalogued := catalogIndex[model]
		require.False(t, catalogued, "%s must stay out of the compiled catalog; this is about extras", model)
	}
	require.NoError(t, UpdateModelDiscountByJSONString(`{}`))
	withExtras(t, tieredOpenAIExtras)

	generated := BillingExprs()
	for model, production := range productionTieredExprs {
		t.Run(model, func(t *testing.T) {
			assert.Equal(t, normalizeExpr(production), normalizeExpr(generated[model]))

			installed, ok := billing_setting.GetBillingExpr(model)
			require.True(t, ok, "the generated expression must be installed for the relay")
			assert.Equal(t, normalizeExpr(production), normalizeExpr(installed))
			assert.Equal(t, billing_setting.BillingModeTieredExpr, billing_setting.GetBillingMode(model))

			// Saving production's own text through billing_setting must still
			// be accepted once the model is an extra, or the operator could
			// not keep the row they already have.
			submitted, err := common.Marshal(map[string]string{model: production})
			require.NoError(t, err)
			assert.NoError(t, validateBillingExprs(string(submitted)))
		})
	}
}

// TestTieredExtraReplacesAHandWrittenExpression covers the cut-over itself:
// production holds a hand-written expression for the model when the extra is
// added, and afterwards bills only what the extra generates. Removing the
// extra must not leave the generated expression behind.
func TestTieredExtraReplacesAHandWrittenExpression(t *testing.T) {
	require.NoError(t, UpdateModelDiscountByJSONString(`{}`))
	t.Cleanup(func() { billing_setting.DropBillingExprs([]string{"tier-cutover"}) })

	handWritten := `len <= 1000 ? tier("standard", p * 9 + c * 9) : tier("long_context", p * 99 + c * 99)`
	billing_setting.SetBillingExprForTest("tier-cutover", handWritten)

	withExtras(t, `{"tier-cutover":{"input_usd":1,"output_usd":2,
		"context_tier":{"threshold_tokens":1000,"input_usd":3,"output_usd":4}}}`)
	installed, ok := billing_setting.GetBillingExpr("tier-cutover")
	require.True(t, ok)
	assert.Equal(t,
		normalizeExpr(`len <= 1000 ? tier("standard", p * 1 + c * 2) : tier("long_context", p * 3 + c * 4)`),
		normalizeExpr(installed))

	require.NoError(t, UpdateExtraModelsByJSONString(`{}`))
	_, ok = billing_setting.GetBillingExpr("tier-cutover")
	assert.False(t, ok, "a removed extra must not keep billing by its old expression")
}

// TestATieredExtraCanCarryACustomerPrice is the operator's complaint: a price
// typed into Customer model prices for one of these models must be accepted on
// save and survive every reload.
func TestATieredExtraCanCarryACustomerPrice(t *testing.T) {
	withExtras(t, tieredOpenAIExtras)

	prices := map[string]map[string]float64{"Kingdee": {"gpt-6.3-astra": 0.85, "gpt-6.1-terra": 0.9}}
	assert.Empty(t, ValidateGroupModelDiscounts(prices))

	cleaned, dropped, err := SanitizeGroupModelDiscountJSON(`{"Kingdee":{"gpt-6.3-astra":0.85,"gpt-6.1-terra":0.9}}`)
	require.NoError(t, err)
	assert.Empty(t, dropped, "a customer price for a tiered extra is not stale")
	assert.JSONEq(t, `{"Kingdee":{"gpt-6.3-astra":0.85,"gpt-6.1-terra":0.9}}`, cleaned)

	listed := map[string]bool{}
	for _, entry := range Catalog() {
		listed[entry.Model] = true
	}
	for model := range productionTieredExprs {
		assert.True(t, listed[model], "%s must be in Catalog(), which Customer model prices lists", model)
	}
}

func TestValidateExtraContextTier(t *testing.T) {
	base := func(tier ContextTier) map[string]ExtraModel {
		return map[string]ExtraModel{"m": {InputUSD: 2, OutputUSD: 10, CacheReadUSD: 0.2, ContextTier: &tier}}
	}
	cases := map[string]struct {
		tier   ContextTier
		expect string
	}{
		"zero threshold":      {ContextTier{ThresholdTokens: 0, InputUSD: 4, OutputUSD: 15}, "threshold"},
		"absurd threshold":    {ContextTier{ThresholdTokens: 50_000_000, InputUSD: 4, OutputUSD: 15}, "threshold"},
		"zero tier input":     {ContextTier{ThresholdTokens: 272000, InputUSD: 0, OutputUSD: 15}, "input price must be greater than 0"},
		"zero tier output":    {ContextTier{ThresholdTokens: 272000, InputUSD: 4, OutputUSD: 0}, "output price must be greater than 0"},
		"tier above ceiling":  {ContextTier{ThresholdTokens: 272000, InputUSD: 4, OutputUSD: 1500}, "sanity ceiling"},
		"tier input below":    {ContextTier{ThresholdTokens: 272000, InputUSD: 1, OutputUSD: 15}, "below the base input"},
		"tier output below":   {ContextTier{ThresholdTokens: 272000, InputUSD: 4, OutputUSD: 5}, "below the base output"},
		"tier cache negative": {ContextTier{ThresholdTokens: 272000, InputUSD: 4, OutputUSD: 15, CacheWriteUSD: -1}, "cannot be negative"},
		"tier cache inverted": {ContextTier{ThresholdTokens: 272000, InputUSD: 4, OutputUSD: 15, CacheReadUSD: 5}, "wrong way round"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			problems := ValidateExtraModels(base(tc.tier))
			require.Len(t, problems, 1, "%v", problems)
			assert.Contains(t, problems[0].Error(), tc.expect)
		})
	}

	t.Run("a valid tier passes", func(t *testing.T) {
		assert.Empty(t, ValidateExtraModels(base(ContextTier{ThresholdTokens: 272000, InputUSD: 4, OutputUSD: 15, CacheReadUSD: 0.4})))
	})

	t.Run("every problem is reported, base and tier alike", func(t *testing.T) {
		problems := ValidateExtraModels(map[string]ExtraModel{
			"m": {InputUSD: 2, OutputUSD: 10, CacheReadUSD: 3,
				ContextTier: &ContextTier{ThresholdTokens: 0, InputUSD: 0, OutputUSD: 5}},
		})
		// base cache inverted; tier threshold, tier input, tier output below base.
		assert.Len(t, problems, 4, "%v", problems)
	})
}

func TestAnInvalidTierIsNotSaved(t *testing.T) {
	withExtras(t, `{}`)
	err := UpdateExtraModelsByJSONString(`{"m":{"input_usd":2,"output_usd":10,"context_tier":{"threshold_tokens":0,"input_usd":4,"output_usd":15}}}`)
	require.Error(t, err)
	_, ok := CatalogEntryFor("m")
	assert.False(t, ok)
}
