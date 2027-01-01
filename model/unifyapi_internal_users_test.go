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
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInternalUserIdsOptionIsCheckedAppliedAndKept(t *testing.T) {
	setupPricingHistoryDB(t)
	require.NoError(t, DB.AutoMigrate(&Option{}))
	t.Cleanup(func() {
		require.NoError(t, operation_setting.UpdateInternalUserIds(""))
		common.OptionMapRWMutex.Lock()
		delete(common.OptionMap, operation_setting.InternalUserIdsOptionKey)
		common.OptionMapRWMutex.Unlock()
	})

	require.NoError(t, UpdateOptionAs("InternalUserIds", "7, 42", "root-admin"))
	assert.True(t, operation_setting.IsInternalUser(42))

	require.Error(t, UpdateOptionAs("InternalUserIds", "7,bob", "root-admin"))
	var stored Option
	require.NoError(t, DB.Where(&Option{Key: "InternalUserIds"}).First(&stored).Error)
	assert.Equal(t, "7, 42", stored.Value, "a refused value is not stored")
	assert.True(t, operation_setting.IsInternalUser(42))

	require.NoError(t, UpdateOptionAs("InternalUserIds", "", "root-admin"))
	assert.False(t, operation_setting.IsInternalUser(42), "clearing the list makes them customers again")

	history, err := ListPricingConfigHistory("InternalUserIds", 0)
	require.NoError(t, err)
	require.Len(t, history, 2)
	assert.Equal(t, "7, 42", history[0].OldValue, "the previous list can be put back")
}

func TestMarkInternalLogProfitRestatesOnlyOurOwnRows(t *testing.T) {
	require.NoError(t, operation_setting.UpdateInternalUserIds("7"))
	t.Cleanup(func() { require.NoError(t, operation_setting.UpdateInternalUserIds("")) })

	free := `{"admin_info":{"profit":{"cost_quota":0,"charged_quota":750,"profit_quota":750}}}`
	noFigures := `{"admin_info":{"use_channel":["8"]}}`
	logs := []*Log{
		{UserId: 7, Other: profitLogOther}, {UserId: 8, Other: profitLogOther},
		{UserId: 7, Other: free}, {UserId: 7, Other: noFigures}, {UserId: 7}, nil,
	}
	MarkInternalLogProfit(logs)

	other, err := common.StrToMap(logs[0].Other)
	require.NoError(t, err)
	adminInfo := other["admin_info"].(map[string]interface{})
	profit := adminInfo["profit"].(map[string]interface{})
	assert.Equal(t, true, profit["internal"])
	assert.EqualValues(t, -500, profit["profit_quota"])
	assert.EqualValues(t, 500, profit["cost_quota"])
	assert.EqualValues(t, 750, profit["charged_quota"])
	assert.Contains(t, adminInfo, "use_channel")
	assert.Contains(t, other, "model_price")

	assert.Equal(t, profitLogOther, logs[1].Other, "a customer's row is left as stored")
	assert.Contains(t, logs[2].Other, `"profit_quota":0`)
	assert.Equal(t, noFigures, logs[3].Other, "an unknown cost stays unknown")
	assert.Empty(t, logs[4].Other)
}
