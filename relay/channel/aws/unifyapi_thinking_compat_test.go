package aws

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Measured on production 2026-12-16 (unifyapi-v0.1.217): /v1/chat/completions
// with claude-sonnet-5-5 and reasoning_effort "low", pinned to a Bedrock
// channel, was a 400 from Bedrock ("thinking.type.enabled" is not supported
// for this model. Use "thinking.type.adaptive" and "output_config.effort"),
// while the same request on an Anthropic channel was 200.

func withThinkingModelLists(t *testing.T) {
	t.Helper()
	settings := model_setting.GetClaudeSettings()
	adaptive, unsupported := settings.AdaptiveThinkingModels, settings.AdaptiveThinkingUnsupportedModels
	t.Cleanup(func() {
		settings.AdaptiveThinkingModels = adaptive
		settings.AdaptiveThinkingUnsupportedModels = unsupported
	})
	settings.AdaptiveThinkingModels = []string{"claude-fable-5", "claude-opus-5", "claude-sonnet-5"}
	settings.AdaptiveThinkingUnsupportedModels = []string{"claude-opus-4-5", "claude-sonnet-4-5"}
}

func convertBedrockChat(t *testing.T, model string, effort string, maxTokens uint) *dto.ClaudeRequest {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req := &dto.GeneralOpenAIRequest{
		Model:           model,
		MaxTokens:       &maxTokens,
		ReasoningEffort: effort,
		Messages:        []dto.Message{{Role: "user", Content: "hi"}},
	}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}
	out, err := (&Adaptor{}).ConvertOpenAIRequest(c, info, req)
	require.NoError(t, err)
	claudeReq, ok := out.(*dto.ClaudeRequest)
	require.True(t, ok, "got %T", out)
	return claudeReq
}

// bedrockBody is what InvokeModel is sent for this request on the AK/SK path.
func bedrockBody(t *testing.T, req *dto.ClaudeRequest) map[string]json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(req)
	require.NoError(t, err)
	awsReq, err := formatRequest(bytes.NewReader(raw), http.Header{})
	require.NoError(t, err)
	body, err := json.Marshal(awsReq)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &fields))
	return fields
}

func TestBedrockOpenAIReasoningEffortBecomesAdaptiveOnNewModels(t *testing.T) {
	withThinkingModelLists(t)
	// The plain name and the Bedrock ID a channel's model mapping may send.
	for _, model := range []string{"claude-sonnet-5-5", "global.anthropic.claude-sonnet-5-5"} {
		out := convertBedrockChat(t, model, "low", 4096)
		require.NotNil(t, out.Thinking, model)
		assert.Equal(t, "adaptive", out.Thinking.Type, model)
		assert.Nil(t, out.Thinking.BudgetTokens, model)
		assert.JSONEq(t, `{"effort":"low"}`, string(out.OutputConfig), model)

		body := bedrockBody(t, out)
		assert.JSONEq(t, `{"effort":"low"}`, string(body["output_config"]), model)
		var thinking dto.Thinking
		require.NoError(t, json.Unmarshal(body["thinking"], &thinking), model)
		assert.Equal(t, "adaptive", thinking.Type, model)
	}
}

func TestBedrockOpenAIReasoningEffortStaysEnabledOnOlderModels(t *testing.T) {
	withThinkingModelLists(t)
	// These reject adaptive, so the enabled shape must survive with a budget
	// Anthropic accepts: strictly below max_tokens, even when max_tokens is
	// smaller than the budget the effort word maps to.
	for _, model := range []string{"claude-sonnet-4-5", "claude-opus-4-5", "global.anthropic.claude-sonnet-4-5-20250929-v1:0"} {
		out := convertBedrockChat(t, model, "low", 1000)
		require.NotNil(t, out.Thinking, model)
		assert.Equal(t, "enabled", out.Thinking.Type, model)
		require.NotNil(t, out.Thinking.BudgetTokens, model)
		require.NotNil(t, out.MaxTokens, model)
		assert.Less(t, *out.Thinking.BudgetTokens, int(*out.MaxTokens), model)
		assert.Empty(t, out.OutputConfig, model)
	}
}

func TestBedrockNativeEnabledThinkingBecomesAdaptiveOnNewModels(t *testing.T) {
	withThinkingModelLists(t)
	budget := 2048
	maxTokens := uint(4096)
	req := &dto.ClaudeRequest{
		Model:     "claude-sonnet-5-5",
		MaxTokens: &maxTokens,
		Thinking:  &dto.Thinking{Type: "enabled", BudgetTokens: &budget},
	}
	out, err := (&Adaptor{}).ConvertClaudeRequest(nil, &relaycommon.RelayInfo{}, req)
	require.NoError(t, err)
	claudeReq := out.(*dto.ClaudeRequest)
	require.NotNil(t, claudeReq.Thinking)
	assert.Equal(t, "adaptive", claudeReq.Thinking.Type)
	assert.Equal(t, "high", effortOf(t, claudeReq.OutputConfig))
}

func effortOf(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var cfg dto.OutputConfigForEffort
	require.NoError(t, json.Unmarshal(raw, &cfg))
	return cfg.Effort
}
