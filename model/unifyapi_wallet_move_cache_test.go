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
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// walletCacheWorld: a database with a wallet holding 1000 and a login of the
// customer's group still on its own row with 500, and a Redis that has the
// login cached with tenant_id 0, the state just before a wallet move.
func walletCacheWorld(t *testing.T) (*User, *Tenant) {
	t.Helper()
	setupGroupRatioProvisionTest(t)
	require.NoError(t, DB.AutoMigrate(&User{}, &Tenant{}, &BuilderIdentity{}, &Token{}, &UserSession{}))
	prevEnabled, prevRDB := common.RedisEnabled, common.RDB
	srv := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	require.NoError(t, client.Ping(context.Background()).Err())
	common.RedisEnabled, common.RDB = true, client
	t.Cleanup(func() {
		_ = client.Close()
		common.RedisEnabled, common.RDB = prevEnabled, prevRDB
	})

	wallet := &Tenant{Name: "acme", Slug: "acme", Status: TenantStatusEnabled, Quota: 1000, Group: "partner"}
	require.NoError(t, DB.Create(wallet).Error)
	login := &User{Username: "late", Password: "x", DisplayName: "late", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "partner", Quota: 500, AffCode: "late", AuthVersion: 1}
	require.NoError(t, DB.Create(login).Error)
	cached, err := GetUserCache(login.Id)
	require.NoError(t, err)
	require.Zero(t, cached.TenantId, "the login is cached before the move")
	return login, wallet
}

func walletBalances(t *testing.T, userId, tenantId int) (int, int) {
	t.Helper()
	var user User
	var tenant Tenant
	require.NoError(t, DB.First(&user, userId).Error)
	require.NoError(t, DB.First(&tenant, tenantId).Error)
	return user.Quota, tenant.Quota
}

// The reported bug: a login moved into a wallet by a path that does not
// clear its cache (JoinCustomerPoolTx inside a caller's transaction, as
// ConnectExistingUserToPartnership ran it) had its reservation taken from the
// wallet, resolved from the database, and its settlement and refund applied
// to its own row, resolved from the stale cache.
func TestSettleAndRefundLandInTheWalletTheReservationCameFrom(t *testing.T) {
	login, wallet := walletCacheWorld(t)
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		return JoinCustomerPoolTx(tx, login.Id, wallet.Id)
	}))
	users, tenant := walletBalances(t, login.Id, wallet.Id)
	require.Equal(t, 0, users)
	require.Equal(t, 1500, tenant)

	require.NoError(t, TryDecreaseUserQuota(login.Id, 100))    // reserve
	require.NoError(t, DecreaseUserQuota(login.Id, 20, false)) // settle: charged more than reserved
	require.NoError(t, IncreaseUserQuota(login.Id, 50, false)) // refund part of it

	users, tenant = walletBalances(t, login.Id, wallet.Id)
	assert.Equal(t, 0, users, "nothing may land on the member's own row")
	assert.Equal(t, 1500-100-20+50, tenant)
}

// Every wallet move closes the login's cache at once: a hash cached before the
// move is no longer served, and a request that read the row before the move
// cannot write the old wallet back.
func TestAWalletMoveFencesTheLoginsCache(t *testing.T) {
	login, wallet := walletCacheWorld(t)
	var before User
	require.NoError(t, DB.First(&before, login.Id).Error)

	require.NoError(t, JoinCustomerPool(login.Id, wallet.Id))

	entity, err := ResolveBillingEntity(login.Id)
	require.NoError(t, err)
	assert.Equal(t, wallet.Id, entity.TenantId)
	var after User
	require.NoError(t, DB.First(&after, login.Id).Error)
	assert.Greater(t, after.AuthVersion, before.AuthVersion)
	assert.ErrorIs(t, populateUserCache(before), ErrUserAuthCachePending, "a stale snapshot is refused")
	cached, err := GetUserCache(login.Id)
	require.NoError(t, err)
	assert.Equal(t, wallet.Id, cached.TenantId)
}

// ConnectExistingUserToPartnership is the path that moved logins and never
// cleared their cache.
func TestConnectingToAPartnershipCustomerRefreshesTheCachedWallet(t *testing.T) {
	login, _ := walletCacheWorld(t)
	program := &PartnershipProgram{Name: "Builder hub", Code: "builder-hub", Group: "vip", Enabled: true}
	require.NoError(t, CreatePartnershipProgram(program))
	require.NoError(t, CreatePartnershipCustomer(program.Id, &PartnershipCustomer{Name: "Nusa Labs", Code: "nusa", Group: "partner", Enabled: true}))

	connection, err := ConnectExistingUserToPartnership(login.Id, "nusa")
	require.NoError(t, err)
	assert.True(t, connection.WalletMoved)
	var moved User
	require.NoError(t, DB.First(&moved, login.Id).Error)
	require.NotZero(t, moved.TenantId)

	entity, err := ResolveBillingEntity(login.Id)
	require.NoError(t, err)
	assert.Equal(t, moved.TenantId, entity.TenantId)

	require.NoError(t, IncreaseUserQuota(login.Id, 7, false))
	users, tenant := walletBalances(t, login.Id, moved.TenantId)
	assert.Zero(t, users)
	assert.Equal(t, 500+7, tenant)

	again, err := ConnectExistingUserToPartnership(login.Id, "nusa")
	require.NoError(t, err)
	assert.False(t, again.WalletMoved, "reconnecting moves nothing and keeps the login's sessions")
}

// With no move in the picture, the amounts are what they always were.
func TestBalanceWritesWithoutAMoveAreUnchanged(t *testing.T) {
	login, wallet := walletCacheWorld(t)
	member := &User{Username: "member", Password: "x", Status: common.UserStatusEnabled, Group: "partner", TenantId: wallet.Id, AffCode: "mem", AuthVersion: 1}
	require.NoError(t, DB.Create(member).Error)
	_, err := GetUserCache(member.Id)
	require.NoError(t, err)

	require.NoError(t, TryDecreaseUserQuota(member.Id, 100))
	require.NoError(t, DecreaseUserQuota(member.Id, 20, false))
	require.NoError(t, IncreaseUserQuota(member.Id, 50, true))
	// A login with no wallet is left out: its writes also update the cached
	// quota from a background goroutine, which would outlive this test's Redis.
	require.NoError(t, TryDecreaseUserQuota(login.Id, 100))

	users, tenant := walletBalances(t, login.Id, wallet.Id)
	assert.Equal(t, 500-100, users)
	assert.Equal(t, 1000-100-20+50, tenant)
	var memberRow User
	require.NoError(t, DB.First(&memberRow, member.Id).Error)
	assert.Zero(t, memberRow.Quota)
}

// moveWorldOnFile is walletCacheWorld on a file database with more than one
// connection, so a reader can run while a move's transaction is open.
func moveWorldOnFile(t *testing.T) (*User, *Tenant, *miniredis.Miniredis) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.TempDir()+"/move.db?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(4)
	require.NoError(t, db.AutoMigrate(&User{}, &Tenant{}))
	previousDB, previousType := DB, common.MainDatabaseType()
	prevEnabled, prevRDB := common.RedisEnabled, common.RDB
	srv := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.RedisEnabled, common.RDB = true, client
	t.Cleanup(func() {
		_ = client.Close()
		_ = sqlDB.Close()
		DB = previousDB
		common.SetMainDatabaseType(previousType)
		common.RedisEnabled, common.RDB = prevEnabled, prevRDB
	})
	wallet := &Tenant{Name: "acme", Slug: "acme", Status: TenantStatusEnabled, Quota: 1000}
	require.NoError(t, DB.Create(wallet).Error)
	login := &User{Username: "late", Password: "x", Role: common.RoleCommonUser, Status: common.UserStatusEnabled,
		Group: "partner", Quota: 500, AffCode: "late", AuthVersion: 1}
	require.NoError(t, DB.Create(login).Error)
	_, err = GetUserCache(login.Id)
	require.NoError(t, err)
	return login, wallet, srv
}

// Token auth reads the login through GetUserCache and answers 500 on any error
// from it. While a move is in flight, and after one rolled back, that read
// must succeed, at the speed it always had: a move writes nothing to Redis
// before its commit.
func TestAMoveInFlightOrRolledBackNeverFailsTheLoginsRequests(t *testing.T) {
	login, wallet, srv := moveWorldOnFile(t)
	keysBefore := srv.Keys()

	errRollback := errors.New("roll back")
	err := DB.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, JoinCustomerPoolTx(tx, login.Id, wallet.Id))
		during, err := GetUserCache(login.Id)
		require.NoError(t, err, "a request during the move")
		assert.Zero(t, during.TenantId, "the move has not committed yet")
		assert.Equal(t, keysBefore, srv.Keys(), "nothing is published before the commit")
		return errRollback
	})
	require.ErrorIs(t, err, errRollback)

	after, err := GetUserCache(login.Id)
	require.NoError(t, err, "a request after the rollback")
	assert.Zero(t, after.TenantId)
	assert.Equal(t, keysBefore, srv.Keys(), "a rolled-back move leaves nothing in Redis")
	var row User
	require.NoError(t, DB.First(&row, login.Id).Error)
	assert.Equal(t, int64(1), row.AuthVersion)
	assert.Equal(t, 500, row.Quota)

	// And when it commits, the next request is served the wallet.
	require.NoError(t, JoinCustomerPool(login.Id, wallet.Id))
	moved, err := GetUserCache(login.Id)
	require.NoError(t, err)
	assert.Equal(t, wallet.Id, moved.TenantId)
}

// A request that read the row before a move committed and fills the cache
// after it is refused the fill and reads the row again: the new wallet, not an
// error.
func TestARequestThatReadTheRowBeforeTheMoveGetsTheNewWallet(t *testing.T) {
	login, wallet, _ := moveWorldOnFile(t)
	var before User
	require.NoError(t, DB.First(&before, login.Id).Error)
	require.NoError(t, JoinCustomerPool(login.Id, wallet.Id))

	assert.ErrorIs(t, populateUserCache(before), ErrUserAuthCachePending)
	require.NoError(t, invalidateUserCache(login.Id))
	cached, err := GetUserCache(login.Id)
	require.NoError(t, err)
	assert.Equal(t, wallet.Id, cached.TenantId)
}

// Redis unreachable: the move still commits, and signup still gives the
// customer a wallet. The failure is counted.
func TestAWalletMoveDoesNotNeedRedis(t *testing.T) {
	login, wallet, srv := moveWorldOnFile(t)
	srv.Close()
	failures := WalletMovePublishFailures()

	require.NoError(t, JoinCustomerPool(login.Id, wallet.Id))
	var row User
	require.NoError(t, DB.First(&row, login.Id).Error)
	assert.Equal(t, wallet.Id, row.TenantId)
	assert.Greater(t, WalletMovePublishFailures(), failures)

	require.NoError(t, DB.AutoMigrate(&CustomerWallet{}, &PartnershipCustomer{}, &Option{}))
	signup := &User{Username: "fresh", Password: "x", Role: common.RoleCommonUser, Status: common.UserStatusEnabled,
		Group: "default", Quota: 40, AffCode: "fresh", AuthVersion: 1}
	require.NoError(t, DB.Create(signup).Error)
	tenant, err := EnsureTenantForUser(signup.Id)
	require.NoError(t, err)
	require.NotNil(t, tenant)
	assert.Equal(t, 40, tenant.Quota)
}

// With BATCH_UPDATE_ENABLED a walletless login's settle and refund wait in
// memory. If the login is moved into a wallet before the flush, the move
// carried its balance without them; they must follow it into the wallet.
func TestQueuedDeltasFollowTheLoginIntoItsWallet(t *testing.T) {
	login, wallet, _ := moveWorldOnFile(t)
	common.RedisEnabled = false
	previousBatch := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = true
	t.Cleanup(func() { common.BatchUpdateEnabled = previousBatch })

	require.NoError(t, TryDecreaseUserQuota(login.Id, 100))
	require.NoError(t, DecreaseUserQuota(login.Id, 20, false))
	require.NoError(t, IncreaseUserQuota(login.Id, 50, false))
	UpdateUserUsedQuotaAndRequestCount(login.Id, 70)
	require.NoError(t, JoinCustomerPool(login.Id, wallet.Id))
	batchUpdate()

	users, tenant := walletBalances(t, login.Id, wallet.Id)
	assert.Zero(t, users, "nothing is stranded on the login's own row")
	assert.Equal(t, 1000+400-20+50, tenant)
	var row User
	require.NoError(t, DB.First(&row, login.Id).Error)
	assert.Equal(t, 70, row.UsedQuota)
	assert.Equal(t, 1, row.RequestCount)
}

// A slug collision inside a transaction is retried under a savepoint, and the
// transaction carries on.
func TestATenantSlugCollisionDoesNotSpoilTheTransaction(t *testing.T) {
	moveWorldOnFile(t)
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		taken := &Tenant{Name: "acme", Slug: "acme", Status: TenantStatusEnabled}
		require.NoError(t, CreateTenantWithTx(tx, taken))
		assert.NotEqual(t, "acme", taken.Slug)
		return tx.Model(&Tenant{}).Where("id = ?", taken.Id).Update("name", "acme 2").Error
	}))
	var count int64
	require.NoError(t, DB.Model(&Tenant{}).Where("name = ?", "acme 2").Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

// One customer whose move fails (here: its wallet refuses the update, as a
// failed statement would) is rolled back alone; the run goes on to the others
// and reports it.
func TestABackfillFailureStaysWithItsCustomer(t *testing.T) {
	program := setupPoolTest(t)
	require.NoError(t, ProvisionBuilderCustomer(program.Name, "Nusa Labs"))
	require.NoError(t, ProvisionBuilderCustomer(program.Name, "Acme Robotics"))
	enroll := func(customerName string, user *User) {
		var customer PartnershipCustomer
		require.NoError(t, DB.Where("name = ?", customerName).First(&customer).Error)
		require.NoError(t, DB.Create(&PartnershipEnrollment{
			ProgramId: program.Id, CustomerId: customer.Id, CustomerGroup: customer.Group, UserId: user.Id,
		}).Error)
	}
	nusaMember := makeUser(t, "nusa1", 4000)
	enroll("Nusa Labs", nusaMember)
	acmeWallet := teamTenant(t, program.Id, "Acme Robotics")
	stranded := makeUser(t, "acme1", 300)
	require.NoError(t, DB.Model(&User{}).Where("id = ?", stranded.Id).Update("tenant_id", acmeWallet).Error)
	enroll("Acme Robotics", stranded)
	require.NoError(t, DB.Exec(fmt.Sprintf(
		"CREATE TRIGGER acme_wallet_refuses BEFORE UPDATE OF quota ON tenants WHEN NEW.id = %d BEGIN SELECT RAISE(ABORT, 'refused'); END", acmeWallet)).Error)
	t.Cleanup(func() { DB.Exec("DROP TRIGGER IF EXISTS acme_wallet_refuses") })

	result, err := BackfillCustomerPools(false)
	require.NoError(t, err)
	assert.Equal(t, 1, result.MembersMoved)
	assert.Equal(t, 4000, result.QuotaCarried, "the failed customer's counts are not reported as done")
	require.NotEmpty(t, result.Skipped)
	assert.Contains(t, strings.Join(result.Skipped, "\n"), "Acme Robotics")

	var nusaRow, acmeRow User
	require.NoError(t, DB.First(&nusaRow, nusaMember.Id).Error)
	require.NoError(t, DB.First(&acmeRow, stranded.Id).Error)
	assert.NotZero(t, nusaRow.TenantId)
	assert.Zero(t, nusaRow.Quota)
	assert.Equal(t, 300, acmeRow.Quota, "the failed customer's member keeps its balance untouched")
}

// A member whose move fails part way (its own wallet already emptied, the
// customer's refusing the credit) is undone to the savepoint; the customer's
// other members still move.
func TestABackfillMemberFailingPartWayIsUndoneAlone(t *testing.T) {
	program := setupPoolTest(t)
	require.NoError(t, ProvisionBuilderCustomer(program.Name, "Nusa Labs"))
	var customer PartnershipCustomer
	require.NoError(t, DB.Where("name = ?", "Nusa Labs").First(&customer).Error)
	wallet := teamTenant(t, program.Id, "Nusa Labs")
	carrying := makeUser(t, "carrying", 0)
	solo := &Tenant{Name: "carrying", Slug: "carrying-solo", Status: TenantStatusEnabled, Quota: 2000}
	require.NoError(t, DB.Create(solo).Error)
	require.NoError(t, DB.Model(&User{}).Where("id = ?", carrying.Id).Update("tenant_id", solo.Id).Error)
	empty := makeUser(t, "empty", 0)
	for _, user := range []*User{carrying, empty} {
		require.NoError(t, DB.Create(&PartnershipEnrollment{
			ProgramId: program.Id, CustomerId: customer.Id, CustomerGroup: customer.Group, UserId: user.Id,
		}).Error)
	}
	require.NoError(t, DB.Exec(fmt.Sprintf(
		"CREATE TRIGGER wallet_refuses BEFORE UPDATE OF quota ON tenants WHEN NEW.id = %d BEGIN SELECT RAISE(ABORT, 'refused'); END", wallet)).Error)
	t.Cleanup(func() { DB.Exec("DROP TRIGGER IF EXISTS wallet_refuses") })

	result, err := BackfillCustomerPools(false)
	require.NoError(t, err)
	assert.Equal(t, 1, result.MembersMoved)
	require.Len(t, result.Skipped, 1)
	assert.Contains(t, result.Skipped[0], "carrying")

	var soloRow Tenant
	var carryingRow, emptyRow User
	require.NoError(t, DB.First(&soloRow, solo.Id).Error)
	require.NoError(t, DB.First(&carryingRow, carrying.Id).Error)
	require.NoError(t, DB.First(&emptyRow, empty.Id).Error)
	assert.Equal(t, 2000, soloRow.Quota, "the emptied wallet is restored")
	assert.Equal(t, solo.Id, carryingRow.TenantId)
	assert.Equal(t, wallet, emptyRow.TenantId)
}
