/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func adminLogsAs(t *testing.T, role int) string {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/log/?p=1&page_size=10", nil)
	c.Set("role", role)
	GetAllLogs(c)
	return w.Body.String()
}

// The admin log list shows a request's profit to root only, the same audience
// as the channel margin columns; another admin keeps the rest of admin_info.
func TestAdminLogListShowsProfitToRootOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	prevDB, prevLogDB := model.DB, model.LOG_DB
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.Channel{}))
	model.DB, model.LOG_DB = db, db
	t.Cleanup(func() {
		model.DB, model.LOG_DB = prevDB, prevLogDB
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, db.Create(&model.Log{UserId: 1, Type: model.LogTypeConsume, Quota: 750,
		Other: `{"admin_info":{"use_channel":["7"],"profit":{"cost_quota":500,"charged_quota":750,"profit_quota":250,"cost_ratio":0.5}}}`}).Error)

	root := adminLogsAs(t, common.RoleRootUser)
	assert.Contains(t, root, `\"profit\"`)
	assert.Contains(t, root, `cost_quota`)

	admin := adminLogsAs(t, common.RoleAdminUser)
	assert.Contains(t, admin, `use_channel`, "the rest of admin_info stays")
	for _, leak := range []string{"profit", "cost_quota", "cost_ratio"} {
		assert.NotContains(t, admin, leak)
	}
}
