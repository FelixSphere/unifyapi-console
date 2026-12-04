/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package logger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func captureDebugLog(t *testing.T, debug, unsafeBodies bool, write func()) string {
	t.Helper()
	previousDebug, previousUnsafe := common.DebugEnabled, common.UnsafeBodyLoggingEnabled
	previousWriter := gin.DefaultErrorWriter
	var captured bytes.Buffer
	common.DebugEnabled, common.UnsafeBodyLoggingEnabled = debug, unsafeBodies
	gin.DefaultErrorWriter = &captured
	t.Cleanup(func() {
		common.DebugEnabled, common.UnsafeBodyLoggingEnabled = previousDebug, previousUnsafe
		gin.DefaultErrorWriter = previousWriter
	})
	write()
	return captured.String()
}

const debugTestPrompt = `{"messages":[{"role":"user","content":"my diagnosis is confidential"}]}`

// The shapes below are the ones the relay really logs under DEBUG: a request
// body as bytes, a raw JSON message, a stream chunk as a string, a struct.
func writeBodyShapedDebugLines() {
	ctx := context.Background()
	LogDebug(ctx, "requestBody: %s", []byte(debugTestPrompt))
	LogDebug(ctx, "Gemini response body: %s", json.RawMessage(debugTestPrompt))
	LogDebug(ctx, "stream scanner data: %s", debugTestPrompt)
	LogDebug(ctx, "parsed as new api response format: %+v", struct{ Prompt string }{debugTestPrompt})
	LogDebug(ctx, "chosen group: %s", struct{ Prompt string }{debugTestPrompt})
	LogJson(ctx, "task failed", map[string]string{"prompt": debugTestPrompt})
}

func TestDebugAloneWithholdsBodiesFromDebugLines(t *testing.T) {
	out := captureDebugLog(t, true, false, writeBodyShapedDebugLines)

	assert.NotContains(t, out, "confidential")
	assert.Contains(t, out, "requestBody: [71 bytes withheld", "the line is still there, with the size")
	assert.Contains(t, out, common.UnsafeBodyLoggingEnv, "and says how to get the body")
}

func TestDebugStillLogsWhatCannotBeABody(t *testing.T) {
	out := captureDebugLog(t, true, false, func() {
		ctx := context.Background()
		LogDebug(ctx, "Auto selected group: %s", "default")
		LogDebug(ctx, "channel %d polling index: %d", 290, 3)
		LogDebug(ctx, "SSE ping error, stopping goroutine: %v", errors.New("broken pipe"))
		LogDebug(ctx, "SSE ping goroutine started")
	})

	assert.Contains(t, out, "Auto selected group: default")
	assert.Contains(t, out, "channel 290 polling index: 3")
	assert.Contains(t, out, "broken pipe")
	assert.Contains(t, out, "SSE ping goroutine started")
}

func TestBodiesAreLoggedOnlyWithTheUnsafeSwitch(t *testing.T) {
	out := captureDebugLog(t, true, true, writeBodyShapedDebugLines)
	assert.Contains(t, out, "confidential")

	out = captureDebugLog(t, false, true, writeBodyShapedDebugLines)
	assert.Empty(t, out, "the switch does nothing without DEBUG")
}
