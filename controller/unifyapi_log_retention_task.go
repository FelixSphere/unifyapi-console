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
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// UNIFYAPI-FORK: the scheduled half of log retention.
//
// A customer contract says operational logs are kept no longer than a set
// number of days and deleted automatically. Until now nothing deleted them:
// the only cleanup was a button an admin had to press. This runs inside the
// system task framework like the other periodic jobs, so with more than one
// master instance the per-type lease still lets only one of them run it, and
// every run leaves a system_tasks row with its result.
//
// It is off until the LogRetentionDays option is set (0 = off, the default).

const (
	logRetentionInterval   = 6 * time.Hour
	logRetentionBatchSize  = 500
	logRetentionPause      = time.Second
	logRetentionMaxBatches = 1200
	// Well under the gateway's own load-shedding threshold: this job yields
	// long before it could be the reason a customer is refused.
	logRetentionBusyCPUPercent = 60
)

type logRetentionHandler struct{}

func (logRetentionHandler) Type() string { return model.SystemTaskTypeLogRetention }

func (logRetentionHandler) Enabled() bool {
	return common.LogRetentionDays >= common.LogRetentionMinDays && common.LogRetentionDays <= common.LogRetentionMaxDays
}

func (logRetentionHandler) Interval() time.Duration { return logRetentionInterval }

func (logRetentionHandler) NewPayload() any { return nil }

func (logRetentionHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	// Read again here: the option may have been switched off between the
	// scheduler creating this task and a runner claiming it.
	days := common.LogRetentionDays
	if days < common.LogRetentionMinDays {
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusSucceeded, map[string]any{"skipped": "retention is off"}, nil)
		return
	}
	// The variable can be set by anything in the process, so the cutoff is
	// validated here and not only where the option is saved.
	cutoff, cutoffErr := common.LogRetentionCutoff(time.Now().Unix(), days)
	if cutoffErr != nil {
		common.SysError("log retention: " + cutoffErr.Error())
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, nil, cutoffErr)
		return
	}
	result, err := model.PurgeExpiredLogs(ctx, model.LogRetentionRun{
		CutoffTimestamp: cutoff,
		BatchSize:       logRetentionBatchSize,
		MaxBatches:      logRetentionMaxBatches,
		Pause:           logRetentionPause,
		HostBusy: func() bool {
			return common.GetSystemStatus().CPUUsage >= logRetentionBusyCPUPercent
		},
		Sleep: time.Sleep,
	})
	common.SysLog(fmt.Sprintf("log retention: deleted %d log rows older than %d days in %d batches (%s)",
		result.Deleted, days, result.Batches, result.Stopped))
	if result.Deleted > 0 {
		model.RecordLogRetentionAudit(days, result)
	}
	if err != nil {
		common.SysError("log retention: " + err.Error())
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, result, err)
		return
	}
	finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusSucceeded, result, nil)
}
