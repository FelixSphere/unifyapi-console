/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package model

import "gorm.io/gorm"

// UNIFYAPI-FORK: a login's wallet as the money paths see it.
//
// The Redis user hash carries tenant_id, and ResolveBillingEntity read it from
// there. A login moved into a wallet kept its old cached tenant_id = 0 until
// the hash expired (SYNC_FREQUENCY, 60 s by default) -- or longer, when a
// request that had read the row before the move wrote the old value back
// after the move invalidated it. In that window IncreaseUserQuota and
// DecreaseUserQuota settled and refunded on the login's own users.quota while
// the reservation, resolved from the database, had come out of the wallet:
// one request, two balances.
//
// Two fixes, either sufficient for the money:
//   - the balance writes resolve the wallet from the database
//     (resolveBillingEntityForWrite), as the reservation does;
//   - every wallet move advances the login's AuthVersion in its transaction
//     (fenceWalletMoveTx). The version fence makes every hash older than the
//     move unreadable at once and refuses a late write-back of one, so the
//     cache cannot serve the old wallet to anything else either (consume-log
//     tenant stamp, balance reads). After commit, publishWalletMove promotes
//     the version and drops the stale hashes.

// resolveBillingEntityForWrite is ResolveBillingEntity without the cache: the
// wallet a balance write lands in is read from the row the move changed.
// Resolved at write time, not carried from the reservation: a login moved
// between its reservation and its settlement had its balance carried into the
// new wallet, so the settlement belongs there too.
func resolveBillingEntityForWrite(userId int) (BillingEntity, error) {
	var entity BillingEntity
	err := retryConnectionClass(func() error {
		var err error
		entity, err = resolveBillingEntity(DB, userId)
		return err
	})
	return entity, err
}

// fenceWalletMoveTx advances the login's AuthVersion inside the transaction
// that changes its wallet. Call it after the move's last refusal check: the
// fence is published to Redis at once and outlives a rollback, during which
// the login's cache stays closed (as for any rolled-back security change).
func fenceWalletMoveTx(tx *gorm.DB, userId int) error {
	_, err := IncrementUserAuthVersionWithTx(tx, userId)
	return err
}

// publishWalletMove runs after the move committed: it records the new version
// as the floor every cache fill must meet, and drops the login's hash and both
// wallets' cached balances.
func publishWalletMove(userId int, tenantIds ...int) {
	_ = PublishUserAuthCache(userId)
	_ = invalidateUserCache(userId)
	for _, tenantId := range tenantIds {
		if tenantId > 0 {
			_ = invalidateBillingQuotaCache(BillingEntity{UserId: userId, TenantId: tenantId})
		}
	}
}
