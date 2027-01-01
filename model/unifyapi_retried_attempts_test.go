package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestACustomerIsNotShownAFailedAttemptThatWasRetried(t *testing.T) {
	const userID, tokenID = 27010101, 27010102
	status := 400
	row := func(requestID string, logType int, sla interface{}) *Log {
		return &Log{
			UserId: userID, TokenId: tokenID, Type: logType, CreatedAt: common.GetTimestamp(),
			ModelName: "gpt-6.3-astra", RequestId: requestID, Content: "status_code=400, unsupported",
			Other: common.MapToJsonStr(map[string]interface{}{
				"admin_info":  map[string]interface{}{"use_channel": []string{"609"}},
				"sla":         sla,
				"status_code": status,
			}),
		}
	}
	rows := []*Log{
		row("retried", LogTypeError, common.SLAAttemptRecord{Attempt: 1, UpstreamStatus: &status, UpstreamKind: "http_error"}),
		row("retried", LogTypeConsume, common.SLARecord{Final: true, Status: 200, Attempts: 2, Switched: true}),
		row("failed", LogTypeError, common.SLARecord{Final: true, Status: 400, Attempts: 4}),
		row("counter", LogTypeError, map[string]interface{}{"final": false, "aggregate": true, "count": 7}),
		{UserId: userID, TokenId: tokenID, Type: LogTypeError, CreatedAt: common.GetTimestamp(), ModelName: "gpt-6.3-astra", RequestId: "old"},
	}
	for _, r := range rows {
		require.NoError(t, LOG_DB.Create(r).Error)
	}
	t.Cleanup(func() { LOG_DB.Where("user_id = ?", userID).Delete(&Log{}) })

	seen := func(logs []*Log) []string {
		out := []string{}
		for _, l := range logs {
			kind := "ok"
			if l.Type == LogTypeError {
				kind = "error"
			}
			out = append(out, l.RequestId+":"+kind)
		}
		return out
	}
	want := []string{"retried:ok", "failed:error", "counter:error", "old:error"}

	all, total, err := GetUserLogs(userID, LogTypeUnknown, 0, 0, "", "", 0, 10, "", "", "")
	require.NoError(t, err)
	assert.ElementsMatch(t, want, seen(all))
	assert.EqualValues(t, len(want), total)

	errorsOnly, total, err := GetUserLogs(userID, LogTypeError, 0, 0, "", "", 0, 10, "", "", "")
	require.NoError(t, err)
	assert.ElementsMatch(t, want[1:], seen(errorsOnly))
	assert.EqualValues(t, 3, total)

	byToken, err := GetLogByTokenId(tokenID, userID)
	require.NoError(t, err)
	assert.ElementsMatch(t, want, seen(byToken))

	operator, _, err := GetAllLogs(LogTypeError, 0, 0, "gpt-6.3-astra", "", "", 0, 10, 0, "", "retried", "")
	require.NoError(t, err)
	assert.Len(t, operator, 1, "the operator still sees the attempt")
}
