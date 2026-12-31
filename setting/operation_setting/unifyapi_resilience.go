/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package operation_setting

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// UNIFYAPI-FORK: the options behind retry backoff, the per-channel circuit
// breaker and surge protection.
//
// Every default is today's behaviour: no wait between attempts, 504 and 524
// never retried, an empty answer delivered as it came, no group override, upstream credential errors passed on as
// they are, no breaker, no surge detection. The whole set is one immutable
// value behind an atomic pointer, because the relay reads it on every request
// while the option sync writes it from another goroutine.

const (
	OptionRetryBackoffBaseMs                = "RetryBackoffBaseMs"
	OptionRetryBackoffMaxMs                 = "RetryBackoffMaxMs"
	OptionRetryGatewayTimeoutOnOtherChannel = "RetryGatewayTimeoutOnOtherChannel"
	OptionRetryEmptyAnswerOnOtherChannel    = "RetryEmptyAnswerOnOtherChannel"
	OptionGroupRetryPolicy                  = "GroupRetryPolicy"
	OptionMaskUpstreamCredentialErrors      = "MaskUpstreamCredentialErrors"
	OptionChannelBreakerEnabled             = "ChannelBreakerEnabled"
	OptionChannelBreakerConsecutiveFailures = "ChannelBreakerConsecutiveFailures"
	OptionChannelBreakerFailureRatePercent  = "ChannelBreakerFailureRatePercent"
	OptionChannelBreakerMinRequests         = "ChannelBreakerMinRequests"
	OptionChannelBreakerWindowSeconds       = "ChannelBreakerWindowSeconds"
	OptionChannelBreakerCooldownSeconds     = "ChannelBreakerCooldownSeconds"
	OptionChannelBreakerMaxCooldownSeconds  = "ChannelBreakerMaxCooldownSeconds"
	OptionChannelBreakerHalfOpenProbes      = "ChannelBreakerHalfOpenProbes"
	OptionSurgeProtection                   = "SurgeProtection"
)

// MaxRetryBackoffMs bounds one wait, whatever the options say: a request
// holds a relay slot and the caller's connection while it sleeps.
const MaxRetryBackoffMs = 30000

// A GroupRetryPolicy entry may not ask for more than this: each retry is
// another upstream call the customer may be billed for by the supplier, and
// the waits add up on a connection the caller is holding open.
const (
	MaxGroupRetryTimes          = 5
	MaxGroupRetryTotalBackoffMs = 10000
)

// GroupRetryPolicy overrides the retry settings for one group. A field that
// is absent falls back to the global option.
type GroupRetryPolicy struct {
	RetryTimes       *int    `json:"retry_times,omitempty"`
	RetryStatusCodes *string `json:"retry_status_codes,omitempty"`
	BackoffBaseMs    *int    `json:"backoff_base_ms,omitempty"`
	BackoffMaxMs     *int    `json:"backoff_max_ms,omitempty"`
	// RetryGatewayTimeoutOnOtherChannel is the group's own value of the
	// global option of the same name.
	RetryGatewayTimeoutOnOtherChannel *bool `json:"retry_gateway_timeout_on_other_channel,omitempty"`
	// RetryEmptyAnswer is the group's own value of the global option
	// RetryEmptyAnswerOnOtherChannel.
	RetryEmptyAnswer *bool `json:"retry_empty_answer,omitempty"`

	statusRanges []StatusCodeRange
}

// RetryPolicy is what one request retries by.
type RetryPolicy struct {
	RetryTimes   int
	StatusRanges []StatusCodeRange
	// BackoffBaseMs 0 means no wait between attempts.
	BackoffBaseMs int
	BackoffMaxMs  int
	// RetryGatewayTimeoutOnOtherChannel lets 504 and 524 follow StatusRanges.
	// Such a retry is only ever sent to a channel this request has not used.
	RetryGatewayTimeoutOnOtherChannel bool
	// RetryEmptyAnswer makes an answer with nothing in it a failed attempt.
	// Such a retry is only ever sent to a channel this request has not used.
	// See relay/helper/unifyapi_empty_answer.go.
	RetryEmptyAnswer bool
}

// ChannelBreakerConfig is the circuit breaker's thresholds.
type ChannelBreakerConfig struct {
	Enabled bool
	// ConsecutiveFailures opens a channel after this many failures in a row.
	// 0 switches the rule off.
	ConsecutiveFailures int
	// FailureRatePercent opens a channel when at least this share of the
	// window's requests failed, once the window holds MinRequests. 0 switches
	// the rule off.
	FailureRatePercent int
	MinRequests        int
	WindowSeconds      int
	CooldownSeconds    int
	MaxCooldownSeconds int
	HalfOpenProbes     int
}

const (
	SurgeModeMark  = "mark"
	SurgeModeLimit = "limit"
	SurgeModeQueue = "queue"

	SurgeScopeUser  = "user"
	SurgeScopeGroup = "group"

	SurgeMetricRequests = "requests"
	SurgeMetricTokens   = "tokens"
)

// SurgeGroupConfig is surge protection for one group.
type SurgeGroupConfig struct {
	// Mode: mark (default) leaves traffic alone and only stamps the log rows;
	// limit refuses the excess with 429; queue holds it for a bounded time
	// first.
	Mode string `json:"mode,omitempty"`
	// Scope: user (default) counts each user of the group by itself; group
	// counts the group as one.
	Scope string `json:"scope,omitempty"`
	// Metric: requests (default) or tokens.
	Metric string `json:"metric,omitempty"`
	// Factor is the growth from one window to the next that is a surge.
	Factor        float64 `json:"factor,omitempty"`
	WindowSeconds int     `json:"window_seconds,omitempty"`
	// Floor is the level the current window must reach before growth counts,
	// in the metric's unit.
	Floor int64 `json:"floor,omitempty"`
	// MaxRequestsPerMinute is the abnormal-traffic ceiling; 0 is none.
	MaxRequestsPerMinute int64 `json:"max_requests_per_minute,omitempty"`
	RetryAfterSeconds    int   `json:"retry_after_seconds,omitempty"`
	QueueMaxWaitMs       int   `json:"queue_max_wait_ms,omitempty"`
	QueueMaxLength       int   `json:"queue_max_length,omitempty"`
}

// SurgeProtectionConfig is the SurgeProtection option. A group that is not
// named is never touched.
type SurgeProtectionConfig struct {
	Enabled bool                        `json:"enabled"`
	Groups  map[string]SurgeGroupConfig `json:"groups"`
}

const (
	surgeDefaultFactor          = 1.2
	surgeDefaultWindowSeconds   = 180
	surgeDefaultFloorRequests   = 100
	surgeDefaultFloorTokens     = 200000
	surgeDefaultRetryAfter      = 10
	surgeDefaultQueueMaxWaitMs  = 2000
	surgeDefaultQueueMaxLength  = 50
	surgeMaxQueueWaitMs         = 30000
	surgeMinWindowSeconds       = 30
	surgeMaxWindowSeconds       = 3600
	breakerMinWindowSeconds     = 10
	breakerMaxWindowSeconds     = 3600
	breakerMaxHalfOpenProbes    = 100
	breakerMaxCooldownSeconds   = 86400
	breakerMaxConsecutiveErrors = 100000
)

type resilienceConfig struct {
	retryBackoffBaseMs                int
	retryBackoffMaxMs                 int
	retryGatewayTimeoutOnOtherChannel bool
	retryEmptyAnswerOnOtherChannel    bool
	groupRetry                        map[string]GroupRetryPolicy
	groupRetryRaw                     string
	maskUpstreamCredentialErrors      bool
	breaker                           ChannelBreakerConfig
	surge                             SurgeProtectionConfig
	surgeRaw                          string
}

func defaultResilienceConfig() *resilienceConfig {
	return &resilienceConfig{
		retryBackoffMaxMs: 2000,
		groupRetryRaw:     "{}",
		breaker: ChannelBreakerConfig{
			ConsecutiveFailures: 5,
			FailureRatePercent:  50,
			MinRequests:         20,
			WindowSeconds:       60,
			CooldownSeconds:     30,
			MaxCooldownSeconds:  300,
			HalfOpenProbes:      1,
		},
		surgeRaw: `{"enabled":false,"groups":{}}`,
	}
}

var (
	resilience      atomic.Pointer[resilienceConfig]
	resilienceWrite sync.Mutex
)

func currentResilience() *resilienceConfig {
	if cfg := resilience.Load(); cfg != nil {
		return cfg
	}
	resilienceWrite.Lock()
	defer resilienceWrite.Unlock()
	if cfg := resilience.Load(); cfg != nil {
		return cfg
	}
	cfg := defaultResilienceConfig()
	resilience.Store(cfg)
	return cfg
}

// ResilienceOptionDefaults is every option of this file with its current
// value, for the option map the admin API lists.
func ResilienceOptionDefaults() map[string]string {
	cfg := currentResilience()
	return map[string]string{
		OptionRetryBackoffBaseMs:                strconv.Itoa(cfg.retryBackoffBaseMs),
		OptionRetryBackoffMaxMs:                 strconv.Itoa(cfg.retryBackoffMaxMs),
		OptionRetryGatewayTimeoutOnOtherChannel: strconv.FormatBool(cfg.retryGatewayTimeoutOnOtherChannel),
		OptionRetryEmptyAnswerOnOtherChannel:    strconv.FormatBool(cfg.retryEmptyAnswerOnOtherChannel),
		OptionGroupRetryPolicy:                  cfg.groupRetryRaw,
		OptionMaskUpstreamCredentialErrors:      strconv.FormatBool(cfg.maskUpstreamCredentialErrors),
		OptionChannelBreakerEnabled:             strconv.FormatBool(cfg.breaker.Enabled),
		OptionChannelBreakerConsecutiveFailures: strconv.Itoa(cfg.breaker.ConsecutiveFailures),
		OptionChannelBreakerFailureRatePercent:  strconv.Itoa(cfg.breaker.FailureRatePercent),
		OptionChannelBreakerMinRequests:         strconv.Itoa(cfg.breaker.MinRequests),
		OptionChannelBreakerWindowSeconds:       strconv.Itoa(cfg.breaker.WindowSeconds),
		OptionChannelBreakerCooldownSeconds:     strconv.Itoa(cfg.breaker.CooldownSeconds),
		OptionChannelBreakerMaxCooldownSeconds:  strconv.Itoa(cfg.breaker.MaxCooldownSeconds),
		OptionChannelBreakerHalfOpenProbes:      strconv.Itoa(cfg.breaker.HalfOpenProbes),
		OptionSurgeProtection:                   cfg.surgeRaw,
	}
}

// IsResilienceOption reports whether key is one of this file's options.
func IsResilienceOption(key string) bool {
	switch key {
	case OptionRetryBackoffBaseMs, OptionRetryBackoffMaxMs, OptionRetryGatewayTimeoutOnOtherChannel,
		OptionRetryEmptyAnswerOnOtherChannel, OptionGroupRetryPolicy, OptionMaskUpstreamCredentialErrors, OptionChannelBreakerEnabled,
		OptionChannelBreakerConsecutiveFailures, OptionChannelBreakerFailureRatePercent,
		OptionChannelBreakerMinRequests, OptionChannelBreakerWindowSeconds, OptionChannelBreakerCooldownSeconds,
		OptionChannelBreakerMaxCooldownSeconds, OptionChannelBreakerHalfOpenProbes, OptionSurgeProtection:
		return true
	}
	return false
}

// ValidateResilienceOption is the save-time check: nil for a key that is not
// ours or a value that would be accepted.
func ValidateResilienceOption(key string, value string) error {
	if !IsResilienceOption(key) {
		return nil
	}
	_, err := resilienceWith(currentResilience(), key, value)
	return err
}

// UpdateResilienceOption applies one option. handled is false for a key that
// is not ours. A value that does not parse leaves the setting as it was.
func UpdateResilienceOption(key string, value string) (handled bool, err error) {
	if !IsResilienceOption(key) {
		return false, nil
	}
	resilienceWrite.Lock()
	defer resilienceWrite.Unlock()
	current := resilience.Load()
	if current == nil {
		current = defaultResilienceConfig()
	}
	next, err := resilienceWith(current, key, value)
	if err != nil {
		return true, fmt.Errorf("%s: %w", key, err)
	}
	resilience.Store(next)
	return true, nil
}

// ResetResilienceOptionsForTest puts every option back to its default and
// returns nothing to restore: tests call it in their cleanup.
func ResetResilienceOptionsForTest() {
	resilienceWrite.Lock()
	defer resilienceWrite.Unlock()
	resilience.Store(defaultResilienceConfig())
}

func resilienceWith(current *resilienceConfig, key string, value string) (*resilienceConfig, error) {
	next := *current
	value = strings.TrimSpace(value)
	switch key {
	case OptionRetryBackoffBaseMs:
		return &next, parseBoundedInt(value, 0, MaxRetryBackoffMs, &next.retryBackoffBaseMs)
	case OptionRetryBackoffMaxMs:
		return &next, parseBoundedInt(value, 0, MaxRetryBackoffMs, &next.retryBackoffMaxMs)
	case OptionRetryGatewayTimeoutOnOtherChannel:
		return &next, parseBool(value, &next.retryGatewayTimeoutOnOtherChannel)
	case OptionRetryEmptyAnswerOnOtherChannel:
		return &next, parseBool(value, &next.retryEmptyAnswerOnOtherChannel)
	case OptionMaskUpstreamCredentialErrors:
		return &next, parseBool(value, &next.maskUpstreamCredentialErrors)
	case OptionChannelBreakerEnabled:
		return &next, parseBool(value, &next.breaker.Enabled)
	case OptionChannelBreakerConsecutiveFailures:
		return &next, parseBoundedInt(value, 0, breakerMaxConsecutiveErrors, &next.breaker.ConsecutiveFailures)
	case OptionChannelBreakerFailureRatePercent:
		return &next, parseBoundedInt(value, 0, 100, &next.breaker.FailureRatePercent)
	case OptionChannelBreakerMinRequests:
		return &next, parseBoundedInt(value, 1, breakerMaxConsecutiveErrors, &next.breaker.MinRequests)
	case OptionChannelBreakerWindowSeconds:
		return &next, parseBoundedInt(value, breakerMinWindowSeconds, breakerMaxWindowSeconds, &next.breaker.WindowSeconds)
	case OptionChannelBreakerCooldownSeconds:
		return &next, parseBoundedInt(value, 1, breakerMaxCooldownSeconds, &next.breaker.CooldownSeconds)
	case OptionChannelBreakerMaxCooldownSeconds:
		return &next, parseBoundedInt(value, 1, breakerMaxCooldownSeconds, &next.breaker.MaxCooldownSeconds)
	case OptionChannelBreakerHalfOpenProbes:
		return &next, parseBoundedInt(value, 1, breakerMaxHalfOpenProbes, &next.breaker.HalfOpenProbes)
	case OptionGroupRetryPolicy:
		policies, err := parseGroupRetryPolicies(value, current)
		if err != nil {
			return nil, err
		}
		next.groupRetry, next.groupRetryRaw = policies, value
		if value == "" {
			next.groupRetryRaw = "{}"
		}
		return &next, nil
	case OptionSurgeProtection:
		surge, err := parseSurgeProtection(value)
		if err != nil {
			return nil, err
		}
		next.surge, next.surgeRaw = surge, value
		if value == "" {
			next.surgeRaw = defaultResilienceConfig().surgeRaw
		}
		return &next, nil
	}
	return nil, errors.New("not a resilience option")
}

func parseBool(value string, into *bool) error {
	switch value {
	case "true":
		*into = true
	case "false", "":
		*into = false
	default:
		return fmt.Errorf("want true or false, got %q", value)
	}
	return nil
}

func parseBoundedInt(value string, min int, max int, into *int) error {
	n, err := strconv.Atoi(value)
	if err != nil {
		return fmt.Errorf("want a whole number, got %q", value)
	}
	if n < min || n > max {
		return fmt.Errorf("want %d to %d, got %d", min, max, n)
	}
	*into = n
	return nil
}

func parseGroupRetryPolicies(value string, current *resilienceConfig) (map[string]GroupRetryPolicy, error) {
	if value == "" {
		return nil, nil
	}
	policies := map[string]GroupRetryPolicy{}
	if err := common.UnmarshalJsonStr(value, &policies); err != nil {
		return nil, fmt.Errorf("not a JSON object of group to policy: %w", err)
	}
	if err := rejectUnknownGroupFields(value, "retry_times", "retry_status_codes", "backoff_base_ms", "backoff_max_ms",
		"retry_gateway_timeout_on_other_channel", "retry_empty_answer"); err != nil {
		return nil, err
	}
	for group, policy := range policies {
		if strings.TrimSpace(group) == "" {
			return nil, errors.New("a group name is empty")
		}
		if policy.RetryTimes != nil && (*policy.RetryTimes < 0 || *policy.RetryTimes > MaxGroupRetryTimes) {
			return nil, fmt.Errorf("group %s: retry_times must be 0 to %d", group, MaxGroupRetryTimes)
		}
		for name, ms := range map[string]*int{"backoff_base_ms": policy.BackoffBaseMs, "backoff_max_ms": policy.BackoffMaxMs} {
			if ms != nil && (*ms < 0 || *ms > MaxRetryBackoffMs) {
				return nil, fmt.Errorf("group %s: %s must be 0 to %d", group, name, MaxRetryBackoffMs)
			}
		}
		// The worst case the entry can add to one request, with the fields
		// it leaves out taken from the global options as they are now.
		effective := RetryPolicy{RetryTimes: common.RetryTimes, BackoffBaseMs: current.retryBackoffBaseMs, BackoffMaxMs: current.retryBackoffMaxMs}
		if policy.RetryTimes != nil {
			effective.RetryTimes = *policy.RetryTimes
		}
		if policy.BackoffBaseMs != nil {
			effective.BackoffBaseMs = *policy.BackoffBaseMs
		}
		if policy.BackoffMaxMs != nil {
			effective.BackoffMaxMs = *policy.BackoffMaxMs
		}
		if total := effective.WorstCaseBackoff(); total > MaxGroupRetryTotalBackoffMs*time.Millisecond {
			return nil, fmt.Errorf("group %s: the waits could add up to %d ms per request; the most allowed is %d", group, total.Milliseconds(), MaxGroupRetryTotalBackoffMs)
		}
		if policy.RetryStatusCodes != nil {
			ranges, err := ParseHTTPStatusCodeRanges(*policy.RetryStatusCodes)
			if err != nil {
				return nil, fmt.Errorf("group %s: retry_status_codes: %w", group, err)
			}
			policy.statusRanges = ranges
			policies[group] = policy
		}
	}
	return policies, nil
}

// rejectUnknownGroupFields refuses a group entry with a field we do not
// read: a misspelt field would otherwise be a setting that silently does
// nothing.
func rejectUnknownGroupFields(value string, known ...string) error {
	entries := map[string]map[string]json.RawMessage{}
	if err := common.UnmarshalJsonStr(value, &entries); err != nil {
		return fmt.Errorf("not a JSON object of group to settings: %w", err)
	}
	for group, fields := range entries {
		for field := range fields {
			found := false
			for _, name := range known {
				found = found || name == field
			}
			if !found {
				return fmt.Errorf("group %s: unknown field %q", group, field)
			}
		}
	}
	return nil
}

func parseSurgeProtection(value string) (SurgeProtectionConfig, error) {
	surge := SurgeProtectionConfig{}
	if value == "" {
		return surge, nil
	}
	if err := common.UnmarshalJsonStr(value, &surge); err != nil {
		return surge, fmt.Errorf("not a surge protection object: %w", err)
	}
	top := map[string]json.RawMessage{}
	_ = common.UnmarshalJsonStr(value, &top)
	for field := range top {
		if field != "enabled" && field != "groups" {
			return surge, fmt.Errorf("unknown field %q", field)
		}
	}
	var shape struct {
		Groups json.RawMessage `json:"groups"`
	}
	_ = common.UnmarshalJsonStr(value, &shape)
	if len(shape.Groups) > 0 && string(shape.Groups) != "null" {
		if err := rejectUnknownGroupFields(string(shape.Groups), "mode", "scope", "metric", "factor", "window_seconds", "floor",
			"max_requests_per_minute", "retry_after_seconds", "queue_max_wait_ms", "queue_max_length"); err != nil {
			return surge, err
		}
	}
	for group, cfg := range surge.Groups {
		if strings.TrimSpace(group) == "" {
			return surge, errors.New("a group name is empty")
		}
		switch cfg.Mode {
		case "":
			cfg.Mode = SurgeModeMark
		case SurgeModeMark, SurgeModeLimit, SurgeModeQueue:
		default:
			return surge, fmt.Errorf("group %s: mode must be mark, limit or queue", group)
		}
		switch cfg.Scope {
		case "":
			cfg.Scope = SurgeScopeUser
		case SurgeScopeUser, SurgeScopeGroup:
		default:
			return surge, fmt.Errorf("group %s: scope must be user or group", group)
		}
		switch cfg.Metric {
		case "":
			cfg.Metric = SurgeMetricRequests
		case SurgeMetricRequests, SurgeMetricTokens:
		default:
			return surge, fmt.Errorf("group %s: metric must be requests or tokens", group)
		}
		if cfg.Factor == 0 {
			cfg.Factor = surgeDefaultFactor
		}
		if cfg.Factor < 1 || cfg.Factor > 100 {
			return surge, fmt.Errorf("group %s: factor must be 1 to 100", group)
		}
		if cfg.WindowSeconds == 0 {
			cfg.WindowSeconds = surgeDefaultWindowSeconds
		}
		if cfg.WindowSeconds < surgeMinWindowSeconds || cfg.WindowSeconds > surgeMaxWindowSeconds {
			return surge, fmt.Errorf("group %s: window_seconds must be %d to %d", group, surgeMinWindowSeconds, surgeMaxWindowSeconds)
		}
		if cfg.Floor < 0 || cfg.MaxRequestsPerMinute < 0 {
			return surge, fmt.Errorf("group %s: floor and max_requests_per_minute cannot be negative", group)
		}
		if cfg.Floor == 0 {
			cfg.Floor = surgeDefaultFloorRequests
			if cfg.Metric == SurgeMetricTokens {
				cfg.Floor = surgeDefaultFloorTokens
			}
		}
		if cfg.RetryAfterSeconds == 0 {
			cfg.RetryAfterSeconds = surgeDefaultRetryAfter
		}
		if cfg.RetryAfterSeconds < 1 || cfg.RetryAfterSeconds > 3600 {
			return surge, fmt.Errorf("group %s: retry_after_seconds must be 1 to 3600", group)
		}
		if cfg.QueueMaxWaitMs == 0 {
			cfg.QueueMaxWaitMs = surgeDefaultQueueMaxWaitMs
		}
		if cfg.QueueMaxWaitMs < 1 || cfg.QueueMaxWaitMs > surgeMaxQueueWaitMs {
			return surge, fmt.Errorf("group %s: queue_max_wait_ms must be 1 to %d", group, surgeMaxQueueWaitMs)
		}
		if cfg.QueueMaxLength == 0 {
			cfg.QueueMaxLength = surgeDefaultQueueMaxLength
		}
		if cfg.QueueMaxLength < 1 || cfg.QueueMaxLength > 10000 {
			return surge, fmt.Errorf("group %s: queue_max_length must be 1 to 10000", group)
		}
		surge.Groups[group] = cfg
	}
	return surge, nil
}

// ResolveRetryPolicy is the retry policy for a request. The first of groups
// that has a GroupRetryPolicy entry supplies the overrides; with none, the
// result is the global options, which is the behaviour before this file.
func ResolveRetryPolicy(groups ...string) RetryPolicy {
	cfg := currentResilience()
	policy := RetryPolicy{
		RetryTimes:                        common.RetryTimes,
		StatusRanges:                      AutomaticRetryStatusCodeRanges,
		BackoffBaseMs:                     cfg.retryBackoffBaseMs,
		BackoffMaxMs:                      cfg.retryBackoffMaxMs,
		RetryGatewayTimeoutOnOtherChannel: cfg.retryGatewayTimeoutOnOtherChannel,
		RetryEmptyAnswer:                  cfg.retryEmptyAnswerOnOtherChannel,
	}
	for _, group := range groups {
		override, ok := cfg.groupRetry[group]
		if !ok || group == "" {
			continue
		}
		if override.RetryTimes != nil {
			policy.RetryTimes = *override.RetryTimes
		}
		if override.RetryStatusCodes != nil {
			policy.StatusRanges = override.statusRanges
		}
		if override.BackoffBaseMs != nil {
			policy.BackoffBaseMs = *override.BackoffBaseMs
		}
		if override.BackoffMaxMs != nil {
			policy.BackoffMaxMs = *override.BackoffMaxMs
		}
		if override.RetryGatewayTimeoutOnOtherChannel != nil {
			policy.RetryGatewayTimeoutOnOtherChannel = *override.RetryGatewayTimeoutOnOtherChannel
		}
		if override.RetryEmptyAnswer != nil {
			policy.RetryEmptyAnswer = *override.RetryEmptyAnswer
		}
		// The save-time check judged the entry against the global options
		// of that moment; if those have grown since, the group's waits are
		// cut back here so the total stays within the cap.
		for policy.BackoffMaxMs > 0 && policy.WorstCaseBackoff() > MaxGroupRetryTotalBackoffMs*time.Millisecond {
			policy.BackoffMaxMs /= 2
			if policy.BackoffBaseMs > policy.BackoffMaxMs {
				policy.BackoffBaseMs = policy.BackoffMaxMs
			}
		}
		break
	}
	return policy
}

// IsGatewayTimeoutStatus reports the two statuses that say an intermediary
// gave up waiting while the origin may still be working on the request.
func IsGatewayTimeoutStatus(code int) bool {
	return IsAlwaysSkipRetryStatusCode(code)
}

// ShouldRetryStatus is ShouldRetryByStatusCode under this policy.
func (p RetryPolicy) ShouldRetryStatus(code int) bool {
	if IsAlwaysSkipRetryStatusCode(code) && !p.RetryGatewayTimeoutOnOtherChannel {
		return false
	}
	return shouldMatchStatusCodeRanges(p.StatusRanges, code)
}

// BackoffCeiling is the longest wait before the attempt with this retry
// index (1 is the first retry): base doubled per retry, capped. Zero when
// backoff is off.
func (p RetryPolicy) BackoffCeiling(retryIndex int) time.Duration {
	if p.BackoffBaseMs <= 0 || retryIndex <= 0 {
		return 0
	}
	limit := p.BackoffMaxMs
	if limit < p.BackoffBaseMs {
		limit = p.BackoffBaseMs
	}
	if limit > MaxRetryBackoffMs {
		limit = MaxRetryBackoffMs
	}
	ms := p.BackoffBaseMs
	for i := 1; i < retryIndex && ms < limit; i++ {
		ms *= 2
	}
	if ms > limit {
		ms = limit
	}
	return time.Duration(ms) * time.Millisecond
}

// WorstCaseBackoff is the most the waits can add to one request: the sum of
// the ceilings of every retry.
func (p RetryPolicy) WorstCaseBackoff() time.Duration {
	var total time.Duration
	for retryIndex := 1; retryIndex <= p.RetryTimes; retryIndex++ {
		total += p.BackoffCeiling(retryIndex)
	}
	return total
}

// Backoff is the wait before the attempt with this retry index: between half
// the ceiling and the whole of it, by jitter in [0, 1). The jitter keeps the
// callers that failed together from retrying together.
func (p RetryPolicy) Backoff(retryIndex int, jitter float64) time.Duration {
	ceiling := p.BackoffCeiling(retryIndex)
	if ceiling <= 0 {
		return 0
	}
	if jitter < 0 {
		jitter = 0
	}
	if jitter >= 1 {
		jitter = 1
	}
	half := ceiling / 2
	return half + time.Duration(float64(ceiling-half)*jitter)
}

// MaskUpstreamCredentialErrors reports the option of that name.
func MaskUpstreamCredentialErrors() bool {
	return currentResilience().maskUpstreamCredentialErrors
}

// GetChannelBreakerConfig is the breaker's current thresholds.
func GetChannelBreakerConfig() ChannelBreakerConfig {
	return currentResilience().breaker
}

// SurgeConfigForGroups is the surge protection of the first of groups that is
// configured, and that group's name. ok is false when the option is off or
// names none of them.
func SurgeConfigForGroups(groups ...string) (cfg SurgeGroupConfig, group string, ok bool) {
	surge := currentResilience().surge
	if !surge.Enabled {
		return SurgeGroupConfig{}, "", false
	}
	for _, name := range groups {
		if name == "" {
			continue
		}
		if cfg, found := surge.Groups[name]; found {
			return cfg, name, true
		}
	}
	return SurgeGroupConfig{}, "", false
}
