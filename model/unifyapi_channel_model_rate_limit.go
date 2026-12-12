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
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

// UNIFYAPI-FORK: a channel's RPM/TPM can be set per model.
//
// A channel is meant to be one customer x one supplier x one model vendor,
// holding every model of that vendor. A supplier's quota is per model, so one
// channel-wide counter would let a busy model starve the others. A model named
// in the channel's settings.model_rate_limits is therefore counted in its own
// window, keyed by channel AND model, and limited by its own numbers only. A
// model that is not named shares the channel's RateLimitRPM/RateLimitTPM and
// the channel's counter exactly as before, so a channel with no entries keeps
// its Redis keys, its in-process fallback and its behaviour unchanged.
//
// WHICH NAME. The model name the client asked for (original_model): it is the
// name abilities are stored under and the one selection routes by, so the
// limit an operator writes next to a model in the channel's model list is the
// one that is enforced. The mapped upstream name is not used.
//
// Soft or hard follows the channel's hard_rate_limit setting, as the
// channel-wide limit does. The per-user allowance on a channel
// (user_rate_limit) is still channel-wide.

type channelModelLimitKey struct {
	channelId int
	model     string
}

type parsedChannelModelLimits struct {
	raw    string
	hard   bool
	limits map[string]dto.ChannelModelRateLimit
}

// channelModelLimitsParsed caches the parse of a channel's settings by
// channel id. An entry is reused only while the settings string is the same,
// so an edited channel is re-read on its next use.
var channelModelLimitsParsed sync.Map // int -> *parsedChannelModelLimits

func (channel *Channel) parsedModelRateLimits() *parsedChannelModelLimits {
	if channel == nil || !strings.Contains(channel.OtherSettings, "model_rate_limits") {
		return nil
	}
	if cached, ok := channelModelLimitsParsed.Load(channel.Id); ok {
		if parsed := cached.(*parsedChannelModelLimits); parsed.raw == channel.OtherSettings {
			return parsed
		}
	}
	settings := dto.ChannelOtherSettings{}
	parsed := &parsedChannelModelLimits{raw: channel.OtherSettings}
	if err := common.UnmarshalJsonStr(channel.OtherSettings, &settings); err == nil {
		parsed.hard = settings.HardRateLimit
		for name, limit := range settings.ModelRateLimits {
			if name == "" || (limit.RPM <= 0 && limit.TPM <= 0) {
				continue
			}
			if parsed.limits == nil {
				parsed.limits = map[string]dto.ChannelModelRateLimit{}
			}
			parsed.limits[name] = limit
		}
	}
	channelModelLimitsParsed.Store(channel.Id, parsed)
	return parsed
}

// ModelRateLimit returns the model's own limit on this channel, and false when
// the model has none and the channel-wide limit applies.
//
// A dimension the entry leaves out (or sets to 0) takes the channel-wide value
// for that dimension, counted in the model's own window. An entry that names
// only a TPM must not lift the channel's RPM for that model: per-model entries
// are how anti-distillation caps survive a channel merge. A dimension neither
// the entry nor the channel sets stays unlimited.
func (channel *Channel) ModelRateLimit(modelName string) (dto.ChannelModelRateLimit, bool) {
	if modelName == "" {
		return dto.ChannelModelRateLimit{}, false
	}
	parsed := channel.parsedModelRateLimits()
	if parsed == nil {
		return dto.ChannelModelRateLimit{}, false
	}
	limit, ok := parsed.limits[modelName]
	if !ok {
		return dto.ChannelModelRateLimit{}, false
	}
	return channel.effectiveModelLimit(limit), true
}

func (channel *Channel) effectiveModelLimit(limit dto.ChannelModelRateLimit) dto.ChannelModelRateLimit {
	if limit.RPM <= 0 {
		limit.RPM = int64(channel.GetRateLimitRPM())
	}
	if limit.TPM <= 0 {
		limit.TPM = int64(channel.GetRateLimitTPM())
	}
	return limit
}

// HasModelRateLimits reports whether any model on this channel has its own limit.
func (channel *Channel) HasModelRateLimits() bool {
	parsed := channel.parsedModelRateLimits()
	return parsed != nil && len(parsed.limits) > 0
}

// HardRateLimitFor is HardRateLimit for one model: the channel-wide answer for
// a model without its own limit, and the channel's hard_rate_limit switch for
// one with.
func (channel *Channel) HardRateLimitFor(modelName string) bool {
	if _, ok := channel.ModelRateLimit(modelName); ok {
		return channel.parsedModelRateLimits().hard
	}
	return channel.HardRateLimit()
}

// The channel-wide key is chLimit:<kind>:<channel>:<window>. The model key has
// its own prefix so the two can never be confused, whatever a model is called.
func channelModelWindowKey(kind string, channelId int, modelName string, now time.Time) string {
	return fmt.Sprintf("chLimitModel:%s:%d:%s:%d", kind, channelId, modelName, channelLimitWindowIndex(now))
}

// channelModelSaturated is the soft-limit snapshot for model windows, built
// alongside channelSaturated by RefreshChannelRateLimits.
var channelModelSaturated atomic.Value // map[channelModelLimitKey]struct{}

// modelLimitedChannels returns the channels with at least one model limit.
func modelLimitedChannels() []*Channel {
	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	out := make([]*Channel, 0)
	for _, ch := range channelsIDM {
		if ch != nil && ch.HasModelRateLimits() {
			out = append(out, ch)
		}
	}
	return out
}

type channelModelProbe struct {
	key            channelModelLimitKey
	limit          dto.ChannelModelRateLimit
	rpmCmd, tpmCmd *redis.StringCmd
}

// queueChannelModelProbes adds a GET per model window to the refresh pipeline.
func queueChannelModelProbes(ctx context.Context, pipe redis.Pipeliner, channels []*Channel, now time.Time) []channelModelProbe {
	probes := make([]channelModelProbe, 0)
	for _, ch := range channels {
		for name, limit := range ch.parsedModelRateLimits().limits {
			limit = ch.effectiveModelLimit(limit)
			p := channelModelProbe{key: channelModelLimitKey{ch.Id, name}, limit: limit}
			if limit.RPM > 0 {
				p.rpmCmd = pipe.Get(ctx, channelModelWindowKey("rpm", ch.Id, name, now))
			}
			if limit.TPM > 0 {
				p.tpmCmd = pipe.Get(ctx, channelModelWindowKey("tpm", ch.Id, name, now))
			}
			probes = append(probes, p)
		}
	}
	return probes
}

func storeChannelModelSaturation(probes []channelModelProbe) {
	next := make(map[channelModelLimitKey]struct{})
	for _, p := range probes {
		if p.rpmCmd != nil && counterValue(p.rpmCmd) >= p.limit.RPM {
			next[p.key] = struct{}{}
			continue
		}
		if p.tpmCmd != nil && counterValue(p.tpmCmd) >= p.limit.TPM {
			next[p.key] = struct{}{}
		}
	}
	channelModelSaturated.Store(next)
}

// dropRateLimitedChannelsForModel is dropRateLimitedChannels for a request
// for modelName. A candidate with a limit for that model is judged by the
// model's window, every other candidate exactly as dropRateLimitedChannels
// judges it.
func dropRateLimitedChannelsForModel(candidates []*Channel, modelName string) []*Channel {
	snapshot, _ := channelSaturated.Load().(map[int]struct{})
	modelSnapshot, _ := channelModelSaturated.Load().(map[channelModelLimitKey]struct{})
	if len(modelSnapshot) == 0 && len(snapshot) == 0 {
		return candidates
	}
	out := make([]*Channel, 0, len(candidates))
	for _, ch := range candidates {
		if _, ok := ch.ModelRateLimit(modelName); ok {
			if _, over := modelSnapshot[channelModelLimitKey{ch.Id, modelName}]; over {
				continue
			}
		} else if _, over := snapshot[ch.Id]; over {
			continue
		}
		out = append(out, ch)
	}
	return out
}

// RecordChannelModelRequest is RecordChannelRequest for a request for
// modelName: the model's window when it has its own limit, the channel's
// otherwise.
func RecordChannelModelRequest(ctx context.Context, channelId int, modelName string) {
	if !common.RedisEnabled {
		return
	}
	ch := getChannelForLimit(channelId)
	limit, ok := ch.ModelRateLimit(modelName)
	if !ok {
		RecordChannelRequest(ctx, channelId)
		return
	}
	if limit.RPM <= 0 {
		return
	}
	key := channelModelWindowKey("rpm", channelId, modelName, time.Now())
	pipe := common.RDB.Pipeline()
	pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, channelLimitKeyTTL)
	_, _ = pipe.Exec(ctx)
}

// RecordChannelModelTokens is RecordChannelTokens for a request for
// modelName, with the same split.
func RecordChannelModelTokens(ctx context.Context, channelId int, modelName string, tokens int) {
	ch := getChannelForLimit(channelId)
	limit, ok := ch.ModelRateLimit(modelName)
	if !ok {
		RecordChannelTokens(ctx, channelId, tokens)
		return
	}
	if tokens <= 0 || limit.TPM <= 0 {
		return
	}
	key := channelModelLimitKey{channelId, modelName}
	if ch.HardRateLimitFor(modelName) {
		hardModelLocalAdd(key, channelLimitWindowIndex(time.Now()), 0, int64(tokens))
	}
	if !common.RedisEnabled {
		return
	}
	redisKey := channelModelWindowKey("tpm", channelId, modelName, time.Now())
	pipe := common.RDB.Pipeline()
	pipe.IncrBy(ctx, redisKey, int64(tokens))
	pipe.Expire(ctx, redisKey, channelLimitKeyTTL)
	_, _ = pipe.Exec(ctx)
}

// channelModelHardClosed is channelHardClosed for model windows.
var (
	channelModelHardClosed   atomic.Value // map[channelModelLimitKey]int64
	channelModelHardClosedMu sync.Mutex
)

func closeHardChannelModel(key channelModelLimitKey, window int64) {
	channelModelHardClosedMu.Lock()
	defer channelModelHardClosedMu.Unlock()
	closed, _ := channelModelHardClosed.Load().(map[channelModelLimitKey]int64)
	if closed[key] == window {
		return
	}
	next := make(map[channelModelLimitKey]int64, len(closed)+1)
	for k, w := range closed {
		if w >= window {
			next[k] = w
		}
	}
	next[key] = window
	channelModelHardClosed.Store(next)
}

// dropHardRateLimitedChannelIdsForModel is dropHardRateLimitedChannelIds for
// a request for modelName. Called under channelSyncLock.
func dropHardRateLimitedChannelIdsForModel(channelIds []int, modelName string) []int {
	closedModels, _ := channelModelHardClosed.Load().(map[channelModelLimitKey]int64)
	closed, _ := channelHardClosed.Load().(map[int]int64)
	if len(closedModels) == 0 && len(closed) == 0 {
		return channelIds
	}
	window := channelLimitWindowIndex(time.Now())
	var open []int
	for i, id := range channelIds {
		var isClosed bool
		if _, ok := channelsIDM[id].ModelRateLimit(modelName); ok {
			w, found := closedModels[channelModelLimitKey{id, modelName}]
			isClosed = found && w == window
		} else {
			w, found := closed[id]
			isClosed = found && w == window
		}
		if isClosed {
			if open == nil {
				open = append(make([]int, 0, len(channelIds)), channelIds[:i]...)
			}
			continue
		}
		if open != nil {
			open = append(open, id)
		}
	}
	if open == nil {
		return channelIds
	}
	return open
}

// hardModelLocal is hardLocal for model windows.
var hardModelLocal struct {
	sync.Mutex
	window   int64
	requests map[channelModelLimitKey]int64
	tokens   map[channelModelLimitKey]int64
}

func hardModelLocalAdd(key channelModelLimitKey, window int64, requests int64, tokens int64) (int64, int64) {
	hardModelLocal.Lock()
	defer hardModelLocal.Unlock()
	if hardModelLocal.window != window || hardModelLocal.requests == nil {
		hardModelLocal.window = window
		hardModelLocal.requests = map[channelModelLimitKey]int64{}
		hardModelLocal.tokens = map[channelModelLimitKey]int64{}
	}
	hardModelLocal.requests[key] += requests
	hardModelLocal.tokens[key] += tokens
	return hardModelLocal.requests[key], hardModelLocal.tokens[key]
}

// AdmitChannelModelRequest is AdmitChannelRequest for a request for
// modelName. A model without its own limit is admitted exactly as
// AdmitChannelRequest admits it.
func AdmitChannelModelRequest(ctx context.Context, channel *Channel, modelName string) bool {
	limit, ok := channel.ModelRateLimit(modelName)
	if !ok {
		return AdmitChannelRequest(ctx, channel)
	}
	if !channel.HardRateLimitFor(modelName) {
		return true
	}
	key := channelModelLimitKey{channel.Id, modelName}
	now := time.Now()
	window := channelLimitWindowIndex(now)
	requests, tokens := hardModelLocalAdd(key, window, 1, 0)

	if !common.RedisEnabled {
		warnHardLimitIsLocal("Redis is not enabled")
	} else {
		pipe := common.RDB.Pipeline()
		var incr *redis.IntCmd
		var used *redis.StringCmd
		if limit.RPM > 0 {
			redisKey := channelModelWindowKey("rpm", channel.Id, modelName, now)
			incr = pipe.Incr(ctx, redisKey)
			pipe.Expire(ctx, redisKey, channelLimitKeyTTL)
		}
		if limit.TPM > 0 {
			used = pipe.Get(ctx, channelModelWindowKey("tpm", channel.Id, modelName, now))
		}
		if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
			warnHardLimitIsLocal(fmt.Sprintf("Redis failed for channel #%d model %s: %v", channel.Id, modelName, err))
		} else {
			if incr != nil {
				requests = incr.Val()
			}
			if used != nil {
				tokens = counterValue(used)
			}
		}
	}

	over := (limit.RPM > 0 && requests > limit.RPM) || (limit.TPM > 0 && tokens >= limit.TPM)
	if over || (limit.RPM > 0 && requests == limit.RPM) {
		closeHardChannelModel(key, window)
	}
	return !over
}

const channelLimitModelContextKey = "unifyapi_channel_limit_model"

// RememberChannelLimitModel fixes the model a request's per-model limits are
// counted under to the name of its first attempt, and returns that name. A
// retry can rename the model (relay/helper/model_mapped.go appends
// -openai-compact to the mapped name, relay/gemini_handler.go appends
// -nothinking); counting the retry under the new name would miss the model's
// entry and fall back to a channel-wide limit that a merged channel may not
// have. The first non-empty name wins; later calls only read it.
func RememberChannelLimitModel(c *gin.Context, modelName string) string {
	if c == nil {
		return modelName
	}
	if stored := c.GetString(channelLimitModelContextKey); stored != "" {
		return stored
	}
	if modelName != "" {
		c.Set(channelLimitModelContextKey, modelName)
	}
	return modelName
}

// channelLimitModelName is the model a finished request is counted under: the
// name fixed at the first attempt, else the name the distributor stored, else
// the logged name for a caller that went through neither.
func channelLimitModelName(c *gin.Context, logged string) string {
	if c != nil {
		if name := c.GetString(channelLimitModelContextKey); name != "" {
			return name
		}
		if name := common.GetContextKeyString(c, constant.ContextKeyOriginalModel); name != "" {
			return name
		}
	}
	return logged
}
