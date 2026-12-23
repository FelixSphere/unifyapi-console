/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"sort"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/gin-gonic/gin"
	"strings"

	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

// UNIFYAPI-FORK: vendor-scoped API keys (operator decision 2026-12-11).
//
// A customer's key is bound to one or more model vendors and may call only
// those vendors' models (several since 2026-12-23). The vendor of a model is derived, never stored: a model
// added to a vendor later becomes callable by that vendor's keys without
// touching a key, and the derivation is the same at key creation, in the
// relay and in /v1/models.
//
// The `models` and `vendors` tables are empty on production, so they are not
// consulted. The order is:
//
//  1. Mythos and CVP editions of Claude form their own vendor, Anthropic CVP.
//     They are sold by request only, and putting them under "Anthropic" would
//     let every Anthropic key call them wherever a channel serves them.
//  2. The catalogue's Vendor (models.dev provider id, or the free-text vendor
//     of an admin-added price), when it names a vendor listed below.
//  3. The model name's family prefix. Half the catalogue has no Vendor
//     (gpt-6-luna, claude-sonnet-5-5, every grok, kimi-k3.1-pro), and models
//     priced outside the catalogue have none at all.
//
// A model none of these place has no vendor. It is offered under no vendor and
// no vendor key can call it; keys created before vendors existed still can.

const TokenVendorAnthropicCVP = "anthropic-cvp"

// TokenVendorExemptGroup is the one group that may still create a key with no
// vendor, which calls every vendor's models. It is our own staff and
// automation (operator decision 2026-12-11); every other login gets
// vendor-only keys. Keys made before vendors existed keep working in any
// group until they are migrated.
const TokenVendorExemptGroup = "UnifyAI"

// MayCreateAllModelsKey is the whole exemption: the UnifyAI group, and admin
// or root logins whatever their group (production's root is in "Vip User" and
// owns our automation keys; operator decision 2026-12-11).
func MayCreateAllModelsKey(userGroup string, role int) bool {
	return userGroup == TokenVendorExemptGroup || role >= common.RoleAdminUser
}

type TokenVendor struct {
	Id   string
	Name string
}

// tokenVendors is also the display order of the key-creation picker.
var tokenVendors = []TokenVendor{
	{Id: "anthropic", Name: "Anthropic"},
	{Id: TokenVendorAnthropicCVP, Name: "Anthropic CVP"},
	{Id: "openai", Name: "OpenAI"},
	{Id: "google", Name: "Google"},
	{Id: "zai", Name: "Zhipu GLM"},
	{Id: "moonshotai", Name: "Moonshot Kimi"},
	{Id: "deepseek", Name: "DeepSeek"},
	{Id: "alibaba", Name: "Alibaba Qwen"},
	{Id: "minimax", Name: "MiniMax"},
	{Id: "xai", Name: "xAI"},
	{Id: "bytedance", Name: "ByteDance Seed"},
	{Id: "typesafe", Name: "TypeSafe"},
}

// catalogueVendorAliases maps the catalogue's vendor spellings, which include
// free text typed for admin-added prices, onto the ids above.
var catalogueVendorAliases = map[string]string{
	"anthropic":     "anthropic",
	"openai":        "openai",
	"azure":         "openai",
	"google":        "google",
	"google-vertex": "google",
	"vertex":        "google",
	"gemini":        "google",
	"zai":           "zai",
	"z.ai":          "zai",
	"zhipu":         "zai",
	"zhipuai":       "zai",
	"glm":           "zai",
	"moonshotai":    "moonshotai",
	"moonshot":      "moonshotai",
	"kimi":          "moonshotai",
	"deepseek":      "deepseek",
	"alibaba":       "alibaba",
	"alibaba-cn":    "alibaba",
	"qwen":          "alibaba",
	"dashscope":     "alibaba",
	"minimax":       "minimax",
	"xai":           "xai",
	"bytedance":     "bytedance",
	"byteplus":      "bytedance",
	"volcengine":    "bytedance",
	"doubao":        "bytedance",
	"typesafe":      "typesafe",
}

var modelFamilyPrefixes = []struct {
	prefix string
	vendor string
}{
	{"claude", "anthropic"},
	{"gpt-", "openai"},
	{"chatgpt", "openai"},
	{"o1", "openai"},
	{"o3", "openai"},
	{"o4-", "openai"},
	{"dall-e", "openai"},
	{"sora", "openai"},
	// Google's text-embedding-004/005 share OpenAI's family name; the order
	// of this list matters, the first match wins.
	{"text-embedding-00", "google"},
	{"text-multilingual-embedding", "google"},
	{"text-embedding", "openai"},
	{"text-moderation", "openai"},
	{"omni-moderation", "openai"},
	{"whisper", "openai"},
	{"tts-", "openai"},
	{"codex", "openai"},
	{"gemini", "google"},
	{"gemma", "google"},
	{"nano-banana", "google"},
	{"imagen", "google"},
	{"veo", "google"},
	{"glm", "zai"},
	{"chatglm", "zai"},
	{"cogview", "zai"},
	{"cogvideo", "zai"},
	{"kimi", "moonshotai"},
	{"moonshot", "moonshotai"},
	{"deepseek", "deepseek"},
	{"qwen", "alibaba"},
	{"qwq", "alibaba"},
	{"qvq", "alibaba"},
	{"wan", "alibaba"},
	{"happyhorse", "alibaba"},
	{"minimax", "minimax"},
	{"abab", "minimax"},
	{"hailuo", "minimax"},
	{"grok", "xai"},
	{"doubao", "bytedance"},
	{"seedance", "bytedance"},
	{"seedream", "bytedance"},
	{"dreamina", "bytedance"},
	{"jev-", "typesafe"},
}

func IsAnthropicCVPModel(model string) bool {
	lower := strings.ToLower(model)
	return strings.Contains(lower, "mythos") || strings.Contains(lower, "-cvp")
}

// ModelTokenVendor answers which vendor's keys may call model; "" when none.
func ModelTokenVendor(model string) string {
	if model == "" {
		return ""
	}
	if IsAnthropicCVPModel(model) {
		return TokenVendorAnthropicCVP
	}
	// "google/gemini-3-pro", "x-ai/grok-4.7": the family is after the
	// provider prefix. The full name is still tried in the catalogue first,
	// in case an admin priced it under that exact name.
	bare := model
	if slash := strings.LastIndex(model, "/"); slash >= 0 {
		bare = model[slash+1:]
	}
	for _, name := range []string{model, ratio_setting.FormatMatchingModelName(model), bare} {
		if entry, ok := ratio_setting.CatalogEntryFor(name); ok {
			if vendor, known := catalogueVendorAliases[strings.ToLower(strings.TrimSpace(entry.Vendor))]; known {
				return vendor
			}
		}
	}
	lower := strings.ToLower(bare)
	for _, family := range modelFamilyPrefixes {
		if strings.HasPrefix(lower, family.prefix) {
			return family.vendor
		}
	}
	return ""
}

func LookupTokenVendor(id string) (TokenVendor, bool) {
	for _, vendor := range tokenVendors {
		if vendor.Id == id {
			return vendor, true
		}
	}
	return TokenVendor{}, false
}

// A key's vendor column holds one vendor id, or several joined by commas
// (operator decision 2026-12-23: Kingdee calls GLM and Gemini on one key). The
// stored form is always FormatTokenVendors' output, so "zai" written before
// multi-vendor keys is already a valid list of one.
const tokenVendorSeparator = ","

// TokenVendorListMaxLength is the size of tokens.vendor. Every vendor in
// tokenVendors together is about 100 characters, so any real list fits; the
// check only stops a crafted request from being truncated by the database.
const TokenVendorListMaxLength = 255

// ParseTokenVendors splits a key's vendor column into its vendor ids. ""
// (an all-models key) is no ids at all.
func ParseTokenVendors(tokenVendor string) []string {
	var ids []string
	for _, id := range strings.Split(tokenVendor, tokenVendorSeparator) {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// FormatTokenVendors is the one stored spelling of a vendor list: trimmed,
// deduplicated and sorted, so the same choice always compares equal.
func FormatTokenVendors(ids []string) string {
	seen := make(map[string]bool, len(ids))
	unique := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	sort.Strings(unique)
	return strings.Join(unique, tokenVendorSeparator)
}

// TokenVendorAllowsModel is the relay rule. A key with no vendor is a key made
// before vendors existed (or an exempt all-models key) and keeps calling
// everything it could before. A multi-vendor key may call a model when the
// model's one vendor is any of the key's. Every model has at most one vendor,
// so a key holding both Anthropic and Anthropic CVP is never ambiguous: Mythos
// and the CVP editions are CVP's alone, every other Claude is Anthropic's, and
// neither routing nor pricing reads the key's vendors.
func TokenVendorAllowsModel(tokenVendor, model string) bool {
	if tokenVendor == "" {
		return true
	}
	modelVendor := ModelTokenVendor(model)
	if modelVendor == "" {
		return false
	}
	for _, id := range ParseTokenVendors(tokenVendor) {
		if id == modelVendor {
			return true
		}
	}
	return false
}

// TokenVendorNames is a key's vendors as a customer reads them, in the
// picker's order: "Google, Zhipu GLM".
func TokenVendorNames(tokenVendor string) string {
	ids := ParseTokenVendors(tokenVendor)
	held := make(map[string]bool, len(ids))
	for _, id := range ids {
		held[id] = true
	}
	names := make([]string, 0, len(ids))
	for _, vendor := range tokenVendors {
		if held[vendor.Id] {
			names = append(names, vendor.Name)
			delete(held, vendor.Id)
		}
	}
	for _, id := range ids {
		if held[id] {
			names = append(names, id)
			delete(held, id)
		}
	}
	return strings.Join(names, ", ")
}

// TokenVendorRefusal is the 403 message for a request whose key may not call
// model, or "" when it may. Every place that learns the model a request will
// run (the request body in Distribute, a stored task for a remix) asks this.
func TokenVendorRefusal(c *gin.Context, model string) string {
	tokenVendor := common.GetContextKeyString(c, constant.ContextKeyTokenVendor)
	if TokenVendorAllowsModel(tokenVendor, model) {
		return ""
	}
	return i18n.T(c, i18n.MsgDistributorTokenVendorForbidden, map[string]any{"Vendor": TokenVendorNames(tokenVendor), "Model": model})
}

// CustomerGroupRatio is the group_ratio a request by a login in userGroup,
// priced under usingGroup, records for model. It mirrors
// relay/helper.HandleGroupRatio, which stays the billing authority: the
// vendor picker's discount badge is computed here, and
// TestVendorBadgeEqualsTheLoggedGroupRatio fails if the two ever disagree.
func CustomerGroupRatio(userGroup, usingGroup, model string) float64 {
	if ratio, ok := ratio_setting.GetGroupModelDiscount(userGroup, model); ok {
		return ratio
	}
	return GetUserGroupRatio(userGroup, usingGroup)
}

type VendorModelRatio struct {
	Model string  `json:"model"`
	Ratio float64 `json:"ratio"`
}

// VendorDiscount is one vendor's price for a customer: the ratio most of its
// models carry, and the models that differ.
type VendorDiscount struct {
	Ratio      float64            `json:"ratio"`
	Exceptions []VendorModelRatio `json:"exceptions,omitempty"`
}

type VendorOffer struct {
	Id       string         `json:"id"`
	Name     string         `json:"name"`
	Models   []string       `json:"models"`
	Discount VendorDiscount `json:"discount"`
}

// SummarizeVendorDiscount picks the ratio shared by the most models (the lower
// one on a tie) and lists every model that differs from it.
func SummarizeVendorDiscount(ratios map[string]float64) VendorDiscount {
	counts := make(map[float64]int)
	for _, ratio := range ratios {
		counts[ratio]++
	}
	common, best := 0.0, 0
	for ratio, count := range counts {
		if count > best || (count == best && ratio < common) {
			common, best = ratio, count
		}
	}
	summary := VendorDiscount{Ratio: common}
	for model, ratio := range ratios {
		if ratio != common {
			summary.Exceptions = append(summary.Exceptions, VendorModelRatio{Model: model, Ratio: ratio})
		}
	}
	sort.Slice(summary.Exceptions, func(i, j int) bool {
		return summary.Exceptions[i].Model < summary.Exceptions[j].Model
	})
	return summary
}

// VendorOffersFor lists the vendors a login in userGroup can create a key for.
// routableModels are the models its group can actually route (enabled
// abilities). A vendor with none of them is left out entirely: that is what
// keeps Anthropic CVP away from everyone without a Mythos or CVP channel.
func VendorOffersFor(userGroup string, routableModels []string) []VendorOffer {
	byVendor := make(map[string][]string)
	for _, model := range routableModels {
		if vendor := ModelTokenVendor(model); vendor != "" {
			byVendor[vendor] = append(byVendor[vendor], model)
		}
	}
	offers := make([]VendorOffer, 0, len(byVendor))
	for _, vendor := range tokenVendors {
		models := byVendor[vendor.Id]
		if len(models) == 0 {
			continue
		}
		SortModelsNewestFirst(models)
		ratios := make(map[string]float64, len(models))
		for _, model := range models {
			ratios[model] = CustomerGroupRatio(userGroup, userGroup, model)
		}
		offers = append(offers, VendorOffer{
			Id:       vendor.Id,
			Name:     vendor.Name,
			Models:   models,
			Discount: SummarizeVendorDiscount(ratios),
		})
	}
	return offers
}
