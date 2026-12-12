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
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// ledgerTestDB swaps in a fresh database with every table the money paths
// touch, and sets the ledger switch. Each call is a clean world, so two runs
// of one scenario get the same ids.
func ledgerTestDB(t *testing.T, on bool) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(
		&User{}, &Tenant{}, &CustomerWallet{}, &Log{}, &Option{}, &TopUp{}, &Redemption{}, &Checkin{},
		&PartnershipProgram{}, &PartnershipCustomer{}, &PartnershipEnrollment{}, &UserSession{}, &Token{},
		&CreditPool{}, &CreditPoolLot{}, &TenantCreditGrant{}, &CreditPoolReservation{}, &CreditPoolReservationLot{},
		&SettlementLedger{}, &BalanceLedgerEntry{}, &SystemTask{}, &SystemTaskLock{},
		&TwoFA{}, &TwoFABackupCode{}, &AuthFlow{}, &PasskeyCredential{}, &ExternalIdentityClaim{}, &UserOAuthBinding{},
	))
	require.NoError(t, RegisterBalanceLedgerCallbacks(db))
	require.NoError(t, db.Create(&Option{Key: "GroupRatio", Value: `{"default":1,"vip":0.8}`}).Error)

	previousDB, previousLogDB := DB, LOG_DB
	previousType := common.MainDatabaseType()
	previousOptions := common.OptionMap
	previousNewUser, previousBatch := common.QuotaForNewUser, common.BatchUpdateEnabled
	previousSwitch := BalanceLedgerEnabled()
	DB, LOG_DB = db, db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.OptionMapRWMutex.Lock()
	common.OptionMap = map[string]string{"GroupRatio": `{"default":1,"vip":0.8}`}
	common.OptionMapRWMutex.Unlock()
	common.QuotaForNewUser = 500
	common.BatchUpdateEnabled = false
	// RedisEnabled is left as TestMain set it (false): the quota cache
	// goroutines the money paths start read it after a test has returned.
	SetBalanceLedgerSwitch(fmt.Sprint(on))
	t.Cleanup(func() {
		DB, LOG_DB = previousDB, previousLogDB
		common.SetMainDatabaseType(previousType)
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
		common.QuotaForNewUser, common.BatchUpdateEnabled = previousNewUser, previousBatch
		SetBalanceLedgerSwitch(fmt.Sprint(previousSwitch))
	})
}

func ledgerRows(t *testing.T) []BalanceLedgerEntry {
	t.Helper()
	var rows []BalanceLedgerEntry
	require.NoError(t, DB.Order("id").Find(&rows).Error)
	return rows
}

func ledgerSum(t *testing.T, kind string, id int) int64 {
	t.Helper()
	var sum int64
	require.NoError(t, DB.Model(&BalanceLedgerEntry{}).Select("COALESCE(SUM(delta),0)").
		Where("account_kind = ? AND account_id = ?", kind, id).Scan(&sum).Error)
	return sum
}

func ledgerAccountBalance(t *testing.T, kind string, id int) int64 {
	t.Helper()
	for _, table := range balanceLedgerAccountTables {
		if table.kind == kind {
			balance, found, err := readLedgerBalance(DB, table, id, false)
			require.NoError(t, err)
			require.True(t, found)
			return balance
		}
	}
	t.Fatalf("unknown kind %s", kind)
	return 0
}

// moneyWorld is everything a customer or an auditor can see change: every
// balance column, every receipt row, every log row the money paths write.
// Timestamps and random strings (aff codes, trade numbers) are left out; ids
// are not, because both runs start from an empty database.
type moneyWorld struct {
	Users   []map[string]any
	Tenants []map[string]any
	TopUps  []map[string]any
	Logs    []map[string]any
	Grants  []map[string]any
	Redeems []map[string]any
	Checkin []map[string]any
}

func snapshotMoneyWorld(t *testing.T) moneyWorld {
	t.Helper()
	var world moneyWorld
	require.NoError(t, DB.Unscoped().Table("users").Select("id, username, quota, used_quota, request_count, aff_quota, aff_history, tenant_id, "+commonGroupCol+", deleted_at IS NOT NULL AS deleted").Order("id").Find(&world.Users).Error)
	require.NoError(t, DB.Unscoped().Table("tenants").Select("id, name, quota, used_quota, owner_id, "+commonGroupCol).Order("id").Find(&world.Tenants).Error)
	require.NoError(t, DB.Table("top_ups").Select("id, user_id, amount, money, status, payment_method, payment_provider").Order("id").Find(&world.TopUps).Error)
	require.NoError(t, DB.Table("logs").Select("id, user_id, type, content, quota, tenant_id").Order("id").Find(&world.Logs).Error)
	require.NoError(t, DB.Table("tenant_credit_grants").Select("id, tenant_id, remaining_quota").Order("id").Find(&world.Grants).Error)
	require.NoError(t, DB.Table("redemptions").Select("id, status, used_user_id, quota").Order("id").Find(&world.Redeems).Error)
	require.NoError(t, DB.Table("checkins").Select("id, user_id, quota_awarded").Order("id").Find(&world.Checkin).Error)
	return world
}

// runMoneyScenario drives every balance path that can run inside the model
// package without a relay or a gateway: signups into a wallet of one's own and
// into a shared one, the root user's setup grant, a top-up, a redemption, a
// check-in, an affiliate transfer, the three operator edits, the relay's
// reserve / settle / refund on a wallet and on a walletless login (direct and
// batched), wallet joins and leaves, a credit-grant lifecycle and a hard delete.
func runMoneyScenario(t *testing.T) {
	t.Helper()
	root := &User{Username: "root", Password: "x", Role: common.RoleRootUser, Status: common.UserStatusEnabled, Quota: 100000000, AffCode: "r00t"}
	require.NoError(t, DB.Create(root).Error)

	signup := func(name, group string) *User {
		user := &User{Username: name, Password: "password123", DisplayName: name, Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: group}
		require.NoError(t, user.Insert(0))
		require.NoError(t, DB.First(user, user.Id).Error)
		return user
	}
	alice := signup("alice", "default")
	bob := signup("bob", "vip")
	carol := signup("carol", "vip")
	require.NotZero(t, alice.TenantId)
	require.Equal(t, bob.TenantId, carol.TenantId)

	// Payment and grants.
	require.NoError(t, DB.Create(&TopUp{UserId: alice.Id, Amount: 3, Money: 3, TradeNo: "waffo-1", PaymentMethod: PaymentMethodWaffo, PaymentProvider: PaymentProviderWaffo, Status: common.TopUpStatusPending}).Error)
	require.NoError(t, RechargeWaffo("waffo-1", "127.0.0.1"))
	require.NoError(t, DB.Create(&Redemption{Key: "0123456789abcdef0123456789abcdef", Name: "r", Status: common.RedemptionCodeStatusEnabled, Quota: 4321}).Error)
	_, err := Redeem("0123456789abcdef0123456789abcdef", alice.Id)
	require.NoError(t, err)
	checkin := operation_setting.GetCheckinSetting()
	previousCheckin := *checkin
	checkin.Enabled, checkin.MinQuota, checkin.MaxQuota = true, 77, 77
	_, err = UserCheckin(bob.Id)
	*checkin = previousCheckin
	require.NoError(t, err)
	require.NoError(t, DB.Model(&User{}).Where("id = ?", alice.Id).Update("aff_quota", int(common.QuotaPerUnit)).Error)
	require.NoError(t, (&User{Id: alice.Id}).TransferAffQuotaToQuota(int(common.QuotaPerUnit)))

	// Operator edits, on a wallet and on the walletless root.
	_, err = AdjustQuotaByOperatorAs(root.Id, alice.Id, "add", 1000)
	require.NoError(t, err)
	_, err = AdjustQuotaByOperatorAs(root.Id, alice.Id, "subtract", 300)
	require.NoError(t, err)
	_, err = AdjustQuotaByOperatorAs(root.Id, bob.Id, "override", 7777)
	require.NoError(t, err)
	_, err = AdjustQuotaByOperatorAs(root.Id, root.Id, "override", 99999000)
	require.NoError(t, err)

	// The relay's wallet writes.
	request := LedgerFor(LedgerReasonConsumeReserve, "request", "req-1")
	require.NoError(t, TryDecreaseUserQuotaFor(request, alice.Id, 200))
	require.ErrorIs(t, TryDecreaseUserQuotaFor(request, alice.Id, 1<<30), ErrInsufficientBillingQuota)
	require.NoError(t, DecreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeSettle, "request", "req-1"), alice.Id, 50, false))
	require.NoError(t, IncreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeRefund, "request", "req-2"), carol.Id, 12, false))
	require.NoError(t, DecreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeSettle, "request", "req-3"), root.Id, 40, false))
	require.NoError(t, IncreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeRefund, "request", "req-3"), root.Id, 15, true))
	common.BatchUpdateEnabled = true
	require.NoError(t, DecreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeSettle, "request", "req-4"), root.Id, 9, false))
	require.NoError(t, IncreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeRefund, "request", "req-4"), root.Id, 4, false))
	UpdateUserUsedQuotaAndRequestCount(root.Id, 9)
	batchUpdate()
	common.BatchUpdateEnabled = false

	// Wallet moves: a legacy login carrying a private balance joins the
	// shared wallet, and carol leaves it for `default`.
	dave := &User{Username: "dave", Password: "x", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "vip", Quota: 900, AffCode: "dave"}
	require.NoError(t, DB.Create(dave).Error)
	require.NoError(t, JoinCustomerPool(dave.Id, bob.TenantId))
	carol.Group = "default"
	require.NoError(t, carol.Edit(false))

	// A walletless login with settle/refund deltas still queued in the batch
	// store is moved into a wallet before the flush: the flush sends the
	// deltas, and their ledger rows, to the wallet.
	fay := &User{Username: "fay", Password: "x", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "vip", Quota: 800, AffCode: "fay"}
	require.NoError(t, DB.Create(fay).Error)
	common.BatchUpdateEnabled = true
	require.NoError(t, DecreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeSettle, "request", "req-5"), fay.Id, 30, false))
	require.NoError(t, IncreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeRefund, "request", "req-5"), fay.Id, 10, false))
	UpdateUserUsedQuotaAndRequestCount(fay.Id, 30)
	require.NoError(t, JoinCustomerPool(fay.Id, bob.TenantId))
	batchUpdate()
	common.BatchUpdateEnabled = false

	// A member of a wallet holding credit on its own row, as production has.
	erin := &User{Username: "erin", Password: "x", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "vip", Quota: 250, TenantId: bob.TenantId, AffCode: "erin"}
	require.NoError(t, DB.Create(erin).Error)
	require.NoError(t, erin.HardDelete())

	// Credit grant: create, reserve, resize, settle; a second reservation refunded.
	pool := &CreditPool{Name: "pool", RoutingGroup: "promo", Status: CreditPoolStatusEnabled}
	require.NoError(t, CreateCreditPool(pool))
	require.NoError(t, AddCreditPoolLot(&CreditPoolLot{PoolId: pool.Id, SourceType: CreditPoolSourcePurchased, OriginalQuota: 100000, RemainingQuota: 100000, AcquisitionRatio: 0.5, Status: CreditPoolStatusEnabled}))
	grant := &TenantCreditGrant{TenantId: alice.TenantId, PoolId: pool.Id, OriginalQuota: 5000}
	require.NoError(t, CreateTenantCreditGrant(grant))
	reservation, err := ReserveCreditPool("cp-1", alice.Id, grant.Id, pool.Id, 0, 300, 150, 1, 0.5)
	require.NoError(t, err)
	require.NoError(t, ResizePendingCreditPoolReservation(reservation.Id, 400, 200))
	require.NoError(t, SettleCreditPoolReservation(reservation.Id, 0, 350, 175))
	second, err := ReserveCreditPool("cp-2", alice.Id, grant.Id, pool.Id, 0, 100, 50, 1, 0.5)
	require.NoError(t, err)
	require.NoError(t, RefundCreditPoolReservation(second.Id))
}

// The no-regression proof: the same scenario with the ledger off and on
// leaves every balance, receipt and log row identical, and with it on the
// ledger explains every balance with no help.
func TestBalanceLedgerChangesNothingTheCustomerOrAuditorSees(t *testing.T) {
	ledgerTestDB(t, false)
	runMoneyScenario(t)
	off := snapshotMoneyWorld(t)
	assert.Empty(t, ledgerRows(t), "the switch is off: no ledger rows")

	ledgerTestDB(t, true)
	before := GetBalanceLedgerCounters()
	runMoneyScenario(t)
	on := snapshotMoneyWorld(t)
	require.Equal(t, off, on)
	after := GetBalanceLedgerCounters()
	assert.Equal(t, before.Unledgered, after.Unledgered, "a balance write went unledgered")
	assert.Equal(t, before.Unclassified, after.Unclassified, "a balance write was ledgered without a reason")
	assert.Equal(t, before.Failures, after.Failures)

	// From an empty database every balance was ledgered from its first unit,
	// so the plain sum of deltas is the balance, account by account.
	for _, table := range balanceLedgerAccountTables {
		var ids []int
		require.NoError(t, DB.Table(table.table).Pluck("id", &ids).Error)
		for _, id := range ids {
			assert.Equal(t, ledgerAccountBalance(t, table.kind, id), ledgerSum(t, table.kind, id), "%s %d", table.kind, id)
		}
	}
	report, err := CheckBalanceLedger(context.Background(), 1, 0)
	require.NoError(t, err)
	assert.Zero(t, report.MismatchCount, "%+v", report.Mismatches)
	assert.Positive(t, report.Checkpointed)

	// And again on the savepoint path PostgreSQL and MySQL take.
	ledgerTestDB(t, true)
	ledgerSavepointOnSQLite = true
	t.Cleanup(func() { ledgerSavepointOnSQLite = false })
	runMoneyScenario(t)
	require.Equal(t, off, snapshotMoneyWorld(t))
	report, err = CheckBalanceLedger(context.Background(), 2, 0)
	require.NoError(t, err)
	assert.Zero(t, report.MismatchCount, "%+v", report.Mismatches)
	ledgerSavepointOnSQLite = false

	// The hard-deleted login closed out on the ledger before its row went.
	var erinRows []BalanceLedgerEntry
	require.NoError(t, DB.Where("reason = ?", LedgerReasonAccountDeleted).Find(&erinRows).Error)
	require.Len(t, erinRows, 1)
	assert.Equal(t, int64(-250), erinRows[0].Delta)
}

// Each path names itself: reason, reference and the sign of the movement.
func TestBalanceLedgerRowsSayWhyEachBalanceMoved(t *testing.T) {
	ledgerTestDB(t, true)
	runMoneyScenario(t)

	type key struct {
		kind, reason string
		positive     bool
	}
	seen := map[key]int{}
	refs := map[string]bool{}
	for _, row := range ledgerRows(t) {
		seen[key{row.AccountKind, row.Reason, row.Delta > 0}]++
		refs[row.Reason+"|"+row.RefType+"|"+row.RefId] = true
	}
	for _, want := range []key{
		{LedgerAccountUser, string(LedgerReasonAccountCreated), true}, // root's setup grant, signup credit
		{LedgerAccountTenant, string(LedgerReasonWalletMove), true},   // a wallet created holding the moved balance
		{LedgerAccountUser, string(LedgerReasonWalletMove), false},    // the login's row emptied into it
		{LedgerAccountTenant, string(LedgerReasonTopUp), true},        // Waffo
		{LedgerAccountTenant, string(LedgerReasonRedemption), true},   // code
		{LedgerAccountTenant, string(LedgerReasonCheckin), true},      // check-in
		{LedgerAccountTenant, string(LedgerReasonAffTransfer), true},  // aff_quota -> quota
		{LedgerAccountTenant, string(LedgerReasonAdminAdjust), true},  // add, override up
		{LedgerAccountTenant, string(LedgerReasonAdminAdjust), false}, // subtract
		{LedgerAccountUser, string(LedgerReasonAdminAdjust), false},   // root override down
		{LedgerAccountTenant, string(LedgerReasonConsumeReserve), false},
		{LedgerAccountTenant, string(LedgerReasonConsumeSettle), false},
		{LedgerAccountTenant, string(LedgerReasonConsumeRefund), true},
		{LedgerAccountUser, string(LedgerReasonConsumeSettle), false}, // direct and batched
		{LedgerAccountUser, string(LedgerReasonConsumeRefund), true},
		{LedgerAccountUser, string(LedgerReasonAccountDeleted), false},
		{LedgerAccountCreditGrant, string(LedgerReasonCreditGrant), true},
		{LedgerAccountCreditGrant, string(LedgerReasonCreditConsume), false},
		{LedgerAccountCreditGrant, string(LedgerReasonCreditRefund), true},
	} {
		assert.Positive(t, seen[want], "no %+v row", want)
	}
	assert.Zero(t, seen[key{LedgerAccountUser, string(LedgerReasonUnclassified), false}]+seen[key{LedgerAccountTenant, string(LedgerReasonUnclassified), true}])
	assert.True(t, refs["topup|top_up|waffo-1"])
	assert.True(t, refs["consume_reserve|request|req-1"])

	// The failed reservation changed nothing and left nothing.
	var refused int64
	require.NoError(t, DB.Model(&BalanceLedgerEntry{}).Where("reason = ? AND delta = ?", LedgerReasonConsumeReserve, -(1<<30)).Count(&refused).Error)
	assert.Zero(t, refused)

	// An operator override is ledgered as the delta from the value the row
	// held, and names the operator.
	var override BalanceLedgerEntry
	require.NoError(t, DB.Where("reason = ? AND account_kind = ? AND account_id = ?", LedgerReasonAdminAdjust, LedgerAccountUser, 1).Last(&override).Error)
	require.NotNil(t, override.BalanceAfter)
	assert.Equal(t, int64(99999000), *override.BalanceAfter)
	assert.Equal(t, 1, override.ActorId)
}

// A failing ledger statement never fails, and never changes, the customer's
// write: neither on the plain path (SQLite) nor on the savepoint path
// PostgreSQL and MySQL take, where the failed statement runs inside the
// customer's transaction.
func TestBalanceLedgerWriteFailureLeavesTheBalanceWriteAlone(t *testing.T) {
	for _, savepoints := range []bool{false, true} {
		t.Run(fmt.Sprintf("savepoints=%v", savepoints), func(t *testing.T) {
			ledgerTestDB(t, true)
			ledgerSavepointOnSQLite = savepoints
			t.Cleanup(func() { ledgerSavepointOnSQLite = false })
			tenant := &Tenant{Name: "w", Slug: "w", Status: TenantStatusEnabled, Quota: 500}
			require.NoError(t, DB.Create(tenant).Error)
			member := &User{Username: "member", Password: "x", Status: common.UserStatusEnabled, TenantId: tenant.Id, Quota: 25, AffCode: "m"}
			user := &User{Username: "solo", Password: "x", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, Quota: 1000, AffCode: "solo"}
			require.NoError(t, DB.Create(member).Error)
			require.NoError(t, DB.Create(user).Error)
			require.NoError(t, DB.Migrator().DropTable(&BalanceLedgerEntry{}))
			before := GetBalanceLedgerCounters()

			require.NoError(t, TryDecreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeReserve, "request", "r"), user.Id, 100))
			require.NoError(t, DecreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeSettle, "request", "r"), user.Id, 30, false))
			require.NoError(t, IncreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeRefund, "request", "r"), user.Id, 5, false))
			require.NoError(t, SetUserQuotaFor(LedgerFor(LedgerReasonAdminAdjust, "top_up", "t"), user.Id, 2000))
			require.NoError(t, DecreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeSettle, "request", "r"), user.Id, 1, false))
			require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
				_, err := IncreaseUserQuotaWithTx(WithLedger(tx, LedgerFor(LedgerReasonTopUp, "top_up", "x")), member.Id, 50)
				return err
			}))
			require.NoError(t, (&User{Id: member.Id}).HardDelete())

			assert.Equal(t, int64(1999), ledgerAccountBalance(t, LedgerAccountUser, user.Id))
			assert.Equal(t, int64(550), ledgerAccountBalance(t, LedgerAccountTenant, tenant.Id))
			var gone int64
			require.NoError(t, DB.Unscoped().Model(&User{}).Where("id = ?", member.Id).Count(&gone).Error)
			assert.Zero(t, gone)
			assert.Equal(t, before.Failures+7, GetBalanceLedgerCounters().Failures)
		})
	}
}

// Concurrent relay writes on one shared wallet and on one batched login: every
// unit that moved has exactly one ledger row.
func TestBalanceLedgerUnderConcurrentConsume(t *testing.T) {
	ledgerTestDB(t, true)
	tenant := &Tenant{Name: "shared", Slug: "shared", Status: TenantStatusEnabled, Quota: 1_000_000}
	require.NoError(t, DB.Create(tenant).Error)
	member := &User{Username: "member", Password: "x", Status: common.UserStatusEnabled, TenantId: tenant.Id, AffCode: "m"}
	require.NoError(t, DB.Create(member).Error)
	solo := &User{Username: "staff", Password: "x", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, Quota: 1_000_000, AffCode: "s"}
	require.NoError(t, DB.Create(solo).Error)
	common.BatchUpdateEnabled = true

	const workers, perWorker = 16, 40
	var wg sync.WaitGroup
	stopFlush := make(chan struct{})
	flushed := make(chan struct{})
	go func() {
		defer close(flushed)
		for {
			select {
			case <-stopFlush:
				return
			default:
				batchUpdate()
			}
		}
	}()
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				ref := fmt.Sprintf("w%d-%d", w, i)
				assert.NoError(t, TryDecreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeReserve, "request", ref), member.Id, 7))
				assert.NoError(t, IncreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeSettle, "request", ref), member.Id, 2, false))
				assert.NoError(t, DecreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeSettle, "request", ref), solo.Id, 3, false))
				assert.NoError(t, IncreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeRefund, "request", ref), solo.Id, 1, false))
			}
		}(w)
	}
	wg.Wait()
	close(stopFlush)
	<-flushed
	batchUpdate()

	n := int64(workers * perWorker)
	assert.Equal(t, int64(1_000_000)-5*n, ledgerAccountBalance(t, LedgerAccountTenant, tenant.Id))
	assert.Equal(t, int64(1_000_000)-2*n, ledgerAccountBalance(t, LedgerAccountUser, solo.Id))
	assert.Equal(t, ledgerAccountBalance(t, LedgerAccountTenant, tenant.Id), ledgerSum(t, LedgerAccountTenant, tenant.Id))
	assert.Equal(t, ledgerAccountBalance(t, LedgerAccountUser, solo.Id), ledgerSum(t, LedgerAccountUser, solo.Id))
	var rows int64
	require.NoError(t, DB.Model(&BalanceLedgerEntry{}).Where("account_kind = ? AND account_id = ?", LedgerAccountUser, solo.Id).Count(&rows).Error)
	assert.Equal(t, 1+2*n, rows, "one row per batched delta, plus account_created")
}

// The opening takes every account as it stands, including credit stranded on
// a wallet member's own row; after it, a change made behind the ledger's back
// (an operator's SQL) is reported, and only that account.
func TestBalanceLedgerOpeningAndDailyCheck(t *testing.T) {
	ledgerTestDB(t, false)
	tenant := &Tenant{Name: "acme", Slug: "acme", Status: TenantStatusEnabled, Quota: 5000}
	require.NoError(t, DB.Create(tenant).Error)
	member := &User{Username: "m", Password: "x", Status: common.UserStatusEnabled, TenantId: tenant.Id, Quota: 3734, AffCode: "m"}
	other := &User{Username: "o", Password: "x", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, Quota: 10, AffCode: "o"}
	require.NoError(t, DB.Create(member).Error)
	require.NoError(t, DB.Create(other).Error)
	assert.Empty(t, ledgerRows(t))

	SetBalanceLedgerSwitch("true")
	opening, err := OpenBalanceLedger(context.Background(), 42, 0)
	require.NoError(t, err)
	assert.Equal(t, 2, opening.Opened[LedgerAccountUser])
	assert.Equal(t, int64(5000), opening.Total[LedgerAccountTenant])
	again, err := OpenBalanceLedger(context.Background(), 42, 0)
	require.NoError(t, err)
	assert.Equal(t, opening.Opened, again.Opened)
	var openings int64
	require.NoError(t, DB.Model(&BalanceLedgerEntry{}).Where("reason = ?", LedgerReasonOpening).Count(&openings).Error)
	assert.Equal(t, int64(3), openings, "a second opening of the same generation writes nothing")

	require.NoError(t, DecreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeSettle, "request", "a"), member.Id, 100, false))
	require.NoError(t, DB.Exec("UPDATE users SET quota = quota + 77 WHERE id = ?", other.Id).Error)

	report, err := CheckBalanceLedger(context.Background(), 7, 0)
	require.NoError(t, err)
	assert.Equal(t, 3, report.Accounts)
	require.Equal(t, 1, report.MismatchCount)
	assert.Equal(t, BalanceLedgerMismatch{
		AccountKind: LedgerAccountUser, AccountId: other.Id, Balance: 87, LedgerBalance: 10, Difference: 77,
		BaseEntryId: report.Mismatches[0].BaseEntryId,
	}, report.Mismatches[0])
	assert.Equal(t, int64(4900), ledgerAccountBalance(t, LedgerAccountTenant, tenant.Id))
	assert.Equal(t, 1, report.Checkpointed, "the tenant moved and checked clean")

	// The next check starts from the checkpoint and still flags the same account.
	require.NoError(t, DecreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeSettle, "request", "b"), member.Id, 1, false))
	report, err = CheckBalanceLedger(context.Background(), 8, 0)
	require.NoError(t, err)
	require.Equal(t, 1, report.MismatchCount)
	assert.Equal(t, other.Id, report.Mismatches[0].AccountId)
	expectation, err := ledgerExpectationFor(DB, LedgerAccountTenant, tenant.Id)
	require.NoError(t, err)
	assert.Equal(t, int64(4899), expectation.Expected)
	assert.Zero(t, expectation.EntriesSinceBase, "the second clean check moved the tenant's base forward again")
	var base BalanceLedgerEntry
	require.NoError(t, DB.First(&base, expectation.BaseId).Error)
	assert.Equal(t, string(LedgerReasonCheckpoint), base.Reason)
	assert.Zero(t, base.Delta)
}

// A GORM write to a balance column that no ledgered path made is counted, so
// a path this change missed is visible before the daily check.
func TestBalanceLedgerCountsAnUnledgeredWrite(t *testing.T) {
	ledgerTestDB(t, true)
	user := &User{Username: "u", Password: "x", Status: common.UserStatusEnabled, Quota: 10, AffCode: "u"}
	require.NoError(t, DB.Create(user).Error)
	before := GetBalanceLedgerCounters().Unledgered

	require.NoError(t, DB.Model(&User{}).Where("id = ?", user.Id).Update("quota", 11).Error)
	require.NoError(t, DB.Model(&User{}).Where("id = ?", user.Id).Update("display_name", "x").Error)
	assert.Equal(t, before+1, GetBalanceLedgerCounters().Unledgered)

	require.NoError(t, WithLedger(DB, LedgerFor(LedgerReasonAdminAdjust, "t", 1)).Model(&User{}).Where("id = ?", user.Id).Update("quota", 12).Error)
	assert.Equal(t, before+1, GetBalanceLedgerCounters().Unledgered)
}

// A node that sees the switch off records it, whichever way the switch got
// there: through the options sync (a row written straight into the database
// arrives exactly like this), not only through the admin API.
func TestANodeThatSeesTheSwitchOffMarksTheOpeningStale(t *testing.T) {
	ledgerTestDB(t, true)
	_, raw, err := LoadBalanceLedgerState()
	require.NoError(t, err)
	opened := BalanceLedgerState{Epoch: 1, Generation: 5, OpenedAt: 6}
	swapped, openedRaw, err := CompareAndSwapBalanceLedgerState(raw, opened)
	require.NoError(t, err)
	require.True(t, swapped)

	require.NoError(t, updateOptionMap(BalanceLedgerOptionKey, "false"))
	assert.False(t, BalanceLedgerEnabled())
	state, _, err := LoadBalanceLedgerState()
	require.NoError(t, err)
	assert.Equal(t, BalanceLedgerState{Epoch: 1, Generation: 5, OpenedAt: 6, Dirty: true}, state)

	// A writer holding the state from before the switch flipped cannot
	// overwrite the mark.
	stale := opened
	stale.CheckedAt = 7
	swapped, _, err = CompareAndSwapBalanceLedgerState(openedRaw, stale)
	require.NoError(t, err)
	assert.False(t, swapped)
	state, _, err = LoadBalanceLedgerState()
	require.NoError(t, err)
	assert.True(t, state.Dirty)

	require.NoError(t, updateOptionMap(BalanceLedgerOptionKey, "true"))
	assert.True(t, BalanceLedgerEnabled())
}

func benchmarkConsumePath(b *testing.B, on bool) {
	db, err := gorm.Open(sqlite.Open("file:"+b.TempDir()+"/bench.db?_pragma=journal_mode(WAL)"), &gorm.Config{})
	require.NoError(b, err)
	require.NoError(b, db.AutoMigrate(&User{}, &Tenant{}, &BalanceLedgerEntry{}))
	require.NoError(b, RegisterBalanceLedgerCallbacks(db))
	previous := DB
	previousType := common.MainDatabaseType()
	previousSwitch := BalanceLedgerEnabled()
	DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	b.Cleanup(func() {
		DB = previous
		common.SetMainDatabaseType(previousType)
		SetBalanceLedgerSwitch(fmt.Sprint(previousSwitch))
	})
	tenant := &Tenant{Name: "t", Slug: "t", Status: TenantStatusEnabled, Quota: 1 << 30}
	require.NoError(b, db.Create(tenant).Error)
	user := &User{Username: "u", Password: "x", Status: common.UserStatusEnabled, TenantId: tenant.Id, AffCode: "u"}
	require.NoError(b, db.Create(user).Error)
	SetBalanceLedgerSwitch(fmt.Sprint(on))
	reserve := LedgerFor(LedgerReasonConsumeReserve, "request", "bench-request-id")
	settle := LedgerFor(LedgerReasonConsumeSettle, "request", "bench-request-id")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := TryDecreaseUserQuotaFor(reserve, user.Id, 3); err != nil {
			b.Fatal(err)
		}
		if err := IncreaseUserQuotaFor(settle, user.Id, 1, false); err != nil {
			b.Fatal(err)
		}
	}
}

// One request's wallet writes (reserve, then settle) with the ledger off and on.
func BenchmarkConsumePathLedgerOff(b *testing.B) { benchmarkConsumePath(b, false) }
func BenchmarkConsumePathLedgerOn(b *testing.B)  { benchmarkConsumePath(b, true) }

// The check sums an account's history without a lock up to a fixed id and,
// under the lock, adds only what came after; a base row (opening or
// checkpoint) arriving in that tail restarts the sum from it.
func TestLedgerExpectationAddsOnlyTheTailUnderTheLock(t *testing.T) {
	ledgerTestDB(t, true)
	after := func(v int64) *int64 { return &v }
	rows := []BalanceLedgerEntry{
		{AccountKind: LedgerAccountTenant, AccountId: 9, Delta: 100, Reason: string(LedgerReasonOpening), BalanceAfter: after(100)},
		{AccountKind: LedgerAccountTenant, AccountId: 9, Delta: -10, Reason: string(LedgerReasonConsumeSettle)},
		{AccountKind: LedgerAccountTenant, AccountId: 8, Delta: 999, Reason: string(LedgerReasonTopUp)},
		{AccountKind: LedgerAccountTenant, AccountId: 9, Delta: -5, Reason: string(LedgerReasonConsumeSettle)},
		{AccountKind: LedgerAccountTenant, AccountId: 9, Delta: 0, Reason: string(LedgerReasonCheckpoint), BalanceAfter: after(85)},
		{AccountKind: LedgerAccountTenant, AccountId: 9, Delta: -1, Reason: string(LedgerReasonConsumeSettle)},
	}
	require.NoError(t, DB.Create(&rows).Error)

	head, err := ledgerExpectationUpTo(DB, LedgerAccountTenant, 9, rows[1].Id)
	require.NoError(t, err)
	assert.Equal(t, ledgerExpectation{BaseId: rows[0].Id, Expected: 90, EntriesSinceBase: 1, MaxId: rows[1].Id}, head)
	full, err := extendLedgerExpectation(DB, head, LedgerAccountTenant, 9)
	require.NoError(t, err)
	assert.Equal(t, ledgerExpectation{BaseId: rows[4].Id, Expected: 84, EntriesSinceBase: 1, MaxId: rows[5].Id}, full)
	direct, err := ledgerExpectationFor(DB, LedgerAccountTenant, 9)
	require.NoError(t, err)
	assert.Equal(t, full.Expected, direct.Expected)
}

// The ledger's savepoint spans its own statement only: after a ledger write,
// successful or failed, no savepoint of the ledger is left open (rolling back
// to it is "no such savepoint"), so the customer's later statements are not
// inside the ledger's subtransaction.
func TestTheLedgerSavepointIsReleasedAfterEachStatement(t *testing.T) {
	for _, failing := range []bool{false, true} {
		t.Run(fmt.Sprintf("failing=%v", failing), func(t *testing.T) {
			ledgerTestDB(t, true)
			ledgerSavepointOnSQLite = true
			t.Cleanup(func() { ledgerSavepointOnSQLite = false })
			tenant := &Tenant{Name: "w", Slug: "w", Status: TenantStatusEnabled, Quota: 500}
			require.NoError(t, DB.Create(tenant).Error)
			member := &User{Username: "m", Password: "x", Status: common.UserStatusEnabled, TenantId: tenant.Id, AffCode: "m"}
			require.NoError(t, DB.Create(member).Error)
			if failing {
				require.NoError(t, DB.Migrator().DropTable(&BalanceLedgerEntry{}))
			}

			require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
				ltx := WithLedger(tx, LedgerFor(LedgerReasonAdminAdjust, "top_up", "x"))
				if _, err := IncreaseUserQuotaWithTx(ltx, member.Id, 10); err != nil {
					return err
				}
				if _, err := setBillingQuotaWithTx(ltx, member.Id, 700); err != nil {
					return err
				}
				assert.Error(t, tx.Exec("ROLLBACK TO SAVEPOINT balance_ledger").Error, "no ledger savepoint may still be open")
				return tx.Model(&Tenant{}).Where("id = ?", tenant.Id).Update("name", "after the ledger").Error
			}))
			var stored Tenant
			require.NoError(t, DB.First(&stored, tenant.Id).Error)
			assert.Equal(t, 700, stored.Quota)
			assert.Equal(t, "after the ledger", stored.Name)
		})
	}
}

// A batched delta that the flush sends to the login's wallet is ledgered on the
// wallet, not on the login's own row it never touched.
func TestABatchedDeltaRoutedToTheWalletIsLedgeredThere(t *testing.T) {
	ledgerTestDB(t, true)
	tenant := &Tenant{Name: "w", Slug: "w", Status: TenantStatusEnabled, Quota: 1000}
	require.NoError(t, DB.Create(tenant).Error)
	login := &User{Username: "l", Password: "x", Status: common.UserStatusEnabled, Quota: 300, AffCode: "l"}
	require.NoError(t, DB.Create(login).Error)
	common.BatchUpdateEnabled = true
	require.NoError(t, DecreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeSettle, "request", "q"), login.Id, 40, false))
	require.NoError(t, IncreaseUserQuotaFor(LedgerFor(LedgerReasonConsumeRefund, "request", "q"), login.Id, 15, false))
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error { return JoinCustomerPoolTx(tx, login.Id, tenant.Id) }))
	batchUpdate()

	assert.Equal(t, int64(0), ledgerAccountBalance(t, LedgerAccountUser, login.Id))
	assert.Equal(t, int64(1000+300-40+15), ledgerAccountBalance(t, LedgerAccountTenant, tenant.Id))
	assert.Equal(t, ledgerAccountBalance(t, LedgerAccountUser, login.Id), ledgerSum(t, LedgerAccountUser, login.Id))
	assert.Equal(t, ledgerAccountBalance(t, LedgerAccountTenant, tenant.Id), ledgerSum(t, LedgerAccountTenant, tenant.Id))
	var routed []BalanceLedgerEntry
	require.NoError(t, DB.Where("ref_id = ?", "q").Order("id").Find(&routed).Error)
	require.Len(t, routed, 2)
	for _, row := range routed {
		assert.Equal(t, LedgerAccountTenant, row.AccountKind)
		assert.Equal(t, tenant.Id, row.AccountId)
	}
	report, err := CheckBalanceLedger(context.Background(), 3, 0)
	require.NoError(t, err)
	assert.Zero(t, report.MismatchCount, "%+v", report.Mismatches)
}
