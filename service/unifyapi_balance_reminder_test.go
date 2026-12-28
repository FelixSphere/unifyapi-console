/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const dollar = 500000

type reminderFixture struct {
	t    *testing.T
	sent []string
	msgs map[string]common.EmailMessage
	fail bool
}

// setupReminder is one wallet: topped up with $100 at noon Beijing time on
// 1 December, held by a login with an address and one without.
func setupReminder(t *testing.T) (*reminderFixture, time.Time) {
	t.Helper()
	setupRetentionTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.TopUp{}))
	require.NoError(t, model.MigrateBalanceReminder())
	cfg, reply := system_setting.GetBalanceReminderSettings(), system_setting.GetAdminEmailSettings()
	prevCfg, prevReply, prevDeliver := *cfg, *reply, balanceReminderDeliver
	t.Cleanup(func() { *cfg, *reply, balanceReminderDeliver = prevCfg, prevReply, prevDeliver })
	*cfg = system_setting.BalanceReminderSettings{Enabled: true, Percent: 25, Groups: " Acme , Other"}
	reply.ReplyTo = "ops@unifyapi.ai"

	f := &reminderFixture{t: t, msgs: map[string]common.EmailMessage{}}
	balanceReminderDeliver = func(_, to string, msg common.EmailMessage) error {
		f.sent, f.msgs[to] = append(f.sent, to), msg
		if f.fail {
			return errors.New("smtp down")
		}
		return nil
	}
	noon := time.Date(2026, 12, 1, 12, 0, 0, 0, balanceReminderZone)
	require.NoError(t, model.DB.Create(&model.Tenant{Id: 3, Name: "Acme", Slug: "acme", Status: 1, Quota: 100 * dollar}).Error)
	f.user("chris", "", "Acme", 3)
	f.user("zen", "Zen@acme.test", "Acme", 3)
	f.topUp(100, noon)
	return f, noon
}

func (f *reminderFixture) user(name, email, group string, tenant int) {
	u := addRetentionUser(f.t, name, email, common.RoleCommonUser, common.UserStatusEnabled, 0, 0)
	require.NoError(f.t, model.DB.Model(u).Updates(map[string]any{"group": group, "tenant_id": tenant}).Error)
}

func (f *reminderFixture) topUp(dollars int, at time.Time) {
	require.NoError(f.t, model.DB.Create(&model.TopUp{UserId: 1, TenantId: 3, CustomerGroup: "Acme", Money: float64(dollars),
		TradeNo: at.String(), PaymentProvider: model.PaymentProviderStripe, Status: common.TopUpStatusSuccess, CompleteTime: at.Unix()}).Error)
}

// balance sets the wallet and logs the matching charge, as a relay call does.
func (f *reminderFixture) balance(dollars, spent int, at time.Time) {
	require.NoError(f.t, model.DB.Model(&model.Tenant{}).Where("id = 3").Update("quota", dollars*dollar).Error)
	if spent > 0 {
		require.NoError(f.t, model.LOG_DB.Create(&model.Log{UserId: 1, TenantId: 3, Type: model.LogTypeConsume, Quota: spent * dollar, CreatedAt: at.Unix()}).Error)
	}
}

func (f *reminderFixture) run(at time.Time) []string {
	f.sent = nil
	RunBalanceReminders(at)
	return f.sent
}

var customerAndOperator = []string{"zen@acme.test", "ops@unifyapi.ai"}

func TestBalanceReminderStartsAt25PercentAndRepeatsDailyUntilTopUp(t *testing.T) {
	f, noon := setupReminder(t)
	f.balance(26, 74, noon.Add(time.Hour))
	assert.Empty(t, f.run(noon.Add(2*time.Hour)), "26% left is not low")

	evening := noon.Add(11 * time.Hour) // 23:00
	f.balance(25, 1, evening)
	assert.Equal(t, customerAndOperator, f.run(evening), "the first email goes at once, whatever the hour")
	assert.Empty(t, f.run(evening.Add(10*time.Minute)), "once a day")

	msg := f.msgs["zen@acme.test"]
	assert.Contains(t, msg.Subject, "25%")
	assert.Contains(t, msg.Intro, "$25.00")
	assert.Contains(t, msg.Intro, "will stop working")
	assert.Equal(t, "ops@unifyapi.ai", msg.ReplyTo)

	assert.Empty(t, f.run(evening.Add(10*time.Hour)), "09:00 the next day is too early")
	assert.Equal(t, customerAndOperator, f.run(evening.Add(11*time.Hour)), "10:00 the next day")

	// $30 more on $25 is a new 100% of $55.
	paid := evening.Add(20 * time.Hour)
	f.topUp(30, paid)
	f.balance(55, 0, paid)
	assert.Empty(t, f.run(paid.Add(24*time.Hour)), "a top-up stops the emails")
	f.balance(13, 42, paid.Add(25*time.Hour))
	assert.Equal(t, customerAndOperator, f.run(paid.Add(48*time.Hour)), "13 of 55 is low again")
}

func TestBalanceReminderMeasuresSpendBeforeItWasSwitchedOn(t *testing.T) {
	f, noon := setupReminder(t)
	f.balance(20, 80, noon.Add(time.Hour))
	require.NoError(t, model.LOG_DB.Create(&model.Log{UserId: 1, TenantId: 3, Type: model.LogTypeRefund, Quota: 5 * dollar, CreatedAt: noon.Add(time.Hour).Unix()}).Error)
	rows, err := BalanceReminderStatuses(noon.Add(2 * time.Hour))
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.EqualValues(t, 95*dollar, rows[0].Baseline, "balance + spend - refunds since the top-up")
	assert.Equal(t, []string{"chris"}, rows[0].NoEmail)
}

func TestBalanceReminderPauseHoldsThenResumes(t *testing.T) {
	f, noon := setupReminder(t)
	f.balance(10, 90, noon.Add(time.Hour))
	require.Len(t, f.run(noon.Add(time.Hour)), 2)
	require.NoError(t, model.SaveBalanceReminderContact(3, noon.Add(72*time.Hour).Unix(), "boss@acme.test"))
	assert.Empty(t, f.run(noon.Add(24*time.Hour)), "the customer replied")
	assert.Equal(t, []string{"zen@acme.test", "boss@acme.test", "ops@unifyapi.ai"}, f.run(noon.Add(73*time.Hour)), "still not topped up")
}

func TestBalanceReminderTellsTheOperatorWhenNobodyCanBeReached(t *testing.T) {
	f, noon := setupReminder(t)
	require.NoError(t, model.DB.Model(&model.User{}).Where("username = ?", "zen").Update("email", "").Error)
	f.balance(0, 100, noon.Add(time.Hour))
	assert.Equal(t, []string{"ops@unifyapi.ai"}, f.run(noon.Add(time.Hour)))
	assert.Contains(t, f.msgs["ops@unifyapi.ai"].Intro, "NOT been told")
}

func TestBalanceReminderSkipsOtherGroupsAndDisabledLogins(t *testing.T) {
	f, noon := setupReminder(t)
	f.user("former", "former@acme.test", "Acme", 3)
	require.NoError(t, model.DB.Model(&model.User{}).Where("username = ?", "former").Update("status", common.UserStatusDisabled).Error)
	require.NoError(t, model.DB.Create(&model.Tenant{Id: 9, Name: "Small", Slug: "small", Status: 1, Quota: 0}).Error)
	f.user("small", "small@x.test", "default", 9)
	f.balance(10, 90, noon.Add(time.Hour))
	assert.Equal(t, customerAndOperator, f.run(noon.Add(time.Hour)))
}

func TestBalanceReminderRetriesAFailedSendThreeTimesADay(t *testing.T) {
	f, noon := setupReminder(t)
	f.balance(10, 90, noon.Add(time.Hour))
	f.fail = true
	total := 0
	for i := range 5 {
		total += len(f.run(noon.Add(time.Hour + time.Duration(i)*10*time.Minute)))
	}
	assert.Equal(t, 6, total, "two addresses, three attempts each")
}

func TestBalanceReminderSaysServiceStoppedWhenTheBalanceIsGone(t *testing.T) {
	f, noon := setupReminder(t)
	f.balance(0, 100, noon.Add(time.Hour))
	f.run(noon.Add(time.Hour))
	assert.Contains(t, f.msgs["zen@acme.test"].Intro, "being refused")
}
