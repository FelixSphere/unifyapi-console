/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package model

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ChannelModelDisable is one model automatic disabling took off one channel
// that serves several models. It is a table of its own, not a key in
// channels.other_info, so no whole-row channel save (SaveWithoutKey,
// UpdateChannelStatus, the admin editor, a PATCH of other_info) can overwrite
// or resurrect it, and every write is a single-row insert or delete.
//
// A row routes nothing once ExpiresAt passes: the cache ignores it at its next
// rebuild, and the sweeper deletes it and re-enables the abilities rows. So a
// model never stays off for longer than the expiry, whether or not the channel
// test can exercise it; real traffic or the next test decides again.
type ChannelModelDisable struct {
	ChannelId  int    `json:"channel_id" gorm:"primaryKey;autoIncrement:false"`
	Model      string `json:"model" gorm:"type:varchar(255);primaryKey;autoIncrement:false"`
	Reason     string `json:"reason" gorm:"type:text"`
	DisabledAt int64  `json:"disabled_at" gorm:"bigint;index"`
	ExpiresAt  int64  `json:"expires_at" gorm:"bigint;index"`
}

// The table is created by the master's migration. A slave that has not seen
// it yet, or a test database without it, reads nothing from it rather than
// failing a query, which on PostgreSQL would also abort the surrounding
// transaction. The answer is remembered per DB handle; inside a transaction
// the question is asked on the transaction, never on DB, which may have no
// free connection while the transaction holds one.
var channelModelDisableTableDB atomic.Pointer[gorm.DB]

func channelModelDisableTableExists(db *gorm.DB) bool {
	if db == nil {
		return false
	}
	if DB != nil && channelModelDisableTableDB.Load() == DB {
		return true
	}
	if !db.Migrator().HasTable(&ChannelModelDisable{}) {
		return false
	}
	if db == DB {
		channelModelDisableTableDB.Store(DB)
	}
	return true
}

func MigrateChannelModelDisables() error {
	if err := DB.AutoMigrate(&ChannelModelDisable{}); err != nil {
		return err
	}
	channelModelDisableTableDB.Store(DB)
	return nil
}

// servedModelNames is the set of model names a channel serves, trimmed and
// without empties or repeats.
func servedModelNames(models string) []string {
	seen := make(map[string]struct{})
	names := make([]string, 0)
	for _, name := range strings.Split(models, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	return names
}

func (channel *Channel) ServesManyModels() bool {
	return len(servedModelNames(channel.Models)) > 1
}

func (channel *Channel) ServesModel(modelName string) bool {
	modelName = strings.TrimSpace(modelName)
	for _, name := range servedModelNames(channel.Models) {
		if name == modelName {
			return true
		}
	}
	return false
}

// ChannelDisableModelName is the model a failed request is judged under: the
// name of its first attempt (the one abilities and selection route by), else
// the name the distributor stored.
func ChannelDisableModelName(c *gin.Context) string {
	if c == nil {
		return ""
	}
	if name := c.GetString(channelLimitModelContextKey); name != "" {
		return name
	}
	return c.GetString("original_model")
}

func channelModelDisableExpiry() time.Duration {
	minutes := operation_setting.ChannelModelDisableMinutes
	if minutes <= 0 {
		minutes = operation_setting.DefaultChannelModelDisableMinutes
	}
	return time.Duration(minutes) * time.Minute
}

func channelModelDisableEscalateWindow() time.Duration {
	minutes := operation_setting.ChannelModelDisableEscalateMinutes
	if minutes <= 0 {
		minutes = operation_setting.DefaultChannelModelDisableEscalateMinutes
	}
	return time.Duration(minutes) * time.Minute
}

type ChannelModelDisableResult int

const (
	// ChannelModelAlreadyDisabled: an unexpired record exists; nothing changed.
	ChannelModelAlreadyDisabled ChannelModelDisableResult = iota
	// ChannelModelDisabled: the model alone is off on this channel.
	ChannelModelDisabled
	// ChannelModelEscalate: another model of the same channel was disabled
	// within the escalation window, so the error is the key's, not the
	// model's. The caller disables the channel and clears the records.
	ChannelModelEscalate
)

// DisableChannelModel records the model as disabled on the channel until the
// expiry, disables that channel x model in every group's abilities row, and
// drops the channel from that model's routing in the live cache.
func DisableChannelModel(channelId int, modelName string, reason string) (ChannelModelDisableResult, error) {
	modelName = strings.TrimSpace(modelName)
	if !channelModelDisableTableExists(DB) {
		return ChannelModelEscalate, fmt.Errorf("table %s is missing", "channel_model_disables")
	}
	now := time.Now()
	// An expired row that the sweeper has not removed yet is replaced, so a
	// model that fails again after its expiry is disabled again.
	if err := DB.Where("channel_id = ? AND model = ? AND expires_at <= ?", channelId, modelName, now.Unix()).
		Delete(&ChannelModelDisable{}).Error; err != nil {
		return ChannelModelAlreadyDisabled, err
	}
	record := &ChannelModelDisable{
		ChannelId:  channelId,
		Model:      modelName,
		Reason:     reason,
		DisabledAt: now.Unix(),
		ExpiresAt:  now.Add(channelModelDisableExpiry()).Unix(),
	}
	inserted := DB.Clauses(clause.OnConflict{DoNothing: true}).Create(record)
	if inserted.Error != nil {
		return ChannelModelAlreadyDisabled, inserted.Error
	}
	if inserted.RowsAffected == 0 {
		return ChannelModelAlreadyDisabled, nil
	}
	// Counted after the insert: two models failing at once on two nodes both
	// see each other's row, so at least one of them escalates.
	var recent int64
	if err := DB.Model(&ChannelModelDisable{}).
		Where("channel_id = ? AND disabled_at >= ? AND expires_at > ?", channelId, now.Add(-channelModelDisableEscalateWindow()).Unix(), now.Unix()).
		Count(&recent).Error; err != nil {
		return ChannelModelDisabled, err
	}
	if recent >= 2 {
		return ChannelModelEscalate, nil
	}
	if err := DB.Model(&Ability{}).Where("channel_id = ? AND model = ?", channelId, modelName).
		Select("enabled").Update("enabled", false).Error; err != nil {
		return ChannelModelDisabled, err
	}
	cacheRemoveChannelModel(channelId, modelName)
	return ChannelModelDisabled, nil
}

// EnableChannelModel removes the record and, while the channel itself is
// enabled, re-enables its abilities rows. The cache routes the model again at
// its next rebuild, as it does for a re-enabled channel. False when there was
// no record.
func EnableChannelModel(channelId int, modelName string) bool {
	return deleteChannelModelDisables(DB.Where("channel_id = ? AND model = ?", channelId, strings.TrimSpace(modelName))) > 0
}

// ClearChannelModelDisables removes every record of the channel.
func ClearChannelModelDisables(channelId int) int {
	return deleteChannelModelDisables(DB.Where("channel_id = ?", channelId))
}

// ExpireChannelModelDisables removes every record whose expiry has passed and
// re-enables its abilities rows. The cache already ignores such rows.
func ExpireChannelModelDisables() int {
	return deleteChannelModelDisables(DB.Where("expires_at <= ?", time.Now().Unix()))
}

func deleteChannelModelDisables(query *gorm.DB) int {
	if !channelModelDisableTableExists(DB) {
		return 0
	}
	var rows []ChannelModelDisable
	if err := query.Find(&rows).Error; err != nil {
		common.SysLog(fmt.Sprintf("failed to read disabled models: %v", err))
		return 0
	}
	removed := 0
	for _, row := range rows {
		// Conditional on the row read, so a model disabled again in between
		// (a new DisabledAt) is not removed by a stale read.
		result := DB.Where("channel_id = ? AND model = ? AND disabled_at = ?", row.ChannelId, row.Model, row.DisabledAt).
			Delete(&ChannelModelDisable{})
		if result.Error != nil || result.RowsAffected == 0 {
			continue
		}
		removed++
		err := DB.Model(&Ability{}).
			Where("channel_id = ? AND model = ? AND channel_id IN (?)", row.ChannelId, row.Model,
				DB.Model(&Channel{}).Select("id").Where("id = ? AND status = ?", row.ChannelId, common.ChannelStatusEnabled)).
			Select("enabled").Update("enabled", true).Error
		if err != nil {
			common.SysLog(fmt.Sprintf("failed to re-enable model: channel_id=%d, model=%s, error=%v", row.ChannelId, row.Model, err))
		}
	}
	return removed
}

// ActiveChannelModelDisables returns the unexpired records of the given
// channels (all channels when none are given), keyed by channel.
func ActiveChannelModelDisables(channelIds ...int) map[int][]ChannelModelDisable {
	return activeChannelModelDisables(DB, channelIds...)
}

func activeChannelModelDisables(db *gorm.DB, channelIds ...int) map[int][]ChannelModelDisable {
	if db == nil || !channelModelDisableTableExists(db) {
		return nil
	}
	query := db.Where("expires_at > ?", time.Now().Unix())
	if len(channelIds) > 0 {
		query = query.Where("channel_id IN ?", channelIds)
	}
	var rows []ChannelModelDisable
	if err := query.Order("channel_id, model").Find(&rows).Error; err != nil {
		common.SysLog(fmt.Sprintf("failed to read disabled models: %v", err))
		return nil
	}
	byChannel := make(map[int][]ChannelModelDisable)
	for _, row := range rows {
		byChannel[row.ChannelId] = append(byChannel[row.ChannelId], row)
	}
	return byChannel
}

func disabledModelSet(rows []ChannelModelDisable) map[string]bool {
	if len(rows) == 0 {
		return nil
	}
	set := make(map[string]bool, len(rows))
	for _, row := range rows {
		set[row.Model] = true
	}
	return set
}

// ActiveDisabledModels is the set of models currently disabled on a channel.
func ActiveDisabledModels(channelId int) map[string]bool {
	return disabledModelSet(ActiveChannelModelDisables(channelId)[channelId])
}

func cacheRemoveChannelModel(channelId int, modelName string) {
	if !common.MemoryCacheEnabled {
		return
	}
	channelSyncLock.Lock()
	defer channelSyncLock.Unlock()
	for group, model2channels := range group2model2channels {
		channels := model2channels[modelName]
		for i, id := range channels {
			if id == channelId {
				group2model2channels[group][modelName] = append(channels[:i:i], channels[i+1:]...)
				break
			}
		}
	}
}

// reapplyChannelModelDisables keeps disabled models disabled in abilities
// after a write that enabled every row of the given channels.
func reapplyChannelModelDisables(channelIds []int) {
	if len(channelIds) == 0 {
		return
	}
	for channelId, rows := range ActiveChannelModelDisables(channelIds...) {
		models := make([]string, 0, len(rows))
		for _, row := range rows {
			models = append(models, row.Model)
		}
		err := DB.Model(&Ability{}).Where("channel_id = ? AND model IN ?", channelId, models).
			Select("enabled").Update("enabled", false).Error
		if err != nil {
			common.SysLog(fmt.Sprintf("failed to keep models disabled: channel_id=%d, error=%v", channelId, err))
		}
	}
}

// dropRemovedModelDisables deletes the records of models the channel no
// longer lists, so a model added back later does not inherit one.
func dropRemovedModelDisables(tx *gorm.DB, channel *Channel) error {
	if !channelModelDisableTableExists(tx) {
		return nil
	}
	query := tx.Where("channel_id = ?", channel.Id)
	if served := servedModelNames(channel.Models); len(served) > 0 {
		query = query.Where("model NOT IN ?", served)
	}
	return query.Delete(&ChannelModelDisable{}).Error
}

// StartChannelModelDisableSweeper expires records once a minute on the
// master node. Routing does not wait for it (the cache ignores expired rows);
// it puts the abilities rows back, which the database routing path and the
// model list read.
func StartChannelModelDisableSweeper() {
	if !common.IsMasterNode {
		return
	}
	go func() {
		for {
			time.Sleep(time.Minute)
			func() {
				defer func() {
					if r := recover(); r != nil {
						common.SysLog(fmt.Sprintf("disabled-model sweeper panic: %v", r))
					}
				}()
				if n := ExpireChannelModelDisables(); n > 0 {
					common.SysLog(fmt.Sprintf("%d disabled channel models expired and route again", n))
				}
			}()
		}
	}()
}
