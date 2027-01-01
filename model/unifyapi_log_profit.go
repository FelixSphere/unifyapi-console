/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package model

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// UNIFYAPI-FORK: other.admin_info.profit (service/unifyapi_log_profit.go)
// carries the upstream cost of a request. formatUserLogs already drops all of
// admin_info for customers; an admin who is not root sees the rest of
// admin_info but not this, for the same reason /api/channel/margins is
// RootAuth: upstream cost must not reach other admins.
func StripLogProfit(logs []*Log) {
	for _, l := range logs {
		if l == nil || l.Other == "" {
			continue
		}
		other, err := common.StrToMap(l.Other)
		if err != nil || other == nil {
			continue
		}
		adminInfo, ok := other["admin_info"].(map[string]interface{})
		if !ok {
			continue
		}
		if _, has := adminInfo["profit"]; !has {
			continue
		}
		delete(adminInfo, "profit")
		l.Other = common.MapToJsonStr(other)
	}
}

// MarkInternalLogProfit restates the profit of our own accounts' requests for
// the root log view: what they were charged is our own money, so the request
// earned nothing and cost what the supplier charges. Applied when a log is
// read, never when it is written, so it also holds for older rows and follows
// a later change to the account list. cost_quota and charged_quota stay as
// recorded.
func MarkInternalLogProfit(logs []*Log) {
	for _, l := range logs {
		if l == nil || l.Other == "" || !operation_setting.IsInternalUser(l.UserId) {
			continue
		}
		other, err := common.StrToMap(l.Other)
		if err != nil || other == nil {
			continue
		}
		adminInfo, ok := other["admin_info"].(map[string]interface{})
		if !ok {
			continue
		}
		profit, ok := adminInfo["profit"].(map[string]interface{})
		if !ok {
			continue
		}
		cost, ok := profit["cost_quota"].(float64)
		if !ok {
			continue
		}
		profit["internal"] = true
		// Subtracted rather than negated: a free request must not read "-0".
		profit["profit_quota"] = 0 - cost
		l.Other = common.MapToJsonStr(other)
	}
}
