/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package logger

import (
	"reflect"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// UNIFYAPI-FORK: DEBUG=true used to print whole request and response bodies.
//
// There are some fifty LogDebug call sites across the adaptors and upstream
// adds more with every merge, so the guard is here, where they all pass,
// rather than at each one. Unless common.BodyLoggingAllowed, an argument is
// kept only when it cannot be a body: a number, a bool, an error, or a short
// string on a line whose format does not name content.

// debugContentWords mark a format string as describing content. The list is
// broad on purpose; a debug line that loses a harmless value is the cheap
// side of this trade.
var debugContentWords = []string{
	"body", "request", "response", "data", "result", "form", "prompt", "content",
	"payload", "json", "message", "text", "input", "output", "file", "url",
}

const debugShortStringLimit = 256

func withholdBodiesFromDebugArgs(format string, args []any) []any {
	if len(args) == 0 || common.BodyLoggingAllowed() {
		return args
	}
	lowered := strings.ToLower(format)
	namesContent := false
	for _, word := range debugContentWords {
		if strings.Contains(lowered, word) {
			namesContent = true
			break
		}
	}
	safe := make([]any, len(args))
	for i, arg := range args {
		safe[i] = withholdBodyFromDebugArg(arg, namesContent)
	}
	return safe
}

func withholdBodyFromDebugArg(arg any, namesContent bool) any {
	switch value := arg.(type) {
	case nil:
		return arg
	case error:
		return arg
	case string:
		if namesContent || len(value) > debugShortStringLimit {
			return common.WithheldFromDebugLog(len(value))
		}
		return arg
	case []byte:
		return common.WithheldFromDebugLog(len(value))
	}
	switch reflect.TypeOf(arg).Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return arg
	case reflect.String:
		length := reflect.ValueOf(arg).Len()
		if namesContent || length > debugShortStringLimit {
			return common.WithheldFromDebugLog(length)
		}
		return arg
	case reflect.Slice:
		// json.RawMessage and other named byte slices.
		if reflect.TypeOf(arg).Elem().Kind() == reflect.Uint8 {
			return common.WithheldFromDebugLog(reflect.ValueOf(arg).Len())
		}
	}
	return "[value withheld; set " + common.UnsafeBodyLoggingEnv + "=true with DEBUG=true to log it]"
}
