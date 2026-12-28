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

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelTokenVendorDerivation(t *testing.T) {
	for model, want := range map[string]string{
		// Catalogue Vendor set.
		"claude-opus-5":           "anthropic",
		"gpt-5.4":                 "openai",
		"gemini-3.1-pro-preview":  "google",
		"nano-banana-pro-preview": "google",
		"glm-5":                   "zai",
		"kimi-k3":                 "moonshotai",
		"deepseek-v4-pro":         "deepseek",
		"qwen3.7-max":             "alibaba",
		"MiniMax-M2.7":            "minimax",
		// Catalogued with an empty Vendor: the name decides.
		"claude-sonnet-5-5":  "anthropic",
		"gpt-6-luna":         "openai",
		"grok-4.7":           "xai",
		"kimi-k3.1-pro":      "moonshotai",
		"seedance-2.0":       "bytedance",
		"seedance-2.6-flash": "bytedance",
		"happyhorse-1.1-t2v": "alibaba",
		"jev-1.13":           "typesafe",
		// Not catalogued at all.
		"glm-5.4":                "zai",
		"claude-opus-5-thinking": "anthropic",
		// Anthropic CVP is its own vendor, never Anthropic.
		"claude-mythos-5-1":   TokenVendorAnthropicCVP,
		"claude-mythos-5-2":   TokenVendorAnthropicCVP,
		"claude-opus-5-cvp":   TokenVendorAnthropicCVP,
		"claude-sonnet-5-cvp": TokenVendorAnthropicCVP,
		// Google's embeddings share OpenAI's family name.
		"text-embedding-004":              "google",
		"text-embedding-005":              "google",
		"text-multilingual-embedding-002": "google",
		"text-embedding-3-small":          "openai",
		"text-moderation-stable":          "openai",
		"text-moderation-latest":          "openai",
		"omni-moderation-latest":          "openai",
		// A provider prefix is stripped before the family is read.
		"google/gemini-3-pro":         "google",
		"anthropic/claude-opus-5":     "anthropic",
		"openai/gpt-5.4":              "openai",
		"x-ai/grok-4.7":               "xai",
		"moonshotai/kimi-k3":          "moonshotai",
		"z-ai/glm-5":                  "zai",
		"anthropic/claude-mythos-5-1": TokenVendorAnthropicCVP,
		"acme/house-model-1":          "",
		// Unplaceable: no vendor key can call it.
		"house-model-1": "",
		"":              "",
	} {
		assert.Equal(t, want, ModelTokenVendor(model), model)
	}
}

// A catalogued model with no vendor would be priced and routable yet callable
// by no customer key. Every compiled row must land somewhere.
func TestEveryCataloguedModelHasATokenVendor(t *testing.T) {
	for _, entry := range ratio_setting.CompiledCatalog() {
		assert.NotEmpty(t, ModelTokenVendor(entry.Model), "%s has no token vendor; add a family prefix", entry.Model)
	}
}

func TestTokenVendorAllowsModel(t *testing.T) {
	assert.True(t, TokenVendorAllowsModel("zai", "glm-5"))
	assert.False(t, TokenVendorAllowsModel("zai", "gpt-5.4"))
	assert.False(t, TokenVendorAllowsModel("anthropic", "claude-mythos-5-1"), "an Anthropic key must not reach Mythos")
	assert.True(t, TokenVendorAllowsModel(TokenVendorAnthropicCVP, "claude-mythos-5-1"))
	assert.False(t, TokenVendorAllowsModel("openai", "house-model-1"))
	assert.True(t, TokenVendorAllowsModel("", "house-model-1"), "a key with no vendor is unchanged")
	assert.True(t, TokenVendorAllowsModel("", "claude-mythos-5-1"))
}

func TestOnlyUnifyAIAndAdminsMayCreateAllModelsKeys(t *testing.T) {
	assert.Equal(t, "UnifyAI", TokenVendorExemptGroup)
	assert.True(t, MayCreateAllModelsKey("UnifyAI", common.RoleCommonUser), "UnifyAI staff")
	assert.True(t, MayCreateAllModelsKey("Vip User", common.RoleRootUser), "production's root is in Vip User")
	assert.True(t, MayCreateAllModelsKey("default", common.RoleAdminUser), "an admin in any group")
	for _, group := range []string{"default", "Kingdee", "Vip User", "unifyai", ""} {
		assert.False(t, MayCreateAllModelsKey(group, common.RoleCommonUser), group)
		assert.False(t, MayCreateAllModelsKey(group, common.RoleGuestUser), group)
	}
}

func TestSummarizeVendorDiscount(t *testing.T) {
	uniform := SummarizeVendorDiscount(map[string]float64{"glm-5": 0.88, "glm-5.1": 0.88})
	assert.Equal(t, VendorDiscount{Ratio: 0.88}, uniform)

	mixed := SummarizeVendorDiscount(map[string]float64{"grok-4.6": 0.85, "grok-4.5": 0.85, "grok-4.7": 0.9})
	assert.Equal(t, 0.85, mixed.Ratio)
	assert.Equal(t, []VendorModelRatio{{Model: "grok-4.7", Ratio: 0.9}}, mixed.Exceptions)

	tie := SummarizeVendorDiscount(map[string]float64{"a": 1, "b": 0.9})
	assert.Equal(t, 0.9, tie.Ratio, "a tie shows the lower ratio")
	assert.Equal(t, []VendorModelRatio{{Model: "a", Ratio: 1}}, tie.Exceptions)
}

// installProductionLikePricing: default 0.85, customer groups 1, and Kingdee's
// per-model contract.
func installProductionLikePricing(t *testing.T) {
	t.Helper()
	ratio_setting.InitRatioSettings()
	originalRatios := ratio_setting.GroupRatio2JSONString()
	originalDiscounts := ratio_setting.GroupModelDiscount2JSONString()
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":0.85,"Kingdee":1,"Chinhin":1,"Vip User":1,"UnifyAI":1}`))
	require.NoError(t, ratio_setting.UpdateGroupModelDiscountByJSONString(`{
		"Kingdee": {"glm-5":0.88, "glm-5.1":0.88, "gpt-5.4":0.85, "grok-4.6":0.85, "grok-4.7":0.9, "claude-opus-5":0.85}
	}`))
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(originalRatios))
		require.NoError(t, ratio_setting.UpdateGroupModelDiscountByJSONString(originalDiscounts))
	})
}

func offerById(offers []VendorOffer) map[string]VendorOffer {
	out := make(map[string]VendorOffer, len(offers))
	for _, offer := range offers {
		out[offer.Id] = offer
	}
	return out
}

func TestVendorOffersShowTheCustomersOwnDiscount(t *testing.T) {
	installProductionLikePricing(t)
	routable := []string{"glm-5", "glm-5.1", "grok-4.6", "grok-4.7", "gpt-5.4", "claude-opus-5"}

	kingdee := offerById(VendorOffersFor("Kingdee", routable))
	assert.Equal(t, VendorDiscount{Ratio: 0.88}, kingdee["zai"].Discount)
	assert.Equal(t, VendorDiscount{Ratio: 0.85, Exceptions: []VendorModelRatio{{Model: "grok-4.7", Ratio: 0.9}}}, kingdee["xai"].Discount)
	assert.Equal(t, []string{"grok-4.7", "grok-4.6"}, kingdee["xai"].Models, "newest first")

	plain := offerById(VendorOffersFor("default", routable))
	for _, id := range []string{"zai", "xai", "openai", "anthropic"} {
		assert.Equal(t, VendorDiscount{Ratio: 0.85}, plain[id].Discount, id)
	}
	vip := offerById(VendorOffersFor("Vip User", routable))
	assert.Equal(t, VendorDiscount{Ratio: 1}, vip["anthropic"].Discount)
}

// The visibility rule: a vendor is offered only to a group that can route at
// least one of its models. That alone keeps Anthropic CVP private.
func TestAnthropicCVPIsOfferedOnlyWhereItRoutes(t *testing.T) {
	installProductionLikePricing(t)

	without := offerById(VendorOffersFor("Kingdee", []string{"claude-opus-5", "glm-5"}))
	assert.NotContains(t, without, TokenVendorAnthropicCVP)
	assert.NotContains(t, without, "openai", "a vendor with no routable model is not offered")

	with := offerById(VendorOffersFor("Vip User", []string{"claude-opus-5", "claude-mythos-5-1", "claude-opus-5-cvp"}))
	require.Contains(t, with, TokenVendorAnthropicCVP)
	assert.Equal(t, []string{"claude-mythos-5-1", "claude-opus-5-cvp"}, with[TokenVendorAnthropicCVP].Models)
	assert.Equal(t, []string{"claude-opus-5"}, with["anthropic"].Models, "Mythos and CVP are not Anthropic models")
}
