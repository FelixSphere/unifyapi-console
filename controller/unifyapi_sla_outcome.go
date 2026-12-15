/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: which of a request's error rows is the one the client got.
//
// The relay writes one error row per failed upstream attempt. With retries a
// failed request has up to three, all with the same request_id, and an SLA
// that counts requests would count it three times or have to guess. The loop
// in Relay now decides whether another attempt follows before the row is
// written, and says so here; the row of the last attempt carries
// other.sla.final = true and the earlier ones final = false.

const slaAttemptIsLastKey = "unifyapi_sla_attempt_is_last"

func noteSLAAttemptFailed(c *gin.Context, info *relaycommon.RelayInfo, err *types.NewAPIError, last bool) {
	outcome := common.ExistingSLAOutcome(c)
	if outcome == nil {
		return
	}
	upstreamModel := ""
	if info != nil {
		upstreamModel = info.UpstreamModelName
	}
	outcome.AttemptFailed(upstreamModel)
	// Bedrock's SDK is its own HTTP client; the error is all we see of it.
	if code := err.GetErrorCode(); code == types.ErrorCodeAwsInvokeError {
		outcome.AttemptReportedUpstreamStatus(err.StatusCode)
	}
	c.Set(slaAttemptIsLastKey, last)
}

// slaForAttemptRow is other.sla for the error row of the attempt that just
// failed, or nil outside a client relay request (a task or Midjourney relay
// writes the same row and has no outcome).
func slaForAttemptRow(c *gin.Context, err *types.NewAPIError) any {
	outcome := common.ExistingSLAOutcome(c)
	if outcome == nil {
		return nil
	}
	if !c.GetBool(slaAttemptIsLastKey) || !constant.ErrorLogEnabled || !outcome.ClaimFinal() {
		return outcome.AttemptRecord()
	}
	refusedBy := ""
	if outcome.UpstreamKind() == common.SLAUpstreamNotSent {
		refusedBy = middleware.SLARefusedBy(c, err.StatusCode, string(err.GetErrorCode()))
	}
	// sla.status is what the client is sent, which MaskUpstreamCredentialErrors
	// replaces; the supplier's status stays in sla.upstream_status.
	status := err.StatusCode
	if finalErrorIsMaskedSupplierStatus(c, true) {
		status = maskedUpstreamCredentialError().StatusCode
	}
	// The caller has gone: the error is written to a closed connection.
	// Record renders sla.status as 499 (common.SLAStatusClientClosed).
	if clientGone(c) {
		outcome.NoteCallerGone()
	}
	return outcome.Record(true, status, false, refusedBy)
}
