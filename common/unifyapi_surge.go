/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package common

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: the surge detector's counters.
//
// A surge is traffic for one subject (a user, or a whole group) and model
// growing faster than a factor from one window to the next:
//
//	cur  = the metric over the last window_seconds
//	prev = the metric over the window_seconds before that
//	surging when cur > floor and cur > factor * prev
//
// The floor keeps 2 requests becoming 5 from being a surge. A second rule,
// the ceiling, is true while requests in the last 60 seconds exceed
// max_requests_per_minute. With requests as the metric cur includes the
// request being decided; with tokens it is the usage of requests that have
// completed, because a request's tokens are not known before it has run.
//
// The counters are this process's memory: two console instances each see
// their own share, and a restart starts from zero. Growth is not judged until
// the detector has watched for two whole windows, because until then prev is
// not a measurement: without that, a restart would make every customer's
// ordinary traffic look like growth from nothing. The ceiling rule needs no
// baseline and applies at once. Nothing here reads the
// configuration; the caller passes the rule, which keeps this package free of
// the settings packages.

const (
	surgeBucketsPerWindow = 18
	surgeMinuteBuckets    = 12
	surgeSweepEvery       = time.Minute
	// SurgeRefusedErrorCode is the error code of a request surge protection
	// refused.
	SurgeRefusedErrorCode = "surge_protection"

	SurgeRuleGrowth  = "growth"
	SurgeRuleCeiling = "ceiling"

	surgeTokenKeyContextKey = "unifyapi_surge_token_key"
)

// SLASurge is sla.surge: why a request counts as inside a surge.
type SLASurge struct {
	// Rule: growth (cur > floor and cur > factor * prev) or ceiling
	// (requests_last_minute > ceiling).
	Rule               string  `json:"rule"`
	Metric             string  `json:"metric"`
	Prev               int64   `json:"prev"`
	Cur                int64   `json:"cur"`
	Factor             float64 `json:"factor"`
	Floor              int64   `json:"floor"`
	WindowSeconds      int     `json:"window_seconds"`
	RequestsLastMinute int64   `json:"requests_last_minute"`
	Ceiling            int64   `json:"ceiling"`
	Mode               string  `json:"mode"`
	// QueuedMs is how long the request was held, in queue mode.
	QueuedMs *int64 `json:"queued_ms,omitempty"`
}

// SurgeRule is one group's rule, as the detector needs it.
type SurgeRule struct {
	Factor               float64
	WindowSeconds        int
	Floor                int64
	MaxRequestsPerMinute int64
	// CountTokens: the metric is tokens of completed requests, not requests.
	CountTokens bool
}

type surgeBucket struct {
	index int64
	value int64
}

type surgeSeries struct {
	width   int64
	buckets []surgeBucket
}

func newSurgeSeries(spanSeconds int, buckets int) *surgeSeries {
	width := int64(spanSeconds) / int64(buckets)
	if width < 1 {
		width = 1
	}
	return &surgeSeries{width: width, buckets: make([]surgeBucket, buckets)}
}

func (s *surgeSeries) add(now time.Time, n int64) {
	index := now.Unix() / s.width
	bucket := &s.buckets[index%int64(len(s.buckets))]
	if bucket.index != index {
		*bucket = surgeBucket{index: index}
	}
	bucket.value += n
}

// sum totals the buckets from `from` buckets ago (exclusive) to `to` buckets
// ago (inclusive of the current one when to is 0).
func (s *surgeSeries) sum(now time.Time, from int64, to int64) int64 {
	current := now.Unix() / s.width
	var total int64
	for _, bucket := range s.buckets {
		if bucket.index > current-from && bucket.index <= current-to {
			total += bucket.value
		}
	}
	return total
}

type surgeSubject struct {
	windowSeconds int
	metric        *surgeSeries
	minute        *surgeSeries
	queued        int
	lastSeen      time.Time
	// watchedFrom is when counting for this subject began: the detector's
	// start, or the moment its window was reconfigured.
	watchedFrom time.Time
}

// SurgeDetector holds the windows of every watched subject.
type SurgeDetector struct {
	mu        sync.Mutex
	subjects  map[string]*surgeSubject
	lastSweep time.Time
	startedAt time.Time
}

// NewSurgeDetector is a detector that began watching at startedAt.
func NewSurgeDetector(startedAt time.Time) *SurgeDetector {
	return &SurgeDetector{subjects: map[string]*surgeSubject{}, startedAt: startedAt}
}

// Surge is the process's detector.
var Surge = NewSurgeDetector(time.Now())

var surgeClock atomic.Pointer[func() time.Time]

// SurgeNow is the detector's clock.
func SurgeNow() time.Time {
	if clock := surgeClock.Load(); clock != nil {
		return (*clock)()
	}
	return time.Now()
}

// SetSurgeClockForTest replaces the detector's clock and returns the function
// that restores it.
func SetSurgeClockForTest(clock func() time.Time) func() {
	previous := surgeClock.Swap(&clock)
	return func() { surgeClock.Store(previous) }
}

// Reset forgets every subject and starts watching again at startedAt.
func (d *SurgeDetector) Reset(startedAt time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.subjects = map[string]*surgeSubject{}
	d.startedAt = startedAt
}

func (d *SurgeDetector) subject(key string, windowSeconds int, now time.Time) *surgeSubject {
	subject := d.subjects[key]
	if subject == nil || subject.windowSeconds != windowSeconds {
		// A changed window starts the subject again: the old buckets are
		// another width and cannot be compared. A subject seen for the
		// first time, or again after being idle long enough to be swept,
		// had no traffic since the detector started, which is a baseline.
		watchedFrom := d.startedAt
		if subject != nil {
			watchedFrom = now
		}
		subject = &surgeSubject{
			watchedFrom:   watchedFrom,
			windowSeconds: windowSeconds,
			metric:        newSurgeSeries(windowSeconds, surgeBucketsPerWindow),
			minute:        newSurgeSeries(60, surgeMinuteBuckets),
		}
		// Twice the window: the series must hold prev as well as cur.
		subject.metric.buckets = make([]surgeBucket, 2*surgeBucketsPerWindow)
		d.subjects[key] = subject
	}
	subject.lastSeen = now
	if now.Sub(d.lastSweep) >= surgeSweepEvery {
		d.lastSweep = now
		for name, other := range d.subjects {
			if other.queued == 0 && now.Sub(other.lastSeen) > 2*time.Duration(other.windowSeconds)*time.Second+time.Minute {
				delete(d.subjects, name)
			}
		}
	}
	return subject
}

// Admit decides one arriving request. evidence is nil when the subject is
// not in a surge. With enforce false the request is always admitted and
// counted; with enforce true a request inside a surge is not admitted and
// not counted, so what the windows compare is the traffic that was let
// through.
func (d *SurgeDetector) Admit(key string, rule SurgeRule, enforce bool, now time.Time) (evidence *SLASurge, admitted bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	subject := d.subject(key, rule.WindowSeconds, now)
	prev := subject.metric.sum(now, 2*surgeBucketsPerWindow, surgeBucketsPerWindow)
	cur := subject.metric.sum(now, surgeBucketsPerWindow, 0)
	lastMinute := subject.minute.sum(now, surgeMinuteBuckets, 0) + 1
	metric := "tokens"
	if !rule.CountTokens {
		metric = "requests"
		cur++
	}
	ruleName := ""
	switch {
	case now.Sub(subject.watchedFrom) >= 2*time.Duration(rule.WindowSeconds)*time.Second &&
		cur > rule.Floor && float64(cur) > rule.Factor*float64(prev):
		ruleName = SurgeRuleGrowth
	case rule.MaxRequestsPerMinute > 0 && lastMinute > rule.MaxRequestsPerMinute:
		ruleName = SurgeRuleCeiling
	}
	if ruleName != "" {
		evidence = &SLASurge{Rule: ruleName, Metric: metric, Prev: prev, Cur: cur, Factor: rule.Factor, Floor: rule.Floor,
			WindowSeconds: rule.WindowSeconds, RequestsLastMinute: lastMinute, Ceiling: rule.MaxRequestsPerMinute}
		if enforce {
			return evidence, false
		}
	}
	subject.minute.add(now, 1)
	if !rule.CountTokens {
		subject.metric.add(now, 1)
	}
	return evidence, true
}

// AddTokens counts a completed request's tokens for a subject watched by
// tokens.
func (d *SurgeDetector) AddTokens(key string, windowSeconds int, tokens int64, now time.Time) {
	if tokens <= 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.subject(key, windowSeconds, now).metric.add(now, tokens)
}

// EnterQueue takes a place in the subject's queue, or reports that it is
// full.
func (d *SurgeDetector) EnterQueue(key string, windowSeconds int, maxLength int, now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	subject := d.subject(key, windowSeconds, now)
	if subject.queued >= maxLength {
		return false
	}
	subject.queued++
	return true
}

// LeaveQueue gives the place back.
func (d *SurgeDetector) LeaveQueue(key string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if subject := d.subjects[key]; subject != nil && subject.queued > 0 {
		subject.queued--
	}
}

type surgeTokenKey struct {
	key           string
	windowSeconds int
}

// WatchSurgeTokens marks the request as one whose tokens count towards a
// subject's surge window when it completes.
func WatchSurgeTokens(c *gin.Context, key string, windowSeconds int) {
	c.Set(surgeTokenKeyContextKey, surgeTokenKey{key: key, windowSeconds: windowSeconds})
}

// RecordSurgeTokens counts a completed request's tokens if WatchSurgeTokens
// marked it.
func RecordSurgeTokens(c *gin.Context, tokens int) {
	if c == nil {
		return
	}
	value, ok := c.Get(surgeTokenKeyContextKey)
	if !ok {
		return
	}
	watched, ok := value.(surgeTokenKey)
	if !ok {
		return
	}
	Surge.AddTokens(watched.key, watched.windowSeconds, int64(tokens), SurgeNow())
}
