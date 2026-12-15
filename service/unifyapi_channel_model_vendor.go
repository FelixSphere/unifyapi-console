/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import "strings"

// UNIFYAPI-FORK: the admin channel list shows the vendor of a channel's
// models rather than its API type, because a GLM or Kimi channel on an
// OpenAI-compatible type would otherwise show the OpenAI logo.

// ChannelModelVendorMixed is the answer for a channel whose models belong to
// more than one vendor.
const ChannelModelVendorMixed = "mixed"

// ChannelModelVendor is the token vendor (ModelTokenVendor) shared by the
// models in a channel's comma-separated model list, ChannelModelVendorMixed
// when they disagree, and "" when none is known. Models whose vendor is not
// known are left out rather than making the channel mixed. Anthropic CVP
// models count as Anthropic: the distinction matters for keys, not for which
// logo a channel shows.
func ChannelModelVendor(models string) string {
	vendor := ""
	for _, name := range strings.Split(models, ",") {
		v := ModelTokenVendor(strings.TrimSpace(name))
		if v == TokenVendorAnthropicCVP {
			v = "anthropic"
		}
		switch {
		case v == "":
		case vendor == "":
			vendor = v
		case vendor != v:
			return ChannelModelVendorMixed
		}
	}
	return vendor
}
