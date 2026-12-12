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
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
)

// retestAutoDisabledModels is the model-level half of automatic re-enabling:
// each model automatic disabling took off this channel is tested on it, and a
// model whose test succeeds is enabled again. It runs only where the channel
// test would re-enable a channel (AutomaticEnableChannelEnabled) and only on
// an enabled channel; a disabled channel's models wait until it is back.
// Returns how many models it enabled.
func retestAutoDisabledModels(ctx context.Context, channel *model.Channel, testUserID int) int {
	if !common.AutomaticEnableChannelEnabled || channel.Status != common.ChannelStatusEnabled {
		return 0
	}
	disabled := channel.AutoDisabledModels()
	if len(disabled) == 0 {
		return 0
	}
	names := make([]string, 0, len(disabled))
	for name := range disabled {
		names = append(names, name)
	}
	sort.Strings(names)

	enabled := 0
	for _, name := range names {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		if !channel.ServesModel(name) {
			// The operator removed the model; drop the stale record so it is
			// not disabled again if the model is added back.
			model.EnableChannelModel(channel.Id, name)
			continue
		}
		result := testChannel(ctx, channel, testUserID, name, "", shouldUseStreamForAutomaticChannelTest(channel))
		if result.localErr != nil || result.newAPIError != nil {
			continue
		}
		if service.EnableChannelModel(channel.Id, channel.Name, name) {
			enabled++
		}
	}
	return enabled
}

func enableAutoDisabledModelAfterTest(channel *model.Channel, testModel string) {
	testModel = strings.TrimSpace(testModel)
	if channel == nil || !channel.AutoDisabledModels()[testModel] {
		return
	}
	service.EnableChannelModel(channel.Id, channel.Name, testModel)
}
