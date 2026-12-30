/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The public relay, the task poller and the wallet against a FlatKey fixture:
// what a Seedance task reserves, and what it finally costs.
func TestFlatkeySeedanceEndToEnd(t *testing.T) {
	initModelListColumnNames(t)
	db := setupCreditPoolControllerDB(t)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Task{}, &model.Log{}, &model.CreditLot{}))
	savedCache, savedBatch, savedLimit, savedPoller := common.MemoryCacheEnabled, common.BatchUpdateEnabled, constant.TaskQueryLimit, service.GetTaskAdaptorFunc
	savedGroups := ratio_setting.GroupRatio2JSONString()
	common.MemoryCacheEnabled, common.BatchUpdateEnabled, constant.TaskQueryLimit = false, false, 100
	service.GetTaskAdaptorFunc = func(p constant.TaskPlatform) service.TaskPollingAdaptor { return relay.GetTaskAdaptor(p) }
	service.InitHttpClient()
	ratio_setting.InitRatioSettings()
	fetch, client := system_setting.GetFetchSetting(), service.GetHttpClient()
	savedProtection, savedTransport := fetch.EnableSSRFProtection, client.Transport
	fetch.EnableSSRFProtection = false
	t.Cleanup(func() {
		common.MemoryCacheEnabled, common.BatchUpdateEnabled, constant.TaskQueryLimit, service.GetTaskAdaptorFunc = savedCache, savedBatch, savedLimit, savedPoller
		fetch.EnableSSRFProtection, client.Transport = savedProtection, savedTransport
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(savedGroups))
	})

	var finished string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			_, _ = io.Copy(io.Discard, r.Body)
			fmt.Fprint(w, `{"id":"video-1","status":"queued"}`)
			return
		}
		fmt.Fprint(w, finished)
	}))
	defer upstream.Close()
	client.Transport = flatkeyFixtureTransport{target: upstream.URL}

	const wallet = 100000000
	user := model.User{Id: 91255, Username: "flatkey-seedance", Status: 1, Role: 1, Group: "default", Quota: wallet, Setting: `{"billing_preference":"wallet_only"}`}
	require.NoError(t, db.Create(&user).Error)
	ch := model.Channel{Id: 91255, Type: constant.ChannelTypeSora, Key: "fixture-key", BaseURL: common.GetPointer("https://router.flatkey.ai"), Group: "default", Status: common.ChannelStatusEnabled,
		Models: "seedance-2.0-mini,seedance2.0-pro,seedance-2.5", ModelMapping: common.GetPointer(`{"seedance2.0-pro":"seedance-2.0-pro"}`)}
	require.NoError(t, db.Create(&ch).Error)

	const usage = `{"id":"video-1","status":"completed","usage":{"completion_tokens":50638,"total_tokens":50638}}`
	for _, tc := range []struct {
		name, body        string
		groupRatio        float64
		finished          string
		reserved, charged float64 // quota, 500000 = $1
	}{
		{
			name: "mini 5 s 480p", groupRatio: 1, finished: usage,
			body:     `{"model":"seedance-2.0-mini","prompt":"x","resolution":"480p","duration":5}`,
			reserved: 5 * 10044 * 3.5 / 2, charged: 50638 * 3.5 / 1e6 * 500000,
		},
		{
			name: "customer ratio 0.85", groupRatio: 0.85, finished: usage,
			body:     `{"model":"seedance-2.0-mini","prompt":"x","resolution":"480p","duration":5}`,
			reserved: 5 * 10044 * 3.5 / 2 * 0.85, charged: 50638 * 3.5 / 1e6 * 500000 * 0.85,
		},
		{
			name: "pro settles above its reservation", groupRatio: 1, finished: `{"id":"video-1","status":"completed","usage":{"total_tokens":120000}}`,
			body:     `{"model":"seedance2.0-pro","prompt":"x","duration":5}`,
			reserved: 108000 * 3.5, charged: 120000 * 3.5,
		},
		{
			name: "pro at 1080p", groupRatio: 0.85, finished: `{"id":"video-1","status":"completed","usage":{"total_tokens":245025}}`,
			body:     `{"model":"seedance2.0-pro","prompt":"x","resolution":"1080p","duration":5}`,
			reserved: 243000 * 7.7 / 2 * 0.85, charged: 245025 * 7.7 / 2 * 0.85,
		},
		{
			name: "no usage keeps the reservation", groupRatio: 1, finished: `{"id":"video-1","status":"completed"}`,
			body:     `{"model":"seedance-2.0-mini","prompt":"x","resolution":"720p","duration":5}`,
			reserved: 108000 * 1.75, charged: 108000 * 1.75,
		},
		{
			name: "a failed task is refunded", groupRatio: 1, finished: `{"id":"video-1","status":"failed","error":{"message":"fixture rejection"},"usage":{"total_tokens":50638}}`,
			body:     `{"model":"seedance-2.0-mini","prompt":"x","resolution":"480p","duration":5}`,
			reserved: 5 * 10044 * 3.5 / 2, charged: 0,
		},
		{
			// 5 s x $0.23112 x 2.4603, whatever usage says.
			name: "2.5 stays per second", groupRatio: 1, finished: usage,
			body:     `{"model":"seedance-2.5","prompt":"x","resolution":"1080p","duration":5}`,
			reserved: 1421561, charged: 1421561,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(fmt.Sprintf(`{"default":%g}`, tc.groupRatio)))
			require.NoError(t, db.Model(&user).Update("quota", wallet).Error)
			finished = tc.finished
			var request struct {
				Model string `json:"model"`
			}
			require.NoError(t, json.Unmarshal([]byte(tc.body), &request))

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", bytes.NewBufferString(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set("id", user.Id)
			c.Set("group", "default")
			cache, err := model.GetUserCache(user.Id)
			require.NoError(t, err)
			cache.WriteContext(c)
			require.Nil(t, middleware.SetupContextForSelectedChannel(c, &ch, request.Model))
			info, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
			require.NoError(t, err)
			info.IsPlayground = true
			info.LockedChannel = &ch
			relayTaskWithInfo(c, info)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.InDelta(t, tc.reserved, wallet-user.Quota, 1, "reservation")

			service.RunTaskPollingOnce(context.Background(), nil)
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.InDelta(t, tc.charged, wallet-user.Quota, 1, "final charge")
		})
	}
}
