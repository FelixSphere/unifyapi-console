/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: what one request asks of channel selection, kept on its
// context so the distributor's first selection and the relay's retries share
// it: the channels a retry must not go back to, and the channels the circuit
// breaker left out.

const channelSelectionContextKey = "unifyapi_channel_selection"

// ChannelSelectionOf returns the request's selection record, creating it on
// first use. Nil only without a context.
func ChannelSelectionOf(c *gin.Context) *model.ChannelSelection {
	if c == nil {
		return nil
	}
	if value, ok := c.Get(channelSelectionContextKey); ok {
		if selection, ok := value.(*model.ChannelSelection); ok {
			return selection
		}
	}
	selection := &model.ChannelSelection{}
	c.Set(channelSelectionContextKey, selection)
	return selection
}

// AvoidChannelsOnRetry keeps the request's later attempts off these channels.
func AvoidChannelsOnRetry(c *gin.Context, channelIds ...int) {
	selection := ChannelSelectionOf(c)
	if selection == nil {
		return
	}
	if selection.Avoid == nil {
		selection.Avoid = map[int]struct{}{}
	}
	for _, id := range channelIds {
		selection.Avoid[id] = struct{}{}
	}
}

// AdmitPreferredChannelBreaker is the breaker's answer for a channel that
// affinity, not selection, chose. A refusal is noted as a skipped channel.
func AdmitPreferredChannelBreaker(c *gin.Context, channelId int) bool {
	if model.AdmitChannelBreaker(channelId, false) {
		return true
	}
	if selection := ChannelSelectionOf(c); selection != nil {
		for _, id := range selection.BreakerSkipped {
			if id == channelId {
				return false
			}
		}
		selection.BreakerSkipped = append(selection.BreakerSkipped, channelId)
	}
	return false
}
