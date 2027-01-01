/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"encoding/csv"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupOwnUsageDB(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	prevDB, prevLogDB := model.DB, model.LOG_DB
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.Channel{}, &model.User{}, &model.ReconcileSnapshot{}))
	model.DB, model.LOG_DB = db, db
	require.NoError(t, operation_setting.UpdateInternalUserIds("7"))
	t.Cleanup(func() {
		model.DB, model.LOG_DB = prevDB, prevLogDB
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		require.NoError(t, operation_setting.UpdateInternalUserIds(""))
	})
	return db
}

// Root sees our own request as a cost; another admin sees no trace of the
// figures or of the mark; the stored row does not change.
func TestAdminLogListShowsOwnUsageAsCostToRootOnly(t *testing.T) {
	db := setupOwnUsageDB(t)
	stored := `{"admin_info":{"use_channel":["7"],"profit":{"cost_quota":500,"charged_quota":750,"profit_quota":250,"cost_ratio":0.5}}}`
	require.NoError(t, db.Create(&model.Log{UserId: 7, Type: model.LogTypeConsume, Quota: 750, Other: stored}).Error)

	root := adminLogsAs(t, common.RoleRootUser)
	assert.Contains(t, root, `\"internal\":true`)
	assert.Contains(t, root, `\"profit_quota\":-500`)
	assert.Contains(t, root, `\"charged_quota\":750`)

	admin := adminLogsAs(t, common.RoleAdminUser)
	assert.Contains(t, admin, `use_channel`)
	for _, leak := range []string{"profit", "cost_quota", "internal"} {
		assert.NotContains(t, admin, leak)
	}

	var row model.Log
	require.NoError(t, db.First(&row).Error)
	assert.Equal(t, stored, row.Other)
}

func TestReconciliationCSVAppendsOwnUsageColumns(t *testing.T) {
	db := setupOwnUsageDB(t)
	now := time.Now()
	for _, log := range []model.Log{
		{UserId: 5, Username: "customer", Quota: 5_000_000},
		{UserId: 7, Username: "ours", Quota: 9_000_000},
	} {
		log.Type, log.ModelName, log.PromptTokens, log.CreatedAt = model.LogTypeConsume, "gpt-4o", 1_000_000, now.Unix()
		require.NoError(t, db.Create(&log).Error)
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	day := now.Format("2006-01-02")
	c.Request = httptest.NewRequest("GET", "/api/pricing/reconcile.csv?group_by=model&start="+day+"&end="+day, nil)
	ExportReconciliationCSV(c)

	records, err := csv.NewReader(strings.NewReader(w.Body.String())).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 3)
	assert.Equal(t, []string{
		"model", "requests", "prompt_tokens", "cached_tokens", "completion_tokens",
		"revenue_usd", "cost_usd", "margin_usd", "margin_pct", "unpriced_requests", "unpriced_models",
		"internal_requests", "internal_cost_usd", "net_margin_usd", "internal_unpriced_requests", "internal_unpriced_models",
	}, records[0])
	// gpt-4o input lists at $2.50 per 1M tokens.
	assert.Equal(t, []string{
		"total", "1", "1000000", "0", "0", "10.0000", "2.5000", "7.5000", "75.00", "0", "",
		"1", "2.5000", "5.0000", "0", "",
	}, records[2])
}

// A nightly snapshot keeps the customers' figures in its columns; the history
// adds our own use from the stored report, and an older snapshot, whose cost
// already includes it, reads as it always did.
func TestSnapshotHistoryCarriesOwnUsageCost(t *testing.T) {
	db := setupOwnUsageDB(t)
	require.NoError(t, db.Create(&model.ReconcileSnapshot{GroupBy: "model", PeriodStart: "2026-12-02", PeriodEnd: "2026-12-02",
		RevenueUSD: 10, CostUSD: 4, MarginUSD: 6, ReportJSON: `{"total":{"internal_cost_usd":1.5}}`}).Error)
	require.NoError(t, db.Create(&model.ReconcileSnapshot{GroupBy: "model", PeriodStart: "2026-12-01", PeriodEnd: "2026-12-01",
		RevenueUSD: 10, CostUSD: 5.5, MarginUSD: 4.5, ReportJSON: `{"total":{"cost_usd":5.5}}`}).Error)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/pricing/reconcile/snapshots", nil)
	GetReconcileSnapshots(c)

	var response struct {
		Data []struct {
			CostUSD         float64 `json:"cost_usd"`
			InternalCostUSD float64 `json:"internal_cost_usd"`
			NetMarginUSD    float64 `json:"net_margin_usd"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &response))
	require.Len(t, response.Data, 2)
	assert.InDelta(t, 5.5, response.Data[0].CostUSD+response.Data[0].InternalCostUSD, 1e-9)
	assert.InDelta(t, 4.5, response.Data[0].NetMarginUSD, 1e-9)
	assert.InDelta(t, 5.5, response.Data[1].CostUSD+response.Data[1].InternalCostUSD, 1e-9)
	assert.InDelta(t, 4.5, response.Data[1].NetMarginUSD, 1e-9)
}
