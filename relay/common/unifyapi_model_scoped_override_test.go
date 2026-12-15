/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package common

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	commonpkg "github.com/QuantumNous/new-api/common"
)

// UNIFYAPI-FORK: a merged channel (one supplier x one vendor, many models)
// needs overrides that apply to one model. param_override already supports
// that with no code change: an operation's "conditions" are matched against
// the request body first and the override context second, and the context
// carries original_model (what the client asked for), upstream_model (after
// model_mapping) and model. A condition on original_model is the one to use:
// the body never has that key, so it always reads the context. "model" reads
// the body's model field first, which is the mapped name on most formats and
// absent on some (Gemini), so it is not a reliable way to name a model.
//
// Headers are scoped the same way, with a set_header operation in
// param_override; the channel's header_override field has no conditions.
const mergedChannelOverride = `{"operations":[
 {"path":"max_tokens","mode":"set","value":64000,"conditions":[{"path":"original_model","mode":"full","value":"claude-a"}]},
 {"path":"anthropic-beta","mode":"set_header","value":"feature-x","conditions":[{"path":"original_model","mode":"full","value":"claude-a"}]},
 {"path":"temperature","mode":"set","value":0.2,"conditions":[{"path":"original_model","mode":"prefix","value":"claude-b"}]}
]}`

func relayInfoFor(t *testing.T, override string, origin, upstream string) *RelayInfo {
	t.Helper()
	var parsed map[string]interface{}
	require.NoError(t, commonpkg.Unmarshal([]byte(override), &parsed))
	return &RelayInfo{
		OriginModelName: origin,
		ChannelMeta: &ChannelMeta{
			ParamOverride:     parsed,
			HeadersOverride:   map[string]interface{}{"X-Channel": "kept"},
			UpstreamModelName: upstream,
		},
	}
}

func TestAModelConditionedOverrideAppliesToThatModelOnly(t *testing.T) {
	body := []byte(`{"model":"claude-a","max_tokens":100,"temperature":1}`)

	info := relayInfoFor(t, mergedChannelOverride, "claude-a", "claude-a")
	out, err := ApplyParamOverrideWithRelayInfo(body, info)
	require.NoError(t, err)
	assert.EqualValues(t, 64000, gjson.GetBytes(out, "max_tokens").Int())
	assert.EqualValues(t, 1, gjson.GetBytes(out, "temperature").Float())
	headers := GetEffectiveHeaderOverride(info)
	assert.Equal(t, "feature-x", headers["anthropic-beta"])
	assert.Equal(t, "kept", headers["x-channel"], "the channel's plain header_override still applies")

	body = []byte(`{"model":"claude-b-1","max_tokens":100,"temperature":1}`)
	info = relayInfoFor(t, mergedChannelOverride, "claude-b-1", "claude-b-1")
	out, err = ApplyParamOverrideWithRelayInfo(body, info)
	require.NoError(t, err)
	assert.EqualValues(t, 100, gjson.GetBytes(out, "max_tokens").Int(), "claude-a's operation is skipped")
	assert.InDelta(t, 0.2, gjson.GetBytes(out, "temperature").Float(), 1e-9)
	headers = GetEffectiveHeaderOverride(info)
	assert.NotContains(t, headers, "anthropic-beta")
	assert.Equal(t, "kept", headers["x-channel"])
}

// original_model is the client's name even when model_mapping renamed it and
// the body already carries the upstream name.
func TestAnOriginalModelConditionSurvivesModelMapping(t *testing.T) {
	body := []byte(`{"model":"vendor/claude-a-20261201","max_tokens":100}`)
	info := relayInfoFor(t, mergedChannelOverride, "claude-a", "vendor/claude-a-20261201")
	out, err := ApplyParamOverrideWithRelayInfo(body, info)
	require.NoError(t, err)
	assert.EqualValues(t, 64000, gjson.GetBytes(out, "max_tokens").Int())

	byModel := `{"operations":[{"path":"max_tokens","mode":"set","value":1,"conditions":[{"path":"model","mode":"full","value":"claude-a"}]}]}`
	out, err = ApplyParamOverrideWithRelayInfo(body, relayInfoFor(t, byModel, "claude-a", "vendor/claude-a-20261201"))
	require.NoError(t, err)
	assert.EqualValues(t, 100, gjson.GetBytes(out, "max_tokens").Int(),
		"a condition on model reads the body, which holds the mapped name -- the trap original_model avoids")
}
