/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The ledger's GORM callbacks are in place as soon as InitDB has opened the
// database, before main starts the goroutines that query it: registering a
// callback recompiles GORM's chain, which must not happen under live queries.
func TestInitDBRegistersTheLedgerCallbacksBeforeReturning(t *testing.T) {
	previousDB, previousPath, previousMaster := DB, common.SQLitePath, common.IsMasterNode
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	t.Cleanup(func() {
		if sqlDB, err := DB.DB(); err == nil && DB != previousDB {
			_ = sqlDB.Close()
		}
		DB, common.SQLitePath, common.IsMasterNode = previousDB, previousPath, previousMaster
		common.SetDatabaseTypes(previousMain, previousLog)
		initCol()
	})
	t.Setenv("SQL_DSN", "")
	t.Setenv("LOG_SQL_DSN", "")
	common.SQLitePath = t.TempDir() + "/init.db"
	common.IsMasterNode = false

	require.NoError(t, InitDB())
	assert.NotNil(t, DB.Callback().Create().Get("unifyapi:balance_ledger_create"))
	assert.NotNil(t, DB.Callback().Update().Get("unifyapi:balance_ledger_detect"))
}
