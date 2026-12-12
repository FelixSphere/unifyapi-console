/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package model

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// UNIFYAPI-FORK: opening balances and the daily check of the shadow ledger.
//
// The base of an account is its latest opening or checkpoint row; both carry
// the balance at that moment in balance_after, read under the balance row's
// lock. Every ledgered write holds that lock until its ledger row commits, so
// a row with a larger id than the base is a change the base did not include,
// and one with a smaller id is a change it did. Hence, at any moment:
//
//	balance = base.balance_after + sum(delta of rows with id > base.id)
//
// An opening row's delta is the opening balance, so from the opening on the
// plain sum of deltas is the balance as well. A checkpoint row's delta is 0: it
// only lets the next check start from it instead of re-adding all history, and
// is written only for an account the check has just found consistent, under
// its lock. An account with no base (created after the opening) is checked
// against the sum of all its rows.

type balanceLedgerAccountTable struct {
	kind   string
	table  string
	column string
}

var balanceLedgerAccountTables = []balanceLedgerAccountTable{
	{LedgerAccountUser, "users", "quota"},
	{LedgerAccountTenant, "tenants", "quota"},
	{LedgerAccountCreditGrant, "tenant_credit_grants", "remaining_quota"},
}

// BalanceLedgerState is the bookkeeping kept in the options row
// BalanceLedgerState. Saving BalanceLedgerEnabled resets it.
type BalanceLedgerState struct {
	// Generation names the opening in progress or done; it is part of every
	// opening row's unique key, so an interrupted opening resumes instead of
	// writing a second opening for accounts it already opened.
	Generation int64 `json:"generation,omitempty"`
	OpenedAt   int64 `json:"opened_at,omitempty"`
	CheckedAt  int64 `json:"checked_at,omitempty"`
}

func GetBalanceLedgerState() (BalanceLedgerState, error) {
	var state BalanceLedgerState
	var option Option
	err := DB.Where(&Option{Key: BalanceLedgerStateOptionKey}).Limit(1).Find(&option).Error
	if err != nil || option.Value == "" {
		return state, err
	}
	if err := common.UnmarshalJsonStr(option.Value, &state); err != nil {
		return BalanceLedgerState{}, err
	}
	return state, nil
}

func SaveBalanceLedgerState(state BalanceLedgerState) error {
	value, err := common.Marshal(state)
	if err != nil {
		return err
	}
	return saveOptionValue(DB, BalanceLedgerStateOptionKey, string(value))
}

// resetBalanceLedgerStateOnSwitch: a ledger switched off misses every change
// made while it is off, so switching it on again needs a new opening.
func resetBalanceLedgerStateOnSwitch(key, value string) {
	if key != BalanceLedgerOptionKey {
		return
	}
	common.OptionMapRWMutex.RLock()
	current := common.OptionMap[BalanceLedgerOptionKey]
	common.OptionMapRWMutex.RUnlock()
	if current == value {
		return
	}
	if err := SaveBalanceLedgerState(BalanceLedgerState{}); err != nil {
		common.SysError("balance ledger: could not reset its state: " + err.Error())
	}
}

func readLedgerBalance(tx *gorm.DB, table balanceLedgerAccountTable, accountId int, lock bool) (int64, bool, error) {
	query := tx.Session(&gorm.Session{NewDB: true}).Table(table.table)
	if lock {
		query = lockForUpdate(query)
	}
	var rows []int64
	if err := query.Where("id = ?", accountId).Pluck(table.column, &rows).Error; err != nil {
		return 0, false, err
	}
	if len(rows) != 1 {
		return 0, false, nil
	}
	return rows[0], true, nil
}

// ledgerExpectation is what the ledger says one account's balance is.
type ledgerExpectation struct {
	BaseId           int64
	Expected         int64
	EntriesSinceBase int64
}

func ledgerExpectationFor(tx *gorm.DB, kind string, accountId int) (ledgerExpectation, error) {
	db := tx.Session(&gorm.Session{NewDB: true})
	var base BalanceLedgerEntry
	err := db.Where("account_kind = ? AND account_id = ? AND reason IN ?", kind, accountId,
		[]string{string(LedgerReasonOpening), string(LedgerReasonCheckpoint)}).
		Order("id desc").Limit(1).Find(&base).Error
	if err != nil {
		return ledgerExpectation{}, err
	}
	var since struct {
		Total int64
		Count int64
	}
	if err := db.Model(&BalanceLedgerEntry{}).
		Select("COALESCE(SUM(delta), 0) AS total, COUNT(*) AS count").
		Where("account_kind = ? AND account_id = ? AND id > ?", kind, accountId, base.Id).
		Scan(&since).Error; err != nil {
		return ledgerExpectation{}, err
	}
	expected := since.Total
	if base.Id > 0 && base.BalanceAfter != nil {
		expected += *base.BalanceAfter
	}
	return ledgerExpectation{BaseId: base.Id, Expected: expected, EntriesSinceBase: since.Count}, nil
}

func ledgerBaseRow(kind string, accountId int, reason LedgerReason, key string, balance int64) BalanceLedgerEntry {
	delta := int64(0)
	if reason == LedgerReasonOpening {
		delta = balance
	}
	after := balance
	return BalanceLedgerEntry{
		CreatedAt:    time.Now().Unix(),
		AccountKind:  kind,
		AccountId:    accountId,
		Delta:        delta,
		Reason:       string(reason),
		RefType:      "ledger",
		BalanceAfter: &after,
		UniqueKey:    &key,
	}
}

// BalanceLedgerOpeningResult counts one opening run.
type BalanceLedgerOpeningResult struct {
	Generation int64            `json:"generation"`
	Opened     map[string]int   `json:"opened"`
	Total      map[string]int64 `json:"total_quota"`
}

const balanceLedgerBatchSize = 500

// OpenBalanceLedger writes one opening row per account that exists now: users,
// tenants and credit grants, soft-deleted rows included (their balance is still
// a balance). Idempotent per generation.
func OpenBalanceLedger(ctx context.Context, generation int64, pause time.Duration) (BalanceLedgerOpeningResult, error) {
	result := BalanceLedgerOpeningResult{Generation: generation, Opened: map[string]int{}, Total: map[string]int64{}}
	for _, table := range balanceLedgerAccountTables {
		lastId := 0
		for {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			var ids []int
			if err := DB.Table(table.table).Where("id > ?", lastId).Order("id").Limit(balanceLedgerBatchSize).Pluck("id", &ids).Error; err != nil {
				return result, err
			}
			if len(ids) == 0 {
				break
			}
			for _, id := range ids {
				key := fmt.Sprintf("opening:%d:%s:%d", generation, table.kind, id)
				var balance int64
				var found bool
				err := DB.Transaction(func(tx *gorm.DB) error {
					var err error
					balance, found, err = readLedgerBalance(tx, table, id, true)
					if err != nil || !found {
						return err
					}
					row := ledgerBaseRow(table.kind, id, LedgerReasonOpening, key, balance)
					return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error
				})
				if err != nil {
					return result, fmt.Errorf("opening %s %d: %w", table.kind, id, err)
				}
				if found {
					result.Opened[table.kind]++
					result.Total[table.kind] += balance
				}
			}
			lastId = ids[len(ids)-1]
			if pause > 0 {
				time.Sleep(pause)
			}
		}
	}
	return result, nil
}

// BalanceLedgerMismatch is one account whose balance the ledger cannot explain.
type BalanceLedgerMismatch struct {
	AccountKind      string `json:"account_kind"`
	AccountId        int    `json:"account_id"`
	Balance          int64  `json:"balance"`
	LedgerBalance    int64  `json:"ledger_balance"`
	Difference       int64  `json:"difference"`
	BaseEntryId      int64  `json:"base_entry_id"`
	EntriesSinceBase int64  `json:"entries_since_base"`
}

// BalanceLedgerCheckReport is one run of the daily check.
type BalanceLedgerCheckReport struct {
	StartedAt     int64                   `json:"started_at"`
	FinishedAt    int64                   `json:"finished_at"`
	Accounts      int                     `json:"accounts"`
	Consistent    int                     `json:"consistent"`
	Checkpointed  int                     `json:"checkpointed"`
	MismatchCount int                     `json:"mismatch_count"`
	Mismatches    []BalanceLedgerMismatch `json:"mismatches"`
	Truncated     bool                    `json:"truncated"`
}

const maxReportedBalanceLedgerMismatches = 500

// CheckBalanceLedger compares every account's balance with its ledger. A
// first comparison is taken without locks; an account that differs is
// compared again holding its balance row's lock, so a write in flight between
// the two reads is never reported. checkRunId names the checkpoints it writes.
func CheckBalanceLedger(ctx context.Context, checkRunId int64, pause time.Duration) (BalanceLedgerCheckReport, error) {
	report := BalanceLedgerCheckReport{StartedAt: time.Now().Unix(), Mismatches: []BalanceLedgerMismatch{}}
	for _, table := range balanceLedgerAccountTables {
		lastId := 0
		for {
			if err := ctx.Err(); err != nil {
				return report, err
			}
			var rows []struct {
				Id      int
				Balance int64
			}
			if err := DB.Table(table.table).Select("id, "+table.column+" AS balance").
				Where("id > ?", lastId).Order("id").Limit(balanceLedgerBatchSize).Scan(&rows).Error; err != nil {
				return report, err
			}
			if len(rows) == 0 {
				break
			}
			for _, row := range rows {
				report.Accounts++
				expectation, err := ledgerExpectationFor(DB, table.kind, row.Id)
				if err != nil {
					return report, err
				}
				if expectation.Expected != row.Balance {
					mismatch, err := confirmLedgerMismatch(table, row.Id)
					if err != nil {
						return report, err
					}
					if mismatch != nil {
						report.MismatchCount++
						if len(report.Mismatches) < maxReportedBalanceLedgerMismatches {
							report.Mismatches = append(report.Mismatches, *mismatch)
						} else {
							report.Truncated = true
						}
						continue
					}
				}
				report.Consistent++
				if expectation.EntriesSinceBase == 0 {
					continue
				}
				written, err := checkpointLedgerAccount(table, row.Id, checkRunId)
				if err != nil {
					return report, err
				}
				if written {
					report.Checkpointed++
				}
			}
			lastId = rows[len(rows)-1].Id
			if pause > 0 {
				time.Sleep(pause)
			}
		}
	}
	report.FinishedAt = time.Now().Unix()
	return report, nil
}

func confirmLedgerMismatch(table balanceLedgerAccountTable, accountId int) (*BalanceLedgerMismatch, error) {
	var mismatch *BalanceLedgerMismatch
	err := DB.Transaction(func(tx *gorm.DB) error {
		balance, found, err := readLedgerBalance(tx, table, accountId, true)
		if err != nil || !found {
			return err
		}
		expectation, err := ledgerExpectationFor(tx, table.kind, accountId)
		if err != nil {
			return err
		}
		if expectation.Expected == balance {
			return nil
		}
		mismatch = &BalanceLedgerMismatch{
			AccountKind:      table.kind,
			AccountId:        accountId,
			Balance:          balance,
			LedgerBalance:    expectation.Expected,
			Difference:       balance - expectation.Expected,
			BaseEntryId:      expectation.BaseId,
			EntriesSinceBase: expectation.EntriesSinceBase,
		}
		return nil
	})
	return mismatch, err
}

func checkpointLedgerAccount(table balanceLedgerAccountTable, accountId int, checkRunId int64) (bool, error) {
	written := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		balance, found, err := readLedgerBalance(tx, table, accountId, true)
		if err != nil || !found {
			return err
		}
		expectation, err := ledgerExpectationFor(tx, table.kind, accountId)
		if err != nil {
			return err
		}
		if expectation.Expected != balance || expectation.EntriesSinceBase == 0 {
			return nil
		}
		key := fmt.Sprintf("checkpoint:%d:%s:%d", checkRunId, table.kind, accountId)
		row := ledgerBaseRow(table.kind, accountId, LedgerReasonCheckpoint, key, balance)
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		written = result.Error == nil && result.RowsAffected == 1
		return result.Error
	})
	return written, err
}

// ListBalanceLedgerEntries serves one account's rows, newest first, for the
// root API.
func ListBalanceLedgerEntries(kind string, accountId int, limit int) ([]BalanceLedgerEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	known := false
	for _, table := range balanceLedgerAccountTables {
		known = known || table.kind == kind
	}
	if !known {
		return nil, errors.New("unknown account kind")
	}
	var entries []BalanceLedgerEntry
	err := DB.Where("account_kind = ? AND account_id = ?", kind, accountId).Order("id desc").Limit(limit).Find(&entries).Error
	return entries, err
}

const SystemTaskTypeBalanceLedger = "balance_ledger"

// BalanceLedgerTaskResult is what one run of the balance_ledger system task
// stores as its result: at most one of the two is set.
type BalanceLedgerTaskResult struct {
	Opening *BalanceLedgerOpeningResult `json:"opening,omitempty"`
	Check   *BalanceLedgerCheckReport   `json:"check,omitempty"`
	Skipped string                      `json:"skipped,omitempty"`
}

// LatestBalanceLedgerResults returns the newest finished opening and check,
// either nil when none of the recent runs did one.
func LatestBalanceLedgerResults() (opening *BalanceLedgerOpeningResult, check *BalanceLedgerCheckReport, err error) {
	var tasks []SystemTask
	if err := DB.Where("type = ? AND status = ?", SystemTaskTypeBalanceLedger, SystemTaskStatusSucceeded).
		Order("id desc").Limit(200).Find(&tasks).Error; err != nil {
		return nil, nil, err
	}
	for _, task := range tasks {
		var result BalanceLedgerTaskResult
		if task.Result == "" || common.UnmarshalJsonStr(task.Result, &result) != nil {
			continue
		}
		if opening == nil && result.Opening != nil {
			opening = result.Opening
		}
		if check == nil && result.Check != nil {
			check = result.Check
		}
		if opening != nil && check != nil {
			break
		}
	}
	return opening, check, nil
}
