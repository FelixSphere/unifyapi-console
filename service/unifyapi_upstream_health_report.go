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
	"math"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// UNIFYAPI-FORK: what the Upstream health page and its alerts endpoint serve,
// computed from channel_health_buckets only. Never reads `logs`.

var UpstreamHealthHours = []int{1, 6, 24, 168}

// currentUpstreamHealthAlertRules reads the option. A stored value that does
// not parse means the defaults, and the reason is returned for display.
func currentUpstreamHealthAlertRules() (model.UpstreamHealthAlertRules, string) {
	common.OptionMapRWMutex.RLock()
	raw := common.OptionMap[model.UpstreamHealthAlertRulesOptionKey]
	common.OptionMapRWMutex.RUnlock()
	rules, err := model.ParseUpstreamHealthAlertRules(raw)
	if err != nil {
		return rules, err.Error()
	}
	return rules, ""
}

// HistogramQuantile estimates the q-quantile of a latency histogram the way
// Prometheus' histogram_quantile does: linear within the bucket the rank
// falls in. A rank in the +Inf bucket answers that bucket's lower bound.
func HistogramQuantile(q float64, counts [model.ChannelHealthLatencyBuckets]int64) (float64, bool) {
	var total int64
	for _, c := range counts {
		total += c
	}
	if total == 0 || q < 0 || q > 1 {
		return 0, false
	}
	rank := q * float64(total)
	var cumulative int64
	for i, c := range counts {
		if c == 0 || float64(cumulative+c) < rank {
			cumulative += c
			continue
		}
		lower := 0.0
		if i > 0 {
			lower = float64(model.ChannelHealthLatencyBoundsMs[i-1])
		}
		if i == model.ChannelHealthLatencyBuckets-1 {
			return lower, true
		}
		upper := float64(model.ChannelHealthLatencyBoundsMs[i])
		return lower + (upper-lower)*(rank-float64(cumulative))/float64(c), true
	}
	return float64(model.ChannelHealthLatencyBoundsMs[len(model.ChannelHealthLatencyBoundsMs)-1]), true
}

type HealthLatency struct {
	P50 *float64 `json:"p50"`
	P95 *float64 `json:"p95"`
	P99 *float64 `json:"p99"`
}

func healthLatency(counts [model.ChannelHealthLatencyBuckets]int64) HealthLatency {
	var out HealthLatency
	for q, dst := range map[float64]**float64{0.5: &out.P50, 0.95: &out.P95, 0.99: &out.P99} {
		if v, ok := HistogramQuantile(q, counts); ok {
			rounded := math.Round(v)
			*dst = &rounded
		}
	}
	return out
}

type HealthErrors struct {
	Upstream5xx    int64 `json:"upstream_5xx"`
	RateLimited429 int64 `json:"rate_limited_429"`
	Timeout        int64 `json:"timeout"`
	Auth           int64 `json:"auth"`
	Client4xx      int64 `json:"client_4xx"`
	Other          int64 `json:"other"`
}

func healthErrors(b *model.ChannelHealthBucket) HealthErrors {
	return HealthErrors{
		Upstream5xx: b.Err5xx, RateLimited429: b.Err429, Timeout: b.ErrTimeout,
		Auth: b.ErrAuth, Client4xx: b.Err4xx, Other: b.ErrOther,
	}
}

// HealthFailures are the failed attempts that count against a channel: all
// but the upstream's other 4xx answers, which are usually the caller's
// request being refused (bad parameters, moderation, unknown model).
func HealthFailures(b *model.ChannelHealthBucket) int64 {
	return b.Err5xx + b.Err429 + b.ErrTimeout + b.ErrAuth + b.ErrOther
}

func ratePercent(part, whole int64) *float64 {
	if whole <= 0 {
		return nil
	}
	v := math.Round(float64(part)*10000/float64(whole)) / 100
	return &v
}

func healthStatusName(status int) string {
	switch status {
	case common.ChannelStatusEnabled:
		return "enabled"
	case common.ChannelStatusManuallyDisabled:
		return "manually_disabled"
	case common.ChannelStatusAutoDisabled:
		return "auto_disabled"
	}
	return "unknown"
}

type UpstreamHealthAlert struct {
	Id            string   `json:"id"`
	Rule          string   `json:"rule"`
	Severity      string   `json:"severity"`
	ChannelId     int      `json:"channel_id"`
	ChannelName   string   `json:"channel_name"`
	Value         *float64 `json:"value"`
	Threshold     *float64 `json:"threshold"`
	WindowMinutes int      `json:"window_minutes"`
	Requests      int64    `json:"requests"`
	Message       string   `json:"message"`
}

// EvaluateUpstreamHealthAlerts applies the rules. windows maps a window
// length in minutes to each channel's sums over the last that many minutes;
// it must hold every window the rules name.
func EvaluateUpstreamHealthAlerts(rules model.UpstreamHealthAlertRules, channels []model.HealthChannel, windows map[int]map[int]*model.ChannelHealthBucket) []UpstreamHealthAlert {
	empty := &model.ChannelHealthBucket{}
	stat := func(minutes, channelId int) *model.ChannelHealthBucket {
		if b, ok := windows[minutes][channelId]; ok {
			return b
		}
		return empty
	}
	f := func(v float64) *float64 { return &v }
	alerts := []UpstreamHealthAlert{}
	for _, ch := range channels {
		add := func(rule, severity string, value, threshold *float64, window int, requests int64, message string) {
			alerts = append(alerts, UpstreamHealthAlert{
				Id: fmt.Sprintf("%s:%d", rule, ch.Id), Rule: rule, Severity: severity,
				ChannelId: ch.Id, ChannelName: ch.Name, Value: value, Threshold: threshold,
				WindowMinutes: window, Requests: requests, Message: message,
			})
		}
		if rules.AutoDisabled.Enabled && ch.Status == common.ChannelStatusAutoDisabled {
			add("auto_disabled", "critical", nil, nil, 0, 0,
				fmt.Sprintf("Channel #%d %s was disabled automatically", ch.Id, ch.Name))
		}
		if ch.Status != common.ChannelStatusEnabled {
			continue
		}
		if r := rules.ErrorRate; r.Enabled {
			b := stat(r.WindowMinutes, ch.Id)
			if b.Requests > 0 && b.Requests >= r.MinRequests {
				rate := *ratePercent(HealthFailures(b), b.Requests)
				if rate >= r.ThresholdPercent {
					add("error_rate", "warning", f(rate), f(r.ThresholdPercent), r.WindowMinutes, b.Requests,
						fmt.Sprintf("Channel #%d %s failed %.1f%% of %d attempts in the last %d min", ch.Id, ch.Name, rate, b.Requests, r.WindowMinutes))
				}
			}
		}
		if r := rules.SlowTtfb; r.Enabled {
			b := stat(r.WindowMinutes, ch.Id)
			if b.Requests > 0 && b.Requests >= r.MinRequests {
				if p95, ok := HistogramQuantile(0.95, b.TtfbHistogram()); ok && p95 >= float64(r.P95Ms) {
					add("slow_ttfb", "warning", f(math.Round(p95)), f(float64(r.P95Ms)), r.WindowMinutes, b.Requests,
						fmt.Sprintf("Channel #%d %s p95 time to first byte is %.1f s over the last %d min", ch.Id, ch.Name, p95/1000, r.WindowMinutes))
				}
			}
		}
		if r := rules.NoSuccess; r.Enabled {
			recent := stat(r.WindowMinutes, ch.Id)
			lookback := stat(r.LookbackMinutes, ch.Id)
			hadEarlierTraffic := lookback.Requests > recent.Requests
			if hadEarlierTraffic && recent.Successes == 0 && recent.Requests >= r.MinRequests {
				add("no_success", "critical", f(0), nil, r.WindowMinutes, recent.Requests,
					fmt.Sprintf("Channel #%d %s had traffic in the last %d min but no success in the last %d min (%d attempts)", ch.Id, ch.Name, r.LookbackMinutes, r.WindowMinutes, recent.Requests))
			}
		}
	}
	sort.SliceStable(alerts, func(i, j int) bool {
		if alerts[i].Severity != alerts[j].Severity {
			return alerts[i].Severity == "critical"
		}
		return alerts[i].Id < alerts[j].Id
	})
	return alerts
}

func sumWindow(minutes int, now time.Time) (map[int]*model.ChannelHealthBucket, error) {
	rows, err := model.SumChannelHealthByChannel(windowStart(now, minutes))
	if err != nil {
		return nil, err
	}
	out := make(map[int]*model.ChannelHealthBucket, len(rows))
	for i := range rows {
		out[rows[i].ChannelId] = &rows[i].ChannelHealthBucket
	}
	return out, nil
}

// windowStart is the first minute bucket inside the last `minutes` minutes,
// counting the current, still filling minute as one of them.
func windowStart(now time.Time, minutes int) int64 {
	current := now.Unix() - now.Unix()%60
	return current - int64(minutes-1)*60
}

type UpstreamHealthAlertsReport struct {
	GeneratedAt int64                          `json:"generated_at"`
	Aggregator  UpstreamHealthAggregatorState  `json:"aggregator"`
	Rules       model.UpstreamHealthAlertRules `json:"rules"`
	RulesError  string                         `json:"rules_error"`
	Alerts      []UpstreamHealthAlert          `json:"alerts"`
}

func BuildUpstreamHealthAlerts(now time.Time, channels []model.HealthChannel) (*UpstreamHealthAlertsReport, error) {
	rules, rulesError := currentUpstreamHealthAlertRules()
	windows := map[int]map[int]*model.ChannelHealthBucket{}
	for _, m := range []int{rules.ErrorRate.WindowMinutes, rules.SlowTtfb.WindowMinutes, rules.NoSuccess.WindowMinutes, rules.NoSuccess.LookbackMinutes} {
		if _, done := windows[m]; done {
			continue
		}
		w, err := sumWindow(m, now)
		if err != nil {
			return nil, err
		}
		windows[m] = w
	}
	return &UpstreamHealthAlertsReport{
		GeneratedAt: now.Unix(),
		Aggregator:  UpstreamHealthAggregatorStatus(),
		Rules:       rules,
		RulesError:  rulesError,
		Alerts:      EvaluateUpstreamHealthAlerts(rules, channels, windows),
	}, nil
}

type UpstreamHealthChannelRow struct {
	Id               int           `json:"id"`
	Name             string        `json:"name"`
	Type             int           `json:"type"`
	Status           string        `json:"status"`
	StatusReason     string        `json:"status_reason"`
	StatusTime       int64         `json:"status_time"`
	Priority         int64         `json:"priority"`
	Tag              string        `json:"tag"`
	BaseHost         string        `json:"base_host"`
	Models           []string      `json:"models"`
	Requests         int64         `json:"requests"`
	Successes        int64         `json:"successes"`
	SuccessRate      *float64      `json:"success_rate"`
	ErrorRate        *float64      `json:"error_rate"`
	Errors           HealthErrors  `json:"errors"`
	SwitchedAway     int64         `json:"switched_away"`
	PromptTokens     int64         `json:"prompt_tokens"`
	CompletionTokens int64         `json:"completion_tokens"`
	TokensPerMin     float64       `json:"tokens_per_min"`
	Ttfb             HealthLatency `json:"ttfb_ms"`
	Total            HealthLatency `json:"total_ms"`
	LastSuccessTs    int64         `json:"last_success_ts"`
}

type UpstreamHealthTotals struct {
	Requests       int64         `json:"requests"`
	RequestsPerMin float64       `json:"requests_per_min"`
	SuccessRate    *float64      `json:"success_rate"`
	ErrorRate      *float64      `json:"error_rate"`
	TokensPerMin   float64       `json:"tokens_per_min"`
	Ttfb           HealthLatency `json:"ttfb_ms"`
	Total          HealthLatency `json:"total_ms"`
}

type UpstreamHealthSummary struct {
	Hours       int                         `json:"hours"`
	GeneratedAt int64                       `json:"generated_at"`
	Totals      UpstreamHealthTotals        `json:"totals"`
	Channels    []UpstreamHealthChannelRow  `json:"channels"`
	Alerts      *UpstreamHealthAlertsReport `json:"alerts"`
}

func baseHost(raw *string) string {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(*raw))
	if err != nil || u.Host == "" {
		return strings.TrimSpace(*raw)
	}
	return u.Host
}

func splitModels(models string) []string {
	out := []string{}
	for _, m := range strings.Split(models, ",") {
		if m = strings.TrimSpace(m); m != "" {
			out = append(out, m)
		}
	}
	return out
}

var (
	upstreamHealthSummaryCacheMu sync.Mutex
	upstreamHealthSummaryCache   = map[int]*UpstreamHealthSummary{}
)

// upstreamHealthSummaryTTL bounds how often a page left open on auto-refresh
// (or several of them) can make the database add up a week of buckets.
const upstreamHealthSummaryTTL = 30 * time.Second

func BuildUpstreamHealthSummary(hours int, now time.Time) (*UpstreamHealthSummary, error) {
	upstreamHealthSummaryCacheMu.Lock()
	defer upstreamHealthSummaryCacheMu.Unlock()
	if cached, ok := upstreamHealthSummaryCache[hours]; ok && now.Unix()-cached.GeneratedAt < int64(upstreamHealthSummaryTTL.Seconds()) {
		return cached, nil
	}
	channels, err := model.ListHealthChannels()
	if err != nil {
		return nil, err
	}
	sums, err := model.SumChannelHealthByChannel(windowStart(now, hours*60))
	if err != nil {
		return nil, err
	}
	alerts, err := BuildUpstreamHealthAlerts(now, channels)
	if err != nil {
		return nil, err
	}
	minutes := float64(hours * 60)
	byChannel := make(map[int]*model.ChannelHealthTotals, len(sums))
	for i := range sums {
		byChannel[sums[i].ChannelId] = &sums[i]
	}
	all := &model.ChannelHealthBucket{}
	rows := make([]UpstreamHealthChannelRow, 0, len(channels))
	known := map[int]bool{}
	appendRow := func(ch model.HealthChannel, deleted bool) {
		s, ok := byChannel[ch.Id]
		if !ok {
			s = &model.ChannelHealthTotals{}
		}
		all.Add(&s.ChannelHealthBucket)
		row := UpstreamHealthChannelRow{
			Id: ch.Id, Name: ch.Name, Type: ch.Type, Status: healthStatusName(ch.Status),
			BaseHost: baseHost(ch.BaseURL), Models: splitModels(ch.Models),
			Requests: s.Requests, Successes: s.Successes,
			SuccessRate: ratePercent(s.Successes, s.Requests), ErrorRate: ratePercent(HealthFailures(&s.ChannelHealthBucket), s.Requests),
			Errors: healthErrors(&s.ChannelHealthBucket), SwitchedAway: s.SwitchedAway,
			PromptTokens: s.PromptTokens, CompletionTokens: s.CompletionTokens,
			TokensPerMin:  math.Round(float64(s.PromptTokens+s.CompletionTokens)/minutes*10) / 10,
			Ttfb:          healthLatency(s.TtfbHistogram()),
			Total:         healthLatency(s.TotalHistogram()),
			LastSuccessTs: s.LastSuccessTs,
		}
		if deleted {
			row.Status = "deleted"
		}
		if ch.Priority != nil {
			row.Priority = *ch.Priority
		}
		if ch.Tag != nil {
			row.Tag = *ch.Tag
		}
		if ch.OtherInfo != "" {
			var info struct {
				StatusReason string `json:"status_reason"`
				StatusTime   int64  `json:"status_time"`
			}
			if common.UnmarshalJsonStr(ch.OtherInfo, &info) == nil {
				row.StatusReason = common.ScrubErrorTextForStorage(info.StatusReason)
				row.StatusTime = info.StatusTime
			}
		}
		rows = append(rows, row)
	}
	for _, ch := range channels {
		known[ch.Id] = true
		appendRow(ch, false)
	}
	for id := range byChannel {
		if !known[id] {
			appendRow(model.HealthChannel{Id: id, Name: fmt.Sprintf("#%d", id)}, true)
		}
	}
	summary := &UpstreamHealthSummary{
		Hours:       hours,
		GeneratedAt: now.Unix(),
		Totals: UpstreamHealthTotals{
			Requests:       all.Requests,
			RequestsPerMin: math.Round(float64(all.Requests)/minutes*100) / 100,
			SuccessRate:    ratePercent(all.Successes, all.Requests),
			ErrorRate:      ratePercent(HealthFailures(all), all.Requests),
			TokensPerMin:   math.Round(float64(all.PromptTokens+all.CompletionTokens)/minutes*10) / 10,
			Ttfb:           healthLatency(all.TtfbHistogram()),
			Total:          healthLatency(all.TotalHistogram()),
		},
		Channels: rows,
		Alerts:   alerts,
	}
	upstreamHealthSummaryCache[hours] = summary
	return summary, nil
}

type UpstreamHealthPoint struct {
	Ts           int64         `json:"ts"`
	Requests     int64         `json:"requests"`
	Successes    int64         `json:"successes"`
	Errors       HealthErrors  `json:"errors"`
	SwitchedAway int64         `json:"switched_away"`
	SuccessRate  *float64      `json:"success_rate"`
	TokensPerMin float64       `json:"tokens_per_min"`
	Ttfb         HealthLatency `json:"ttfb_ms"`
	Total        HealthLatency `json:"total_ms"`
}

type UpstreamHealthSeries struct {
	ChannelId   int                   `json:"channel_id"`
	Hours       int                   `json:"hours"`
	StepSeconds int64                 `json:"step_seconds"`
	Points      []UpstreamHealthPoint `json:"points"`
}

// upstreamHealthSeriesStep picks the smallest round step that keeps a series
// at or under 300 points.
func upstreamHealthSeriesStep(hours int) int64 {
	for _, minutes := range []int64{1, 2, 5, 10, 15, 30, 60, 120} {
		if int64(hours)*60/minutes <= 300 {
			return minutes * 60
		}
	}
	return 240 * 60
}

func BuildUpstreamHealthSeries(channelId int, hours int, now time.Time) (*UpstreamHealthSeries, error) {
	step := upstreamHealthSeriesStep(hours)
	end := now.Unix() - now.Unix()%step
	start := end - int64(hours)*3600 + step
	buckets, err := model.ChannelHealthSeries(channelId, start)
	if err != nil {
		return nil, err
	}
	return &UpstreamHealthSeries{
		ChannelId:   channelId,
		Hours:       hours,
		StepSeconds: step,
		Points:      DownsampleUpstreamHealth(buckets, start, end, step),
	}, nil
}

// DownsampleUpstreamHealth adds minute buckets into steps from start to end
// inclusive, with a zero point for each step that had no traffic.
func DownsampleUpstreamHealth(buckets []model.ChannelHealthBucket, start, end, step int64) []UpstreamHealthPoint {
	merged := map[int64]*model.ChannelHealthBucket{}
	for i := range buckets {
		ts := buckets[i].BucketTs - buckets[i].BucketTs%step
		if _, ok := merged[ts]; !ok {
			merged[ts] = &model.ChannelHealthBucket{}
		}
		merged[ts].Add(&buckets[i])
	}
	stepMinutes := float64(step) / 60
	points := make([]UpstreamHealthPoint, 0, (end-start)/step+1)
	for ts := start; ts <= end; ts += step {
		b, ok := merged[ts]
		if !ok {
			b = &model.ChannelHealthBucket{}
		}
		points = append(points, UpstreamHealthPoint{
			Ts: ts, Requests: b.Requests, Successes: b.Successes, Errors: healthErrors(b),
			SwitchedAway: b.SwitchedAway, SuccessRate: ratePercent(b.Successes, b.Requests),
			TokensPerMin: math.Round(float64(b.PromptTokens+b.CompletionTokens)/stepMinutes*10) / 10,
			Ttfb:         healthLatency(b.TtfbHistogram()),
			Total:        healthLatency(b.TotalHistogram()),
		})
	}
	return points
}
