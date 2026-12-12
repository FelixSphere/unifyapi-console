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
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// UNIFYAPI-FORK: the shadow balance ledger.
//
// Balances live in three columns (users.quota, tenants.quota and
// tenant_credit_grants.remaining_quota) and are moved by many code paths, only
// some of which leave a record anyone can add up. This keeps an append-only
// row for every change to one of those columns, in quota units, so that from
// the opening entry on, balance = opening + the sum of the deltas.
//
// SHADOW mode: the balance columns stay the source of truth and nothing here
// decides a charge. A ledger write that fails is logged and counted and the
// customer's write goes ahead exactly as it would have. With the switch off
// (the default) nothing is written and every balance write runs the statement
// it always ran.
//
// Consistency: a change made inside a transaction is ledgered in that
// transaction. A change made outside one (the relay's pre-consume and settle
// writes) is wrapped in a transaction of its own while the switch is on, so the
// balance row and its ledger row commit together or not at all, and a reader
// holding the balance row's lock sees both or neither. On PostgreSQL the insert
// runs under a SAVEPOINT, because a failed statement there would otherwise abort
// the customer's transaction; MySQL and SQLite roll back only the failed
// statement. Batched user deltas (BATCH_UPDATE_ENABLED) keep their ledger rows
// in memory beside the delta and write both in one transaction when the batch
// is flushed, which is when the balance actually changes.

const BalanceLedgerOptionKey = "BalanceLedgerEnabled"

// BalanceLedgerStateOptionKey holds the opening and check bookkeeping (JSON).
const BalanceLedgerStateOptionKey = "BalanceLedgerState"

const (
	LedgerAccountUser        = "user"
	LedgerAccountTenant      = "tenant"
	LedgerAccountCreditGrant = "credit_grant"
)

type LedgerReason string

const (
	LedgerReasonOpening    LedgerReason = "opening"
	LedgerReasonCheckpoint LedgerReason = "checkpoint"
	// account_created is the balance a row was inserted with: signup credit,
	// the root user's setup grant, a wallet created to hold a moved balance.
	LedgerReasonAccountCreated LedgerReason = "account_created"
	LedgerReasonAccountDeleted LedgerReason = "account_deleted"
	LedgerReasonConsumeReserve LedgerReason = "consume_reserve"
	LedgerReasonConsumeSettle  LedgerReason = "consume_settle"
	LedgerReasonConsumeRefund  LedgerReason = "consume_refund"
	LedgerReasonTaskSettle     LedgerReason = "task_settle"
	LedgerReasonTaskRefund     LedgerReason = "task_refund"
	LedgerReasonTopUp          LedgerReason = "topup"
	LedgerReasonRedemption     LedgerReason = "redemption"
	LedgerReasonCheckin        LedgerReason = "checkin"
	LedgerReasonInviteReward   LedgerReason = "invite_reward"
	LedgerReasonAffTransfer    LedgerReason = "aff_transfer"
	LedgerReasonAdminAdjust    LedgerReason = "admin_adjust"
	LedgerReasonWalletMove     LedgerReason = "wallet_move"
	LedgerReasonPartnership    LedgerReason = "partnership_grant"
	LedgerReasonBuilderGrant   LedgerReason = "builder_grant"
	LedgerReasonSignupCredit   LedgerReason = "signup_credit"
	LedgerReasonSubscription   LedgerReason = "subscription_purchase"
	LedgerReasonSupplierPayout LedgerReason = "supplier_payout"
	LedgerReasonComputeHold    LedgerReason = "compute_hold"
	LedgerReasonComputeSettle  LedgerReason = "compute_settle"
	LedgerReasonOutboxReplay   LedgerReason = "outbox_replay"
	LedgerReasonCreditGrant    LedgerReason = "credit_grant"
	LedgerReasonCreditConsume  LedgerReason = "credit_consume"
	LedgerReasonCreditRefund   LedgerReason = "credit_refund"
	// unclassified: a ledgered primitive was called by a path that did not say
	// why. The delta is still exact; only the reason is missing.
	LedgerReasonUnclassified LedgerReason = "unclassified"
)

// BalanceLedgerEntry is one change to one balance. Never updated or deleted by
// the application.
type BalanceLedgerEntry struct {
	Id        int64 `json:"id" gorm:"primaryKey;index:idx_balance_ledger_account,priority:3;index:idx_balance_ledger_base,priority:4"`
	CreatedAt int64 `json:"created_at" gorm:"bigint;not null;index"`
	// idx_balance_ledger_account ends in id so the check's "rows of this
	// account after id N" is an index range, not a scan of its history.
	AccountKind string `json:"account_kind" gorm:"type:varchar(16);not null;index:idx_balance_ledger_account,priority:1;index:idx_balance_ledger_base,priority:1"`
	AccountId   int    `json:"account_id" gorm:"not null;index:idx_balance_ledger_account,priority:2;index:idx_balance_ledger_base,priority:2"`
	Delta       int64  `json:"delta" gorm:"not null"`
	Reason      string `json:"reason" gorm:"type:varchar(32);not null;index:idx_balance_ledger_base,priority:3"`
	RefType     string `json:"ref_type" gorm:"type:varchar(32)"`
	RefId       string `json:"ref_id" gorm:"type:varchar(128)"`
	ActorId     int    `json:"actor_id"`
	// BalanceAfter is filled where the writer already holds the row and knows
	// it (set-style writes, openings, checkpoints); nil on the relay's
	// increment/decrement path, where reading it back would cost a round trip.
	BalanceAfter *int64 `json:"balance_after"`
	// UniqueKey makes opening and checkpoint rows idempotent; NULL elsewhere
	// (a unique index admits any number of NULLs on all three databases).
	UniqueKey *string `json:"unique_key,omitempty" gorm:"type:varchar(96);uniqueIndex"`
}

func (BalanceLedgerEntry) TableName() string { return "balance_ledger" }

// MigrateBalanceLedger creates the table. Run on every boot whether or not the
// switch is on, so no environment is missing it the day it is switched on.
func MigrateBalanceLedger() error {
	if err := dropBalanceLedgerIndexesWithStaleColumns(); err != nil {
		return err
	}
	return DB.AutoMigrate(&BalanceLedgerEntry{})
}

// balanceLedgerIndexColumns are the indexes whose column list changed while
// this table was unreleased. AutoMigrate creates a missing index but never
// alters one that exists under the same name, so an index built by an earlier
// build would keep its old columns; it is dropped here and recreated. Where
// the driver cannot list indexes (the SQLite driver used here) nothing is
// dropped.
var balanceLedgerIndexColumns = map[string][]string{
	"idx_balance_ledger_account": {"account_kind", "account_id", "id"},
	"idx_balance_ledger_base":    {"account_kind", "account_id", "reason", "id"},
}

func dropBalanceLedgerIndexesWithStaleColumns() error {
	migrator := DB.Migrator()
	if !migrator.HasTable(&BalanceLedgerEntry{}) {
		return nil
	}
	indexes, err := migrator.GetIndexes(&BalanceLedgerEntry{})
	if err != nil {
		return nil
	}
	for _, index := range indexes {
		want, ok := balanceLedgerIndexColumns[index.Name()]
		if !ok || slices.Equal(index.Columns(), want) {
			continue
		}
		common.SysLog(fmt.Sprintf("balance ledger: index %s has columns %v, recreating with %v", index.Name(), index.Columns(), want))
		if err := migrator.DropIndex(&BalanceLedgerEntry{}, index.Name()); err != nil {
			return err
		}
	}
	return nil
}

// LedgerMeta says why a balance moved and what to join it to.
type LedgerMeta struct {
	Reason  LedgerReason
	RefType string
	RefId   string
	ActorId int
}

func LedgerFor(reason LedgerReason, refType string, refId any) LedgerMeta {
	return LedgerMeta{Reason: reason, RefType: refType, RefId: fmt.Sprint(refId)}
}

func (m LedgerMeta) By(actorId int) LedgerMeta {
	m.ActorId = actorId
	return m
}

var (
	balanceLedgerOn          atomic.Bool
	balanceLedgerDirtyMarked atomic.Bool
	balanceLedgerObservedAt  atomic.Int64
	balanceLedgerWritten     atomic.Int64
	balanceLedgerFailures    atomic.Int64
	balanceLedgerUnledgered  atomic.Int64
	balanceLedgerUnclassfied atomic.Int64
)

// BalanceLedgerEnabled is the hot-path switch read.
func BalanceLedgerEnabled() bool { return balanceLedgerOn.Load() }

// SetBalanceLedgerSwitch is called from the options loader on every node with
// the option's value -- on boot and on every options sync, so also when the
// row was written straight into the database; "true" is on, anything else off.
// A node that is off records it (markBalanceLedgerDirty) so the next opening
// is taken afresh; until that is stored it retries on every sync.
func SetBalanceLedgerSwitch(value string) {
	on := value == "true"
	if on {
		balanceLedgerDirtyMarked.Store(false)
		if !balanceLedgerOn.Swap(true) {
			balanceLedgerObservedAt.Store(time.Now().Unix())
		}
		return
	}
	balanceLedgerOn.Store(false)
	if balanceLedgerDirtyMarked.Load() || DB == nil {
		return
	}
	if err := markBalanceLedgerDirty(); err != nil {
		common.SysError("balance ledger: could not record that this node stopped ledgering (retried on the next options sync): " + err.Error())
		return
	}
	balanceLedgerDirtyMarked.Store(true)
}

// BalanceLedgerObservedOnAt is when this process last saw the switch go on.
func BalanceLedgerObservedOnAt() int64 { return balanceLedgerObservedAt.Load() }

// BalanceLedgerCounters are this process's counts since it started.
type BalanceLedgerCounters struct {
	Written      int64 `json:"written"`
	Failures     int64 `json:"failures"`
	Unledgered   int64 `json:"unledgered_writes"`
	Unclassified int64 `json:"unclassified"`
}

func GetBalanceLedgerCounters() BalanceLedgerCounters {
	return BalanceLedgerCounters{
		Written:      balanceLedgerWritten.Load(),
		Failures:     balanceLedgerFailures.Load(),
		Unledgered:   balanceLedgerUnledgered.Load(),
		Unclassified: balanceLedgerUnclassfied.Load(),
	}
}

type ledgerMetaKey struct{}

// WithLedger tags tx so balance writes made through it are ledgered with meta.
// With the switch off it returns tx unchanged.
func WithLedger(tx *gorm.DB, meta LedgerMeta) *gorm.DB {
	if !BalanceLedgerEnabled() {
		return tx
	}
	ctx := tx.Statement.Context
	if ctx == nil {
		ctx = context.Background()
	}
	return tx.WithContext(context.WithValue(ctx, ledgerMetaKey{}, meta))
}

func ledgerMetaOf(tx *gorm.DB) (LedgerMeta, bool) {
	if tx == nil || tx.Statement == nil || tx.Statement.Context == nil {
		return LedgerMeta{}, false
	}
	meta, ok := tx.Statement.Context.Value(ledgerMetaKey{}).(LedgerMeta)
	return meta, ok
}

// withLedgerDefault keeps a caller's meta, or tags tx as unclassified, so a
// primitive's own write is never reported as unledgered.
func withLedgerDefault(tx *gorm.DB) *gorm.DB {
	if !BalanceLedgerEnabled() {
		return tx
	}
	if _, ok := ledgerMetaOf(tx); ok {
		return tx
	}
	return WithLedger(tx, LedgerMeta{Reason: LedgerReasonUnclassified})
}

// needsLedgerTransaction: the switch is on and tx is not already a
// transaction, so the balance write and its ledger row need one of their own.
func needsLedgerTransaction(tx *gorm.DB) bool {
	return BalanceLedgerEnabled() && !inTransaction(tx)
}

// ledgerTransaction runs fn in tx's transaction, opening one only when the
// switch is on and tx is not already one. With the switch off fn(tx) runs
// exactly as the caller would have run it.
func ledgerTransaction(tx *gorm.DB, fn func(tx *gorm.DB) error) error {
	if !needsLedgerTransaction(tx) {
		return fn(tx)
	}
	return tx.Transaction(fn)
}

func newLedgerEntry(meta LedgerMeta, kind string, accountId int, delta int64, balanceAfter *int64) BalanceLedgerEntry {
	if meta.Reason == "" {
		meta.Reason = LedgerReasonUnclassified
	}
	return BalanceLedgerEntry{
		CreatedAt:    time.Now().Unix(),
		AccountKind:  kind,
		AccountId:    accountId,
		Delta:        delta,
		Reason:       string(meta.Reason),
		RefType:      truncateLedgerField(meta.RefType, 32),
		RefId:        truncateLedgerField(meta.RefId, 128),
		ActorId:      meta.ActorId,
		BalanceAfter: balanceAfter,
	}
}

// truncateLedgerField: PostgreSQL refuses an over-long varchar, and a refused
// ledger insert must not be caused by a reference string.
func truncateLedgerField(value string, max int) string {
	if len(value) <= max {
		return value
	}
	return value[:max]
}

// recordLedger writes one change made through tx. Call it after the balance
// write succeeded and changed a row. Never returns an error: shadow mode.
func recordLedger(tx *gorm.DB, kind string, accountId int, delta int64, balanceAfter *int64) {
	if delta == 0 || accountId <= 0 || !BalanceLedgerEnabled() {
		return
	}
	meta, _ := ledgerMetaOf(tx)
	insertLedgerEntries(tx, []BalanceLedgerEntry{newLedgerEntry(meta, kind, accountId, delta, balanceAfter)})
}

func recordBillingEntityChange(tx *gorm.DB, entity BillingEntity, delta int64, rowsAffected int64, balanceAfter *int64) {
	if rowsAffected == 0 {
		return
	}
	if entity.IsTenant() {
		recordLedger(tx, LedgerAccountTenant, entity.TenantId, delta, balanceAfter)
		return
	}
	recordLedger(tx, LedgerAccountUser, entity.UserId, delta, balanceAfter)
}

// ledgerSavepointOnSQLite lets the tests, which run on SQLite, take the
// savepoint path PostgreSQL and MySQL take.
var ledgerSavepointOnSQLite = false

// withLedgerSavepoint runs one ledger-only statement inside the customer's
// transaction without being able to end it. On PostgreSQL a failed statement
// aborts the whole transaction, and on MySQL a statement can fail in ways
// (lock wait timeout, a cancelled query) that the customer's statements did
// not; both get a savepoint around every ledger statement, so its failure is
// undone alone. SQLite rolls back only the failed statement and needs none.
// Outside a transaction there is nothing to protect.
//
// The savepoint spans the ledger statement and nothing else: it is released
// as soon as the statement succeeds, and after a failure it is rolled back to
// and then released. Unreleased, each ledger write would leave one more
// savepoint open, and every later statement of the customer's transaction
// would run inside the ledger's subtransaction; on PostgreSQL each open
// savepoint is a subtransaction the server tracks until commit (more than 64
// in one transaction overflow the per-backend subtransaction cache). RELEASE
// keeps the depth at zero between ledger statements; it is one extra round
// trip per ledger statement on PostgreSQL and MySQL.
//
// The one failure a savepoint cannot contain is an InnoDB deadlock, which
// rolls back the whole transaction; the ledger's lock reads take the lock the
// customer's own UPDATE takes next, and its inserts take no lock another
// customer write waits on, so it adds no deadlock the customer's statements
// could not already meet.
func withLedgerSavepoint(tx *gorm.DB, fn func(db *gorm.DB) error) error {
	db := tx.Session(&gorm.Session{NewDB: true, SkipDefaultTransaction: true, SkipHooks: true})
	if !inTransaction(tx) || (common.UsingMainDatabase(common.DatabaseTypeSQLite) && !ledgerSavepointOnSQLite) {
		return fn(db)
	}
	if err := db.SavePoint("balance_ledger").Error; err != nil {
		return err
	}
	err := fn(db)
	if err != nil {
		if rbErr := db.RollbackTo("balance_ledger").Error; rbErr != nil {
			common.SysError("balance ledger: rollback to savepoint failed: " + rbErr.Error())
			return err
		}
	}
	if relErr := db.Exec("RELEASE SAVEPOINT balance_ledger").Error; relErr != nil {
		common.SysError("balance ledger: release savepoint failed: " + relErr.Error())
		if err == nil {
			err = relErr
		}
	}
	return err
}

func insertLedgerEntries(tx *gorm.DB, entries []BalanceLedgerEntry) {
	if len(entries) == 0 {
		return
	}
	for _, entry := range entries {
		if entry.Reason == string(LedgerReasonUnclassified) {
			balanceLedgerUnclassfied.Add(1)
		}
	}
	if err := withLedgerSavepoint(tx, func(db *gorm.DB) error { return db.Create(&entries).Error }); err != nil {
		noteLedgerFailure(err)
		return
	}
	balanceLedgerWritten.Add(int64(len(entries)))
}

var ledgerFailureLog = newLedgerLogLimiter(time.Minute)

func noteLedgerFailure(err error) {
	balanceLedgerFailures.Add(1)
	if ledgerFailureLog.allow("write") {
		common.SysError("balance ledger: write failed (balance write unaffected): " + err.Error())
	}
}

// lockedLedgerBalance reads a balance under the row lock the following write
// will take anyway, so a set-style write can be ledgered as an exact delta.
func lockedLedgerBalance(tx *gorm.DB, kind string, accountId int) (int64, bool) {
	if !BalanceLedgerEnabled() {
		return 0, false
	}
	var rows []int64
	var model any
	switch kind {
	case LedgerAccountUser:
		model = &User{}
	case LedgerAccountTenant:
		model = &Tenant{}
	default:
		return 0, false
	}
	// Under the ledger's savepoint, so a failed or timed-out read is the
	// ledger's failure, never the customer's transaction's.
	err := withLedgerSavepoint(tx, func(db *gorm.DB) error {
		return lockForUpdate(db.Model(model)).Where("id = ?", accountId).Pluck("quota", &rows).Error
	})
	if err != nil || len(rows) != 1 {
		if err != nil {
			noteLedgerFailure(err)
		}
		return 0, false
	}
	return rows[0], true
}

// ledgerSetBalance ledgers a write of an absolute value, given the value the
// row held before (read under lock in the same transaction).
func ledgerSetBalance(tx *gorm.DB, kind string, accountId int, before int64, haveBefore bool, after int64) {
	if !haveBefore {
		return
	}
	recordLedger(tx, kind, accountId, after-before, &after)
}

// ---------------------------------------------------------------------------
// Batched user deltas
// ---------------------------------------------------------------------------

// batchUserQuotaLedger holds the ledger rows of user deltas still waiting in
// the batch store. Guarded by batchUpdateLocks[BatchUpdateTypeUserQuota], the
// same lock as the delta, so a flush takes a delta and its rows together.
var batchUserQuotaLedger = map[int][]BalanceLedgerEntry{}

func addUserQuotaBatchRecord(id int, delta int, meta LedgerMeta) {
	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	defer batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
	batchUpdateStores[BatchUpdateTypeUserQuota][id] += delta
	if BalanceLedgerEnabled() && delta != 0 {
		batchUserQuotaLedger[id] = append(batchUserQuotaLedger[id], newLedgerEntry(meta, LedgerAccountUser, id, int64(delta), nil))
	}
}

// takeBatchUserQuotaLedger must be called with the user-quota batch lock held.
func takeBatchUserQuotaLedger() map[int][]BalanceLedgerEntry {
	taken := batchUserQuotaLedger
	batchUserQuotaLedger = map[int][]BalanceLedgerEntry{}
	return taken
}

// flushUserBatchWithLedger applies one user's batched update and its ledger
// rows in one transaction. The rows are written only if the update changed the
// row: a failed or missed update drops the delta, as it always has, and so
// drops its rows too.
func flushUserBatchWithLedger(entries []BalanceLedgerEntry, update func(tx *gorm.DB) (int64, error)) error {
	if len(entries) == 0 || !BalanceLedgerEnabled() {
		_, err := update(DB)
		return err
	}
	now := time.Now().Unix()
	for i := range entries {
		entries[i].CreatedAt = now
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		tx = WithLedger(tx, LedgerMeta{Reason: LedgerReasonUnclassified})
		rows, err := update(tx)
		if err != nil {
			return err
		}
		if rows > 0 {
			insertLedgerEntries(tx, entries)
		}
		return nil
	})
}

// ---------------------------------------------------------------------------
// Callbacks: rows created with a balance, and writes nobody ledgered
// ---------------------------------------------------------------------------

var balanceLedgerTables = map[string]struct {
	kind   string
	column string
	field  string
}{
	"users":                {LedgerAccountUser, "quota", "Quota"},
	"tenants":              {LedgerAccountTenant, "quota", "Quota"},
	"tenant_credit_grants": {LedgerAccountCreditGrant, "remaining_quota", "RemainingQuota"},
}

// RegisterBalanceLedgerCallbacks hooks GORM so that (1) a users / tenants /
// tenant_credit_grants row inserted with a non-zero balance is ledgered in the
// insert's own transaction, whatever code inserted it, and (2) an UPDATE that
// writes one of those balance columns without having been tagged by WithLedger
// is counted and logged with its caller, so a path this change missed shows up
// in the counters instead of only in the daily check.
func RegisterBalanceLedgerCallbacks(db *gorm.DB) error {
	if db.Callback().Create().Get("unifyapi:balance_ledger_create") != nil {
		return nil
	}
	if err := db.Callback().Create().After("gorm:create").Register("unifyapi:balance_ledger_create", balanceLedgerAfterCreate); err != nil {
		return err
	}
	return db.Callback().Update().Before("gorm:update").Register("unifyapi:balance_ledger_detect", balanceLedgerDetectUpdate)
}

func balanceLedgerAfterCreate(db *gorm.DB) {
	if !BalanceLedgerEnabled() || db.Error != nil || db.Statement.Schema == nil {
		return
	}
	table, ok := balanceLedgerTables[db.Statement.Schema.Table]
	if !ok {
		return
	}
	field := db.Statement.Schema.LookUpField(table.field)
	idField := db.Statement.Schema.PrioritizedPrimaryField
	if field == nil || idField == nil {
		return
	}
	meta, ok := ledgerMetaOf(db)
	if !ok {
		meta = LedgerMeta{Reason: LedgerReasonAccountCreated}
	}
	var entries []BalanceLedgerEntry
	collect := func(rv reflect.Value) {
		balance, _ := field.ValueOf(db.Statement.Context, rv)
		id, _ := idField.ValueOf(db.Statement.Context, rv)
		amount := reflect.ValueOf(balance)
		key := reflect.ValueOf(id)
		if !amount.IsValid() || !key.IsValid() || !amount.CanInt() || !key.CanInt() {
			return
		}
		if amount.Int() == 0 || key.Int() <= 0 {
			return
		}
		after := amount.Int()
		entries = append(entries, newLedgerEntry(meta, table.kind, int(key.Int()), after, &after))
	}
	switch db.Statement.ReflectValue.Kind() {
	case reflect.Struct:
		collect(db.Statement.ReflectValue)
	case reflect.Slice, reflect.Array:
		for i := 0; i < db.Statement.ReflectValue.Len(); i++ {
			collect(reflect.Indirect(db.Statement.ReflectValue.Index(i)))
		}
	}
	insertLedgerEntries(db, entries)
}

var unledgeredLog = newLedgerLogLimiter(10 * time.Minute)

func balanceLedgerDetectUpdate(db *gorm.DB) {
	if !BalanceLedgerEnabled() || db.Error != nil || db.Statement.Schema == nil {
		return
	}
	table, ok := balanceLedgerTables[db.Statement.Schema.Table]
	if !ok {
		return
	}
	if _, tagged := ledgerMetaOf(db); tagged {
		return
	}
	if !updateWritesColumn(db.Statement, table.column, table.field) {
		return
	}
	balanceLedgerUnledgered.Add(1)
	caller := ledgerCaller()
	if unledgeredLog.allow(caller) {
		common.SysError(fmt.Sprintf("balance ledger: %s.%s written without a ledger entry at %s", db.Statement.Schema.Table, table.column, caller))
	}
}

// updateWritesColumn mirrors how GORM decides which columns an UPDATE sets:
// a map sets its keys; a struct sets the selected columns, or with no Select
// its non-zero fields; Save selects every column.
func updateWritesColumn(stmt *gorm.Statement, column, field string) bool {
	for _, omitted := range stmt.Omits {
		if omitted == column || omitted == field {
			return false
		}
	}
	selected := false
	for _, s := range stmt.Selects {
		if s == "*" || s == column || s == field {
			selected = true
		}
	}
	switch dest := stmt.Dest.(type) {
	case map[string]interface{}:
		_, a := dest[column]
		_, b := dest[field]
		return a || b
	case *map[string]interface{}:
		_, a := (*dest)[column]
		_, b := (*dest)[field]
		return a || b
	}
	if len(stmt.Selects) > 0 {
		return selected
	}
	rv := reflect.Indirect(reflect.ValueOf(stmt.Dest))
	if rv.Kind() != reflect.Struct {
		return false
	}
	f := rv.FieldByName(field)
	return f.IsValid() && !f.IsZero()
}

func ledgerCaller() string {
	pcs := make([]uintptr, 32)
	n := runtime.Callers(3, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		frame, more := frames.Next()
		if !strings.Contains(frame.File, "gorm.io/") && !strings.HasSuffix(frame.File, "unifyapi_balance_ledger.go") {
			return fmt.Sprintf("%s:%d", frame.File, frame.Line)
		}
		if !more {
			return "unknown"
		}
	}
}

type ledgerLogLimiter struct {
	mu     sync.Mutex
	every  time.Duration
	lastAt map[string]time.Time
}

func newLedgerLogLimiter(every time.Duration) *ledgerLogLimiter {
	return &ledgerLogLimiter{every: every, lastAt: map[string]time.Time{}}
}

func (l *ledgerLogLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if last, ok := l.lastAt[key]; ok && now.Sub(last) < l.every {
		return false
	}
	l.lastAt[key] = now
	return true
}

// recordLedgerClosing ledgers the whole balance of a row about to be
// hard-deleted, read under its lock in the deleting transaction.
func recordLedgerClosing(tx *gorm.DB, kind string, accountId int) {
	if !BalanceLedgerEnabled() {
		return
	}
	for _, table := range balanceLedgerAccountTables {
		if table.kind != kind {
			continue
		}
		var balance int64
		var found bool
		err := withLedgerSavepoint(tx, func(db *gorm.DB) error {
			var err error
			balance, found, err = readLedgerBalance(db, table, accountId, true)
			return err
		})
		if err != nil {
			noteLedgerFailure(err)
			return
		}
		if found {
			after := int64(0)
			recordLedger(tx, kind, accountId, -balance, &after)
		}
	}
}

func recordCreditGrantChange(tx *gorm.DB, grantId int, delta int64, rowsAffected int64) {
	if rowsAffected == 0 {
		return
	}
	recordLedger(tx, LedgerAccountCreditGrant, grantId, delta, nil)
}

// flushBatchedQuotaToWallet applies a batched delta of a login that is now in
// a wallet (see updateUserQuotaUsedQuotaAndRequestCount) to that wallet, and
// writes the delta's queued ledger rows against the wallet, the account the
// balance actually changed on, in the same transaction.
func flushBatchedQuotaToWallet(entity BillingEntity, quota int, entries []BalanceLedgerEntry) error {
	if len(entries) == 0 || !BalanceLedgerEnabled() {
		return adjustBillingQuota(entity, quota, LedgerMeta{})
	}
	now := time.Now().Unix()
	for i := range entries {
		entries[i].AccountKind, entries[i].AccountId, entries[i].CreatedAt = LedgerAccountTenant, entity.TenantId, now
	}
	return retryConnectionClass(func() error {
		return DB.Transaction(func(tx *gorm.DB) error {
			tx = WithLedger(tx, LedgerMeta{Reason: LedgerReasonUnclassified})
			result := tx.Model(&Tenant{}).Where("id = ?", entity.TenantId).Update("quota", gorm.Expr("quota + ?", quota))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected > 0 {
				insertLedgerEntries(tx, entries)
			}
			return nil
		})
	})
}
