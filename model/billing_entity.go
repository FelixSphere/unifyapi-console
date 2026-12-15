/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package model

import (
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

var ErrInsufficientBillingQuota = errors.New("billing quota is insufficient")

// BillingEntity is the row that owns spendable wallet quota for a user.
// Customer users share their tenant row; tenantless operators and legacy users
// retain upstream's per-user wallet semantics.
type BillingEntity struct {
	UserId   int
	TenantId int
}

func (e BillingEntity) IsTenant() bool { return e.TenantId > 0 }

func billingTenantCacheKey(tenantId int) string {
	return fmt.Sprintf("billing:tenant:%d", tenantId)
}

type billingQuotaCache struct {
	Quota int `json:"quota"`
}

func resolveBillingEntity(tx *gorm.DB, userId int) (BillingEntity, error) {
	if userId <= 0 {
		return BillingEntity{}, errors.New("invalid user id")
	}
	var user struct {
		Id       int
		TenantId int
	}
	if err := tx.Model(&User{}).Select("id", "tenant_id").Where("id = ?", userId).First(&user).Error; err != nil {
		return BillingEntity{}, err
	}
	return BillingEntity{UserId: user.Id, TenantId: user.TenantId}, nil
}

func ResolveBillingEntity(userId int) (BillingEntity, error) {
	if common.RedisEnabled {
		if cached, err := cacheGetUserBase(userId); err == nil {
			return BillingEntity{UserId: userId, TenantId: cached.TenantId}, nil
		}
	}
	// UNIFYAPI-FORK: settlement resolves the wallet after the response has
	// been served; a refused connection must not cost the charge. See
	// settlement_outbox.go.
	var entity BillingEntity
	err := retryConnectionClass(func() error {
		var err error
		entity, err = resolveBillingEntity(DB, userId)
		return err
	})
	return entity, err
}

// adjustBillingQuota applies delta to a billing entity the caller has just
// resolved from the database (resolveBillingEntityForWrite), outside a
// transaction, retried when the database refused the connection. Only safe
// because it is not inside a transaction: each attempt is a fresh statement on
// a fresh connection, and a refused attempt never reached the server.
//
// UNIFYAPI-FORK: takes the resolved entity rather than resolving it a second
// time; the statement is the one adjustBillingQuotaWithTx issues. With the
// shadow balance ledger on (unifyapi_balance_ledger.go) the statement and its
// ledger row run in one transaction of their own; off, it is the single
// statement on DB.
func adjustBillingQuota(entity BillingEntity, delta int, meta LedgerMeta) error {
	return retryConnectionClass(func() error {
		return ledgerTransaction(WithLedger(DB, meta), func(tx *gorm.DB) error {
			tx = withLedgerDefault(tx)
			query := tx.Model(&User{}).Where("id = ?", entity.UserId)
			if entity.IsTenant() {
				query = tx.Model(&Tenant{}).Where("id = ?", entity.TenantId)
			}
			result := query.Update("quota", gorm.Expr("quota + ?", delta))
			if result.Error != nil {
				return result.Error
			}
			recordBillingEntityChange(tx, entity, int64(delta), result.RowsAffected, nil)
			return nil
		})
	})
}

func getBillingQuotaFromDB(tx *gorm.DB, entity BillingEntity) (int, error) {
	var quota int
	query := tx.Model(&User{}).Where("id = ?", entity.UserId)
	if entity.IsTenant() {
		query = tx.Model(&Tenant{}).Where("id = ?", entity.TenantId)
	}
	if err := query.Select("quota").Find(&quota).Error; err != nil {
		return 0, err
	}
	return quota, nil
}

func getTenantQuotaCached(tenantId int) (int, error) {
	if !common.RedisEnabled {
		return 0, errors.New("redis is not enabled")
	}
	var cached billingQuotaCache
	if err := common.RedisHGetObj(billingTenantCacheKey(tenantId), &cached); err != nil {
		return 0, err
	}
	return cached.Quota, nil
}

func cacheTenantQuota(tenantId int, quota int) error {
	if !common.RedisEnabled {
		return nil
	}
	ttl := time.Duration(common.RedisKeyCacheSeconds()) * time.Second
	if ttl <= 0 {
		ttl = time.Minute
	}
	return common.RedisHSetObj(billingTenantCacheKey(tenantId), &billingQuotaCache{Quota: quota}, ttl)
}

func invalidateBillingQuotaCache(entity BillingEntity) error {
	if !common.RedisEnabled {
		return nil
	}
	if entity.IsTenant() {
		return common.RedisDelKey(billingTenantCacheKey(entity.TenantId))
	}
	return invalidateUserCache(entity.UserId)
}

func InvalidateBillingQuotaCacheForUser(userId int) error {
	entity, err := ResolveBillingEntity(userId)
	if err != nil {
		return err
	}
	return invalidateBillingQuotaCache(entity)
}

func adjustBillingQuotaWithTx(tx *gorm.DB, userId int, delta int) (BillingEntity, error) {
	// UNIFYAPI-FORK: shadow balance ledger. With the switch on, a write made
	// outside a transaction gets one, so the balance and its ledger row commit
	// together. With it off this is the statement it always was.
	if needsLedgerTransaction(tx) {
		var entity BillingEntity
		err := tx.Transaction(func(inner *gorm.DB) error {
			var err error
			entity, err = adjustBillingQuotaWithTx(inner, userId, delta)
			return err
		})
		return entity, err
	}
	tx = withLedgerDefault(tx)
	entity, err := resolveBillingEntity(tx, userId)
	if err != nil {
		return BillingEntity{}, err
	}
	query := tx.Model(&User{}).Where("id = ?", entity.UserId)
	if entity.IsTenant() {
		query = tx.Model(&Tenant{}).Where("id = ?", entity.TenantId)
	}
	result := query.Update("quota", gorm.Expr("quota + ?", delta))
	if err := result.Error; err != nil {
		return BillingEntity{}, err
	}
	recordBillingEntityChange(tx, entity, int64(delta), result.RowsAffected, nil)
	return entity, nil
}

func IncreaseUserQuotaWithTx(tx *gorm.DB, userId int, quota int) (BillingEntity, error) {
	if quota < 0 {
		return BillingEntity{}, errors.New("quota cannot be negative")
	}
	return adjustBillingQuotaWithTx(tx, userId, quota)
}

func setBillingQuotaWithTx(tx *gorm.DB, userId int, quota int) (BillingEntity, error) {
	// UNIFYAPI-FORK: shadow balance ledger. An absolute write is ledgered as
	// the delta from the value the row held, read under lock in the same
	// transaction.
	if needsLedgerTransaction(tx) {
		var entity BillingEntity
		err := tx.Transaction(func(inner *gorm.DB) error {
			var err error
			entity, err = setBillingQuotaWithTx(inner, userId, quota)
			return err
		})
		return entity, err
	}
	tx = withLedgerDefault(tx)
	entity, err := resolveBillingEntity(tx, userId)
	if err != nil {
		return BillingEntity{}, err
	}
	kind, accountId := LedgerAccountUser, entity.UserId
	query := tx.Model(&User{}).Where("id = ?", entity.UserId)
	if entity.IsTenant() {
		kind, accountId = LedgerAccountTenant, entity.TenantId
		query = tx.Model(&Tenant{}).Where("id = ?", entity.TenantId)
	}
	before, haveBefore := lockedLedgerBalance(tx, kind, accountId)
	if err := query.Update("quota", quota).Error; err != nil {
		return BillingEntity{}, err
	}
	ledgerSetBalance(tx, kind, accountId, before, haveBefore, int64(quota))
	return entity, nil
}

// SetUserQuota writes a balance outright, and a NEGATIVE balance is allowed on
// purpose: it is how this deployment records that a customer owes us money.
//
// Operator decision, 2026-09-22. It also makes the three writers of this field
// agree. Admin subtract has always been able to push a wallet below zero, so
// refusing the same state here meant an operator could reach it one way and not
// the other, and could not correct a debt back to an exact figure.
//
// The other "cannot be negative" guards in this file are a different check:
// they reject a negative AMOUNT to add or subtract, which is a caller mistake
// rather than a balance. Those stay.
//
// Spending is unaffected: the relay refuses a request once the balance is at or
// below zero, so a customer in debt cannot run up more of it.
func SetUserQuota(userId int, quota int) error {
	return SetUserQuotaFor(LedgerMeta{}, userId, quota)
}

// SetUserQuotaFor is SetUserQuota with the reason the balance is being set.
func SetUserQuotaFor(meta LedgerMeta, userId int, quota int) error {
	entity, err := setBillingQuotaWithTx(WithLedger(DB, meta), userId, quota)
	if err != nil {
		return err
	}
	_ = invalidateBillingQuotaCache(entity)
	return nil
}

func tryDecreaseUserQuotaWithTx(tx *gorm.DB, userId int, quota int) (BillingEntity, error) {
	// UNIFYAPI-FORK: shadow balance ledger, as in adjustBillingQuotaWithTx.
	if needsLedgerTransaction(tx) {
		var entity BillingEntity
		err := tx.Transaction(func(inner *gorm.DB) error {
			var err error
			entity, err = tryDecreaseUserQuotaWithTx(inner, userId, quota)
			return err
		})
		return entity, err
	}
	tx = withLedgerDefault(tx)
	entity, err := resolveBillingEntity(tx, userId)
	if err != nil {
		return BillingEntity{}, err
	}
	query := tx.Model(&User{}).Where("id = ? AND quota >= ?", entity.UserId, quota)
	if entity.IsTenant() {
		query = tx.Model(&Tenant{}).Where("id = ? AND quota >= ?", entity.TenantId, quota)
	}
	result := query.Update("quota", gorm.Expr("quota - ?", quota))
	if result.Error != nil {
		return BillingEntity{}, result.Error
	}
	if result.RowsAffected != 1 {
		return BillingEntity{}, ErrInsufficientBillingQuota
	}
	recordBillingEntityChange(tx, entity, -int64(quota), result.RowsAffected, nil)
	return entity, nil
}

func TryDecreaseUserQuotaWithTx(tx *gorm.DB, userId int, quota int) (BillingEntity, error) {
	if quota < 0 {
		return BillingEntity{}, errors.New("quota cannot be negative")
	}
	return tryDecreaseUserQuotaWithTx(tx, userId, quota)
}

// TryDecreaseUserQuota atomically refuses a wallet reservation that would
// overdraw the shared billing entity. Settlement adjustments still use
// DecreaseUserQuota because an upstream response may exceed its reservation.
func TryDecreaseUserQuota(userId int, quota int) error {
	return TryDecreaseUserQuotaFor(LedgerMeta{}, userId, quota)
}

// TryDecreaseUserQuotaFor is TryDecreaseUserQuota with the reason.
func TryDecreaseUserQuotaFor(meta LedgerMeta, userId int, quota int) error {
	if quota < 0 {
		return errors.New("quota cannot be negative")
	}
	entity, err := tryDecreaseUserQuotaWithTx(WithLedger(DB, meta), userId, quota)
	if err != nil {
		return err
	}
	_ = invalidateBillingQuotaCache(entity)
	return nil
}

// FillEffectiveQuotas rewrites each user's Quota to the balance actually spent
// from: the tenant wallet for a tenant-backed login, the user's own column
// otherwise.
//
// Admin-facing reads MUST use this. Every login created through the admin API
// gets its own tenant, and from then on its balance lives in `tenants.quota`
// while `users.quota` stays at whatever it was — normally 0. Returning the raw
// column therefore makes a funded account read as empty, and makes every quota
// the operator sets look like it was silently discarded, because the number on
// screen never moves. The money is never actually lost; only the read is wrong.
// GetSelf already resolves this (buildSelfUserData), which is why a customer
// sees the correct balance while an operator does not.
//
// One query per page, not one per row: a page of users is the hot path here.
func FillEffectiveQuotas(users []*User) error {
	tenantIds := make([]int, 0, len(users))
	seen := make(map[int]bool, len(users))
	for _, user := range users {
		if user == nil || user.TenantId <= 0 || seen[user.TenantId] {
			continue
		}
		seen[user.TenantId] = true
		tenantIds = append(tenantIds, user.TenantId)
	}
	if len(tenantIds) == 0 {
		return nil
	}
	var rows []struct {
		Id    int
		Quota int
	}
	if err := DB.Model(&Tenant{}).Select("id", "quota").Where("id IN ?", tenantIds).Find(&rows).Error; err != nil {
		return err
	}
	quotaByTenant := make(map[int]int, len(rows))
	for _, row := range rows {
		quotaByTenant[row.Id] = row.Quota
	}
	// A wallet with more than one member is a customer's, not a person's. The
	// same balance then appears on every member's row, which reads as that
	// many times the money unless the row says whose it is.
	var shared []struct {
		TenantId int
		Name     string
		Members  int
	}
	if err := DB.Model(&User{}).
		Select("users.tenant_id AS tenant_id, tenants.name AS name, COUNT(*) AS members").
		Joins("JOIN tenants ON tenants.id = users.tenant_id").
		Where("users.tenant_id IN ?", tenantIds).
		Group("users.tenant_id, tenants.name").
		Having("COUNT(*) > 1").
		Scan(&shared).Error; err != nil {
		return err
	}
	sharedByTenant := make(map[int]struct {
		Name    string
		Members int
	}, len(shared))
	for _, row := range shared {
		sharedByTenant[row.TenantId] = struct {
			Name    string
			Members int
		}{Name: row.Name, Members: row.Members}
	}

	for _, user := range users {
		if user == nil || user.TenantId <= 0 {
			continue
		}
		// A tenant row that has gone missing leaves the user's own column
		// alone rather than zeroing the display.
		if quota, ok := quotaByTenant[user.TenantId]; ok {
			user.Quota = quota
		}
		if pool, ok := sharedByTenant[user.TenantId]; ok {
			user.SharedWallet = pool.Name
			user.SharedWalletMembers = pool.Members
		}
	}
	return nil
}
