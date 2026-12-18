/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const profitLogOther = `{"model_price":0.004,"admin_info":{"use_channel":["7"],"profit":` +
	`{"cost_quota":500,"charged_quota":750,"profit_quota":250,"cost_ratio":0.5,"cost_ratio_source":"channel","sell_ratio":0.75}}}`

// profitLeaks names every field of admin_info.profit; none may reach a
// customer in any form.
var profitLeaks = []string{"profit", "cost_quota", "charged_quota", "profit_quota", "cost_ratio", "sell_ratio"}

// A customer's own log queries -- the usage log page (GetUserLogs) and the
// token-key lookup (GetLogByTokenId) -- carry none of the profit fields.
func TestACustomersLogQueriesCarryNoProfit(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&Log{}, &User{}))
	previousLogDB, previousDB := LOG_DB, DB
	LOG_DB, DB = db, db
	t.Cleanup(func() {
		LOG_DB, DB = previousLogDB, previousDB
		_ = sqlDB.Close()
	})
	require.NoError(t, db.Create(&User{Id: 41, Username: "profit-viewer", AffCode: "profit-viewer"}).Error)
	require.NoError(t, db.Create(&Log{UserId: 41, TokenId: 9, Type: LogTypeConsume, ChannelId: 7, Quota: 750, Other: profitLogOther}).Error)

	byUser, _, err := GetUserLogs(41, LogTypeUnknown, 0, 0, "", "", 0, 10, "", "", "")
	require.NoError(t, err)
	byToken, err := GetLogByTokenId(9, 41)
	require.NoError(t, err)

	for name, logs := range map[string][]*Log{"GetUserLogs": byUser, "GetLogByTokenId": byToken} {
		require.Len(t, logs, 1, name)
		for _, leak := range profitLeaks {
			assert.NotContains(t, logs[0].Other, leak, "%s: %s", name, leak)
		}
		assert.Contains(t, logs[0].Other, "model_price", "%s keeps the customer's own fields", name)
		assert.Equal(t, 750, logs[0].Quota)
	}
}

func TestStripLogProfitKeepsTheRestOfAdminInfo(t *testing.T) {
	logs := []*Log{{Other: profitLogOther}, {Other: `{"admin_info":{"use_channel":["8"]}}`}, {Other: ""}, nil}

	StripLogProfit(logs)

	other, err := common.StrToMap(logs[0].Other)
	require.NoError(t, err)
	adminInfo := other["admin_info"].(map[string]interface{})
	assert.NotContains(t, adminInfo, "profit")
	assert.Contains(t, adminInfo, "use_channel")
	assert.Contains(t, other, "model_price")
	assert.Equal(t, `{"admin_info":{"use_channel":["8"]}}`, logs[1].Other, "a row without profit is left as stored")
	assert.Empty(t, logs[2].Other)
}
