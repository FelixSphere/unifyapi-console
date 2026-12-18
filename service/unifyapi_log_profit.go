/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

// UNIFYAPI-FORK: what one billed request earned or lost, written onto its
// consume log under other.admin_info.profit at settlement.
//
// It is written once, when the request settles, from the cost ratio in force
// then, so re-pricing a channel later does not rewrite history. It lives
// under admin_info, which model.formatUserLogs strips for every non-admin
// viewer, and controller.GetAllLogs strips it again for admins who are not
// root: upstream cost is root-only, as on the channel margin columns.
//
// The prices are the ones the channel margin view (unifyapi_channel_margin.go)
// compares, applied to this request's priced quantity:
//
//   - cost fraction of list: ChannelCostRatio of the channel that served the
//     request, resolved by ratio_setting.LookupChannelModelCost, so a channel
//     with no registered cost yields no profit at all rather than the 1.0
//     reconcile assumes.
//   - sell fraction of list: the group ratio the request was billed at, times
//     the global ModelDiscount that applyModelDiscounts bakes into model
//     ratios, prices and tiered expressions -- except under a negotiated
//     GroupModelDiscount, where the price helpers rebuild the price at list
//     and the contract ratio is the whole of it.
//
// So with Q the request's quantity priced at group ratio 1:
//
//	charged = Q x group ratio                 (what settlement computed)
//	list    = Q / model discount              (1 under a contract)
//	cost    = list x channel cost ratio
//	profit  = charged - cost
//
// Q is the gross charge divided by the group ratio, which is exact because the
// group ratio is the last multiplier in every price formula. A free group (ratio
// 0) cannot be divided out, so each path supplies Q priced at ratio 1 itself:
// such a request charges nothing and still costs what the channel charges us.

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/shopspring/decimal"

	"github.com/gin-gonic/gin"
)

type requestProfitInput struct {
	ChannelId int
	// ModelName is the name the request was priced and logged under.
	ModelName string
	// UserGroup decides whether a negotiated GroupModelDiscount priced the
	// request (relayInfo.UserGroup, as HandleGroupRatio reads it).
	UserGroup  string
	GroupRatio float64
	// GrossQuota is what settlement computed before a promotional charge is
	// zeroed out of logs.quota.
	GrossQuota int
	// ChargedQuota is the value written to logs.quota.
	ChargedQuota int
	Promotional  bool
	// QuotaAtGroupRatioOne prices the request at group ratio 1. Only called
	// for a free group, where GrossQuota cannot be divided by the ratio; nil
	// or ok=false there means the cost is unknown.
	QuotaAtGroupRatioOne func() (decimal.Decimal, bool)
}

// requestPriceBasis is the factor between a quantity priced at group ratio 1
// and the vendor's list price for it.
func requestPriceBasis(userGroup, modelName string) decimal.Decimal {
	if _, contract := ratio_setting.GetGroupModelDiscount(userGroup, modelName); contract {
		return decimal.NewFromInt(1)
	}
	return decimal.NewFromFloat(ratio_setting.GetModelDiscount(modelName))
}

// computeRequestProfit returns the admin_info.profit object, or ok=false when
// the cost is unknown: no cost registered for the serving channel, or no way
// to price a free request.
func computeRequestProfit(in requestProfitInput) (map[string]interface{}, bool) {
	costRatio, source, registered := ratio_setting.LookupChannelModelCost(in.ChannelId, in.ModelName)
	if !registered {
		return nil, false
	}

	var atOne decimal.Decimal
	switch {
	case in.GroupRatio > 0:
		atOne = decimal.NewFromInt(int64(in.GrossQuota)).Div(decimal.NewFromFloat(in.GroupRatio))
	case in.GroupRatio == 0 && in.QuotaAtGroupRatioOne != nil:
		var ok bool
		if atOne, ok = in.QuotaAtGroupRatioOne(); !ok {
			return nil, false
		}
	default:
		return nil, false
	}
	basis := requestPriceBasis(in.UserGroup, in.ModelName)
	cost := atOne.Div(basis).Mul(decimal.NewFromFloat(costRatio)).Round(0).IntPart()
	sell := decimal.NewFromFloat(in.GroupRatio).Mul(basis)

	profit := map[string]interface{}{
		"cost_quota":        cost,
		"charged_quota":     in.ChargedQuota,
		"profit_quota":      int64(in.ChargedQuota) - cost,
		"cost_ratio":        costRatio,
		"cost_ratio_source": source,
		"sell_ratio":        sell.Round(marginDisplayPlaces).InexactFloat64(),
	}
	if in.Promotional {
		profit["promotional"] = true
	}
	return profit, true
}

// attachRequestProfit writes other.admin_info.profit, creating admin_info if
// absent. A request whose cost is unknown gets nothing, so the log view shows
// "—" rather than a cost of 0 or a margin of 100%.
func attachRequestProfit(other map[string]interface{}, in requestProfitInput) {
	if other == nil {
		return
	}
	profit, ok := computeRequestProfit(in)
	if !ok {
		return
	}
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	if !ok || adminInfo == nil {
		adminInfo = map[string]interface{}{}
		other["admin_info"] = adminInfo
	}
	adminInfo["profit"] = profit
}

// textQuotaAtGroupRatioOne re-runs the text price at group ratio 1 for a free
// group. A copy of relayInfo carries the ratio so the request's own state,
// including the quota clamp marker, is untouched.
func textQuotaAtGroupRatioOne(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.Usage, tieredApplied bool, tiered *billingexpr.TieredResult) func() (decimal.Decimal, bool) {
	return func() (decimal.Decimal, bool) {
		atOne := *relayInfo
		atOne.QuotaClamp = nil
		atOne.PriceData.GroupRatioInfo.GroupRatio = 1
		summary := calculateTextQuotaSummary(ctx, &atOne, usage)
		if !tieredApplied {
			return decimal.NewFromInt(int64(summary.Quota)), true
		}
		// The tiered expression is run before the group ratio, and the tool
		// surcharge is added after it (composeTieredTextQuota). An expression
		// that failed and fell back to the pre-consumed quota has nothing to
		// price at ratio 1.
		if tiered == nil {
			return decimal.Zero, false
		}
		return decimal.NewFromFloat(tiered.ActualQuotaBeforeGroup).Add(summary.ToolCallSurchargeQuota), true
	}
}

// taskQuotaAtGroupRatioOne is the submit-time task price at group ratio 1:
// ModelPriceHelperPerCall's base with the adaptor's ratios applied as
// relay_task.go applies them.
func taskQuotaAtGroupRatioOne(info *relaycommon.RelayInfo) func() (decimal.Decimal, bool) {
	return func() (decimal.Decimal, bool) {
		pd := info.PriceData
		var base float64
		if pd.UsePrice {
			base = pd.ModelPrice * common.QuotaPerUnit
		} else {
			base = pd.ModelRatio / 2 * common.QuotaPerUnit
		}
		if !common.StringsContains(constant.TaskPricePatches, info.OriginModelName) {
			base = pd.ApplyOtherRatiosToFloat(base)
		}
		return decimal.NewFromFloat(base), true
	}
}

// attachTaskDeltaProfit prices the extra charge a task settles after it
// finishes, on the channel that ran it. A free group never reaches here: its
// actual quota is 0 and RecalculateTaskQuota returns before logging.
func attachTaskDeltaProfit(other map[string]interface{}, task *model.Task, grossDelta, chargedDelta int) {
	bc := task.PrivateData.BillingContext
	if bc == nil {
		return
	}
	userGroup := bc.UserGroup
	if userGroup == "" {
		userGroup = task.Group
	}
	attachRequestProfit(other, requestProfitInput{
		ChannelId:    task.ChannelId,
		ModelName:    taskModelName(task),
		UserGroup:    userGroup,
		GroupRatio:   bc.GroupRatio,
		GrossQuota:   grossDelta,
		ChargedQuota: chargedDelta,
		Promotional:  taskIsPromotional(task),
	})
}
