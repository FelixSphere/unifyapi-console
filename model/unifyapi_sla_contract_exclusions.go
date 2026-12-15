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
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// UNIFYAPI-FORK: the contract SLA's exclusions that no log row can show, kept
// by the operator as options rows (see BRANDING.md, "Contract SLA").
//
// SLAContractExclusionWindowsOptionKey: time windows whose failed requests do
// not count as failed. kind says which clause of the contract's Appendix 2
// excludes them: "maintenance" (reasonable platform upgrades, changes or
// downtime), "customer_attack" (the customer's application was attacked or
// hacked), "burst" (burst traffic). Optional groups and models narrow it.
//
// SLAContractUpstreamOutagesOptionKey: published global outages of an
// upstream provider (main contract 3.3). vendor is a model vendor id as
// service.ModelTokenVendor returns it ("anthropic", "openai", ...); the outage
// then excludes that vendor's models' upstream 5xx, unusable answers and broken
// streams (never a refusal of our account, "no channel" or a failure of our
// own). channel_ids, for a supplier's outage, excludes the same failures when
// they ended on those channels.
// source is the status-page URL kept as evidence; it is never shown to a
// customer.
//
// A span is applied in whole five-minute windows: only a window that lies
// entirely inside [start, end) has its failures excluded. The contract
// measures in five-minute units and a partly covered window cannot be split,
// so it keeps its failures; enter times on the five-minute grid.
const (
	SLAContractExclusionWindowsOptionKey = "SLAContractExclusionWindows"
	SLAContractUpstreamOutagesOptionKey  = "SLAContractUpstreamOutages"
	SLAContractUTCOffsetOptionKey        = "SLAContractUTCOffsetMinutes"
	SLAContractMonitorEnabledOptionKey   = "SLAContractMonitorEnabled"
)

const (
	SLAExclusionMaintenance    = "maintenance"
	SLAExclusionCustomerAttack = "customer_attack"
	SLAExclusionBurst          = "burst"
	SLAExclusionUpstreamOutage = "upstream_outage"
)

const (
	slaExclusionMaxEntries = 500
	slaExclusionMaxSpan    = 31 * 24 * time.Hour
	// UTC+8 (Malaysia, contract jurisdiction), the zone of the one contract
	// this was built for. An operator with another contract changes the
	// option, not the code.
	SLAContractDefaultUTCOffsetMinutes = 480
)

type SLAExclusionWindow struct {
	Start  string   `json:"start"`
	End    string   `json:"end"`
	Kind   string   `json:"kind,omitempty"`
	Reason string   `json:"reason,omitempty"`
	Groups []string `json:"groups,omitempty"`
	Models []string `json:"models,omitempty"`

	StartTs int64 `json:"-"`
	EndTs   int64 `json:"-"`
}

type SLAUpstreamOutage struct {
	Vendor     string   `json:"vendor,omitempty"`
	ChannelIds []int    `json:"channel_ids,omitempty"`
	Models     []string `json:"models,omitempty"`
	Start      string   `json:"start"`
	End        string   `json:"end"`
	Source     string   `json:"source,omitempty"`

	StartTs int64 `json:"-"`
	EndTs   int64 `json:"-"`
}

func parseSLAExclusionSpan(index int, start string, end string) (int64, int64, error) {
	from, err := time.Parse(time.RFC3339, strings.TrimSpace(start))
	if err != nil {
		return 0, 0, fmt.Errorf("entry %d: start must be RFC 3339, e.g. 2026-12-03T02:00:00+08:00", index)
	}
	to, err := time.Parse(time.RFC3339, strings.TrimSpace(end))
	if err != nil {
		return 0, 0, fmt.Errorf("entry %d: end must be RFC 3339, e.g. 2026-12-03T02:30:00+08:00", index)
	}
	if !to.After(from) {
		return 0, 0, fmt.Errorf("entry %d: end must be after start", index)
	}
	if to.Sub(from) > slaExclusionMaxSpan {
		return 0, 0, fmt.Errorf("entry %d: a window may span at most 31 days", index)
	}
	return from.Unix(), to.Unix(), nil
}

// ParseSLAExclusionWindows reads the option value; "" is no windows.
func ParseSLAExclusionWindows(raw string) ([]SLAExclusionWindow, error) {
	var windows []SLAExclusionWindow
	if strings.TrimSpace(raw) == "" {
		return windows, nil
	}
	if err := common.UnmarshalJsonStr(raw, &windows); err != nil {
		return nil, fmt.Errorf("%s must be a JSON array: %v", SLAContractExclusionWindowsOptionKey, err)
	}
	if len(windows) > slaExclusionMaxEntries {
		return nil, fmt.Errorf("%s holds at most %d entries", SLAContractExclusionWindowsOptionKey, slaExclusionMaxEntries)
	}
	for i := range windows {
		w := &windows[i]
		if w.Kind == "" {
			w.Kind = SLAExclusionMaintenance
		}
		switch w.Kind {
		case SLAExclusionMaintenance, SLAExclusionCustomerAttack, SLAExclusionBurst:
		default:
			return nil, fmt.Errorf("entry %d: kind must be maintenance, customer_attack or burst", i)
		}
		from, to, err := parseSLAExclusionSpan(i, w.Start, w.End)
		if err != nil {
			return nil, err
		}
		w.StartTs, w.EndTs = from, to
	}
	return windows, nil
}

// ParseSLAUpstreamOutages reads the option value; "" is no outages.
func ParseSLAUpstreamOutages(raw string) ([]SLAUpstreamOutage, error) {
	var outages []SLAUpstreamOutage
	if strings.TrimSpace(raw) == "" {
		return outages, nil
	}
	if err := common.UnmarshalJsonStr(raw, &outages); err != nil {
		return nil, fmt.Errorf("%s must be a JSON array: %v", SLAContractUpstreamOutagesOptionKey, err)
	}
	if len(outages) > slaExclusionMaxEntries {
		return nil, fmt.Errorf("%s holds at most %d entries", SLAContractUpstreamOutagesOptionKey, slaExclusionMaxEntries)
	}
	for i := range outages {
		o := &outages[i]
		o.Vendor = strings.ToLower(strings.TrimSpace(o.Vendor))
		if o.Vendor == "" && len(o.ChannelIds) == 0 {
			return nil, fmt.Errorf("entry %d: name the vendor, the channel_ids, or both", i)
		}
		if strings.TrimSpace(o.Source) == "" {
			return nil, fmt.Errorf("entry %d: source (the status page that published the outage) is required", i)
		}
		from, to, err := parseSLAExclusionSpan(i, o.Start, o.End)
		if err != nil {
			return nil, err
		}
		o.StartTs, o.EndTs = from, to
	}
	return outages, nil
}

// ParseSLAContractUTCOffset reads the offset of the contract's calendar from
// UTC in minutes; "" is the default. It must be on the five-minute grid so a
// month starts on a window boundary.
func ParseSLAContractUTCOffset(raw string) (int, error) {
	if strings.TrimSpace(raw) == "" {
		return SLAContractDefaultUTCOffsetMinutes, nil
	}
	offset, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || offset < -720 || offset > 840 || offset%5 != 0 {
		return 0, fmt.Errorf("%s must be minutes from UTC between -720 and 840, a multiple of 5", SLAContractUTCOffsetOptionKey)
	}
	return offset, nil
}

// ValidateSLAContractOption checks a contract SLA option before it is saved.
// handled is false for any other key.
func ValidateSLAContractOption(key string, value string) (handled bool, err error) {
	switch key {
	case SLAContractExclusionWindowsOptionKey:
		_, err = ParseSLAExclusionWindows(value)
	case SLAContractUpstreamOutagesOptionKey:
		_, err = ParseSLAUpstreamOutages(value)
	case SLAContractUTCOffsetOptionKey:
		_, err = ParseSLAContractUTCOffset(value)
	case SLAContractMonitorEnabledOptionKey:
		if value != "true" && value != "false" {
			err = fmt.Errorf("%s must be true or false", key)
		}
	default:
		return false, nil
	}
	return true, err
}
