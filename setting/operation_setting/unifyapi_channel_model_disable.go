/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package operation_setting

// UNIFYAPI-FORK: model-level automatic disabling on channels that serve
// several models; see service/unifyapi_channel_disable_scope.go.
const (
	DefaultChannelModelDisableMinutes         = 30
	DefaultChannelModelDisableEscalateMinutes = 10
)

// ChannelModelDisableMinutes is how long a model stays disabled on one
// channel before it routes again (option ChannelModelDisableMinutes).
var ChannelModelDisableMinutes = DefaultChannelModelDisableMinutes

// ChannelModelDisableEscalateMinutes: a second model disabled on the same
// channel within this window disables the whole channel instead (option
// ChannelModelDisableEscalateMinutes).
var ChannelModelDisableEscalateMinutes = DefaultChannelModelDisableEscalateMinutes
