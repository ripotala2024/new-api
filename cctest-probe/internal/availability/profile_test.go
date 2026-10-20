package availability

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
)

// buildWithProfile 构造一个带指定 profile 的 claude 探针请求。
func buildWithProfile(t *testing.T, profile string) (map[string]string, map[string]any) {
	t.Helper()
	g := config.Group{ID: "tier2-g1", Tier: "tier2", SK: "sk-x", ClientProfile: profile}
	req, err := BuildProbeRequest(context.Background(), "https://zy.example.com", g, "claude-haiku-4-5")
	require.NoError(t, err)

	headers := map[string]string{}
	for k := range req.Header {
		headers[strings.ToLower(k)] = req.Header.Get(k)
	}
	raw, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, json.Unmarshal(raw, &body))
	return headers, body
}

func TestClaudeCodeProfile_AllFourSignals(t *testing.T) {
	// 四项缺一即 400 Client not allowed。逐项加减实测确认过（契约 §4.1）：
	// 只改 User-Agent 命中 1/4，必然失败——这正是 13 种 UA/header 组合
	// 全部被拒的原因，缺的是请求体里那一项。
	headers, body := buildWithProfile(t, config.ClientProfileClaudeCode)

	assert.True(t, strings.HasPrefix(headers["user-agent"], "claude-cli/"),
		"信号 1：UA 前缀必须是 claude-cli/，实得 %q", headers["user-agent"])
	assert.NotEmpty(t, headers["anthropic-beta"], "信号 2：Anthropic-Beta 头必须存在")
	assert.Equal(t, "cli", headers["x-app"], "信号 3")

	meta, ok := body["metadata"].(map[string]any)
	require.True(t, ok, "信号 4：请求体必须有 metadata 对象")
	assert.NotEmpty(t, meta["user_id"], "信号 4：user_id 必须非空")
}

func TestNoProfile_AddsNothing(t *testing.T) {
	// 其余 22 个分组不需要这些信号。无条件带上会在上游调整策略时让
	// 23 个分组同时受影响，也让探针流量更难与真实客户端区分。
	headers, body := buildWithProfile(t, config.ClientProfileNone)

	assert.Empty(t, headers["x-app"])
	assert.Empty(t, headers["anthropic-beta"])
	assert.NotContains(t, body, "metadata")
	// UA 不设置时交给 net/http 默认值，不伪装成 claude-cli。
	assert.False(t, strings.HasPrefix(headers["user-agent"], "claude-cli/"))
}

func TestClaudeCodeProfile_DoesNotAddUnneededFields(t *testing.T) {
	// cc-hub 的探测请求带了 system、tools:[]、content 数组、stream:true、
	// max_tokens:20。实测这些**都不是放行条件**——各自去掉仍返 200
	// （契约 §4.2）。多带只会让探针请求偏离最省形态。
	_, body := buildWithProfile(t, config.ClientProfileClaudeCode)

	assert.NotContains(t, body, "system")
	assert.NotContains(t, body, "tools")
	assert.NotContains(t, body, "stream")
	assert.EqualValues(t, 1, body["max_tokens"], "仍用最省形态，不跟 cc-hub 的 20")
}

func TestClaudeCodeProfile_KeepsBaseAuthHeaders(t *testing.T) {
	// profile 是**附加**而非替换：x-api-key 与 anthropic-version 仍要在，
	// 否则请求连认证都过不了。
	headers, _ := buildWithProfile(t, config.ClientProfileClaudeCode)
	assert.Equal(t, "sk-x", headers["x-api-key"])
	assert.Equal(t, anthropicVersion, headers["anthropic-version"])
}

func TestClaudeCodeProfile_AppliesToCompatProtocolsToo(t *testing.T) {
	// profile 按分组配，而分组里可能混着非 claude 模型。信号要照常加——
	// 上游的客户端检查在分组层面，不区分模型。
	g := config.Group{ID: "tier2-g1", SK: "sk-x", ClientProfile: config.ClientProfileClaudeCode}
	req, err := BuildProbeRequest(context.Background(), "https://x", g, "gemini-4-argon")
	require.NoError(t, err)
	assert.Equal(t, "cli", req.Header.Get("X-App"))

	raw, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, json.Unmarshal(raw, &body))
	assert.Contains(t, body, "metadata")
}

func TestClaudeCodeProfile_MetadataUserIDIsStable(t *testing.T) {
	// 用固定串而非随机值：它只需非空，固定下来便于在目标站日志里辨认
	// 探针流量。随机值会让每条探针看起来像不同用户。
	_, b1 := buildWithProfile(t, config.ClientProfileClaudeCode)
	_, b2 := buildWithProfile(t, config.ClientProfileClaudeCode)
	m1 := b1["metadata"].(map[string]any)
	m2 := b2["metadata"].(map[string]any)
	assert.Equal(t, m1["user_id"], m2["user_id"])
	assert.Equal(t, probeUserID, m1["user_id"])
}
