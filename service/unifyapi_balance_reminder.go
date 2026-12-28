/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

// UNIFYAPI-FORK: when a large customer's balance falls to 25% of what it was
// after the last top-up, email them at once, then every day until they top up
// or an admin records that they answered (operator request 2026-12-28).
//
// It sends only where UNIFYAPI_RETENTION_EMAIL=on, like the weekly email:
// staging holds production's options and customers' real addresses, so the
// option alone would make both hosts write to the same customer.

import (
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

const (
	balanceReminderPurpose  = "balance-reminder"
	balanceReminderInterval = 10 * time.Minute
	// Follow-ups go out from 10:00 Beijing time; the first one goes at once.
	balanceReminderHour = 10
)

var (
	balanceReminderZone    = time.FixedZone("UTC+8", 8*3600)
	balanceReminderDeliver = SendBrandedEmail
)

// BalanceReminderStatus is one wallet as the reminder sees it now.
type BalanceReminderStatus struct {
	TenantId    int                         `json:"tenant_id"`
	Customer    string                      `json:"customer"`
	Group       string                      `json:"group"`
	Balance     int64                       `json:"balance"`
	Baseline    int64                       `json:"baseline"`
	Percent     float64                     `json:"percent"`
	WeekSpend   int64                       `json:"week_spend"`
	Low         bool                        `json:"low"`
	PausedUntil int64                       `json:"paused_until"`
	Emails      []string                    `json:"emails"`
	NoEmail     []string                    `json:"no_email"` // logins without an address
	ExtraEmails string                      `json:"extra_emails"`
	Sends       []model.BalanceReminderSend `json:"sends"`

	state    model.BalanceReminder
	newTopUp bool
}

func StartBalanceReminderWorker() {
	if !RetentionEmailEnabled() || !common.IsMasterNode {
		return
	}
	go func() {
		time.Sleep(2 * time.Minute) // let the boot finish and options load
		for {
			if system_setting.GetBalanceReminderSettings().Enabled {
				RunBalanceReminders(time.Now())
			}
			time.Sleep(balanceReminderInterval)
		}
	}()
}

// BalanceReminderStatuses measures every wallet in the configured groups. It
// writes nothing.
func BalanceReminderStatuses(now time.Time) ([]BalanceReminderStatus, error) {
	cfg := system_setting.GetBalanceReminderSettings()
	members, err := model.BalanceReminderMembers(cfg.GroupList())
	if err != nil {
		return nil, err
	}
	wallets := map[int][]model.User{}
	var order []int
	for _, u := range members {
		if _, seen := wallets[u.TenantId]; !seen {
			order = append(order, u.TenantId)
		}
		wallets[u.TenantId] = append(wallets[u.TenantId], u)
	}
	out := make([]BalanceReminderStatus, 0, len(order))
	for _, id := range order {
		s, err := measureBalance(id, wallets[id], cfg.Percent, now)
		if err != nil {
			return nil, fmt.Errorf("wallet %d: %w", id, err)
		}
		out = append(out, s)
	}
	return out, nil
}

func measureBalance(tenantId int, members []model.User, percent int, now time.Time) (BalanceReminderStatus, error) {
	s := BalanceReminderStatus{TenantId: tenantId, Group: members[0].Group, Emails: []string{}, NoEmail: []string{}}
	tenant, err := model.GetTenantById(tenantId)
	if err != nil {
		return s, err
	}
	s.Customer, s.Balance = tenant.Name, int64(tenant.Quota)
	if s.state, err = model.GetBalanceReminder(tenantId); err != nil {
		return s, err
	}
	credit, err := model.LatestWalletCredit(tenantId)
	if err != nil {
		return s, err
	}
	if credit != nil && credit.Id != s.state.TopUpId {
		spent, err := model.WalletSpendSince(tenantId, credit.CompleteTime)
		if err != nil {
			return s, err
		}
		// A row an admin saved before the first measurement has no top-up yet;
		// its pause stands.
		if s.state.TopUpId != 0 {
			s.newTopUp, s.state.PausedUntil = true, 0
		}
		s.state.TopUpId, s.state.Baseline = credit.Id, s.Balance+max(spent, 0)
	}
	// A balance raised by a path that leaves no top_ups row.
	s.state.Baseline = max(s.state.Baseline, s.Balance)
	s.Baseline = s.state.Baseline
	if s.Baseline > 0 {
		s.Percent = float64(s.Balance) * 100 / float64(s.Baseline)
		s.Low = s.Balance*100 <= s.Baseline*int64(percent)
	}
	if !s.Low {
		s.state.LowSince = 0
	} else if s.state.LowSince == 0 {
		s.state.LowSince = now.Unix()
	}
	s.PausedUntil, s.ExtraEmails = s.state.PausedUntil, s.state.ExtraEmails
	if s.WeekSpend, err = model.WalletSpendSince(tenantId, now.Add(-7*24*time.Hour).Unix()); err != nil {
		return s, err
	}
	seen := map[string]bool{}
	add := func(email string) {
		email = strings.ToLower(strings.TrimSpace(email))
		if email != "" && !seen[email] {
			seen[email] = true
			s.Emails = append(s.Emails, email)
		}
	}
	for i := range members {
		email := members[i].GetSetting().NotificationEmail
		if email == "" {
			email = members[i].Email
		}
		if email == "" {
			s.NoEmail = append(s.NoEmail, members[i].Username)
		}
		add(email)
	}
	for _, email := range strings.Split(s.ExtraEmails, ",") {
		add(email)
	}
	s.Sends, err = model.ListBalanceReminderSends(tenantId, 20)
	return s, err
}

// RunBalanceReminders is safe to call repeatedly: each address is claimed once
// a day.
func RunBalanceReminders(now time.Time) {
	if common.SMTPServer == "" {
		return
	}
	statuses, err := BalanceReminderStatuses(now)
	if err != nil {
		common.SysError("balance reminder: " + err.Error())
		return
	}
	for i := range statuses {
		s := &statuses[i]
		if err := model.SaveBalanceReminderState(s.state, s.newTopUp); err != nil {
			common.SysError(fmt.Sprintf("balance reminder: wallet %d: %s", s.TenantId, err.Error()))
			continue
		}
		local := now.In(balanceReminderZone)
		startedToday := time.Unix(s.state.LowSince, 0).In(balanceReminderZone).Format(time.DateOnly) == local.Format(time.DateOnly)
		if !s.Low || s.PausedUntil > now.Unix() || (!startedToday && local.Hour() < balanceReminderHour) {
			continue
		}
		day := local.Format(time.DateOnly)
		for _, email := range s.Emails {
			sendBalanceReminder(s, day, email, email, buildBalanceReminder(s))
		}
		if to := system_setting.GetAdminEmailSettings().ReplyTo; to != "" {
			sendBalanceReminder(s, day, "operator:"+to, to, buildBalanceReminderCopy(s))
		}
	}
}

func sendBalanceReminder(s *BalanceReminderStatus, day, claim, to string, msg common.EmailMessage) {
	ok, err := model.ClaimBalanceReminderSend(s.TenantId, day, claim, s.Balance)
	if err == nil && ok {
		if err = balanceReminderDeliver(balanceReminderPurpose, to, msg); err != nil {
			model.RecordBalanceReminderError(s.TenantId, day, claim, err)
		}
	}
	if err != nil {
		common.SysError(fmt.Sprintf("balance reminder: wallet %d: %s", s.TenantId, err.Error()))
	}
}

func balanceReminderDetails(s *BalanceReminderStatus) []common.EmailDetail {
	d := []common.EmailDetail{
		{Label: "Remaining balance", Value: fmt.Sprintf("%s (%.0f%%)", retentionMoney(s.Balance), max(s.Percent, 0))},
		{Label: "Balance after last top-up", Value: retentionMoney(s.Baseline)},
		{Label: "Spend (7 days)", Value: retentionMoney(s.WeekSpend)},
	}
	if s.WeekSpend > 0 && s.Balance > 0 {
		days := s.Balance * 7 / s.WeekSpend
		left := fmt.Sprintf("About %d days at your recent usage", days)
		if days < 1 {
			left = "Less than 1 day at your recent usage"
		} else if days == 1 {
			left = "About 1 day at your recent usage"
		}
		d = append(d, common.EmailDetail{Label: "Estimated time left", Value: left})
	}
	return d
}

func buildBalanceReminder(s *BalanceReminderStatus) common.EmailMessage {
	msg := common.EmailMessage{
		Subject:      fmt.Sprintf("Action needed: %.0f%% of your Unify API balance is left", s.Percent),
		Preheader:    "Please top up to avoid a service interruption.",
		Eyebrow:      "Balance",
		Headline:     "Your balance is running low",
		Intro:        fmt.Sprintf("Hi %s team, your Unify API balance is down to %s. If it runs out, your API requests will stop working. Please top up now, or reply to this email and we will help you add credit.", s.Customer, retentionMoney(s.Balance)),
		CTALabel:     "Top up now",
		CTAURL:       PaymentReturnURL("/wallet"),
		Details:      balanceReminderDetails(s),
		SafetyNote:   "We will remind you every day until you top up or reply to this email.",
		FooterReason: "You get this email because you use a Unify API account with a low balance.",
		ReplyTo:      system_setting.GetAdminEmailSettings().ReplyTo,
	}
	if s.Balance <= 0 {
		msg.Subject = "Your Unify API balance has run out"
		msg.Preheader = "API requests are being refused until you top up."
		msg.Headline = "Your balance has run out"
		msg.Intro = fmt.Sprintf("Hi %s team, your Unify API balance has run out, and your API requests are being refused. Please top up now to restore service, or reply to this email and we will help you add credit.", s.Customer)
	}
	return msg
}

func buildBalanceReminderCopy(s *BalanceReminderStatus) common.EmailMessage {
	to := strings.Join(s.Emails, ", ")
	intro := "The customer was emailed today and will be every day until they top up. If they answered you, open Users > Balance reminders and mark them as replied."
	if to == "" {
		to = "Nobody: no address on file"
		intro = "This customer has NOT been told: no login in the account has an email address. Contact them directly, and add an address in Users > Balance reminders."
	}
	return common.EmailMessage{
		Subject:      fmt.Sprintf("[Low balance] %s: %s left (%.0f%%)", s.Customer, retentionMoney(s.Balance), s.Percent),
		Eyebrow:      "Customer balance",
		Headline:     s.Customer + " is running low",
		Intro:        intro,
		CTALabel:     "Open Users",
		CTAURL:       strings.TrimRight(system_setting.ServerAddress, "/") + "/users",
		Details:      append(balanceReminderDetails(s), common.EmailDetail{Label: "Emailed to", Value: to}),
		FooterReason: "You get this because you are the operator's reply address.",
	}
}

// SendBalanceReminderSample sends a wallet's reminder to the operator's reply
// address only, so the wording can be checked before customers get it.
func SendBalanceReminderSample(tenantId int) (string, error) {
	to := system_setting.GetAdminEmailSettings().ReplyTo
	if to == "" {
		return "", fmt.Errorf("set the Reply-To address in Email templates first")
	}
	statuses, err := BalanceReminderStatuses(time.Now())
	if err != nil {
		return "", err
	}
	for i := range statuses {
		if statuses[i].TenantId == tenantId {
			msg := buildBalanceReminder(&statuses[i])
			msg.Subject = "[Sample] " + msg.Subject
			return to, balanceReminderDeliver(balanceReminderPurpose, to, msg)
		}
	}
	return "", fmt.Errorf("this customer is not in a group that gets reminders")
}
