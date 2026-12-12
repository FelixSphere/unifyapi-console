/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"os"

	"github.com/QuantumNous/new-api/model"
)

// BALANCE_LEDGER_TEST=on runs this package's whole suite with the shadow
// ledger switched on. The suites mostly do not create the ledger table, so
// every ledger insert fails: the run proves the money paths behave exactly as
// with the switch off even when the ledger cannot write.
func init() {
	if os.Getenv("BALANCE_LEDGER_TEST") == "on" {
		model.SetBalanceLedgerSwitch("true")
	}
}
