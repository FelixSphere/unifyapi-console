package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/stretchr/testify/require"
)

// TestFormatUserLogsStripsQuotaSaturation verifies the admin-only quota
// saturation marker (nested under other.admin_info) is removed for non-admin
// log views, since formatUserLogs strips the whole admin_info object.
func TestFormatUserLogsStripsQuotaSaturation(t *testing.T) {
	other := common.MapToJsonStr(map[string]interface{}{
		"model_price": 0.004,
		"admin_info": map[string]interface{}{
			"quota_saturation": map[string]interface{}{
				"op":      "QuotaFromDecimal",
				"kind":    "overflow",
				"clamped": common.MaxQuota,
			},
		},
	})
	logs := []*Log{{Other: other}}

	formatUserLogs(logs, 0, true)

	parsed, err := common.StrToMap(logs[0].Other)
	require.NoError(t, err)
	_, hasAdminInfo := parsed["admin_info"]
	require.False(t, hasAdminInfo, "admin_info (and nested quota_saturation) must be stripped for non-admin views")
	// Non-admin billing fields remain visible.
	require.Contains(t, parsed, "model_price")
}

// TestFormatUserLogsHidesWhoTheUpstreamIs verifies a non-admin log view
// carries neither the channel id nor the snapshotted upstream origin: both
// name our supplier, and a customer has already read the upstream's address
// out of their own usage log.
func TestFormatUserLogsHidesWhoTheUpstreamIs(t *testing.T) {
	logs := []*Log{{
		ChannelId:      383,
		ChannelBaseURL: "https://openrouter.ai/api",
		ChannelName:    "OR kimi-k3.1-pro",
		Type:           LogTypeConsume,
	}}

	formatUserLogs(logs, 0, true)

	require.Zero(t, logs[0].ChannelId, "channel id names the route to our supplier")
	require.Empty(t, logs[0].ChannelBaseURL, "channel_base_url is the supplier's address")
	require.Empty(t, logs[0].ChannelName)
}
