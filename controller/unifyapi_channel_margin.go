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
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: purchase price, selling price and margin per channel, under
// RootAuth (the route is registered with it, before this handler). Upstream
// cost is internal: it must never reach a non-root admin or a customer, so it
// is not embedded in the channel list, which AdminAuth serves.
// See service/unifyapi_channel_margin.go.

const maxChannelMarginIds = 1000

const (
	channelMarginFilterProblem   = "problem"
	channelMarginFilterFirstTier = "first_tier"
)

const ChannelMarginMonitorEnabledOptionKey = "ChannelMarginMonitorEnabled"

// channelMarginRoutes loads the abilities rows of the given channels (every
// channel when none) and the models disabled on their own. Rows of a group
// that is no longer in Group Pricing are left out: a removed pricing group
// leaves its rows behind, inert, because no user carries it any more
// (model/unifyapi_pricing_group_channel_access.go).
func channelMarginRoutes(channelIds ...int) ([]service.ChannelMarginRoute, map[int]map[string]bool, error) {
	abilities, err := model.ChannelMarginAbilities(channelIds...)
	if err != nil {
		return nil, nil, err
	}
	pricingGroups := ratio_setting.GetGroupRatioCopy()
	routes := make([]service.ChannelMarginRoute, 0, len(abilities))
	for _, ability := range abilities {
		if _, priced := pricingGroups[ability.Group]; !priced && !model.IsBYOKGroup(ability.Group) {
			continue
		}
		var priority int64
		if ability.Priority != nil {
			priority = *ability.Priority
		}
		routes = append(routes, service.ChannelMarginRoute{
			ChannelId:   ability.ChannelId,
			ChannelName: ability.ChannelName,
			Group:       ability.Group,
			Model:       ability.Model,
			Priority:    priority,
			Enabled:     ability.Enabled,
		})
	}
	disabled := make(map[int]map[string]bool)
	for channelId, rows := range model.ActiveChannelModelDisables(channelIds...) {
		set := make(map[string]bool, len(rows))
		for _, row := range rows {
			set[row.Model] = true
		}
		disabled[channelId] = set
	}
	return routes, disabled, nil
}

// GetChannelMargins serves GET /api/channel/margins?ids=1,2,3: per channel, a
// summary and the per model x group rows. A channel with no abilities rows is
// absent from the answer.
func GetChannelMargins(c *gin.Context) {
	ids := make([]int, 0)
	for _, part := range strings.Split(c.Query("ids"), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := strconv.Atoi(part)
		if err != nil || id <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "ids must be positive channel ids separated by commas"})
			return
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 || len(ids) > maxChannelMarginIds {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": fmt.Sprintf("give between 1 and %d channel ids", maxChannelMarginIds)})
		return
	}
	// Every channel's routes, because a route's tier depends on the others
	// that carry the same group x model.
	routes, disabled, err := channelMarginRoutes()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	firstTier := service.FirstTierChannelMarginRoutes(routes, disabled)
	wanted := make(map[int]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	shown := make([]service.ChannelMarginRoute, 0)
	for _, route := range routes {
		if wanted[route.ChannelId] {
			shown = append(shown, route)
		}
	}
	margins := service.BuildChannelMargins(shown, disabled, firstTier)
	data := make(map[string]*service.ChannelMargin, len(margins))
	for id, margin := range margins {
		data[strconv.Itoa(id)] = margin
	}
	common.ApiSuccess(c, data)
}

// channelMarginMonitorHandler is the daily margin check. Findings have the
// reconcile alerts' shape and go where those go: one warning log line each
// ("channel margin <severity> [...]") and the task row's result.
type channelMarginMonitorHandler struct{}

func (channelMarginMonitorHandler) Type() string { return model.SystemTaskTypeChannelMarginMonitor }

// Enabled defaults to on: it reads abilities and options only.
func (channelMarginMonitorHandler) Enabled() bool {
	common.OptionMapRWMutex.RLock()
	value, ok := common.OptionMap[ChannelMarginMonitorEnabledOptionKey]
	common.OptionMapRWMutex.RUnlock()
	return !ok || value == "" || value == "true"
}

func (channelMarginMonitorHandler) Interval() time.Duration { return 24 * time.Hour }

func (channelMarginMonitorHandler) NewPayload() any { return nil }

type channelMarginMonitorResult struct {
	service.ChannelMarginCheck
	CriticalAlerts int `json:"critical_alerts"`
	WarningAlerts  int `json:"warning_alerts"`
	InfoFindings   int `json:"info_findings"`
}

func (channelMarginMonitorHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	result, err := RunChannelMarginMonitor(ctx)
	if err != nil {
		logger.LogError(ctx, "channel margin monitor failed: "+err.Error())
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, result, err)
		return
	}
	finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusSucceeded, result, nil)
}

func RunChannelMarginMonitor(ctx context.Context) (*channelMarginMonitorResult, error) {
	routes, disabled, err := channelMarginRoutes()
	if err != nil {
		return nil, err
	}
	out := &channelMarginMonitorResult{ChannelMarginCheck: service.EvaluateChannelMarginRoutes(routes, disabled)}
	out.CriticalAlerts, out.WarningAlerts = service.CountBySeverity(out.Warnings)
	out.InfoFindings = len(out.Info)
	for _, alert := range out.Warnings {
		logger.LogWarn(ctx, fmt.Sprintf("channel margin %s [%s] %s: %s -- %s",
			alert.Severity, alert.Subject, alert.Kind, alert.Detail, alert.Action))
	}
	logger.LogInfo(ctx, fmt.Sprintf("channel margin monitor: %d group x model, %d first-tier routes, %d warning, %d fallback info",
		out.GroupModels, out.FirstTier, out.WarningAlerts, out.InfoFindings))
	return out, nil
}

// channelMarginProblemIds is, for "problem", every channel with at least one
// routable row that loses money or makes nothing; for "first_tier", every
// channel with a first-tier row that loses money, makes nothing or has no
// registered cost (zero includes margins under half a point, which the daily
// check does not warn about). Never nil, so an empty
// answer filters the list down to nothing rather than not at all.
func channelMarginProblemIds(filter string) ([]int, error) {
	routes, disabled, err := channelMarginRoutes()
	if err != nil {
		return nil, err
	}
	firstTier := service.FirstTierChannelMarginRoutes(routes, disabled)
	ids := make([]int, 0)
	for id, margin := range service.BuildChannelMargins(routes, disabled, firstTier) {
		s := margin.Summary
		if filter == channelMarginFilterFirstTier {
			if s.FirstTierProblemRows > 0 {
				ids = append(ids, id)
			}
			continue
		}
		if s.LossRows > 0 || s.ZeroRows > 0 {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	return ids, nil
}
