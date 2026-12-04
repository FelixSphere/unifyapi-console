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
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestLogRetentionIsNotScheduledUntilTheOptionIsSet(t *testing.T) {
	previous := common.LogRetentionDays
	t.Cleanup(func() { common.LogRetentionDays = previous })
	var handler service.ScheduledSystemTaskHandler = logRetentionHandler{}

	common.LogRetentionDays = 0
	assert.False(t, handler.Enabled(), "0 is the default and means keep forever")
	common.LogRetentionDays = 29
	assert.False(t, handler.Enabled(), "a value the option would refuse never deletes, however it got there")
	common.LogRetentionDays = 180
	assert.True(t, handler.Enabled())
	common.LogRetentionDays = 106752
	assert.False(t, handler.Enabled(), "past the bound is never scheduled")
}

// runLogRetention runs the handler once against a logs table holding a row
// 400 days old, one 100 days old and one from today, and returns the ages in
// days of what is left.
func runLogRetention(t *testing.T, days int) []int {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.User{}, &model.SystemTask{}, &model.SystemTaskLock{}))
	previousDB, previousLogDB, previousDays := model.DB, model.LOG_DB, common.LogRetentionDays
	common.RedisEnabled = false // no test in this binary has a Redis
	model.DB, model.LOG_DB = db, db
	common.LogRetentionDays = days
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.LogRetentionDays = previousDB, previousLogDB, previousDays
		_ = sqlDB.Close()
	})
	now := time.Now().Unix()
	for _, age := range []int64{400, 100, 0} {
		require.NoError(t, db.Create(&model.Log{UserId: 1, Type: model.LogTypeConsume, CreatedAt: now - age*86400, Content: "usage"}).Error)
	}

	logRetentionHandler{}.Run(context.Background(), &model.SystemTask{TaskID: "retention-test"}, "runner")

	var rows []model.Log
	require.NoError(t, db.Where("content = ?", "usage").Order("created_at").Find(&rows).Error)
	ages := make([]int, 0, len(rows))
	for _, row := range rows {
		ages = append(ages, int((now-row.CreatedAt)/86400))
	}
	return ages
}

func TestARetentionRunDeletesOnlyRowsPastTheWindow(t *testing.T) {
	assert.Equal(t, []int{100, 0}, runLogRetention(t, 180))
	assert.Equal(t, []int{0}, runLogRetention(t, 30))
	assert.Equal(t, []int{400, 100, 0}, runLogRetention(t, 3650))
}

// The option's own check refuses these, so they are put straight into the
// variable: the run must not trust that nothing else ever will be.
func TestARetentionRunRefusesAWindowItCannotTrust(t *testing.T) {
	for _, days := range []int{0, 7, 29, -180, 3651, 106752, 200000, 999999} {
		assert.Equal(t, []int{400, 100, 0}, runLogRetention(t, days), "%d days deletes nothing", days)
	}
}
