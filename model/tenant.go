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
	"strings"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

// Tenant is the billing boundary: the thing that holds a balance and owns API
// keys. Upstream new-api has no such concept -- one user row is simultaneously
// an identity, a billing entity, and a key owner -- which makes it impossible
// for two people to share one balance.
//
// Every user gets a tenant at registration, so "even a single customer is a
// tenant" holds structurally from day one. That matters because retrofitting a
// billing boundary after real customers exist means migrating a live ledger.
//
// Deliberately additive: users.tenant_id is nullable-by-convention (0 means
// "none"), and every code path falls back to the user's own row when it is 0.
// An untenanted user therefore behaves exactly as upstream does, which keeps
// the merge surface small and makes the change safe to ship incrementally.
type Tenant struct {
	Id   int    `json:"id"`
	Name string `json:"name" gorm:"type:varchar(120);index" validate:"max=120"`
	// Slug is the stable external handle, so URLs and support tickets do not
	// depend on a numeric id.
	Slug      string `json:"slug" gorm:"type:varchar(64);uniqueIndex"`
	Status    int    `json:"status" gorm:"type:int;default:1"`
	OwnerId   int    `json:"owner_id" gorm:"type:int;index"`
	Quota     int    `json:"quota" gorm:"type:int;default:0"`
	UsedQuota int    `json:"used_quota" gorm:"type:int;default:0;column:used_quota"`
	// Group mirrors User.Group so pricing tiers can eventually be a tenant
	// property rather than a per-member one. Not yet consulted by the relay.
	Group  string `json:"group" gorm:"type:varchar(255);default:'default'"`
	Remark string `json:"remark,omitempty" gorm:"type:varchar(255)" validate:"max=255"`
	// ExpiresAt is the end of the paid term, 0 meaning open-ended. Operators
	// extend it rather than editing a subscription row, because a tenant term is
	// a commercial fact about the account and outlives any single plan purchase.
	ExpiresAt int64 `json:"expires_at" gorm:"type:bigint;default:0;column:expires_at"`
	// SuspendedAt / SuspendReason record why access was cut, so the next
	// operator to look does not have to guess.
	SuspendedAt   int64          `json:"suspended_at" gorm:"type:bigint;default:0;column:suspended_at"`
	SuspendReason string         `json:"suspend_reason,omitempty" gorm:"type:varchar(255)"`
	CreatedAt     int64          `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	DeletedAt     gorm.DeletedAt `gorm:"index"`
}

const TenantStatusEnabled = 1
const TenantStatusDisabled = 2

// IsExpired reports whether the paid term has run out. 0 means open-ended.
func (t *Tenant) IsExpired(now int64) bool {
	return t.ExpiresAt > 0 && t.ExpiresAt < now
}

func (t *Tenant) IsSuspended() bool {
	return t.Status == TenantStatusDisabled
}

// slugFromName produces a URL-safe handle. Not required to be pretty -- only
// stable and unique; uniqueness is enforced by the caller retrying with a
// suffix, because the DB has the authoritative unique index.
func slugFromName(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		default:
			// Collapse any run of non-alphanumerics (including multi-byte CJK,
			// which would otherwise vanish entirely) into a single dash.
			if !lastDash && b.Len() > 0 {
				b.WriteRune('-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 48 {
		slug = strings.Trim(slug[:48], "-")
	}
	// A username of only CJK or punctuation reduces to nothing, so fall back to
	// something guaranteed non-empty rather than colliding on "".
	if slug == "" {
		slug = "tenant"
	}
	return slug
}

func GetTenantById(id int) (*Tenant, error) {
	if id == 0 {
		return nil, errors.New("tenant id is empty")
	}
	tenant := &Tenant{}
	if err := DB.First(tenant, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return tenant, nil
}

func GetTenantBySlug(slug string) (*Tenant, error) {
	if slug == "" {
		return nil, errors.New("tenant slug is empty")
	}
	tenant := &Tenant{}
	if err := DB.First(tenant, "slug = ?", slug).Error; err != nil {
		return nil, err
	}
	return tenant, nil
}

// CreateTenantWithTx inserts a tenant, resolving slug collisions by suffixing.
// Runs inside the caller's transaction so registration stays atomic: a user
// must never end up committed without a billing entity.
func CreateTenantWithTx(tx *gorm.DB, tenant *Tenant) error {
	if tenant.Slug == "" {
		tenant.Slug = slugFromName(tenant.Name)
	}
	base := tenant.Slug
	for attempt := 0; attempt < 6; attempt++ {
		// UNIFYAPI-FORK: each attempt under a savepoint. A duplicate slug
		// fails the INSERT, and on PostgreSQL that aborts the caller's whole
		// transaction, so the retry below never worked there without one.
		err := withSavepoint(tx, "tenant_slug", func(tx *gorm.DB) error {
			return tx.Create(tenant).Error
		})
		if err == nil {
			return nil
		}
		if !isDuplicateKeyError(err) {
			return err
		}
		// Reset the id gorm may have populated, then retry with a new slug.
		tenant.Id = 0
		tenant.Slug = fmt.Sprintf("%s-%s", base, strings.ToLower(common.GetRandomString(4)))
	}
	return errors.New("failed to allocate a unique tenant slug")
}

func isDuplicateKeyError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	// gorm's translated-error support is not enabled on every dialect in this
	// codebase, so fall back to matching the driver text.
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate")
}

// IsStaffRole reports whether a role belongs to our own operators rather than a
// paying customer. Staff must not get tenants: an operator account is not a
// billing entity, and provisioning one would put our own team in the customer
// list that GetTenantOverviews reports on.
func IsStaffRole(role int) bool {
	return role >= common.RoleAdminUser
}

// EnsureTenantForUserTx gives a user a tenant if they do not already have one,
// and is safe to call repeatedly -- registration, a backfill, and an admin
// action can all invoke it without creating duplicates.
//
// Returns (nil, nil) for staff accounts, which are deliberately tenantless.
//
// The new tenant takes over the user's starting quota so the balance lives in
// exactly one place. Leaving a non-zero users.quota behind would create two
// competing balances and a reconciliation problem later.
func EnsureTenantForUserTx(tx *gorm.DB, userId int) (*Tenant, error) {
	if userId == 0 {
		return nil, errors.New("user id is empty")
	}

	var user User
	if err := tx.First(&user, "id = ?", userId).Error; err != nil {
		return nil, err
	}
	if IsStaffRole(user.Role) {
		return nil, nil
	}
	if user.TenantId != 0 {
		tenant := &Tenant{}
		if err := tx.First(tenant, "id = ?", user.TenantId).Error; err != nil {
			return nil, err
		}
		return tenant, nil
	}
	// A pricing group is a customer, and a customer has one wallet. Only a
	// `default` login gets a wallet of its own. See model/customer_wallet.go.
	customer, err := isCustomerGroupTx(tx, user.Group)
	if err != nil {
		return nil, err
	}
	if customer {
		walletId, err := customerWalletTx(tx, user.Group, user.Group, slugFromName("customer-"+user.Group))
		if err != nil {
			return nil, err
		}
		if err := JoinCustomerPoolTx(tx, user.Id, walletId); err != nil {
			return nil, err
		}
		if err := claimTeamTenantOwner(tx, walletId, user.Id); err != nil {
			return nil, err
		}
		tenant := &Tenant{}
		err = tx.First(tenant, "id = ?", walletId).Error
		return tenant, err
	}

	name := user.DisplayName
	if name == "" {
		name = user.Username
	}

	tenant := &Tenant{
		Name:    name,
		Slug:    slugFromName(user.Username),
		Status:  TenantStatusEnabled,
		OwnerId: user.Id,
		Quota:   user.Quota,
		Group:   user.Group,
	}
	// UNIFYAPI-FORK: see unifyapi_wallet_move_cache.go.
	if err := bumpWalletMoveAuthVersionTx(tx, user.Id); err != nil {
		return nil, err
	}
	// UNIFYAPI-FORK: shadow balance ledger. The user row was read without a
	// lock, so what it held when zeroed is read again under one.
	ltx := WithLedger(tx, LedgerFor(LedgerReasonWalletMove, "user", user.Id))
	before, haveBefore := lockedLedgerBalance(ltx, LedgerAccountUser, user.Id)
	if err := CreateTenantWithTx(ltx, tenant); err != nil {
		return nil, err
	}

	// Move the balance onto the tenant in the same transaction.
	if err := ltx.Model(&User{}).Where("id = ?", user.Id).
		Updates(map[string]any{"tenant_id": tenant.Id, "quota": 0}).Error; err != nil {
		return nil, err
	}
	ledgerSetBalance(ltx, LedgerAccountUser, user.Id, before, haveBefore, 0)

	return tenant, nil
}

// EnsureTenantForUser is the non-transactional entry point used by the
// registration hook. Returns a nil tenant for staff accounts.
func EnsureTenantForUser(userId int) (*Tenant, error) {
	var tenant *Tenant
	err := DB.Transaction(func(tx *gorm.DB) error {
		created, err := EnsureTenantForUserTx(tx, userId)
		if err != nil {
			return err
		}
		tenant = created
		return nil
	})
	if err != nil {
		return nil, err
	}
	// UNIFYAPI-FORK: see unifyapi_wallet_move_cache.go.
	if tenant != nil {
		publishWalletMove(userId, tenant.Id)
	} else {
		_ = invalidateUserCache(userId)
	}
	return tenant, nil
}

// AddUserToTenant moves an existing user into a tenant, folding their personal
// balance into the tenant's. This is the membership primitive an invite flow
// will call once it exists.
func AddUserToTenant(userId int, tenantId int) error {
	if userId == 0 || tenantId == 0 {
		return errors.New("user id and tenant id are required")
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := tx.First(&user, "id = ?", userId).Error; err != nil {
			return err
		}
		// An operator joining a customer tenant would give them that customer's
		// balance and hide them from the customer list. Refuse loudly rather
		// than silently doing something surprising.
		if IsStaffRole(user.Role) {
			return errors.New("cannot add an operator account to a tenant")
		}
		if user.TenantId == tenantId {
			return nil
		}
		var tenant Tenant
		if err := tx.First(&tenant, "id = ?", tenantId).Error; err != nil {
			return err
		}
		// UNIFYAPI-FORK: see unifyapi_wallet_move_cache.go.
		if err := bumpWalletMoveAuthVersionTx(tx, userId); err != nil {
			return err
		}
		// UNIFYAPI-FORK: shadow balance ledger; the user row is re-read
		// under lock because the read above took none.
		tx = WithLedger(tx, LedgerFor(LedgerReasonWalletMove, "user", userId))
		before, haveBefore := lockedLedgerBalance(tx, LedgerAccountUser, userId)
		if user.Quota != 0 {
			result := tx.Model(&Tenant{}).Where("id = ?", tenantId).
				Update("quota", gorm.Expr("quota + ?", user.Quota))
			if result.Error != nil {
				return result.Error
			}
			recordBillingEntityChange(tx, BillingEntity{UserId: userId, TenantId: tenantId}, int64(user.Quota), result.RowsAffected, nil)
		}
		if err := tx.Model(&User{}).Where("id = ?", userId).
			Updates(map[string]any{"tenant_id": tenantId, "quota": 0}).Error; err != nil {
			return err
		}
		ledgerSetBalance(tx, LedgerAccountUser, userId, before, haveBefore, 0)
		return nil
	})
	if err != nil {
		return err
	}
	publishWalletMove(userId, tenantId) // UNIFYAPI-FORK: see unifyapi_wallet_move_cache.go
	return nil
}

func GetTenantMembers(tenantId int) ([]*User, error) {
	if tenantId == 0 {
		return nil, errors.New("tenant id is empty")
	}
	var users []*User
	err := DB.Where("tenant_id = ?", tenantId).Order("id asc").Find(&users).Error
	return users, err
}

// ---------------------------------------------------------------------------
// Tenant balance
// ---------------------------------------------------------------------------

func GetTenantQuota(tenantId int) (quota int, err error) {
	err = DB.Model(&Tenant{}).Where("id = ?", tenantId).Select("quota").Find(&quota).Error
	return quota, err
}

func increaseTenantQuota(tenantId int, quota int) error {
	return DB.Model(&Tenant{}).Where("id = ?", tenantId).
		Update("quota", gorm.Expr("quota + ?", quota)).Error
}

func decreaseTenantQuota(tenantId int, quota int) error {
	return DB.Model(&Tenant{}).Where("id = ?", tenantId).
		Update("quota", gorm.Expr("quota - ?", quota)).Error
}

func increaseTenantUsedQuota(tenantId int, quota int) error {
	return DB.Model(&Tenant{}).Where("id = ?", tenantId).
		Update("used_quota", gorm.Expr("used_quota + ?", quota)).Error
}
