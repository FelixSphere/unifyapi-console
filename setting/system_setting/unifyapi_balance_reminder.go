/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package system_setting

import (
	"strings"

	"github.com/QuantumNous/new-api/setting/config"
)

// UNIFYAPI-FORK: the daily low-balance reminder to large customers
// (service/unifyapi_balance_reminder.go). Stored as balance_reminder.<field>.
type BalanceReminderSettings struct {
	Enabled bool `json:"enabled"`
	// Percent of the balance right after the last top-up at which reminders start.
	Percent int `json:"percent"`
	// Groups is a comma-separated list of the User Groups that get reminders.
	Groups string `json:"groups"`
}

var defaultBalanceReminderSettings = BalanceReminderSettings{Percent: 25}

func init() {
	config.GlobalConfig.Register("balance_reminder", &defaultBalanceReminderSettings)
}

func GetBalanceReminderSettings() *BalanceReminderSettings {
	return &defaultBalanceReminderSettings
}

func (s *BalanceReminderSettings) GroupList() []string {
	var out []string
	for _, g := range strings.Split(s.Groups, ",") {
		if g = strings.TrimSpace(g); g != "" {
			out = append(out, g)
		}
	}
	return out
}
