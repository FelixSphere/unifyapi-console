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
	"os"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// UNIFYAPI-FORK: folds new `logs` rows into sla_contract_buckets once a
// minute on the master node, the same way the Upstream health aggregator
// does, with its own cursor. See model/unifyapi_sla_contract.go.

const (
	slaContractTick           = time.Minute
	slaContractBatchSize      = 1000
	slaContractBatchesPerTick = 50
	slaContractBatchPause     = 20 * time.Millisecond
	// A row younger than this waits for the next tick: a lower id can become
	// visible after a higher one.
	slaContractSettleSeconds = 15
	// The relay sheds all traffic at 90% whole-host CPU; this can wait.
	slaContractBusyCPUPercent = 70
	// Thirteen months: last year's same month stays answerable.
	slaContractRetentionDays   = 400
	slaContractRetentionPeriod = 24 * time.Hour
)

// SLAContractAggregatorState tells "no failures" from "not counting".
type SLAContractAggregatorState struct {
	Running        bool   `json:"running"`
	LastRunAt      int64  `json:"last_run_at"`
	LastCursor     int    `json:"last_log_id"`
	DataThroughTs  int64  `json:"data_through"`
	LastError      string `json:"last_error"`
	SkippedBusyCPU int64  `json:"skipped_busy_cpu"`
}

var (
	slaContractStateMu sync.Mutex
	slaContractState   SLAContractAggregatorState
)

func SLAContractAggregatorStatus() SLAContractAggregatorState {
	slaContractStateMu.Lock()
	defer slaContractStateMu.Unlock()
	return slaContractState
}

func updateSLAContractState(update func(*SLAContractAggregatorState)) {
	slaContractStateMu.Lock()
	defer slaContractStateMu.Unlock()
	update(&slaContractState)
}

// StartSLAContractAggregator runs the aggregator on the master node.
// SLA_CONTRACT_AGGREGATOR=off leaves it stopped.
func StartSLAContractAggregator() {
	if !common.IsMasterNode || strings.EqualFold(os.Getenv("SLA_CONTRACT_AGGREGATOR"), "off") {
		return
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		common.SysLog("[sla-contract] not run against a ClickHouse log store")
		return
	}
	updateSLAContractState(func(s *SLAContractAggregatorState) { s.Running = true })
	go func() {
		var lastRetention time.Time
		for {
			runSLAContractTick(&lastRetention)
			time.Sleep(slaContractTick)
		}
	}()
}

func runSLAContractTick(lastRetention *time.Time) {
	defer func() {
		if r := recover(); r != nil {
			msg := fmt.Sprintf("panic: %v", r)
			common.SysError("[sla-contract] " + msg)
			updateSLAContractState(func(s *SLAContractAggregatorState) { s.LastError = msg })
		}
	}()
	if model.DB == nil || model.LOG_DB == nil {
		return
	}
	if common.GetSystemStatus().CPUUsage >= slaContractBusyCPUPercent {
		updateSLAContractState(func(s *SLAContractAggregatorState) { s.SkippedBusyCPU++ })
		return
	}
	cursor, through, err := AggregateSLAContract(time.Now())
	updateSLAContractState(func(s *SLAContractAggregatorState) {
		s.LastRunAt = time.Now().Unix()
		s.LastError = ""
		if err != nil {
			s.LastError = err.Error()
			return
		}
		s.LastCursor = cursor
		if through > 0 {
			s.DataThroughTs = through
		}
	})
	if err != nil {
		common.SysError("[sla-contract] " + err.Error())
	}
	if time.Since(*lastRetention) >= slaContractRetentionPeriod {
		*lastRetention = time.Now()
		cutoff := time.Now().AddDate(0, 0, -slaContractRetentionDays).Unix()
		if _, err := model.DeleteSLAContractBucketsBefore(cutoff); err != nil {
			common.SysError("[sla-contract] retention: " + err.Error())
		}
	}
}

// slaContractBackfillSince is where a first start begins: the start of the
// current UTC month, less a day so a contract calendar ahead of UTC is whole.
func slaContractBackfillSince(now time.Time) int64 {
	utc := now.UTC()
	return time.Date(utc.Year(), utc.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1).Unix()
}

type slaContractBucketKey struct {
	group     string
	model     string
	windowTs  int64
	channelId int
}

// FoldSLAContractRow adds one log row to its bucket. It reports whether the
// row counted at all.
func FoldSLAContractRow(buckets map[slaContractBucketKey]*model.SLAContractBucket, logRow model.SLAContractLogRow) bool {
	row, ok := SLAContractRowFromLog(logRow)
	key := slaContractBucketKey{
		group:     logRow.GroupName,
		model:     logRow.ModelName,
		windowTs:  logRow.CreatedAt - logRow.CreatedAt%model.SLAContractWindowSeconds,
		channelId: logRow.ChannelId,
	}
	if !ok {
		// A platform refusal no customer can be named for goes under the
		// empty group and model, which no customer figure reads.
		row, ok = SLAContractUnattributedRowFromLog(logRow)
		if !ok {
			return false
		}
		key.model, key.channelId = "", 0
	}
	class := ClassifySLAContractRow(row)
	if class == "" {
		return false
	}
	if key.group == "" {
		if info, known := SLAContractClassInfoOf(class); !known || !info.Failed {
			return false
		}
	}
	bucket, exists := buckets[key]
	if !exists {
		bucket = &model.SLAContractBucket{GroupName: key.group, ModelName: key.model, WindowTs: key.windowTs, ChannelId: key.channelId}
		buckets[key] = bucket
	}
	weight := int64(row.Count)
	*bucket.Counter(class) += weight
	if info, known := SLAContractClassInfoOf(class); known && info.Failed && row.Degraded {
		bucket.FailedDuringSurge += weight
	}
	return true
}

// AggregateSLAContract folds the log rows after the stored cursor into the
// rollup and returns the new cursor and the created_at of the last row read.
func AggregateSLAContract(now time.Time) (int, int64, error) {
	cursor, found, err := model.LoadSLAContractCursor()
	if err != nil {
		return 0, 0, err
	}
	if !found {
		cursor, err = model.UpstreamHealthBackfillStart(slaContractBackfillSince(now))
		if err != nil {
			return 0, 0, err
		}
	}
	settledBefore := now.Unix() - slaContractSettleSeconds
	buckets := map[slaContractBucketKey]*model.SLAContractBucket{}
	processed := cursor
	var through int64
	for batch := 0; batch < slaContractBatchesPerTick; batch++ {
		rows, err := model.ReadSLAContractLogRows(processed, slaContractBatchSize)
		if err != nil {
			return cursor, 0, err
		}
		unsettled := false
		for _, row := range rows {
			if row.CreatedAt > settledBefore {
				unsettled = true
				break
			}
			FoldSLAContractRow(buckets, row)
			processed = row.Id
			through = row.CreatedAt
		}
		if unsettled || len(rows) < slaContractBatchSize {
			break
		}
		time.Sleep(slaContractBatchPause)
	}
	if processed == cursor && found {
		return cursor, 0, nil
	}
	list := make([]*model.SLAContractBucket, 0, len(buckets))
	for _, b := range buckets {
		list = append(list, b)
	}
	if err := model.SaveSLAContractBuckets(list, processed); err != nil {
		return cursor, 0, err
	}
	return processed, through, nil
}
