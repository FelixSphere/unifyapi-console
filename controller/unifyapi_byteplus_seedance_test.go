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

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The public relay, the task poller and the wallet against a local ModelArk:
// what is sent, what is reserved, and what a finished or failed video costs.
func TestBytePlusModelArkSeedanceEndToEnd(t *testing.T) {
	initModelListColumnNames(t)
	db := setupCreditPoolControllerDB(t)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Task{}, &model.Log{}, &model.CreditLot{}))
	savedCache, savedBatch, savedLimit, savedPoller := common.MemoryCacheEnabled, common.BatchUpdateEnabled, constant.TaskQueryLimit, service.GetTaskAdaptorFunc
	common.MemoryCacheEnabled, common.BatchUpdateEnabled, constant.TaskQueryLimit = false, false, 100
	service.GetTaskAdaptorFunc = func(p constant.TaskPlatform) service.TaskPollingAdaptor { return relay.GetTaskAdaptor(p) }
	t.Cleanup(func() {
		common.MemoryCacheEnabled, common.BatchUpdateEnabled, constant.TaskQueryLimit, service.GetTaskAdaptorFunc = savedCache, savedBatch, savedLimit, savedPoller
	})
	service.InitHttpClient()
	ratio_setting.InitRatioSettings()

	var sentBody, finished string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer fixture-key", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v3/contents/generations/tasks":
			raw, _ := io.ReadAll(r.Body)
			sentBody = string(raw)
			fmt.Fprint(w, `{"id":"cgt-1"}`)
		case "GET /api/v3/contents/generations/tasks/cgt-1":
			fmt.Fprint(w, finished)
		default:
			t.Errorf("unexpected upstream call %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	const wallet = 100000000
	user := model.User{Id: 91254, Username: "seedance-e2e", Status: 1, Role: 1, Group: "default", Quota: wallet, Setting: `{"billing_preference":"wallet_only"}`}
	require.NoError(t, db.Create(&user).Error)
	ch := model.Channel{Id: 91254, Type: constant.ChannelTypeDoubaoVideo, Key: "fixture-key", BaseURL: &upstream.URL, Group: "default", Status: common.ChannelStatusEnabled,
		Models:       "seedance-2.6,seedance-2.5,seedance-2.0",
		ModelMapping: common.GetPointer(`{"seedance-2.6":"dreamina-seedance-2-6-261215","seedance-2.5":"dreamina-seedance-2-5-260628","seedance-2.0":"dreamina-seedance-2-0-260128"}`)}
	require.NoError(t, db.Create(&ch).Error)

	submit := func(t *testing.T, modelName, body string) string {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", bytes.NewBufferString(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("id", user.Id)
		c.Set("group", "default")
		cache, err := model.GetUserCache(user.Id)
		require.NoError(t, err)
		cache.WriteContext(c)
		require.Nil(t, middleware.SetupContextForSelectedChannel(c, &ch, modelName))
		info, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
		require.NoError(t, err)
		info.IsPlayground = true
		info.LockedChannel = &ch
		relayTaskWithInfo(c, info)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var response struct {
			ID    string `json:"id"`
			Model string `json:"model"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		require.Equal(t, modelName, response.Model, "the customer sees the public name")
		return response.ID
	}

	for _, tc := range []struct {
		name, model, body, sent, finished string
		reserved, charged                 int // quota, 500000 = $1
	}{
		{
			name: "2.5 at 1080p", model: "seedance-2.5",
			body:     `{"model":"seedance-2.5","prompt":"a red ball","seconds":"5","resolution":"1080p","ratio":"16:9"}`,
			sent:     `{"model":"dreamina-seedance-2-5-260628","content":[{"type":"text","text":"a red ball"}],"resolution":"1080p","ratio":"16:9","duration":5}`,
			finished: `{"id":"cgt-1","model":"dreamina-seedance-2-5-260628","status":"succeeded","content":{"video_url":"https://example.com/v.mp4"},"resolution":"1080p","duration":5,"usage":{"completion_tokens":243000,"total_tokens":243000}}`,
			reserved: 1421550, charged: 1421550, // 243000 x $11.70/M
		},
		{
			name: "2.6 edit of a 4 s 4k video", model: "seedance-2.6",
			body: `{"model":"seedance-2.6","prompt":"make it night","metadata":{"resolution":"4k","duration":-1,"ratio":"adaptive","omni_reference_task_type":"edit",
				"content":[{"type":"video_url","role":"reference_video","video_url":{"url":"https://example.com/in.mp4"}}]}}`,
			sent:     `{"model":"dreamina-seedance-2-6-261215","omni_reference_task_type":"edit","content":[{"type":"video_url","role":"reference_video","video_url":{"url":"https://example.com/in.mp4"}},{"type":"text","text":"make it night"}],"resolution":"4k","ratio":"adaptive","duration":-1}`,
			finished: `{"id":"cgt-1","model":"dreamina-seedance-2-6-261215","status":"succeeded","content":{"video_url":"https://example.com/v.mp4"},"resolution":"4k","duration":4,"usage":{"completion_tokens":1555200,"total_tokens":1555200}}`,
			reserved: 18662400, charged: 2488320, // (30+30) s, then 8 s, x 194400 tokens x $3.20/M
		},
		{
			name: "2.0 at 4k", model: "seedance-2.0",
			body:     `{"model":"seedance-2.0","prompt":"a red ball","duration":15,"size":"4k"}`,
			sent:     `{"model":"dreamina-seedance-2-0-260128","content":[{"type":"text","text":"a red ball"}],"resolution":"4k","duration":15}`,
			finished: `{"id":"cgt-1","model":"dreamina-seedance-2-0-260128","status":"succeeded","content":{"video_url":"https://example.com/v.mp4"},"resolution":"4k","duration":15,"usage":{"completion_tokens":2916000,"total_tokens":2916000}}`,
			reserved: 12757500, charged: 12757500, // 2916000 x the $8.75/M catalogue price
		},
		{
			name: "a failed video is refunded", model: "seedance-2.6",
			body:     `{"model":"seedance-2.6","prompt":"a red ball","seconds":"5"}`,
			sent:     `{"model":"dreamina-seedance-2-6-261215","content":[{"type":"text","text":"a red ball"}],"duration":5}`,
			finished: `{"id":"cgt-1","model":"dreamina-seedance-2-6-261215","status":"failed","error":{"code":"x","message":"fixture rejection"}}`,
			reserved: 631800, charged: 0, // 5 s x $0.25272
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, db.Model(&user).Update("quota", wallet).Error)
			finished = tc.finished
			taskID := submit(t, tc.model, tc.body)
			assert.JSONEq(t, tc.sent, sentBody)

			require.NoError(t, db.First(&user, user.Id).Error)
			assert.InDelta(t, tc.reserved, wallet-user.Quota, 1, "reservation")

			service.RunTaskPollingOnce(context.Background(), nil)
			task, exists, err := model.GetByTaskId(user.Id, taskID)
			require.NoError(t, err)
			require.True(t, exists)
			require.Contains(t, []model.TaskStatus{model.TaskStatusSuccess, model.TaskStatusFailure}, task.Status)
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.InDelta(t, tc.charged, wallet-user.Quota, 1, "final charge")
		})
	}
}
