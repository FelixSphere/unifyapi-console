/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: surge protection, the SurgeProtection option.
//
// Off unless the option is enabled AND names the request's group. For a
// named group the request's subject (the user, or the whole group) and model
// are checked against the rule in common/unifyapi_surge.go as the request
// arrives:
//
//	mark   nothing is done to the traffic. The request carries the evidence,
//	       and its final log row says sla.degraded if it then fails upstream
//	       or is shed.
//	limit  a request inside the surge is refused with 429 and Retry-After,
//	       sla.refused_by = degraded.
//	queue  it is held, re-checked every surgeQueuePoll, for at most
//	       queue_max_wait_ms and with at most queue_max_length held per
//	       subject; then it is refused like limit.
//
// A request is only ever marked from evidence computed for its own subject
// and model at the moment it arrived; there is no path that stamps degraded
// without it.

const surgeQueuePoll = 100 * time.Millisecond

var surgeQueueSleeper atomic.Pointer[func(c *gin.Context, wait time.Duration) bool]

// SetSurgeQueueSleeperForTest replaces the queue's wait and returns the
// function that restores it. The sleeper reports whether the caller is still
// there.
func SetSurgeQueueSleeperForTest(sleeper func(c *gin.Context, wait time.Duration) bool) func() {
	previous := surgeQueueSleeper.Swap(&sleeper)
	return func() { surgeQueueSleeper.Store(previous) }
}

func surgeQueueWait(c *gin.Context, wait time.Duration) bool {
	if sleeper := surgeQueueSleeper.Load(); sleeper != nil && *sleeper != nil {
		return (*sleeper)(c, wait)
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-c.Request.Context().Done():
		return false
	}
}

// AdmitSurge runs surge protection for a relay request whose model and
// groups are on the context. Nil lets the request go on.
func AdmitSurge(c *gin.Context) *types.NewAPIError {
	cfg, group, ok := operation_setting.SurgeConfigForGroups(
		common.GetContextKeyString(c, constant.ContextKeyUsingGroup),
		common.GetContextKeyString(c, constant.ContextKeyUserGroup),
	)
	if !ok {
		return nil
	}
	modelName := c.GetString("original_model")
	if modelName == "" {
		return nil
	}
	key := "g:" + group + "|" + modelName
	if cfg.Scope == operation_setting.SurgeScopeUser {
		key = "u:" + strconv.Itoa(c.GetInt("id")) + "|" + modelName
	}
	rule := common.SurgeRule{
		Factor:               cfg.Factor,
		WindowSeconds:        cfg.WindowSeconds,
		Floor:                cfg.Floor,
		MaxRequestsPerMinute: cfg.MaxRequestsPerMinute,
		CountTokens:          cfg.Metric == operation_setting.SurgeMetricTokens,
	}
	if rule.CountTokens {
		common.WatchSurgeTokens(c, key, cfg.WindowSeconds)
	}
	enforce := cfg.Mode != operation_setting.SurgeModeMark
	arrived := common.SurgeNow()
	evidence, admitted := common.Surge.Admit(key, rule, enforce, arrived)
	if evidence == nil {
		return nil
	}
	evidence.Mode = cfg.Mode
	common.SLAOutcomeOf(c).NoteSurge(evidence)
	if admitted {
		return nil
	}
	if cfg.Mode == operation_setting.SurgeModeQueue && common.Surge.EnterQueue(key, cfg.WindowSeconds, cfg.QueueMaxLength, arrived) {
		defer common.Surge.LeaveQueue(key)
		deadline := arrived.Add(time.Duration(cfg.QueueMaxWaitMs) * time.Millisecond)
		for {
			remaining := deadline.Sub(common.SurgeNow())
			if remaining <= 0 {
				break
			}
			if remaining > surgeQueuePoll {
				remaining = surgeQueuePoll
			}
			if !surgeQueueWait(c, remaining) {
				break
			}
			now := common.SurgeNow()
			if _, admitted = common.Surge.Admit(key, rule, true, now); admitted {
				evidence.QueuedMs = common.GetPointer(now.Sub(arrived).Milliseconds())
				return nil
			}
		}
		evidence.QueuedMs = common.GetPointer(common.SurgeNow().Sub(arrived).Milliseconds())
	}
	c.Header("Retry-After", strconv.Itoa(cfg.RetryAfterSeconds))
	return types.NewErrorWithStatusCode(
		fmt.Errorf("requests for %s are arriving faster than the agreed growth rate; retry after %d seconds", modelName, cfg.RetryAfterSeconds),
		types.ErrorCode(common.SurgeRefusedErrorCode), http.StatusTooManyRequests, types.ErrOptionWithSkipRetry())
}
