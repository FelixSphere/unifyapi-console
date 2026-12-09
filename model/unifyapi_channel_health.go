/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package model

import (
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// UNIFYAPI-FORK: per-channel, per-minute health rollup behind the root-only
// Upstream health page and its alerts endpoint.
//
// perf_metrics is keyed by model x group and has no channel dimension, and
// re-reading `logs` on every page load is what a 2-vCPU host that sheds all
// relay traffic at 90% CPU cannot afford at the volume we are selling for.
// One row per channel per minute that saw traffic, filled from `logs` by
// service.StartUpstreamHealthAggregator, never by the relay itself.

// ChannelHealthLatencyBoundsMs are the upper bounds of the latency histogram
// buckets; the last bucket is everything above the last bound (+Inf).
// Changing them reinterprets every stored row, so add a new column set
// instead of editing these.
var ChannelHealthLatencyBoundsMs = [ChannelHealthLatencyBuckets - 1]int64{
	250, 500, 1000, 2000, 4000, 8000, 15000, 30000, 60000, 120000,
}

const ChannelHealthLatencyBuckets = 11

// UpstreamHealthCursorOptionKey holds the id of the last `logs` row the
// aggregator has folded into channel_health_buckets. It is written in the
// same transaction as the buckets it covers, so a row is counted once.
const UpstreamHealthCursorOptionKey = "UpstreamHealthLogCursor"

type ChannelHealthBucket struct {
	Id        int   `json:"-" gorm:"primaryKey"`
	ChannelId int   `json:"channel_id" gorm:"uniqueIndex:idx_chb_channel_bucket,priority:1"`
	BucketTs  int64 `json:"bucket_ts" gorm:"bigint;uniqueIndex:idx_chb_channel_bucket,priority:2;index:idx_chb_bucket_ts"`

	Requests  int64 `json:"requests" gorm:"default:0"`
	Successes int64 `json:"successes" gorm:"default:0"`
	// Failed attempts on this channel, by what the upstream did.
	Err5xx     int64 `json:"err_5xx" gorm:"column:err_5xx;default:0"`
	Err429     int64 `json:"err_429" gorm:"column:err_429;default:0"`
	ErrTimeout int64 `json:"err_timeout" gorm:"default:0"` // timeout, connection or TLS failure: no response
	ErrAuth    int64 `json:"err_auth" gorm:"default:0"`    // 401 / 402: the supplier refused our key or balance
	Err4xx     int64 `json:"err_4xx" gorm:"column:err_4xx;default:0"`
	ErrOther   int64 `json:"err_other" gorm:"default:0"` // unusable 2xx, broken stream, unknown
	// Attempts on this channel that failed and were followed by a retry.
	SwitchedAway     int64 `json:"switched_away" gorm:"default:0"`
	PromptTokens     int64 `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens int64 `json:"completion_tokens" gorm:"default:0"`

	// Time to upstream response headers of successful requests (on a stream,
	// the supplier's time to first token), one counter per bucket.
	Ttfb0  int64 `json:"-" gorm:"column:ttfb_0;default:0"`
	Ttfb1  int64 `json:"-" gorm:"column:ttfb_1;default:0"`
	Ttfb2  int64 `json:"-" gorm:"column:ttfb_2;default:0"`
	Ttfb3  int64 `json:"-" gorm:"column:ttfb_3;default:0"`
	Ttfb4  int64 `json:"-" gorm:"column:ttfb_4;default:0"`
	Ttfb5  int64 `json:"-" gorm:"column:ttfb_5;default:0"`
	Ttfb6  int64 `json:"-" gorm:"column:ttfb_6;default:0"`
	Ttfb7  int64 `json:"-" gorm:"column:ttfb_7;default:0"`
	Ttfb8  int64 `json:"-" gorm:"column:ttfb_8;default:0"`
	Ttfb9  int64 `json:"-" gorm:"column:ttfb_9;default:0"`
	Ttfb10 int64 `json:"-" gorm:"column:ttfb_10;default:0"`
	// Whole request time of successful requests, as the client saw it.
	Total0  int64 `json:"-" gorm:"column:total_0;default:0"`
	Total1  int64 `json:"-" gorm:"column:total_1;default:0"`
	Total2  int64 `json:"-" gorm:"column:total_2;default:0"`
	Total3  int64 `json:"-" gorm:"column:total_3;default:0"`
	Total4  int64 `json:"-" gorm:"column:total_4;default:0"`
	Total5  int64 `json:"-" gorm:"column:total_5;default:0"`
	Total6  int64 `json:"-" gorm:"column:total_6;default:0"`
	Total7  int64 `json:"-" gorm:"column:total_7;default:0"`
	Total8  int64 `json:"-" gorm:"column:total_8;default:0"`
	Total9  int64 `json:"-" gorm:"column:total_9;default:0"`
	Total10 int64 `json:"-" gorm:"column:total_10;default:0"`
}

func (ChannelHealthBucket) TableName() string {
	return "channel_health_buckets"
}

func (b *ChannelHealthBucket) ttfbCounters() [ChannelHealthLatencyBuckets]*int64 {
	return [ChannelHealthLatencyBuckets]*int64{&b.Ttfb0, &b.Ttfb1, &b.Ttfb2, &b.Ttfb3, &b.Ttfb4, &b.Ttfb5, &b.Ttfb6, &b.Ttfb7, &b.Ttfb8, &b.Ttfb9, &b.Ttfb10}
}

func (b *ChannelHealthBucket) totalCounters() [ChannelHealthLatencyBuckets]*int64 {
	return [ChannelHealthLatencyBuckets]*int64{&b.Total0, &b.Total1, &b.Total2, &b.Total3, &b.Total4, &b.Total5, &b.Total6, &b.Total7, &b.Total8, &b.Total9, &b.Total10}
}

// TtfbHistogram and TotalHistogram return the bucket counts in bound order.
func (b *ChannelHealthBucket) TtfbHistogram() [ChannelHealthLatencyBuckets]int64 {
	var out [ChannelHealthLatencyBuckets]int64
	for i, p := range b.ttfbCounters() {
		out[i] = *p
	}
	return out
}

func (b *ChannelHealthBucket) TotalHistogram() [ChannelHealthLatencyBuckets]int64 {
	var out [ChannelHealthLatencyBuckets]int64
	for i, p := range b.totalCounters() {
		out[i] = *p
	}
	return out
}

func channelHealthLatencyIndex(ms int64) int {
	for i, bound := range ChannelHealthLatencyBoundsMs {
		if ms <= bound {
			return i
		}
	}
	return ChannelHealthLatencyBuckets - 1
}

func (b *ChannelHealthBucket) ObserveTtfb(ms int64) {
	*b.ttfbCounters()[channelHealthLatencyIndex(ms)]++
}

func (b *ChannelHealthBucket) ObserveTotal(ms int64) {
	*b.totalCounters()[channelHealthLatencyIndex(ms)]++
}

// Add folds another bucket's counters into b. Keys are left alone.
func (b *ChannelHealthBucket) Add(o *ChannelHealthBucket) {
	b.Requests += o.Requests
	b.Successes += o.Successes
	b.Err5xx += o.Err5xx
	b.Err429 += o.Err429
	b.ErrTimeout += o.ErrTimeout
	b.ErrAuth += o.ErrAuth
	b.Err4xx += o.Err4xx
	b.ErrOther += o.ErrOther
	b.SwitchedAway += o.SwitchedAway
	b.PromptTokens += o.PromptTokens
	b.CompletionTokens += o.CompletionTokens
	ot, oT := o.ttfbCounters(), o.totalCounters()
	for i, p := range b.ttfbCounters() {
		*p += *ot[i]
	}
	for i, p := range b.totalCounters() {
		*p += *oT[i]
	}
}

// channelHealthCounterColumns lists every additive column, in one place, for
// the upsert and the SUM queries.
func channelHealthCounterColumns() []string {
	cols := []string{
		"requests", "successes", "err_5xx", "err_429", "err_timeout", "err_auth",
		"err_4xx", "err_other", "switched_away", "prompt_tokens", "completion_tokens",
	}
	for i := 0; i < ChannelHealthLatencyBuckets; i++ {
		cols = append(cols, "ttfb_"+strconv.Itoa(i))
	}
	for i := 0; i < ChannelHealthLatencyBuckets; i++ {
		cols = append(cols, "total_"+strconv.Itoa(i))
	}
	return cols
}

func MigrateChannelHealth() error {
	return DB.AutoMigrate(&ChannelHealthBucket{})
}

// SaveChannelHealthBuckets adds the given buckets onto the stored ones and
// moves the log cursor, in one transaction: either both happen or neither.
func SaveChannelHealthBuckets(buckets []*ChannelHealthBucket, cursor int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		assignments := map[string]interface{}{}
		for _, col := range channelHealthCounterColumns() {
			assignments[col] = gorm.Expr("channel_health_buckets." + col + " + excluded." + col)
		}
		if common.UsingMainDatabase(common.DatabaseTypeMySQL) {
			// MySQL has no `excluded`; VALUES(col) is its spelling.
			for _, col := range channelHealthCounterColumns() {
				assignments[col] = gorm.Expr("channel_health_buckets." + col + " + VALUES(" + col + ")")
			}
		}
		for start := 0; start < len(buckets); start += 200 {
			end := min(start+200, len(buckets))
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "channel_id"}, {Name: "bucket_ts"}},
				DoUpdates: clause.Assignments(assignments),
			}).Create(buckets[start:end]).Error; err != nil {
				return err
			}
		}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "key"}},
			DoUpdates: clause.AssignmentColumns([]string{"value"}),
		}).Create(&Option{Key: UpstreamHealthCursorOptionKey, Value: strconv.Itoa(cursor)}).Error
	})
}

// LoadUpstreamHealthCursor returns the stored cursor, and false when none has
// been written yet (first start).
func LoadUpstreamHealthCursor() (int, bool, error) {
	var option Option
	err := DB.Where(&Option{Key: UpstreamHealthCursorOptionKey}).First(&option).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	cursor, err := strconv.Atoi(strings.TrimSpace(option.Value))
	if err != nil {
		return 0, false, nil
	}
	return cursor, true, nil
}

// UpstreamHealthBackfillStart is the cursor to start from on first boot: just
// before the first log row at or after sinceTs, or the newest row when there
// is none, so an empty window does not mean a scan of the whole table.
func UpstreamHealthBackfillStart(sinceTs int64) (int, error) {
	var first struct{ Id *int }
	if err := LOG_DB.Model(&Log{}).Select("MIN(id) AS id").Where("created_at >= ?", sinceTs).Scan(&first).Error; err != nil {
		return 0, err
	}
	if first.Id != nil {
		return *first.Id - 1, nil
	}
	var last struct{ Id *int }
	if err := LOG_DB.Model(&Log{}).Select("MAX(id) AS id").Scan(&last).Error; err != nil {
		return 0, err
	}
	if last.Id == nil {
		return 0, nil
	}
	return *last.Id, nil
}

// HealthLogRow is the part of a `logs` row the aggregator reads.
type HealthLogRow struct {
	Id               int
	CreatedAt        int64
	Type             int
	ChannelId        int
	PromptTokens     int
	CompletionTokens int
	UseTime          int
	Other            string
}

// ReadHealthLogRows returns up to limit consume and error rows after id, in
// id order. It walks the primary key, so its cost is the batch, not the table.
func ReadHealthLogRows(afterId int, limit int) ([]HealthLogRow, error) {
	var rows []HealthLogRow
	err := LOG_DB.Model(&Log{}).
		Select("id, created_at, type, channel_id, prompt_tokens, completion_tokens, use_time, other").
		Where("id > ? AND type IN ?", afterId, []int{LogTypeConsume, LogTypeError}).
		Order("id ASC").
		Limit(limit).
		Scan(&rows).Error
	return rows, err
}

// SumChannelHealthByChannel adds up every channel's buckets with
// bucket_ts >= sinceTs. LastSuccessTs is the start of the newest minute with
// a success in that range, 0 when there was none.
type ChannelHealthTotals struct {
	ChannelHealthBucket
	LastSuccessTs int64 `json:"last_success_ts"`
}

func SumChannelHealthByChannel(sinceTs int64) ([]ChannelHealthTotals, error) {
	selects := []string{"channel_id", "MAX(CASE WHEN successes > 0 THEN bucket_ts ELSE 0 END) AS last_success_ts"}
	for _, col := range channelHealthCounterColumns() {
		selects = append(selects, "SUM("+col+") AS "+col)
	}
	var rows []ChannelHealthTotals
	err := DB.Model(&ChannelHealthBucket{}).
		Select(strings.Join(selects, ", ")).
		Where("bucket_ts >= ?", sinceTs).
		Group("channel_id").
		Scan(&rows).Error
	return rows, err
}

// ChannelHealthSeries returns one channel's minute buckets with
// bucket_ts >= sinceTs, oldest first.
func ChannelHealthSeries(channelId int, sinceTs int64) ([]ChannelHealthBucket, error) {
	var rows []ChannelHealthBucket
	err := DB.Where("channel_id = ? AND bucket_ts >= ?", channelId, sinceTs).Order("bucket_ts ASC").Find(&rows).Error
	return rows, err
}

func DeleteChannelHealthBefore(cutoffTs int64) (int64, error) {
	if cutoffTs <= 0 {
		return 0, nil
	}
	result := DB.Where("bucket_ts < ?", cutoffTs).Delete(&ChannelHealthBucket{})
	return result.RowsAffected, result.Error
}

// HealthChannel is what the health page shows about a channel besides its
// traffic. The key is never selected.
type HealthChannel struct {
	Id        int     `json:"id"`
	Name      string  `json:"name"`
	Type      int     `json:"type"`
	Status    int     `json:"status"`
	BaseURL   *string `json:"-" gorm:"column:base_url"`
	Priority  *int64  `json:"-"`
	Tag       *string `json:"-"`
	Models    string  `json:"-"`
	OtherInfo string  `json:"-"`
}

func ListHealthChannels() ([]HealthChannel, error) {
	var channels []HealthChannel
	err := DB.Model(&Channel{}).
		Select("id, name, type, status, base_url, priority, tag, models, other_info").
		Order("id ASC").
		Scan(&channels).Error
	return channels, err
}
