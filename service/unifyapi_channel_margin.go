/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

// UNIFYAPI-FORK: what each channel earns, as fractions of the official list
// price (operator request 2026-12-12). Read-only: nothing here is consulted by
// billing or routing.
//
// A channel is one customer x supplier x model vendor, so per channel and per
// model the two prices are:
//
//   - cost: ChannelCostRatio, resolved as reconcile resolves it
//     (ratio_setting.LookupChannelModelCost, the same keys and order as
//     GetChannelModelCostRatio). Missing is reported as missing, never as the
//     1.0 reconcile assumes.
//   - sell: per group the abilities row routes for, what billing multiplies
//     the official list price by for a login in that group: the negotiated
//     GroupModelDiscount when there is one (it replaces everything else),
//     else the group ratio (GroupGroupRatio first) times the global
//     ModelDiscount that applyModelDiscounts bakes into the model ratio.
//
// Margin is sell - cost, computed exactly in decimals; values are rounded only
// when they are handed out.

import (
	"fmt"
	"sort"

	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/shopspring/decimal"
)

const (
	MarginStatusLoss         = "loss"
	MarginStatusZero         = "zero"
	MarginStatusUnregistered = "unregistered"
	MarginStatusOK           = "ok"

	SellSourceGroupModelDiscount = "group_model_discount"
	SellSourceGroupGroupRatio    = "group_group_ratio"
	SellSourceGroupRatio         = "group_ratio"

	// AlertInfo is a finding listed for context only. It is never counted
	// with critical and warning findings.
	AlertInfo AlertSeverity = "info"
)

// marginZeroBand: a margin below half a point of list price is "making
// nothing". A negative margin is a loss however small.
var marginZeroBand = decimal.RequireFromString("0.005")

const marginDisplayPlaces = 6

// ChannelMarginRoute is one abilities row: a channel serving a model to a group.
type ChannelMarginRoute struct {
	ChannelId   int
	ChannelName string
	Group       string
	Model       string
	Priority    int64
	Enabled     bool
}

type ChannelMarginRow struct {
	Group          string   `json:"group"`
	Model          string   `json:"model"`
	Cost           *float64 `json:"cost"`
	CostRegistered bool     `json:"cost_registered"`
	CostSource     string   `json:"cost_source,omitempty"`
	Sell           float64  `json:"sell"`
	SellSource     string   `json:"sell_source"`
	Margin         *float64 `json:"margin"`
	MarginPct      *float64 `json:"margin_pct"`
	Status         string   `json:"status"`
	Enabled        bool     `json:"enabled"`
	ModelDisabled  bool     `json:"model_disabled"`
	Priority       int64    `json:"priority"`
	// FirstTier: this row is in the highest priority tier that can carry its
	// group x model, so it takes the traffic while it works. The other rows
	// are fallbacks, tried only after it fails.
	FirstTier bool `json:"first_tier"`
}

// ChannelMarginSummary covers the rows that can route, i.e. every row but the
// models disabled on their own (a disabled channel's rows are still counted,
// so a switched-off channel still shows what it would earn).
type ChannelMarginSummary struct {
	Rows             int      `json:"rows"`
	CostMin          *float64 `json:"cost_min"`
	CostMax          *float64 `json:"cost_max"`
	UnregisteredRows int      `json:"unregistered_rows"`
	SellMin          *float64 `json:"sell_min"`
	SellMax          *float64 `json:"sell_max"`
	WorstMargin      *float64 `json:"worst_margin"`
	WorstMarginPct   *float64 `json:"worst_margin_pct"`
	LossRows         int      `json:"loss_rows"`
	ZeroRows         int      `json:"zero_rows"`
	DisabledRows     int      `json:"disabled_model_rows"`
	Status           string   `json:"status"`
	// FirstTierProblemRows: first-tier rows at a loss, at zero margin or
	// with no registered cost. "Zero" includes margins under half a point,
	// which the daily check does not warn about (it flags margin <= 0).
	FirstTierProblemRows int `json:"first_tier_problem_rows"`
}

type ChannelMargin struct {
	ChannelId int                  `json:"channel_id"`
	Summary   ChannelMarginSummary `json:"summary"`
	Rows      []ChannelMarginRow   `json:"rows"`
}

// CustomerListFraction is what a login in group pays for model, as a fraction
// of the official list price, and which setting decided it. The group ratio
// part is CustomerGroupRatio, the helper the vendor-key discount badge uses
// and TestVendorBadgeEqualsTheLoggedGroupRatio pins to billing.
func CustomerListFraction(group, model string) (decimal.Decimal, string) {
	ratio := decimal.NewFromFloat(CustomerGroupRatio(group, group, model))
	if _, negotiated := ratio_setting.GetGroupModelDiscount(group, model); negotiated {
		return ratio, SellSourceGroupModelDiscount
	}
	source := SellSourceGroupRatio
	if _, special := ratio_setting.GetGroupGroupRatio(group, group); special {
		source = SellSourceGroupGroupRatio
	}
	return ratio.Mul(decimal.NewFromFloat(ratio_setting.GetModelDiscount(model))), source
}

type marginFigures struct {
	cost       decimal.Decimal
	registered bool
	costSource string
	sell       decimal.Decimal
	sellSource string
	margin     decimal.Decimal
	status     string
}

func evaluateMargin(channelId int, group, model string) marginFigures {
	f := marginFigures{}
	f.sell, f.sellSource = CustomerListFraction(group, model)
	ratio, source, ok := ratio_setting.LookupChannelModelCost(channelId, model)
	if !ok {
		f.status = MarginStatusUnregistered
		return f
	}
	f.cost, f.costSource, f.registered = decimal.NewFromFloat(ratio), source, true
	f.margin = f.sell.Sub(f.cost)
	switch {
	case f.margin.IsNegative():
		f.status = MarginStatusLoss
	case f.margin.LessThan(marginZeroBand):
		f.status = MarginStatusZero
	default:
		f.status = MarginStatusOK
	}
	return f
}

func roundedFloat(d decimal.Decimal) float64 {
	v, _ := d.Round(marginDisplayPlaces).Float64()
	return v
}

func roundedPtr(d decimal.Decimal) *float64 {
	v := roundedFloat(d)
	return &v
}

// marginPct is margin / sell, nil when nothing is sold (a free group).
func marginPct(margin, sell decimal.Decimal) *float64 {
	if sell.IsZero() {
		return nil
	}
	return roundedPtr(margin.DivRound(sell, marginDisplayPlaces+2))
}

var marginStatusRank = map[string]int{
	MarginStatusLoss:         3,
	MarginStatusZero:         2,
	MarginStatusUnregistered: 1,
	MarginStatusOK:           0,
}

// BuildChannelMargins computes every route's figures and a summary per
// channel. disabled is channel -> models disabled on their own (#339).
func BuildChannelMargins(routes []ChannelMarginRoute, disabled map[int]map[string]bool, firstTier map[ChannelMarginRouteKey]bool) map[int]*ChannelMargin {
	out := make(map[int]*ChannelMargin)
	type bounds struct {
		costMin, costMax, sellMin, sellMax, worst decimal.Decimal
		haveCost, haveSell, haveWorst             bool
		worstSell                                 decimal.Decimal
	}
	acc := make(map[int]*bounds)
	for _, route := range routes {
		cm, ok := out[route.ChannelId]
		if !ok {
			cm = &ChannelMargin{ChannelId: route.ChannelId, Rows: []ChannelMarginRow{}}
			out[route.ChannelId] = cm
			acc[route.ChannelId] = &bounds{}
		}
		f := evaluateMargin(route.ChannelId, route.Group, route.Model)
		row := ChannelMarginRow{
			Group:          route.Group,
			Model:          route.Model,
			CostRegistered: f.registered,
			CostSource:     f.costSource,
			Sell:           roundedFloat(f.sell),
			SellSource:     f.sellSource,
			Status:         f.status,
			Enabled:        route.Enabled,
			ModelDisabled:  disabled[route.ChannelId][route.Model],
			Priority:       route.Priority,
			FirstTier:      firstTier[route.Key()],
		}
		if f.registered {
			row.Cost = roundedPtr(f.cost)
			row.Margin = roundedPtr(f.margin)
			row.MarginPct = marginPct(f.margin, f.sell)
		}
		cm.Rows = append(cm.Rows, row)

		s := &cm.Summary
		if row.ModelDisabled {
			s.DisabledRows++
			continue
		}
		b := acc[route.ChannelId]
		s.Rows++
		if !b.haveSell || f.sell.LessThan(b.sellMin) {
			b.sellMin = f.sell
		}
		if !b.haveSell || f.sell.GreaterThan(b.sellMax) {
			b.sellMax = f.sell
		}
		b.haveSell = true
		if row.FirstTier && f.status != MarginStatusOK {
			s.FirstTierProblemRows++
		}
		if marginStatusRank[f.status] > marginStatusRank[s.Status] || s.Status == "" {
			s.Status = f.status
		}
		if !f.registered {
			s.UnregisteredRows++
			continue
		}
		if !b.haveCost || f.cost.LessThan(b.costMin) {
			b.costMin = f.cost
		}
		if !b.haveCost || f.cost.GreaterThan(b.costMax) {
			b.costMax = f.cost
		}
		b.haveCost = true
		if !b.haveWorst || f.margin.LessThan(b.worst) {
			b.worst, b.worstSell, b.haveWorst = f.margin, f.sell, true
		}
		switch f.status {
		case MarginStatusLoss:
			s.LossRows++
		case MarginStatusZero:
			s.ZeroRows++
		}
	}
	for id, cm := range out {
		b := acc[id]
		s := &cm.Summary
		if b.haveSell {
			s.SellMin, s.SellMax = roundedPtr(b.sellMin), roundedPtr(b.sellMax)
		}
		if b.haveCost {
			s.CostMin, s.CostMax = roundedPtr(b.costMin), roundedPtr(b.costMax)
		}
		if b.haveWorst {
			s.WorstMargin = roundedPtr(b.worst)
			s.WorstMarginPct = marginPct(b.worst, b.worstSell)
		}
		sort.Slice(cm.Rows, func(i, j int) bool {
			if cm.Rows[i].Model != cm.Rows[j].Model {
				return cm.Rows[i].Model < cm.Rows[j].Model
			}
			return cm.Rows[i].Group < cm.Rows[j].Group
		})
	}
	return out
}

// ChannelMarginCheck is the daily check's findings: warnings for the routes
// that actually carry a group x model's traffic, info for fallback tiers.
type ChannelMarginCheck struct {
	GroupModels int              `json:"group_models"`
	FirstTier   int              `json:"first_tier_routes"`
	Warnings    []ReconcileAlert `json:"alerts"`
	Info        []ReconcileAlert `json:"info"`
}

// ChannelMarginRouteKey names one abilities row.
type ChannelMarginRouteKey struct {
	ChannelId int
	Group     string
	Model     string
}

func (r ChannelMarginRoute) Key() ChannelMarginRouteKey {
	return ChannelMarginRouteKey{r.ChannelId, r.Group, r.Model}
}

type channelMarginTiers struct {
	groupModels int
	// ordered: every routable route, by group, model, then priority
	// descending; firstTier marks those in the highest tier of their group x
	// model.
	ordered   []ChannelMarginRoute
	firstTier map[ChannelMarginRouteKey]bool
}

// channelMarginTierOf takes, for every group x model, the routes that can
// carry it (abilities row enabled, model not disabled on its own) and marks
// the highest priority tier, the one selection uses while it has any channel.
// Lower tiers are only tried after the first fails.
func channelMarginTierOf(routes []ChannelMarginRoute, disabled map[int]map[string]bool) channelMarginTiers {
	type key struct{ group, model string }
	byKey := make(map[key][]ChannelMarginRoute)
	for _, route := range routes {
		if !route.Enabled || disabled[route.ChannelId][route.Model] {
			continue
		}
		k := key{route.Group, route.Model}
		byKey[k] = append(byKey[k], route)
	}
	keys := make([]key, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].group != keys[j].group {
			return keys[i].group < keys[j].group
		}
		return keys[i].model < keys[j].model
	})
	out := channelMarginTiers{groupModels: len(keys), firstTier: make(map[ChannelMarginRouteKey]bool)}
	for _, k := range keys {
		group := byKey[k]
		sort.Slice(group, func(i, j int) bool {
			if group[i].Priority != group[j].Priority {
				return group[i].Priority > group[j].Priority
			}
			return group[i].ChannelId < group[j].ChannelId
		})
		top := group[0].Priority
		for _, route := range group {
			if route.Priority == top {
				out.firstTier[route.Key()] = true
			}
			out.ordered = append(out.ordered, route)
		}
	}
	return out
}

// FirstTierChannelMarginRoutes is the set of routes in the highest priority
// tier of their group x model. It needs every channel's routes, not only the
// ones being shown: a route is first tier only relative to its competitors.
func FirstTierChannelMarginRoutes(routes []ChannelMarginRoute, disabled map[int]map[string]bool) map[ChannelMarginRouteKey]bool {
	return channelMarginTierOf(routes, disabled).firstTier
}

// EvaluateChannelMarginRoutes checks every routable route for cost >= sell or
// no registered cost: a first-tier finding is a warning, a fallback tier's is
// info, because fallbacks are expected to cost more.
func EvaluateChannelMarginRoutes(routes []ChannelMarginRoute, disabled map[int]map[string]bool) ChannelMarginCheck {
	tiers := channelMarginTierOf(routes, disabled)
	check := ChannelMarginCheck{GroupModels: tiers.groupModels, Warnings: []ReconcileAlert{}, Info: []ReconcileAlert{}}
	for _, route := range tiers.ordered {
		firstTier := tiers.firstTier[route.Key()]
		if firstTier {
			check.FirstTier++
		}
		alert, problem := channelMarginFinding(route, firstTier)
		if !problem {
			continue
		}
		if firstTier {
			check.Warnings = append(check.Warnings, alert)
		} else {
			check.Info = append(check.Info, alert)
		}
	}
	return check
}

func channelMarginFinding(route ChannelMarginRoute, firstTier bool) (ReconcileAlert, bool) {
	f := evaluateMargin(route.ChannelId, route.Group, route.Model)
	tier := "first priority tier"
	severity := AlertWarning
	if !firstTier {
		tier = fmt.Sprintf("fallback tier (priority %d)", route.Priority)
		severity = AlertInfo
	}
	alert := ReconcileAlert{
		Severity: severity,
		Subject:  fmt.Sprintf("%s x %s via channel #%d %s", route.Group, route.Model, route.ChannelId, route.ChannelName),
	}
	switch {
	case !f.registered:
		alert.Kind = "channel_cost_unregistered"
		alert.Detail = fmt.Sprintf("%s: no ChannelCostRatio registered; sell %s of list",
			tier, f.sell.Round(4).String())
		alert.Action = fmt.Sprintf("register the supplier's rate under %q or %q in ChannelCostRatio",
			fmt.Sprint(route.ChannelId), ratio_setting.ChannelModelCostRatioKey(route.ChannelId, route.Model))
		return alert, true
	case !f.margin.IsPositive():
		alert.Kind = "channel_cost_at_or_above_sell"
		alert.Detail = fmt.Sprintf("%s: cost %s >= sell %s of list (margin %s)",
			tier, f.cost.Round(4).String(), f.sell.Round(4).String(), f.margin.Round(4).String())
		alert.Action = "route this group x model to a cheaper supplier first, or correct the cost or the customer's discount"
		alert.MarginPct = 0
		if pct := marginPct(f.margin, f.sell); pct != nil {
			alert.MarginPct = *pct * 100
		}
		return alert, true
	}
	return alert, false
}
