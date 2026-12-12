/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package model

import (
	"fmt"
	"reflect"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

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
//   - The balance writers resolve the wallet from the database
//     (resolveBillingEntityForWrite), as the reservation does, and so does the
//     batch flush for deltas queued before a move.
//   - Every wallet move advances the login's AuthVersion in the database, in
//     the move's own transaction (bumpWalletMoveAuthVersionTx). Nothing is
//     written to Redis before the commit: a move that rolls back leaves no
//     trace there, and a login is never refused or slowed by a move in
//     flight.
//   - After the commit, publishWalletMove records the new version as the
//     floor every cached hash must meet (older hashes then read as a miss and
//     fall back to the database) and drops the hash. A request that read the
//     row before the commit and tries to cache it afterwards is refused the
//     write and reads the row again (GetUserCache), so it gets the new wallet
//     rather than an error.
//   - Redis is best effort here: if publishing fails, the move has still
//     committed, the failure is logged and counted, and the cached hash
//     expires on its own; the balance writers never read it.

var walletMovePublishFailures atomic.Int64

// WalletMovePublishFailures counts publishes that did not reach Redis.
func WalletMovePublishFailures() int64 { return walletMovePublishFailures.Load() }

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

// bumpWalletMoveAuthVersionTx advances the login's AuthVersion in the move's
// transaction. Database only: see the comment at the top of this file.
func bumpWalletMoveAuthVersionTx(tx *gorm.DB, userId int) error {
	result := tx.Unscoped().Model(&User{}).Where("id = ?", userId).
		Update("auth_version", gorm.Expr("auth_version + 1"))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("wallet move: user %d not found", userId)
	}
	return nil
}

// publishWalletMove runs after the move committed. It never fails the move.
func publishWalletMove(userId int, tenantIds ...int) {
	if !common.RedisEnabled {
		return
	}
	var version int64
	err := DB.Unscoped().Model(&User{}).Where("id = ?", userId).Pluck("auth_version", &version).Error
	if err == nil {
		err = publishCommittedUserAuthVersion(userId, version)
	}
	if err == nil {
		err = invalidateUserCache(userId)
	}
	for _, tenantId := range tenantIds {
		if tenantId <= 0 {
			continue
		}
		if invalidateErr := invalidateBillingQuotaCache(BillingEntity{UserId: userId, TenantId: tenantId}); invalidateErr != nil && err == nil {
			err = invalidateErr
		}
	}
	if err != nil {
		walletMovePublishFailures.Add(1)
		common.SysError(fmt.Sprintf("wallet move of user %d committed, but its cache was not refreshed (the balance writers do not read it; it expires on its own): %v", userId, err))
	}
}

func inTransaction(tx *gorm.DB) bool {
	committer, ok := tx.Statement.ConnPool.(gorm.TxCommitter)
	return ok && committer != nil && !reflect.ValueOf(committer).IsNil()
}

// withSavepoint runs fn so that its failure can be undone alone inside the
// caller's transaction. On PostgreSQL a failed statement aborts the whole
// transaction, so retrying or carrying on after one is only correct after a
// ROLLBACK TO SAVEPOINT. The savepoint is released when fn succeeds, so the
// caller's later statements do not run inside it. Outside a transaction fn
// runs as is.
func withSavepoint(tx *gorm.DB, name string, fn func(tx *gorm.DB) error) error {
	if !inTransaction(tx) {
		return fn(tx)
	}
	if err := tx.SavePoint(name).Error; err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		if rbErr := tx.RollbackTo(name).Error; rbErr != nil {
			return fmt.Errorf("%w (and rolling back to savepoint %s failed: %v)", err, name, rbErr)
		}
		return err
	}
	return tx.Exec("RELEASE SAVEPOINT " + name).Error
}
