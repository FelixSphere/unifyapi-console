/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package operation_setting

import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
)

// UNIFYAPI-FORK: the accounts that are ours. What they use is a cost to us and
// never revenue, so the profit report and the usage log's Profit column count
// it on the cost side only. Reporting only: billing, routing and the wallet of
// these accounts are untouched.

// InternalUserIdsOptionKey holds comma-separated user ids. Empty means every
// account is a customer.
const InternalUserIdsOptionKey = "InternalUserIds"

// internalUserIds is replaced whole and never modified in place, so readers
// need no lock. Nil until the option is first loaded.
var internalUserIds atomic.Pointer[map[int]struct{}]

// ParseInternalUserIds reads the option value. Anything that is not a positive
// id is refused rather than skipped: a mistyped id would quietly leave our own
// usage counted as profit.
func ParseInternalUserIds(value string) (map[int]struct{}, error) {
	ids := map[int]struct{}{}
	if strings.TrimSpace(value) == "" {
		return ids, nil
	}
	for _, part := range strings.Split(value, ",") {
		id, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("%s must be comma-separated positive user ids, got %q",
				InternalUserIdsOptionKey, strings.TrimSpace(part))
		}
		ids[id] = struct{}{}
	}
	return ids, nil
}

// UpdateInternalUserIds replaces the set. An unreadable value leaves the
// loaded set as it was.
func UpdateInternalUserIds(value string) error {
	ids, err := ParseInternalUserIds(value)
	if err != nil {
		return err
	}
	internalUserIds.Store(&ids)
	return nil
}

// IsInternalUser reports whether a user id is one of our own accounts.
func IsInternalUser(id int) bool {
	ids := internalUserIds.Load()
	if ids == nil {
		return false
	}
	_, ok := (*ids)[id]
	return ok
}
