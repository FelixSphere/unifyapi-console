/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func runBalanceLedgerTask(t *testing.T, payload any) model.BalanceLedgerTaskResult {
	t.Helper()
	created, err := model.CreateSystemTask(model.SystemTaskTypeBalanceLedger, payload, nil)
	require.NoError(t, err)
	claimed, ok, err := model.ClaimSystemTask(created.ID, model.SystemTaskTypeBalanceLedger, "runner", time.Now().Add(time.Minute).Unix())
	require.NoError(t, err)
	require.True(t, ok)
	balanceLedgerHandler{}.Run(context.Background(), claimed, "runner")
	stored, err := model.GetSystemTaskByTaskID(claimed.TaskID)
	require.NoError(t, err)
	require.Equal(t, model.SystemTaskStatusSucceeded, stored.Status, stored.Error)
	var result model.BalanceLedgerTaskResult
	require.NoError(t, common.UnmarshalJsonStr(stored.Result, &result))
	return result
}

// The first run opens, a later forced run checks, and the root API serves the
// account an operator's SQL moved behind the ledger's back, as a reconcile
// alert.
func TestBalanceLedgerTaskOpensThenReportsAWriteNobodyLedgered(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Tenant{}, &model.TenantCreditGrant{}, &model.Option{},
		&model.BalanceLedgerEntry{}, &model.SystemTask{}, &model.SystemTaskLock{}))
	require.NoError(t, model.RegisterBalanceLedgerCallbacks(db))
	previousDB, previousDelay, previousSwitch := model.DB, balanceLedgerOpeningDelay, model.BalanceLedgerEnabled()
	common.RedisEnabled = false
	model.DB = db
	balanceLedgerOpeningDelay = func() time.Duration { return 0 }
	t.Cleanup(func() {
		model.DB, balanceLedgerOpeningDelay = previousDB, previousDelay
		model.SetBalanceLedgerSwitch(fmt.Sprint(previousSwitch))
	})
	model.SetBalanceLedgerSwitch("false")
	user := &model.User{Username: "u", Password: "x", Status: common.UserStatusEnabled, Quota: 1000, AffCode: "u"}
	require.NoError(t, db.Create(user).Error)

	model.SetBalanceLedgerSwitch("true")
	first := runBalanceLedgerTask(t, nil)
	require.NotNil(t, first.Opening)
	assert.Equal(t, 1, first.Opening.Opened[model.LedgerAccountUser])
	state, err := model.GetBalanceLedgerState()
	require.NoError(t, err)
	assert.Positive(t, state.OpenedAt)

	require.NoError(t, db.Exec("UPDATE users SET quota = 1500 WHERE id = ?", user.Id).Error)
	second := runBalanceLedgerTask(t, balanceLedgerTaskPayload{Check: true})
	require.NotNil(t, second.Check)
	assert.Equal(t, 1, second.Check.MismatchCount)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/balance-ledger/mismatches", nil)
	GetBalanceLedgerMismatches(c)
	var body struct {
		Success bool `json:"success"`
		Data    struct {
			MismatchCount int                           `json:"mismatch_count"`
			Mismatches    []model.BalanceLedgerMismatch `json:"mismatches"`
			Alerts        []struct {
				Severity string `json:"severity"`
				Kind     string `json:"kind"`
				Subject  string `json:"subject"`
			} `json:"alerts"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
	require.True(t, body.Success)
	require.Len(t, body.Data.Mismatches, 1)
	assert.Equal(t, int64(500), body.Data.Mismatches[0].Difference)
	require.Len(t, body.Data.Alerts, 1)
	assert.Equal(t, "critical", body.Data.Alerts[0].Severity)
	assert.Equal(t, "ledger-mismatch", body.Data.Alerts[0].Kind)
	assert.Equal(t, fmt.Sprintf("user:%d", user.Id), body.Data.Alerts[0].Subject)

	// Not due again within the day unless forced.
	third := runBalanceLedgerTask(t, nil)
	assert.Equal(t, "check not due", third.Skipped)

	// The options row flipped off and on in the database: the node that saw
	// it off marked the state, so the next run takes a new opening (which
	// absorbs the earlier SQL edit) instead of checking against the old one.
	require.NoError(t, db.Exec("UPDATE users SET quota = quota + 1 WHERE id = ?", user.Id).Error)
	model.SetBalanceLedgerSwitch("false")
	model.SetBalanceLedgerSwitch("true")
	fourth := runBalanceLedgerTask(t, nil)
	require.NotNil(t, fourth.Opening)
	state, err = model.GetBalanceLedgerState()
	require.NoError(t, err)
	assert.Equal(t, int64(2), state.Epoch)
	assert.False(t, state.Dirty)
	fifth := runBalanceLedgerTask(t, balanceLedgerTaskPayload{Check: true})
	require.NotNil(t, fifth.Check)
	assert.Zero(t, fifth.Check.MismatchCount)
}
