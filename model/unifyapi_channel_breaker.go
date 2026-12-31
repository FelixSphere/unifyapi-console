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
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/bytedance/gopkg/util/gopool"
)

// UNIFYAPI-FORK: a circuit breaker per channel.
//
// Before this a channel that answered 5xx or timed out stayed the first
// choice for every request: auto-disable only reacts to 401/402 and balance
// wording, so each request paid the failed attempt before a retry reached the
// backup. The breaker counts what each channel's attempts came to and takes a
// failing channel out of selection for a cool-down, then lets a few real
// requests try it again.
//
//	closed    -> open       consecutive failures >= ChannelBreakerConsecutiveFailures, or
//	                        failures/requests >= ChannelBreakerFailureRatePercent over the
//	                        last ChannelBreakerWindowSeconds with at least
//	                        ChannelBreakerMinRequests requests in it
//	open      -> half-open  ChannelBreakerCooldownSeconds after it opened (doubled for each
//	                        re-open in a row, capped at ChannelBreakerMaxCooldownSeconds)
//	half-open -> closed     the first probe that succeeds
//	half-open -> open       the first probe that fails
//
// An open channel is left out of selection only while another channel can
// serve the same group and model; when it is the only one it is still used,
// so a breaker can make a bad channel no worse than it already is. Selection
// stays inside group2model2channels[group][model], so it cannot reach a
// channel of another model.
//
// The state is this process's memory. Two console instances each keep their
// own, and a restart starts every channel closed. Nothing here touches Redis
// or the database on the request path; a transition writes one system log
// row, off the request's goroutine.

// ErrNoOtherChannel is returned by selection when the caller asked to avoid
// channels and no other can serve.
var ErrNoOtherChannel = errors.New("no other channel can serve this model")

// ErrChannelBreakerBusy is returned when a selection kept choosing a
// half-open channel whose probe slots were taken by other requests and gave
// up. It is "no channel just now", not a rate limit.
var ErrChannelBreakerBusy = errors.New("the channels for this model are being probed after failures")

const (
	ChannelBreakerClosed   = "closed"
	ChannelBreakerOpen     = "open"
	ChannelBreakerHalfOpen = "half_open"

	// ChannelBreakerSettingOff in a channel's settings JSON ("breaker": "off")
	// exempts it.
	ChannelBreakerSettingOff = "off"

	breakerBuckets = 10
	// A probe that never reports back (its request was dropped between
	// selection and the upstream call) frees its slot after this long.
	breakerProbeTimeout = 2 * time.Minute
)

// ChannelBreakerResult is what one attempt on a channel came to.
type ChannelBreakerResult int

const (
	// ChannelBreakerNeutral is an attempt that says nothing about the
	// channel: the caller's own 4xx, a content-policy refusal, a caller who
	// hung up, or a step of ours that sent nothing.
	ChannelBreakerNeutral ChannelBreakerResult = iota
	ChannelBreakerSuccess
	ChannelBreakerFailure
)

// ChannelSelection carries what one request asks of selection beyond group
// and model, and what selection did about it.
type ChannelSelection struct {
	// Avoid: channels this request must not be sent to again.
	Avoid map[int]struct{}
	// BestOfUnused: choose from the highest priority left once Avoid is taken
	// out, whatever the retry index.
	BestOfUnused bool
	// BreakerSkipped: channels left out because their breaker was open.
	BreakerSkipped []int
	// BreakerForced: every candidate's breaker was open, so they were all
	// kept. The chosen channel is then used whatever its state.
	BreakerForced bool
	// ProbeSlots: half-open channels this request holds a probe slot on and
	// has not attempted yet.
	ProbeSlots []int
	// UNIFYAPI-FORK: LimitModel is the model per-model rate limits are judged
	// under, fixed at the first attempt (RememberChannelLimitModel). Empty
	// means the model being selected for.
	LimitModel string
}

type breakerBucket struct {
	index    int64
	requests int
	failures int
}

type channelBreaker struct {
	state       string
	consecutive int
	buckets     [breakerBuckets]breakerBucket
	openedAt    time.Time
	cooldown    time.Duration
	reopens     int
	probes      []time.Time
	reason      string
	changedAt   time.Time
}

// ChannelBreakerState is one channel's breaker as the admin endpoint shows it.
type ChannelBreakerState struct {
	ChannelId           int    `json:"channel_id"`
	State               string `json:"state"`
	ConsecutiveFailures int    `json:"consecutive_failures"`
	WindowRequests      int    `json:"window_requests"`
	WindowFailures      int    `json:"window_failures"`
	Reopens             int    `json:"reopens"`
	CooldownSeconds     int    `json:"cooldown_seconds"`
	ProbesInFlight      int    `json:"probes_in_flight"`
	Reason              string `json:"reason"`
	ChangedAt           int64  `json:"changed_at"`
	// HalfOpenAt is when an open channel is next tried; 0 unless open.
	HalfOpenAt int64 `json:"half_open_at"`
}

var channelBreakers = struct {
	sync.Mutex
	channels map[int]*channelBreaker
	// tripped counts channels that are not closed, so selection can skip the
	// lock while every breaker is closed, which is nearly always.
	tripped atomic.Int64
}{channels: map[int]*channelBreaker{}}

var channelBreakerClock atomic.Pointer[func() time.Time]

func channelBreakerNow() time.Time {
	if clock := channelBreakerClock.Load(); clock != nil {
		return (*clock)()
	}
	return time.Now()
}

// SetChannelBreakerClockForTest replaces the breaker's clock and returns the
// function that restores it.
func SetChannelBreakerClockForTest(clock func() time.Time) func() {
	previous := channelBreakerClock.Swap(&clock)
	return func() { channelBreakerClock.Store(previous) }
}

// ResetChannelBreakers forgets every channel's breaker state.
func ResetChannelBreakers() {
	channelBreakers.Lock()
	defer channelBreakers.Unlock()
	channelBreakers.channels = map[int]*channelBreaker{}
	channelBreakers.tripped.Store(0)
}

// channelBreakerTransitionHook receives every transition; the default writes
// the app log line and the system log row.
var channelBreakerTransitionHook atomic.Pointer[func(channelId int, from string, to string, reason string)]

// SetChannelBreakerTransitionHookForTest captures transitions instead of
// logging them, and returns the function that restores logging.
func SetChannelBreakerTransitionHookForTest(hook func(channelId int, from string, to string, reason string)) func() {
	previous := channelBreakerTransitionHook.Swap(&hook)
	return func() { channelBreakerTransitionHook.Store(previous) }
}

var channelBreakerLogWrites sync.WaitGroup

// WaitForChannelBreakerLogWrites returns once every transition row that was
// started has been written. Tests call it before they take the database away.
func WaitForChannelBreakerLogWrites() {
	channelBreakerLogWrites.Wait()
}

// A transition is logged with the channel id and the counters that caused it
// and nothing of any request.
func recordChannelBreakerTransition(channelId int, from string, to string, reason string) {
	if hook := channelBreakerTransitionHook.Load(); hook != nil && *hook != nil {
		(*hook)(channelId, from, to, reason)
		return
	}
	content := fmt.Sprintf("channel breaker: channel #%d %s -> %s (%s)", channelId, from, to, reason)
	common.SysLog(content)
	channelBreakerLogWrites.Add(1)
	gopool.Go(func() {
		defer channelBreakerLogWrites.Done()
		row := &Log{
			CreatedAt: common.GetTimestamp(),
			Type:      LogTypeSystem,
			ChannelId: channelId,
			Content:   content,
			Other: common.MapToJsonStr(map[string]interface{}{
				"channel_breaker": map[string]interface{}{"channel_id": channelId, "from": from, "to": to, "reason": reason},
			}),
		}
		if err := createLog(row); err != nil {
			common.SysError("channel breaker: transition row not written: " + err.Error())
		}
	})
}

func (b *channelBreaker) windowTotals(now time.Time, windowSeconds int) (requests int, failures int) {
	width := breakerBucketWidth(windowSeconds)
	current := now.Unix() / width
	for _, bucket := range b.buckets {
		if bucket.index > current-breakerBuckets && bucket.index <= current {
			requests += bucket.requests
			failures += bucket.failures
		}
	}
	return requests, failures
}

func breakerBucketWidth(windowSeconds int) int64 {
	width := int64(windowSeconds) / breakerBuckets
	if width < 1 {
		width = 1
	}
	return width
}

func (b *channelBreaker) count(now time.Time, windowSeconds int, failed bool) {
	index := now.Unix() / breakerBucketWidth(windowSeconds)
	bucket := &b.buckets[index%breakerBuckets]
	if bucket.index != index {
		*bucket = breakerBucket{index: index}
	}
	bucket.requests++
	if failed {
		bucket.failures++
	}
}

func (b *channelBreaker) liveProbes(now time.Time) int {
	kept := b.probes[:0]
	for _, started := range b.probes {
		if now.Sub(started) < breakerProbeTimeout {
			kept = append(kept, started)
		}
	}
	b.probes = kept
	return len(kept)
}

// transition changes b's state and returns the log call to make once the
// lock is released.
func (b *channelBreaker) transition(channelId int, to string, reason string, now time.Time) func() {
	from := b.state
	if from == "" {
		from = ChannelBreakerClosed
	}
	if from == ChannelBreakerClosed && to != ChannelBreakerClosed {
		channelBreakers.tripped.Add(1)
	}
	if from != ChannelBreakerClosed && to == ChannelBreakerClosed {
		channelBreakers.tripped.Add(-1)
	}
	b.state, b.reason, b.changedAt = to, reason, now
	b.probes = nil
	return func() { recordChannelBreakerTransition(channelId, from, to, reason) }
}

func (b *channelBreaker) open(channelId int, reason string, now time.Time, cfg operation_setting.ChannelBreakerConfig) func() {
	cooldown := time.Duration(cfg.CooldownSeconds) * time.Second
	limit := time.Duration(cfg.MaxCooldownSeconds) * time.Second
	if limit < cooldown {
		limit = cooldown
	}
	for i := 0; i < b.reopens && cooldown < limit; i++ {
		cooldown *= 2
	}
	if cooldown > limit {
		cooldown = limit
	}
	b.openedAt, b.cooldown = now, cooldown
	return b.transition(channelId, ChannelBreakerOpen, fmt.Sprintf("%s; cool-down %ds", reason, int(cooldown.Seconds())), now)
}

// settle moves an open breaker whose cool-down has passed to half-open.
func (b *channelBreaker) settle(channelId int, now time.Time) func() {
	if b.state != ChannelBreakerOpen || now.Sub(b.openedAt) < b.cooldown {
		return nil
	}
	return b.transition(channelId, ChannelBreakerHalfOpen, "cool-down over", now)
}

func channelBreakerExempt(channelId int) bool {
	channel, err := CacheGetChannel(channelId)
	if err != nil || channel == nil {
		return false
	}
	return channel.GetOtherSettings().Breaker == ChannelBreakerSettingOff
}

// ReportChannelBreakerResult counts one attempt on a channel.
func ReportChannelBreakerResult(channelId int, result ChannelBreakerResult) {
	cfg := operation_setting.GetChannelBreakerConfig()
	// Selection only consults the breaker through the channel cache, so
	// without the cache there is nothing for the counts to decide.
	if !cfg.Enabled || channelId <= 0 || !common.MemoryCacheEnabled {
		return
	}
	// Looked up outside the lock, and only for a failure: an exempt channel
	// never counts one, so it can never open.
	if result == ChannelBreakerFailure && channelBreakerExempt(channelId) {
		return
	}
	now := channelBreakerNow()
	var logTransition func()
	channelBreakers.Lock()
	b := channelBreakers.channels[channelId]
	if b == nil {
		if result == ChannelBreakerNeutral {
			channelBreakers.Unlock()
			return
		}
		b = &channelBreaker{state: ChannelBreakerClosed}
		channelBreakers.channels[channelId] = b
	}
	settled := b.settle(channelId, now)
	switch b.state {
	case ChannelBreakerOpen:
		// An attempt that began before the channel opened, or one sent to
		// it because nothing else could serve. It moves nothing: the way
		// back is the cool-down and a probe.
	case ChannelBreakerHalfOpen:
		if len(b.probes) > 0 {
			b.probes = b.probes[1:]
		}
		switch result {
		case ChannelBreakerSuccess:
			b.consecutive, b.reopens = 0, 0
			b.buckets = [breakerBuckets]breakerBucket{}
			logTransition = b.transition(channelId, ChannelBreakerClosed, "a probe succeeded", now)
		case ChannelBreakerFailure:
			b.reopens++
			logTransition = b.open(channelId, "a probe failed", now, cfg)
		}
	default:
		switch result {
		case ChannelBreakerSuccess:
			b.consecutive = 0
			b.count(now, cfg.WindowSeconds, false)
		case ChannelBreakerFailure:
			b.consecutive++
			b.count(now, cfg.WindowSeconds, true)
			requests, failures := b.windowTotals(now, cfg.WindowSeconds)
			switch {
			case cfg.ConsecutiveFailures > 0 && b.consecutive >= cfg.ConsecutiveFailures:
				logTransition = b.open(channelId, fmt.Sprintf("%d consecutive failures", b.consecutive), now, cfg)
			case cfg.FailureRatePercent > 0 && requests >= cfg.MinRequests && failures*100 >= cfg.FailureRatePercent*requests:
				logTransition = b.open(channelId, fmt.Sprintf("%d of %d requests failed in %ds", failures, requests, cfg.WindowSeconds), now, cfg)
			}
		}
	}
	channelBreakers.Unlock()
	if settled != nil {
		settled()
	}
	if logTransition != nil {
		logTransition()
	}
}

// AdmitChannelBreaker says whether a request may be sent to a channel that
// selection chose. See AdmitChannelBreakerProbe.
func AdmitChannelBreaker(channelId int, forced bool) bool {
	admitted, _ := AdmitChannelBreakerProbe(channelId, forced)
	return admitted
}

// AdmitChannelBreakerProbe says whether a request may be sent to a channel
// that selection chose, and takes a probe slot when the channel is half-open.
// forced admits whatever the state: the channel is the only one that can
// serve. tookProbe tells the caller it holds a slot, which an attempt's
// result gives back; a request that ends without attempting the channel must
// give it back itself with ReleaseChannelBreakerProbe.
func AdmitChannelBreakerProbe(channelId int, forced bool) (admitted bool, tookProbe bool) {
	if channelBreakers.tripped.Load() == 0 || !operation_setting.GetChannelBreakerConfig().Enabled {
		return true, false
	}
	now := channelBreakerNow()
	channelBreakers.Lock()
	b := channelBreakers.channels[channelId]
	if b == nil {
		channelBreakers.Unlock()
		return true, false
	}
	logTransition := b.settle(channelId, now)
	admitted = true
	switch b.state {
	case ChannelBreakerOpen:
		admitted = forced
	case ChannelBreakerHalfOpen:
		if b.liveProbes(now) < operation_setting.GetChannelBreakerConfig().HalfOpenProbes {
			b.probes = append(b.probes, now)
			tookProbe = true
		} else {
			admitted = forced
		}
	}
	channelBreakers.Unlock()
	if logTransition != nil {
		logTransition()
	}
	return admitted, tookProbe
}

// ReleaseChannelBreakerProbe gives back a probe slot that was taken for a
// request which then never attempted the channel.
func ReleaseChannelBreakerProbe(channelId int) {
	channelBreakers.Lock()
	defer channelBreakers.Unlock()
	if b := channelBreakers.channels[channelId]; b != nil && b.state == ChannelBreakerHalfOpen && len(b.probes) > 0 {
		b.probes = b.probes[:len(b.probes)-1]
	}
}

// pruneChannelBreakers forgets the breaker of every channel that is no
// longer in the cache as an enabled channel: a disabled or deleted channel
// is not selected at all, and its record would otherwise be listed, and keep
// selection on the locked path, for ever. Called when the channel cache is
// rebuilt.
func pruneChannelBreakers(cached map[int]*Channel) {
	channelBreakers.Lock()
	defer channelBreakers.Unlock()
	for id, b := range channelBreakers.channels {
		if channel, ok := cached[id]; ok && channel.Status == common.ChannelStatusEnabled {
			continue
		}
		if b.state != ChannelBreakerClosed && b.state != "" {
			channelBreakers.tripped.Add(-1)
		}
		delete(channelBreakers.channels, id)
	}
}

// channelBreakerBlocksLocked reports whether selection should leave the channel
// out: open, or half-open with every probe slot taken. It takes no slot.
// Caller holds channelBreakers.
func channelBreakerBlocksLocked(channelId int, now time.Time, probes int) (blocked bool, logTransition func()) {
	b := channelBreakers.channels[channelId]
	if b == nil {
		return false, nil
	}
	logTransition = b.settle(channelId, now)
	switch b.state {
	case ChannelBreakerOpen:
		return true, logTransition
	case ChannelBreakerHalfOpen:
		return b.liveProbes(now) >= probes, logTransition
	}
	return false, logTransition
}

// applyChannelSelection narrows the candidates for one request: first the
// channels the request must avoid, then the ones whose breaker is open. It
// never modifies its argument, which is the cache's slice.
//
// It runs under channelSyncLock.RLock and takes channelBreakers inside it;
// nothing takes them in the other order.
func applyChannelSelection(channelIds []int, selection *ChannelSelection) ([]int, error) {
	if selection != nil && len(selection.Avoid) > 0 {
		if channelIds = dropChannelIds(channelIds, selection.Avoid); len(channelIds) == 0 {
			return nil, ErrNoOtherChannel
		}
	}
	if selection != nil {
		selection.BreakerForced = false
	}
	if channelBreakers.tripped.Load() == 0 {
		return channelIds, nil
	}
	cfg := operation_setting.GetChannelBreakerConfig()
	if !cfg.Enabled {
		return channelIds, nil
	}
	now := channelBreakerNow()
	var (
		kept    []int
		skipped []int
		logs    []func()
	)
	channelBreakers.Lock()
	for _, id := range channelIds {
		blocked, logTransition := channelBreakerBlocksLocked(id, now, cfg.HalfOpenProbes)
		if logTransition != nil {
			logs = append(logs, logTransition)
		}
		if blocked {
			skipped = append(skipped, id)
			continue
		}
		kept = append(kept, id)
	}
	channelBreakers.Unlock()
	for _, logTransition := range logs {
		logTransition()
	}
	if len(skipped) == 0 {
		return channelIds, nil
	}
	if len(kept) == 0 {
		// Never turn a degraded channel into a total outage.
		if selection != nil {
			selection.BreakerForced = true
		}
		return channelIds, nil
	}
	if selection != nil {
		for _, id := range skipped {
			if !containsInt(selection.BreakerSkipped, id) {
				selection.BreakerSkipped = append(selection.BreakerSkipped, id)
			}
		}
	}
	return kept, nil
}

func containsInt(values []int, want int) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// ChannelBreakerStates lists every channel the breaker has a record of,
// closed ones included, by channel id.
func ChannelBreakerStates() []ChannelBreakerState {
	cfg := operation_setting.GetChannelBreakerConfig()
	now := channelBreakerNow()
	channelBreakers.Lock()
	defer channelBreakers.Unlock()
	states := make([]ChannelBreakerState, 0, len(channelBreakers.channels))
	for id, b := range channelBreakers.channels {
		state := b.state
		// Shown as it would be decided now, without moving it: reading the
		// states must not write a log row.
		if state == ChannelBreakerOpen && now.Sub(b.openedAt) >= b.cooldown {
			state = ChannelBreakerHalfOpen
		}
		requests, failures := b.windowTotals(now, cfg.WindowSeconds)
		entry := ChannelBreakerState{
			ChannelId:           id,
			State:               state,
			ConsecutiveFailures: b.consecutive,
			WindowRequests:      requests,
			WindowFailures:      failures,
			Reopens:             b.reopens,
			CooldownSeconds:     int(b.cooldown.Seconds()),
			ProbesInFlight:      b.liveProbes(now),
			Reason:              b.reason,
		}
		if !b.changedAt.IsZero() {
			entry.ChangedAt = b.changedAt.Unix()
		}
		if state == ChannelBreakerOpen {
			entry.HalfOpenAt = b.openedAt.Add(b.cooldown).Unix()
		}
		states = append(states, entry)
	}
	sort.Slice(states, func(i, j int) bool { return states[i].ChannelId < states[j].ChannelId })
	return states
}
