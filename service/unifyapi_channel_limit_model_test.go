/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A retry can rename the model (-nothinking, -openai-compact). The retry must
// still be counted, admitted and refused in the window of the model's entry,
// not fall back to the merged channel's empty channel-wide limit.
func TestARenamedRetryIsCountedInTheFirstModelsWindow(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	srv := useHardLimitRedis(t)
	const asked, renamed = "gemini-limit-model", "gemini-limit-model-nothinking"
	createChannelSelectAutoGroupsChannel(t, db, 2401, "default", asked)
	priority, weight := int64(0), uint(100)
	require.NoError(t, db.Create(&model.Ability{Group: "default", Model: renamed, ChannelId: 2401, Enabled: true, Priority: &priority, Weight: weight}).Error)
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 2401).Updates(map[string]any{
		"models":   asked + "," + renamed,
		"settings": `{"hard_rate_limit":true,"model_rate_limits":{"` + asked + `":{"rpm":2}}}`,
	}).Error)
	model.InitChannelCache()

	param := hardLimitParam("default", asked)
	first, _, err := CacheGetRandomSatisfiedChannel(param)
	require.NoError(t, err)
	require.Equal(t, 2401, first.Id)

	// What controller/relay.go does on a retry after the handler renamed it.
	param.ModelName = renamed
	common.SetContextKey(param.Ctx, constant.ContextKeyOriginalModel, renamed)
	param.IncreaseRetry()
	retried, _, err := CacheGetRandomSatisfiedChannel(param)
	require.NoError(t, err)
	require.Equal(t, 2401, retried.Id, "the second of the entry's two slots")

	key := "chLimitModel:rpm:2401:" + asked + ":" + itoa64(time.Now().UTC().Unix()/60)
	got, err := srv.Get(key)
	require.NoError(t, err)
	assert.Equal(t, "2", got, "both attempts in the entry's window")
	assert.False(t, srv.Exists("chLimitModel:rpm:2401:"+renamed+":"+itoa64(time.Now().UTC().Unix()/60)))

	param.IncreaseRetry()
	again, _, err := CacheGetRandomSatisfiedChannel(param)
	assert.Nil(t, again, "a third attempt is over the entry's cap, whatever it is now called")
	assert.ErrorIs(t, err, model.ErrChannelHardRateLimited)
}

func itoa64(v int64) string {
	return strconv.FormatInt(v, 10)
}
