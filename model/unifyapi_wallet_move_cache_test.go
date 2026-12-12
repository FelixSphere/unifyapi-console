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
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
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
