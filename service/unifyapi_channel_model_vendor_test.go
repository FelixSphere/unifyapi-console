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

	"github.com/stretchr/testify/assert"
)

func TestChannelModelVendor(t *testing.T) {
	cases := map[string]string{
		"":                                     "",
		"claude-sonnet-4-5":                    "anthropic",
		"claude-sonnet-4-5, claude-opus-4-1":   "anthropic",
		"claude-opus-4-1,claude-mythos-1":      "anthropic",
		"glm-4.6,glm-5":                        "zai",
		"kimi-k2,moonshot-v1-8k":               "moonshotai",
		"gpt-4o,claude-sonnet-4-5":             ChannelModelVendorMixed,
		"glm-5,some-house-model":               "zai",
		"some-house-model,another-house-model": "",
		"openai/gpt-4o,gpt-4o-mini":            "openai",
	}
	for models, want := range cases {
		assert.Equal(t, want, ChannelModelVendor(models), models)
	}
}
