package service

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type RetryParam struct {
	Ctx          *gin.Context
	TokenGroup   string
	ModelName    string
	RequestPath  string
	Retry        *int
	resetNextTry bool
}

func (p *RetryParam) GetRetry() int {
	if p.Retry == nil {
		return 0
	}
	return *p.Retry
}

func (p *RetryParam) SetRetry(retry int) {
	p.Retry = &retry
}

func (p *RetryParam) IncreaseRetry() {
	if p.resetNextTry {
		p.resetNextTry = false
		return
	}
	if p.Retry == nil {
		p.Retry = new(int)
	}
	*p.Retry++
}

func (p *RetryParam) ResetRetryNextTry() {
	p.resetNextTry = true
}

// CacheGetRandomSatisfiedChannel tries to get a random channel that satisfies the requirements.
// 尝试获取一个满足要求的随机渠道。
//
// For "auto" tokenGroup with cross-group Retry enabled:
// 对于启用了跨分组重试的 "auto" tokenGroup：
//
//   - Each group will exhaust all its priorities before moving to the next group.
//     每个分组会用完所有优先级后才会切换到下一个分组。
//
//   - Uses ContextKeyAutoGroupIndex to track current group index.
//     使用 ContextKeyAutoGroupIndex 跟踪当前分组索引。
//
//   - Uses ContextKeyAutoGroupRetryIndex to track the global Retry count when current group started.
//     使用 ContextKeyAutoGroupRetryIndex 跟踪当前分组开始时的全局重试次数。
//
//   - priorityRetry = Retry - startRetryIndex, represents the priority level within current group.
//     priorityRetry = Retry - startRetryIndex，表示当前分组内的优先级级别。
//
//   - When GetRandomSatisfiedChannel returns nil (priorities exhausted), moves to next group.
//     当 GetRandomSatisfiedChannel 返回 nil（优先级用完）时，切换到下一个分组。
//
// Example flow (2 groups, each with 2 priorities, RetryTimes=3):
// 示例流程（2个分组，每个有2个优先级，RetryTimes=3）：
//
//	Retry=0: GroupA, priority0 (startRetryIndex=0, priorityRetry=0)
//	         分组A, 优先级0
//
//	Retry=1: GroupA, priority1 (startRetryIndex=0, priorityRetry=1)
//	         分组A, 优先级1
//
//	Retry=2: GroupA exhausted → GroupB, priority0 (startRetryIndex=2, priorityRetry=0)
//	         分组A用完 → 分组B, 优先级0
//
//	Retry=3: GroupB, priority1 (startRetryIndex=2, priorityRetry=1)
//	         分组B, 优先级1
func CacheGetRandomSatisfiedChannel(param *RetryParam) (*model.Channel, string, error) {
	// UNIFYAPI-FORK: the chosen channel is admitted exactly, against its
	// counters, after it is chosen. One that refuses -- a hard-limited channel
	// that is full, or one this user has used up their allowance on -- is left
	// out and selection runs again, so traffic moves to whatever else can
	// serve and is refused only when nothing can.
	refused := model.ErrChannelHardRateLimited
	breakerBusy := false
	for attempt := 0; attempt <= model.MaxHardLimitReselects; attempt++ {
		channel, selectGroup, err := selectRandomSatisfiedChannel(param)
		if err != nil || channel == nil {
			return channel, selectGroup, err
		}
		// UNIFYAPI-FORK: a half-open channel takes a bounded number of
		// probes. One that lost the race for the last slot selects again;
		// the channel is then left out, or is the only one and is used.
		if !admitSelectedChannelBreaker(param.Ctx, channel.Id) {
			breakerBusy = true
			continue
		}
		breakerBusy = false
		// UNIFYAPI-FORK: per model where the channel limits the model on its
		// own; see model/unifyapi_channel_model_rate_limit.go.
		limitModel := model.RememberChannelLimitModel(param.Ctx, param.ModelName)
		switch AdmitSelectedChannelForModel(param.Ctx, channel, limitModel) {
		case ChannelAdmitted:
			if !channel.HardRateLimitFor(limitModel) {
				// UNIFYAPI-BRAND: count the request against the chosen
				// channel's RPM window. Only on the success path -- a channel
				// we did not end up using should not be charged for a request
				// it never received.
				model.RecordChannelModelRequest(param.Ctx, channel.Id, limitModel)
			}
			return channel, selectGroup, nil
		case ChannelUserLimited:
			refused = model.ErrChannelUserRateLimited
		default:
			refused = model.ErrChannelHardRateLimited
		}
	}
	if breakerBusy {
		// Not a rate limit: the caller is not told to slow down.
		refused = model.ErrChannelBreakerBusy
	}
	return nil, param.TokenGroup, refused
}

func selectRandomSatisfiedChannel(param *RetryParam) (*model.Channel, string, error) {
	// UNIFYAPI-BRAND: refresh the channel-saturation snapshot before selecting.
	// A no-op unless it is due, and deliberately here -- outside
	// channelSyncLock -- so the selection path itself never touches Redis.
	model.RefreshChannelRateLimits(param.Ctx)
	// UNIFYAPI-FORK: per-model limits are judged under the first attempt's
	// model name (model.RememberChannelLimitModel).
	if selection := ChannelSelectionOf(param.Ctx); selection != nil {
		selection.LimitModel = model.RememberChannelLimitModel(param.Ctx, param.ModelName)
	}

	var channel *model.Channel
	var err error
	hardLimited, userLimited := false, false
	excluded := UserLimitedChannels(param.Ctx)
	selectGroup := param.TokenGroup
	userGroup := common.GetContextKeyString(param.Ctx, constant.ContextKeyUserGroup)

	if param.TokenGroup == "auto" {
		autoGroups := GetRequestAutoGroups(param.Ctx, userGroup)
		if len(autoGroups) == 0 {
			return nil, selectGroup, errors.New("auto groups is not enabled")
		}

		// startGroupIndex: the group index to start searching from
		// startGroupIndex: 开始搜索的分组索引
		startGroupIndex := 0
		crossGroupRetry := common.GetContextKeyBool(param.Ctx, constant.ContextKeyTokenCrossGroupRetry)

		if lastGroupIndex, exists := common.GetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex); exists {
			if idx, ok := lastGroupIndex.(int); ok {
				startGroupIndex = idx
			}
		}

		for i := startGroupIndex; i < len(autoGroups); i++ {
			autoGroup := autoGroups[i]
			// Calculate priorityRetry for current group
			// 计算当前分组的 priorityRetry
			priorityRetry := param.GetRetry()
			// If moved to a new group, reset priorityRetry and update startRetryIndex
			// 如果切换到新分组，重置 priorityRetry 并更新 startRetryIndex
			if i > startGroupIndex {
				priorityRetry = 0
			}
			logger.LogDebug(param.Ctx, "Auto selecting group: %s, priorityRetry: %d", autoGroup, priorityRetry)

			var groupErr error
			channel, groupErr = model.GetRandomSatisfiedChannelSelecting(autoGroup, param.ModelName, priorityRetry, param.RequestPath, excluded, ChannelSelectionOf(param.Ctx))
			if errors.Is(groupErr, model.ErrChannelHardRateLimited) {
				hardLimited = true
			}
			if errors.Is(groupErr, model.ErrChannelUserRateLimited) {
				userLimited = true
			}
			if channel == nil {
				// Current group has no available channel for this model, try next group
				// 当前分组没有该模型的可用渠道，尝试下一个分组
				logger.LogDebug(param.Ctx, "No available channel in group %s for model %s at priorityRetry %d, trying next group", autoGroup, param.ModelName, priorityRetry)
				// 重置状态以尝试下一个分组
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i+1)
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupRetryIndex, 0)
				// Reset retry counter so outer loop can continue for next group
				// 重置重试计数器，以便外层循环可以为下一个分组继续
				param.SetRetry(0)
				continue
			}
			common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroup, autoGroup)
			selectGroup = autoGroup
			logger.LogDebug(param.Ctx, "Auto selected group: %s", autoGroup)

			// Prepare state for next retry
			// 为下一次重试准备状态
			if crossGroupRetry && priorityRetry >= common.RetryTimes {
				// Current group has exhausted all retries, prepare to switch to next group
				// This request still uses current group, but next retry will use next group
				// 当前分组已用完所有重试次数，准备切换到下一个分组
				// 本次请求仍使用当前分组，但下次重试将使用下一个分组
				logger.LogDebug(param.Ctx, "Current group %s retries exhausted (priorityRetry=%d >= RetryTimes=%d), preparing switch to next group for next retry", autoGroup, priorityRetry, common.RetryTimes)
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i+1)
				// Reset retry counter so outer loop can continue for next group
				// 重置重试计数器，以便外层循环可以为下一个分组继续
				param.SetRetry(0)
				param.ResetRetryNextTry()
			} else {
				// Stay in current group, save current state
				// 保持在当前分组，保存当前状态
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i)
			}
			break
		}
	} else {
		channel, err = model.GetRandomSatisfiedChannelSelecting(param.TokenGroup, param.ModelName, param.GetRetry(), param.RequestPath, excluded, ChannelSelectionOf(param.Ctx))
		if err != nil {
			return nil, param.TokenGroup, err
		}
	}
	if channel == nil && hardLimited {
		// UNIFYAPI-FORK: a later auto group having no channel at all must not
		// turn "full this minute" into "no available channel".
		return nil, selectGroup, model.ErrChannelHardRateLimited
	}
	if channel == nil && userLimited {
		return nil, selectGroup, model.ErrChannelUserRateLimited
	}
	return channel, selectGroup, nil
}
