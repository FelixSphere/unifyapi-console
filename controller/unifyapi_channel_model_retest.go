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
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Context keys through which the channel test asks processChannelError to
// disable inline and reports what it disabled.
const (
	channelTestDisablesInline = "unifyapi_channel_test_disables_inline"
	channelTestDisableOutcome = "unifyapi_channel_test_disable_outcome"
)

// channelTestDisabledChannel runs disable (processChannelError) inline and
// says whether it disabled the channel itself. A model taken off a
// multi-model channel is not a channel disable and is not counted as one.
func channelTestDisabledChannel(c *gin.Context, disable func()) bool {
	if c == nil {
		disable()
		return true
	}
	c.Set(channelTestDisablesInline, true)
	disable()
	outcome, _ := c.Get(channelTestDisableOutcome)
	return outcome == service.DisableOutcomeChannel
}

func channelTestedModel(c *gin.Context) string {
	if c == nil {
		return ""
	}
	return strings.TrimSpace(c.GetString("original_model"))
}

// retestAutoDisabledModels is the model-level half of automatic re-enabling:
// each model disabled alone on this channel is tested on it, and one whose
// test succeeds is enabled before its expiry. It runs only where the channel
// test would re-enable a channel (AutomaticEnableChannelEnabled) and only on
// an enabled channel. A model the test cannot exercise (video, task and some
// image or rerank models) is left to its expiry. The model the channel test
// has just run is not run twice: its result is reused. Returns how many
// models it enabled.
func retestAutoDisabledModels(ctx context.Context, channel *model.Channel, testUserID int, testedModel string, testedOK bool) int {
	if !common.AutomaticEnableChannelEnabled || channel.Status != common.ChannelStatusEnabled {
		return 0
	}
	records := model.ActiveChannelModelDisables(channel.Id)[channel.Id]
	enabled := 0
	for _, record := range records {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		ok := testedOK
		if record.Model != testedModel {
			result := testChannel(ctx, channel, testUserID, record.Model, "", shouldUseStreamForAutomaticChannelTest(channel))
			ok = result.localErr == nil && result.newAPIError == nil
		}
		if ok && service.EnableChannelModel(channel.Id, channel.Name, record.Model) {
			enabled++
		}
	}
	return enabled
}

func enableAutoDisabledModelAfterTest(channel *model.Channel, testModel string) {
	testModel = strings.TrimSpace(testModel)
	if channel == nil || !model.ActiveDisabledModels(channel.Id)[testModel] {
		return
	}
	if service.EnableChannelModel(channel.Id, channel.Name, testModel) {
		model.InitChannelCache()
	}
}

// EnableChannelModel is the operator's manual re-enable of one model
// disabled alone on a channel: POST /api/channel/:id/models/enable
// {"model": "..."}.
func EnableChannelModel(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	var req struct {
		Model string `json:"model"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Model) == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	channel, err := model.GetChannelById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	changed := service.EnableChannelModel(channel.Id, channel.Name, req.Model)
	if changed {
		model.InitChannelCache()
	}
	recordManageAudit(c, "channel.model_enable", map[string]interface{}{
		"id":      id,
		"model":   req.Model,
		"changed": changed,
	})
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": changed})
}

func fillAutoDisabledModels(channels []*model.Channel) {
	if len(channels) == 0 {
		return
	}
	ids := make([]int, 0, len(channels))
	for _, channel := range channels {
		ids = append(ids, channel.Id)
	}
	records := model.ActiveChannelModelDisables(ids...)
	for _, channel := range channels {
		channel.AutoDisabledModels = records[channel.Id]
	}
}
