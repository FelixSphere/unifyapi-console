/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"math/rand"
	"testing"

	"github.com/stretchr/testify/assert"
)

func newestFirst(models ...string) []string {
	shuffled := append([]string(nil), models...)
	rand.New(rand.NewSource(7)).Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	SortModelsNewestFirst(shuffled)
	return shuffled
}

// Real catalogue names, in the order the picker must show them.
func TestModelsAreOrderedNewestFirstWithinAVendor(t *testing.T) {
	for vendor, want := range map[string][]string{
		"openai": {
			"gpt-6.4", // not released: a new version must land on top by itself
			"gpt-6.1-sol", "gpt-6-astra", "gpt-6-luna", "gpt-6-sol",
			"gpt-5.6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.5",
			"gpt-5.4", "gpt-5.4-mini", "gpt-5.4-nano", "gpt-5.1",
			"gpt-5", "gpt-5-mini", "gpt-4.1-mini", "gpt-4o", "gpt-4o-mini",
		},
		"anthropic": {
			"claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5",
			"claude-fable-5.1", "claude-opus-5", "claude-fable-5", "claude-sonnet-5",
			"claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6", "claude-sonnet-4-6",
			"claude-opus-4-5", "claude-sonnet-4-5", "claude-haiku-4-5", "claude-haiku-4-5-20251001",
		},
		"google": {
			"gemini-4-argon", "gemini-3.8-flash", "gemini-3.7-flash", "gemini-3.6-flash",
			"gemini-3.5-flash", "gemini-3.5-flash-lite",
			"gemini-3.1-pro-preview", "gemini-3.1-pro-preview-customtools",
			"gemini-3.1-flash-image", "gemini-3.1-flash-lite", "gemini-3.1-flash-lite-image", "gemini-3.1-flash-lite-preview",
			"gemini-3-pro-image", "gemini-3-flash-preview",
			"gemini-2.5-pro", "gemini-2.5-flash", "gemini-2.5-flash-image", "gemini-2.5-flash-lite",
			"gemini-pro-latest", "gemini-flash-latest", "nano-banana-pro-preview",
		},
		"zai":       {"glm-5.4", "glm-5.3", "glm-5.2", "glm-5.1", "glm-5", "glm-5-turbo", "glm-4.7"},
		"alibaba":   {"qwen3.8-max", "qwen3.8-flash", "qwen3.8-omni-flash", "qwen3.7-max", "qwen3.7-plus", "qwen3.7-flash", "qwen3.5-27b", "qwen3.5-35b-a3b", "qwen3.5-397b-a17b", "qwen3.5-plus", "qwen3.5-flash"},
		"moonshot":  {"kimi-k3.1-pro", "kimi-k3", "kimi-k2.6", "kimi-k2.5"},
		"deepseek":  {"deepseek-v4-pro", "deepseek-v4-flash", "deepseek-v3.2", "deepseek-v3.2-thinking", "deepseek-v3", "deepseek-flash"},
		"xai":       {"grok-4.7", "grok-4.6"},
		"bytedance": {"seedance-2.6", "seedance-2.6-flash", "doubao-seedance-2-5-260628", "dreamina-seedance-2-5-260628", "seedance-2.5", "seedance-2.5-flash", "seedance2.0-pro", "seedance-2.0", "seedance-2.0-fast", "seedance-2.0-mini"},
	} {
		assert.Equal(t, want, newestFirst(want...), vendor)
	}
}

func TestModelVersionIgnoresDatesAndParameterCounts(t *testing.T) {
	for model, want := range map[string][]int{
		"gpt-6.4":                    {6, 4},
		"claude-opus-5-5":            {5, 5},
		"claude-haiku-4-5-20251001":  {4, 5},
		"qwen3.5-397b-a17b":          {3, 5},
		"doubao-seedance-2-5-260628": {2, 5},
		"kimi-k3.1-pro":              {3, 1},
		"gpt-4o":                     {4},
		"x-ai/grok-4.7":              {4, 7},
		"gemini-flash-latest":        nil,
	} {
		assert.Equal(t, want, modelVersion(model), model)
	}
}
