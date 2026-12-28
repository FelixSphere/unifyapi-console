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
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// UNIFYAPI-FORK: state of the low-balance reminder to large customers. The
// schedule and the message live in service/unifyapi_balance_reminder.go.

// BalanceReminder is one wallet's reminder state.
type BalanceReminder struct {
	TenantId int `json:"tenant_id" gorm:"primaryKey;autoIncrement:false"`
	// TopUpId is the top_ups row Baseline was measured from.
	TopUpId int `json:"top_up_id"`
	// Baseline is the balance right after that top-up: the 100% mark.
	Baseline int64 `json:"baseline" gorm:"bigint"`
	// LowSince is when the balance crossed the threshold; 0 while it is fine.
	LowSince int64 `json:"low_since" gorm:"bigint"`
	// PausedUntil is set when an admin records that the customer answered.
	PausedUntil int64  `json:"paused_until" gorm:"bigint"`
	ExtraEmails string `json:"extra_emails" gorm:"type:text"` // comma-separated
}

// BalanceReminderSend is one address on one day, claimed before the send so
// that a restart cannot send the same reminder twice.
type BalanceReminderSend struct {
	Id       int    `json:"id"`
	TenantId int    `json:"tenant_id" gorm:"uniqueIndex:idx_balance_reminder_send"`
	Day      string `json:"day" gorm:"type:varchar(10);uniqueIndex:idx_balance_reminder_send"`
	Email    string `json:"email" gorm:"type:varchar(191);uniqueIndex:idx_balance_reminder_send"`
	Balance  int64  `json:"balance" gorm:"bigint"`
	Attempts int    `json:"attempts"`
	Error    string `json:"error" gorm:"type:varchar(255)"`
	SentAt   int64  `json:"sent_at" gorm:"bigint"`
}

const balanceReminderMaxAttempts = 3

func MigrateBalanceReminder() error {
	return DB.AutoMigrate(&BalanceReminder{}, &BalanceReminderSend{})
}

// BalanceReminderMembers is every enabled customer login in the groups that
// shares a wallet. Staff are left out.
func BalanceReminderMembers(groups []string) ([]User, error) {
	var users []User
	if len(groups) == 0 {
		return users, nil
	}
	err := DB.Where(map[string]any{"group": groups}).
		Where("status = ? AND role < ? AND tenant_id > 0", common.UserStatusEnabled, common.RoleAdminUser).
		Order("tenant_id, id").Find(&users).Error
	return users, err
}

func GetBalanceReminder(tenantId int) (BalanceReminder, error) {
	row := BalanceReminder{TenantId: tenantId}
	err := DB.Where("tenant_id = ?", tenantId).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return BalanceReminder{TenantId: tenantId}, nil
	}
	return row, err
}

// SaveBalanceReminderState writes only what the worker owns, so it cannot
// undo an admin's edit made while a run was in progress. A new top-up also
// ends a pause: the next low balance is a new conversation.
func SaveBalanceReminderState(row BalanceReminder, newTopUp bool) error {
	cols := []string{"top_up_id", "baseline", "low_since"}
	if newTopUp {
		row.PausedUntil = 0
		cols = append(cols, "paused_until")
	}
	return DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}},
		DoUpdates: clause.AssignmentColumns(cols),
	}).Create(&row).Error
}

// SaveBalanceReminderContact writes only what an admin owns.
func SaveBalanceReminderContact(tenantId int, pausedUntil int64, extraEmails string) error {
	return DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"paused_until", "extra_emails"}),
	}).Create(&BalanceReminder{TenantId: tenantId, PausedUntil: pausedUntil, ExtraEmails: extraEmails}).Error
}

// LatestWalletCredit is the wallet's newest successful top-up. An operator's
// adjustment counts only when it added money (its Amount is a signed delta).
func LatestWalletCredit(tenantId int) (*TopUp, error) {
	var row TopUp
	err := DB.Where("tenant_id = ? AND status = ?", tenantId, common.TopUpStatusSuccess).
		Where("payment_provider <> ? OR amount > 0", PaymentProviderAdmin).
		Order("complete_time DESC, id DESC").First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &row, err
}

// WalletSpendSince is what a wallet was charged from since on, net of refunds.
func WalletSpendSince(tenantId int, since int64) (int64, error) {
	var spend int64
	err := LOG_DB.Model(&Log{}).
		Select("COALESCE(SUM(CASE WHEN type = ? THEN quota ELSE -quota END), 0)", LogTypeConsume).
		Where("tenant_id = ? AND created_at >= ? AND type IN ?", tenantId, since, []int{LogTypeConsume, LogTypeRefund}).
		Scan(&spend).Error
	return spend, err
}

// ClaimBalanceReminderSend returns true when the caller must send. A send that
// failed can be claimed again, up to three attempts a day.
func ClaimBalanceReminderSend(tenantId int, day, email string, balance int64) (bool, error) {
	now := time.Now().Unix()
	res := DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&BalanceReminderSend{
		TenantId: tenantId, Day: day, Email: email, Balance: balance, Attempts: 1, SentAt: now,
	})
	if res.Error != nil || res.RowsAffected == 1 {
		return res.Error == nil, res.Error
	}
	res = DB.Model(&BalanceReminderSend{}).
		Where("tenant_id = ? AND day = ? AND email = ? AND error <> '' AND attempts < ?", tenantId, day, email, balanceReminderMaxAttempts).
		Updates(map[string]any{"attempts": gorm.Expr("attempts + 1"), "error": "", "sent_at": now, "balance": balance})
	return res.RowsAffected == 1, res.Error
}

func RecordBalanceReminderError(tenantId int, day, email string, sendErr error) {
	msg := []rune(strings.ToValidUTF8(sendErr.Error(), ""))
	if len(msg) > 255 {
		msg = msg[:255]
	}
	if err := DB.Model(&BalanceReminderSend{}).
		Where("tenant_id = ? AND day = ? AND email = ?", tenantId, day, email).
		Update("error", string(msg)).Error; err != nil {
		common.SysError("balance reminder: record error: " + err.Error())
	}
}

func ListBalanceReminderSends(tenantId int, limit int) ([]BalanceReminderSend, error) {
	var rows []BalanceReminderSend
	err := DB.Where("tenant_id = ?", tenantId).Order("id DESC").Limit(limit).Find(&rows).Error
	return rows, err
}
