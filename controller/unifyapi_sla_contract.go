/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// UNIFYAPI-FORK: the contract SLA (a customer contract's Appendix 2), under
// RootAuth. The operator's view names failure classes and channel-scoped
// outages; the customer report is built from customer-facing values only.
// Everything reads sla_contract_buckets, never `logs`.

func slaContractOptionsFor(c *gin.Context) (service.SLAContractOptions, bool) {
	opts, err := service.LoadSLAContractOptions()
	if err != nil {
		common.ApiErrorMsg(c, "a contract SLA option does not parse: "+err.Error())
		return opts, false
	}
	if raw := c.Query("utc_offset_minutes"); raw != "" {
		offset, err := model.ParseSLAContractUTCOffset(raw)
		if err != nil {
			common.ApiErrorMsg(c, err.Error())
			return opts, false
		}
		opts.UTCOffsetMinutes = offset
	}
	return opts, true
}

func computeSLAContractFor(c *gin.Context) (*service.SLAContractResult, bool) {
	opts, ok := slaContractOptionsFor(c)
	if !ok {
		return nil, false
	}
	result, err := service.ComputeSLAContract(c.Query("group"), c.Query("month"), c.Query("model"), opts, time.Now())
	if err != nil {
		common.ApiErrorMsg(c, err.Error())
		return nil, false
	}
	return result, true
}

// GetSLAContract: GET /api/sla/contract?group=&month=YYYY-MM[&model=][&utc_offset_minutes=]
func GetSLAContract(c *gin.Context) {
	result, ok := computeSLAContractFor(c)
	if !ok {
		return
	}
	common.ApiSuccess(c, result)
}

// GetSLAContractReport: GET /api/sla/contract/report?group=&month=[&model=][&format=json|csv]
// The month report to send to the customer.
func GetSLAContractReport(c *gin.Context) {
	format := strings.ToLower(c.DefaultQuery("format", "json"))
	if format != "json" && format != "csv" {
		common.ApiErrorMsg(c, "format must be json or csv")
		return
	}
	result, ok := computeSLAContractFor(c)
	if !ok {
		return
	}
	report := service.BuildSLAContractCustomerReport(result)
	if format == "json" {
		common.ApiSuccess(c, report)
		return
	}
	body, err := service.SLAContractCustomerReportCSV(report)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="sla-%s.csv"`, report.Period.Month))
	c.Data(http.StatusOK, "text/csv; charset=utf-8", body)
}

// GetSLAContractOverview: GET /api/sla/contract/overview[?month=]
// Every group x model of the month so far, for the root page.
func GetSLAContractOverview(c *gin.Context) {
	overview, err := service.BuildSLAContractOverview(c.Query("month"), time.Now())
	if err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}
	common.ApiSuccess(c, overview)
}

// slaContractMonitorHandler is the daily check: month-to-date availability of
// every group x model with traffic, and the windows of the last day over the
// window error-rate line. Findings have the reconcile alerts' shape and go
// where those go: one warning log line each (logger.LogWarn, "SLA <severity>
// [...]") and the task row's result.
type slaContractMonitorHandler struct{}

const slaContractMonitorMaxLagSeconds = 3600

func (slaContractMonitorHandler) Type() string { return model.SystemTaskTypeSLAContractMonitor }

// Enabled defaults to on: it reads the rollup only.
func (slaContractMonitorHandler) Enabled() bool {
	common.OptionMapRWMutex.RLock()
	value, ok := common.OptionMap[model.SLAContractMonitorEnabledOptionKey]
	common.OptionMapRWMutex.RUnlock()
	return !ok || value == "" || value == "true"
}

func (slaContractMonitorHandler) Interval() time.Duration { return 24 * time.Hour }

func (slaContractMonitorHandler) NewPayload() any { return nil }

type slaContractMonitorResult struct {
	Months         []string                 `json:"months"`
	Groups         int                      `json:"groups"`
	CriticalAlerts int                      `json:"critical_alerts"`
	WarningAlerts  int                      `json:"warning_alerts"`
	Alerts         []service.ReconcileAlert `json:"alerts"`
}

func (h slaContractMonitorHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	result, err := RunSLAContractMonitor(ctx, time.Now())
	if err != nil {
		logger.LogError(ctx, "sla contract monitor failed: "+err.Error())
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, result, err)
		return
	}
	finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusSucceeded, result, nil)
}

// RunSLAContractMonitor evaluates the current month, and on the first day of
// a month the month that has just ended as well, so its final figure is
// checked once.
func RunSLAContractMonitor(ctx context.Context, now time.Time) (*slaContractMonitorResult, error) {
	opts, err := service.LoadSLAContractOptions()
	if err != nil {
		return nil, err
	}
	current, err := service.SLAContractMonthPeriod("", opts.UTCOffsetMinutes, now)
	if err != nil {
		return nil, err
	}
	months := []string{current.Month}
	yesterday := now.Add(-24 * time.Hour)
	if previous, err := service.SLAContractMonthPeriod("", opts.UTCOffsetMinutes, yesterday); err == nil && previous.Month != current.Month {
		months = append([]string{previous.Month}, months...)
	}
	out := &slaContractMonitorResult{Months: months, Alerts: []service.ReconcileAlert{}}
	thresholds := service.DefaultSLAAlertThresholds()
	for _, month := range months {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		_, results, err := service.SLAContractMonth(month, opts, now)
		if err != nil {
			return out, err
		}
		out.Groups += len(results)
		for _, result := range results {
			out.Alerts = append(out.Alerts, service.EvaluateSLAContractAlerts(result, thresholds, yesterday.Unix())...)
		}
	}
	// Figures from a rollup that has stopped are too good: say so.
	if state := service.SLAContractAggregatorStatus(); state.Running && now.Unix()-state.DataThroughTs > slaContractMonitorMaxLagSeconds {
		out.Alerts = append(out.Alerts, service.ReconcileAlert{
			Severity: service.AlertWarning,
			Kind:     "sla-rollup-behind",
			Subject:  "(all groups)",
			Detail: fmt.Sprintf("the contract SLA rollup holds log rows only up to %s (last error: %q), so the figures above miss what came after",
				time.Unix(state.DataThroughTs, 0).UTC().Format(time.RFC3339), state.LastError),
			Action: "check the [sla-contract] lines in the system log; the aggregator skips ticks while host CPU is at 70% or more",
		})
	}
	out.CriticalAlerts, out.WarningAlerts = service.CountBySeverity(out.Alerts)
	for _, alert := range out.Alerts {
		logger.LogWarn(ctx, fmt.Sprintf("SLA %s [%s] %s: %s -- %s",
			alert.Severity, alert.Subject, alert.Kind, alert.Detail, alert.Action))
	}
	logger.LogInfo(ctx, fmt.Sprintf("sla contract monitor %v: %d groups, %d critical, %d warning",
		months, out.Groups, out.CriticalAlerts, out.WarningAlerts))
	return out, nil
}
