/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupChannelTestDisableDB(t *testing.T) *gorm.DB {
	t.Helper()
	prevDB, prevLogDB, prevCache := model.DB, model.LOG_DB, common.MemoryCacheEnabled
	prevEnabled := common.AutomaticDisableChannelEnabled
	prevKeywords := operation_setting.AutomaticDisableKeywordsToString()
	prevErrorLog := constant.ErrorLogEnabled
	prevRedis := common.RedisEnabled
	common.RedisEnabled = false
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.User{}, &model.Log{}))
	model.DB, model.LOG_DB = db, db
	require.NoError(t, model.MigrateChannelModelDisables())
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "root", Role: common.RoleRootUser, Status: common.UserStatusEnabled}).Error)
	common.MemoryCacheEnabled = true
	common.AutomaticDisableChannelEnabled = true
	constant.ErrorLogEnabled = false
	operation_setting.AutomaticDisableKeywordsFromString("Permission denied\nYour credit balance is too low")
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.MemoryCacheEnabled = prevDB, prevLogDB, prevCache
		common.AutomaticDisableChannelEnabled = prevEnabled
		constant.ErrorLogEnabled = prevErrorLog
		common.RedisEnabled = prevRedis
		operation_setting.AutomaticDisableKeywordsFromString(prevKeywords)
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func createChannelTestDisableChannel(t *testing.T, db *gorm.DB, id int, models string) *model.Channel {
	t.Helper()
	priority, weight := int64(0), uint(100)
	channel := &model.Channel{Id: id, Type: constant.ChannelTypeOpenAI, Key: "k", Status: common.ChannelStatusEnabled,
		Name: fmt.Sprintf("channel-%d", id), Weight: &weight, Models: models, Group: "default", Priority: &priority, AutoBan: autoBanOn()}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(db))
	return channel
}

func autoBanOn() *int {
	v := 1
	return &v
}

// What performChannelTests does with a failed test: only a channel disable is
// counted as one.
func runChannelTestDisable(t *testing.T, channel *model.Channel, testModel string, apiErr *types.NewAPIError) bool {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set("original_model", testModel)
	return channelTestDisabledChannel(c, func() {
		processChannelError(c, *types.NewChannelError(channel.Id, channel.Type, channel.Name, false, "", true), apiErr)
	})
}

func TestTheChannelTestCountsOnlyChannelDisables(t *testing.T) {
	db := setupChannelTestDisableDB(t)
	merged := createChannelTestDisableChannel(t, db, 4101, "model-a,model-b,model-c")
	single := createChannelTestDisableChannel(t, db, 4102, "solo")
	model.InitChannelCache()
	denied := types.NewOpenAIError(errors.New("Permission denied"), types.ErrorCodeBadResponseStatusCode, http.StatusForbidden)

	assert.False(t, runChannelTestDisable(t, merged, "model-a", denied), "one model is not a channel disable")
	assert.True(t, model.ActiveDisabledModels(4101)["model-a"], "the model was disabled inline")
	got, _ := model.GetChannelById(4101, false)
	assert.Equal(t, common.ChannelStatusEnabled, got.Status)

	// The same test failing again changes nothing and counts nothing.
	assert.False(t, runChannelTestDisable(t, merged, "model-a", denied))

	// A second model in the window escalates: that is a channel disable.
	assert.True(t, runChannelTestDisable(t, merged, "model-b", denied))
	got, _ = model.GetChannelById(4101, false)
	assert.Equal(t, common.ChannelStatusAutoDisabled, got.Status)
	assert.Empty(t, model.ActiveDisabledModels(4101))

	assert.True(t, runChannelTestDisable(t, single, "solo", denied), "a single-model channel is disabled as before")

	// An error that disables nothing is not counted.
	plain := types.NewOpenAIError(errors.New("rate limited"), types.ErrorCodeBadResponseStatusCode, http.StatusTooManyRequests)
	other := createChannelTestDisableChannel(t, db, 4103, "x,y")
	model.InitChannelCache()
	assert.False(t, runChannelTestDisable(t, other, "x", plain))
}

// A model the channel test reported working is re-enabled from that result,
// without a second request.
func TestRetestReusesTheChannelTestsResultForItsModel(t *testing.T) {
	db := setupChannelTestDisableDB(t)
	prev := common.AutomaticEnableChannelEnabled
	common.AutomaticEnableChannelEnabled = true
	t.Cleanup(func() { common.AutomaticEnableChannelEnabled = prev })
	merged := createChannelTestDisableChannel(t, db, 4201, "model-a,model-b")
	model.InitChannelCache()
	result, err := model.DisableChannelModel(4201, "model-a", "test")
	require.NoError(t, err)
	require.Equal(t, model.ChannelModelDisabled, result)

	assert.Equal(t, 0, retestAutoDisabledModels(nil, merged, 0, "model-a", false), "a failed test keeps it off")
	assert.True(t, model.ActiveDisabledModels(4201)["model-a"])
	assert.Equal(t, 1, retestAutoDisabledModels(nil, merged, 0, "model-a", true))
	assert.Empty(t, model.ActiveDisabledModels(4201))

	// With automatic enabling off, only the expiry or an operator brings it back.
	_, err = model.DisableChannelModel(4201, "model-a", "test")
	require.NoError(t, err)
	common.AutomaticEnableChannelEnabled = false
	assert.Equal(t, 0, retestAutoDisabledModels(nil, merged, 0, "model-a", true))
	assert.True(t, model.ActiveDisabledModels(4201)["model-a"])
}

func TestOperatorCanReEnableAModel(t *testing.T) {
	db := setupChannelTestDisableDB(t)
	createChannelTestDisableChannel(t, db, 4301, "model-a,model-b")
	model.InitChannelCache()
	_, err := model.DisableChannelModel(4301, "model-a", "test")
	require.NoError(t, err)

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: "4301"}}
	c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/4301/models/enable", strings.NewReader(`{"model":"model-a"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	EnableChannelModel(c)
	assert.Contains(t, w.Body.String(), `"data":true`)
	assert.Empty(t, model.ActiveDisabledModels(4301))
	channel, err := model.CacheGetChannel(4301)
	require.NoError(t, err)
	fillAutoDisabledModels([]*model.Channel{channel})
	assert.Empty(t, channel.AutoDisabledModels)
}
