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
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Rows shaped as the relay writes them today (other.sla, admin_info) and as
// it wrote them before other.sla existed.
func TestHealthSampleFromLogAttributesEachAttemptToItsChannel(t *testing.T) {
	const at = int64(1765000000) // 1765000000 % 60 == 40
	minute := at - 40
	cases := []struct {
		name string
		row  model.HealthLogRow
		ok   bool
		want HealthSample
	}{
		{
			name: "success: ttfb from the answering attempt, total from sla",
			row: model.HealthLogRow{Type: model.LogTypeConsume, ChannelId: 330, CreatedAt: at, PromptTokens: 100, CompletionTokens: 20, UseTime: 29,
				Other: `{"sla":{"final":true,"status":200,"attempts":1,"channels":[330],"switched":false,"total_ms":29455,"gateway_ms":235,"upstream_ms":13117,"upstream_kind":"ok","upstream_status":200,"stream_error":false},"frt":13400,"admin_info":{"use_channel":["330"],"upstream_header_ms":13117}}`},
			ok:   true,
			want: HealthSample{ChannelId: 330, MinuteTs: minute, Success: true, TtfbMs: 13117, TotalMs: 29455, PromptTokens: 100, CompletionTokens: 20},
		},
		{
			name: "success after failover: summed upstream_ms is not this channel's ttfb",
			row: model.HealthLogRow{Type: model.LogTypeConsume, ChannelId: 12, CreatedAt: at,
				Other: `{"sla":{"final":true,"status":200,"attempts":2,"channels":[11,12],"switched":true,"total_ms":9000,"upstream_ms":8000,"upstream_kind":"ok","upstream_status":200,"stream_error":false}}`},
			ok:   true,
			want: HealthSample{ChannelId: 12, MinuteTs: minute, Success: true, TtfbMs: -1, TotalMs: 9000},
		},
		{
			name: "failed attempt followed by a retry: charged to the channel that failed, switched away",
			row: model.HealthLogRow{Type: model.LogTypeError, ChannelId: 11, CreatedAt: at,
				Other: `{"status_code":429,"channel_id":11,"sla":{"final":false,"attempt":1,"upstream_status":429,"upstream_kind":"http_error"},"admin_info":{"use_channel":["11"]}}`},
			ok:   true,
			want: HealthSample{ChannelId: 11, MinuteTs: minute, ErrorClass: HealthErr429, SwitchedAway: true, TtfbMs: -1, TotalMs: -1},
		},
		{
			name: "final 5xx",
			row: model.HealthLogRow{Type: model.LogTypeError, ChannelId: 7, CreatedAt: at,
				Other: `{"status_code":502,"sla":{"final":true,"status":502,"attempts":1,"upstream_status":502,"upstream_kind":"http_error"}}`},
			ok:   true,
			want: HealthSample{ChannelId: 7, MinuteTs: minute, ErrorClass: HealthErr5xx, TtfbMs: -1, TotalMs: -1},
		},
		{
			name: "timeout has no upstream status",
			row: model.HealthLogRow{Type: model.LogTypeError, ChannelId: 7, CreatedAt: at,
				Other: `{"status_code":504,"sla":{"final":true,"status":504,"attempts":1,"upstream_status":null,"upstream_kind":"timeout"}}`},
			ok:   true,
			want: HealthSample{ChannelId: 7, MinuteTs: minute, ErrorClass: HealthErrTimeout, TtfbMs: -1, TotalMs: -1},
		},
		{
			name: "masked supplier 401: the upstream status counts, not the 503 we sent",
			row: model.HealthLogRow{Type: model.LogTypeError, ChannelId: 7, CreatedAt: at,
				Other: `{"status_code":401,"sla":{"final":true,"status":503,"attempts":1,"upstream_status":401,"upstream_kind":"http_error"}}`},
			ok:   true,
			want: HealthSample{ChannelId: 7, MinuteTs: minute, ErrorClass: HealthErrAuth, TtfbMs: -1, TotalMs: -1},
		},
		{
			name: "stream broken after its 200",
			row: model.HealthLogRow{Type: model.LogTypeConsume, ChannelId: 7, CreatedAt: at, CompletionTokens: 5,
				Other: `{"stream_status":{"status":"error","end_reason":"upstream_eof"},"sla":{"final":true,"status":200,"stream_error":true,"attempts":1,"upstream_kind":"ok"}}`},
			ok:   true,
			want: HealthSample{ChannelId: 7, MinuteTs: minute, ErrorClass: HealthErrOther, CompletionTokens: 5, TtfbMs: -1, TotalMs: -1},
		},
		{
			name: "row from before other.sla: error by status_code",
			row:  model.HealthLogRow{Type: model.LogTypeError, ChannelId: 3, CreatedAt: at, Other: `{"status_code":503,"channel_id":3}`},
			ok:   true,
			want: HealthSample{ChannelId: 3, MinuteTs: minute, ErrorClass: HealthErr5xx, TtfbMs: -1, TotalMs: -1},
		},
		{
			name: "row from before other.sla: success timed by use_time and frt",
			row:  model.HealthLogRow{Type: model.LogTypeConsume, ChannelId: 3, CreatedAt: at, UseTime: 4, Other: `{"frt":1500}`},
			ok:   true,
			want: HealthSample{ChannelId: 3, MinuteTs: minute, Success: true, TtfbMs: 1500, TotalMs: 4000},
		},
		{
			name: "unparsable other still counts by type",
			row:  model.HealthLogRow{Type: model.LogTypeError, ChannelId: 3, CreatedAt: at, Other: `not json`},
			ok:   true,
			want: HealthSample{ChannelId: 3, MinuteTs: minute, ErrorClass: HealthErrOther, TtfbMs: -1, TotalMs: -1},
		},
		{name: "refused before the relay: no channel", row: model.HealthLogRow{Type: model.LogTypeError, ChannelId: 0, CreatedAt: at, Other: `{"rejected":true,"status_code":429}`}},
		{name: "nothing sent upstream", row: model.HealthLogRow{Type: model.LogTypeError, ChannelId: 7, CreatedAt: at, Other: `{"sla":{"final":true,"status":503,"attempts":1,"upstream_kind":"not_sent","refused_by":"no_channel"}}`}},
		{name: "caller hung up", row: model.HealthLogRow{Type: model.LogTypeError, ChannelId: 7, CreatedAt: at, Other: `{"sla":{"final":true,"status":499,"upstream_kind":"client_gone"}}`}},
		{name: "old row, caller hung up", row: model.HealthLogRow{Type: model.LogTypeError, ChannelId: 7, CreatedAt: at, Other: `{"status_code":500,"admin_info":{"client_gone":true}}`}},
		{name: "aggregate refusal row", row: model.HealthLogRow{Type: model.LogTypeError, ChannelId: 7, CreatedAt: at, Other: `{"sla":{"final":false,"aggregate":true,"count":40}}`}},
		{name: "not a consume or error row", row: model.HealthLogRow{Type: 1, ChannelId: 7, CreatedAt: at}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := HealthSampleFromLog(tc.row)
			require.Equal(t, tc.ok, ok)
			if tc.ok {
				assert.Equal(t, tc.want, got)
			}
		})
	}
}

func TestHistogramQuantileInterpolatesWithinTheBucket(t *testing.T) {
	var counts [model.ChannelHealthLatencyBuckets]int64
	_, ok := HistogramQuantile(0.5, counts)
	assert.False(t, ok, "no samples, no estimate")

	// 10 samples in (250, 500], 10 in (500, 1000].
	counts[1], counts[2] = 10, 10
	p50, ok := HistogramQuantile(0.5, counts)
	require.True(t, ok)
	assert.Equal(t, 500.0, p50)
	p95, _ := HistogramQuantile(0.95, counts)
	assert.Equal(t, 950.0, p95) // rank 19: 9 of 10 into (500, 1000]
	p25, _ := HistogramQuantile(0.25, counts)
	assert.Equal(t, 375.0, p25)

	// A rank in the +Inf bucket answers its lower bound, never more.
	var slow [model.ChannelHealthLatencyBuckets]int64
	slow[0], slow[model.ChannelHealthLatencyBuckets-1] = 1, 99
	p99, _ := HistogramQuantile(0.99, slow)
	assert.Equal(t, 120000.0, p99)
}

func TestEvaluateUpstreamHealthAlerts(t *testing.T) {
	rules := model.DefaultUpstreamHealthAlertRules()
	channels := []model.HealthChannel{
		{Id: 1, Name: "failing", Status: common.ChannelStatusEnabled},
		{Id: 2, Name: "few requests", Status: common.ChannelStatusEnabled},
		{Id: 3, Name: "slow", Status: common.ChannelStatusEnabled},
		{Id: 4, Name: "dead", Status: common.ChannelStatusEnabled},
		{Id: 5, Name: "quiet", Status: common.ChannelStatusEnabled},
		{Id: 6, Name: "auto-off", Status: common.ChannelStatusAutoDisabled},
		{Id: 7, Name: "client errors only", Status: common.ChannelStatusEnabled},
		{Id: 8, Name: "manually off and failing", Status: common.ChannelStatusManuallyDisabled},
	}
	slow := &model.ChannelHealthBucket{Requests: 20, Successes: 20}
	slow.Ttfb8 = 20 // (30 s, 60 s]
	windows := map[int]map[int]*model.ChannelHealthBucket{
		5: {
			1: {Requests: 20, Successes: 15, Err5xx: 3, Err429: 1, ErrTimeout: 1}, // 25%
			2: {Requests: 19, Successes: 0, Err5xx: 19},
			7: {Requests: 30, Successes: 10, Err4xx: 20},
			8: {Requests: 30, Err5xx: 30},
		},
		10: {
			3: slow,
			4: {Requests: 3, Err5xx: 3},
			5: {},
		},
		60: {
			3: slow,
			4: {Requests: 10, Successes: 7, Err5xx: 3},
			5: {Requests: 4, Successes: 4},
		},
	}
	alerts := EvaluateUpstreamHealthAlerts(rules, channels, windows)
	ids := []string{}
	for _, a := range alerts {
		ids = append(ids, a.Id)
	}
	// Critical first, then by id.
	assert.Equal(t, []string{"auto_disabled:6", "no_success:4", "error_rate:1", "slow_ttfb:3"}, ids)
	assert.Equal(t, 25.0, *alerts[2].Value)
	assert.Equal(t, int64(20), alerts[2].Requests)
	assert.Equal(t, 5, alerts[2].WindowMinutes)

	rules.NoSuccess.Enabled = false
	rules.AutoDisabled.Enabled = false
	assert.Len(t, EvaluateUpstreamHealthAlerts(rules, channels, windows), 2)
}

func TestParseUpstreamHealthAlertRulesKeepsDefaultsForMissingFields(t *testing.T) {
	rules, err := model.ParseUpstreamHealthAlertRules(`{"error_rate":{"threshold_percent":50}}`)
	require.NoError(t, err)
	assert.Equal(t, 50.0, rules.ErrorRate.ThresholdPercent)
	assert.True(t, rules.ErrorRate.Enabled)
	assert.Equal(t, int64(20), rules.ErrorRate.MinRequests)
	assert.Equal(t, int64(30000), rules.SlowTtfb.P95Ms)

	for _, bad := range []string{`{`, `{"error_rate":{"threshold_percent":0}}`, `{"slow_ttfb":{"window_minutes":0}}`, `{"no_success":{"lookback_minutes":5}}`} {
		_, err := model.ParseUpstreamHealthAlertRules(bad)
		assert.Error(t, err, bad)
	}
}

func setupUpstreamHealthDB(t *testing.T) *gorm.DB {
	t.Helper()
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.Option{}, &model.ChannelHealthBucket{}))
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMain, previousLog)
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// Each log row is counted once, however many ticks run, and a row too young
// to be sure of its neighbours waits for the next tick.
func TestAggregateUpstreamHealthCountsEachRowOnce(t *testing.T) {
	db := setupUpstreamHealthDB(t)
	now := time.Unix(1765000000, 0)
	minute := now.Unix() - now.Unix()%60 - 120
	ok := `{"sla":{"final":true,"attempts":1,"total_ms":1200,"upstream_kind":"ok"},"admin_info":{"upstream_header_ms":700}}`
	rows := []model.Log{
		{Type: model.LogTypeConsume, ChannelId: 9, CreatedAt: minute + 1, PromptTokens: 10, CompletionTokens: 5, Other: ok},
		{Type: model.LogTypeError, ChannelId: 8, CreatedAt: minute + 2, Other: `{"sla":{"final":false,"attempt":1,"upstream_status":500,"upstream_kind":"http_error"}}`},
		{Type: model.LogTypeConsume, ChannelId: 9, CreatedAt: minute + 3, PromptTokens: 1, CompletionTokens: 1, Other: ok},
		{Type: model.LogTypeConsume, ChannelId: 9, CreatedAt: now.Unix() - 5, Other: ok}, // unsettled
	}
	for i := range rows {
		require.NoError(t, db.Create(&rows[i]).Error)
	}
	old := model.Log{Type: model.LogTypeConsume, ChannelId: 9, CreatedAt: now.AddDate(0, 0, -8).Unix(), Other: ok}
	require.NoError(t, db.Create(&old).Error)
	// The backfill starts at the first row inside 7 days, so `old`, written
	// later with a higher id but an old timestamp, is still folded (in its
	// own minute) -- as a replayed settlement row would be.

	cursor, through, err := AggregateUpstreamHealth(now)
	require.NoError(t, err)
	assert.Equal(t, rows[2].Id, cursor, "stops before the unsettled row")
	assert.Equal(t, rows[2].CreatedAt, through)

	_, _, err = AggregateUpstreamHealth(now)
	require.NoError(t, err)
	var nine model.ChannelHealthBucket
	require.NoError(t, db.Where("channel_id = ? AND bucket_ts = ?", 9, minute).First(&nine).Error)
	assert.Equal(t, int64(2), nine.Requests, "not counted twice")
	assert.Equal(t, int64(2), nine.Successes)
	assert.Equal(t, int64(17), nine.PromptTokens+nine.CompletionTokens)
	assert.Equal(t, int64(2), nine.TtfbHistogram()[2], "700 ms is in (500, 1000]")
	var eight model.ChannelHealthBucket
	require.NoError(t, db.Where("channel_id = ? AND bucket_ts = ?", 8, minute).First(&eight).Error)
	assert.Equal(t, int64(1), eight.Err5xx)
	assert.Equal(t, int64(1), eight.SwitchedAway)

	// Twenty seconds later the young row has settled; the old one follows
	// it, and a late row for an already stored minute is added onto it.
	late := model.Log{Type: model.LogTypeConsume, ChannelId: 9, CreatedAt: minute + 4, Other: ok}
	require.NoError(t, db.Create(&late).Error)
	cursor, _, err = AggregateUpstreamHealth(now.Add(20 * time.Second))
	require.NoError(t, err)
	assert.Equal(t, late.Id, cursor)
	require.NoError(t, db.Where("channel_id = ? AND bucket_ts = ?", 9, minute).First(&nine).Error)
	assert.Equal(t, int64(3), nine.Requests)
	assert.Equal(t, int64(3), nine.TtfbHistogram()[2])
	var total struct{ N int64 }
	require.NoError(t, db.Model(&model.ChannelHealthBucket{}).Select("SUM(requests) AS n").Scan(&total).Error)
	assert.Equal(t, int64(6), total.N)
	stored, found, err := model.LoadUpstreamHealthCursor()
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, late.Id, stored)
}
