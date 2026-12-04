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

// admitSelectedChannelBreaker asks the breaker about a channel selection
// chose, and remembers a probe slot the request now holds.
func admitSelectedChannelBreaker(c *gin.Context, channelId int) bool {
	selection := ChannelSelectionOf(c)
	if selection == nil {
		return true
	}
	admitted, tookProbe := model.AdmitChannelBreakerProbe(channelId, selection.BreakerForced)
	if tookProbe {
		selection.ProbeSlots = append(selection.ProbeSlots, channelId)
	}
	return admitted
}

// BreakerProbeAttempted notes that the request attempted the channel, so the
// attempt's result, not the request's end, gives its probe slot back.
func BreakerProbeAttempted(c *gin.Context, channelId int) {
	selection := ChannelSelectionOf(c)
	if selection == nil {
		return
	}
	for i, id := range selection.ProbeSlots {
		if id == channelId {
			selection.ProbeSlots = append(selection.ProbeSlots[:i], selection.ProbeSlots[i+1:]...)
			return
		}
	}
}

// ReleaseUnusedBreakerProbes gives back the probe slots of channels the
// request was given but never attempted: it was refused first (surge limit,
// word filter, balance, a limit), or failed before the upstream call. Without
// this the half-open channel would be skipped by everyone until the slot
// timed out.
func ReleaseUnusedBreakerProbes(c *gin.Context) {
	if c == nil {
		return
	}
	value, ok := c.Get(channelSelectionContextKey)
	if !ok {
		return
	}
	selection, _ := value.(*model.ChannelSelection)
	if selection == nil {
		return
	}
	for _, id := range selection.ProbeSlots {
		model.ReleaseChannelBreakerProbe(id)
	}
	selection.ProbeSlots = nil
}

// AdmitPreferredChannelBreaker is the breaker's answer for a channel that
// affinity, not selection, chose. A refusal is noted as a skipped channel.
func AdmitPreferredChannelBreaker(c *gin.Context, channelId int) bool {
	admitted, tookProbe := model.AdmitChannelBreakerProbe(channelId, false)
	if selection := ChannelSelectionOf(c); selection != nil && tookProbe {
		selection.ProbeSlots = append(selection.ProbeSlots, channelId)
	}
	if admitted {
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
