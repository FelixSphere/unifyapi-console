package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// TestCustomerPricesForExtrasSurviveARestart: the options table comes back in
// storage order, and a customer price is checked against the catalogue, extras
// included, as it loads. With GroupModelDiscount stored first, a boot used to
// drop every customer price for an admin-added model until the next sync.
func TestCustomerPricesForExtrasSurviveARestart(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Option{}))

	previousDB, previousOptionMap := DB, common.OptionMap
	previousExtras := ratio_setting.ExtraModels2JSONString()
	previousPrices := ratio_setting.GroupModelDiscount2JSONString()
	DB = db
	common.OptionMap = make(map[string]string)
	t.Cleanup(func() {
		DB, common.OptionMap = previousDB, previousOptionMap
		require.NoError(t, ratio_setting.UpdateExtraModelsByJSONString(previousExtras))
		require.NoError(t, ratio_setting.UpdateGroupModelDiscountByJSONString(previousPrices))
	})

	// A restart: nothing in memory yet.
	require.NoError(t, ratio_setting.UpdateExtraModelsByJSONString(`{}`))
	require.NoError(t, ratio_setting.UpdateGroupModelDiscountByJSONString(`{}`))

	require.NoError(t, db.Create(&Option{Key: "GroupModelDiscount", Value: `{"Kingdee":{"gpt-6.2-sol":0.85,"claude-opus-5":0.9}}`}).Error)
	require.NoError(t, db.Create(&Option{Key: "ExtraModelPricing", Value: `{"gpt-6.2-sol":{"input_usd":2,"output_usd":10,
		"context_tier":{"threshold_tokens":272000,"input_usd":4,"output_usd":15}}}`}).Error)
	stored, err := AllOption()
	require.NoError(t, err)
	require.Equal(t, "GroupModelDiscount", stored[0].Key, "precondition: customer prices are read first")

	loadOptionsFromDatabase()

	ratio, ok := ratio_setting.GetGroupModelDiscount("Kingdee", "gpt-6.2-sol")
	assert.True(t, ok, "the customer price for the extra must load on the first pass")
	assert.InDelta(t, 0.85, ratio, 1e-9)
	ratio, ok = ratio_setting.GetGroupModelDiscount("Kingdee", "claude-opus-5")
	assert.True(t, ok)
	assert.InDelta(t, 0.9, ratio, 1e-9)
}
