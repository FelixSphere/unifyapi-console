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

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// ChannelModelDisabledKey is the other_info key that records the models
// automatic disabling took off a channel that serves several models, as
// {"<model>": {"reason": "...", "time": <unix>}}. It is the record the cache
// routes by; the abilities rows are written to match so the database path
// routes the same way. A channel that never had a model disabled has no key,
// and every path below then does exactly what it did before.
const ChannelModelDisabledKey = "auto_disabled_models"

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

// AutoDisabledModels returns the models automatically disabled on this
// channel, or nil. It does not parse other_info unless the key is in it, so
// the cache rebuild costs nothing extra for channels without one.
func (channel *Channel) AutoDisabledModels() map[string]bool {
	if channel == nil || !strings.Contains(channel.OtherInfo, ChannelModelDisabledKey) {
		return nil
	}
	raw, ok := channel.GetOtherInfo()[ChannelModelDisabledKey].(map[string]interface{})
	if !ok || len(raw) == 0 {
		return nil
	}
	models := make(map[string]bool, len(raw))
	for name := range raw {
		models[name] = true
	}
	return models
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

// DisableChannelModel takes one model off a channel: it records the model in
// other_info, disables that channel x model in every group's abilities row,
// and drops the channel from that model's routing in the cache. The channel
// and its other models are untouched. It returns false when there is nothing
// to do (no such channel or model, or already disabled).
func DisableChannelModel(channelId int, modelName string, reason string) bool {
	return setChannelModelDisabled(channelId, modelName, true, reason)
}

// EnableChannelModel undoes DisableChannelModel. The abilities rows are
// enabled only while the channel itself is enabled; the cache routes the model
// again at its next sync, exactly as it does for a re-enabled channel.
func EnableChannelModel(channelId int, modelName string) bool {
	return setChannelModelDisabled(channelId, modelName, false, "")
}

func setChannelModelDisabled(channelId int, modelName string, disable bool, reason string) bool {
	modelName = strings.TrimSpace(modelName)
	if modelName == "" {
		return false
	}
	// The same lock UpdateChannelStatus holds, so the two never write
	// other_info from stale copies at the same time.
	channelStatusLock.Lock()
	defer channelStatusLock.Unlock()

	channel, err := GetChannelById(channelId, false)
	if err != nil {
		return false
	}
	info := channel.GetOtherInfo()
	disabled, _ := info[ChannelModelDisabledKey].(map[string]interface{})
	_, already := disabled[modelName]
	if disable == already {
		return false
	}
	if disable {
		if !channel.ServesModel(modelName) {
			return false
		}
		if disabled == nil {
			disabled = make(map[string]interface{})
		}
		disabled[modelName] = map[string]interface{}{
			"reason": reason,
			"time":   common.GetTimestamp(),
		}
	} else {
		delete(disabled, modelName)
	}
	if len(disabled) == 0 {
		delete(info, ChannelModelDisabledKey)
	} else {
		info[ChannelModelDisabledKey] = disabled
	}
	channel.SetOtherInfo(info)

	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&Channel{}).Where("id = ?", channelId).Update("other_info", channel.OtherInfo).Error; err != nil {
			return err
		}
		enabled := !disable && channel.Status == common.ChannelStatusEnabled
		if disable || enabled {
			return tx.Model(&Ability{}).Where("channel_id = ? AND model = ?", channelId, modelName).
				Select("enabled").Update("enabled", enabled).Error
		}
		return nil
	})
	if err != nil {
		common.SysLog(fmt.Sprintf("failed to update model status: channel_id=%d, model=%s, disable=%t, error=%v", channelId, modelName, disable, err))
		return false
	}
	cacheUpdateChannelModelDisabled(channelId, modelName, channel.OtherInfo, disable)
	return true
}

func cacheUpdateChannelModelDisabled(channelId int, modelName string, otherInfo string, disable bool) {
	if !common.MemoryCacheEnabled {
		return
	}
	channelSyncLock.Lock()
	defer channelSyncLock.Unlock()
	if cached, ok := channelsIDM[channelId]; ok {
		cached.OtherInfo = otherInfo
	}
	if !disable {
		return
	}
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

// reapplyChannelModelDisables keeps a channel's disabled models disabled in
// abilities after a write that enabled every row of the channel (a channel
// re-enabled by status or tag). Channels without a record are not touched.
func reapplyChannelModelDisables(channels []*Channel) {
	for _, channel := range channels {
		disabled := channel.AutoDisabledModels()
		if len(disabled) == 0 {
			continue
		}
		models := make([]string, 0, len(disabled))
		for name := range disabled {
			models = append(models, name)
		}
		err := DB.Model(&Ability{}).Where("channel_id = ? AND model IN ?", channel.Id, models).
			Select("enabled").Update("enabled", false).Error
		if err != nil {
			common.SysLog(fmt.Sprintf("failed to keep models disabled: channel_id=%d, error=%v", channel.Id, err))
		}
	}
}

func reapplyChannelModelDisablesWhere(query string, args ...interface{}) {
	var channels []*Channel
	err := DB.Select("id", "other_info").Where(query, args...).
		Where("other_info LIKE ?", "%"+ChannelModelDisabledKey+"%").Find(&channels).Error
	if err != nil {
		common.SysLog(fmt.Sprintf("failed to read disabled models: error=%v", err))
		return
	}
	reapplyChannelModelDisables(channels)
}
