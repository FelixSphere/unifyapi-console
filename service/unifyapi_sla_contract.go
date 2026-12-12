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
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// UNIFYAPI-FORK: what one `logs` row is under a customer contract's SLA
// (Appendix 2, which prevails over the main contract):
//
//   - Valid Request: received by the platform's inference side. Not valid:
//     failed authentication, arrears, incorrect parameters (4XX), requests
//     caused by the customer's application being hacked.
//   - Failed Request: the platform's inference returns a 5xx, or a normal
//     request fails to reach inference because of a platform failure. Not
//     failed: (1) reasonable upgrades, changes or downtime; (2) restrictions
//     because the customer's app was attacked; (3) content filtering or
//     security review; (4) timeouts from too many tokens; (5) the user's own
//     flow-control threshold; (6) burst traffic.
//   - Main contract 3.3: failures of upstream providers, cloud services,
//     routes or subcontractors we select count; a global outage published on
//     the upstream's own status page does not.
//
// ClassifySLAContractRow is the one place a row's outcome becomes a contract
// class; the classes are the counter columns of model.SLAContractBucket.

// SLA contract classes, one per counter column.
const (
	SLAClassOk                    = "ok"
	SLAClassFailedUpstreamError   = "failed_upstream_error"
	SLAClassFailedUpstreamRefused = "failed_upstream_refused"
	SLAClassFailedStreamBroken    = "failed_stream_broken"
	SLAClassFailedNoChannel       = "failed_no_channel"
	SLAClassFailedPlatform        = "failed_platform"
	SLAClassInvalidAuth           = "invalid_auth"
	SLAClassInvalidBalance        = "invalid_balance"
	SLAClassInvalidRequest        = "invalid_request"
	SLAClassContentFilter         = "content_filter"
	SLAClassUserRateLimit         = "user_rate_limit"
	SLAClassBurst                 = "burst"
	SLAClassMaintenance           = "maintenance"
	SLAClassClientClosed          = "client_closed"
	SLAClassUntracked             = "untracked"
)

// SLAContractClassInfo says what a class counts as and why.
type SLAContractClassInfo struct {
	Class  string `json:"class"`
	Valid  bool   `json:"valid"`
	Failed bool   `json:"failed"`
	Clause string `json:"clause"`
}

// SLAContractClasses is the classification table, in a stable order. It is
// served with the API so the operator reads the same table the code applies.
var SLAContractClasses = []SLAContractClassInfo{
	{SLAClassOk, true, false, "Appendix 2, Valid Request: received by inference and answered"},
	{SLAClassFailedUpstreamError, true, true, "Appendix 2, Failed Request: inference returned 5xx or no usable answer (timeout, connection, TLS, unusable response); main contract 3.3: our upstream's failure counts"},
	{SLAClassFailedUpstreamRefused, true, true, "Appendix 2, Failed Request: platform failure; main contract 3.3: the upstream we selected refused our account (401, 402, 404, 429)"},
	{SLAClassFailedStreamBroken, true, true, "Appendix 2, Failed Request: inference failed after the stream started (our reading: the answer was not delivered)"},
	{SLAClassFailedNoChannel, true, true, "Appendix 2, Failed Request: a normal request failed to reach inference because no upstream was available"},
	{SLAClassFailedPlatform, true, true, "Appendix 2, Failed Request: a platform failure of our own (overload, our channel capacity limit, internal error)"},
	{SLAClassInvalidAuth, false, false, "Appendix 2, Valid Request exclusion: failed authentication"},
	{SLAClassInvalidBalance, false, false, "Appendix 2, Valid Request exclusion: requests in arrears"},
	{SLAClassInvalidRequest, false, false, "Appendix 2, Valid Request exclusion: incorrect parameters (4XX)"},
	{SLAClassContentFilter, false, false, "Appendix 2, Failed Request exclusion 3: content filtering or security review (answered 4XX, so also not valid)"},
	{SLAClassUserRateLimit, false, false, "Appendix 2, Failed Request exclusion 5: the flow-control threshold set for the user (answered 429, so also not valid)"},
	{SLAClassBurst, false, false, "Appendix 2, Failed Request exclusion 6: burst traffic shed by surge protection (answered 429, so also not valid)"},
	{SLAClassMaintenance, true, false, "Appendix 2, Failed Request exclusion 1: refused for platform maintenance"},
	{SLAClassClientClosed, false, false, "Neither: the caller closed the connection before an answer, so no 5xx was returned to anyone"},
	{SLAClassUntracked, false, false, "Not counted: the row predates the sla outcome (v0.1.206) and cannot be classified"},
}

// SLAContractClassInfoOf returns the table entry of a class.
func SLAContractClassInfoOf(class string) (SLAContractClassInfo, bool) {
	for _, info := range SLAContractClasses {
		if info.Class == class {
			return info, true
		}
	}
	return SLAContractClassInfo{}, false
}

// SLAContractRow is what the classification reads from one `logs` row.
type SLAContractRow struct {
	Type int
	// The row carries other.sla at all. Without it the row is untracked.
	HasSLA bool
	// sla.final, or sla.aggregate (a counter row for Count refusals).
	Final     bool
	Aggregate bool
	Count     int
	// sla.status: what the client was sent; other.status_code when absent.
	Status          int
	RefusedBy       string
	UpstreamKind    string
	UpstreamStatus  int
	StreamError     bool
	StreamEndReason string
	ErrorCode       string
	Degraded        bool
}

// ClassifySLAContractRow returns the contract class of a final relay row, or
// "" for a row that does not stand for a request (an attempt that another
// attempt followed). See SLAContractClasses for what each class counts as.
func ClassifySLAContractRow(row SLAContractRow) string {
	if !row.HasSLA {
		return SLAClassUntracked
	}
	if !row.Final && !row.Aggregate {
		return ""
	}
	status := row.Status
	// Nobody received an answer. Rows written before sla.status said 499
	// carried the relay's 500 with upstream_kind client_gone.
	if status == common.SLAStatusClientClosed || (status >= 400 && row.UpstreamKind == common.SLAUpstreamClientGone) {
		return SLAClassClientClosed
	}
	if row.Type == model.LogTypeConsume && status < 400 {
		if !row.StreamError {
			return SLAClassOk
		}
		// The caller left mid-stream: what it was sent was a 200.
		if row.StreamEndReason == "client_gone" || row.StreamEndReason == "ping_fail" {
			return SLAClassClientClosed
		}
		return SLAClassFailedStreamBroken
	}

	switch row.RefusedBy {
	case common.SLARefusedAuth:
		return SLAClassInvalidAuth
	case common.SLARefusedBalance:
		return SLAClassInvalidBalance
	case common.SLARefusedBadRequest:
		return SLAClassInvalidRequest
	case common.SLARefusedContentFilter:
		return SLAClassContentFilter
	case common.SLARefusedRateLimitUser:
		return SLAClassUserRateLimit
	case common.SLARefusedDegraded:
		return SLAClassBurst
	case common.SLARefusedMaintenance:
		return SLAClassMaintenance
	case common.SLARefusedRateLimitChannel, common.SLARefusedOverload:
		// Our capacity, not the customer's limit.
		return SLAClassFailedPlatform
	case common.SLARefusedNoChannel:
		return SLAClassFailedNoChannel
	}

	switch row.UpstreamKind {
	case common.SLAUpstreamTimeout, common.SLAUpstreamConnectError, common.SLAUpstreamTLSError, common.SLAUpstreamBadResponse:
		return SLAClassFailedUpstreamError
	case common.SLAUpstreamHTTPError:
		upstream := row.UpstreamStatus
		if upstream == 0 {
			upstream = status
		}
		switch {
		case upstream >= 500:
			return SLAClassFailedUpstreamError
		case upstream == http.StatusUnauthorized, upstream == http.StatusPaymentRequired,
			upstream == http.StatusNotFound, upstream == http.StatusTooManyRequests:
			// Our key, our balance, our model mapping or our quota at the
			// supplier: the customer did nothing wrong.
			return SLAClassFailedUpstreamRefused
		case upstream == http.StatusForbidden:
			// Suppliers refuse the caller's content with 403.
			return SLAClassContentFilter
		case upstream >= 400:
			return SLAClassInvalidRequest
		}
	}

	switch {
	case row.ErrorCode == "sensitive_words_detected":
		return SLAClassContentFilter
	case status >= 500:
		return SLAClassFailedPlatform
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return SLAClassInvalidAuth
	case status == http.StatusPaymentRequired:
		return SLAClassInvalidBalance
	case status == http.StatusTooManyRequests:
		return SLAClassUserRateLimit
	case status >= 400:
		return SLAClassInvalidRequest
	}
	return SLAClassOk
}

type slaContractLogOther struct {
	Sla *struct {
		Final          *bool   `json:"final"`
		Aggregate      bool    `json:"aggregate"`
		Count          int     `json:"count"`
		Status         int     `json:"status"`
		StreamError    bool    `json:"stream_error"`
		UpstreamKind   string  `json:"upstream_kind"`
		UpstreamStatus *int    `json:"upstream_status"`
		RefusedBy      *string `json:"refused_by"`
		Degraded       bool    `json:"degraded"`
	} `json:"sla"`
	StatusCode   int    `json:"status_code"`
	ErrorCode    string `json:"error_code"`
	StreamStatus struct {
		EndReason string `json:"end_reason"`
	} `json:"stream_status"`
}

// SLAContractRowFromLog reads one consume or error row. ok is false for a row
// that is not a customer's relay request: no pricing group, a channel test or
// playground row (no API key), or any other log type.
//
// A row whose `other` does not parse is untracked rather than dropped, so it
// is still visible in the counts.
func SLAContractRowFromLog(row model.SLAContractLogRow) (SLAContractRow, bool) {
	if row.Type != model.LogTypeConsume && row.Type != model.LogTypeError {
		return SLAContractRow{}, false
	}
	if row.GroupName == "" || row.TokenId <= 0 || strings.HasPrefix(row.TokenName, "playground-") {
		return SLAContractRow{}, false
	}
	out := SLAContractRow{Type: row.Type, Count: 1}
	var other slaContractLogOther
	if row.Other == "" || common.UnmarshalJsonStr(row.Other, &other) != nil || other.Sla == nil {
		return out, true
	}
	sla := other.Sla
	out.HasSLA = true
	out.Final = sla.Final != nil && *sla.Final
	out.Aggregate = sla.Aggregate
	if sla.Aggregate && sla.Count > 0 {
		out.Count = sla.Count
	}
	out.Status = sla.Status
	if out.Status == 0 {
		out.Status = other.StatusCode
	}
	if out.Status == 0 && row.Type == model.LogTypeConsume {
		out.Status = http.StatusOK
	}
	out.StreamError = sla.StreamError
	out.StreamEndReason = other.StreamStatus.EndReason
	out.UpstreamKind = sla.UpstreamKind
	if sla.UpstreamStatus != nil {
		out.UpstreamStatus = *sla.UpstreamStatus
	}
	if sla.RefusedBy != nil {
		out.RefusedBy = *sla.RefusedBy
	}
	out.ErrorCode = other.ErrorCode
	out.Degraded = sla.Degraded
	return out, true
}
