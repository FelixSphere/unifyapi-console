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
	"time"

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
	require.NoError(t, model.MigrateChannelModelDisables())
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

func disableRecord(t *testing.T, db *gorm.DB, channelId int, modelName string) *model.ChannelModelDisable {
	t.Helper()
	var rows []model.ChannelModelDisable
	require.NoError(t, db.Where("channel_id = ? AND model = ?", channelId, modelName).Find(&rows).Error)
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

func permissionDenied() *types.NewAPIError {
	return upstreamError(http.StatusForbidden, "Permission denied on this model")
}

func mergedError(id int) types.ChannelError {
	return *types.NewChannelError(id, constant.ChannelTypeOpenAI, "merged", false, "", true)
}

func TestAModelLevelErrorOnAMultiModelChannelDisablesThatModelOnly(t *testing.T) {
	db := setupChannelDisableTest(t)
	createDisableTestChannel(t, db, 3201, "model-a,model-b,model-c")
	model.InitChannelCache()
	require.True(t, routes("default", "model-a", 3201))

	err := permissionDenied()
	assert.Equal(t, DisableOutcomeModel, DisableChannelOrModel(mergedError(3201), "model-a", err, err.ErrorWithStatusCode()))

	state := readChannelState(t, db, 3201)
	assert.Equal(t, common.ChannelStatusEnabled, state.Status, "the channel stays enabled")
	assert.Empty(t, state.OtherKeys, "nothing is written to other_info")
	assert.ElementsMatch(t, []string{
		"default|model-a|false", "vip|model-a|false",
		"default|model-b|true", "vip|model-b|true",
		"default|model-c|true", "vip|model-c|true",
	}, state.Abilities)

	record := disableRecord(t, db, 3201, "model-a")
	require.NotNil(t, record)
	assert.Equal(t, err.ErrorWithStatusCode(), record.Reason)
	assert.InDelta(t, record.DisabledAt+30*60, record.ExpiresAt, 1, "30 minutes by default")
	assert.Equal(t, map[string]bool{"model-a": true}, model.ActiveDisabledModels(3201))

	// The live cache dropped it at once, and a rebuild keeps it dropped.
	assert.False(t, routes("default", "model-a", 3201))
	assert.True(t, routes("default", "model-b", 3201))
	model.InitChannelCache()
	assert.False(t, routes("default", "model-a", 3201))
	assert.False(t, routes("vip", "model-a", 3201))
	assert.True(t, routes("vip", "model-c", 3201))

	// A second error for the same model changes nothing and does not escalate.
	assert.Equal(t, DisableOutcomeModel, DisableChannelOrModel(mergedError(3201), "model-a", err, "again"))
	assert.Equal(t, record.DisabledAt, disableRecord(t, db, 3201, "model-a").DisabledAt)

	// Re-enabling the channel (status or tag) leaves the model off.
	require.True(t, model.UpdateChannelStatus(3201, "", common.ChannelStatusAutoDisabled, "test"))
	require.True(t, model.UpdateChannelStatus(3201, "", common.ChannelStatusEnabled, ""))
	assert.Contains(t, readChannelState(t, db, 3201).Abilities, "default|model-a|false")
	assert.Contains(t, readChannelState(t, db, 3201).Abilities, "default|model-b|true")
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 3201).Update("tag", "merged-tag").Error)
	require.NoError(t, model.UpdateAbilityStatusByTag("merged-tag", true))
	assert.Contains(t, readChannelState(t, db, 3201).Abilities, "vip|model-a|false")

	// A whole-row save of the channel cannot touch the record.
	channel, getErr := model.GetChannelById(3201, false)
	require.NoError(t, getErr)
	channel.OtherInfo = `{"status_reason":"overwritten"}`
	require.NoError(t, channel.SaveWithoutKey())
	assert.NotNil(t, disableRecord(t, db, 3201, "model-a"))

	// Rebuilding its abilities, as saving the channel does, keeps it off.
	require.NoError(t, channel.UpdateAbilities(nil))
	assert.Contains(t, readChannelState(t, db, 3201).Abilities, "vip|model-a|false")
	assert.Contains(t, readChannelState(t, db, 3201).Abilities, "vip|model-b|true")
}

// A multi-key channel keeps upstream's behaviour exactly: the failing key is
// disabled, whatever the error's scope and however many models it serves.
func TestAMultiKeyMultiModelChannelDisablesTheKeyAsBefore(t *testing.T) {
	db := setupChannelDisableTest(t)
	for _, id := range []int{3251, 3252} {
		createDisableTestChannel(t, db, id, "model-a,model-b")
		info := model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: "random"}
		require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", id).Updates(map[string]any{
			"key": "key-one\nkey-two", "channel_info": info,
		}).Error)
	}
	model.InitChannelCache()
	err := permissionDenied()
	reason := err.ErrorWithStatusCode()

	DisableChannel(*types.NewChannelError(3251, constant.ChannelTypeOpenAI, "old", true, "key-one", true), reason)
	outcome := DisableChannelOrModel(*types.NewChannelError(3252, constant.ChannelTypeOpenAI, "new", true, "key-one", true), "model-a", err, reason)
	assert.Equal(t, DisableOutcomeChannel, outcome)

	before, after := readChannelState(t, db, 3251), readChannelState(t, db, 3252)
	assert.Equal(t, before.Status, after.Status)
	assert.Equal(t, len(before.Abilities), len(after.Abilities))
	for i := range before.Abilities {
		assert.Equal(t, before.Abilities[i], after.Abilities[i])
	}
	oldChannel, _ := model.GetChannelById(3251, true)
	newChannel, _ := model.GetChannelById(3252, true)
	require.NotEmpty(t, oldChannel.ChannelInfo.MultiKeyStatusList, "upstream disabled the failing key")
	assert.Equal(t, oldChannel.ChannelInfo.MultiKeyStatusList, newChannel.ChannelInfo.MultiKeyStatusList)
	assert.Equal(t, common.ChannelStatusEnabled, after.Status, "the other key still serves")
	assert.Nil(t, disableRecord(t, db, 3252, "model-a"), "no model record on a multi-key channel")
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
			assert.Equal(t, DisableOutcomeChannel, DisableChannelOrModel(mergedError(3301), "model-a", tc.err, tc.err.ErrorWithStatusCode()))

			state := readChannelState(t, db, 3301)
			assert.Equal(t, common.ChannelStatusAutoDisabled, state.Status)
			for _, ability := range state.Abilities {
				assert.Contains(t, ability, "|false")
			}
			assert.Nil(t, disableRecord(t, db, 3301, "model-a"))
			assert.False(t, routes("default", "model-b", 3301))
		})
	}
}

// Two models of one channel failing within the window is the key's problem:
// the channel is disabled as upstream would, and the model records cleared.
func TestTwoModelsFailingInTheWindowDisableTheChannel(t *testing.T) {
	db := setupChannelDisableTest(t)
	createDisableTestChannel(t, db, 3351, "model-a,model-b,model-c")
	model.InitChannelCache()
	err := permissionDenied()

	assert.Equal(t, DisableOutcomeModel, DisableChannelOrModel(mergedError(3351), "model-a", err, "first"))
	assert.Equal(t, DisableOutcomeChannel, DisableChannelOrModel(mergedError(3351), "model-b", err, "second"))

	state := readChannelState(t, db, 3351)
	assert.Equal(t, common.ChannelStatusAutoDisabled, state.Status)
	assert.Equal(t, "second", state.Reason)
	for _, ability := range state.Abilities {
		assert.Contains(t, ability, "|false")
	}
	assert.Empty(t, model.ActiveDisabledModels(3351), "records cleared")
	assert.False(t, routes("default", "model-c", 3351))

	// Re-enabled later, every model routes; nothing outlived the channel.
	require.True(t, model.UpdateChannelStatus(3351, "", common.ChannelStatusEnabled, ""))
	for _, ability := range readChannelState(t, db, 3351).Abilities {
		assert.Contains(t, ability, "|true")
	}
}

func TestTwoModelsFailingOutsideTheWindowStayModelLevel(t *testing.T) {
	db := setupChannelDisableTest(t)
	createDisableTestChannel(t, db, 3361, "model-a,model-b,model-c")
	model.InitChannelCache()
	err := permissionDenied()

	require.Equal(t, DisableOutcomeModel, DisableChannelOrModel(mergedError(3361), "model-a", err, "first"))
	old := time.Now().Add(-11 * time.Minute).Unix()
	require.NoError(t, db.Model(&model.ChannelModelDisable{}).Where("channel_id = ?", 3361).Update("disabled_at", old).Error)
	assert.Equal(t, DisableOutcomeModel, DisableChannelOrModel(mergedError(3361), "model-b", err, "second"))
	assert.Equal(t, common.ChannelStatusEnabled, readChannelState(t, db, 3361).Status)
	assert.Equal(t, map[string]bool{"model-a": true, "model-b": true}, model.ActiveDisabledModels(3361))

	// The window is an option.
	operation_setting.ChannelModelDisableEscalateMinutes = 30
	t.Cleanup(func() {
		operation_setting.ChannelModelDisableEscalateMinutes = operation_setting.DefaultChannelModelDisableEscalateMinutes
	})
	assert.Equal(t, DisableOutcomeChannel, DisableChannelOrModel(mergedError(3361), "model-c", err, "third"))
}

// A model never stays off past its expiry, test or no test.
func TestADisabledModelRoutesAgainAtItsExpiry(t *testing.T) {
	db := setupChannelDisableTest(t)
	createDisableTestChannel(t, db, 3371, "model-a,model-b")
	model.InitChannelCache()
	err := permissionDenied()
	require.Equal(t, DisableOutcomeModel, DisableChannelOrModel(mergedError(3371), "model-a", err, "first"))

	past := time.Now().Add(-time.Second).Unix()
	require.NoError(t, db.Model(&model.ChannelModelDisable{}).Where("channel_id = ?", 3371).Update("expires_at", past).Error)

	// The cache routes it at its next rebuild, before the sweeper runs.
	model.InitChannelCache()
	assert.True(t, routes("default", "model-a", 3371))
	assert.Empty(t, model.ActiveDisabledModels(3371))

	// The sweeper puts the abilities back.
	assert.Equal(t, 1, model.ExpireChannelModelDisables())
	assert.Nil(t, disableRecord(t, db, 3371, "model-a"))
	assert.Contains(t, readChannelState(t, db, 3371).Abilities, "default|model-a|true")

	// A repeat error disables it again, with a fresh expiry.
	require.Equal(t, DisableOutcomeModel, DisableChannelOrModel(mergedError(3371), "model-a", err, "again"))
	assert.False(t, routes("default", "model-a", 3371))

	// An expired row the sweeper has not reached is replaced, not kept.
	require.NoError(t, db.Model(&model.ChannelModelDisable{}).Where("channel_id = ?", 3371).Update("expires_at", past).Error)
	require.Equal(t, DisableOutcomeModel, DisableChannelOrModel(mergedError(3371), "model-a", err, "third"))
	assert.Greater(t, disableRecord(t, db, 3371, "model-a").ExpiresAt, time.Now().Unix())

	// The expiry is an option.
	operation_setting.ChannelModelDisableMinutes = 5
	t.Cleanup(func() {
		operation_setting.ChannelModelDisableMinutes = operation_setting.DefaultChannelModelDisableMinutes
	})
	createDisableTestChannel(t, db, 3372, "model-a,model-b")
	model.InitChannelCache()
	require.Equal(t, DisableOutcomeModel, DisableChannelOrModel(mergedError(3372), "model-a", err, "short"))
	record := disableRecord(t, db, 3372, "model-a")
	assert.InDelta(t, record.DisabledAt+5*60, record.ExpiresAt, 1)
}

// A model removed from the channel loses its record, so adding it back does
// not bring the old disable with it.
func TestEditingTheModelListDropsRecordsOfRemovedModels(t *testing.T) {
	db := setupChannelDisableTest(t)
	createDisableTestChannel(t, db, 3381, "model-a,model-b,model-c")
	model.InitChannelCache()
	err := permissionDenied()
	require.Equal(t, DisableOutcomeModel, DisableChannelOrModel(mergedError(3381), "model-a", err, "first"))

	channel, getErr := model.GetChannelById(3381, false)
	require.NoError(t, getErr)
	channel.Models = "model-b,model-c"
	require.NoError(t, channel.UpdateAbilities(nil))
	assert.Nil(t, disableRecord(t, db, 3381, "model-a"))

	channel.Models = "model-a,model-b,model-c"
	require.NoError(t, channel.UpdateAbilities(nil))
	assert.Contains(t, readChannelState(t, db, 3381).Abilities, "default|model-a|true")
}

// The model name must be one the channel serves; otherwise the whole channel
// is disabled, as before, rather than nothing.
func TestAModelLevelErrorForAModelTheChannelDoesNotListDisablesTheChannel(t *testing.T) {
	db := setupChannelDisableTest(t)
	createDisableTestChannel(t, db, 3401, "model-a,model-b")
	model.InitChannelCache()
	err := permissionDenied()
	assert.Equal(t, DisableOutcomeChannel, DisableChannelOrModel(mergedError(3401), "model-z", err, err.ErrorWithStatusCode()))
	assert.Equal(t, common.ChannelStatusAutoDisabled, readChannelState(t, db, 3401).Status)
}

func TestAutoBanOffDisablesNoModel(t *testing.T) {
	db := setupChannelDisableTest(t)
	createDisableTestChannel(t, db, 3501, "model-a,model-b")
	model.InitChannelCache()
	err := permissionDenied()
	outcome := DisableChannelOrModel(*types.NewChannelError(3501, constant.ChannelTypeOpenAI, "merged", false, "", false), "model-a", err, err.ErrorWithStatusCode())
	assert.Equal(t, DisableOutcomeNone, outcome)
	state := readChannelState(t, db, 3501)
	assert.Equal(t, common.ChannelStatusEnabled, state.Status)
	assert.NotContains(t, state.Abilities, "default|model-a|false")
}

func TestEnablingAModelRestoresIt(t *testing.T) {
	db := setupChannelDisableTest(t)
	createDisableTestChannel(t, db, 3601, "model-a,model-b")
	model.InitChannelCache()
	err := upstreamError(http.StatusBadRequest, "Operation not allowed")
	DisableChannelOrModel(mergedError(3601), "model-a", err, err.ErrorWithStatusCode())
	require.False(t, routes("default", "model-a", 3601))

	assert.True(t, EnableChannelModel(3601, "merged", "model-a"))
	assert.False(t, EnableChannelModel(3601, "merged", "model-a"), "a second enable has nothing to do")

	state := readChannelState(t, db, 3601)
	assert.Contains(t, state.Abilities, "default|model-a|true")
	assert.Contains(t, state.Abilities, "vip|model-a|true")
	assert.Nil(t, disableRecord(t, db, 3601, "model-a"))
	// The cache routes it again at its next sync, as for a re-enabled channel.
	model.InitChannelCache()
	assert.True(t, routes("default", "model-a", 3601))
	assert.True(t, routes("vip", "model-a", 3601))
}

// A model re-enabled while its channel is disabled stays off in abilities
// until the channel itself comes back.
func TestEnablingAModelOnADisabledChannelLeavesItsAbilitiesOff(t *testing.T) {
	db := setupChannelDisableTest(t)
	createDisableTestChannel(t, db, 3651, "model-a,model-b")
	model.InitChannelCache()
	err := permissionDenied()
	DisableChannelOrModel(mergedError(3651), "model-a", err, "first")
	require.True(t, model.UpdateChannelStatus(3651, "", common.ChannelStatusAutoDisabled, "test"))
	assert.True(t, EnableChannelModel(3651, "merged", "model-a"))
	assert.Contains(t, readChannelState(t, db, 3651).Abilities, "default|model-a|false")
}

func TestModelNotificationsAreRateLimitedPerChannelAndModel(t *testing.T) {
	setupChannelDisableTest(t)
	key := fmt.Sprintf("%d|%s|%d", 3701, "model-a", common.ChannelStatusAutoDisabled)
	channelModelNotified.Delete(key)
	t.Cleanup(func() { channelModelNotified.Delete(key) })

	notifyChannelModel(3701, "model-a", common.ChannelStatusAutoDisabled, "s", "c")
	first, ok := channelModelNotified.Load(key)
	require.True(t, ok)
	time.Sleep(2 * time.Millisecond)
	notifyChannelModel(3701, "model-a", common.ChannelStatusAutoDisabled, "s", "c")
	second, _ := channelModelNotified.Load(key)
	assert.Equal(t, first, second, "the second notification within the interval was not sent")

	// Another model, or the other kind, is not held back by it.
	notifyChannelModel(3701, "model-b", common.ChannelStatusAutoDisabled, "s", "c")
	_, ok = channelModelNotified.Load(fmt.Sprintf("%d|%s|%d", 3701, "model-b", common.ChannelStatusAutoDisabled))
	assert.True(t, ok)
	t.Cleanup(func() {
		channelModelNotified.Delete(fmt.Sprintf("%d|%s|%d", 3701, "model-b", common.ChannelStatusAutoDisabled))
	})
}
