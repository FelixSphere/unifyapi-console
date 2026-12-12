/*
Copyright (C) 2026 FelixSphere

This file is part of a modified version of new-api, distributed under the
GNU Affero General Public License v3.0 or later. See LICENSE and NOTICE.
Upstream: https://github.com/QuantumNous/new-api
Fork changes are catalogued in BRANDING.md (AGPLv3 s.7(c) change marking).
*/
package service

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A supplier credit lot's rate is written under the channel key
// (model/credit_lot.go). A "<channel>:<model>" cost key is for reconciliation
// and must not change what a credit-pool reservation draws: the session and
// the settlement both read the channel's own ratio.
func TestCreditPoolDrawsAtTheChannelRatioWhateverTheModelKeySays(t *testing.T) {
	user, _, pool, grant, _ := setupServiceCreditPool(t)
	require.NoError(t, ratio_setting.UpdateChannelCostRatioByJSONString(`{"900007":0.5,"900007:gpt-4o":0.9}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateChannelCostRatioByJSONString(`{}`)) })

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{
		RequestId: "promo-model-key", UserId: user.Id, OriginModelName: "gpt-4o",
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 900007}, IsPlayground: true,
		CreditPoolId: pool.Id, CreditGrantId: grant.Id,
		PriceData: hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 0.5}},
	}
	require.Nil(t, PreConsumeBilling(ctx, 100, info))
	var pending model.CreditPoolReservation
	require.NoError(t, model.DB.First(&pending, info.CreditReservationId).Error)
	assert.InDelta(t, 0.5, pending.ChannelCostRatio, 1e-9, "reserved at the channel ratio")

	require.NoError(t, info.Billing.Settle(120))
	var settled model.CreditPoolReservation
	require.NoError(t, model.DB.First(&settled, info.CreditReservationId).Error)
	assert.InDelta(t, pending.ChannelCostRatio, settled.ChannelCostRatio, 1e-9, "settled at the same ratio")
}
