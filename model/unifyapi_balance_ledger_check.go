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
	"math"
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
// BalanceLedgerState. It is only ever changed by compare-and-set
// (CompareAndSwapBalanceLedgerState), so a writer that read an older value
// cannot overwrite a newer one.
//
// An opening holds only while no node has stopped ledgering since it was
// taken. A node that sees the switch off -- however it got there: the admin
// API, or the options row written straight into the database and picked up by
// the next options sync -- sets Dirty before (or as) it stops writing rows.
// The task, seeing Dirty, starts a new epoch with a new opening. A flip off
// and back on that no node noticed stopped no node, and needs nothing.
type BalanceLedgerState struct {
	// Epoch counts openings started; Generation (a unix time, never reused)
	// names the current one in every opening row's unique key, so an
	// interrupted opening resumes instead of writing a second opening.
	Epoch      int64 `json:"epoch,omitempty"`
	Generation int64 `json:"generation,omitempty"`
	Dirty      bool  `json:"dirty,omitempty"`
	OpenedAt   int64 `json:"opened_at,omitempty"`
	CheckedAt  int64 `json:"checked_at,omitempty"`
}

// LoadBalanceLedgerState returns the state and the stored text it came from,
// for CompareAndSwapBalanceLedgerState. The row is created on first use.
func LoadBalanceLedgerState() (BalanceLedgerState, string, error) {
	var state BalanceLedgerState
	option := Option{Key: BalanceLedgerStateOptionKey}
	if err := DB.Where(&Option{Key: BalanceLedgerStateOptionKey}).Attrs(Option{Value: "{}"}).FirstOrCreate(&option).Error; err != nil {
		return state, "", err
	}
	if option.Value == "" {
		return state, "", nil
	}
	if err := common.UnmarshalJsonStr(option.Value, &state); err != nil {
		return BalanceLedgerState{}, option.Value, err
	}
	return state, option.Value, nil
}

func GetBalanceLedgerState() (BalanceLedgerState, error) {
	state, _, err := LoadBalanceLedgerState()
	return state, err
}

// CompareAndSwapBalanceLedgerState stores next only if the row still holds
// previous, and returns the stored text of next.
func CompareAndSwapBalanceLedgerState(previous string, next BalanceLedgerState) (bool, string, error) {
	value, err := common.Marshal(next)
	if err != nil {
		return false, "", err
	}
	result := DB.Model(&Option{}).Where(&Option{Key: BalanceLedgerStateOptionKey}).Where("value = ?", previous).
		Update("value", string(value))
	if result.Error != nil {
		return false, "", result.Error
	}
	return result.RowsAffected == 1, string(value), nil
}

// markBalanceLedgerDirty records that this node is not ledgering.
func markBalanceLedgerDirty() error {
	for attempt := 0; attempt < 5; attempt++ {
		state, raw, err := LoadBalanceLedgerState()
		if err != nil {
			return err
		}
		if state.Dirty {
			return nil
		}
		state.Dirty = true
		swapped, _, err := CompareAndSwapBalanceLedgerState(raw, state)
		if err != nil || swapped {
			return err
		}
	}
	return errors.New("balance ledger state kept changing")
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

// ledgerExpectation is what the ledger says one account's balance is, from
// the rows with id up to MaxId.
type ledgerExpectation struct {
	BaseId           int64
	Expected         int64
	EntriesSinceBase int64
	MaxId            int64
}

var ledgerBaseReasons = []string{string(LedgerReasonOpening), string(LedgerReasonCheckpoint)}

// ledgerExpectationUpTo reads the account's base and sums the rows after it
// up to maxId. It takes no lock and may be long for an account with a long
// history since its base, so it is never run while a balance row is locked.
func ledgerExpectationUpTo(db *gorm.DB, kind string, accountId int, maxId int64) (ledgerExpectation, error) {
	db = db.Session(&gorm.Session{NewDB: true})
	var base BalanceLedgerEntry
	err := db.Where("account_kind = ? AND account_id = ? AND reason IN ? AND id <= ?", kind, accountId, ledgerBaseReasons, maxId).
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
		Where("account_kind = ? AND account_id = ? AND id > ? AND id <= ?", kind, accountId, base.Id, maxId).
		Scan(&since).Error; err != nil {
		return ledgerExpectation{}, err
	}
	expected := since.Total
	if base.Id > 0 && base.BalanceAfter != nil {
		expected += *base.BalanceAfter
	}
	return ledgerExpectation{BaseId: base.Id, Expected: expected, EntriesSinceBase: since.Count, MaxId: maxId}, nil
}

// extendLedgerExpectation folds in the account's rows after exp.MaxId, in id
// order. Run under the balance row's lock, it reads only what was written
// since the unlocked part, an index range on (account_kind, account_id, id).
func extendLedgerExpectation(db *gorm.DB, exp ledgerExpectation, kind string, accountId int) (ledgerExpectation, error) {
	var rows []BalanceLedgerEntry
	if err := db.Session(&gorm.Session{NewDB: true}).
		Select("id, delta, reason, balance_after").
		Where("account_kind = ? AND account_id = ? AND id > ?", kind, accountId, exp.MaxId).
		Order("id").Find(&rows).Error; err != nil {
		return exp, err
	}
	for _, row := range rows {
		exp.MaxId = row.Id
		if (row.Reason == string(LedgerReasonOpening) || row.Reason == string(LedgerReasonCheckpoint)) && row.BalanceAfter != nil {
			exp.BaseId, exp.Expected, exp.EntriesSinceBase = row.Id, *row.BalanceAfter, 0
			continue
		}
		exp.Expected += row.Delta
		exp.EntriesSinceBase++
	}
	return exp, nil
}

// ledgerExpectationFor is the account's expectation from the rows now
// visible, without locks. Used only as a first, cheap pass: a row of this
// account still uncommitted below a committed one would be missed, so a
// difference found here is confirmed by ledgerSnapshot before it is reported.
func ledgerExpectationFor(db *gorm.DB, kind string, accountId int) (ledgerExpectation, error) {
	exp, err := ledgerExpectationUpTo(db, kind, accountId, math.MaxInt64)
	if err != nil {
		return exp, err
	}
	return extendLedgerExpectation(db, exp, kind, accountId)
}

// ledgerSnapshot compares one account at one consistent moment while holding
// its balance row's lock only for two index lookups. Every ledgered write of
// the account holds that lock until its row commits, so while we hold it every
// row of the account is committed: the balance read then, and the account's
// largest ledger id M, describe the same moment. The sum up to M (which may be
// long) is then taken with no lock held; rows at or below M can no longer
// change, the table being append-only.
func ledgerSnapshot(table balanceLedgerAccountTable, accountId int) (int64, ledgerExpectation, bool, error) {
	var balance, maxId int64
	var found bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		balance, found, err = readLedgerBalance(tx, table, accountId, true)
		if err != nil || !found {
			return err
		}
		return tx.Model(&BalanceLedgerEntry{}).Select("COALESCE(MAX(id), 0)").
			Where("account_kind = ? AND account_id = ?", table.kind, accountId).Scan(&maxId).Error
	})
	if err != nil || !found {
		return 0, ledgerExpectation{}, found, err
	}
	exp, err := ledgerExpectationUpTo(DB, table.kind, accountId, maxId)
	return balance, exp, true, err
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
				hint, err := ledgerExpectationFor(DB, table.kind, row.Id)
				if err != nil {
					return report, err
				}
				if hint.Expected == row.Balance && hint.EntriesSinceBase == 0 {
					report.Consistent++
					continue
				}
				mismatch, snapshot, err := confirmLedgerMismatch(table, row.Id)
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
				report.Consistent++
				if snapshot.EntriesSinceBase == 0 {
					continue
				}
				written, err := checkpointLedgerAccount(table, row.Id, snapshot, checkRunId)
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

func confirmLedgerMismatch(table balanceLedgerAccountTable, accountId int) (*BalanceLedgerMismatch, ledgerExpectation, error) {
	balance, exp, found, err := ledgerSnapshot(table, accountId)
	if err != nil || !found || exp.Expected == balance {
		return nil, exp, err
	}
	return &BalanceLedgerMismatch{
		AccountKind:      table.kind,
		AccountId:        accountId,
		Balance:          balance,
		LedgerBalance:    exp.Expected,
		Difference:       balance - exp.Expected,
		BaseEntryId:      exp.BaseId,
		EntriesSinceBase: exp.EntriesSinceBase,
	}, exp, nil
}

// checkpointLedgerAccount moves the account's base forward. exp must come
// from ledgerSnapshot and match its balance; under the lock only the rows
// written since that snapshot are added before the balance is compared again.
func checkpointLedgerAccount(table balanceLedgerAccountTable, accountId int, exp ledgerExpectation, checkRunId int64) (bool, error) {
	written := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		balance, found, err := readLedgerBalance(tx, table, accountId, true)
		if err != nil || !found {
			return err
		}
		current, err := extendLedgerExpectation(tx, exp, table.kind, accountId)
		if err != nil {
			return err
		}
		if current.Expected != balance || current.EntriesSinceBase == 0 {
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
