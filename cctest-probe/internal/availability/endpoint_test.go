package availability

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
)

func TestResolveProto_NeverErrorsOnUnclassifiableModels(t *testing.T) {
	// Review Focus 3：这些模型用质量侧的 config.ResolveProvider 会返 error，
	// 而实测它们全部可探通（契约 §2.3：116 个模型里 75 个归类不出）。
	// 可用性探针必须有自己的分流，否则这 75 个模型一个都探不出去。
	for _, m := range []string{
		"gemini-4-argon", "gemini-2.5-pro", "qwen3-max", "qwen-plus",
		"deepseek-v4-pro", "deepseek-flash", "glm-5.3", "kimi-k2.5",
		"grok-4.7", "minimax-m3", "doubao-seed-2.0-pro",
		"mco-4", "mcs-1", "mch-1", "mgg-1", "mog-3",
		"text-embedding-3-small",
	} {
		assert.Equal(t, ProtoChatCompletions, ResolveProto(m), "model=%s", m)
	}
}

func TestResolveProto_ClaudeAndGptGetNativeProtocols(t *testing.T) {
	assert.Equal(t, ProtoAnthropic, ResolveProto("claude-opus-5-5"))
	assert.Equal(t, ProtoAnthropic, ResolveProto("claude-haiku-4-5-20251001"))
	assert.Equal(t, ProtoResponses, ResolveProto("gpt-6.1-sol"))
	assert.Equal(t, ProtoResponses, ResolveProto("codex-auto-review"))

	// gemini 走兼容端点而非原生：原生 generateContent 在该网关返
	// 500 not implemented，四种写法（v1beta/v1 × Bearer/x-goog-api-key）
	// 全部验证过（契约 §2.1）。这不是疏漏。
	assert.Equal(t, ProtoChatCompletions, ResolveProto("gemini-3.5-flash"))
}

// bodyOf 取出请求体的 JSON。
func bodyOf(t *testing.T, g config.Group, model string) (string, map[string]any) {
	t.Helper()
	req, err := BuildProbeRequest(context.Background(), "https://zy.example.com", g, model)
	require.NoError(t, err)
	raw, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	return req.URL.Path, m
}

func TestBuildProbeRequest_PerProtocolShape(t *testing.T) {
	g := config.Group{ID: "g1", SK: "sk-test"}

	tests := []struct {
		model         string
		wantPath      string
		wantTokensKey string
		wantTokens    float64
	}{
		{"claude-opus-5-5", "/v1/messages", "max_tokens", 1},
		{"gpt-6.1-sol", "/v1/responses", "max_output_tokens", 16},
		{"gemini-4-argon", "/v1/chat/completions", "max_tokens", 1},
	}
	for _, tc := range tests {
		t.Run(tc.model, func(t *testing.T) {
			path, body := bodyOf(t, g, tc.model)
			assert.Equal(t, tc.wantPath, path)
			assert.Equal(t, tc.model, body["model"])
			assert.EqualValues(t, tc.wantTokens, body[tc.wantTokensKey])
		})
	}
}

func TestBuildProbeRequest_AuthHeaderPerProtocol(t *testing.T) {
	g := config.Group{ID: "g1", SK: "sk-secret"}

	anth, err := BuildProbeRequest(context.Background(), "https://x", g, "claude-opus-5-5")
	require.NoError(t, err)
	assert.Equal(t, "sk-secret", anth.Header.Get("x-api-key"))
	assert.Equal(t, anthropicVersion, anth.Header.Get("anthropic-version"))
	assert.Empty(t, anth.Header.Get("authorization"), "anthropic 协议不用 Bearer")

	oai, err := BuildProbeRequest(context.Background(), "https://x", g, "gpt-6.1-sol")
	require.NoError(t, err)
	assert.Equal(t, "Bearer sk-secret", oai.Header.Get("authorization"))
	assert.Empty(t, oai.Header.Get("x-api-key"))
}

func TestBuildProbeRequest_ResponsesMinimumIs16(t *testing.T) {
	// 实测：传 1 返 400 integer_below_min_value，下限是 16（契约 §2.2）。
	// 这是三路请求体无法统一成最省形态的唯一原因。
	_, body := bodyOf(t, config.Group{SK: "sk-x"}, "gpt-6.1-sol")
	assert.EqualValues(t, 16, body["max_output_tokens"])
	assert.NotContains(t, body, "max_tokens", "responses 协议没有 max_tokens 字段")
}

func TestBuildProbeRequest_ResponsesUsesInputNotMessages(t *testing.T) {
	_, body := bodyOf(t, config.Group{SK: "sk-x"}, "gpt-6.1-sol")
	assert.Equal(t, probePrompt, body["input"])
	assert.NotContains(t, body, "messages")
}

func TestBuildProbeRequest_TrailingSlashInBaseURL(t *testing.T) {
	// probe.yaml 里的 base_url 可能带尾斜杠，拼出 //v1/messages 会 404。
	req, err := BuildProbeRequest(context.Background(), "https://zy.example.com/",
		config.Group{SK: "sk-x"}, "claude-opus-5-5")
	require.NoError(t, err)
	assert.Equal(t, "/v1/messages", req.URL.Path)
}

func TestValidateBody_EmptyContentIsSuccess(t *testing.T) {
	// Review Focus 4：max_tokens:1 会让成功响应的内容体为空——
	// anthropic 回 content:[]、兼容端点回 content:""（都因截断）。
	// 以"有内容"为判据会把**全部**成功探针判成 bad_response。
	//
	// 实测形状见契约 §3。
	tests := []struct {
		name  string
		proto ProtoKind
		body  string
	}{
		{"anthropic 空 content 数组 + stop_reason=max_tokens", ProtoAnthropic,
			`{"type":"message","role":"assistant","content":[],"stop_reason":"max_tokens"}`},
		{"anthropic 有内容", ProtoAnthropic,
			`{"type":"message","content":[{"type":"text","text":"Hi"}]}`},
		{"兼容端点空 content 串 + finish_reason=length", ProtoChatCompletions,
			`{"choices":[{"index":0,"finish_reason":"length","message":{"role":"assistant","content":""}}]}`},
		{"兼容端点有内容", ProtoChatCompletions,
			`{"choices":[{"message":{"content":"Hi"}}]}`},
		{"responses 完成态", ProtoResponses,
			`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Hi"}]}]}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Empty(t, validateBody(tc.proto, []byte(tc.body)),
				"2xx + 结构符合即成功，不得要求内容非空")
		})
	}
}

func TestValidateBody_StructurallyWrongIsBadResponse(t *testing.T) {
	// 「通了但没给出可用的回答」仍要判失败——否则目标站回个空壳 JSON
	// 也会被当成可用。
	tests := []struct {
		name  string
		proto ProtoKind
		body  string
	}{
		{"anthropic 缺 content 键", ProtoAnthropic, `{"type":"message"}`},
		{"anthropic 非 JSON", ProtoAnthropic, `<html>502 Bad Gateway</html>`},
		{"兼容端点 choices 为空数组", ProtoChatCompletions, `{"choices":[]}`},
		{"兼容端点缺 choices", ProtoChatCompletions, `{"id":"x"}`},
		{"responses 非完成态", ProtoResponses, `{"status":"failed"}`},
		{"responses 缺 output 且非 completed", ProtoResponses, `{"id":"x"}`},
		{"responses 非 JSON", ProtoResponses, `oops`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.NotEmpty(t, validateBody(tc.proto, []byte(tc.body)))
		})
	}
}

func TestValidateBody_AnthropicNullContentIsBad(t *testing.T) {
	// content:null 与 content:[] 不同：前者是结构不对（键在但不是数组），
	// 后者是被 max_tokens 截断的正常成功。
	assert.NotEmpty(t, validateBody(ProtoAnthropic, []byte(`{"type":"message","content":null}`)))
	assert.Empty(t, validateBody(ProtoAnthropic, []byte(`{"type":"message","content":[]}`)))
}

func TestProbe_ResponsesNotImplementedFallsBackToCompat(t *testing.T) {
	// 实机发现（Task 12 验收）：并非所有 gpt-* 都支持 /v1/responses。
	// 部分模型返回 500 convert_request_failed / not implemented——与 gemini
	// 原生路径同一个错误，而它们走 /v1/chat/completions 是 200。
	//
	// 实测 46 个 responses 组合里有 4 个如此。不回退会把它们报成持续故障，
	// 而那是我们的协议选择造成的，不是目标站的问题。
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path == pathResponses {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"code":"convert_request_failed","message":"not implemented"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"length","message":{"content":""}}]}`))
	}))
	defer srv.Close()

	p := NewProber(srv.URL, srv.Client())
	res, err := p.Probe(context.Background(),
		config.Group{ID: "g1", SK: "sk-x"}, "gpt-6-astra", 5*time.Second)
	require.NoError(t, err)

	assert.Equal(t, OutcomeOK, res.Outcome, "回退到兼容端点后应判成功")
	assert.Equal(t, []string{pathResponses, pathChatCompletions}, paths,
		"先试原生，失败后才回退")
}

func TestProbe_ResponsesRealFailureDoesNotFallBack(t *testing.T) {
	// 只对 not implemented 回退。503 无可用渠道是真故障，回退会让它在
	// 兼容端点上再失败一次——两倍的请求换同一个结论。
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"message":"Failed to get available channel"}}`))
	}))
	defer srv.Close()

	p := NewProber(srv.URL, srv.Client())
	res, err := p.Probe(context.Background(),
		config.Group{ID: "g1", SK: "sk-x"}, "gpt-6.1-sol", 5*time.Second)
	require.NoError(t, err)
	assert.Equal(t, OutcomeHTTPError, res.Outcome)
	assert.Equal(t, 503, res.HTTPStatus)
	assert.Equal(t, 1, calls, "真故障不该重试")
}

func TestProbe_ClaudeDoesNotFallBack(t *testing.T) {
	// 回退只针对 responses 协议。anthropic 侧实测全部可用，加回退只会
	// 在真故障时多打一次请求。
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"not implemented"}}`))
	}))
	defer srv.Close()

	p := NewProber(srv.URL, srv.Client())
	_, err := p.Probe(context.Background(),
		config.Group{ID: "g1", SK: "sk-x"}, "claude-opus-5-5", 5*time.Second)
	require.NoError(t, err)
	assert.Equal(t, 1, calls)
}

func TestProbe_ResultCarriesEffectiveProto(t *testing.T) {
	// 回退后 Result 必须带上**实际用成的**协议。
	//
	// 调度器用它填 provider 列，而那一列按 Task 3 的约定记的是探针协议。
	// 若在落库处用 ResolveProto(model) 重算，回退过的组合会记成
	// "responses"——一个对该模型明确失败过的协议，而且管理员在气泡里
	// 看得到。调试"这个 gpt 模型怎么了"的人会被指向错的方向。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == pathResponses {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"code":"convert_request_failed","message":"not implemented"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"length","message":{"content":""}}]}`))
	}))
	defer srv.Close()

	p := NewProber(srv.URL, srv.Client())
	res, err := p.Probe(context.Background(),
		config.Group{ID: "g1", SK: "sk-x"}, "gpt-6-astra", 5*time.Second)
	require.NoError(t, err)
	assert.Equal(t, OutcomeOK, res.Outcome)
	assert.Equal(t, ProtoChatCompletions, res.Proto,
		"回退成功后 Proto 应是实际用成的 chat_completions，不是失败的 responses")
}

func TestProbe_ResultProtoWithoutFallback(t *testing.T) {
	// 没有回退时 Proto 就是首选协议。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"completed","output":[{"type":"message"}]}`))
	}))
	defer srv.Close()

	p := NewProber(srv.URL, srv.Client())
	res, err := p.Probe(context.Background(),
		config.Group{ID: "g1", SK: "sk-x"}, "gpt-6.1-sol", 5*time.Second)
	require.NoError(t, err)
	assert.Equal(t, ProtoResponses, res.Proto)

	res2, err := p.Probe(context.Background(),
		config.Group{ID: "g1", SK: "sk-x"}, "gemini-4-argon", 5*time.Second)
	require.NoError(t, err)
	assert.Equal(t, ProtoChatCompletions, res2.Proto)
}
