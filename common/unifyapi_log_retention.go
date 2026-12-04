/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package common

import (
	"fmt"
	"strconv"
	"strings"
)

// UNIFYAPI-FORK: how long `logs` rows are kept. See
// controller/unifyapi_log_retention_task.go.

// LogRetentionDaysOptionKey is the options row. 0 keeps rows forever, which
// is the default, so nothing is deleted until an operator sets it.
const LogRetentionDaysOptionKey = "LogRetentionDays"

// LogRetentionMinDays is the shortest retention that can be set. The usage
// log is what statements, disputes and the SLA report are built from; a
// typo of 3 for 300 would delete the month being invoiced.
const LogRetentionMinDays = 30

var LogRetentionDays = 0

// ParseLogRetentionDays accepts 0 (off) or a whole number of days of at
// least LogRetentionMinDays.
func ParseLogRetentionDays(value string) (int, error) {
	days, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("%s must be a whole number of days, got %q", LogRetentionDaysOptionKey, value)
	}
	if days != 0 && days < LogRetentionMinDays {
		return 0, fmt.Errorf("%s must be 0 (keep forever) or at least %d days, got %d", LogRetentionDaysOptionKey, LogRetentionMinDays, days)
	}
	return days, nil
}
