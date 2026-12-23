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
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UNIFYAPI-FORK: one key may hold several vendors (operator decision
// 2026-12-23): it calls each of their models and is refused any other, by the
// names of all its vendors.

const vendorMultiKey = "vendormultikeyvendormultikeyvendormultikeyvendorm"

func TestAMultiVendorKeyCallsEveryVendorItHolds(t *testing.T) {
	f := setupTokenVendorFixture(t)
	token := &model.Token{UserId: f.userId, Key: vendorMultiKey, Name: "multi-key", Vendor: "openai,zai",
		Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}
	require.NoError(t, f.db.Create(token).Error)

	for _, modelName := range []string{vendorTestOpenAIOne, vendorTestGLM} {
		recorder := sendChat(t, f, vendorMultiKey, modelName)
		assert.Equal(t, http.StatusOK, recorder.Code, "%s: %s", modelName, recorder.Body.String())
	}

	recorder := sendChat(t, f, vendorMultiKey, "gemini-3.5-flash")
	assert.Equal(t, http.StatusForbidden, recorder.Code)
	assert.Contains(t, recorder.Body.String(), "OpenAI, Zhipu GLM", "the refusal names every vendor the key holds")
	assert.Contains(t, recorder.Body.String(), "gemini-3.5-flash")
}
