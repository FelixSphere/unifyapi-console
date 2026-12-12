/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func withBalanceLedger(t *testing.T) {
	t.Helper()
	require.NoError(t, model.DB.AutoMigrate(&model.BalanceLedgerEntry{}))
	require.NoError(t, model.RegisterBalanceLedgerCallbacks(model.DB))
	previous := model.BalanceLedgerEnabled()
	model.SetBalanceLedgerSwitch("true")
	t.Cleanup(func() {
		model.SetBalanceLedgerSwitch(fmt.Sprint(previous))
		model.DB.Exec("DELETE FROM balance_ledger")
	})
}

type ledgerLine struct {
	Reason string
	RefId  string
	Delta  int64
}

func ledgerLinesFor(t *testing.T, userId int) []ledgerLine {
	t.Helper()
	var rows []model.BalanceLedgerEntry
	require.NoError(t, model.DB.Where("account_kind = ? AND account_id = ?", model.LedgerAccountUser, userId).Order("id").Find(&rows).Error)
	lines := make([]ledgerLine, 0, len(rows))
	for _, row := range rows {
		lines = append(lines, ledgerLine{row.Reason, row.RefId, row.Delta})
	}
	return lines
}

// The relay's wallet writes each leave one row naming the request and what
// the write was, and the rows add up to the balance.
func TestRelayWalletWritesAreLedgeredPerRequest(t *testing.T) {
	truncate(t)
	withBalanceLedger(t)
	const userId = 9101
	seedUser(t, userId, 10_000)

	funding := &WalletFunding{userId: userId, requestId: "req-a"}
	require.NoError(t, funding.PreConsume(300))
	require.NoError(t, funding.Settle(40))
	require.NoError(t, funding.Settle(-15))
	require.NoError(t, funding.Refund())

	info := &relaycommon.RelayInfo{UserId: userId, RequestId: "req-b", IsPlayground: true}
	require.NoError(t, PostConsumeQuota(info, 25, 0, false))

	task := makeTask(userId, 0, 60, 0, BillingSourceWallet, 0)
	task.TaskID = "task-c"
	require.NoError(t, taskAdjustFunding(task, 60))
	require.NoError(t, taskAdjustFunding(task, -60))

	assert.Equal(t, []ledgerLine{
		{string(model.LedgerReasonAccountCreated), "", 10_000},
		{string(model.LedgerReasonConsumeReserve), "req-a", -300},
		{string(model.LedgerReasonConsumeSettle), "req-a", -40},
		{string(model.LedgerReasonConsumeSettle), "req-a", 15},
		{string(model.LedgerReasonConsumeRefund), "req-a", 300},
		{string(model.LedgerReasonConsumeSettle), "req-b", -25},
		{string(model.LedgerReasonTaskSettle), "task-c", -60},
		{string(model.LedgerReasonTaskRefund), "task-c", 60},
	}, ledgerLinesFor(t, userId))

	var balance int64
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", userId).Pluck("quota", &balance).Error)
	assert.Equal(t, int64(10_000-40+15-25), balance)
	var sum int64
	for _, line := range ledgerLinesFor(t, userId) {
		sum += line.Delta
	}
	assert.Equal(t, balance, sum)
}
