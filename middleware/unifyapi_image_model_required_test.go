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

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func sendImage(t *testing.T, key, body string) *httptest.ResponseRecorder {
	t.Helper()
	engine := gin.New()
	engine.POST("/v1/images/generations", TokenAuth(), Distribute(), func(c *gin.Context) { c.Status(http.StatusOK) })
	request := httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(body))
	request.RemoteAddr = rejectedLogAllowedIP + ":40000"
	request.Header.Set("Authorization", "Bearer sk-"+key)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	return recorder
}

// A customer's connectivity check posts `{}`. It used to come back as a 403
// about dall-e, which reads as a problem with the key.
func TestAnImageRequestWithoutAModelIsToldSo(t *testing.T) {
	setupTokenVendorFixture(t)
	for _, key := range []string{vendorOpenAIKey, vendorLegacyKey} {
		for _, body := range []string{`{}`, `{"prompt":"a red bicycle"}`} {
			recorder := sendImage(t, key, body)
			assert.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
			assert.Contains(t, strings.ToLower(recorder.Body.String()), "model name")
			assert.NotContains(t, recorder.Body.String(), "dall-e")
		}
	}
}

// Naming the model keeps today's behaviour, the vendor check included.
func TestAnImageRequestWithAModelIsStillCheckedAgainstTheKey(t *testing.T) {
	setupTokenVendorFixture(t)
	recorder := sendImage(t, vendorOpenAIKey, `{"model":"gemini-3.1-flash-image","prompt":"a red bicycle"}`)
	assert.Equal(t, http.StatusForbidden, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), "gemini-3.1-flash-image")
}
