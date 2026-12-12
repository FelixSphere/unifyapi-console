/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// The production settings as of 2026-12-12.
const prodDisableKeywords = "Your credit balance is too low\nThis organization has been disabled.\nYou exceeded your current quota\nPermission denied\nThe security token included in the request is invalid\nOperation not allowed\nYour account is not authorized\nBALANCE_EXHAUSTED"

type disableRuleCase struct {
	name  string
	err   *types.NewAPIError
	scope ChannelDisableScope
}

func upstreamError(status int, message string) *types.NewAPIError {
	return types.NewOpenAIError(errors.New(message), types.ErrorCodeBadResponseStatusCode, status)
}

// Every rule production disables on, and what it takes out of a channel that
// serves several models.
func disableRuleCases() []disableRuleCase {
	return []disableRuleCase{
		{"channel error", types.NewError(errors.New("no key"), types.ErrorCodeChannelNoAvailableKey), DisableScopeChannel},
		{"401", upstreamError(http.StatusUnauthorized, "invalid x-api-key"), DisableScopeChannel},
		{"402", upstreamError(http.StatusPaymentRequired, "payment required"), DisableScopeChannel},
		{"credit balance", upstreamError(http.StatusBadRequest, "Your credit balance is too low to access the API"), DisableScopeChannel},
		{"organization disabled", upstreamError(http.StatusBadRequest, "This organization has been disabled."), DisableScopeChannel},
		{"quota", upstreamError(http.StatusTooManyRequests, "You exceeded your current quota, please check your plan"), DisableScopeChannel},
		{"security token", upstreamError(http.StatusForbidden, "The security token included in the request is invalid."), DisableScopeChannel},
		{"account not authorized", upstreamError(http.StatusForbidden, "Your account is not authorized to make this request"), DisableScopeChannel},
		{"balance exhausted", upstreamError(http.StatusForbidden, "BALANCE_EXHAUSTED"), DisableScopeChannel},
		{"permission denied", upstreamError(http.StatusForbidden, "Permission denied on resource model claude-x"), DisableScopeModel},
		{"operation not allowed", upstreamError(http.StatusBadRequest, "Operation not allowed"), DisableScopeModel},
		{"401 wins over permission denied", upstreamError(http.StatusUnauthorized, "Permission denied"), DisableScopeChannel},
		{"account keyword wins over permission denied", upstreamError(http.StatusForbidden, "Permission denied: Your credit balance is too low"), DisableScopeChannel},
	}
}

func useProdDisableSettings(t *testing.T) {
	t.Helper()
	prevEnabled := common.AutomaticDisableChannelEnabled
	prevKeywords := operation_setting.AutomaticDisableKeywordsToString()
	prevCodes := operation_setting.AutomaticDisableStatusCodesToString()
	common.AutomaticDisableChannelEnabled = true
	operation_setting.AutomaticDisableKeywordsFromString(prodDisableKeywords)
	require.NoError(t, operation_setting.AutomaticDisableStatusCodesFromString("401,402"))
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled = prevEnabled
		operation_setting.AutomaticDisableKeywordsFromString(prevKeywords)
		require.NoError(t, operation_setting.AutomaticDisableStatusCodesFromString(prevCodes))
	})
}

func TestChannelDisableScopeClassification(t *testing.T) {
	useProdDisableSettings(t)
	for _, tc := range disableRuleCases() {
		t.Run(tc.name, func(t *testing.T) {
			require.True(t, ShouldDisableChannel(tc.err), "every case is one production disables on")
			assert.Equal(t, tc.scope, ChannelDisableScopeFor(tc.err))
		})
	}
	// 403 and 404 are model-level once an operator makes them disable codes;
	// other codes stay channel-level.
	require.NoError(t, operation_setting.AutomaticDisableStatusCodesFromString("401,402,403,404,500"))
	assert.Equal(t, DisableScopeModel, ChannelDisableScopeFor(upstreamError(http.StatusForbidden, "no access to model")))
	assert.Equal(t, DisableScopeModel, ChannelDisableScopeFor(upstreamError(http.StatusNotFound, "model not found")))
	assert.Equal(t, DisableScopeChannel, ChannelDisableScopeFor(upstreamError(http.StatusInternalServerError, "boom")))
}

func setupChannelDisableTest(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupChannelSelectAutoGroupsTest(t)
	require.NoError(t, db.AutoMigrate(&model.User{}))
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "root", Role: common.RoleRootUser, Status: common.UserStatusEnabled}).Error)
	useProdDisableSettings(t)
	return db
}

func createDisableTestChannel(t *testing.T, db *gorm.DB, id int, models string) {
	t.Helper()
	priority := int64(0)
	weight := uint(100)
	channel := &model.Channel{
		Id: id, Type: constant.ChannelTypeOpenAI, Key: fmt.Sprintf("key-%d", id),
		Status: common.ChannelStatusEnabled, Name: fmt.Sprintf("channel-%d", id),
		Weight: &weight, Models: models, Group: "default,vip", Priority: &priority,
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(db))
}

type channelState struct {
	Status    int
	Reason    interface{}
	Abilities []string
	OtherKeys []string
}

func readChannelState(t *testing.T, db *gorm.DB, id int) channelState {
	t.Helper()
	channel, err := model.GetChannelById(id, false)
	require.NoError(t, err)
	var abilities []model.Ability
	require.NoError(t, db.Where("channel_id = ?", id).Find(&abilities).Error)
	state := channelState{Status: channel.Status, Reason: channel.GetOtherInfo()["status_reason"]}
	for _, ability := range abilities {
		state.Abilities = append(state.Abilities, fmt.Sprintf("%s|%s|%t", ability.Group, ability.Model, ability.Enabled))
	}
	for key := range channel.GetOtherInfo() {
		if key != "status_time" {
			state.OtherKeys = append(state.OtherKeys, key)
		}
	}
	sort.Strings(state.Abilities)
	sort.Strings(state.OtherKeys)
	return state
}

func routes(group, modelName string, channelId int) bool {
	for retry := 0; retry < 3; retry++ {
		channel, err := model.GetRandomSatisfiedChannel(group, modelName, retry, "")
		if err == nil && channel != nil && channel.Id == channelId {
			return true
		}
	}
	return false
}

// A channel with one model ends in the same state through the new entry point
// as through upstream's DisableChannel, for every rule.
func TestASingleModelChannelIsDisabledExactlyAsBefore(t *testing.T) {
	for i, tc := range disableRuleCases() {
		t.Run(tc.name, func(t *testing.T) {
			db := setupChannelDisableTest(t)
			oldID, newID := 3100+2*i, 3101+2*i
			createDisableTestChannel(t, db, oldID, "solo-model")
			createDisableTestChannel(t, db, newID, "solo-model")
			model.InitChannelCache()
			reason := tc.err.ErrorWithStatusCode()

			DisableChannel(*types.NewChannelError(oldID, constant.ChannelTypeOpenAI, "old", false, "", true), reason)
			DisableChannelOrModel(*types.NewChannelError(newID, constant.ChannelTypeOpenAI, "new", false, "", true), "solo-model", tc.err, reason)

			before, after := readChannelState(t, db, oldID), readChannelState(t, db, newID)
			assert.Equal(t, common.ChannelStatusAutoDisabled, after.Status)
			assert.Equal(t, before.Status, after.Status)
			assert.Equal(t, before.Reason, after.Reason)
			assert.Equal(t, before.OtherKeys, after.OtherKeys)
			assert.Equal(t, len(before.Abilities), len(after.Abilities))
			for _, ability := range after.Abilities {
				assert.Contains(t, ability, "|false")
			}
			assert.False(t, routes("default", "solo-model", newID))
		})
	}
}

func TestAModelLevelErrorOnAMultiModelChannelDisablesThatModelOnly(t *testing.T) {
	db := setupChannelDisableTest(t)
	createDisableTestChannel(t, db, 3201, "model-a,model-b,model-c")
	model.InitChannelCache()
	require.True(t, routes("default", "model-a", 3201))

	err := upstreamError(http.StatusForbidden, "Permission denied on model-a")
	DisableChannelOrModel(*types.NewChannelError(3201, constant.ChannelTypeOpenAI, "merged", false, "", true), "model-a", err, err.ErrorWithStatusCode())

	state := readChannelState(t, db, 3201)
	assert.Equal(t, common.ChannelStatusEnabled, state.Status, "the channel stays enabled")
	for _, ability := range state.Abilities {
		if ability[len(ability)-len("|model-a|false"):] == "|model-a|false" {
			continue
		}
		assert.Contains(t, ability, "|true", "only model-a is off: %s", ability)
	}
	assert.Contains(t, state.Abilities, "default|model-a|false")
	assert.Contains(t, state.Abilities, "vip|model-a|false")

	channel, getErr := model.GetChannelById(3201, false)
	require.NoError(t, getErr)
	assert.Equal(t, map[string]bool{"model-a": true}, channel.AutoDisabledModels(), "recorded in other_info")

	// The live cache dropped it at once, and a rebuild keeps it dropped.
	assert.False(t, routes("default", "model-a", 3201))
	assert.True(t, routes("default", "model-b", 3201))
	model.InitChannelCache()
	assert.False(t, routes("default", "model-a", 3201))
	assert.False(t, routes("vip", "model-a", 3201))
	assert.True(t, routes("vip", "model-c", 3201))

	// Re-enabling the channel (status or tag) leaves the model off.
	require.True(t, model.UpdateChannelStatus(3201, "", common.ChannelStatusAutoDisabled, "test"))
	require.True(t, model.UpdateChannelStatus(3201, "", common.ChannelStatusEnabled, ""))
	assert.Contains(t, readChannelState(t, db, 3201).Abilities, "default|model-a|false")
	assert.Contains(t, readChannelState(t, db, 3201).Abilities, "default|model-b|true")

	// So does rebuilding its abilities, as saving the channel does.
	channel, getErr = model.GetChannelById(3201, false)
	require.NoError(t, getErr)
	require.NoError(t, channel.UpdateAbilities(nil))
	assert.Contains(t, readChannelState(t, db, 3201).Abilities, "vip|model-a|false")
	assert.Contains(t, readChannelState(t, db, 3201).Abilities, "vip|model-b|true")
}

func TestAKeyLevelErrorOnAMultiModelChannelStillDisablesTheChannel(t *testing.T) {
	for _, tc := range disableRuleCases() {
		if tc.scope != DisableScopeChannel {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			db := setupChannelDisableTest(t)
			createDisableTestChannel(t, db, 3301, "model-a,model-b")
			model.InitChannelCache()
			DisableChannelOrModel(*types.NewChannelError(3301, constant.ChannelTypeOpenAI, "merged", false, "", true), "model-a", tc.err, tc.err.ErrorWithStatusCode())

			state := readChannelState(t, db, 3301)
			assert.Equal(t, common.ChannelStatusAutoDisabled, state.Status)
			for _, ability := range state.Abilities {
				assert.Contains(t, ability, "|false")
			}
			assert.NotContains(t, state.OtherKeys, model.ChannelModelDisabledKey)
			assert.False(t, routes("default", "model-b", 3301))
		})
	}
}

// The model name must be one the channel serves; otherwise the whole channel
// is disabled, as before, rather than nothing.
func TestAModelLevelErrorForAModelTheChannelDoesNotListDisablesTheChannel(t *testing.T) {
	db := setupChannelDisableTest(t)
	createDisableTestChannel(t, db, 3401, "model-a,model-b")
	model.InitChannelCache()
	err := upstreamError(http.StatusForbidden, "Permission denied")
	DisableChannelOrModel(*types.NewChannelError(3401, constant.ChannelTypeOpenAI, "merged", false, "", true), "model-z", err, err.ErrorWithStatusCode())
	assert.Equal(t, common.ChannelStatusAutoDisabled, readChannelState(t, db, 3401).Status)
}

func TestAutoBanOffDisablesNoModel(t *testing.T) {
	db := setupChannelDisableTest(t)
	createDisableTestChannel(t, db, 3501, "model-a,model-b")
	model.InitChannelCache()
	err := upstreamError(http.StatusForbidden, "Permission denied")
	DisableChannelOrModel(*types.NewChannelError(3501, constant.ChannelTypeOpenAI, "merged", false, "", false), "model-a", err, err.ErrorWithStatusCode())
	state := readChannelState(t, db, 3501)
	assert.Equal(t, common.ChannelStatusEnabled, state.Status)
	assert.NotContains(t, state.Abilities, "default|model-a|false")
}

func TestEnablingAModelRestoresIt(t *testing.T) {
	db := setupChannelDisableTest(t)
	createDisableTestChannel(t, db, 3601, "model-a,model-b")
	model.InitChannelCache()
	err := upstreamError(http.StatusBadRequest, "Operation not allowed")
	DisableChannelOrModel(*types.NewChannelError(3601, constant.ChannelTypeOpenAI, "merged", false, "", true), "model-a", err, err.ErrorWithStatusCode())
	require.False(t, routes("default", "model-a", 3601))

	assert.True(t, EnableChannelModel(3601, "merged", "model-a"))
	assert.False(t, EnableChannelModel(3601, "merged", "model-a"), "a second enable has nothing to do")

	state := readChannelState(t, db, 3601)
	assert.Contains(t, state.Abilities, "default|model-a|true")
	assert.Contains(t, state.Abilities, "vip|model-a|true")
	assert.NotContains(t, state.OtherKeys, model.ChannelModelDisabledKey)
	// The cache routes it again at its next sync, as for a re-enabled channel.
	model.InitChannelCache()
	assert.True(t, routes("default", "model-a", 3601))
	assert.True(t, routes("vip", "model-a", 3601))
}
