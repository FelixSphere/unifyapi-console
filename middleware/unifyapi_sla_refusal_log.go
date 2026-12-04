/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package middleware

import (
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: the refusals an SLA has to be able to count from `logs`
// alone, and that wrote nothing.
//
// Three kinds. A request the relay answered itself -- a body it could not
// parse, a balance that would not cover it, a retry that found no channel --
// left no row, because only a failed upstream attempt wrote one. A refusal
// past the 60 rows a token may write per minute was dropped. And the 503s
// from the concurrency cap and the load shedder happen before the key is
// read, so they have no owner to be shown to.
//
// The first kind gets its own row, under the same per-token cap. The other
// two are counted in memory and written once a minute as one row per distinct
// (owner, model, status, reason), so the overload path never does a database
// write per request and a flood cannot grow the table faster than a fixed
// number of rows a minute.

const slaRefusedByContextKey = "unifyapi_sla_refused_by"

// noteSLARefusedBy records a reason the status and error code cannot tell
// apart: a Claude-format channel limit carries no code of its own.
func noteSLARefusedBy(c *gin.Context, refusedBy string) {
	c.Set(slaRefusedByContextKey, refusedBy)
}

// SLARefusedBy maps a refusal of ours onto sla.refused_by. An empty result is
// a failure inside the gateway (a 5xx of our own), which is not a refusal.
func SLARefusedBy(c *gin.Context, status int, code string) string {
	if c != nil {
		if noted := c.GetString(slaRefusedByContextKey); noted != "" {
			return noted
		}
	}
	switch types.ErrorCode(code) {
	case channelHardRateLimitCode:
		return common.SLARefusedRateLimitChannel
	case channelUserRateLimitCode:
		return common.SLARefusedRateLimitUser
	case types.ErrorCodeSensitiveWordsDetected:
		return common.SLARefusedContentFilter
	case types.ErrorCodeInsufficientUserQuota, types.ErrorCodePreConsumeTokenQuotaFailed:
		return common.SLARefusedBalance
	case types.ErrorCodeGetChannelFailed:
		return common.SLARefusedNoChannel
	case types.ErrorCodeModelNotFound:
		// 503 is a model we serve with no channel to send it to; 400 is a
		// name we do not serve at all.
		if status >= http.StatusInternalServerError {
			return common.SLARefusedNoChannel
		}
		return common.SLARefusedBadRequest
	case types.ErrorCodeAccessDenied:
		return common.SLARefusedAuth
	case "server_busy", "system_cpu_overloaded", "system_memory_overloaded", "system_disk_overloaded":
		return common.SLARefusedOverload
	}
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return common.SLARefusedAuth
	case status == http.StatusTooManyRequests:
		return common.SLARefusedRateLimitUser
	case status >= http.StatusBadRequest && status < http.StatusInternalServerError:
		return common.SLARefusedBadRequest
	}
	return ""
}

// RecordFinalRelayError writes the final row of a request that the relay
// answered with an error no attempt row stands for.
//
// duringAttempt says the error came out of an upstream attempt; then it is a
// refusal of ours only if nothing was sent.
func RecordFinalRelayError(c *gin.Context, apiErr *types.NewAPIError, duringAttempt bool) {
	if !constant.ErrorLogEnabled || apiErr == nil || c == nil || c.Request == nil {
		return
	}
	outcome := common.SLAOutcomeOf(c)
	if !outcome.ClaimFinal() {
		return
	}
	status := apiErr.StatusCode
	code := string(apiErr.GetErrorCode())
	refusedBy := ""
	if !duringAttempt || outcome.UpstreamKind() == common.SLAUpstreamNotSent {
		refusedBy = SLARefusedBy(c, status, code)
	}
	key := refusalCountKey{
		userId:    c.GetInt("id"),
		tokenId:   c.GetInt("token_id"),
		tokenName: c.GetString("token_name"),
		model:     c.GetString("original_model"),
		group:     c.GetString("group"),
		status:    status,
		code:      code,
		refusedBy: refusedBy,
	}
	if !rejectedRequestLogs.allow(key.tokenId, rejectedRequestLogClock()) {
		refusalCounts.add(key)
		return
	}
	other := map[string]interface{}{
		"error_type":   apiErr.GetErrorType(),
		"error_code":   code,
		"status_code":  status,
		"request_path": c.Request.URL.Path,
		"sla":          outcome.Record(true, status, false, refusedBy),
	}
	if outcome.Attempts() == 0 {
		other["rejected"] = true
	} else {
		other["admin_info"] = map[string]interface{}{"use_channel": c.GetStringSlice("use_channel")}
	}
	row := &model.Log{
		UserId:    key.userId,
		Username:  c.GetString("username"),
		CreatedAt: common.GetTimestamp(),
		Type:      model.LogTypeError,
		Content:   common.ScrubErrorTextForStorage(apiErr.MaskSensitiveErrorWithStatusCode()),
		TokenName: key.tokenName,
		TokenId:   key.tokenId,
		ModelName: key.model,
		Group:     key.group,
		IsStream:  common.GetContextKeyBool(c, constant.ContextKeyIsStream),
		Ip:        c.ClientIP(),
		RequestId: c.GetString(common.RequestIdKey),
		Other:     common.MapToJsonStr(other),
	}
	runRejectedRequestLogWrite(func() { model.RecordRejectedRequestLog(row) })
}

// countOverloadRefusal counts a 503 sent before the key was read.
func countOverloadRefusal(code string) {
	refusalCounts.add(refusalCountKey{
		status:    http.StatusServiceUnavailable,
		code:      code,
		refusedBy: common.SLARefusedOverload,
	})
}

type refusalCountKey struct {
	userId    int
	tokenId   int
	tokenName string
	model     string
	group     string
	status    int
	code      string
	refusedBy string
}

const (
	// The model name is the caller's string, so the number of distinct keys
	// is theirs to choose. Past the cap, refusals fold into one key per
	// (status, reason) with no owner and no model.
	refusalCountMaxKeys     = 500
	refusalCountModelLimit  = 128
	refusalCountOverflow    = "refusal_counter_overflow"
	refusalCountFlushPeriod = time.Minute
)

type refusalCounter struct {
	mu     sync.Mutex
	counts map[refusalCountKey]int
	start  sync.Once
}

var refusalCounts = &refusalCounter{}

// Tests replace this so no goroutine outlives them and flush by hand.
var startRefusalCountFlusher = func() {
	go func() {
		ticker := time.NewTicker(refusalCountFlushPeriod)
		defer ticker.Stop()
		for range ticker.C {
			flushRefusalCounts()
		}
	}()
}

func (r *refusalCounter) add(key refusalCountKey) {
	r.start.Do(startRefusalCountFlusher)
	if len(key.model) > refusalCountModelLimit {
		key.model = key.model[:refusalCountModelLimit]
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.counts == nil {
		r.counts = make(map[refusalCountKey]int)
	}
	if _, known := r.counts[key]; !known && len(r.counts) >= refusalCountMaxKeys {
		key = refusalCountKey{status: key.status, code: refusalCountOverflow, refusedBy: key.refusedBy}
	}
	r.counts[key]++
}

func (r *refusalCounter) drain() map[refusalCountKey]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	counts := r.counts
	r.counts = nil
	return counts
}

// flushRefusalCounts writes one type-5 row per counted key. The row is not a
// request: other.sla has final false, aggregate true and the count, and an
// SLA calculation adds count requests of that status for it.
func flushRefusalCounts() {
	counts := refusalCounts.drain()
	if !constant.ErrorLogEnabled {
		return
	}
	for key, count := range counts {
		sla := map[string]interface{}{
			"final":         false,
			"aggregate":     true,
			"count":         count,
			"status":        key.status,
			"upstream_kind": common.SLAUpstreamNotSent,
			"refused_by":    nil,
			"window_s":      int(refusalCountFlushPeriod.Seconds()),
		}
		if key.refusedBy != "" {
			sla["refused_by"] = key.refusedBy
		}
		model.RecordRejectedRequestLog(&model.Log{
			UserId:    key.userId,
			CreatedAt: common.GetTimestamp(),
			Type:      model.LogTypeError,
			Content:   fmt.Sprintf("%d requests refused without a row of their own (HTTP %d)", count, key.status),
			TokenName: key.tokenName,
			TokenId:   key.tokenId,
			ModelName: key.model,
			Group:     key.group,
			Other: common.MapToJsonStr(map[string]interface{}{
				"rejected":    true,
				"status_code": key.status,
				"error_code":  key.code,
				"sla":         sla,
			}),
		})
	}
}

// WriteRefusalRowsSynchronouslyForTest makes refusal rows land before the
// request returns and keeps the counter's flusher from starting, for tests in
// other packages that read the rows back. It returns the undo.
func WriteRefusalRowsSynchronouslyForTest() func() {
	previousWrite, previousFlusher := runRejectedRequestLogWrite, startRefusalCountFlusher
	previousLimiter, previousCounts := rejectedRequestLogs, refusalCounts
	runRejectedRequestLogWrite = func(write func()) { write() }
	startRefusalCountFlusher = func() {}
	rejectedRequestLogs = &rejectedRequestLogLimiter{}
	refusalCounts = &refusalCounter{}
	return func() {
		runRejectedRequestLogWrite, startRefusalCountFlusher = previousWrite, previousFlusher
		rejectedRequestLogs, refusalCounts = previousLimiter, previousCounts
	}
}
