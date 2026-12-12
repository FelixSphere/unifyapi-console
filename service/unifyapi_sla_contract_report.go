/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// UNIFYAPI-FORK: the contract SLA computation (Appendix 2) over
// sla_contract_buckets.
//
//	error rate of a window = failed / valid, per model, per five minutes;
//	                         0 when the window has fewer than 5 valid requests
//	availability           = 1 - (sum of window error rates) / (windows in period)
//	windows in period      = 12 x 24 x days in the calendar month
//
// Rounding: every quantity is exact. Counts are integers and the rates, their
// sum and the availability are rationals (math/big.Rat), so nothing is lost
// however many windows are summed, and every comparison with a threshold is
// made on the exact value. Only the strings shown are rounded: to 6 decimal
// places (percentages) or 9 (the sum of rates), the last digit to nearest
// with halves away from zero (big.Rat.FloatString).
//
// A month that has not ended is also given "to date": the same sum over the
// windows that have ended so far. The contract's own figure, over the whole
// month, is final only once the month is over.

const (
	SLAContractMinValidPerWindow = 5
	SLAContractCommitmentPercent = "99.5"
	slaContractRounding          = "exact rational arithmetic; shown values rounded to 6 decimal places (9 for the sum of rates), halves away from zero"
)

// slaFailedClasses are the classes a time exclusion can move, in table order.
var slaFailedClasses = []string{
	SLAClassFailedUpstreamError, SLAClassFailedUpstreamRefused, SLAClassFailedStreamBroken,
	SLAClassFailedNoChannel, SLAClassFailedPlatform, SLAClassUserRateLimit,
}

// slaOutageFailedClasses are the failures a published upstream outage can
// excuse: the upstream answered 5xx, nothing usable, or broke its stream. A
// refusal of our account there (401, 402, 403, 429), "no channel" (which our
// own routing or auto-disable can cause) and our own failures are never
// excused by one: the rows cannot show the outage caused them.
var slaOutageFailedClasses = []string{
	SLAClassFailedUpstreamError, SLAClassFailedStreamBroken,
}

// SLAContractPeriod is one calendar month in the contract's zone.
type SLAContractPeriod struct {
	Month            string `json:"month"`
	UTCOffsetMinutes int    `json:"utc_offset_minutes"`
	Start            string `json:"start"`
	End              string `json:"end"`
	StartTs          int64  `json:"start_ts"`
	EndTs            int64  `json:"end_ts"`
	WindowsTotal     int64  `json:"windows_total"`
	WindowsElapsed   int64  `json:"windows_elapsed"`
	Complete         bool   `json:"complete"`
	zone             *time.Location
}

// SLAContractMonthPeriod resolves month (YYYY-MM, "" for the current one) at
// the given offset, as of now.
func SLAContractMonthPeriod(month string, offsetMinutes int, now time.Time) (SLAContractPeriod, error) {
	zone := time.FixedZone(fmt.Sprintf("UTC%+03d:%02d", offsetMinutes/60, abs64(int64(offsetMinutes%60))), offsetMinutes*60)
	if month == "" {
		month = now.In(zone).Format("2006-01")
	}
	start, err := time.ParseInLocation("2006-01", month, zone)
	if err != nil {
		return SLAContractPeriod{}, fmt.Errorf("month must be YYYY-MM")
	}
	end := start.AddDate(0, 1, 0)
	if !now.After(start) {
		return SLAContractPeriod{}, fmt.Errorf("month %s has not started", month)
	}
	days := int64(end.Sub(start).Hours() / 24)
	period := SLAContractPeriod{
		Month:            month,
		UTCOffsetMinutes: offsetMinutes,
		Start:            start.Format(time.RFC3339),
		End:              end.Format(time.RFC3339),
		StartTs:          start.Unix(),
		EndTs:            end.Unix(),
		WindowsTotal:     12 * 24 * days,
		Complete:         !now.Before(end),
		zone:             zone,
	}
	elapsedEnd := min(now.Unix(), end.Unix())
	period.WindowsElapsed = (elapsedEnd - period.StartTs) / model.SLAContractWindowSeconds
	return period, nil
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// SLAContractWindow is one five-minute window of one model that had failures
// (counted or excluded).
type SLAContractWindow struct {
	Start            string           `json:"start"`
	StartTs          int64            `json:"start_ts"`
	Valid            int64            `json:"valid"`
	Failed           int64            `json:"failed"`
	ErrorRatePercent string           `json:"error_rate_percent"`
	Counted          bool             `json:"counted"`
	Reasons          map[string]int64 `json:"reasons"`
	ExcludedFailures map[string]int64 `json:"excluded_failures,omitempty"`
	errorRate        *big.Rat
}

// SLAContractModelResult is one model type's month.
type SLAContractModelResult struct {
	Model                 string              `json:"model"`
	Valid                 int64               `json:"valid"`
	Failed                int64               `json:"failed"`
	Counts                map[string]int64    `json:"counts"`
	ExcludedFailures      map[string]int64    `json:"excluded_failures"`
	WindowsWithMinValid   int64               `json:"windows_with_min_valid"`
	SumErrorRates         string              `json:"sum_error_rates"`
	AvailabilityPercent   string              `json:"availability_percent"`
	AvailabilityToDate    string              `json:"availability_to_date_percent"`
	MeetsCommitment       bool                `json:"meets_commitment"`
	MeetsCommitmentToDate bool                `json:"meets_commitment_to_date"`
	FailureWindows        []SLAContractWindow `json:"failure_windows"`
	availability          *big.Rat
	availabilityToDate    *big.Rat
}

// SLAContractAppliedExclusion is an operator-kept window that applied.
type SLAContractAppliedExclusion struct {
	Kind       string   `json:"kind"`
	Start      string   `json:"start"`
	End        string   `json:"end"`
	Reason     string   `json:"reason,omitempty"`
	Vendor     string   `json:"vendor,omitempty"`
	ChannelIds []int    `json:"channel_ids,omitempty"`
	Source     string   `json:"source,omitempty"`
	Models     []string `json:"models"`
	Failures   int64    `json:"failures_excluded"`
}

// SLAContractResult is the operator's view of one group's month.
type SLAContractResult struct {
	Group             string                        `json:"group"`
	Period            SLAContractPeriod             `json:"period"`
	CommitmentPercent string                        `json:"commitment_percent"`
	MinValidPerWindow int                           `json:"min_valid_per_window"`
	Rounding          string                        `json:"rounding"`
	Models            []SLAContractModelResult      `json:"models"`
	Exclusions        []SLAContractAppliedExclusion `json:"exclusions"`
	Classes           []SLAContractClassInfo        `json:"classes"`
	Aggregator        SLAContractAggregatorState    `json:"aggregator"`
}

// SLAContractOptions are the operator-kept inputs, read from the options.
type SLAContractOptions struct {
	UTCOffsetMinutes int
	Windows          []model.SLAExclusionWindow
	Outages          []model.SLAUpstreamOutage
}

// LoadSLAContractOptions reads the options. A stored value that does not
// parse is an error, not "no exclusions": a silently dropped maintenance
// window would understate availability in a customer's report.
func LoadSLAContractOptions() (SLAContractOptions, error) {
	common.OptionMapRWMutex.RLock()
	rawOffset := common.OptionMap[model.SLAContractUTCOffsetOptionKey]
	rawWindows := common.OptionMap[model.SLAContractExclusionWindowsOptionKey]
	rawOutages := common.OptionMap[model.SLAContractUpstreamOutagesOptionKey]
	common.OptionMapRWMutex.RUnlock()
	var opts SLAContractOptions
	var err error
	if opts.UTCOffsetMinutes, err = model.ParseSLAContractUTCOffset(rawOffset); err != nil {
		return opts, err
	}
	if opts.Windows, err = model.ParseSLAExclusionWindows(rawWindows); err != nil {
		return opts, err
	}
	if opts.Outages, err = model.ParseSLAUpstreamOutages(rawOutages); err != nil {
		return opts, err
	}
	return opts, nil
}

// slaWindowInside reports whether the whole five-minute window lies in
// [startTs, endTs). A window the span only partly covers keeps its failures:
// the rows cannot say which side of the boundary they fell on.
func slaWindowInside(windowTs int64, startTs int64, endTs int64) bool {
	return windowTs >= startTs && windowTs+model.SLAContractWindowSeconds <= endTs
}

func slaListAllows(list []string, value string) bool {
	if len(list) == 0 {
		return true
	}
	for _, item := range list {
		if strings.EqualFold(strings.TrimSpace(item), value) {
			return true
		}
	}
	return false
}

type slaWindowState struct {
	counts   model.SLAContractCounts
	excluded map[string]int64
}

// moveFailures moves up to limit failures of the given classes into the
// excluded counter of kind, and returns how many moved. limit < 0 is all.
func (w *slaWindowState) moveFailures(classes []string, kind string, limit int64) int64 {
	var moved int64
	for _, class := range classes {
		counter := w.counts.Counter(class)
		take := *counter
		if limit >= 0 {
			take = min(take, limit-moved)
		}
		if take <= 0 {
			continue
		}
		*counter -= take
		if w.excluded == nil {
			w.excluded = map[string]int64{}
		}
		w.excluded[kind] += take
		moved += take
	}
	return moved
}

func slaFailedOf(c model.SLAContractCounts) int64 {
	var n int64
	for _, class := range slaFailedClasses {
		n += *c.Counter(class)
	}
	return n
}

func slaValidOf(c model.SLAContractCounts) int64 {
	n := c.Ok + c.Maintenance
	return n + slaFailedOf(c)
}

func slaPercentString(fraction *big.Rat) string {
	return new(big.Rat).Mul(fraction, big.NewRat(100, 1)).FloatString(6)
}

func slaRatFromPercent(percent string) *big.Rat {
	r, ok := new(big.Rat).SetString(percent)
	if !ok {
		panic("bad percent constant " + percent)
	}
	return r.Quo(r, big.NewRat(100, 1))
}

// ComputeSLAContract computes a group's month from the rollup. modelName ""
// is every model.
func ComputeSLAContract(group string, month string, modelName string, opts SLAContractOptions, now time.Time) (*SLAContractResult, error) {
	if strings.TrimSpace(group) == "" {
		return nil, fmt.Errorf("group is required")
	}
	period, err := SLAContractMonthPeriod(month, opts.UTCOffsetMinutes, now)
	if err != nil {
		return nil, err
	}
	rows, err := model.SumSLAContractWindows(group, modelName, period.StartTs, period.EndTs)
	if err != nil {
		return nil, err
	}
	windows := map[string]map[int64]*slaWindowState{}
	for _, row := range rows {
		if windows[row.ModelName] == nil {
			windows[row.ModelName] = map[int64]*slaWindowState{}
		}
		windows[row.ModelName][row.WindowTs] = &slaWindowState{counts: row.SLAContractCounts}
	}

	result := &SLAContractResult{
		Group:             group,
		Period:            period,
		CommitmentPercent: SLAContractCommitmentPercent,
		MinValidPerWindow: SLAContractMinValidPerWindow,
		Rounding:          slaContractRounding,
		Classes:           SLAContractClasses,
		Aggregator:        SLAContractAggregatorStatus(),
	}

	applied := func(entry SLAContractAppliedExclusion, models map[string]struct{}, failures int64) {
		if failures == 0 {
			return
		}
		for m := range models {
			entry.Models = append(entry.Models, m)
		}
		sort.Strings(entry.Models)
		entry.Failures = failures
		result.Exclusions = append(result.Exclusions, entry)
	}

	for _, w := range opts.Windows {
		if !slaListAllows(w.Groups, group) {
			continue
		}
		models, failures := map[string]struct{}{}, int64(0)
		for m, byWindow := range windows {
			if !slaListAllows(w.Models, m) {
				continue
			}
			for ts, state := range byWindow {
				if !slaWindowInside(ts, w.StartTs, w.EndTs) {
					continue
				}
				if moved := state.moveFailures(slaFailedClasses, w.Kind, -1); moved > 0 {
					models[m] = struct{}{}
					failures += moved
				}
			}
		}
		applied(SLAContractAppliedExclusion{Kind: w.Kind, Start: w.Start, End: w.End, Reason: w.Reason}, models, failures)
	}

	for _, o := range opts.Outages {
		models, failures := map[string]struct{}{}, int64(0)
		if o.Vendor != "" {
			for m, byWindow := range windows {
				if !slaListAllows(o.Models, m) || !strings.EqualFold(ModelTokenVendor(m), o.Vendor) {
					continue
				}
				for ts, state := range byWindow {
					if !slaWindowInside(ts, o.StartTs, o.EndTs) {
						continue
					}
					if moved := state.moveFailures(slaOutageFailedClasses, model.SLAExclusionUpstreamOutage, -1); moved > 0 {
						models[m] = struct{}{}
						failures += moved
					}
				}
			}
		}
		if len(o.ChannelIds) > 0 {
			buckets, err := model.ListSLAContractChannelBuckets(group, modelName, o.ChannelIds, o.StartTs, o.EndTs)
			if err != nil {
				return nil, err
			}
			for _, b := range buckets {
				state := windows[b.ModelName][b.WindowTs]
				if state == nil || !slaListAllows(o.Models, b.ModelName) || !slaWindowInside(b.WindowTs, o.StartTs, o.EndTs) {
					continue
				}
				var onChannel int64
				for _, class := range slaOutageFailedClasses {
					onChannel += *b.Counter(class)
				}
				// Never more than the channel failed, and never a failure a
				// vendor outage above already moved.
				if moved := state.moveFailures(slaOutageFailedClasses, model.SLAExclusionUpstreamOutage, onChannel); moved > 0 {
					models[b.ModelName] = struct{}{}
					failures += moved
				}
			}
		}
		applied(SLAContractAppliedExclusion{Kind: model.SLAExclusionUpstreamOutage, Start: o.Start, End: o.End,
			Vendor: o.Vendor, ChannelIds: o.ChannelIds, Source: o.Source}, models, failures)
	}

	modelNames := make([]string, 0, len(windows))
	for m := range windows {
		modelNames = append(modelNames, m)
	}
	sort.Strings(modelNames)
	commitment := slaRatFromPercent(SLAContractCommitmentPercent)
	minValid := int64(SLAContractMinValidPerWindow)
	for _, m := range modelNames {
		byWindow := windows[m]
		res := SLAContractModelResult{Model: m, Counts: map[string]int64{}, ExcludedFailures: map[string]int64{}}
		sum := new(big.Rat)
		timestamps := make([]int64, 0, len(byWindow))
		for ts := range byWindow {
			timestamps = append(timestamps, ts)
		}
		sort.Slice(timestamps, func(i, j int) bool { return timestamps[i] < timestamps[j] })
		for _, ts := range timestamps {
			state := byWindow[ts]
			// A failure an exclusion excused is still a valid request.
			valid, failed := slaValidOf(state.counts), slaFailedOf(state.counts)
			for _, n := range state.excluded {
				valid += n
			}
			res.Valid += valid
			res.Failed += failed
			for _, class := range model.SLAContractCounterColumns() {
				if n := *state.counts.Counter(class); n != 0 {
					res.Counts[class] += n
				}
			}
			for kind, n := range state.excluded {
				res.ExcludedFailures[kind] += n
			}
			rate := new(big.Rat)
			counted := valid >= minValid
			if counted {
				res.WindowsWithMinValid++
				rate.SetFrac64(failed, valid)
				sum.Add(sum, rate)
			}
			if failed == 0 && len(state.excluded) == 0 {
				continue
			}
			reasons := map[string]int64{}
			for _, class := range slaFailedClasses {
				if n := *state.counts.Counter(class); n > 0 {
					reasons[class] = n
				}
			}
			res.FailureWindows = append(res.FailureWindows, SLAContractWindow{
				Start:            time.Unix(ts, 0).In(period.zone).Format(time.RFC3339),
				StartTs:          ts,
				Valid:            valid,
				Failed:           failed,
				ErrorRatePercent: slaPercentString(rate),
				Counted:          counted,
				Reasons:          reasons,
				ExcludedFailures: state.excluded,
				errorRate:        rate,
			})
		}
		res.SumErrorRates = sum.FloatString(9)
		res.availability = new(big.Rat).Sub(big.NewRat(1, 1), new(big.Rat).Quo(sum, big.NewRat(period.WindowsTotal, 1)))
		res.AvailabilityPercent = slaPercentString(res.availability)
		res.MeetsCommitment = res.availability.Cmp(commitment) >= 0
		if period.WindowsElapsed > 0 {
			res.availabilityToDate = new(big.Rat).Sub(big.NewRat(1, 1), new(big.Rat).Quo(sum, big.NewRat(period.WindowsElapsed, 1)))
			res.AvailabilityToDate = slaPercentString(res.availabilityToDate)
			res.MeetsCommitmentToDate = res.availabilityToDate.Cmp(commitment) >= 0
		}
		result.Models = append(result.Models, res)
	}
	return result, nil
}

// SLAAlertThresholds are the monitoring rules, as exact percentages.
type SLAAlertThresholds struct {
	WarningBelowPercent         string
	CriticalBelowPercent        string
	WindowErrorRateAbovePercent string
}

// DefaultSLAAlertThresholds: a warning while there is still 0.3 points of
// room above the commitment, critical below the commitment itself, and any
// counted window above 5% (one window at 100% costs a month about 0.0116
// points; 5% of one window is noise-level, many of them are not).
func DefaultSLAAlertThresholds() SLAAlertThresholds {
	return SLAAlertThresholds{
		WarningBelowPercent:         "99.8",
		CriticalBelowPercent:        SLAContractCommitmentPercent,
		WindowErrorRateAbovePercent: "5",
	}
}

const slaAlertMaxWindowsListed = 5

// EvaluateSLAContractAlerts turns one group's month into findings, in the
// reconcile alerts' shape. Month-to-date availability is judged over the
// windows that have ended; window findings only for windows starting at or
// after windowsSinceTs, so a daily run reports each window once.
func EvaluateSLAContractAlerts(result *SLAContractResult, thresholds SLAAlertThresholds, windowsSinceTs int64) []ReconcileAlert {
	var alerts []ReconcileAlert
	warning := slaRatFromPercent(thresholds.WarningBelowPercent)
	critical := slaRatFromPercent(thresholds.CriticalBelowPercent)
	windowLimit := slaRatFromPercent(thresholds.WindowErrorRateAbovePercent)
	for _, m := range result.Models {
		subject := result.Group + " / " + m.Model
		if m.availabilityToDate != nil {
			switch {
			case m.availabilityToDate.Cmp(critical) < 0:
				alerts = append(alerts, ReconcileAlert{
					Severity: AlertCritical,
					Kind:     "sla-below-commitment",
					Subject:  subject,
					Detail: fmt.Sprintf("%s availability to date is %s%%, below the %s%% commitment (%d failed of %d valid requests)",
						result.Period.Month, m.AvailabilityToDate, thresholds.CriticalBelowPercent, m.Failed, m.Valid),
					Action: "find the failing windows in GET /api/sla/contract; record any maintenance or published upstream outage that applies, and fix or reroute the failing upstream",
				})
			case m.availabilityToDate.Cmp(warning) < 0:
				alerts = append(alerts, ReconcileAlert{
					Severity: AlertWarning,
					Kind:     "sla-below-warning",
					Subject:  subject,
					Detail: fmt.Sprintf("%s availability to date is %s%%, below the %s%% warning line (commitment %s%%)",
						result.Period.Month, m.AvailabilityToDate, thresholds.WarningBelowPercent, thresholds.CriticalBelowPercent),
					Action: "check the failing windows before the month's margin is used up",
				})
			}
		}
		var breached []SLAContractWindow
		for _, w := range m.FailureWindows {
			if w.Counted && w.StartTs >= windowsSinceTs && w.errorRate.Cmp(windowLimit) > 0 {
				breached = append(breached, w)
			}
		}
		if len(breached) == 0 {
			continue
		}
		sort.SliceStable(breached, func(i, j int) bool { return breached[i].errorRate.Cmp(breached[j].errorRate) > 0 })
		listed := make([]string, 0, slaAlertMaxWindowsListed)
		for _, w := range breached[:min(len(breached), slaAlertMaxWindowsListed)] {
			listed = append(listed, fmt.Sprintf("%s %s%% (%d/%d)", w.Start, w.ErrorRatePercent, w.Failed, w.Valid))
		}
		alerts = append(alerts, ReconcileAlert{
			Severity: AlertWarning,
			Kind:     "sla-window-error-rate",
			Subject:  subject,
			Detail: fmt.Sprintf("%d five-minute windows with at least %d valid requests had an error rate above %s%%; worst: %s",
				len(breached), SLAContractMinValidPerWindow, thresholds.WindowErrorRateAbovePercent, strings.Join(listed, ", ")),
			Action: "look at the upstream health of the channels serving this model at those times",
		})
	}
	sortSLAAlerts(alerts)
	return alerts
}

func sortSLAAlerts(alerts []ReconcileAlert) {
	sort.SliceStable(alerts, func(i, j int) bool {
		return alerts[i].Severity == AlertCritical && alerts[j].Severity != AlertCritical
	})
}

// SLAContractCustomerReport is the month report for the customer. It is
// built only from customer-facing values: the model names the customer
// called, counts, windows and the periods excluded, by reason. It carries no
// channel, upstream, supplier, vendor, host or source of an outage.
type SLAContractCustomerReport struct {
	Period            SLAContractCustomerPeriod    `json:"period"`
	CommitmentPercent string                       `json:"commitment_percent"`
	Method            string                       `json:"method"`
	Rounding          string                       `json:"rounding"`
	Models            []SLAContractCustomerModel   `json:"models"`
	ExcludedPeriods   []SLAContractCustomerExclude `json:"excluded_periods"`
}

type SLAContractCustomerPeriod struct {
	Month            string `json:"month"`
	UTCOffsetMinutes int    `json:"utc_offset_minutes"`
	Start            string `json:"start"`
	End              string `json:"end"`
	Complete         bool   `json:"complete"`
}

type SLAContractCustomerModel struct {
	Model               string                      `json:"model"`
	ValidRequests       int64                       `json:"valid_requests"`
	FailedRequests      int64                       `json:"failed_requests"`
	WindowsInPeriod     int64                       `json:"windows_in_period"`
	WindowsCounted      int64                       `json:"windows_with_at_least_5_valid_requests"`
	SumErrorRates       string                      `json:"sum_of_window_error_rates"`
	AvailabilityPercent string                      `json:"availability_percent"`
	MeetsCommitment     bool                        `json:"meets_commitment"`
	FailureWindows      []SLAContractCustomerWindow `json:"failure_windows"`
}

type SLAContractCustomerWindow struct {
	Start            string `json:"start"`
	End              string `json:"end"`
	ValidRequests    int64  `json:"valid_requests"`
	FailedRequests   int64  `json:"failed_requests"`
	ErrorRatePercent string `json:"error_rate_percent"`
	Counted          bool   `json:"counted"`
}

type SLAContractCustomerExclude struct {
	Start  string `json:"start"`
	End    string `json:"end"`
	Reason string `json:"reason"`
}

var slaCustomerExclusionReasons = map[string]string{
	model.SLAExclusionMaintenance:    "planned_maintenance",
	model.SLAExclusionCustomerAttack: "customer_application_attacked",
	model.SLAExclusionBurst:          "burst_traffic",
	model.SLAExclusionUpstreamOutage: "published_global_provider_outage",
}

const slaContractMethod = "Per model, per five-minute window: error rate = failed / valid requests, deemed 0 when the window has fewer than 5 valid requests. " +
	"Availability = 1 - (sum of window error rates) / (12 x 24 x days in the month). " +
	"Valid requests exclude failed authentication, arrears, incorrect parameters (4XX) and content filtering; " +
	"failed requests are 5xx answers and requests that could not reach inference because of a platform failure, " +
	"excluding the periods listed. A request whose caller closed the connection before an answer is counted as neither."

// BuildSLAContractCustomerReport renders the customer's view of a result.
func BuildSLAContractCustomerReport(result *SLAContractResult) SLAContractCustomerReport {
	report := SLAContractCustomerReport{
		Period: SLAContractCustomerPeriod{
			Month: result.Period.Month, UTCOffsetMinutes: result.Period.UTCOffsetMinutes,
			Start: result.Period.Start, End: result.Period.End, Complete: result.Period.Complete,
		},
		CommitmentPercent: result.CommitmentPercent,
		Method:            slaContractMethod,
		Rounding:          slaContractRounding,
		Models:            []SLAContractCustomerModel{},
		ExcludedPeriods:   []SLAContractCustomerExclude{},
	}
	for _, m := range result.Models {
		cm := SLAContractCustomerModel{
			Model:               m.Model,
			ValidRequests:       m.Valid,
			FailedRequests:      m.Failed,
			WindowsInPeriod:     result.Period.WindowsTotal,
			WindowsCounted:      m.WindowsWithMinValid,
			SumErrorRates:       m.SumErrorRates,
			AvailabilityPercent: m.AvailabilityPercent,
			MeetsCommitment:     m.MeetsCommitment,
			FailureWindows:      []SLAContractCustomerWindow{},
		}
		for _, w := range m.FailureWindows {
			if w.Failed == 0 {
				continue
			}
			start, _ := time.Parse(time.RFC3339, w.Start)
			cm.FailureWindows = append(cm.FailureWindows, SLAContractCustomerWindow{
				Start:            w.Start,
				End:              start.Add(model.SLAContractWindowSeconds * time.Second).Format(time.RFC3339),
				ValidRequests:    w.Valid,
				FailedRequests:   w.Failed,
				ErrorRatePercent: w.ErrorRatePercent,
				Counted:          w.Counted,
			})
		}
		report.Models = append(report.Models, cm)
	}
	for _, e := range result.Exclusions {
		report.ExcludedPeriods = append(report.ExcludedPeriods, SLAContractCustomerExclude{
			Start: e.Start, End: e.End, Reason: slaCustomerExclusionReasons[e.Kind],
		})
	}
	return report
}

// SLAContractCustomerReportCSV renders the report as one CSV: a "model" row
// per model, then a "window" row per failure window.
func SLAContractCustomerReportCSV(report SLAContractCustomerReport) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	records := [][]string{{
		"record", "month", "utc_offset_minutes", "model", "window_start", "window_end",
		"valid_requests", "failed_requests", "error_rate_percent", "counted",
		"windows_in_period", "windows_with_at_least_5_valid_requests", "sum_of_window_error_rates",
		"availability_percent", "commitment_percent", "meets_commitment", "period_complete",
	}}
	month, offset := report.Period.Month, strconv.Itoa(report.Period.UTCOffsetMinutes)
	complete := strconv.FormatBool(report.Period.Complete)
	for _, m := range report.Models {
		records = append(records, []string{
			"model", month, offset, m.Model, "", "",
			strconv.FormatInt(m.ValidRequests, 10), strconv.FormatInt(m.FailedRequests, 10), "", "",
			strconv.FormatInt(m.WindowsInPeriod, 10), strconv.FormatInt(m.WindowsCounted, 10), m.SumErrorRates,
			m.AvailabilityPercent, report.CommitmentPercent, strconv.FormatBool(m.MeetsCommitment), complete,
		})
	}
	for _, m := range report.Models {
		for _, win := range m.FailureWindows {
			records = append(records, []string{
				"window", month, offset, m.Model, win.Start, win.End,
				strconv.FormatInt(win.ValidRequests, 10), strconv.FormatInt(win.FailedRequests, 10),
				win.ErrorRatePercent, strconv.FormatBool(win.Counted),
				"", "", "", "", "", "", complete,
			})
		}
	}
	for _, e := range report.ExcludedPeriods {
		records = append(records, []string{
			"excluded_period", month, offset, "", e.Start, e.End, "", "", "", "", "", "", "", "", "", "", e.Reason,
		})
	}
	if err := w.WriteAll(records); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// SLAContractOverviewRow is one group x model of the month so far.
type SLAContractOverviewRow struct {
	Group               string `json:"group"`
	Model               string `json:"model"`
	Valid               int64  `json:"valid"`
	Failed              int64  `json:"failed"`
	WindowsWithMinValid int64  `json:"windows_with_min_valid"`
	FailureWindows      int    `json:"failure_windows"`
	AvailabilityToDate  string `json:"availability_to_date_percent"`
	Level               string `json:"level"`
}

// SLAUnattributedWindow is one five-minute window of platform refusals that
// no customer can be named for (sent before the key was read, or folded into
// the refusal counter's overflow). Counted for the operator, never for a
// customer.
type SLAUnattributedWindow struct {
	Start    string           `json:"start"`
	StartTs  int64            `json:"start_ts"`
	Refusals int64            `json:"refusals"`
	Reasons  map[string]int64 `json:"reasons"`
}

type SLAContractOverview struct {
	Period     SLAContractPeriod        `json:"period"`
	Thresholds map[string]string        `json:"thresholds"`
	Rows       []SLAContractOverviewRow `json:"rows"`
	// Platform refusals with no customer, per window, and their sum.
	Unattributed         []SLAUnattributedWindow    `json:"unattributed_platform_refusals"`
	UnattributedRefusals int64                      `json:"unattributed_platform_refusals_total"`
	Aggregator           SLAContractAggregatorState `json:"aggregator"`
}

// SLAContractMonth computes every group with traffic in the month.
func SLAContractMonth(month string, opts SLAContractOptions, now time.Time) (SLAContractPeriod, []*SLAContractResult, error) {
	period, err := SLAContractMonthPeriod(month, opts.UTCOffsetMinutes, now)
	if err != nil {
		return period, nil, err
	}
	groups, err := model.ListSLAContractGroups(period.StartTs, period.EndTs)
	if err != nil {
		return period, nil, err
	}
	results := make([]*SLAContractResult, 0, len(groups))
	for _, group := range groups {
		result, err := ComputeSLAContract(group, period.Month, "", opts, now)
		if err != nil {
			return period, nil, err
		}
		results = append(results, result)
	}
	return period, results, nil
}

// BuildSLAContractOverview is the root page's table: every group x model of
// the month, to date, with its alert level.
func BuildSLAContractOverview(month string, now time.Time) (*SLAContractOverview, error) {
	opts, err := LoadSLAContractOptions()
	if err != nil {
		return nil, err
	}
	period, results, err := SLAContractMonth(month, opts, now)
	if err != nil {
		return nil, err
	}
	thresholds := DefaultSLAAlertThresholds()
	warning := slaRatFromPercent(thresholds.WarningBelowPercent)
	critical := slaRatFromPercent(thresholds.CriticalBelowPercent)
	overview := &SLAContractOverview{
		Period: period,
		Thresholds: map[string]string{
			"warning_below_percent":           thresholds.WarningBelowPercent,
			"critical_below_percent":          thresholds.CriticalBelowPercent,
			"window_error_rate_above_percent": thresholds.WindowErrorRateAbovePercent,
		},
		Rows:       []SLAContractOverviewRow{},
		Aggregator: SLAContractAggregatorStatus(),
	}
	unattributed, err := model.SumSLAContractWindows("", "", period.StartTs, period.EndTs)
	if err != nil {
		return nil, err
	}
	overview.Unattributed = []SLAUnattributedWindow{}
	for _, w := range unattributed {
		refusals := slaFailedOf(w.SLAContractCounts)
		if refusals == 0 {
			continue
		}
		reasons := map[string]int64{}
		for _, class := range slaFailedClasses {
			if n := *w.Counter(class); n > 0 {
				reasons[class] = n
			}
		}
		overview.Unattributed = append(overview.Unattributed, SLAUnattributedWindow{
			Start:    time.Unix(w.WindowTs, 0).In(period.zone).Format(time.RFC3339),
			StartTs:  w.WindowTs,
			Refusals: refusals,
			Reasons:  reasons,
		})
		overview.UnattributedRefusals += refusals
	}
	for _, result := range results {
		for _, m := range result.Models {
			if m.Valid == 0 {
				continue
			}
			level := "ok"
			if m.availabilityToDate != nil {
				switch {
				case m.availabilityToDate.Cmp(critical) < 0:
					level = string(AlertCritical)
				case m.availabilityToDate.Cmp(warning) < 0:
					level = string(AlertWarning)
				}
			}
			overview.Rows = append(overview.Rows, SLAContractOverviewRow{
				Group: result.Group, Model: m.Model, Valid: m.Valid, Failed: m.Failed,
				WindowsWithMinValid: m.WindowsWithMinValid, FailureWindows: len(m.FailureWindows),
				AvailabilityToDate: m.AvailabilityToDate, Level: level,
			})
		}
	}
	return overview, nil
}
