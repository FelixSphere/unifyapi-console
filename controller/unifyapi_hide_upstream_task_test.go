/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Everything a customer can read about a video task, and the download itself,
// with the reseller's address and task id in the stored answer. The bodies are
// the shape measured on production 2027-01-01.
func TestVideoTaskHidesUpstream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	initModelListColumnNames(t)
	db := setupCreditPoolControllerDB(t)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Task{}))
	service.InitHttpClient()
	fetch := system_setting.GetFetchSetting()
	savedCache, savedProtection, savedAddress := common.MemoryCacheEnabled, fetch.EnableSSRFProtection, system_setting.ServerAddress
	common.MemoryCacheEnabled, fetch.EnableSSRFProtection, system_setting.ServerAddress = false, false, "https://app.example.com"
	t.Cleanup(func() {
		common.MemoryCacheEnabled, fetch.EnableSSRFProtection, system_setting.ServerAddress = savedCache, savedProtection, savedAddress
	})

	const upstreamID, video = "task_UPSTREAMupstream", "....ftypisom video bytes"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/videos/"+upstreamID+"/content", r.URL.Path)
		assert.Equal(t, "Bearer fixture-key", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Disposition", `attachment; filename="`+upstreamID+`.mp4"`)
		w.Header().Set("X-Oss-Request-Id", "6B37A66D")
		_, _ = w.Write([]byte(video))
	}))
	defer upstream.Close()
	resellerURL := upstream.URL + "/v1/videos/" + upstreamID + "/content"
	const vendorURL = "https://ark-content.tos-ap-southeast-1.volces.com/a/b.mp4?X-Tos-Signature=1&x=2"

	hide := `{"hide_upstream":true}`
	for id, settings := range map[int]string{91301: hide, 91302: `{}`} {
		require.NoError(t, db.Create(&model.Channel{Id: id, Type: constant.ChannelTypeOpenAI, Key: "fixture-key", BaseURL: common.GetPointer(upstream.URL),
			Group: "default", Status: common.ChannelStatusEnabled, Models: "seedance-2.5", OtherSettings: settings}).Error)
	}
	const userID = 91301
	add := func(taskID string, channelID int, status model.TaskStatus, resultURL, failReason, data string) {
		require.NoError(t, db.Create(&model.Task{TaskID: taskID, UserId: userID, ChannelId: channelID, Platform: "1", Status: status, Progress: "100%",
			FailReason: failReason, Data: []byte(data),
			Properties:  model.Properties{OriginModelName: "seedance-2.5", UpstreamModelName: "reseller/seedance-2-5"},
			PrivateData: model.TaskPrivateData{UpstreamTaskID: upstreamID, ResultURL: resultURL}}).Error)
	}
	ours := func(taskID string) string { return "https://app.example.com/v1/videos/" + taskID + "/content" }
	done := `{"completed_at":1798808567,"id":"` + upstreamID + `","metadata":{"archived":true,"url":"` + resellerURL + `"},"model":"reseller/seedance-2-5","object":"video","progress":100,"status":"completed","task_id":"` + upstreamID + `","usage":{"completion_tokens":38830,"total_tokens":38830,"cost":0.16}}`
	add("task_public", 91301, model.TaskStatusSuccess, ours("task_public"), "", done)
	add("task_shown", 91302, model.TaskStatusSuccess, ours("task_shown"), "", done)
	add("task_gone", 91399, model.TaskStatusSuccess, ours("task_gone"), "", done)
	add("task_vendor", 91301, model.TaskStatusSuccess, vendorURL, "", `{"id":"`+upstreamID+`","status":"completed","metadata":{"url":"`+vendorURL+`"}}`)
	reason := "127.0.0.1 refused " + upstreamID + ": prompt is too long (request id: 20270101upstream)"
	add("task_failed", 91301, model.TaskStatusFailure, "", reason, `{"id":"`+upstreamID+`","status":"failed","error":{"message":"`+reason+`"}}`)

	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("id", userID); c.Set("relay_mode", relayconstant.RelayModeVideoFetchByID) })
	r.GET("/v1/videos/:task_id", RelayTaskFetch)
	r.GET("/v1/video/generations/:task_id", RelayTaskFetch)
	r.GET("/v1/videos/:task_id/content", VideoProxy)
	r.GET("/api/task/self", GetUserTask)
	r.GET("/api/task/", GetAllTask)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RequestURI = path
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		return w
	}
	assertHidden := func(t *testing.T, body string) {
		t.Helper()
		for _, leak := range []string{upstreamID, upstream.URL, "reseller", `"cost"`, "20270101upstream"} {
			assert.NotContains(t, body, leak)
		}
	}

	t.Run("OpenAI video answer", func(t *testing.T) {
		body := get("/v1/videos/task_public").Body.String()
		assertHidden(t, body)
		assert.JSONEq(t, `{"completed_at":1798808567,"id":"task_public","metadata":{"archived":true,"url":"`+ours("task_public")+`"},"model":"seedance-2.5","object":"video","progress":100,"status":"completed","task_id":"task_public","usage":{"completion_tokens":38830,"total_tokens":38830}}`, body)
	})
	t.Run("generic task answer", func(t *testing.T) {
		body := get("/v1/video/generations/task_public").Body.String()
		assertHidden(t, body)
		assert.Equal(t, "success", gjson.Get(body, "code").String())
		assert.Equal(t, ours("task_public"), gjson.Get(body, "data.result_url").String())
		assert.Equal(t, ours("task_public"), gjson.Get(body, "data.data.metadata.url").String())
		assert.Equal(t, int64(38830), gjson.Get(body, "data.data.usage.total_tokens").Int())
	})
	t.Run("a deleted channel stays hidden", func(t *testing.T) {
		body := get("/v1/videos/task_gone").Body.String()
		assert.NotContains(t, body, upstreamID)
		assert.Equal(t, ours("task_gone"), gjson.Get(body, "metadata.url").String())
	})
	t.Run("a vendor's own storage link still works without a key", func(t *testing.T) {
		assert.Equal(t, vendorURL, gjson.Get(get("/v1/videos/task_vendor").Body.String(), "metadata.url").String())
		assert.Equal(t, vendorURL, gjson.Get(get("/v1/video/generations/task_vendor").Body.String(), "data.result_url").String())
	})
	t.Run("a failure keeps its reason", func(t *testing.T) {
		body := get("/v1/video/generations/task_failed").Body.String()
		assertHidden(t, body)
		assert.Contains(t, gjson.Get(body, "data.fail_reason").String(), "prompt is too long")
		assert.Contains(t, gjson.Get(body, "data.data.error.message").String(), "prompt is too long")
	})
	t.Run("without hide_upstream nothing is rewritten", func(t *testing.T) {
		assert.Equal(t, resellerURL, gjson.Get(get("/v1/videos/task_shown").Body.String(), "metadata.url").String())
		assert.Contains(t, get("/v1/videos/task_shown/content").Header().Get("Content-Disposition"), upstreamID)
	})
	t.Run("task lists: the customer's is hidden, the operator's is not", func(t *testing.T) {
		rows := gjson.Get(get("/api/task/self?p=1&page_size=50").Body.String(), `data.items.#(task_id=="task_public")`).Raw
		require.NotEmpty(t, rows)
		assertHidden(t, rows)
		assert.Contains(t, get("/api/task/?p=1&page_size=50").Body.String(), upstreamID)
	})
	t.Run("the download", func(t *testing.T) {
		w := get("/v1/videos/task_public/content")
		assert.Equal(t, video, w.Body.String())
		assert.Equal(t, "video/mp4", w.Header().Get("Content-Type"))
		assert.Equal(t, "bytes", w.Header().Get("Accept-Ranges"))
		assert.NotEmpty(t, w.Header().Get("Content-Length"))
		assert.Equal(t, `attachment; filename="task_public.mp4"`, w.Header().Get("Content-Disposition"))
		assert.Empty(t, w.Header().Get("X-Oss-Request-Id"))
	})
	t.Run("the stored task still has the upstream's id", func(t *testing.T) {
		var stored model.Task
		require.NoError(t, db.Where("task_id = ?", "task_public").First(&stored).Error)
		assert.Equal(t, upstreamID, stored.GetUpstreamTaskID())
		assert.True(t, strings.Contains(string(stored.Data), resellerURL))
	})
}
