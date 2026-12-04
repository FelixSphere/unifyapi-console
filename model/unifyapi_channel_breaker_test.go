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
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const breakerPath = "/v1/chat/completions"

type breakerFixture struct {
	now         time.Time
	transitions []string
	mu          sync.Mutex
}

func (f *breakerFixture) advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
}

// setupBreaker turns the breaker on with small thresholds, a clock the test
// moves, and the given routes: model name -> channels, all in group "g".
func setupBreaker(t *testing.T, options map[string]string, routes map[string][]*Channel) *breakerFixture {
	t.Helper()
	f := &breakerFixture{now: time.Unix(1_800_000_000, 0)}
	operation_setting.ResetResilienceOptionsForTest()
	defaults := map[string]string{
		operation_setting.OptionChannelBreakerEnabled:             "true",
		operation_setting.OptionChannelBreakerConsecutiveFailures: "3",
		operation_setting.OptionChannelBreakerFailureRatePercent:  "50",
		operation_setting.OptionChannelBreakerMinRequests:         "10",
		operation_setting.OptionChannelBreakerWindowSeconds:       "60",
		operation_setting.OptionChannelBreakerCooldownSeconds:     "30",
		operation_setting.OptionChannelBreakerMaxCooldownSeconds:  "100",
		operation_setting.OptionChannelBreakerHalfOpenProbes:      "1",
	}
	for key, value := range options {
		defaults[key] = value
	}
	for key, value := range defaults {
		handled, err := operation_setting.UpdateResilienceOption(key, value)
		require.True(t, handled)
		require.NoError(t, err)
	}
	ResetChannelBreakers()
	restoreClock := SetChannelBreakerClockForTest(func() time.Time {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.now
	})
	restoreHook := SetChannelBreakerTransitionHookForTest(func(channelId int, from string, to string, _ string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.transitions = append(f.transitions, fmt.Sprintf("%d:%s->%s", channelId, from, to))
	})

	var all []*Channel
	routed := map[string][]int{}
	for modelName, channels := range routes {
		for _, ch := range channels {
			all = append(all, ch)
			routed[modelName] = append(routed[modelName], ch.Id)
		}
	}
	withCachedChannels(t, all...)
	channelSyncLock.Lock()
	prevRoutes, prevCache := group2model2channels, common.MemoryCacheEnabled
	group2model2channels = map[string]map[string][]int{"g": routed}
	common.MemoryCacheEnabled = true
	channelSyncLock.Unlock()
	t.Cleanup(func() {
		channelSyncLock.Lock()
		group2model2channels, common.MemoryCacheEnabled = prevRoutes, prevCache
		channelSyncLock.Unlock()
		restoreClock()
		restoreHook()
		ResetChannelBreakers()
		operation_setting.ResetResilienceOptionsForTest()
	})
	return f
}

func breakerChannel(id int, priority int64, settings string) *Channel {
	return &Channel{Id: id, Status: common.ChannelStatusEnabled, Priority: priorityPtr(priority), Weight: common.GetPointer(uint(10)), OtherSettings: settings}
}

func breakerStateOf(t *testing.T, channelId int) ChannelBreakerState {
	t.Helper()
	for _, state := range ChannelBreakerStates() {
		if state.ChannelId == channelId {
			return state
		}
	}
	return ChannelBreakerState{ChannelId: channelId, State: ChannelBreakerClosed}
}

func reportN(channelId int, result ChannelBreakerResult, n int) {
	for i := 0; i < n; i++ {
		ReportChannelBreakerResult(channelId, result)
	}
}

func selectWith(t *testing.T, modelName string, retry int, selection *ChannelSelection) *Channel {
	t.Helper()
	channel, err := GetRandomSatisfiedChannelSelecting("g", modelName, retry, breakerPath, nil, selection)
	require.NoError(t, err)
	require.NotNil(t, channel)
	return channel
}

func TestABreakerOpensAfterConsecutiveFailuresAndSelectionMovesToTheBackup(t *testing.T) {
	primary, backup := breakerChannel(1, 20, ""), breakerChannel(2, 10, "")
	f := setupBreaker(t, nil, map[string][]*Channel{"m": {primary, backup}})

	reportN(1, ChannelBreakerFailure, 2)
	assert.Equal(t, ChannelBreakerClosed, breakerStateOf(t, 1).State, "two failures are below the threshold of three")
	assert.Equal(t, primary, selectWith(t, "m", 0, &ChannelSelection{}))

	ReportChannelBreakerResult(1, ChannelBreakerFailure)
	state := breakerStateOf(t, 1)
	assert.Equal(t, ChannelBreakerOpen, state.State)
	assert.Equal(t, 3, state.ConsecutiveFailures)
	assert.Equal(t, f.now.Add(30*time.Second).Unix(), state.HalfOpenAt)

	selection := &ChannelSelection{}
	assert.Equal(t, backup, selectWith(t, "m", 0, selection), "the first attempt goes to the backup, not through a failed attempt on the primary")
	assert.Equal(t, []int{1}, selection.BreakerSkipped)
	assert.False(t, selection.BreakerForced)
	assert.Equal(t, []string{"1:closed->open"}, f.transitions)
}

func TestASuccessBetweenFailuresKeepsTheConsecutiveRuleFromOpening(t *testing.T) {
	setupBreaker(t, map[string]string{operation_setting.OptionChannelBreakerFailureRatePercent: "0"},
		map[string][]*Channel{"m": {breakerChannel(1, 20, ""), breakerChannel(2, 10, "")}})

	for i := 0; i < 5; i++ {
		reportN(1, ChannelBreakerFailure, 2)
		ReportChannelBreakerResult(1, ChannelBreakerSuccess)
	}
	assert.Equal(t, ChannelBreakerClosed, breakerStateOf(t, 1).State)
}

func TestABreakerOpensOnTheFailureRateOnlyOnceTheWindowHoldsEnoughRequests(t *testing.T) {
	setupBreaker(t, map[string]string{operation_setting.OptionChannelBreakerConsecutiveFailures: "0"},
		map[string][]*Channel{"m": {breakerChannel(1, 20, ""), breakerChannel(2, 10, "")}})

	// 4 failures of 8: half failed, but 8 is below min_requests 10.
	for i := 0; i < 4; i++ {
		ReportChannelBreakerResult(1, ChannelBreakerSuccess)
		ReportChannelBreakerResult(1, ChannelBreakerFailure)
	}
	assert.Equal(t, ChannelBreakerClosed, breakerStateOf(t, 1).State)

	ReportChannelBreakerResult(1, ChannelBreakerSuccess)
	assert.Equal(t, ChannelBreakerClosed, breakerStateOf(t, 1).State, "4 of 9")
	ReportChannelBreakerResult(1, ChannelBreakerFailure)
	state := breakerStateOf(t, 1)
	assert.Equal(t, ChannelBreakerOpen, state.State, "5 of 10 is 50%")
	assert.Equal(t, 10, state.WindowRequests)
	assert.Equal(t, 5, state.WindowFailures)
}

func TestFailuresOlderThanTheWindowDoNotCountTowardsTheRate(t *testing.T) {
	f := setupBreaker(t, map[string]string{operation_setting.OptionChannelBreakerConsecutiveFailures: "0"},
		map[string][]*Channel{"m": {breakerChannel(1, 20, ""), breakerChannel(2, 10, "")}})

	for i := 0; i < 4; i++ {
		ReportChannelBreakerResult(1, ChannelBreakerSuccess)
		ReportChannelBreakerResult(1, ChannelBreakerFailure)
	}
	f.advance(61 * time.Second)
	reportN(1, ChannelBreakerSuccess, 9)
	ReportChannelBreakerResult(1, ChannelBreakerFailure)
	state := breakerStateOf(t, 1)
	assert.Equal(t, ChannelBreakerClosed, state.State, "1 of 10 in this window; the 4 failures a minute ago are gone")
	assert.Equal(t, 10, state.WindowRequests)
}

func TestACallersOwnErrorsNeverOpenABreaker(t *testing.T) {
	setupBreaker(t, nil, map[string][]*Channel{"m": {breakerChannel(1, 20, ""), breakerChannel(2, 10, "")}})

	reportN(1, ChannelBreakerNeutral, 50)
	assert.Equal(t, ChannelBreakerClosed, breakerStateOf(t, 1).State)
	assert.Empty(t, ChannelBreakerStates(), "an attempt that says nothing about the channel leaves no record")
}

func TestAnOpenBreakerNeverTakesAwayTheOnlyChannel(t *testing.T) {
	only := breakerChannel(1, 20, "")
	setupBreaker(t, nil, map[string][]*Channel{"m": {only}})

	reportN(1, ChannelBreakerFailure, 3)
	require.Equal(t, ChannelBreakerOpen, breakerStateOf(t, 1).State)

	selection := &ChannelSelection{}
	assert.Equal(t, only, selectWith(t, "m", 0, selection))
	assert.True(t, selection.BreakerForced)
	assert.Empty(t, selection.BreakerSkipped, "it was used, not skipped")
	assert.True(t, AdmitChannelBreaker(1, selection.BreakerForced))
}

func TestWhenEveryChannelIsOpenTheyAreAllStillCandidates(t *testing.T) {
	primary, backup := breakerChannel(1, 20, ""), breakerChannel(2, 10, "")
	setupBreaker(t, nil, map[string][]*Channel{"m": {primary, backup}})
	reportN(1, ChannelBreakerFailure, 3)
	reportN(2, ChannelBreakerFailure, 3)

	selection := &ChannelSelection{}
	assert.Equal(t, primary, selectWith(t, "m", 0, selection), "priorities apply as if there were no breaker")
	assert.Equal(t, backup, selectWith(t, "m", 1, selection))
	assert.True(t, selection.BreakerForced)
}

func TestABreakerCanNeverCauseAnotherModelToBeServed(t *testing.T) {
	a1, a2 := breakerChannel(1, 20, ""), breakerChannel(2, 10, "")
	b1 := breakerChannel(3, 20, "")
	setupBreaker(t, nil, map[string][]*Channel{"model-a": {a1, a2}, "model-b": {b1}})

	reportN(1, ChannelBreakerFailure, 3)
	for retry := 0; retry < 3; retry++ {
		assert.Equal(t, a2, selectWith(t, "model-a", retry, &ChannelSelection{}))
	}
	reportN(2, ChannelBreakerFailure, 3)
	for retry := 0; retry < 3; retry++ {
		chosen := selectWith(t, "model-a", retry, &ChannelSelection{})
		assert.Contains(t, []int{1, 2}, chosen.Id, "with every model-a channel open the request still goes to a model-a channel")
	}
	assert.Equal(t, b1, selectWith(t, "model-b", 0, &ChannelSelection{}))
}

func TestAfterTheCoolDownOneProbeGoesThroughAndASuccessCloses(t *testing.T) {
	primary, backup := breakerChannel(1, 20, ""), breakerChannel(2, 10, "")
	f := setupBreaker(t, nil, map[string][]*Channel{"m": {primary, backup}})
	reportN(1, ChannelBreakerFailure, 3)

	f.advance(29 * time.Second)
	assert.Equal(t, backup, selectWith(t, "m", 0, &ChannelSelection{}), "still cooling down")

	f.advance(time.Second)
	probe := &ChannelSelection{}
	require.Equal(t, primary, selectWith(t, "m", 0, probe))
	require.True(t, AdmitChannelBreaker(1, probe.BreakerForced), "the probe takes the one slot")
	assert.Equal(t, ChannelBreakerHalfOpen, breakerStateOf(t, 1).State)
	assert.Equal(t, 1, breakerStateOf(t, 1).ProbesInFlight)

	second := &ChannelSelection{}
	assert.Equal(t, backup, selectWith(t, "m", 0, second), "while the probe is out, everyone else stays on the backup")
	assert.Equal(t, []int{1}, second.BreakerSkipped)
	assert.False(t, AdmitChannelBreaker(1, false), "a request that raced past selection is refused the slot")

	ReportChannelBreakerResult(1, ChannelBreakerSuccess)
	assert.Equal(t, ChannelBreakerClosed, breakerStateOf(t, 1).State)
	assert.Equal(t, primary, selectWith(t, "m", 0, &ChannelSelection{}))
	assert.Equal(t, []string{"1:closed->open", "1:open->half_open", "1:half_open->closed"}, f.transitions)
}

func TestAFailedProbeReopensWithALongerCoolDownUpToTheCap(t *testing.T) {
	primary, backup := breakerChannel(1, 20, ""), breakerChannel(2, 10, "")
	f := setupBreaker(t, nil, map[string][]*Channel{"m": {primary, backup}})
	reportN(1, ChannelBreakerFailure, 3)
	require.Equal(t, 30, breakerStateOf(t, 1).CooldownSeconds)

	for _, want := range []int{60, 100, 100} {
		f.advance(time.Duration(breakerStateOf(t, 1).CooldownSeconds) * time.Second)
		require.Equal(t, primary, selectWith(t, "m", 0, &ChannelSelection{}))
		require.True(t, AdmitChannelBreaker(1, false))
		ReportChannelBreakerResult(1, ChannelBreakerFailure)
		state := breakerStateOf(t, 1)
		assert.Equal(t, ChannelBreakerOpen, state.State)
		assert.Equal(t, want, state.CooldownSeconds, "doubled per re-open, capped at ChannelBreakerMaxCooldownSeconds")
		assert.Equal(t, backup, selectWith(t, "m", 0, &ChannelSelection{}))
	}

	f.advance(100 * time.Second)
	require.True(t, AdmitChannelBreaker(1, false))
	ReportChannelBreakerResult(1, ChannelBreakerSuccess)
	reportN(1, ChannelBreakerFailure, 3)
	assert.Equal(t, 30, breakerStateOf(t, 1).CooldownSeconds, "a recovery puts the cool-down back to its base")
}

func TestAProbeThatNeverReportsFreesItsSlot(t *testing.T) {
	primary, backup := breakerChannel(1, 20, ""), breakerChannel(2, 10, "")
	f := setupBreaker(t, nil, map[string][]*Channel{"m": {primary, backup}})
	reportN(1, ChannelBreakerFailure, 3)
	f.advance(30 * time.Second)
	require.True(t, AdmitChannelBreaker(1, false))
	require.False(t, AdmitChannelBreaker(1, false))

	f.advance(breakerProbeTimeout)
	assert.True(t, AdmitChannelBreaker(1, false), "a lost probe must not leave the channel skipped for good")
}

func TestAChannelWithBreakerOffIsNeverOpened(t *testing.T) {
	exempt, backup := breakerChannel(1, 20, `{"breaker":"off"}`), breakerChannel(2, 10, "")
	setupBreaker(t, nil, map[string][]*Channel{"m": {exempt, backup}})

	reportN(1, ChannelBreakerFailure, 50)
	assert.Equal(t, ChannelBreakerClosed, breakerStateOf(t, 1).State)
	assert.Equal(t, exempt, selectWith(t, "m", 0, &ChannelSelection{}))
}

func TestWithTheBreakerSwitchedOffNothingIsCountedOrSkipped(t *testing.T) {
	primary, backup := breakerChannel(1, 20, ""), breakerChannel(2, 10, "")
	setupBreaker(t, map[string]string{operation_setting.OptionChannelBreakerEnabled: "false"},
		map[string][]*Channel{"m": {primary, backup}})

	reportN(1, ChannelBreakerFailure, 50)
	assert.Empty(t, ChannelBreakerStates())
	selection := &ChannelSelection{}
	assert.Equal(t, primary, selectWith(t, "m", 0, selection))
	assert.Empty(t, selection.BreakerSkipped)
}

func TestARetryToldToAvoidAChannelGetsAnotherOrAnError(t *testing.T) {
	primary, backup := breakerChannel(1, 20, ""), breakerChannel(2, 20, "")
	setupBreaker(t, nil, map[string][]*Channel{"m": {primary, backup}})

	for i := 0; i < 20; i++ {
		assert.Equal(t, backup, selectWith(t, "m", 0, &ChannelSelection{Avoid: map[int]struct{}{1: {}}}))
	}
	channel, err := GetRandomSatisfiedChannelSelecting("g", "m", 0, breakerPath, nil, &ChannelSelection{Avoid: map[int]struct{}{1: {}, 2: {}}})
	assert.Nil(t, channel)
	assert.ErrorIs(t, err, ErrNoOtherChannel)
}

func TestConcurrentReportsAndSelectionsKeepTheBreakerConsistent(t *testing.T) {
	primary, backup := breakerChannel(1, 20, ""), breakerChannel(2, 10, "")
	setupBreaker(t, nil, map[string][]*Channel{"m": {primary, backup}})

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				selection := &ChannelSelection{}
				channel, err := GetRandomSatisfiedChannelSelecting("g", "m", 0, breakerPath, nil, selection)
				if err != nil || channel == nil {
					t.Errorf("selection failed: %v", err)
					return
				}
				AdmitChannelBreaker(channel.Id, selection.BreakerForced)
				ReportChannelBreakerResult(channel.Id, ChannelBreakerFailure)
			}
		}(i)
	}
	wg.Wait()
	assert.Equal(t, ChannelBreakerOpen, breakerStateOf(t, 1).State)
	assert.Equal(t, ChannelBreakerOpen, breakerStateOf(t, 2).State, "with the primary open the backup took the failures")
}

func TestAUserDoesNotSeeWhichChannelsTheBreakerSkipped(t *testing.T) {
	logs := []*Log{{Type: LogTypeConsume, Other: `{"sla":{"final":true,"status":200,"attempts":1,"channels":[2],"breaker_skipped":[1],"degraded":true,"surge":{"prev":500,"cur":601}}}`}}
	formatUserLogs(logs, 0, true)
	assert.NotContains(t, logs[0].Other, "breaker_skipped", "which channels exist says who the upstream is")
	assert.Contains(t, logs[0].Other, `"degraded":true`, "the outcome of the customer's own request stays")
	assert.Contains(t, logs[0].Other, `"surge"`)
}

func TestAProbeSlotGivenBackLetsTheNextRequestProbeAtOnce(t *testing.T) {
	primary, backup := breakerChannel(1, 20, ""), breakerChannel(2, 10, "")
	f := setupBreaker(t, nil, map[string][]*Channel{"m": {primary, backup}})
	reportN(1, ChannelBreakerFailure, 3)
	f.advance(30 * time.Second)

	admitted, tookProbe := AdmitChannelBreakerProbe(1, false)
	require.True(t, admitted)
	require.True(t, tookProbe)
	require.Equal(t, backup, selectWith(t, "m", 0, &ChannelSelection{}), "the slot is held")

	ReleaseChannelBreakerProbe(1)
	assert.Equal(t, primary, selectWith(t, "m", 0, &ChannelSelection{}))
	admitted, tookProbe = AdmitChannelBreakerProbe(1, false)
	assert.True(t, admitted)
	assert.True(t, tookProbe)
	assert.Equal(t, ChannelBreakerHalfOpen, breakerStateOf(t, 1).State, "giving a slot back is not a result")

	_, tookProbe = AdmitChannelBreakerProbe(2, false)
	assert.False(t, tookProbe, "a closed channel has no slots to take")
}

func TestRebuildingTheCacheForgetsBreakersOfChannelsThatAreGoneOrDisabled(t *testing.T) {
	kept, disabled := breakerChannel(1, 20, ""), breakerChannel(2, 10, "")
	setupBreaker(t, nil, map[string][]*Channel{"m": {kept, disabled, breakerChannel(3, 5, "")}})
	for _, id := range []int{1, 2, 3} {
		reportN(id, ChannelBreakerFailure, 3)
	}
	require.EqualValues(t, 3, channelBreakers.tripped.Load())

	disabled.Status = common.ChannelStatusManuallyDisabled
	pruneChannelBreakers(map[int]*Channel{1: kept, 2: disabled}) // 3 was deleted

	states := ChannelBreakerStates()
	require.Len(t, states, 1)
	assert.Equal(t, 1, states[0].ChannelId)
	assert.Equal(t, ChannelBreakerOpen, states[0].State, "an enabled channel keeps its breaker")
	assert.EqualValues(t, 1, channelBreakers.tripped.Load(), "so selection goes back to the lock-free path once the last one closes")
}
