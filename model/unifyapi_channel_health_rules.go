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
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// UNIFYAPI-FORK: the alert rules of the Upstream health page, an options row.
// Lives in model so the option save path can refuse a bad value.

// UpstreamHealthAlertRulesOptionKey is the options row an operator edits to
// change the alert rules. Missing fields keep their defaults.
const UpstreamHealthAlertRulesOptionKey = "UpstreamHealthAlertRules"

type UpstreamHealthAlertRules struct {
	ErrorRate struct {
		Enabled          bool    `json:"enabled"`
		ThresholdPercent float64 `json:"threshold_percent"`
		MinRequests      int64   `json:"min_requests"`
		WindowMinutes    int     `json:"window_minutes"`
	} `json:"error_rate"`
	SlowTtfb struct {
		Enabled       bool  `json:"enabled"`
		P95Ms         int64 `json:"p95_ms"`
		MinRequests   int64 `json:"min_requests"`
		WindowMinutes int   `json:"window_minutes"`
	} `json:"slow_ttfb"`
	NoSuccess struct {
		Enabled         bool  `json:"enabled"`
		WindowMinutes   int   `json:"window_minutes"`
		LookbackMinutes int   `json:"lookback_minutes"`
		MinRequests     int64 `json:"min_requests"`
	} `json:"no_success"`
	AutoDisabled struct {
		Enabled bool `json:"enabled"`
	} `json:"auto_disabled"`
}

func DefaultUpstreamHealthAlertRules() UpstreamHealthAlertRules {
	var r UpstreamHealthAlertRules
	r.ErrorRate.Enabled = true
	r.ErrorRate.ThresholdPercent = 20
	r.ErrorRate.MinRequests = 20
	r.ErrorRate.WindowMinutes = 5
	r.SlowTtfb.Enabled = true
	r.SlowTtfb.P95Ms = 30000
	r.SlowTtfb.MinRequests = 20
	r.SlowTtfb.WindowMinutes = 10
	r.NoSuccess.Enabled = true
	r.NoSuccess.WindowMinutes = 10
	r.NoSuccess.LookbackMinutes = 60
	r.NoSuccess.MinRequests = 1
	r.AutoDisabled.Enabled = true
	return r
}

// ParseUpstreamHealthAlertRules overlays raw on the defaults and checks the
// result. An empty raw value is the defaults.
func ParseUpstreamHealthAlertRules(raw string) (UpstreamHealthAlertRules, error) {
	rules := DefaultUpstreamHealthAlertRules()
	if strings.TrimSpace(raw) == "" {
		return rules, nil
	}
	if err := common.UnmarshalJsonStr(raw, &rules); err != nil {
		return DefaultUpstreamHealthAlertRules(), fmt.Errorf("%s is not valid JSON: %w", UpstreamHealthAlertRulesOptionKey, err)
	}
	windowOK := func(m int) bool { return m >= 1 && m <= 1440 }
	switch {
	case rules.ErrorRate.ThresholdPercent <= 0 || rules.ErrorRate.ThresholdPercent > 100:
		return DefaultUpstreamHealthAlertRules(), errors.New("error_rate.threshold_percent must be in (0, 100]")
	case rules.SlowTtfb.P95Ms <= 0:
		return DefaultUpstreamHealthAlertRules(), errors.New("slow_ttfb.p95_ms must be positive")
	case rules.ErrorRate.MinRequests < 0 || rules.SlowTtfb.MinRequests < 0 || rules.NoSuccess.MinRequests < 0:
		return DefaultUpstreamHealthAlertRules(), errors.New("min_requests must not be negative")
	case !windowOK(rules.ErrorRate.WindowMinutes) || !windowOK(rules.SlowTtfb.WindowMinutes) ||
		!windowOK(rules.NoSuccess.WindowMinutes) || !windowOK(rules.NoSuccess.LookbackMinutes):
		return DefaultUpstreamHealthAlertRules(), errors.New("window_minutes and lookback_minutes must be between 1 and 1440")
	case rules.NoSuccess.LookbackMinutes <= rules.NoSuccess.WindowMinutes:
		return DefaultUpstreamHealthAlertRules(), errors.New("no_success.lookback_minutes must be longer than no_success.window_minutes")
	}
	return rules, nil
}
