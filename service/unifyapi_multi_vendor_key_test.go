/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"testing"

	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// UNIFYAPI-FORK: one key may hold several vendors (operator decision
// 2026-12-23, Kingdee calling GLM and Gemini on one key).

func TestTokenVendorListsHaveOneStoredSpelling(t *testing.T) {
	for input, want := range map[string]string{
		"":                       "",
		" , ,":                   "",
		"zai":                    "zai",
		"zai,google":             "google,zai",
		" google , zai ,zai,":    "google,zai",
		"zai,anthropic-cvp,zai":  "anthropic-cvp,zai",
		"openai,anthropic,zai":   "anthropic,openai,zai",
		"google,zai,google,zai,": "google,zai",
	} {
		assert.Equal(t, want, FormatTokenVendors(ParseTokenVendors(input)), "%q", input)
	}
	assert.Empty(t, ParseTokenVendors(""), "an all-models key holds no vendor ids")
	assert.Equal(t, []string{"zai"}, ParseTokenVendors("zai"), "a single-vendor key written before lists is a list of one")
}

func TestAMultiVendorKeyCallsEachOfItsVendorsAndNothingElse(t *testing.T) {
	ratio_setting.InitRatioSettings()
	for _, tc := range []struct {
		key, model string
		want       bool
	}{
		{"google,zai", "glm-5", true},
		{"google,zai", "gemini-3.1-pro-preview", true},
		{"google,zai", "gpt-5.4", false},
		{"google,zai", "claude-opus-5", false},
		{"google,zai", "house-model-1", false},
		{"anthropic,openai", "claude-mythos-5-1", false},
		// Legacy rows behave exactly as before.
		{"zai", "glm-5", true},
		{"zai", "gemini-3.1-pro-preview", false},
		{"", "gemini-3.1-pro-preview", true},
		{"", "house-model-1", true},
	} {
		assert.Equal(t, tc.want, TokenVendorAllowsModel(tc.key, tc.model), "%q -> %s", tc.key, tc.model)
	}
}

// Anthropic and Anthropic CVP may share a key because no model belongs to
// both: ModelTokenVendor gives each model one vendor, Mythos and CVP editions
// go to CVP, and neither routing nor pricing reads the key's vendors. Should a
// model ever be claimed by both, this fails and the combination needs a rule.
func TestAnthropicAndAnthropicCVPNeverClaimTheSameModel(t *testing.T) {
	ratio_setting.InitRatioSettings()
	both := FormatTokenVendors([]string{"anthropic", TokenVendorAnthropicCVP})
	models := []string{"claude-mythos-5-1", "claude-opus-5-cvp", "claude-opus-5", "claude-sonnet-5-5", "anthropic/claude-mythos-5-1"}
	for _, entry := range ratio_setting.CompiledCatalog() {
		models = append(models, entry.Model)
	}
	for _, model := range models {
		allowedByAnthropic := TokenVendorAllowsModel("anthropic", model)
		allowedByCVP := TokenVendorAllowsModel(TokenVendorAnthropicCVP, model)
		require.False(t, allowedByAnthropic && allowedByCVP, "%s is claimed by both Anthropic and Anthropic CVP", model)
		assert.Equal(t, allowedByAnthropic || allowedByCVP, TokenVendorAllowsModel(both, model), model)
	}
	assert.True(t, TokenVendorAllowsModel(both, "claude-mythos-5-1"))
	assert.True(t, TokenVendorAllowsModel(both, "claude-opus-5"))
	assert.False(t, TokenVendorAllowsModel(both, "gpt-5.4"))
}

func TestTokenVendorNamesFollowThePickerOrder(t *testing.T) {
	assert.Equal(t, "Google, Zhipu GLM", TokenVendorNames("google,zai"))
	assert.Equal(t, "Anthropic, Anthropic CVP", TokenVendorNames("anthropic-cvp,anthropic"))
	assert.Equal(t, "Zhipu GLM", TokenVendorNames("zai"))
	assert.Equal(t, "Zhipu GLM, retired-vendor", TokenVendorNames("retired-vendor,zai"), "an id no longer listed is still shown")
	assert.Empty(t, TokenVendorNames(""))
}
