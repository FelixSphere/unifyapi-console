/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UNIFYAPI-FORK: a vendor key calls only its vendor's models; a key with no
// vendor (every key made before 2026-12-11, and UnifyAI's all-models keys)
// calls what it called before.

const (
	vendorOpenAIKey     = "vendoropenaikeyvendoropenaikeyvendoropenaikeyvend"
	vendorLegacyKey     = "vendorlegacykeyvendorlegacykeyvendorlegacykeyvend"
	vendorStaffAllKey   = "vendorstaffallkeyvendorstaffallkeyvendorstaffallk"
	vendorTestOpenAIOne = "gpt-4o"
	vendorTestGLM       = "glm-5"
)

func setupTokenVendorFixture(t *testing.T) *rejectedLogFixture {
	t.Helper()
	f := setupRejectedLogFixture(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"UnifyAI":1}`))

	staff := &model.User{Username: "staff", Password: "not-a-real-password", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: service.TokenVendorExemptGroup, AffCode: "staff", AuthVersion: 1}
	require.NoError(t, f.db.Create(staff).Error)
	for _, token := range []*model.Token{
		{UserId: f.userId, Key: vendorOpenAIKey, Name: "openai-key", Vendor: "openai"},
		{UserId: f.userId, Key: vendorLegacyKey, Name: "legacy-key"},
		{UserId: staff.Id, Key: vendorStaffAllKey, Name: "staff-all"},
	} {
		token.Status, token.ExpiredTime, token.UnlimitedQuota = common.TokenStatusEnabled, -1, true
		require.NoError(t, f.db.Create(token).Error)
	}

	priority, weight := int64(0), uint(100)
	for _, ch := range []struct {
		id           int
		group, model string
	}{
		{9311, "default", vendorTestGLM},
		{9312, service.TokenVendorExemptGroup, vendorTestOpenAIOne},
		{9313, service.TokenVendorExemptGroup, vendorTestGLM},
	} {
		require.NoError(t, f.db.Create(&model.Channel{Id: ch.id, Type: constant.ChannelTypeOpenAI, Key: "upstream-key", Status: common.ChannelStatusEnabled,
			Name: "channel", Weight: &weight, Models: ch.model, Group: ch.group, Priority: &priority}).Error)
		require.NoError(t, f.db.Create(&model.Ability{Group: ch.group, Model: ch.model, ChannelId: ch.id, Enabled: true,
			Priority: &priority, Weight: weight}).Error)
	}
	return f
}

func sendChat(t *testing.T, f *rejectedLogFixture, key, modelName string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"model":"`+modelName+`","messages":[{"role":"user","content":"hi"}]}`))
	request.RemoteAddr = rejectedLogAllowedIP + ":40000"
	request.Header.Set("Authorization", "Bearer sk-"+key)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	f.engine.ServeHTTP(recorder, request)
	return recorder
}

func TestAVendorKeyCallsItsOwnVendorsModel(t *testing.T) {
	f := setupTokenVendorFixture(t)
	recorder := sendChat(t, f, vendorOpenAIKey, vendorTestOpenAIOne)
	assert.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
}

func TestAVendorKeyIsRefusedAnotherVendorsModelByName(t *testing.T) {
	f := setupTokenVendorFixture(t)
	recorder := sendChat(t, f, vendorOpenAIKey, vendorTestGLM)
	assert.Equal(t, http.StatusForbidden, recorder.Code)
	assert.Contains(t, recorder.Body.String(), "OpenAI", "the refusal names the key's vendor")
	assert.Contains(t, recorder.Body.String(), vendorTestGLM)
}

func TestAKeyWithNoVendorStillCallsEveryVendor(t *testing.T) {
	f := setupTokenVendorFixture(t)
	for _, key := range []string{vendorLegacyKey, vendorStaffAllKey} {
		for _, modelName := range []string{vendorTestOpenAIOne, vendorTestGLM} {
			recorder := sendChat(t, f, key, modelName)
			assert.Equal(t, http.StatusOK, recorder.Code, "%s -> %s: %s", key[:12], modelName, recorder.Body.String())
		}
	}
}
