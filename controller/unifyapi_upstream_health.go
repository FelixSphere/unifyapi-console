/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: the Upstream health page. Registered under RootAuth: it names
// every supplier we buy from, their hosts and how they are doing, which is
// ours alone. Reads only channel_health_buckets.

func upstreamHealthHours(c *gin.Context) (int, bool) {
	raw := c.DefaultQuery("hours", "24")
	hours, err := strconv.Atoi(raw)
	if err != nil || !slices.Contains(service.UpstreamHealthHours, hours) {
		common.ApiErrorMsg(c, fmt.Sprintf("hours must be one of %v", service.UpstreamHealthHours))
		return 0, false
	}
	return hours, true
}

func GetUpstreamHealthSummary(c *gin.Context) {
	hours, ok := upstreamHealthHours(c)
	if !ok {
		return
	}
	summary, err := service.BuildUpstreamHealthSummary(hours, time.Now())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, summary)
}

func GetUpstreamHealthSeries(c *gin.Context) {
	hours, ok := upstreamHealthHours(c)
	if !ok {
		return
	}
	channelId, err := strconv.Atoi(c.Query("channel_id"))
	if err != nil || channelId <= 0 {
		common.ApiErrorMsg(c, "channel_id is required")
		return
	}
	series, err := service.BuildUpstreamHealthSeries(channelId, hours, time.Now())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, series)
}

func GetUpstreamHealthAlerts(c *gin.Context) {
	channels, err := model.ListHealthChannels()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	report, err := service.BuildUpstreamHealthAlerts(time.Now(), channels)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, report)
}
