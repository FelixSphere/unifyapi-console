/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupChannelMarginDB(t *testing.T) *gorm.DB {
	t.Helper()
	prevDB, prevLogDB := model.DB, model.LOG_DB
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}))
	model.DB, model.LOG_DB = db, db
	require.NoError(t, model.MigrateChannelModelDisables())
	t.Cleanup(func() {
		model.DB, model.LOG_DB = prevDB, prevLogDB
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// setMarginPricing is production's shape on 2026-12-12: a public group at
// 0.85, Vip User at list, Kingdee at list with negotiated per-model prices.
func setMarginPricing(t *testing.T, channelCost string) {
	t.Helper()
	prevGroup := ratio_setting.GroupRatio2JSONString()
	prevGroupGroup := ratio_setting.GroupGroupRatio2JSONString()
	prevDiscount := ratio_setting.GroupModelDiscount2JSONString()
	prevModelDiscount := ratio_setting.ModelDiscount2JSONString()
	prevCost := ratio_setting.ChannelCostRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":0.85,"Vip User":1,"Kingdee":1}`))
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{}`))
	require.NoError(t, ratio_setting.UpdateModelDiscountByJSONString(`{"glm-5":0.9}`))
	require.NoError(t, ratio_setting.UpdateGroupModelDiscountByJSONString(`{
		"Kingdee": {"claude-opus-4-7":0.8, "claude-sonnet-4-6":0.65}
	}`))
	require.NoError(t, ratio_setting.UpdateChannelCostRatioByJSONString(channelCost))
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(prevGroup))
		require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(prevGroupGroup))
		require.NoError(t, ratio_setting.UpdateModelDiscountByJSONString(prevModelDiscount))
		require.NoError(t, ratio_setting.UpdateGroupModelDiscountByJSONString(prevDiscount))
		require.NoError(t, ratio_setting.UpdateChannelCostRatioByJSONString(prevCost))
	})
}

func addMarginAbilities(t *testing.T, db *gorm.DB, channelId int, name string, priority int64, groups []string, models ...string) {
	t.Helper()
	require.NoError(t, db.Create(&model.Channel{Id: channelId, Name: name, Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: strings.Join(models, ","), Group: strings.Join(groups, ",")}).Error)
	for _, group := range groups {
		for _, m := range models {
			p := priority
			require.NoError(t, db.Create(&model.Ability{Group: group, Model: m, ChannelId: channelId, Enabled: true, Priority: &p}).Error)
		}
	}
}

func disableMarginModel(t *testing.T, db *gorm.DB, channelId int, m string) {
	t.Helper()
	now := time.Now()
	require.NoError(t, db.Create(&model.ChannelModelDisable{ChannelId: channelId, Model: m, Reason: "test",
		DisabledAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}).Error)
	require.NoError(t, db.Model(&model.Ability{}).Where("channel_id = ? AND model = ?", channelId, m).Update("enabled", false).Error)
}

func getChannelMargins(t *testing.T, ids string) (int, map[string]*service.ChannelMargin) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/channel/margins?ids="+ids, nil)
	GetChannelMargins(c)
	var body struct {
		Success bool                              `json:"success"`
		Data    map[string]*service.ChannelMargin `json:"data"`
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &body))
	return w.Code, body.Data
}

func marginRow(t *testing.T, cm *service.ChannelMargin, group, m string) service.ChannelMarginRow {
	t.Helper()
	for _, row := range cm.Rows {
		if row.Group == group && row.Model == m {
			return row
		}
	}
	t.Fatalf("no row %s / %s", group, m)
	return service.ChannelMarginRow{}
}

func f64(v float64) *float64 { return &v }

func TestChannelMarginsPerChannelModelAndGroup(t *testing.T) {
	db := setupChannelMarginDB(t)
	// 412: Kingdee x Flatkey x Anthropic, 0.7 for the channel and 0.6 for
	// opus. 500: shared Flatkey x OpenAI at 0.7. 501: shared GLM at 0.765,
	// which is exactly what default pays for glm-5 (0.85 x 0.9). 600: shared,
	// nothing registered.
	setMarginPricing(t, `{"412":0.7,"412:claude-opus-4-7":0.6,"500":0.7,"501":0.765}`)
	addMarginAbilities(t, db, 412, "Kingdee · Flatkey · Anthropic", 0, []string{"Kingdee"},
		"claude-opus-4-7", "claude-sonnet-4-6", "claude-opus-4-8")
	addMarginAbilities(t, db, 500, "Flatkey · OpenAI", 0, []string{"default", "Vip User"}, "gpt-4.1-mini")
	addMarginAbilities(t, db, 501, "Flatkey · GLM", 0, []string{"default", "Vip User"}, "glm-5")
	addMarginAbilities(t, db, 600, "OpenRouter · OpenAI", 0, []string{"default", "Vip User"}, "gpt-4.1-mini")
	// A pricing group that has since been removed leaves inert rows behind.
	p := int64(0)
	require.NoError(t, db.Create(&model.Ability{Group: "Retired", Model: "gpt-4.1-mini", ChannelId: 500, Enabled: true, Priority: &p}).Error)
	disableMarginModel(t, db, 412, "claude-opus-4-8")

	code, data := getChannelMargins(t, "412,500,501,600,999")
	require.Equal(t, http.StatusOK, code)
	require.Len(t, data, 4, "a channel with no abilities is absent")

	kingdee := data["412"]
	opus := marginRow(t, kingdee, "Kingdee", "claude-opus-4-7")
	assert.Equal(t, f64(0.6), opus.Cost, "the per-model key wins")
	assert.Equal(t, "model", opus.CostSource)
	assert.Equal(t, 0.8, opus.Sell)
	assert.Equal(t, service.SellSourceGroupModelDiscount, opus.SellSource)
	assert.Equal(t, f64(0.2), opus.Margin)
	assert.Equal(t, f64(0.25), opus.MarginPct)
	assert.Equal(t, service.MarginStatusOK, opus.Status)

	sonnet := marginRow(t, kingdee, "Kingdee", "claude-sonnet-4-6")
	assert.Equal(t, f64(0.7), sonnet.Cost)
	assert.Equal(t, "channel", sonnet.CostSource)
	assert.Equal(t, 0.65, sonnet.Sell)
	assert.Equal(t, f64(-0.05), sonnet.Margin, "exact: 0.65 - 0.7 is not -0.04999...")
	assert.Equal(t, service.MarginStatusLoss, sonnet.Status)

	disabled := marginRow(t, kingdee, "Kingdee", "claude-opus-4-8")
	assert.True(t, disabled.ModelDisabled)
	assert.False(t, disabled.Enabled)

	assert.Equal(t, service.ChannelMarginSummary{
		Rows: 2, CostMin: f64(0.6), CostMax: f64(0.7), SellMin: f64(0.65), SellMax: f64(0.8),
		WorstMargin: f64(-0.05), WorstMarginPct: f64(-0.076923), LossRows: 1, DisabledRows: 1,
		Status: service.MarginStatusLoss, FirstTierProblemRows: 1,
	}, kingdee.Summary, "the disabled opus-4-8 (sold at list) is left out of the summary")

	shared := data["500"]
	require.Len(t, shared.Rows, 2, "the retired group's row is not shown")
	def := marginRow(t, shared, "default", "gpt-4.1-mini")
	assert.Equal(t, 0.85, def.Sell)
	assert.Equal(t, service.SellSourceGroupRatio, def.SellSource)
	assert.Equal(t, f64(0.15), def.Margin)
	assert.Equal(t, f64(0.176471), def.MarginPct)
	assert.Equal(t, f64(0.3), marginRow(t, shared, "Vip User", "gpt-4.1-mini").Margin)
	assert.Equal(t, service.ChannelMarginSummary{
		Rows: 2, CostMin: f64(0.7), CostMax: f64(0.7), SellMin: f64(0.85), SellMax: f64(1),
		WorstMargin: f64(0.15), WorstMarginPct: f64(0.176471), Status: service.MarginStatusOK,
	}, shared.Summary)

	glm := data["501"]
	zero := marginRow(t, glm, "default", "glm-5")
	assert.Equal(t, 0.765, zero.Sell, "group ratio 0.85 x model discount 0.9")
	assert.Equal(t, f64(0), zero.Margin)
	assert.Equal(t, service.MarginStatusZero, zero.Status)
	assert.Equal(t, 1, glm.Summary.ZeroRows)
	assert.Equal(t, service.MarginStatusZero, glm.Summary.Status)

	missing := data["600"]
	row := marginRow(t, missing, "default", "gpt-4.1-mini")
	assert.False(t, row.CostRegistered)
	assert.Nil(t, row.Cost, "missing is not shown as 1.0")
	assert.Nil(t, row.Margin)
	assert.Equal(t, service.MarginStatusUnregistered, row.Status)
	assert.Equal(t, 2, missing.Summary.UnregisteredRows)
	assert.Nil(t, missing.Summary.CostMin)
	assert.Nil(t, missing.Summary.WorstMargin)
	assert.Equal(t, service.MarginStatusUnregistered, missing.Summary.Status)
}

func TestChannelMarginsRejectsBadIds(t *testing.T) {
	setupChannelMarginDB(t)
	for _, ids := range []string{"", "abc", "1,-2", strings.Repeat("1,", maxChannelMarginIds+1)} {
		code, _ := getChannelMargins(t, ids)
		assert.Equal(t, http.StatusBadRequest, code, ids)
	}
}

func TestChannelMarginMonitorChecksTheFirstPriorityTier(t *testing.T) {
	db := setupChannelMarginDB(t)
	setMarginPricing(t, `{"412":0.7,"413":1,"500":0.7,"501":0.765,"700":1.055}`)
	// Kingdee x sonnet: the only route sells at 0.65 and costs 0.7.
	addMarginAbilities(t, db, 412, "Kingdee · Flatkey · Anthropic", 10, []string{"Kingdee"}, "claude-sonnet-4-6", "claude-opus-4-8")
	// Kingdee x opus-4-8: 412 is disabled for it, so 413 (priority 0, at
	// list, sold at list) is what carries it now.
	addMarginAbilities(t, db, 413, "Kingdee · OpenRouter · Anthropic", 0, []string{"Kingdee"}, "claude-opus-4-8")
	disableMarginModel(t, db, 412, "claude-opus-4-8")
	// default x gpt-4.1-mini: 500 (0.7, fine) and 600 (no cost) share the
	// first tier; 700 is the fallback and dearer than the 0.85 sold.
	addMarginAbilities(t, db, 500, "Flatkey · OpenAI", 10, []string{"default", "Vip User"}, "gpt-4.1-mini")
	addMarginAbilities(t, db, 600, "OpenRouter · OpenAI", 10, []string{"default", "Vip User"}, "gpt-4.1-mini")
	addMarginAbilities(t, db, 700, "Whatevertoken · OpenAI", 0, []string{"default", "Vip User"}, "gpt-4.1-mini")
	// default x glm-5 makes nothing; Vip User x glm-5 is fine.
	addMarginAbilities(t, db, 501, "Flatkey · GLM", 0, []string{"default", "Vip User"}, "glm-5")

	result, err := RunChannelMarginMonitor(context.Background())
	require.NoError(t, err)

	type finding struct{ kind, subject string }
	collect := func(alerts []service.ReconcileAlert) []finding {
		out := make([]finding, 0, len(alerts))
		for _, a := range alerts {
			out = append(out, finding{a.Kind, a.Subject})
		}
		return out
	}
	assert.Equal(t, []finding{
		{"channel_cost_at_or_above_sell", "Kingdee x claude-opus-4-8 via channel #413 Kingdee · OpenRouter · Anthropic"},
		{"channel_cost_at_or_above_sell", "Kingdee x claude-sonnet-4-6 via channel #412 Kingdee · Flatkey · Anthropic"},
		{"channel_cost_unregistered", "Vip User x gpt-4.1-mini via channel #600 OpenRouter · OpenAI"},
		{"channel_cost_at_or_above_sell", "default x glm-5 via channel #501 Flatkey · GLM"},
		{"channel_cost_unregistered", "default x gpt-4.1-mini via channel #600 OpenRouter · OpenAI"},
	}, collect(result.Warnings))
	for _, a := range result.Warnings {
		assert.Equal(t, service.AlertWarning, a.Severity)
	}
	assert.Equal(t, []finding{
		{"channel_cost_at_or_above_sell", "Vip User x gpt-4.1-mini via channel #700 Whatevertoken · OpenAI"},
		{"channel_cost_at_or_above_sell", "default x gpt-4.1-mini via channel #700 Whatevertoken · OpenAI"},
	}, collect(result.Info), "fallback tiers are info only")
	for _, a := range result.Info {
		assert.Equal(t, service.AlertInfo, a.Severity)
	}
	assert.Equal(t, 5, result.WarningAlerts)
	assert.Equal(t, 0, result.CriticalAlerts)
	assert.Equal(t, 2, result.InfoFindings)
	assert.Equal(t, 6, result.GroupModels)
}

func TestChannelListMarginFilterIsRootOnly(t *testing.T) {
	db := setupChannelMarginDB(t)
	setMarginPricing(t, `{"412":0.7,"500":0.7,"501":0.765}`)
	addMarginAbilities(t, db, 412, "Kingdee · Flatkey · Anthropic", 0, []string{"Kingdee"}, "claude-sonnet-4-6")
	addMarginAbilities(t, db, 500, "Flatkey · OpenAI", 0, []string{"default", "Vip User"}, "gpt-4.1-mini")
	addMarginAbilities(t, db, 501, "Flatkey · GLM", 0, []string{"default", "Vip User"}, "glm-5")
	addMarginAbilities(t, db, 600, "OpenRouter · OpenAI", 0, []string{"default"}, "gpt-4.1-mini")

	list := func(role int) []int {
		return listChannelsWithMarginFilter(t, "problem", role)
	}
	assert.ElementsMatch(t, []int{412, 501}, list(common.RoleRootUser),
		"a loss (412) and a zero margin (501); an unregistered cost (600) is not a known loss")
	assert.ElementsMatch(t, []int{412, 500, 501, 600}, list(common.RoleAdminUser), "ignored for an admin who is not root")
}

func listChannelsWithMarginFilter(t *testing.T, filter string, role int) []int {
	t.Helper()
	{
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/channel/?margin="+filter+"&p=1&page_size=50&id_sort=true", nil)
		c.Set("role", role)
		GetAllChannels(c)
		var body struct {
			Data struct {
				Items []struct {
					Id int `json:"id"`
				} `json:"items"`
				Total int `json:"total"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &body))
		ids := make([]int, 0)
		for _, item := range body.Data.Items {
			ids = append(ids, item.Id)
		}
		assert.Equal(t, len(ids), body.Data.Total)
		return ids
	}
}

// The tier is decided against every channel carrying the group x model, even
// when only one of them is asked for.
func TestChannelMarginsMarkTheFirstPriorityTier(t *testing.T) {
	db := setupChannelMarginDB(t)
	setMarginPricing(t, `{"500":0.7,"700":1.055,"412":0.7,"413":1}`)
	addMarginAbilities(t, db, 500, "Flatkey · OpenAI", 10, []string{"default"}, "gpt-4.1-mini")
	addMarginAbilities(t, db, 700, "OpenRouter · OpenAI", 0, []string{"default"}, "gpt-4.1-mini")
	addMarginAbilities(t, db, 412, "Kingdee · Flatkey · Anthropic", 10, []string{"Kingdee"}, "claude-opus-4-8")
	addMarginAbilities(t, db, 413, "Kingdee · OpenRouter · Anthropic", 0, []string{"Kingdee"}, "claude-opus-4-8")
	disableMarginModel(t, db, 412, "claude-opus-4-8")

	_, data := getChannelMargins(t, "700")
	fallback := marginRow(t, data["700"], "default", "gpt-4.1-mini")
	assert.False(t, fallback.FirstTier, "500 sits above it, though 500 was not asked for")
	assert.Equal(t, service.MarginStatusLoss, fallback.Status)
	assert.Equal(t, 1, data["700"].Summary.LossRows)
	assert.Equal(t, 0, data["700"].Summary.FirstTierProblemRows, "a fallback loss is not a first-tier problem")

	_, data = getChannelMargins(t, "412,413")
	assert.False(t, marginRow(t, data["412"], "Kingdee", "claude-opus-4-8").FirstTier, "disabled for the model")
	assert.True(t, marginRow(t, data["413"], "Kingdee", "claude-opus-4-8").FirstTier, "carries the traffic while 412 is off")
	assert.Equal(t, 1, data["413"].Summary.FirstTierProblemRows, "cost 1 = sell 1")
}

func TestChannelListFirstTierMarginFilter(t *testing.T) {
	db := setupChannelMarginDB(t)
	setMarginPricing(t, `{"412":0.7,"500":0.7,"501":0.765,"700":1.055}`)
	addMarginAbilities(t, db, 412, "Kingdee · Flatkey · Anthropic", 0, []string{"Kingdee"}, "claude-sonnet-4-6")
	addMarginAbilities(t, db, 500, "Flatkey · OpenAI", 10, []string{"default"}, "gpt-4.1-mini")
	addMarginAbilities(t, db, 700, "OpenRouter · OpenAI", 0, []string{"default"}, "gpt-4.1-mini")
	addMarginAbilities(t, db, 501, "Flatkey · GLM", 0, []string{"default"}, "glm-5")
	addMarginAbilities(t, db, 600, "Tencent · GLM", 0, []string{"Vip User"}, "glm-5")

	assert.ElementsMatch(t, []int{412, 501, 600}, listChannelsWithMarginFilter(t, "first_tier", common.RoleRootUser),
		"first-tier loss (412), zero (501) and unregistered (600); the fallback loss (700) is left out")
	assert.ElementsMatch(t, []int{412, 501, 700}, listChannelsWithMarginFilter(t, "problem", common.RoleRootUser),
		"every loss or zero margin, fallbacks included")
	assert.ElementsMatch(t, []int{412, 500, 501, 600, 700}, listChannelsWithMarginFilter(t, "first_tier", common.RoleAdminUser),
		"ignored for an admin who is not root")
}

func TestTagChannelCountCountsEveryChannelOfTheTag(t *testing.T) {
	db := setupChannelMarginDB(t)
	kingdee, shared := "kingdee", "shared"
	for id, tag := range map[int]*string{586: &kingdee, 604: &kingdee, 607: &kingdee, 560: &shared, 1: nil} {
		status := common.ChannelStatusEnabled
		if id == 607 {
			status = common.ChannelStatusManuallyDisabled
		}
		require.NoError(t, db.Create(&model.Channel{Id: id, Name: fmt.Sprint(id), Status: status, Tag: tag}).Error)
	}
	count := func(tag string) (int, int64) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/channel/tag/count?tag="+tag, nil)
		GetTagChannelCount(c)
		var body struct {
			Data struct {
				Count int64 `json:"count"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &body))
		return w.Code, body.Data.Count
	}
	code, n := count("kingdee")
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, int64(3), n, "a disabled channel is overwritten by a tag edit too")
	code, _ = count("")
	assert.Equal(t, http.StatusBadRequest, code)
}
