/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package common

import "strings"

// serverContextConditionKeys are the top-level keys BuildParamOverrideContext
// fills from server-side request state. A request-level condition (an
// operation's own conditions, read against the request body) whose path starts
// with one of them is answered from that context only, never from the body:
// upstream read the body first, so a client that sent its own
// "original_model" (or "is_channel_test", "last_error", ...) decided whether a
// per-model override applied. Channels merged per vendor scope their
// overrides with original_model, so that was a way around them.
//
// "model" is deliberately absent: it is a real body field, the relay writes
// the upstream name into it before overrides run, and existing overrides
// match on it in the body. Paths outside this list behave exactly as before,
// and so do prune_objects conditions, whose paths are relative to each nested
// object.
var serverContextConditionKeys = map[string]struct{}{
	"original_model":                   {},
	"upstream_model":                   {},
	"request_path":                     {},
	paramOverrideContextRequestHeaders: {},
	paramOverrideContextHeaderOverride: {},
	"retry_index":                      {},
	"is_retry":                         {},
	"retry":                            {},
	"last_error":                       {},
	"last_error_status_code":           {},
	"last_error_message":               {},
	"last_error_code":                  {},
	"last_error_type":                  {},
	"is_channel_test":                  {},
}

func isServerContextConditionPath(path string) bool {
	_, ok := serverContextConditionKeys[conditionPathRoot(path)]
	return ok
}

// conditionPathRoot is the first key of a gjson path, unescaped: the text up
// to the first unescaped '.' or '|'.
func conditionPathRoot(path string) string {
	var root strings.Builder
	for i := 0; i < len(path); i++ {
		ch := path[i]
		if ch == '\\' && i+1 < len(path) {
			i++
			root.WriteByte(path[i])
			continue
		}
		if ch == '.' || ch == '|' {
			break
		}
		root.WriteByte(ch)
	}
	return root.String()
}
