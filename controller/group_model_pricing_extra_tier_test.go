package controller

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCustomerModelPricesListATieredExtra: a model sold with a long-context
// tier and priced from the admin backend must appear on Customer model prices,
// or the operator cannot give a customer a price for it.
func TestCustomerModelPricesListATieredExtra(t *testing.T) {
	previous := ratio_setting.ExtraModels2JSONString()
	require.NoError(t, ratio_setting.UpdateExtraModelsByJSONString(`{"gpt-6.3-astra":{
		"input_usd":8,"output_usd":40,"cache_read_usd":0.4,"cache_write_usd":10,"vendor":"openai",
		"context_tier":{"threshold_tokens":272000,"input_usd":16,"output_usd":60,"cache_read_usd":0.8,"cache_write_usd":20}}}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateExtraModelsByJSONString(previous)) })

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	GetGroupModelPricing(ctx)

	require.Equal(t, 200, recorder.Code)
	var response struct {
		Data struct {
			Models []groupModelPricingModel `json:"models"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))

	var found *groupModelPricingModel
	for i := range response.Data.Models {
		if response.Data.Models[i].Model == "gpt-6.3-astra" {
			found = &response.Data.Models[i]
		}
	}
	require.NotNil(t, found, "a tiered extra must be listed for customer pricing")
	assert.Equal(t, "openai", found.Vendor)
	assert.InDelta(t, 8, found.OfficialInputUSD, 1e-9, "the base tier is the official price shown")
	assert.InDelta(t, 40, found.OfficialOutputUSD, 1e-9)
}
