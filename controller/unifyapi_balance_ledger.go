/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: the scheduled half of the shadow balance ledger
// (model/unifyapi_balance_ledger.go).
//
// One task type does both jobs, so the system-task lease keeps them from
// overlapping: the first run after the switch goes on writes the opening
// balances; after that, a run at least daily compares every balance with its
// ledger and raises a RECONCILE critical line per account that differs, the
// same alert the nightly reconciliation raises.
//
// The opening waits until every node has had time to see the switch (it is an
// options row, re-read every SYNC_FREQUENCY seconds). A change made by a node
// that has not yet seen it leaves no ledger row; made before the opening it is
// inside the opening balance, made after it would be a mismatch.

const (
	balanceLedgerTaskInterval = time.Hour
	balanceLedgerCheckEvery   = 23 * time.Hour
	balanceLedgerBatchPause   = 20 * time.Millisecond
	balanceLedgerAlertLines   = 50
)

type balanceLedgerHandler struct{}

func (balanceLedgerHandler) Type() string { return model.SystemTaskTypeBalanceLedger }

func (balanceLedgerHandler) Enabled() bool { return model.BalanceLedgerEnabled() }

func (balanceLedgerHandler) Interval() time.Duration { return balanceLedgerTaskInterval }

func (balanceLedgerHandler) NewPayload() any { return nil }

type balanceLedgerTaskPayload struct {
	Check bool `json:"check,omitempty"`
}

// balanceLedgerOpeningDelay is a variable so tests need not wait for it.
var balanceLedgerOpeningDelay = func() time.Duration {
	delay := time.Duration(3*common.SyncFrequency) * time.Second
	if delay < 2*time.Minute {
		delay = 2 * time.Minute
	}
	return delay
}

func (balanceLedgerHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	payload := balanceLedgerTaskPayload{}
	if err := task.DecodePayload(&payload); err != nil {
		logger.LogWarn(ctx, "balance ledger: bad payload: "+err.Error())
	}
	if !model.BalanceLedgerEnabled() {
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusSucceeded, model.BalanceLedgerTaskResult{Skipped: "switch is off"}, nil)
		return
	}
	// Every state write below is a compare-and-set against what this run
	// read: a node that stopped ledgering meanwhile has marked the state
	// dirty, and that mark must win over anything this run concluded.
	state, raw, err := model.LoadBalanceLedgerState()
	if err != nil {
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, nil, err)
		return
	}
	finish := func(result model.BalanceLedgerTaskResult, err error) {
		status := model.SystemTaskStatusSucceeded
		if err != nil {
			status = model.SystemTaskStatusFailed
		}
		finishSystemTaskHandler(task, runnerID, status, result, err)
	}
	if state.Dirty || state.Generation == 0 {
		next := model.BalanceLedgerState{Epoch: state.Epoch + 1, Generation: max(time.Now().Unix(), state.Generation+1)}
		swapped, nextRaw, err := model.CompareAndSwapBalanceLedgerState(raw, next)
		if err != nil || !swapped {
			finish(model.BalanceLedgerTaskResult{Skipped: "state changed while starting an epoch"}, err)
			return
		}
		state, raw = next, nextRaw
		common.SysLog(fmt.Sprintf("balance ledger: epoch %d started (generation %d)", state.Epoch, state.Generation))
	}
	if state.OpenedAt == 0 {
		result, err := openBalanceLedger(ctx, state)
		if err != nil {
			logger.LogError(ctx, "balance ledger: opening failed: "+err.Error())
			finish(model.BalanceLedgerTaskResult{Opening: result}, err)
			return
		}
		next := state
		next.OpenedAt = time.Now().Unix()
		swapped, _, err := model.CompareAndSwapBalanceLedgerState(raw, next)
		if err != nil || !swapped {
			finish(model.BalanceLedgerTaskResult{Opening: result, Skipped: "a node stopped ledgering during the opening; a new one will be taken"}, err)
			return
		}
		common.SysLog(fmt.Sprintf("balance ledger: opened epoch %d: %v accounts", state.Epoch, result.Opened))
		finish(model.BalanceLedgerTaskResult{Opening: result}, nil)
		return
	}
	if !payload.Check && time.Since(time.Unix(state.CheckedAt, 0)) < balanceLedgerCheckEvery {
		finish(model.BalanceLedgerTaskResult{Skipped: "check not due"}, nil)
		return
	}
	report, err := model.CheckBalanceLedger(ctx, task.ID, balanceLedgerBatchPause)
	if err != nil {
		logger.LogError(ctx, "balance ledger: check failed: "+err.Error())
		finish(model.BalanceLedgerTaskResult{}, err)
		return
	}
	next := state
	next.CheckedAt = time.Now().Unix()
	swapped, _, err := model.CompareAndSwapBalanceLedgerState(raw, next)
	if err != nil || !swapped {
		// A node stopped ledgering while the check ran: its differences may
		// be that, not money. The next run opens a new epoch instead.
		finish(model.BalanceLedgerTaskResult{Skipped: "a node stopped ledgering during the check; not reported"}, err)
		return
	}
	raiseBalanceLedgerAlerts(ctx, report)
	finish(model.BalanceLedgerTaskResult{Check: &report}, nil)
}

// openBalanceLedger waits until every node has had time to see the switch on
// since the epoch began, then writes the epoch's opening rows.
func openBalanceLedger(ctx context.Context, state model.BalanceLedgerState) (*model.BalanceLedgerOpeningResult, error) {
	from := max(model.BalanceLedgerObservedOnAt(), state.Generation)
	if wait := time.Until(time.Unix(from, 0).Add(balanceLedgerOpeningDelay())); wait > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
	result, err := model.OpenBalanceLedger(ctx, state.Generation, balanceLedgerBatchPause)
	return &result, err
}

// balanceLedgerAlerts turns mismatches into the reconcile alert shape.
func balanceLedgerAlerts(report model.BalanceLedgerCheckReport) []service.ReconcileAlert {
	alerts := make([]service.ReconcileAlert, 0, len(report.Mismatches))
	for _, m := range report.Mismatches {
		alerts = append(alerts, service.ReconcileAlert{
			Severity: service.AlertCritical,
			Kind:     "ledger-mismatch",
			Subject:  fmt.Sprintf("%s:%d", m.AccountKind, m.AccountId),
			Detail: fmt.Sprintf("balance %d quota, ledger says %d, difference %d (%s); %d ledger rows since base row %d",
				m.Balance, m.LedgerBalance, m.Difference, logger.FormatQuota(int(m.Difference)), m.EntriesSinceBase, m.BaseEntryId),
			Action: "find the write that moved this balance without a ledger row: an operator's SQL, or a code path the unledgered-write counter names",
		})
	}
	return alerts
}

func raiseBalanceLedgerAlerts(ctx context.Context, report model.BalanceLedgerCheckReport) {
	for i, alert := range balanceLedgerAlerts(report) {
		if i >= balanceLedgerAlertLines {
			break
		}
		logger.LogWarn(ctx, fmt.Sprintf("RECONCILE %s [balance_ledger/%s] %s: %s -- %s",
			alert.Severity, alert.Subject, alert.Kind, alert.Detail, alert.Action))
	}
	counters := model.GetBalanceLedgerCounters()
	logger.LogInfo(ctx, fmt.Sprintf("balance ledger check: %d accounts, %d consistent, %d mismatched, %d checkpointed; this node: %d written, %d write failures, %d unledgered writes, %d unclassified",
		report.Accounts, report.Consistent, report.MismatchCount, report.Checkpointed,
		counters.Written, counters.Failures, counters.Unledgered, counters.Unclassified))
}

// GetBalanceLedgerStatus serves the switch, the bookkeeping and this node's
// counters, with the last opening. Root only.
func GetBalanceLedgerStatus(c *gin.Context) {
	state, err := model.GetBalanceLedgerState()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	opening, check, err := model.LatestBalanceLedgerResults()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var lastCheck gin.H
	if check != nil {
		lastCheck = gin.H{
			"started_at": check.StartedAt, "finished_at": check.FinishedAt, "accounts": check.Accounts,
			"consistent": check.Consistent, "mismatch_count": check.MismatchCount,
		}
	}
	common.ApiSuccess(c, gin.H{
		"enabled":      model.BalanceLedgerEnabled(),
		"state":        state,
		"node_counter": model.GetBalanceLedgerCounters(),
		"last_opening": opening,
		"last_check":   lastCheck,
	})
}

// GetBalanceLedgerMismatches lists the accounts the last check could not
// reconcile. Root only.
func GetBalanceLedgerMismatches(c *gin.Context) {
	_, check, err := model.LatestBalanceLedgerResults()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if check == nil {
		common.ApiSuccess(c, gin.H{"checked": false, "mismatches": []model.BalanceLedgerMismatch{}})
		return
	}
	common.ApiSuccess(c, gin.H{
		"checked":        true,
		"checked_at":     check.FinishedAt,
		"mismatch_count": check.MismatchCount,
		"truncated":      check.Truncated,
		"mismatches":     check.Mismatches,
		"alerts":         balanceLedgerAlerts(*check),
	})
}

// GetBalanceLedgerEntries lists one account's ledger rows. Root only.
func GetBalanceLedgerEntries(c *gin.Context) {
	accountId, err := strconv.Atoi(c.Query("account_id"))
	if err != nil || accountId <= 0 {
		common.ApiErrorMsg(c, "account_id is required")
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	entries, err := model.ListBalanceLedgerEntries(c.Query("account_kind"), accountId, limit)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, entries)
}

// RunBalanceLedgerCheck queues a run now: the opening if it is still owed,
// otherwise a check regardless of when the last one ran. Root only.
func RunBalanceLedgerCheck(c *gin.Context) {
	if !model.BalanceLedgerEnabled() {
		common.ApiErrorMsg(c, "the balance ledger is off (option "+model.BalanceLedgerOptionKey+")")
		return
	}
	task, _, err := service.EnqueueSystemTask(model.SystemTaskTypeBalanceLedger, balanceLedgerTaskPayload{Check: true})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, task.ToResponse())
}
