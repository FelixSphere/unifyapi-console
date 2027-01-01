/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UNIFYAPI-FORK: English is the base language of every message an API caller
// can receive. A caller who sent no Accept-Language and set no language in the
// console must never be refused in Chinese; customers abroad could not read
// "您的 IP 不在令牌允许访问的列表中" and had no way to act on it.

var hanCharacters = regexp.MustCompile(`\p{Han}`)

func TestRelayRefusalsAreEnglishByDefault(t *testing.T) {
	f := setupRejectedLogFixture(t)

	past := time.Now().Add(-time.Hour).Unix()
	tokens := []model.Token{
		{Key: "englishexpiredkeyenglishexpiredkeyenglishexpire", Name: "expired", Status: common.TokenStatusEnabled,
			ExpiredTime: past, UnlimitedQuota: true},
		{Key: "englishexhaustedkeyenglishexhaustedkeyenglishex", Name: "exhausted", Status: common.TokenStatusEnabled,
			ExpiredTime: -1, RemainQuota: 0},
		{Key: "englishdisabledkeyenglishdisabledkeyenglishdisa", Name: "disabled", Status: common.TokenStatusDisabled,
			ExpiredTime: -1, UnlimitedQuota: true},
		{Key: "englishforeigngroupkeyenglishforeigngroupkeyeng", Name: "foreign-group", Status: common.TokenStatusEnabled,
			ExpiredTime: -1, UnlimitedQuota: true, Group: "elsewhere"},
		{Key: "englishmodellimitkeyenglishmodellimitkeyenglish", Name: "model-limit", Status: common.TokenStatusEnabled,
			ExpiredTime: -1, UnlimitedQuota: true, ModelLimitsEnabled: true, ModelLimits: "some-other-model"},
	}
	for i := range tokens {
		tokens[i].UserId = f.userId
		require.NoError(t, f.db.Create(&tokens[i]).Error)
	}

	cases := []struct {
		name     string
		key      string
		clientIP string
		model    string
	}{
		{"unknown key", "englishnosuchkeyenglishnosuchkeyenglishnosuchk", rejectedLogAllowedIP, "gpt-4o"},
		{"ip allowlist", rejectedLogFencedKey, rejectedLogStrangerIP, "gpt-4o"},
		{"expired key", tokens[0].Key, rejectedLogAllowedIP, "gpt-4o"},
		{"exhausted key", tokens[1].Key, rejectedLogAllowedIP, "gpt-4o"},
		{"disabled key", tokens[2].Key, rejectedLogAllowedIP, "gpt-4o"},
		{"group not usable", tokens[3].Key, rejectedLogAllowedIP, "gpt-4o"},
		{"model not allowed by the key", tokens[4].Key, rejectedLogAllowedIP, "gpt-4o"},
		{"specific channel as a non-admin", rejectedLogOwnerKey + "-9301", rejectedLogAllowedIP, "gpt-4o"},
		{"model not served in the group", rejectedLogOwnerKey, rejectedLogAllowedIP, "claude-held"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
				strings.NewReader(`{"model":"`+tc.model+`","messages":[]}`))
			request.RemoteAddr = tc.clientIP + ":40000"
			request.Header.Set("Authorization", "Bearer sk-"+tc.key)
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			f.engine.ServeHTTP(recorder, request)

			require.GreaterOrEqual(t, recorder.Code, http.StatusBadRequest, "the request must be refused: %s", recorder.Body.String())
			var body struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body), recorder.Body.String())
			require.NotEmpty(t, body.Error.Message)
			assert.False(t, hanCharacters.MatchString(recorder.Body.String()),
				"refusal must be English, got %s", recorder.Body.String())
		})
	}

	for _, row := range f.logs(t) {
		assert.False(t, hanCharacters.MatchString(row.Content),
			"the refusal written to the owner's usage log must be English, got %q", row.Content)
	}
}
