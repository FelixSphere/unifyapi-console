/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package model

// UNIFYAPI-FORK: the routes the channel margin view and its daily check read.
// See service/unifyapi_channel_margin.go.

// ChannelMarginAbility is one abilities row with the name of its channel.
type ChannelMarginAbility struct {
	Ability
	ChannelName string `json:"channel_name"`
}

// ChannelMarginAbilities returns the abilities rows of the given channels,
// enabled or not, or of every channel when none are given. Disabled rows are
// returned too: a channel switched off still shows what it would earn.
func ChannelMarginAbilities(channelIds ...int) ([]ChannelMarginAbility, error) {
	var rows []ChannelMarginAbility
	query := DB.Table("abilities").
		Select("abilities.*, channels.name as channel_name").
		Joins("left join channels on abilities.channel_id = channels.id")
	if len(channelIds) > 0 {
		query = query.Where("abilities.channel_id IN ?", channelIds)
	}
	err := query.Scan(&rows).Error
	return rows, err
}
