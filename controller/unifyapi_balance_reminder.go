/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

// GET /api/admin-email/balance-reminders
func GetBalanceReminders(c *gin.Context) {
	rows, err := service.BalanceReminderStatuses(time.Now())
	if err != nil {
		adminEmailFail(c, err.Error())
		return
	}
	adminEmailOK(c, gin.H{
		"settings":      system_setting.GetBalanceReminderSettings(),
		"host_can_send": service.RetentionEmailEnabled() && common.SMTPServer != "",
		"customers":     rows,
	})
}

// PUT /api/admin-email/balance-reminders/settings -- RootAuth.
func UpdateBalanceReminderSettings(c *gin.Context) {
	var req system_setting.BalanceReminderSettings
	if err := c.ShouldBindJSON(&req); err != nil {
		adminEmailFail(c, "invalid request")
		return
	}
	if req.Percent < 1 || req.Percent > 90 {
		adminEmailFail(c, "The threshold must be between 1 and 90 percent")
		return
	}
	groups := strings.Join(req.GroupList(), ",")
	if req.Enabled && groups == "" {
		adminEmailFail(c, "Choose at least one group before turning reminders on")
		return
	}
	// enabled goes last: reminders never start on half-saved settings.
	for _, kv := range [][2]string{
		{"percent", strconv.Itoa(req.Percent)}, {"groups", groups}, {"enabled", strconv.FormatBool(req.Enabled)},
	} {
		if err := model.UpdateOption("balance_reminder."+kv[0], kv[1]); err != nil {
			adminEmailFail(c, err.Error())
			return
		}
	}
	adminEmailOK(c, system_setting.GetBalanceReminderSettings())
}

// PUT /api/admin-email/balance-reminders/:tenant_id {extra_emails, paused_until}
func UpdateBalanceReminderContact(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("tenant_id"))
	var req struct {
		ExtraEmails string `json:"extra_emails"`
		PausedUntil int64  `json:"paused_until"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || id <= 0 {
		adminEmailFail(c, "invalid request")
		return
	}
	if _, err := model.GetTenantById(id); err != nil {
		adminEmailFail(c, err.Error())
		return
	}
	var emails []string
	for _, e := range strings.Split(req.ExtraEmails, ",") {
		if e = strings.TrimSpace(e); e == "" {
			continue
		}
		if !common.IsBareEmailAddress(e) {
			adminEmailFail(c, "Not an email address: "+e)
			return
		}
		emails = append(emails, e)
	}
	if err := model.SaveBalanceReminderContact(id, req.PausedUntil, strings.Join(emails, ",")); err != nil {
		adminEmailFail(c, err.Error())
		return
	}
	adminEmailOK(c, nil)
}

// POST /api/admin-email/balance-reminders/:tenant_id/sample
func SendBalanceReminderSample(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("tenant_id"))
	to, err := service.SendBalanceReminderSample(id)
	if err != nil {
		adminEmailFail(c, err.Error())
		return
	}
	adminEmailOK(c, gin.H{"sent_to": to})
}
