/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package relay

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// UNIFYAPI-FORK: POST /v1/videos/:video_id/remix names no model; the remix
// runs the stored task's model. Distribute cannot check a vendor key against
// it, so ResolveOriginTask does, before anything is billed.
func TestARemixChecksTheKeysVendorAgainstTheOriginalTasksModel(t *testing.T) {
	require.NoError(t, i18n.Init())
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Task{}, &model.Channel{}))
	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = previousDB })

	require.NoError(t, db.Create(&model.Channel{Id: 9401, Type: constant.ChannelTypeOpenAI, Key: "upstream-key",
		Status: common.ChannelStatusEnabled, Name: "sora"}).Error)
	require.NoError(t, db.Create(&model.Task{TaskID: "video_1", UserId: 7, ChannelId: 9401,
		Properties: model.Properties{OriginModelName: "sora-2"}}).Error)

	remix := func(tokenVendor string) (*relaycommon.RelayInfo, int) {
		gin.SetMode(gin.TestMode)
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/video_1/remix", nil)
		ctx.Params = gin.Params{{Key: "video_id", Value: "video_1"}}
		common.SetContextKey(ctx, constant.ContextKeyTokenVendor, tokenVendor)
		info := &relaycommon.RelayInfo{UserId: 7, ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 9401}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
		if taskErr := ResolveOriginTask(ctx, info); taskErr != nil {
			return info, taskErr.StatusCode
		}
		return info, http.StatusOK
	}

	_, status := remix("zai")
	assert.Equal(t, http.StatusForbidden, status, "a GLM key must not remix a sora-2 video")

	for _, vendor := range []string{"openai", ""} {
		info, status := remix(vendor)
		assert.Equal(t, http.StatusOK, status, "vendor %q", vendor)
		assert.Equal(t, "sora-2", info.OriginModelName)
	}
}
