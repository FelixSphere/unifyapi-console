/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

// attachSLAOutcome puts `other.sla` on a consume row.
//
// UNIFYAPI-FORK. A consume row is the record of a request the client got an
// answer to, so it is the final row of that request. A stream that failed
// after its 200 keeps status 200, because that is what the client was sent,
// and says so in stream_error; it is the same judgement the row's
// stream_status already carries.
//
// A realtime session writes several consume rows; only the first is final.
// A path that is not a client relay request has no outcome and gets nothing.
func attachSLAOutcome(ctx *gin.Context, other map[string]interface{}) {
	outcome := common.ExistingSLAOutcome(ctx)
	if outcome == nil || other == nil {
		return
	}
	status := http.StatusOK
	if ctx.Writer != nil && ctx.Writer.Written() {
		status = ctx.Writer.Status()
	}
	streamError := false
	if streamStatus, ok := other["stream_status"].(map[string]interface{}); ok {
		streamError = streamStatus["status"] != "ok"
		// A caller who left mid-stream is not an upstream failure, which
		// matters to sla.degraded.
		if streamStatus["end_reason"] == "client_gone" {
			outcome.NoteStreamEndedByCaller()
		}
	}
	other["sla"] = outcome.Record(outcome.ClaimFinal(), status, streamError, "")
}
