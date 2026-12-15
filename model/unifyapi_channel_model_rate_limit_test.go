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
	"net/http/httptest"
	"sort"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resetModelLimitState(t *testing.T) {
	t.Helper()
	reset := func() {
		channelModelSaturated.Store(map[channelModelLimitKey]struct{}{})
		channelModelHardClosed.Store(map[channelModelLimitKey]int64{})
		hardModelLocal.Lock()
		hardModelLocal.requests, hardModelLocal.tokens = nil, nil
		hardModelLocal.Unlock()
	}
	reset()
	t.Cleanup(reset)
}

func redisState(srv *miniredis.Miniredis) map[string]string {
	out := map[string]string{}
	keys := srv.Keys()
	sort.Strings(keys)
	for _, key := range keys {
		value, _ := srv.Get(key)
		out[key] = value
	}
	return out
}

// The channels a merge leaves untouched: no entries, entries for other models,
// and entries that are all zero (ignored).
func unaffectedChannels() []*Channel {
	return []*Channel{
		{Id: 501, RateLimitRPM: intPtr(3), RateLimitTPM: intPtr(1000)},
		{Id: 502, RateLimitRPM: intPtr(3), RateLimitTPM: intPtr(1000), OtherSettings: `{"model_rate_limits":{"other-model":{"rpm":1}}}`},
		{Id: 503, RateLimitRPM: intPtr(3), RateLimitTPM: intPtr(1000), OtherSettings: `{"model_rate_limits":{"m":{}}}`},
		{Id: 504, RateLimitRPM: intPtr(3), RateLimitTPM: intPtr(1000), OtherSettings: hardSetting},
		{Id: 505, RateLimitRPM: intPtr(3), OtherSettings: `{"hard_rate_limit":true,"model_rate_limits":{"other-model":{"rpm":1}}}`},
	}
}

// Old and new recording paths, run on the same inputs against two Redis
// servers, must leave byte-identical keys and values.
func TestModelRecordingWritesTheChannelKeysWhenTheModelHasNoLimit(t *testing.T) {
	for _, ch := range unaffectedChannels() {
		ctx := context.Background()
		withCachedChannels(t, ch)

		oldSrv := useChannelLimitRedis(t)
		resetHardLimitState(t)
		for i := 0; i < 4; i++ {
			RecordChannelRequest(ctx, ch.Id)
			RecordChannelTokens(ctx, ch.Id, 300)
		}
		oldState := redisState(oldSrv)

		newSrv := useChannelLimitRedis(t)
		resetHardLimitState(t)
		for i := 0; i < 4; i++ {
			RecordChannelModelRequest(ctx, ch.Id, "m")
			RecordChannelModelTokens(ctx, ch.Id, "m", 300)
		}
		assert.Equal(t, oldState, redisState(newSrv), "channel %d", ch.Id)
	}
}

func TestModelAdmissionMatchesChannelAdmissionWhenTheModelHasNoLimit(t *testing.T) {
	for _, ch := range unaffectedChannels() {
		ctx := context.Background()
		withCachedChannels(t, ch)

		run := func(admit func() bool) ([]bool, map[string]string, map[int]int64) {
			srv := useChannelLimitRedis(t)
			resetHardLimitState(t)
			resetModelLimitState(t)
			var got []bool
			for i := 0; i < 6; i++ {
				got = append(got, admit())
			}
			closed, _ := channelHardClosed.Load().(map[int]int64)
			return got, redisState(srv), closed
		}
		oldAdmits, oldState, oldClosed := run(func() bool { return AdmitChannelRequest(ctx, ch) })
		newAdmits, newState, newClosed := run(func() bool { return AdmitChannelModelRequest(ctx, ch, "m") })
		assert.Equal(t, oldAdmits, newAdmits, "channel %d", ch.Id)
		assert.Equal(t, oldState, newState, "channel %d", ch.Id)
		assert.Equal(t, oldClosed, newClosed, "channel %d", ch.Id)
	}
}

func TestModelAdmissionWithoutRedisMatchesChannelAdmission(t *testing.T) {
	prevEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = prevEnabled })
	ch := &Channel{Id: 506, RateLimitRPM: intPtr(2), OtherSettings: `{"hard_rate_limit":true,"model_rate_limits":{"x":{"rpm":9}}}`}
	withCachedChannels(t, ch)
	ctx := context.Background()

	resetHardLimitState(t)
	var oldAdmits []bool
	for i := 0; i < 4; i++ {
		oldAdmits = append(oldAdmits, AdmitChannelRequest(ctx, ch))
	}
	resetHardLimitState(t)
	var newAdmits []bool
	for i := 0; i < 4; i++ {
		newAdmits = append(newAdmits, AdmitChannelModelRequest(ctx, ch, "m"))
	}
	assert.Equal(t, []bool{true, true, false, false}, oldAdmits)
	assert.Equal(t, oldAdmits, newAdmits)
}

func TestModelDropsMatchChannelDropsWhenNoCandidateLimitsTheModel(t *testing.T) {
	resetModelLimitState(t)
	candidates := unaffectedChannels()
	withCachedChannels(t, candidates...)
	t.Cleanup(func() {
		channelSaturated.Store(map[int]struct{}{})
		channelHardClosed.Store(map[int]int64{})
	})
	ids := []int{501, 502, 503, 504, 505}
	window := channelLimitWindowIndex(time.Now())

	for mask := 0; mask < 1<<len(candidates); mask++ {
		saturated := map[int]struct{}{}
		closed := map[int]int64{}
		for i, ch := range candidates {
			if mask&(1<<i) != 0 {
				saturated[ch.Id] = struct{}{}
				closed[ch.Id] = window
			}
		}
		channelSaturated.Store(saturated)
		channelHardClosed.Store(closed)
		// A model window that is full must not change anything for model "m".
		channelModelSaturated.Store(map[channelModelLimitKey]struct{}{{502, "other-model"}: {}})
		channelModelHardClosed.Store(map[channelModelLimitKey]int64{{505, "other-model"}: window})

		assert.Equal(t, dropRateLimitedChannels(candidates), dropRateLimitedChannelsForModel(candidates, "m"), "mask %b", mask)
		channelSyncLock.RLock()
		assert.Equal(t, dropHardRateLimitedChannelIds(ids), dropHardRateLimitedChannelIdsForModel(ids, "m"), "mask %b", mask)
		channelSyncLock.RUnlock()
	}
}

func TestAModelWithItsOwnLimitIsCountedAndSaturatedOnItsOwn(t *testing.T) {
	srv := useChannelLimitRedis(t)
	resetModelLimitState(t)
	ctx := context.Background()
	ch := &Channel{Id: 520, RateLimitRPM: intPtr(100), OtherSettings: `{"model_rate_limits":{"claude-a":{"rpm":2,"tpm":1000}}}`}
	withCachedChannels(t, ch)

	RecordChannelModelRequest(ctx, 520, "claude-a")
	RecordChannelModelRequest(ctx, 520, "claude-b")
	forceRefresh(ctx)
	assert.False(t, channelModelIsRateLimited(520, "claude-a"))

	RecordChannelModelRequest(ctx, 520, "claude-a")
	forceRefresh(ctx)
	assert.True(t, channelModelIsRateLimited(520, "claude-a"), "2 of 2 for the model")
	assert.False(t, channelModelIsRateLimited(520, "claude-b"), "the other model shares the channel's 100")
	assert.False(t, ChannelIsRateLimited(520), "the channel-wide window saw one request")

	now := time.Now()
	modelKey := channelModelWindowKey("rpm", 520, "claude-a", now)
	channelKey := channelWindowKey("rpm", 520, now)
	got, _ := srv.Get(modelKey)
	assert.Equal(t, "2", got)
	got, _ = srv.Get(channelKey)
	assert.Equal(t, "1", got, "only claude-b reached the channel counter")
}

func TestAModelTPMLimitSaturatesOnTokens(t *testing.T) {
	useChannelLimitRedis(t)
	resetModelLimitState(t)
	ctx := context.Background()
	ch := &Channel{Id: 521, OtherSettings: `{"model_rate_limits":{"glm-5":{"tpm":1000}}}`}
	withCachedChannels(t, ch)

	RecordChannelModelTokens(ctx, 521, "glm-5", 400)
	forceRefresh(ctx)
	require.False(t, channelModelIsRateLimited(521, "glm-5"))
	RecordChannelModelTokens(ctx, 521, "glm-5", 700)
	forceRefresh(ctx)
	assert.True(t, channelModelIsRateLimited(521, "glm-5"))
	assert.False(t, channelModelIsRateLimited(521, "glm-4"), "a channel without a channel-wide limit stays unlimited for other models")
}

func TestSelectionSkipsAChannelWhoseModelIsSaturated(t *testing.T) {
	useChannelLimitRedis(t)
	resetHardLimitState(t)
	resetModelLimitState(t)
	ctx := context.Background()
	busy := &Channel{Id: 530, OtherSettings: `{"model_rate_limits":{"m1":{"rpm":1}}}`}
	idle := &Channel{Id: 531}
	withRoutedChannels(t, "g", "m1", busy, idle)
	channelSyncLock.Lock()
	group2model2channels["g"]["m2"] = []int{530}
	channelSyncLock.Unlock()

	RecordChannelModelRequest(ctx, 530, "m1")
	forceRefresh(ctx)
	for i := 0; i < 20; i++ {
		got, err := GetRandomSatisfiedChannel("g", "m1", 0, "/v1/chat/completions")
		require.NoError(t, err)
		require.Equal(t, idle, got, "the busy channel is full for m1")
	}
	got, err := GetRandomSatisfiedChannel("g", "m2", 0, "/v1/chat/completions")
	require.NoError(t, err)
	assert.Equal(t, busy, got, "and still serves m2")
}

func TestAHardModelLimitRefusesThatModelOnly(t *testing.T) {
	useChannelLimitRedis(t)
	resetHardLimitState(t)
	resetModelLimitState(t)
	ctx := context.Background()
	// No channel-wide limit at all: only the model is capped.
	ch := &Channel{Id: 540, OtherSettings: `{"hard_rate_limit":true,"model_rate_limits":{"m1":{"rpm":1}}}`}
	withRoutedChannels(t, "g", "m1", ch)
	channelSyncLock.Lock()
	group2model2channels["g"]["m2"] = []int{540}
	channelSyncLock.Unlock()

	assert.False(t, ch.HardRateLimit(), "the channel-wide limit is still off")
	assert.True(t, ch.HardRateLimitFor("m1"))
	assert.False(t, ch.HardRateLimitFor("m2"))

	require.True(t, AdmitChannelModelRequest(ctx, ch, "m1"))
	got, err := GetRandomSatisfiedChannel("g", "m1", 0, "/v1/chat/completions")
	assert.Nil(t, got)
	assert.ErrorIs(t, err, ErrChannelHardRateLimited)
	assert.False(t, AdmitChannelModelRequest(ctx, ch, "m1"))

	for i := 0; i < 5; i++ {
		got, err = GetRandomSatisfiedChannel("g", "m2", 0, "/v1/chat/completions")
		require.NoError(t, err)
		require.Equal(t, ch, got)
		require.True(t, AdmitChannelModelRequest(ctx, ch, "m2"), "m2 has no limit")
	}
}

func TestAHardModelTPMLimitClosesOnRecordedTokens(t *testing.T) {
	useChannelLimitRedis(t)
	resetHardLimitState(t)
	resetModelLimitState(t)
	ctx := context.Background()
	ch := &Channel{Id: 541, RateLimitTPM: intPtr(1_000_000), OtherSettings: `{"hard_rate_limit":true,"model_rate_limits":{"m1":{"tpm":500}}}`}
	withCachedChannels(t, ch)

	require.True(t, AdmitChannelModelRequest(ctx, ch, "m1"))
	RecordChannelModelTokens(ctx, 541, "m1", 600)
	assert.False(t, AdmitChannelModelRequest(ctx, ch, "m1"))
	assert.True(t, AdmitChannelModelRequest(ctx, ch, "m2"), "m2 is under the channel's 1M")
}

func TestModelLimitsAreReReadWhenTheSettingsChange(t *testing.T) {
	ch := &Channel{Id: 550, OtherSettings: `{"model_rate_limits":{"m":{"rpm":5}}}`}
	limit, ok := ch.ModelRateLimit("m")
	require.True(t, ok)
	assert.Equal(t, int64(5), limit.RPM)

	ch2 := &Channel{Id: 550, OtherSettings: `{"model_rate_limits":{"m":{"rpm":7}}}`}
	limit, ok = ch2.ModelRateLimit("m")
	require.True(t, ok)
	assert.Equal(t, int64(7), limit.RPM)

	_, ok = (&Channel{Id: 550}).ModelRateLimit("m")
	assert.False(t, ok)
	_, ok = (&Channel{Id: 551, OtherSettings: `not json model_rate_limits`}).ModelRateLimit("m")
	assert.False(t, ok, "unparseable settings fall back to the channel-wide limit")
	_, ok = (*Channel)(nil).ModelRateLimit("m")
	assert.False(t, ok)
}

func TestFinishedRequestsAreCountedUnderTheRequestedModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	assert.Equal(t, "logged", channelLimitModelName(c, "logged"))
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "asked")
	assert.Equal(t, "asked", channelLimitModelName(c, "logged"))
	assert.Equal(t, "logged", channelLimitModelName(nil, "logged"))
}

// channelModelIsRateLimited answers for one model from the snapshots: the
// model's own window when it has one, the channel's otherwise.
func channelModelIsRateLimited(channelId int, modelName string) bool {
	ch := getChannelForLimit(channelId)
	if _, ok := ch.ModelRateLimit(modelName); ok {
		snapshot, _ := channelModelSaturated.Load().(map[channelModelLimitKey]struct{})
		_, over := snapshot[channelModelLimitKey{channelId, modelName}]
		return over
	}
	return ChannelIsRateLimited(channelId)
}

// An entry that names one dimension inherits the channel's value for the
// other, counted in the model's own window. A merged channel's anti-
// distillation RPM must not disappear because an entry only set TPM.
func TestAMissingDimensionInheritsTheChannelValue(t *testing.T) {
	ch := &Channel{Id: 560, RateLimitRPM: intPtr(30), RateLimitTPM: intPtr(9000),
		OtherSettings: `{"model_rate_limits":{"tpm-only":{"tpm":500},"rpm-only":{"rpm":5},"zero-rpm":{"rpm":0,"tpm":700}}}`}
	limit, ok := ch.ModelRateLimit("tpm-only")
	require.True(t, ok)
	assert.Equal(t, int64(30), limit.RPM, "RPM inherited from the channel")
	assert.Equal(t, int64(500), limit.TPM)
	limit, _ = ch.ModelRateLimit("rpm-only")
	assert.Equal(t, int64(5), limit.RPM)
	assert.Equal(t, int64(9000), limit.TPM, "TPM inherited from the channel")
	limit, _ = ch.ModelRateLimit("zero-rpm")
	assert.Equal(t, int64(30), limit.RPM, "0 is the same as absent")

	bare := &Channel{Id: 561, OtherSettings: `{"model_rate_limits":{"tpm-only":{"tpm":500}}}`}
	limit, _ = bare.ModelRateLimit("tpm-only")
	assert.Equal(t, int64(0), limit.RPM, "neither the entry nor the channel sets RPM: unlimited")
}

func TestAnInheritedRPMIsEnforcedInTheModelWindow(t *testing.T) {
	srv := useChannelLimitRedis(t)
	resetHardLimitState(t)
	resetModelLimitState(t)
	ctx := context.Background()
	soft := &Channel{Id: 562, RateLimitRPM: intPtr(2), OtherSettings: `{"model_rate_limits":{"m":{"tpm":100000}}}`}
	hard := &Channel{Id: 563, RateLimitRPM: intPtr(2), OtherSettings: `{"hard_rate_limit":true,"model_rate_limits":{"m":{"tpm":100000}}}`}
	withCachedChannels(t, soft, hard)

	RecordChannelModelRequest(ctx, 562, "m")
	RecordChannelModelRequest(ctx, 562, "m")
	forceRefresh(ctx)
	assert.True(t, channelModelIsRateLimited(562, "m"), "2 of the inherited 2")
	got, _ := srv.Get(channelWindowKey("rpm", 562, time.Now()))
	assert.Equal(t, "", got, "counted in the model window, not the channel's")

	assert.True(t, AdmitChannelModelRequest(ctx, hard, "m"))
	assert.True(t, AdmitChannelModelRequest(ctx, hard, "m"))
	assert.False(t, AdmitChannelModelRequest(ctx, hard, "m"), "the third request is over the inherited cap")
	assert.True(t, AdmitChannelModelRequest(ctx, hard, "other"), "other models still share the channel window")
}

func TestTokensOfARenamedRetryAreCountedUnderTheFirstName(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	assert.Equal(t, "asked", RememberChannelLimitModel(c, "asked"))
	assert.Equal(t, "asked", RememberChannelLimitModel(c, "asked-nothinking"), "the first attempt's name wins")
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "asked-nothinking")
	assert.Equal(t, "asked", channelLimitModelName(c, "asked-nothinking"))
	assert.Equal(t, "x", RememberChannelLimitModel(nil, "x"))
}
