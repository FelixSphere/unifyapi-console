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
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// routeForTokenVendorTest gives group enabled abilities for models, which is
// what decides the vendors its logins may bind a key to.
func routeForTokenVendorTest(t *testing.T, db *gorm.DB, group string, models ...string) {
	t.Helper()
	ratio_setting.InitRatioSettings()
	// InitLogDB is what sets the dialect's quoting of the reserved `group`
	// column that abilities queries use.
	previousLogDB := model.LOG_DB
	t.Setenv("LOG_SQL_DSN", "")
	require.NoError(t, model.InitLogDB())
	t.Cleanup(func() { model.LOG_DB = previousLogDB })
	require.NoError(t, db.AutoMigrate(&model.Ability{}))
	for i, name := range models {
		require.NoError(t, db.Create(&model.Ability{Group: group, Model: name, ChannelId: 7000 + i, Enabled: true}).Error)
	}
}

func tokenVendorContext(t *testing.T, method string, body any, group string) (*gin.Context, func() tokenAPIResponse) {
	t.Helper()
	ctx, recorder := newAuthenticatedContext(t, method, "/api/token/", body, 1)
	ctx.Set("group", group)
	return ctx, func() tokenAPIResponse { return decodeAPIResponse(t, recorder) }
}

type tokenVendorList struct {
	Vendors          []service.VendorOffer `json:"vendors"`
	AllModelsAllowed bool                  `json:"all_models_allowed"`
}

func getVendorList(t *testing.T, group string) tokenVendorList {
	t.Helper()
	ctx, response := tokenVendorContext(t, http.MethodGet, nil, group)
	GetSelfTokenVendors(ctx)
	decoded := response()
	require.True(t, decoded.Success, decoded.Message)
	var list tokenVendorList
	require.NoError(t, common.Unmarshal(decoded.Data, &list))
	return list
}

func vendorIds(list tokenVendorList) []string {
	ids := make([]string, 0, len(list.Vendors))
	for _, vendor := range list.Vendors {
		ids = append(ids, vendor.Id)
	}
	return ids
}

func TestTheVendorListOffersAllModelsOnlyToTheExemptGroup(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	routeForTokenVendorTest(t, db, "default", "gpt-4o", "glm-5")
	// Mythos is priced outside the catalogue, as on production, and its
	// free-text vendor says Anthropic: the CVP rule must still win.
	originalExtra := ratio_setting.ExtraModels2JSONString()
	require.NoError(t, ratio_setting.UpdateExtraModelsByJSONString(`{"claude-mythos-5-1":{"input_usd":25,"output_usd":125,"vendor":"anthropic"}}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateExtraModelsByJSONString(originalExtra)) })
	routeForTokenVendorTest(t, db, service.TokenVendorExemptGroup, "gpt-4o", "claude-mythos-5-1")

	customer := getVendorList(t, "default")
	assert.False(t, customer.AllModelsAllowed)
	assert.Equal(t, []string{"openai", "zai"}, vendorIds(customer))
	assert.NotContains(t, vendorIds(customer), service.TokenVendorAnthropicCVP)

	staff := getVendorList(t, service.TokenVendorExemptGroup)
	assert.True(t, staff.AllModelsAllowed)
	assert.Contains(t, vendorIds(staff), service.TokenVendorAnthropicCVP, "where Mythos routes, CVP is offered")
}

func TestACustomerCannotCreateAKeyWithoutAVendor(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	routeForTokenVendorTest(t, db, "default", "gpt-4o")

	for _, body := range []map[string]any{
		{"name": "omitted", "expired_time": -1, "unlimited_quota": true},
		{"name": "empty", "expired_time": -1, "unlimited_quota": true, "vendor": ""},
	} {
		ctx, response := tokenVendorContext(t, http.MethodPost, body, "default")
		AddToken(ctx)
		assert.False(t, response().Success, body["name"])
	}
	var count int64
	require.NoError(t, db.Model(&model.Token{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestTheExemptGroupMayCreateAnAllModelsKey(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	ctx, response := tokenVendorContext(t, http.MethodPost,
		map[string]any{"name": "staff", "expired_time": -1, "unlimited_quota": true}, service.TokenVendorExemptGroup)
	AddToken(ctx)
	decoded := response()
	require.True(t, decoded.Success, decoded.Message)

	var token model.Token
	require.NoError(t, db.Where("name = ?", "staff").First(&token).Error)
	assert.Empty(t, token.Vendor)
}

func TestACustomerKeyIsBoundToARoutableVendorOnly(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	routeForTokenVendorTest(t, db, "default", "glm-5")

	ctx, response := tokenVendorContext(t, http.MethodPost,
		map[string]any{"name": "glm", "expired_time": -1, "unlimited_quota": true, "vendor": "zai"}, "default")
	AddToken(ctx)
	decoded := response()
	require.True(t, decoded.Success, decoded.Message)
	var token model.Token
	require.NoError(t, db.Where("name = ?", "glm").First(&token).Error)
	assert.Equal(t, "zai", token.Vendor)

	for _, vendor := range []string{service.TokenVendorAnthropicCVP, "openai", "no-such-vendor"} {
		ctx, response := tokenVendorContext(t, http.MethodPost,
			map[string]any{"name": vendor, "expired_time": -1, "unlimited_quota": true, "vendor": vendor}, "default")
		AddToken(ctx)
		assert.False(t, response().Success, vendor)
	}
}

func TestUpdatingAKeyKeepsOrChangesItsVendorButACustomerCannotClearIt(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	routeForTokenVendorTest(t, db, "default", "glm-5", "gpt-4o")
	vendorKey := seedToken(t, db, 1, "glm", "vendorupdatekeyvendorupdatekeyvendorupdatekeyven")
	require.NoError(t, db.Model(vendorKey).Update("vendor", "zai").Error)
	legacyKey := seedToken(t, db, 1, "legacy", "legacyupdatekeylegacyupdatekeylegacyupdatekeyleg")

	update := func(id int, extra map[string]any) tokenAPIResponse {
		body := map[string]any{"id": id, "name": "renamed", "expired_time": -1, "unlimited_quota": true, "group": "default"}
		for k, v := range extra {
			body[k] = v
		}
		ctx, response := tokenVendorContext(t, http.MethodPut, body, "default")
		UpdateToken(ctx)
		return response()
	}
	vendorOf := func(id int) string {
		var token model.Token
		require.NoError(t, db.First(&token, id).Error)
		return token.Vendor
	}

	require.True(t, update(legacyKey.Id, nil).Success, "a key made before vendors can still be edited")
	assert.Empty(t, vendorOf(legacyKey.Id))

	require.True(t, update(vendorKey.Id, nil).Success)
	assert.Equal(t, "zai", vendorOf(vendorKey.Id), "not sending a vendor keeps it")

	assert.False(t, update(vendorKey.Id, map[string]any{"vendor": ""}).Success, "a customer cannot turn a vendor key into an all-models key")
	assert.Equal(t, "zai", vendorOf(vendorKey.Id))

	require.True(t, update(vendorKey.Id, map[string]any{"vendor": "openai"}).Success)
	assert.Equal(t, "openai", vendorOf(vendorKey.Id))
}

// Admin and root logins are exempt whatever their group: production's root is
// in "Vip User" and owns the automation keys.
func TestAdminsAndRootMayCreateAllModelsKeysInAnyGroup(t *testing.T) {
	for _, tc := range []struct {
		name  string
		role  int
		group string
		want  bool
	}{
		{"root in Vip User", common.RoleRootUser, "Vip User", true},
		{"admin in default", common.RoleAdminUser, "default", true},
		{"UnifyAI staff", common.RoleCommonUser, service.TokenVendorExemptGroup, true},
		{"customer in Vip User", common.RoleCommonUser, "Vip User", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupTokenControllerTestDB(t)
			routeForTokenVendorTest(t, db, tc.group, "gpt-4o")

			listCtx, listResponse := tokenVendorContext(t, http.MethodGet, nil, tc.group)
			listCtx.Set("role", tc.role)
			GetSelfTokenVendors(listCtx)
			var list tokenVendorList
			require.NoError(t, common.Unmarshal(listResponse().Data, &list))
			assert.Equal(t, tc.want, list.AllModelsAllowed)

			ctx, response := tokenVendorContext(t, http.MethodPost,
				map[string]any{"name": "all", "expired_time": -1, "unlimited_quota": true}, tc.group)
			ctx.Set("role", tc.role)
			AddToken(ctx)
			assert.Equal(t, tc.want, response().Success)
		})
	}
}
