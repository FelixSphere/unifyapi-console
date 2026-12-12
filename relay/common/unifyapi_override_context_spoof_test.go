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
)

// UNIFYAPI-FORK: a client-sent original_model must not decide whether a
// per-model override applies, in either direction.
func TestASpoofedOriginalModelInTheBodyChangesNothing(t *testing.T) {
	// The request is for claude-b; the client claims claude-a to pick up
	// claude-a's override.
	body := []byte(`{"model":"claude-b-1","original_model":"claude-a","max_tokens":100,"temperature":1}`)
	info := relayInfoFor(t, mergedChannelOverride, "claude-b-1", "claude-b-1")
	out, err := ApplyParamOverrideWithRelayInfo(body, info)
	require.NoError(t, err)
	assert.EqualValues(t, 100, gjson.GetBytes(out, "max_tokens").Int(), "claude-a's operation must not apply")
	assert.InDelta(t, 0.2, gjson.GetBytes(out, "temperature").Float(), 1e-9, "claude-b's operation still applies")
	assert.NotContains(t, GetEffectiveHeaderOverride(info), "anthropic-beta")

	// The request is for claude-a; the client claims something else to dodge
	// claude-a's override.
	body = []byte(`{"model":"claude-a","original_model":"other","max_tokens":100,"temperature":1}`)
	info = relayInfoFor(t, mergedChannelOverride, "claude-a", "claude-a")
	out, err = ApplyParamOverrideWithRelayInfo(body, info)
	require.NoError(t, err)
	assert.EqualValues(t, 64000, gjson.GetBytes(out, "max_tokens").Int(), "claude-a's operation must still apply")
	assert.Equal(t, "feature-x", GetEffectiveHeaderOverride(info)["anthropic-beta"])
}

func TestEveryServerContextKeyIgnoresTheBody(t *testing.T) {
	cases := []struct {
		path  string
		value interface{}
		body  string
	}{
		{"original_model", "claude-a", `{"original_model":"claude-a"}`},
		{"upstream_model", "claude-a", `{"upstream_model":"claude-a"}`},
		{"request_path", "/v1/responses", `{"request_path":"/v1/responses"}`},
		{"is_channel_test", true, `{"is_channel_test":true}`},
		{"is_retry", true, `{"is_retry":true}`},
		{"retry.is_retry", true, `{"retry":{"is_retry":true}}`},
		{"retry_index", 2, `{"retry_index":2}`},
		{"last_error.status_code", 429, `{"last_error":{"status_code":429}}`},
		{"last_error_status_code", 429, `{"last_error_status_code":429}`},
		{"request_headers.x-tier", "gold", `{"request_headers":{"x-tier":"gold"}}`},
		{"header_override.x-tier", "gold", `{"header_override":{"x-tier":"gold"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			override := map[string]interface{}{"operations": []interface{}{map[string]interface{}{
				"path": "flag", "mode": "set", "value": "hit",
				"conditions": []interface{}{map[string]interface{}{"path": tc.path, "mode": "full", "value": tc.value}},
			}}}
			// A first-attempt context for claude-b on /v1/chat/completions:
			// none of the claimed values is true.
			ctx := BuildParamOverrideContext(&RelayInfo{
				OriginModelName: "claude-b",
				RequestURLPath:  "/v1/chat/completions",
				ChannelMeta:     &ChannelMeta{UpstreamModelName: "claude-b"},
			})
			out, err := ApplyParamOverride([]byte(tc.body), override, ctx)
			require.NoError(t, err)
			assert.False(t, gjson.GetBytes(out, "flag").Exists(), "the body's %s matched", tc.path)
		})
	}
}

// Conditions on real body fields, and on "model", still read the body first.
func TestBodyConditionsStillReadTheBody(t *testing.T) {
	override := map[string]interface{}{"operations": []interface{}{
		map[string]interface{}{
			"path": "a", "mode": "set", "value": 1,
			"conditions": []interface{}{map[string]interface{}{"path": "model", "mode": "full", "value": "in-body"}},
		},
		map[string]interface{}{
			"path": "b", "mode": "set", "value": 1,
			"conditions": []interface{}{map[string]interface{}{"path": "stream", "mode": "full", "value": true}},
		},
		map[string]interface{}{
			"path": "c", "mode": "set", "value": 1,
			"conditions": []interface{}{map[string]interface{}{"path": "original_model", "mode": "full", "value": "claude-b"}},
		},
	}}
	ctx := BuildParamOverrideContext(&RelayInfo{
		OriginModelName: "claude-b",
		ChannelMeta:     &ChannelMeta{UpstreamModelName: "in-context"},
	})
	out, err := ApplyParamOverride([]byte(`{"model":"in-body","stream":true}`), override, ctx)
	require.NoError(t, err)
	assert.True(t, gjson.GetBytes(out, "a").Exists(), "model is read from the body first, as before")
	assert.True(t, gjson.GetBytes(out, "b").Exists())
	assert.True(t, gjson.GetBytes(out, "c").Exists(), "a legitimate original_model condition still matches")
}

func TestConditionPathRoot(t *testing.T) {
	assert.Equal(t, "original_model", conditionPathRoot("original_model"))
	assert.Equal(t, "retry", conditionPathRoot("retry.is_retry"))
	assert.Equal(t, "last_error", conditionPathRoot("last_error|@this"))
	assert.Equal(t, "a.b", conditionPathRoot(`a\.b.c`))
}

// prune_objects conditions are read against each nested object, and a key
// that happens to share a context key's name keeps that relative meaning.
func TestPruneObjectsConditionsStayRelativeToTheObject(t *testing.T) {
	input := []byte(`{"items":[
		{"original_model":"drop-me","id":1},
		{"original_model":"keep-me","id":2},
		{"id":3}
	]}`)
	override := map[string]interface{}{"operations": []interface{}{map[string]interface{}{
		"path": "items",
		"mode": "prune_objects",
		"value": map[string]interface{}{
			"where": map[string]interface{}{"original_model": "drop-me"},
		},
	}}}
	ctx := BuildParamOverrideContext(&RelayInfo{
		OriginModelName: "claude-b",
		ChannelMeta:     &ChannelMeta{UpstreamModelName: "claude-b"},
	})
	out, err := ApplyParamOverride(input, override, ctx)
	require.NoError(t, err)
	assert.JSONEq(t, `{"items":[{"original_model":"keep-me","id":2},{"id":3}]}`, string(out))

	// The same where clause naming the request's own model: as before, an
	// object without the key falls back to the context, which matches.
	override["operations"].([]interface{})[0].(map[string]interface{})["value"] = map[string]interface{}{
		"where": map[string]interface{}{"original_model": "claude-b"},
	}
	out, err = ApplyParamOverride(input, override, ctx)
	require.NoError(t, err)
	assert.JSONEq(t, `{"items":[{"original_model":"drop-me","id":1},{"original_model":"keep-me","id":2}]}`, string(out))
}
