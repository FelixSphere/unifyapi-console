/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package model

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// UNIFYAPI-FORK: delete `logs` rows past their retention, gently.
//
// The table is on the same host as the gateway, and the gateway refuses
// customer traffic when that host's CPU is high. So this never issues one
// large DELETE: it removes a few hundred rows by primary key, pauses, and
// stops for the day if the host is busy or the run has gone on long enough.
// The next scheduled run carries on from wherever this one stopped.
//
// DeleteOldLogBatch, which the admin "clear history logs" action uses, is not
// reused: its Limit() is dropped by GORM when it builds a DELETE, so it
// removes every matching row in one statement.

// ErrLogRetentionUnsupported is returned for a log store this job does not
// delete from. ClickHouse expires rows with a table TTL, not row deletes.
var ErrLogRetentionUnsupported = errors.New("log retention is not run against ClickHouse; set a TTL on the logs table")

type LogRetentionRun struct {
	CutoffTimestamp int64
	BatchSize       int
	MaxBatches      int
	Pause           time.Duration
	// HostBusy is asked before every batch; true ends the run early.
	HostBusy func() bool
	// Sleep is time.Sleep outside tests.
	Sleep func(time.Duration)
}

type LogRetentionResult struct {
	Deleted int64  `json:"deleted"`
	Batches int    `json:"batches"`
	Stopped string `json:"stopped"` // done | host_busy | batch_limit | cancelled
}

const (
	LogRetentionStoppedDone       = "done"
	LogRetentionStoppedHostBusy   = "host_busy"
	LogRetentionStoppedBatchLimit = "batch_limit"
	LogRetentionStoppedCancelled  = "cancelled"
)

// DeleteExpiredLogBatch deletes at most limit rows created before cutoff,
// oldest first, and reports how many went. Every log type is included.
func DeleteExpiredLogBatch(ctx context.Context, cutoffTimestamp int64, limit int) (int64, error) {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return 0, ErrLogRetentionUnsupported
	}
	if cutoffTimestamp <= 0 || limit <= 0 {
		return 0, fmt.Errorf("log retention: cutoff %d and batch size %d must both be positive", cutoffTimestamp, limit)
	}
	var ids []int
	// (created_at, id) is indexed, so finding nothing to delete -- the usual
	// case -- reads one index entry, not the table.
	if err := LOG_DB.WithContext(ctx).Model(&Log{}).
		Where("created_at < ?", cutoffTimestamp).
		Order("created_at, id").Limit(limit).
		Pluck("id", &ids).Error; err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	// The age test is repeated so that nothing but an expired row can be
	// deleted, whatever the id list holds.
	result := LOG_DB.WithContext(ctx).Where("id IN ? AND created_at < ?", ids, cutoffTimestamp).Delete(&Log{})
	return result.RowsAffected, result.Error
}

// PurgeExpiredLogs runs batches until nothing expired is left or the run is
// told to stop.
func PurgeExpiredLogs(ctx context.Context, run LogRetentionRun) (LogRetentionResult, error) {
	result := LogRetentionResult{Stopped: LogRetentionStoppedDone}
	for {
		if ctx.Err() != nil {
			result.Stopped = LogRetentionStoppedCancelled
			return result, nil
		}
		if result.Batches >= run.MaxBatches {
			result.Stopped = LogRetentionStoppedBatchLimit
			return result, nil
		}
		if run.HostBusy != nil && run.HostBusy() {
			result.Stopped = LogRetentionStoppedHostBusy
			return result, nil
		}
		deleted, err := DeleteExpiredLogBatch(ctx, run.CutoffTimestamp, run.BatchSize)
		if err != nil {
			return result, err
		}
		if deleted == 0 {
			return result, nil
		}
		result.Deleted += deleted
		result.Batches++
		if deleted < int64(run.BatchSize) {
			return result, nil
		}
		run.Sleep(run.Pause)
	}
}

// RecordLogRetentionAudit leaves a system row saying what a run removed. It
// belongs to no user, so there is no username to look up.
func RecordLogRetentionAudit(retentionDays int, result LogRetentionResult) {
	row := &Log{
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeSystem,
		Content: fmt.Sprintf("log retention: deleted %d log rows older than %d days in %d batches (%s)",
			result.Deleted, retentionDays, result.Batches, result.Stopped),
	}
	if err := createLog(row); err != nil {
		common.SysError("log retention: audit row not written: " + err.Error())
	}
}
