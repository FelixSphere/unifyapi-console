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

// UNIFYAPI-FORK: the rollup behind the contract SLA (a customer contract's
// Appendix 2: availability per model type, from failed / valid requests per
// five minutes, per calendar month).
//
// A month of one customer's `logs` rows is millions of rows of JSON, and the
// production host sheds relay traffic at 90% CPU, so neither the API nor the
// daily check reads `logs`. service.StartSLAContractAggregator folds each new
// relay row once into one counter of this table, keyed by pricing group,
// customer-facing model name, five-minute window and the channel that wrote
// the row (0 when none did). The channel is kept only so an operator-marked
// upstream outage can be matched to the failures it caused; nothing that is
// shown to a customer reads it.

// SLAContractCursorOptionKey holds the id of the last `logs` row folded into
// sla_contract_buckets, written in the same transaction as the buckets.
const SLAContractCursorOptionKey = "SLAContractLogCursor"

// SLAContractWindowSeconds is the contract's unit of measurement.
const SLAContractWindowSeconds = 300

type SLAContractBucket struct {
	Id        int    `json:"-" gorm:"primaryKey"`
	GroupName string `json:"group" gorm:"type:varchar(128);uniqueIndex:idx_slab_key,priority:1"`
	ModelName string `json:"model" gorm:"type:varchar(255);uniqueIndex:idx_slab_key,priority:2"`
	// Start of the five-minute window, unix seconds, a multiple of 300.
	WindowTs  int64 `json:"window_ts" gorm:"bigint;uniqueIndex:idx_slab_key,priority:3;index:idx_slab_window"`
	ChannelId int   `json:"-" gorm:"uniqueIndex:idx_slab_key,priority:4"`

	SLAContractCounts
}

// SLAContractCounts has one counter per outcome class (see
// service.ClassifySLAContractRow). Column names are the class names.
type SLAContractCounts struct {
	Ok                    int64 `json:"ok" gorm:"column:ok;default:0"`
	FailedUpstreamError   int64 `json:"failed_upstream_error" gorm:"column:failed_upstream_error;default:0"`
	FailedUpstreamRefused int64 `json:"failed_upstream_refused" gorm:"column:failed_upstream_refused;default:0"`
	FailedStreamBroken    int64 `json:"failed_stream_broken" gorm:"column:failed_stream_broken;default:0"`
	FailedNoChannel       int64 `json:"failed_no_channel" gorm:"column:failed_no_channel;default:0"`
	FailedPlatform        int64 `json:"failed_platform" gorm:"column:failed_platform;default:0"`
	InvalidAuth           int64 `json:"invalid_auth" gorm:"column:invalid_auth;default:0"`
	InvalidBalance        int64 `json:"invalid_balance" gorm:"column:invalid_balance;default:0"`
	InvalidRequest        int64 `json:"invalid_request" gorm:"column:invalid_request;default:0"`
	ContentFilter         int64 `json:"content_filter" gorm:"column:content_filter;default:0"`
	UserRateLimit         int64 `json:"user_rate_limit" gorm:"column:user_rate_limit;default:0"`
	Burst                 int64 `json:"burst" gorm:"column:burst;default:0"`
	Maintenance           int64 `json:"maintenance" gorm:"column:maintenance;default:0"`
	ClientClosed          int64 `json:"client_closed" gorm:"column:client_closed;default:0"`
	Untracked             int64 `json:"untracked" gorm:"column:untracked;default:0"`
	// Informational: failed requests that arrived inside a surge that surge
	// protection detected (sla.degraded). Also counted in their failed class.
	FailedDuringSurge int64 `json:"failed_during_surge" gorm:"column:failed_during_surge;default:0"`
}

func (SLAContractBucket) TableName() string {
	return "sla_contract_buckets"
}

// SLAContractCounterColumns lists every additive column, in struct order.
func SLAContractCounterColumns() []string {
	return []string{
		"ok", "failed_upstream_error", "failed_upstream_refused", "failed_stream_broken",
		"failed_no_channel", "failed_platform", "invalid_auth", "invalid_balance",
		"invalid_request", "content_filter", "user_rate_limit", "burst", "maintenance",
		"client_closed", "untracked", "failed_during_surge",
	}
}

// Counter returns the counter of a class (a column name), or nil.
func (c *SLAContractCounts) Counter(column string) *int64 {
	switch column {
	case "ok":
		return &c.Ok
	case "failed_upstream_error":
		return &c.FailedUpstreamError
	case "failed_upstream_refused":
		return &c.FailedUpstreamRefused
	case "failed_stream_broken":
		return &c.FailedStreamBroken
	case "failed_no_channel":
		return &c.FailedNoChannel
	case "failed_platform":
		return &c.FailedPlatform
	case "invalid_auth":
		return &c.InvalidAuth
	case "invalid_balance":
		return &c.InvalidBalance
	case "invalid_request":
		return &c.InvalidRequest
	case "content_filter":
		return &c.ContentFilter
	case "user_rate_limit":
		return &c.UserRateLimit
	case "burst":
		return &c.Burst
	case "maintenance":
		return &c.Maintenance
	case "client_closed":
		return &c.ClientClosed
	case "untracked":
		return &c.Untracked
	case "failed_during_surge":
		return &c.FailedDuringSurge
	}
	return nil
}

// Add folds o into c.
func (c *SLAContractCounts) Add(o SLAContractCounts) {
	for _, col := range SLAContractCounterColumns() {
		*c.Counter(col) += *o.Counter(col)
	}
}

func MigrateSLAContract() error {
	return DB.AutoMigrate(&SLAContractBucket{})
}

// SaveSLAContractBuckets adds the buckets onto the stored ones and moves the
// cursor in one transaction, so a log row is counted exactly once.
func SaveSLAContractBuckets(buckets []*SLAContractBucket, cursor int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		assignments := map[string]interface{}{}
		for _, col := range SLAContractCounterColumns() {
			if common.UsingMainDatabase(common.DatabaseTypeMySQL) {
				// MySQL has no `excluded`; VALUES(col) is its spelling.
				assignments[col] = gorm.Expr("sla_contract_buckets." + col + " + VALUES(" + col + ")")
				continue
			}
			assignments[col] = gorm.Expr("sla_contract_buckets." + col + " + excluded." + col)
		}
		for start := 0; start < len(buckets); start += 200 {
			end := min(start+200, len(buckets))
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "group_name"}, {Name: "model_name"}, {Name: "window_ts"}, {Name: "channel_id"}},
				DoUpdates: clause.Assignments(assignments),
			}).Create(buckets[start:end]).Error; err != nil {
				return err
			}
		}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "key"}},
			DoUpdates: clause.AssignmentColumns([]string{"value"}),
		}).Create(&Option{Key: SLAContractCursorOptionKey, Value: strconv.Itoa(cursor)}).Error
	})
}

// LoadSLAContractCursor returns the stored cursor, and false before the first
// run.
func LoadSLAContractCursor() (int, bool, error) {
	var option Option
	err := DB.Where(&Option{Key: SLAContractCursorOptionKey}).First(&option).Error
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

// SLAContractLogRow is the part of a `logs` row the aggregator reads.
type SLAContractLogRow struct {
	Id        int
	CreatedAt int64
	Type      int
	ChannelId int
	ModelName string
	GroupName string
	TokenId   int
	TokenName string
	Content   string
	Other     string
}

// ReadSLAContractLogRows returns up to limit consume and error rows after id,
// in id order, walking the primary key.
func ReadSLAContractLogRows(afterId int, limit int) ([]SLAContractLogRow, error) {
	var rows []SLAContractLogRow
	err := LOG_DB.Model(&Log{}).
		Select("id, created_at, type, channel_id, model_name, "+slaContractLogGroupColumn()+" AS group_name, token_id, token_name, content, other").
		Where("id > ? AND type IN ?", afterId, []int{LogTypeConsume, LogTypeError}).
		Order("id ASC").
		Limit(limit).
		Scan(&rows).Error
	return rows, err
}

// slaContractLogGroupColumn quotes the reserved word for the log database;
// logGroupCol is empty until initCol runs, which unit tests do not call.
func slaContractLogGroupColumn() string {
	if logGroupCol != "" {
		return logGroupCol
	}
	if common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		return `"group"`
	}
	return "`group`"
}

// SLAContractWindowCounts is the sum over channels of one model's window.
type SLAContractWindowCounts struct {
	ModelName string
	WindowTs  int64
	SLAContractCounts
}

func slaContractSumSelect(keys string) string {
	parts := []string{keys}
	for _, col := range SLAContractCounterColumns() {
		parts = append(parts, "SUM("+col+") AS "+col)
	}
	return strings.Join(parts, ", ")
}

// SumSLAContractWindows returns one row per model and window of a group in
// [fromTs, toTs), summed over channels. model "" means every model.
func SumSLAContractWindows(group string, modelName string, fromTs int64, toTs int64) ([]SLAContractWindowCounts, error) {
	var rows []SLAContractWindowCounts
	query := DB.Model(&SLAContractBucket{}).
		Select(slaContractSumSelect("model_name, window_ts")).
		Where("group_name = ? AND window_ts >= ? AND window_ts < ?", group, fromTs, toTs)
	if modelName != "" {
		query = query.Where("model_name = ?", modelName)
	}
	err := query.Group("model_name, window_ts").Order("model_name, window_ts").Scan(&rows).Error
	return rows, err
}

// ListSLAContractChannelBuckets returns the per-channel buckets of a group in
// [fromTs, toTs) on the given channels, for matching outages scoped to them.
func ListSLAContractChannelBuckets(group string, modelName string, channelIds []int, fromTs int64, toTs int64) ([]SLAContractBucket, error) {
	var rows []SLAContractBucket
	if len(channelIds) == 0 {
		return rows, nil
	}
	query := DB.Where("group_name = ? AND window_ts >= ? AND window_ts < ? AND channel_id IN ?", group, fromTs, toTs, channelIds)
	if modelName != "" {
		query = query.Where("model_name = ?", modelName)
	}
	err := query.Find(&rows).Error
	return rows, err
}

// ListSLAContractGroups returns the groups with any bucket in [fromTs, toTs).
// The empty group, which holds platform refusals no customer can be named
// for, is not one of them.
func ListSLAContractGroups(fromTs int64, toTs int64) ([]string, error) {
	var groups []string
	err := DB.Model(&SLAContractBucket{}).
		Where("window_ts >= ? AND window_ts < ? AND group_name <> ''", fromTs, toTs).
		Distinct("group_name").Order("group_name").Pluck("group_name", &groups).Error
	return groups, err
}

// DeleteSLAContractBucketsBefore removes windows older than cutoffTs.
func DeleteSLAContractBucketsBefore(cutoffTs int64) (int64, error) {
	result := DB.Where("window_ts < ?", cutoffTs).Delete(&SLAContractBucket{})
	return result.RowsAffected, result.Error
}

// MaxLogId is the highest id in `logs`, 0 when it is empty: how far the
// rollup's cursor has to go.
func MaxLogId() (int, error) {
	var last struct{ Id *int }
	if err := LOG_DB.Model(&Log{}).Select("MAX(id) AS id").Scan(&last).Error; err != nil {
		return 0, err
	}
	if last.Id == nil {
		return 0, nil
	}
	return *last.Id, nil
}
