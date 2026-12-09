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

// UNIFYAPI-FORK: folds new `logs` rows into channel_health_buckets once a
// minute, off the relay path. See model/unifyapi_channel_health.go.
//
// Every attempt on a channel leaves its own row: a consume row (type 2) for
// the attempt that answered, an error row (type 5) for each that failed, with
// that attempt's channel_id. So a failed attempt is charged to the channel
// that failed it, not to the one the request finally succeeded on, and an
// error row with sla.final=false is an attempt we retried away from.

const (
	upstreamHealthTick            = time.Minute
	upstreamHealthBatchSize       = 1000
	upstreamHealthBatchesPerTick  = 50
	upstreamHealthBatchPause      = 20 * time.Millisecond
	upstreamHealthBackfillDays    = 7
	upstreamHealthRetentionDays   = 30
	upstreamHealthRetentionPeriod = time.Hour
	// A row younger than this is left for the next tick: ids are taken at
	// insert and a lower id can become visible after a higher one, so the
	// cursor never passes a row that may still have an uncommitted neighbour.
	upstreamHealthSettleSeconds = 15
	// The relay sheds all traffic at 90% whole-host CPU; this work can wait.
	upstreamHealthBusyCPUPercent = 70
)

// Error classes of a failed attempt, as stored in channel_health_buckets.
const (
	HealthErr5xx     = "upstream_5xx"
	HealthErr429     = "rate_limited_429"
	HealthErrTimeout = "timeout"
	HealthErrAuth    = "auth"
	HealthErr4xx     = "client_4xx"
	HealthErrOther   = "other"
)

// HealthSample is what one log row says about one attempt on one channel.
type HealthSample struct {
	ChannelId        int
	MinuteTs         int64
	Success          bool
	ErrorClass       string // empty on success
	SwitchedAway     bool
	TtfbMs           int64 // -1 when unknown
	TotalMs          int64 // -1 when unknown
	PromptTokens     int64
	CompletionTokens int64
}

type healthLogOther struct {
	Sla *struct {
		Final          *bool  `json:"final"`
		Aggregate      bool   `json:"aggregate"`
		StreamError    bool   `json:"stream_error"`
		Attempts       int    `json:"attempts"`
		UpstreamStatus *int   `json:"upstream_status"`
		UpstreamKind   string `json:"upstream_kind"`
		TotalMs        int64  `json:"total_ms"`
		UpstreamMs     *int64 `json:"upstream_ms"`
	} `json:"sla"`
	Rejected   bool    `json:"rejected"`
	StatusCode int     `json:"status_code"`
	Frt        float64 `json:"frt"`
	AdminInfo  struct {
		UpstreamHeaderMs int64 `json:"upstream_header_ms"`
		ClientGone       bool  `json:"client_gone"`
	} `json:"admin_info"`
	StreamStatus struct {
		EndReason string `json:"end_reason"`
	} `json:"stream_status"`
}

// HealthSampleFromLog interprets one consume or error row. ok is false for a
// row that says nothing about a channel: no channel, a refusal before the
// relay, an aggregate refusal row, nothing sent upstream, or a caller who
// hung up before the upstream answered.
func HealthSampleFromLog(row model.HealthLogRow) (HealthSample, bool) {
	if row.ChannelId <= 0 || (row.Type != model.LogTypeConsume && row.Type != model.LogTypeError) {
		return HealthSample{}, false
	}
	var other healthLogOther
	if row.Other != "" {
		// A row whose `other` does not parse still counts, by its type alone.
		if err := common.UnmarshalJsonStr(row.Other, &other); err != nil {
			other = healthLogOther{}
		}
	}
	sample := HealthSample{
		ChannelId: row.ChannelId,
		MinuteTs:  row.CreatedAt - row.CreatedAt%60,
		TtfbMs:    -1,
		TotalMs:   -1,
	}
	if row.Type == model.LogTypeConsume {
		sample.PromptTokens = int64(row.PromptTokens)
		sample.CompletionTokens = int64(row.CompletionTokens)
		if other.Sla != nil && other.Sla.StreamError && other.StreamStatus.EndReason != "client_gone" {
			// The client got a 200 and then a broken stream.
			sample.ErrorClass = HealthErrOther
			return sample, true
		}
		sample.Success = true
		sample.TtfbMs = healthTtfbMs(other)
		switch {
		case other.Sla != nil && other.Sla.TotalMs > 0:
			sample.TotalMs = other.Sla.TotalMs
		case row.UseTime >= 0:
			sample.TotalMs = int64(row.UseTime) * 1000
		}
		return sample, true
	}

	if other.Rejected || other.AdminInfo.ClientGone {
		return HealthSample{}, false
	}
	status := other.StatusCode
	kind := ""
	if other.Sla != nil {
		if other.Sla.Aggregate {
			return HealthSample{}, false
		}
		kind = other.Sla.UpstreamKind
		if kind == common.SLAUpstreamNotSent || kind == common.SLAUpstreamClientGone {
			return HealthSample{}, false
		}
		if other.Sla.UpstreamStatus != nil {
			status = *other.Sla.UpstreamStatus
		}
		sample.SwitchedAway = other.Sla.Final != nil && !*other.Sla.Final
	}
	sample.ErrorClass = healthErrorClass(kind, status)
	return sample, true
}

func healthTtfbMs(other healthLogOther) int64 {
	// admin_info.upstream_header_ms is the answering attempt's own wait;
	// sla.upstream_ms is summed over attempts, so it is only this channel's
	// when there was one attempt; frt includes our own time before sending.
	if other.AdminInfo.UpstreamHeaderMs > 0 {
		return other.AdminInfo.UpstreamHeaderMs
	}
	if other.Sla != nil && other.Sla.UpstreamMs != nil && other.Sla.Attempts <= 1 && *other.Sla.UpstreamMs > 0 {
		return *other.Sla.UpstreamMs
	}
	if other.Frt > 0 {
		return int64(other.Frt)
	}
	return -1
}

func healthErrorClass(kind string, status int) string {
	switch kind {
	case common.SLAUpstreamTimeout, common.SLAUpstreamConnectError, common.SLAUpstreamTLSError:
		return HealthErrTimeout
	}
	switch {
	case status == 429:
		return HealthErr429
	case status == 401 || status == 402:
		return HealthErrAuth
	case status >= 500 && status <= 599:
		return HealthErr5xx
	case status >= 400 && status <= 499:
		return HealthErr4xx
	}
	return HealthErrOther
}

// FoldHealthSample adds a sample to the bucket of its channel and minute.
func FoldHealthSample(buckets map[[2]int64]*model.ChannelHealthBucket, s HealthSample) {
	key := [2]int64{int64(s.ChannelId), s.MinuteTs}
	b, ok := buckets[key]
	if !ok {
		b = &model.ChannelHealthBucket{ChannelId: s.ChannelId, BucketTs: s.MinuteTs}
		buckets[key] = b
	}
	b.Requests++
	b.PromptTokens += s.PromptTokens
	b.CompletionTokens += s.CompletionTokens
	if s.SwitchedAway {
		b.SwitchedAway++
	}
	if s.Success {
		b.Successes++
		if s.TtfbMs >= 0 {
			b.ObserveTtfb(s.TtfbMs)
		}
		if s.TotalMs >= 0 {
			b.ObserveTotal(s.TotalMs)
		}
		return
	}
	switch s.ErrorClass {
	case HealthErr5xx:
		b.Err5xx++
	case HealthErr429:
		b.Err429++
	case HealthErrTimeout:
		b.ErrTimeout++
	case HealthErrAuth:
		b.ErrAuth++
	case HealthErr4xx:
		b.Err4xx++
	default:
		b.ErrOther++
	}
}

// UpstreamHealthAggregatorState is reported by the alerts endpoint so that an
// external alerter can tell "no alerts" from "the aggregator stopped".
type UpstreamHealthAggregatorState struct {
	Running        bool   `json:"running"`
	LastRunAt      int64  `json:"last_run_at"`
	LastCursor     int    `json:"last_log_id"`
	DataThroughTs  int64  `json:"data_through"`
	LastError      string `json:"last_error"`
	SkippedBusyCPU int64  `json:"skipped_busy_cpu"`
}

var (
	upstreamHealthStateMu sync.Mutex
	upstreamHealthState   UpstreamHealthAggregatorState
)

func UpstreamHealthAggregatorStatus() UpstreamHealthAggregatorState {
	upstreamHealthStateMu.Lock()
	defer upstreamHealthStateMu.Unlock()
	return upstreamHealthState
}

func updateUpstreamHealthState(update func(*UpstreamHealthAggregatorState)) {
	upstreamHealthStateMu.Lock()
	defer upstreamHealthStateMu.Unlock()
	update(&upstreamHealthState)
}

// StartUpstreamHealthAggregator runs the aggregator on the master node.
// UPSTREAM_HEALTH_AGGREGATOR=off leaves it stopped, for an operator who needs
// every cycle of the host back without a release.
func StartUpstreamHealthAggregator() {
	if !common.IsMasterNode || strings.EqualFold(os.Getenv("UPSTREAM_HEALTH_AGGREGATOR"), "off") {
		return
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		common.SysLog("[upstream-health] not run against a ClickHouse log store")
		return
	}
	updateUpstreamHealthState(func(s *UpstreamHealthAggregatorState) { s.Running = true })
	go func() {
		var lastRetention time.Time
		for {
			runUpstreamHealthTick(&lastRetention)
			time.Sleep(upstreamHealthTick)
		}
	}()
}

func runUpstreamHealthTick(lastRetention *time.Time) {
	defer func() {
		if r := recover(); r != nil {
			msg := fmt.Sprintf("panic: %v", r)
			common.SysError("[upstream-health] " + msg)
			updateUpstreamHealthState(func(s *UpstreamHealthAggregatorState) { s.LastError = msg })
		}
	}()
	if model.DB == nil || model.LOG_DB == nil {
		return
	}
	if common.GetSystemStatus().CPUUsage >= upstreamHealthBusyCPUPercent {
		updateUpstreamHealthState(func(s *UpstreamHealthAggregatorState) { s.SkippedBusyCPU++ })
		return
	}
	cursor, through, err := AggregateUpstreamHealth(time.Now())
	updateUpstreamHealthState(func(s *UpstreamHealthAggregatorState) {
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
		common.SysError("[upstream-health] " + err.Error())
	}
	if time.Since(*lastRetention) >= upstreamHealthRetentionPeriod {
		*lastRetention = time.Now()
		cutoff := time.Now().AddDate(0, 0, -upstreamHealthRetentionDays).Unix()
		if _, err := model.DeleteChannelHealthBefore(cutoff); err != nil {
			common.SysError("[upstream-health] retention: " + err.Error())
		}
	}
}

// AggregateUpstreamHealth folds the log rows after the stored cursor into the
// rollup and returns the new cursor and the created_at of the last row
// folded (0 when there was nothing new).
func AggregateUpstreamHealth(now time.Time) (int, int64, error) {
	cursor, found, err := model.LoadUpstreamHealthCursor()
	if err != nil {
		return 0, 0, err
	}
	if !found {
		cursor, err = model.UpstreamHealthBackfillStart(now.AddDate(0, 0, -upstreamHealthBackfillDays).Unix())
		if err != nil {
			return 0, 0, err
		}
	}
	settledBefore := now.Unix() - upstreamHealthSettleSeconds
	buckets := map[[2]int64]*model.ChannelHealthBucket{}
	processed := cursor
	var through int64
	for batch := 0; batch < upstreamHealthBatchesPerTick; batch++ {
		rows, err := model.ReadHealthLogRows(processed, upstreamHealthBatchSize)
		if err != nil {
			return cursor, 0, err
		}
		unsettled := false
		for _, row := range rows {
			if row.CreatedAt > settledBefore {
				unsettled = true
				break
			}
			if sample, ok := HealthSampleFromLog(row); ok {
				FoldHealthSample(buckets, sample)
			}
			processed = row.Id
			through = row.CreatedAt
		}
		if unsettled || len(rows) < upstreamHealthBatchSize {
			break
		}
		time.Sleep(upstreamHealthBatchPause)
	}
	if processed == cursor && found {
		return cursor, 0, nil
	}
	list := make([]*model.ChannelHealthBucket, 0, len(buckets))
	for _, b := range buckets {
		list = append(list, b)
	}
	if err := model.SaveChannelHealthBuckets(list, processed); err != nil {
		return cursor, 0, err
	}
	return processed, through, nil
}
