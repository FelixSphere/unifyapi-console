package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runResponsesUsageStream(t *testing.T, events ...string) *dto.Usage {
	t.Helper()
	gin.SetMode(gin.TestMode)
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	var body strings.Builder
	for _, event := range events {
		body.WriteString("data: " + event + "\n\n")
	}
	body.WriteString("data: [DONE]\n\n")

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set(common.RequestIdKey, "responses-incomplete-usage-test")
	info := &relaycommon.RelayInfo{
		OriginModelName: "kimi-k3.1-pro",
		DisablePing:     true,
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "kimi-k3.1-pro"},
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body.String())),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}
	usage, apiErr := OaiResponsesStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	return usage
}

// Reproduces production rows 454925/454926: a reasoning model hit max_output_tokens,
// produced no output_text, and the request was logged with zero tokens and zero quota.
func TestOaiResponsesStreamHandlerBillsIncompleteUsage(t *testing.T) {
	usage := runResponsesUsageStream(t,
		`{"type":"response.created","response":{"status":"in_progress"}}`,
		`{"type":"response.reasoning_text.delta","delta":"thinking"}`,
		`{"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":90,"input_tokens_details":{"cached_tokens":64},"output_tokens":16,"total_tokens":106}}}`,
	)

	assert.Equal(t, 90, usage.PromptTokens)
	assert.Equal(t, 16, usage.CompletionTokens)
	assert.Equal(t, 106, usage.TotalTokens)
	assert.Equal(t, 64, usage.PromptTokensDetails.CachedTokens)
}

func TestOaiResponsesStreamHandlerCompletedUsageUnchanged(t *testing.T) {
	usage := runResponsesUsageStream(t,
		`{"type":"response.output_text.delta","delta":"OK"}`,
		`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":87,"input_tokens_details":{"cached_tokens":0},"output_tokens":62,"total_tokens":149}}}`,
	)

	assert.Equal(t, 87, usage.PromptTokens)
	assert.Equal(t, 62, usage.CompletionTokens)
	assert.Equal(t, 149, usage.TotalTokens)
	assert.Equal(t, 0, usage.PromptTokensDetails.CachedTokens)
}

func TestOaiResponsesStreamHandlerFailedUsageStaysUnbilled(t *testing.T) {
	usage := runResponsesUsageStream(t,
		`{"type":"response.failed","response":{"status":"failed","usage":{"input_tokens":90,"output_tokens":16,"total_tokens":106}}}`,
	)

	assert.Equal(t, 0, usage.PromptTokens)
	assert.Equal(t, 0, usage.CompletionTokens)
}
