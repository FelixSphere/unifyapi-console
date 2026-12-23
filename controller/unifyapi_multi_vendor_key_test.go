/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"fmt"
	"net/http"
	"testing"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UNIFYAPI-FORK: one key may hold several vendors (operator decision
// 2026-12-23). See service/unifyapi_token_vendor.go.

func createVendorKey(t *testing.T, group, name, vendor string) tokenAPIResponse {
	t.Helper()
	ctx, response := tokenVendorContext(t, http.MethodPost,
		map[string]any{"name": name, "expired_time": -1, "unlimited_quota": true, "vendor": vendor}, group)
	AddToken(ctx)
	return response()
}

func storedVendorOf(t *testing.T, db *gorm.DB, name string) (string, bool) {
	t.Helper()
	var token model.Token
	if err := db.Where("name = ?", name).First(&token).Error; err != nil {
		return "", false
	}
	return token.Vendor, true
}

func TestACustomerCreatesOneKeyForSeveralVendors(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	routeForTokenVendorTest(t, db, "Kingdee", "glm-5", "gemini-3.1-pro-preview", "gpt-4o")

	decoded := createVendorKey(t, "Kingdee", "glm-and-gemini", " zai, google ,zai")
	require.True(t, decoded.Success, decoded.Message)
	vendor, found := storedVendorOf(t, db, "glm-and-gemini")
	require.True(t, found)
	assert.Equal(t, "google,zai", vendor, "stored sorted and deduplicated")

	decoded = createVendorKey(t, "Kingdee", "with-unroutable", "zai,xai")
	assert.False(t, decoded.Success, "one vendor the group cannot route refuses the whole key")
	_, found = storedVendorOf(t, db, "with-unroutable")
	assert.False(t, found)

	for _, vendor := range []string{"zai,no-such-vendor", ",", " , "} {
		decoded = createVendorKey(t, "Kingdee", "bad "+vendor, vendor)
		assert.False(t, decoded.Success, "%q", vendor)
		_, found = storedVendorOf(t, db, "bad "+vendor)
		assert.False(t, found, "%q", vendor)
	}
}

// A group that routes both Claude and Mythos may hold both on one key; a group
// that routes no Mythos still cannot add CVP alongside Anthropic.
func TestAnthropicAndCVPOnOneKeyNeedACVPRoute(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	originalExtra := ratio_setting.ExtraModels2JSONString()
	require.NoError(t, ratio_setting.UpdateExtraModelsByJSONString(`{"claude-mythos-5-1":{"input_usd":25,"output_usd":125,"vendor":"anthropic"}}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateExtraModelsByJSONString(originalExtra)) })
	routeForTokenVendorTest(t, db, "Vip User", "claude-opus-5", "claude-mythos-5-1")
	routeForTokenVendorTest(t, db, "default", "claude-opus-5")

	both := "anthropic," + service.TokenVendorAnthropicCVP
	require.True(t, createVendorKey(t, "Vip User", "vip-both", both).Success)
	vendor, _ := storedVendorOf(t, db, "vip-both")
	assert.Equal(t, both, vendor)

	assert.False(t, createVendorKey(t, "default", "default-both", both).Success)
	_, found := storedVendorOf(t, db, "default-both")
	assert.False(t, found)
}

// Several vendors are for new keys only (operator, 2026-12-23): no edit may
// turn a key into a multi-vendor set it did not already have.
func TestAnExistingKeyCannotBecomeMultiVendor(t *testing.T) {
	require.NoError(t, i18n.Init())
	db := setupTokenControllerTestDB(t)
	routeForTokenVendorTest(t, db, "Kingdee", "glm-5", "gemini-3.1-pro-preview", "gpt-4o")
	single := seedToken(t, db, 1, "single", "singlevendorkeysinglevendorkeysinglevendorkeysi")
	require.NoError(t, db.Model(single).Update("vendor", "zai").Error)
	legacy := seedToken(t, db, 1, "legacy", "legacyallmodelslegacyallmodelslegacyallmodelsle")
	multi := seedToken(t, db, 1, "multi", "multivendorkeymultivendorkeymultivendorkeymultiv")
	require.NoError(t, db.Model(multi).Update("vendor", "google,zai").Error)

	update := func(id int, vendor *string) tokenAPIResponse {
		body := map[string]any{"id": id, "name": "renamed", "expired_time": -1, "unlimited_quota": true, "group": "Kingdee"}
		if vendor != nil {
			body["vendor"] = *vendor
		}
		ctx, response := tokenVendorContext(t, http.MethodPut, body, "Kingdee")
		UpdateToken(ctx)
		return response()
	}
	vendorOf := func(id int) string {
		var token model.Token
		require.NoError(t, db.First(&token, id).Error)
		return token.Vendor
	}
	ptr := func(s string) *string { return &s }

	decoded := update(single.Id, ptr("zai,google"))
	assert.False(t, decoded.Success, "a single-vendor key cannot be widened to several")
	assert.Contains(t, decoded.Message, "cannot be changed to several vendors")
	assert.Equal(t, "zai", vendorOf(single.Id))
	require.True(t, update(single.Id, ptr("google")).Success, "changing to another single vendor works as before")
	assert.Equal(t, "google", vendorOf(single.Id))

	require.True(t, update(legacy.Id, nil).Success)
	assert.Empty(t, vendorOf(legacy.Id), "an all-models key is unchanged by an edit that names no vendor")
	assert.False(t, update(legacy.Id, ptr("google,zai")).Success, "an all-models key cannot be turned into a multi-vendor key")
	assert.Empty(t, vendorOf(legacy.Id))

	require.True(t, update(multi.Id, nil).Success)
	assert.Equal(t, "google,zai", vendorOf(multi.Id))
	require.True(t, update(multi.Id, ptr(" zai,google ")).Success, "a multi-vendor key keeps its own list, in any spelling")
	assert.Equal(t, "google,zai", vendorOf(multi.Id))
	assert.False(t, update(multi.Id, ptr("google,openai,zai")).Success, "nor can it gain a vendor")
	assert.False(t, update(multi.Id, ptr("openai,zai")).Success, "nor swap to another multi-vendor set")
	assert.Equal(t, "google,zai", vendorOf(multi.Id))
	assert.False(t, update(multi.Id, ptr("")).Success, "a customer still cannot turn it into an all-models key")
	require.True(t, update(multi.Id, ptr("zai")).Success, "narrowing to one vendor is an ordinary single-vendor edit")
	assert.Equal(t, "zai", vendorOf(multi.Id))
}

// tokens.vendor holds every vendor at once (operator, 2026-12-23: a customer
// wants one key for everything), and a list too long for the column is still
// refused rather than truncated.
func TestOneKeyHoldsEveryVendorAndAnOverlongListIsRefused(t *testing.T) {
	require.NoError(t, i18n.Init())
	db := setupTokenControllerTestDB(t)

	every := service.FormatTokenVendors([]string{
		"alibaba", "anthropic", "anthropic-cvp", "bytedance", "deepseek", "google",
		"minimax", "moonshotai", "openai", "typesafe", "xai", "zai",
	})
	for _, id := range service.ParseTokenVendors(every) {
		_, known := service.LookupTokenVendor(id)
		require.True(t, known, "%s must be a picker vendor", id)
	}
	ctx, response := tokenVendorContext(t, http.MethodPost, map[string]any{
		"name": "every", "expired_time": -1, "unlimited_quota": true, "vendor": every,
	}, "Kingdee")
	ctx.Set("role", common.RoleAdminUser)
	AddToken(ctx)
	require.True(t, response().Success)
	vendor, _ := storedVendorOf(t, db, "every")
	assert.Equal(t, every, vendor, "stored whole, not truncated")

	overlong := ""
	for i := 0; len(overlong) <= service.TokenVendorListMaxLength; i++ {
		overlong += fmt.Sprintf("vendor%03d,", i)
	}
	ctx, response = tokenVendorContext(t, http.MethodPost, map[string]any{
		"name": "too-many", "expired_time": -1, "unlimited_quota": true, "vendor": overlong,
	}, "Kingdee")
	ctx.Set("role", common.RoleAdminUser)
	AddToken(ctx)
	decoded := response()
	assert.False(t, decoded.Success)
	assert.Contains(t, decoded.Message, "Too many vendors")
	_, found := storedVendorOf(t, db, "too-many")
	assert.False(t, found)
}
