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

// LogRetentionMaxDays is the longest retention that can be set. It is not a
// policy: past 106,751 days a time.Duration overflows, and a cutoff computed
// from one lands in the future, where "older than the cutoff" is every row.
// Ten years is far beyond any real setting and far below that.
const LogRetentionMaxDays = 3650

var LogRetentionDays = 0

// ParseLogRetentionDays accepts 0 (off) or a whole number of days from
// LogRetentionMinDays to LogRetentionMaxDays.
func ParseLogRetentionDays(value string) (int, error) {
	days, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("%s must be a whole number of days, got %q", LogRetentionDaysOptionKey, value)
	}
	if days != 0 && days < LogRetentionMinDays {
		return 0, fmt.Errorf("%s must be 0 (keep forever) or at least %d days, got %d", LogRetentionDaysOptionKey, LogRetentionMinDays, days)
	}
	if days > LogRetentionMaxDays {
		return 0, fmt.Errorf("%s must be at most %d days, got %d (use 0 to keep rows forever)", LogRetentionDaysOptionKey, LogRetentionMaxDays, days)
	}
	return days, nil
}

// LogRetentionCutoff is the timestamp before which a row has expired, or an
// error if days is not a retention that may delete anything.
//
// Plain integer seconds, not time.Duration, so no value of days can wrap. The
// result is checked again rather than trusted: it must lie at least
// LogRetentionMinDays in the past, because a cutoff any later than that is a
// bug somewhere and the cost of acting on it is the usage log.
func LogRetentionCutoff(nowUnix int64, days int) (int64, error) {
	if days < LogRetentionMinDays || days > LogRetentionMaxDays {
		return 0, fmt.Errorf("log retention of %d days is outside %d..%d; nothing is deleted", days, LogRetentionMinDays, LogRetentionMaxDays)
	}
	cutoff := nowUnix - int64(days)*86400
	if cutoff <= 0 || cutoff > nowUnix-int64(LogRetentionMinDays)*86400 {
		return 0, fmt.Errorf("log retention cutoff %d is not at least %d days before now (%d); nothing is deleted", cutoff, LogRetentionMinDays, nowUnix)
	}
	return cutoff, nil
}
