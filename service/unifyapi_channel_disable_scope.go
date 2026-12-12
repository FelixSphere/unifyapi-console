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

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// ChannelDisableScope says what an error that ShouldDisableChannel accepted
// takes out of service. It matters only on a channel that serves more than one
// model: a channel with one model is disabled whole whatever the scope, as it
// always was.
type ChannelDisableScope int

const (
	// DisableScopeChannel: the key or the account behind it is unusable, so
	// every model on the channel would fail the same way.
	DisableScopeChannel ChannelDisableScope = iota
	// DisableScopeModel: the error can be about this one model (no access to
	// it, not enabled in the region); other models on the key may work.
	DisableScopeModel
)

// The one place errors are classified into channel-level and model-level.
//
// Model-level, when nothing channel-level is also present:
//   - HTTP 403 and 404, when they are configured disable codes. Upstreams
//     answer "no access to this model" and "model not found / not enabled"
//     with these.
//   - The keywords below. "Permission denied" (Vertex, Bedrock) and
//     "Operation not allowed" are what upstreams say when a key lacks access
//     to one model or one model's feature.
//
// Channel-level (whole channel disabled, as before):
//   - channel errors (types.IsChannelError), raised by our own channel setup;
//   - every other configured disable status code: 401 (bad key), 402
//     (payment), and anything an operator adds;
//   - every other configured keyword, including ones added later: credit
//     balance too low, organization disabled, exceeded quota, invalid security
//     token, account not authorized, BALANCE_EXHAUSTED.
//
// Channel-level wins: a 401 that says "Permission denied", or a 403 that says
// "Your credit balance is too low", disables the channel. A keyword or code
// not named here is channel-level, so an unknown signal behaves as it did.
var (
	modelScopedDisableStatusCodes = map[int]struct{}{403: {}, 404: {}}
	modelScopedDisableKeywords    = []string{"permission denied", "operation not allowed"}
)

func ChannelDisableScopeFor(err *types.NewAPIError) ChannelDisableScope {
	if err == nil || types.IsChannelError(err) {
		return DisableScopeChannel
	}
	modelSignal := false
	if operation_setting.ShouldDisableByStatusCode(err.StatusCode) {
		if _, ok := modelScopedDisableStatusCodes[err.StatusCode]; !ok {
			return DisableScopeChannel
		}
		modelSignal = true
	}
	// The same search ShouldDisableChannel runs, so the same keywords match.
	_, matched := AcSearch(strings.ToLower(err.Error()), operation_setting.AutomaticDisableKeywords, false)
	for _, keyword := range matched {
		if !isModelScopedDisableKeyword(keyword) {
			return DisableScopeChannel
		}
		modelSignal = true
	}
	if modelSignal {
		return DisableScopeModel
	}
	return DisableScopeChannel
}

func isModelScopedDisableKeyword(keyword string) bool {
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	for _, scoped := range modelScopedDisableKeywords {
		if keyword == scoped {
			return true
		}
	}
	return false
}

// DisableChannelOrModel is what the relay calls once ShouldDisableChannel has
// said yes. A model-level error on a channel that serves more than one model,
// including modelName, disables that model alone; everything else goes to
// DisableChannel unchanged.
func DisableChannelOrModel(channelError types.ChannelError, modelName string, err *types.NewAPIError, reason string) {
	if modelName != "" && ChannelDisableScopeFor(err) == DisableScopeModel {
		channel, lookupErr := model.CacheGetChannel(channelError.ChannelId)
		if lookupErr == nil && channel != nil && channel.ServesManyModels() && channel.ServesModel(modelName) {
			DisableChannelModel(channelError, modelName, reason)
			return
		}
	}
	DisableChannel(channelError, reason)
}

func DisableChannelModel(channelError types.ChannelError, modelName string, reason string) {
	common.SysLog(fmt.Sprintf("通道「%s」（#%d）模型 %s 发生错误，准备禁用该模型，原因：%s", channelError.ChannelName, channelError.ChannelId, modelName, common.LocalLogPreview(reason)))
	if !channelError.AutoBan {
		common.SysLog(fmt.Sprintf("通道「%s」（#%d）未启用自动禁用功能，跳过禁用操作", channelError.ChannelName, channelError.ChannelId))
		return
	}
	if model.DisableChannelModel(channelError.ChannelId, modelName, reason) {
		subject := fmt.Sprintf("通道「%s」（#%d）的模型 %s 已被禁用", channelError.ChannelName, channelError.ChannelId, modelName)
		content := fmt.Sprintf("通道「%s」（#%d）的模型 %s 已被禁用，其他模型不受影响，原因：%s", channelError.ChannelName, channelError.ChannelId, modelName, reason)
		NotifyRootUser(formatModelNotifyType(channelError.ChannelId, modelName, common.ChannelStatusAutoDisabled), subject, content)
	}
}

func EnableChannelModel(channelId int, channelName string, modelName string) bool {
	if !model.EnableChannelModel(channelId, modelName) {
		return false
	}
	common.SysLog(fmt.Sprintf("通道「%s」（#%d）模型 %s 测试成功，已重新启用", channelName, channelId, modelName))
	subject := fmt.Sprintf("通道「%s」（#%d）的模型 %s 已被启用", channelName, channelId, modelName)
	NotifyRootUser(formatModelNotifyType(channelId, modelName, common.ChannelStatusEnabled), subject, subject)
	return true
}

func formatModelNotifyType(channelId int, modelName string, status int) string {
	return fmt.Sprintf("%s:%s", formatNotifyType(channelId, status), modelName)
}
