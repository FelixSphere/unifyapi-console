/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package model

import "github.com/QuantumNous/new-api/common"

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
