/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func saveChannelCost(t *testing.T, body string) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/pricing/channel-cost", bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
	UpdateChannelCost(c)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"success":true`)
}

// The upstream cost screen only knows channel keys. Saving from it must keep
// the per-model keys a script wrote; a request that carries model keys is the
// whole table.
func TestSavingTheCostScreenKeepsModelCostKeys(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.PricingConfigHistory{}))
	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = previousDB
		require.NoError(t, ratio_setting.UpdateChannelCostRatioByJSONString(`{}`))
	})
	gin.SetMode(gin.TestMode)
	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	common.OptionMapRWMutex.Unlock()

	require.NoError(t, ratio_setting.UpdateChannelCostRatioByJSONString(`{"7":0.8,"7:gpt-4o":0.6}`))
	saveChannelCost(t, `{"cost_ratios":{"7":0.9,"8":0.7}}`)
	require.Equal(t, map[string]float64{"7": 0.9, "8": 0.7, "7:gpt-4o": 0.6}, ratio_setting.GetChannelCostRatioCopy())

	saveChannelCost(t, `{"cost_ratios":{"7":0.9,"7:gpt-4o-mini":0.5}}`)
	require.Equal(t, map[string]float64{"7": 0.9, "7:gpt-4o-mini": 0.5}, ratio_setting.GetChannelCostRatioCopy())

	saveChannelCost(t, `{"cost_ratios":{}}`)
	require.Equal(t, map[string]float64{"7:gpt-4o-mini": 0.5}, ratio_setting.GetChannelCostRatioCopy(),
		"clearing the screen clears channel keys; model keys are removed by writing the option")
}
