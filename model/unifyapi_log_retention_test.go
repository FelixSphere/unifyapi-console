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
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const retentionTestCutoff = int64(1_800_000_000)

// seedRetentionLogs gives the test its own logs table: expired rows of every
// log type, and newer rows that must survive.
func seedRetentionLogs(t *testing.T, expired, kept int) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&Log{}, &User{}))
	previousLogDB, previousDB := LOG_DB, DB
	LOG_DB, DB = db, db
	t.Cleanup(func() {
		LOG_DB, DB = previousLogDB, previousDB
		_ = sqlDB.Close()
	})

	types := []int{LogTypeTopup, LogTypeConsume, LogTypeManage, LogTypeSystem, LogTypeError, LogTypeRefund, LogTypeLogin}
	rows := make([]Log, 0, expired+kept)
	for i := 0; i < expired; i++ {
		rows = append(rows, Log{UserId: 1, Type: types[i%len(types)], CreatedAt: retentionTestCutoff - int64(expired-i), Content: "expired"})
	}
	for i := 0; i < kept; i++ {
		rows = append(rows, Log{UserId: 1, Type: types[i%len(types)], CreatedAt: retentionTestCutoff + int64(i), Content: "kept"})
	}
	require.NoError(t, db.CreateInBatches(rows, 100).Error)
	return db
}

func countLogs(t *testing.T, db *gorm.DB, content string) int64 {
	t.Helper()
	var count int64
	require.NoError(t, db.Model(&Log{}).Where("content = ?", content).Count(&count).Error)
	return count
}

func TestABatchDeletesNoMoreThanItsSizeAndOnlyExpiredRows(t *testing.T) {
	db := seedRetentionLogs(t, 25, 10)

	deleted, err := DeleteExpiredLogBatch(context.Background(), retentionTestCutoff, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 10, deleted, "one batch is one batch, however many rows have expired")
	assert.EqualValues(t, 15, countLogs(t, db, "expired"))
	assert.EqualValues(t, 10, countLogs(t, db, "kept"))

	var oldest Log
	require.NoError(t, db.Order("created_at").First(&oldest).Error)
	assert.Equal(t, retentionTestCutoff-15, oldest.CreatedAt, "the oldest rows went first")

	_, err = DeleteExpiredLogBatch(context.Background(), 0, 10)
	assert.Error(t, err, "a zero cutoff must never be read as 'everything'")
	_, err = DeleteExpiredLogBatch(context.Background(), retentionTestCutoff, 0)
	assert.Error(t, err)
	assert.EqualValues(t, 15, countLogs(t, db, "expired"))
}

func TestARetentionRunPausesBetweenBatchesAndDeletesEveryLogType(t *testing.T) {
	db := seedRetentionLogs(t, 25, 10)
	var pauses []time.Duration

	result, err := PurgeExpiredLogs(context.Background(), LogRetentionRun{
		CutoffTimestamp: retentionTestCutoff, BatchSize: 10, MaxBatches: 100, Pause: time.Second,
		Sleep: func(d time.Duration) { pauses = append(pauses, d) },
	})
	require.NoError(t, err)
	assert.Equal(t, LogRetentionResult{Deleted: 25, Batches: 3, Stopped: LogRetentionStoppedDone}, result)
	assert.Equal(t, []time.Duration{time.Second, time.Second}, pauses, "a pause after each full batch, none after the last")
	assert.Zero(t, countLogs(t, db, "expired"))
	assert.EqualValues(t, 10, countLogs(t, db, "kept"), "a row at or after the cutoff is never touched")
}

func TestARetentionRunStopsAtItsBatchLimitAndTheNextOneCarriesOn(t *testing.T) {
	db := seedRetentionLogs(t, 25, 0)
	run := LogRetentionRun{CutoffTimestamp: retentionTestCutoff, BatchSize: 10, MaxBatches: 2, Sleep: func(time.Duration) {}}

	first, err := PurgeExpiredLogs(context.Background(), run)
	require.NoError(t, err)
	assert.Equal(t, LogRetentionResult{Deleted: 20, Batches: 2, Stopped: LogRetentionStoppedBatchLimit}, first)
	assert.EqualValues(t, 5, countLogs(t, db, "expired"))

	second, err := PurgeExpiredLogs(context.Background(), run)
	require.NoError(t, err)
	assert.Equal(t, LogRetentionResult{Deleted: 5, Batches: 1, Stopped: LogRetentionStoppedDone}, second)
}

func TestARetentionRunYieldsToABusyHostAndToCancellation(t *testing.T) {
	db := seedRetentionLogs(t, 25, 0)
	batchesSeen := 0
	run := LogRetentionRun{CutoffTimestamp: retentionTestCutoff, BatchSize: 10, MaxBatches: 100, Sleep: func(time.Duration) {},
		HostBusy: func() bool { batchesSeen++; return batchesSeen > 1 }}

	result, err := PurgeExpiredLogs(context.Background(), run)
	require.NoError(t, err)
	assert.Equal(t, LogRetentionResult{Deleted: 10, Batches: 1, Stopped: LogRetentionStoppedHostBusy}, result)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	run.HostBusy = nil
	result, err = PurgeExpiredLogs(cancelled, run)
	require.NoError(t, err)
	assert.Equal(t, LogRetentionResult{Stopped: LogRetentionStoppedCancelled}, result)
	assert.EqualValues(t, 15, countLogs(t, db, "expired"))
}

func TestARetentionRunLeavesOneAuditRowWithTheCount(t *testing.T) {
	db := seedRetentionLogs(t, 0, 0)
	RecordLogRetentionAudit(180, LogRetentionResult{Deleted: 1234, Batches: 3, Stopped: LogRetentionStoppedDone})

	var rows []Log
	require.NoError(t, db.Find(&rows).Error)
	require.Len(t, rows, 1)
	assert.Equal(t, LogTypeSystem, rows[0].Type)
	assert.Equal(t, "log retention: deleted 1234 log rows older than 180 days in 3 batches (done)", rows[0].Content)
}

func TestTheRetentionOptionIsValidatedOnSaveAndFailsClosedOnLoad(t *testing.T) {
	previous := common.LogRetentionDays
	previousMap := common.OptionMap
	common.OptionMap = map[string]string{}
	t.Cleanup(func() { common.LogRetentionDays, common.OptionMap = previous, previousMap })

	assert.Error(t, validateOptionValue(common.LogRetentionDaysOptionKey, "7"))
	assert.Error(t, validateOptionValue(common.LogRetentionDaysOptionKey, "-1"))
	assert.NoError(t, validateOptionValue(common.LogRetentionDaysOptionKey, "0"))
	assert.NoError(t, validateOptionValue(common.LogRetentionDaysOptionKey, "180"))
	assert.Error(t, validateOptionValue(common.LogRetentionDaysOptionKey, "106752"), "the first value that overflowed the cutoff")
	assert.Error(t, validateOptionValue(common.LogRetentionDaysOptionKey, "3651"))

	require.NoError(t, updateOptionMapLocked(common.LogRetentionDaysOptionKey, "180"))
	assert.Equal(t, 180, common.LogRetentionDays)
	// A row written straight into the database with a value the save path
	// would have refused must not switch on a short retention.
	require.NoError(t, updateOptionMapLocked(common.LogRetentionDaysOptionKey, "3"))
	assert.Zero(t, common.LogRetentionDays)
	// Nor may a huge one: 200000 days used to compute a cutoff in the future.
	for _, tooLong := range []string{"106752", "200000", "999999"} {
		require.NoError(t, updateOptionMapLocked(common.LogRetentionDaysOptionKey, "180"))
		require.NoError(t, updateOptionMapLocked(common.LogRetentionDaysOptionKey, tooLong))
		assert.Zero(t, common.LogRetentionDays, "%s read from the table means off, never delete", tooLong)
	}
}

func TestAUsersLogViewDoesNotNameTheUpstreamInSLA(t *testing.T) {
	sla := `"sla":{"final":true,"status":200,"stream_error":false,"attempts":2,"channels":[290,293],"switched":true,` +
		`"upstream_status":200,"upstream_kind":"ok","upstream_model":"anthropic/claude-fable-5.1","total_ms":812,"upstream_ms":640,"gateway_ms":4,"refused_by":null}`
	logs := []*Log{{Type: LogTypeConsume, Other: `{"admin_info":{"use_channel":["290","293"]},` + sla + `}`}}

	formatUserLogs(logs, 0, false)

	other, err := common.StrToMap(logs[0].Other)
	require.NoError(t, err)
	view, ok := other["sla"].(map[string]interface{})
	require.True(t, ok, "the outcome itself stays in the customer's view")
	assert.NotContains(t, view, "channels")
	assert.NotContains(t, view, "upstream_model")
	assert.NotContains(t, logs[0].Other, "anthropic/claude-fable-5.1")
	assert.NotContains(t, logs[0].Other, "290")
	for _, key := range []string{"final", "status", "stream_error", "attempts", "switched", "upstream_status", "upstream_kind",
		"total_ms", "upstream_ms", "gateway_ms", "refused_by"} {
		assert.Contains(t, view, key)
	}
	assert.EqualValues(t, 2, view["attempts"])
}
