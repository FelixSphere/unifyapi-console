/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Synthetic prices only. profitTestModel is not in the catalog, so it carries
// no model discount; glm-5 is, so it can.
const profitTestModel = "profit-test-model"

func setProfitPricing(t *testing.T, channelCost, modelDiscount, groupModelDiscount string) {
	t.Helper()
	prevCost := ratio_setting.ChannelCostRatio2JSONString()
	prevModelDiscount := ratio_setting.ModelDiscount2JSONString()
	prevGroupModelDiscount := ratio_setting.GroupModelDiscount2JSONString()
	require.NoError(t, ratio_setting.UpdateChannelCostRatioByJSONString(channelCost))
	require.NoError(t, ratio_setting.UpdateModelDiscountByJSONString(modelDiscount))
	require.NoError(t, ratio_setting.UpdateGroupModelDiscountByJSONString(groupModelDiscount))
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateChannelCostRatioByJSONString(prevCost))
		require.NoError(t, ratio_setting.UpdateModelDiscountByJSONString(prevModelDiscount))
		require.NoError(t, ratio_setting.UpdateGroupModelDiscountByJSONString(prevGroupModelDiscount))
	})
}

func profitOf(t *testing.T, other map[string]interface{}) map[string]interface{} {
	t.Helper()
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	require.True(t, ok, "admin_info is present")
	profit, ok := adminInfo["profit"].(map[string]interface{})
	require.True(t, ok, "admin_info.profit is present")
	return profit
}

func TestRequestProfitIsChargeMinusListTimesChannelCost(t *testing.T) {
	setProfitPricing(t, `{"301":0.5}`, `{}`, `{}`)
	other := map[string]interface{}{}

	attachRequestProfit(other, requestProfitInput{
		ChannelId: 301, ModelName: profitTestModel, GroupRatio: 0.75,
		GrossQuota: 750, ChargedQuota: 750,
	})

	profit := profitOf(t, other)
	// 750 at group ratio 0.75 is 1000 at list; the channel charges half of it.
	assert.EqualValues(t, 500, profit["cost_quota"])
	assert.EqualValues(t, 750, profit["charged_quota"])
	assert.EqualValues(t, 250, profit["profit_quota"])
	assert.EqualValues(t, 0.5, profit["cost_ratio"])
	assert.Equal(t, "channel", profit["cost_ratio_source"])
	assert.EqualValues(t, 0.75, profit["sell_ratio"])
	assert.NotContains(t, profit, "promotional")
}

// The global model discount is baked into the model ratio, so the priced
// quantity is below list by that discount and the cost must be taken on list.
func TestRequestProfitPricesCostOnListNotOnTheDiscountedRatio(t *testing.T) {
	setProfitPricing(t, `{"301":0.4}`, `{"glm-5":0.5}`, `{}`)
	other := map[string]interface{}{}

	attachRequestProfit(other, requestProfitInput{
		ChannelId: 301, ModelName: "glm-5", GroupRatio: 1,
		GrossQuota: 500, ChargedQuota: 500,
	})

	profit := profitOf(t, other)
	assert.EqualValues(t, 400, profit["cost_quota"], "1000 at list x 0.4")
	assert.EqualValues(t, 100, profit["profit_quota"])
	assert.EqualValues(t, 0.5, profit["sell_ratio"])
}

// A negotiated customer x model price replaces the model discount: the price
// helpers rebuild that request's price at list.
func TestRequestProfitUnderAContractIgnoresTheModelDiscount(t *testing.T) {
	setProfitPricing(t, `{"301":0.4}`, `{"glm-5":0.5}`, `{"contract-group":{"glm-5":0.75}}`)
	other := map[string]interface{}{}

	attachRequestProfit(other, requestProfitInput{
		ChannelId: 301, ModelName: "glm-5", UserGroup: "contract-group", GroupRatio: 0.75,
		GrossQuota: 750, ChargedQuota: 750,
	})

	profit := profitOf(t, other)
	assert.EqualValues(t, 400, profit["cost_quota"], "1000 at list x 0.4")
	assert.EqualValues(t, 350, profit["profit_quota"])
	assert.EqualValues(t, 0.75, profit["sell_ratio"])
}

// A free group charges nothing and still costs what the channel charges us.
// Its ratio cannot be divided out of the charge, so the path prices the
// request at ratio 1 itself.
func TestRequestProfitForAFreeGroupIsALoss(t *testing.T) {
	setProfitPricing(t, `{"301":0.5}`, `{}`, `{}`)
	other := map[string]interface{}{}

	attachRequestProfit(other, requestProfitInput{
		ChannelId: 301, ModelName: profitTestModel, GroupRatio: 0,
		GrossQuota: 0, ChargedQuota: 0,
		QuotaAtGroupRatioOne: func() (decimal.Decimal, bool) { return decimal.NewFromInt(1000), true },
	})

	profit := profitOf(t, other)
	assert.EqualValues(t, 500, profit["cost_quota"])
	assert.EqualValues(t, 0, profit["charged_quota"])
	assert.EqualValues(t, -500, profit["profit_quota"])
	assert.EqualValues(t, 0, profit["sell_ratio"])
}

func TestRequestProfitForAFreeGroupWithNoPriceIsUnknown(t *testing.T) {
	setProfitPricing(t, `{"301":0.5}`, `{}`, `{}`)
	for name, atOne := range map[string]func() (decimal.Decimal, bool){
		"no pricer":       nil,
		"pricer declines": func() (decimal.Decimal, bool) { return decimal.Zero, false },
	} {
		t.Run(name, func(t *testing.T) {
			other := map[string]interface{}{}
			attachRequestProfit(other, requestProfitInput{
				ChannelId: 301, ModelName: profitTestModel, GroupRatio: 0,
				QuotaAtGroupRatioOne: atOne,
			})
			assert.NotContains(t, other, "admin_info", "unknown, never a cost of 0")
		})
	}
}

// No registered cost means unknown: no profit at all, not cost 0 and not the
// 1.0 that reconcile assumes.
func TestRequestProfitWithoutARegisteredCostIsNotWritten(t *testing.T) {
	setProfitPricing(t, `{"999":0.5}`, `{}`, `{}`)
	other := map[string]interface{}{"admin_info": map[string]interface{}{"use_channel": []string{"301"}}}

	attachRequestProfit(other, requestProfitInput{
		ChannelId: 301, ModelName: profitTestModel, GroupRatio: 1,
		GrossQuota: 1000, ChargedQuota: 1000,
	})

	adminInfo := other["admin_info"].(map[string]interface{})
	assert.NotContains(t, adminInfo, "profit")
	assert.Contains(t, adminInfo, "use_channel", "the rest of admin_info is untouched")
}

func TestRequestProfitUsesTheModelsOwnCostOnAChannel(t *testing.T) {
	setProfitPricing(t, `{"301":0.5,"301:`+profitTestModel+`":0.25}`, `{}`, `{}`)
	other := map[string]interface{}{}

	attachRequestProfit(other, requestProfitInput{
		ChannelId: 301, ModelName: profitTestModel, GroupRatio: 1,
		GrossQuota: 1000, ChargedQuota: 1000,
	})

	profit := profitOf(t, other)
	assert.EqualValues(t, 250, profit["cost_quota"])
	assert.Equal(t, "model", profit["cost_ratio_source"])
}

// A promotional request's logs.quota is 0: the customer paid no cash for it.
func TestRequestProfitOfAPromotionalRequestCountsNoCash(t *testing.T) {
	setProfitPricing(t, `{"301":0.5}`, `{}`, `{}`)
	other := map[string]interface{}{}

	attachRequestProfit(other, requestProfitInput{
		ChannelId: 301, ModelName: profitTestModel, GroupRatio: 1,
		GrossQuota: 1000, ChargedQuota: 0, Promotional: true,
	})

	profit := profitOf(t, other)
	assert.EqualValues(t, 500, profit["cost_quota"])
	assert.EqualValues(t, -500, profit["profit_quota"])
	assert.Equal(t, true, profit["promotional"])
}

// --- settlement paths, against a database ---

func consumeLogProfit(t *testing.T, row model.Log) (map[string]interface{}, bool) {
	t.Helper()
	other, err := common.StrToMap(row.Other)
	require.NoError(t, err)
	adminInfo, _ := other["admin_info"].(map[string]interface{})
	profit, ok := adminInfo["profit"].(map[string]interface{})
	return profit, ok
}

func settleTextRequest(t *testing.T, f *settlementFixture, requestId string, groupRatio float64, servedBy func(ctx *gin.Context, info *relaycommon.RelayInfo)) model.Log {
	t.Helper()
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	ctx.Set(common.RequestIdKey, requestId)
	ctx.Set("username", "settle")

	relayInfo := &relaycommon.RelayInfo{
		UserId:                  f.userId,
		TokenId:                 f.tokenId,
		TokenKey:                f.tokenKey,
		RequestId:               requestId,
		RelayFormat:             types.RelayFormatOpenAI,
		FinalRequestRelayFormat: types.RelayFormatOpenAI,
		OriginModelName:         profitTestModel,
		StartTime:               time.Now(),
		ChannelMeta:             &relaycommon.ChannelMeta{ChannelId: 199},
		PriceData: hosttypes.PriceData{
			ModelRatio:      1,
			CompletionRatio: 1,
			GroupRatioInfo:  hosttypes.GroupRatioInfo{GroupRatio: groupRatio},
		},
	}
	require.Nil(t, PreConsumeBilling(ctx, 0, relayInfo))
	if servedBy != nil {
		servedBy(ctx, relayInfo)
	}
	PostTextConsumeQuota(ctx, relayInfo, &dto.Usage{
		PromptTokens:     settlementPrompt,
		CompletionTokens: settlementCompletion,
		TotalTokens:      settlementPrompt + settlementCompletion,
	}, nil)

	logs := f.consumeLogs(t, requestId)
	require.Len(t, logs, 1)
	return logs[0]
}

// The cost is the channel that answered, not the one tried first: a retry
// re-initialises the channel meta from the newly selected channel, and that
// is the channel the row is logged under.
func TestTextSettlementCostsTheChannelThatServedAfterFailover(t *testing.T) {
	f := setupSettlementDB(t)
	setProfitPricing(t, `{"301":0.5,"302":1.5}`, `{}`, `{}`)

	row := settleTextRequest(t, f, "profit-failover", 1, func(ctx *gin.Context, info *relaycommon.RelayInfo) {
		common.SetContextKey(ctx, constant.ContextKeyChannelId, 301)
		info.InitChannelMeta(ctx)
		// 301 failed; the retry loop selects 302 and the handler re-inits.
		common.SetContextKey(ctx, constant.ContextKeyChannelId, 302)
		info.InitChannelMeta(ctx)
	})

	assert.Equal(t, 302, row.ChannelId)
	profit, ok := consumeLogProfit(t, row)
	require.True(t, ok)
	assert.EqualValues(t, 1.5, profit["cost_ratio"], "302's cost, not 301's")
	assert.EqualValues(t, settlementCharge, profit["charged_quota"])
	assert.EqualValues(t, settlementCharge*3/2, profit["cost_quota"])
	assert.EqualValues(t, settlementCharge-settlementCharge*3/2, profit["profit_quota"], "above-list cost is a loss")
	assert.Equal(t, settlementCharge, row.Quota, "the charge itself is unchanged")
}

func TestTextSettlementOfAFreeGroupRecordsTheLoss(t *testing.T) {
	f := setupSettlementDB(t)
	setProfitPricing(t, `{"199":0.5}`, `{}`, `{}`)

	row := settleTextRequest(t, f, "profit-free", 0, nil)

	assert.Zero(t, row.Quota)
	profit, ok := consumeLogProfit(t, row)
	require.True(t, ok)
	assert.EqualValues(t, 0, profit["charged_quota"])
	assert.EqualValues(t, settlementCharge/2, profit["cost_quota"])
	assert.EqualValues(t, -settlementCharge/2, profit["profit_quota"])
}

func TestTextSettlementOnAChannelWithNoCostWritesNoProfit(t *testing.T) {
	f := setupSettlementDB(t)
	setProfitPricing(t, `{"301":0.5}`, `{}`, `{}`)

	row := settleTextRequest(t, f, "profit-unknown", 1, nil)

	_, ok := consumeLogProfit(t, row)
	assert.False(t, ok, "channel 199 has no registered cost")
	assert.Equal(t, settlementCharge, row.Quota)
}

func submitTask(t *testing.T, f *settlementFixture, requestId string, priceData hosttypes.PriceData) model.Log {
	t.Helper()
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/video/generations", nil)
	ctx.Set(common.RequestIdKey, requestId)
	info := &relaycommon.RelayInfo{
		UserId:          f.userId,
		TokenId:         f.tokenId,
		OriginModelName: profitTestModel,
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: 303},
		PriceData:       priceData,
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{Action: "generate"},
	}
	LogTaskConsumption(ctx, info)
	logs := f.consumeLogs(t, requestId)
	require.Len(t, logs, 1)
	return logs[0]
}

func TestTaskSubmitRecordsProfitPerCall(t *testing.T) {
	f := setupSettlementDB(t)
	setProfitPricing(t, `{"303":0.5}`, `{}`, `{}`)

	// A per-call price of 1000 quota at list, billed at group ratio 0.75.
	row := submitTask(t, f, "profit-task", hosttypes.PriceData{
		UsePrice: true, ModelPrice: 1000 / common.QuotaPerUnit, Quota: 750,
		GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 0.75},
	})

	assert.Equal(t, 750, row.Quota)
	profit, ok := consumeLogProfit(t, row)
	require.True(t, ok)
	assert.EqualValues(t, 500, profit["cost_quota"])
	assert.EqualValues(t, 250, profit["profit_quota"])
}

func TestTaskSubmitOfAFreeGroupPricesTheCallWithItsRatios(t *testing.T) {
	f := setupSettlementDB(t)
	setProfitPricing(t, `{"303":0.5}`, `{}`, `{}`)
	priceData := hosttypes.PriceData{
		UsePrice: true, ModelPrice: 1000 / common.QuotaPerUnit, Quota: 0, FreeModel: true,
		GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 0},
	}
	priceData.AddOtherRatio("seconds", 4)

	row := submitTask(t, f, "profit-task-free", priceData)

	assert.Zero(t, row.Quota)
	profit, ok := consumeLogProfit(t, row)
	require.True(t, ok)
	assert.EqualValues(t, 2000, profit["cost_quota"], "1000 x 4 seconds at list x 0.5")
	assert.EqualValues(t, -2000, profit["profit_quota"])
}

func TestTaskExtraChargeAfterCompletionRecordsItsProfit(t *testing.T) {
	truncate(t)
	setProfitPricing(t, `{"304":0.5}`, `{}`, `{}`)
	const userID, tokenID, channelID = 31, 31, 304
	seedUser(t, userID, 10000)
	seedToken(t, tokenID, userID, "sk-profit-delta", 5000)
	seedChannel(t, channelID)
	task := makeTask(userID, channelID, 750, tokenID, BillingSourceWallet, 0)
	task.PrivateData.BillingContext.GroupRatio = 0.75
	task.PrivateData.BillingContext.OriginModelName = profitTestModel

	RecalculateTaskQuota(context.Background(), task, 1500, "adaptor adjustment")

	row := getLastLog(t)
	require.NotNil(t, row)
	require.Equal(t, model.LogTypeConsume, row.Type)
	profit, ok := consumeLogProfit(t, *row)
	require.True(t, ok)
	assert.EqualValues(t, 750, profit["charged_quota"])
	assert.EqualValues(t, 500, profit["cost_quota"])
	assert.EqualValues(t, 250, profit["profit_quota"])

	RecalculateTaskQuota(context.Background(), task, 750, "adaptor adjustment")
	refund := getLastLog(t)
	require.Equal(t, model.LogTypeRefund, refund.Type)
	_, ok = consumeLogProfit(t, *refund)
	assert.False(t, ok, "a refund row carries no profit")
}

// A tiered expression is priced before the group ratio, so ratio 1 is its own
// before-group result; one that failed and fell back has nothing to price.
func TestTextQuotaAtGroupRatioOneForATieredExpression(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{
		OriginModelName: profitTestModel,
		StartTime:       time.Now(),
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: 301},
		PriceData: hosttypes.PriceData{
			ModelRatio: 1, CompletionRatio: 1,
			GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 0},
		},
	}
	usage := &dto.Usage{PromptTokens: 10, CompletionTokens: 10, TotalTokens: 20}

	atOne, ok := textQuotaAtGroupRatioOne(ctx, info, usage, true, &billingexpr.TieredResult{ActualQuotaBeforeGroup: 1234.5})()
	require.True(t, ok)
	assert.Equal(t, "1234.5", atOne.String())

	_, ok = textQuotaAtGroupRatioOne(ctx, info, usage, true, nil)()
	assert.False(t, ok)

	atOne, ok = textQuotaAtGroupRatioOne(ctx, info, usage, false, nil)()
	require.True(t, ok)
	assert.Equal(t, "20", atOne.String(), "the plain price at ratio 1")
	assert.EqualValues(t, 0, info.PriceData.GroupRatioInfo.GroupRatio, "the request's own ratio is untouched")
}
