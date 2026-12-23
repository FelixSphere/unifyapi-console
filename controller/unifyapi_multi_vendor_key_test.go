/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"database/sql"
	"net/http"
	"os"
	"strings"
	"testing"

	"gorm.io/gorm"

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

func TestUpdatingAMultiVendorKeyChecksOnlyTheVendorsItAdds(t *testing.T) {
	db := setupTokenControllerTestDB(t)
	routeForTokenVendorTest(t, db, "Kingdee", "glm-5", "gemini-3.1-pro-preview", "gpt-4o")
	key := seedToken(t, db, 1, "kingdee", "multivendorkeymultivendorkeymultivendorkeymultiv")
	// xai routed for this group when the key was made and no longer does.
	require.NoError(t, db.Model(key).Update("vendor", "xai,zai").Error)

	update := func(vendor string) tokenAPIResponse {
		ctx, response := tokenVendorContext(t, http.MethodPut, map[string]any{
			"id": key.Id, "name": "kingdee", "expired_time": -1, "unlimited_quota": true, "group": "Kingdee", "vendor": vendor,
		}, "Kingdee")
		UpdateToken(ctx)
		return response()
	}
	vendorOf := func() string {
		var token model.Token
		require.NoError(t, db.First(&token, key.Id).Error)
		return token.Vendor
	}

	require.True(t, update("zai,xai").Success, "resending the same vendors in another order keeps the key")
	assert.Equal(t, "xai,zai", vendorOf())

	require.True(t, update("zai,xai,google").Success, "a held vendor is not re-checked when another is added")
	assert.Equal(t, "google,xai,zai", vendorOf())

	assert.False(t, update("zai,deepseek").Success, "an added vendor must be routable")
	assert.Equal(t, "google,xai,zai", vendorOf())

	require.True(t, update("zai").Success, "dropping vendors only narrows the key")
	assert.Equal(t, "zai", vendorOf())

	assert.False(t, update("").Success, "a customer still cannot turn it into an all-models key")
	assert.Equal(t, "zai", vendorOf())
}

// The vendor column held one id in varchar(64); a list of every vendor is
// about 100 characters. Existing rows must survive the widening unchanged.
func TestTheVendorColumnWidensWithoutTouchingExistingKeys(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		runVendorColumnWideningTest(t, openTokenControllerTestDB(t), "sqlite")
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("set TEST_POSTGRES_DSN to run the postgres widening test")
		}
		db, managed := openTokenControllerExternalDB(t, "postgres", dsn)
		*managed = true
		runVendorColumnWideningTest(t, db, "postgres")
	})
}

type vendor64Token struct {
	Id          int    `gorm:"primaryKey"`
	UserId      int    `gorm:"index"`
	Key         string `gorm:"column:key;type:char(48);uniqueIndex"`
	Name        string `gorm:"index"`
	ExpiredTime int64  `gorm:"bigint;default:-1"`
	Vendor      string `gorm:"type:varchar(64);default:''"`
}

func (vendor64Token) TableName() string { return "tokens" }

func runVendorColumnWideningTest(t *testing.T, db *gorm.DB, dialect string) {
	require.NoError(t, db.AutoMigrate(&vendor64Token{}))
	for _, row := range []struct{ key, vendor string }{
		{strings.Repeat("s", 48), "zai"},
		{strings.Repeat("l", 48), ""},
	} {
		token := vendor64Token{UserId: 7, Key: row.key, Name: "vendor " + row.vendor, ExpiredTime: -1, Vendor: row.vendor}
		require.NoError(t, db.Create(&token).Error)
	}

	migrateTokenControllerTestDB(t, db)

	switch dialect {
	case "sqlite":
		assert.Equal(t, "varchar(255)", getSQLiteColumnType(t, db, "tokens", "vendor"))
	case "postgres":
		var maxLength sql.NullInt64
		require.NoError(t, db.Raw(`SELECT character_maximum_length FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = 'tokens' AND column_name = 'vendor'`).Row().Scan(&maxLength))
		assert.Equal(t, int64(255), maxLength.Int64)
	}
	var single, legacy model.Token
	require.NoError(t, db.Where("name = ?", "vendor zai").First(&single).Error)
	assert.Equal(t, "zai", single.Vendor)
	require.NoError(t, db.Where("name = ?", "vendor ").First(&legacy).Error)
	assert.Empty(t, legacy.Vendor)

	all := service.FormatTokenVendors([]string{"anthropic", service.TokenVendorAnthropicCVP, "openai", "google", "zai",
		"moonshotai", "deepseek", "alibaba", "minimax", "xai", "bytedance", "typesafe"})
	require.Greater(t, len(all), 64)
	require.NoError(t, db.Model(&single).Update("vendor", all).Error)
	require.NoError(t, db.First(&single, single.Id).Error)
	assert.Equal(t, all, single.Vendor)
}
