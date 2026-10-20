package availability

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
)

// capturedRequest 记录探针实际发出的请求，供请求形状断言用。
type capturedRequest struct {
	path    string
	headers http.Header
	body    map[string]any
}

// newTestProber 起一个本地服务器，返回探针与请求记录器。
// handler 决定响应，调用方据此构造各种失败场景。
func newTestProber(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) (*Prober, *capturedRequest) {
	t.Helper()
	captured := &capturedRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.path = r.URL.Path
		captured.headers = r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &captured.body)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return NewProber(srv.URL, srv.Client()), captured
}

func okClaude(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("content-type", "application/json")
	_, _ = w.Write([]byte(`{"content":[{"text":"Hell","type":"text"}],"stop_reason":"max_tokens"}`))
}

// okCodex 回 /v1/responses 的成功形状（实测：status=completed + output[]）。
func okCodex(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("content-type", "application/json")
	_, _ = w.Write([]byte(`{"status":"completed","output":[{"type":"message",` +
		`"content":[{"type":"output_text","text":"Hi"}]}]}`))
}

// okCompat 回 OpenAI 兼容端点的成功形状。注意 content 是**空串**——
// max_tokens:1 截断后的真实样子（契约 §3）。
func okCompat(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("content-type", "application/json")
	_, _ = w.Write([]byte(`{"choices":[{"index":0,"finish_reason":"length",` +
		`"message":{"role":"assistant","content":""}}]}`))
}

// testGroupID / testTierID 是测试统一使用的组合键。
//
// 刻意让 id 与所属档位对得上（tier1 的分组叫 tier1-gX）：对不上的 fixture
// 在读的时候会让人以为分组可以跨档位，而配置校验其实拒绝那种写法。
const (
	testTierID  = "tier1"
	testGroupID = "tier1-g1"
)

// group 构造一个测试分组。既有测试测的是探针的请求形状与结果判定，
// 分组只是凭据与归属的载体。
func group(sk string) config.Group {
	return config.Group{ID: testGroupID, Tier: testTierID, Name: "一档分组一", SK: sk}
}

func TestProbeClaude_RequestShape(t *testing.T) {
	// 请求形状照 docs/probe-contract.md 实测结果写死。偏离即代表
	// 真实目标站会拒绝，而单测仍然会过——故逐字段断言。
	p, cap := newTestProber(t, okClaude)

	res, err := p.Probe(context.Background(), group("sk-secret-aaaaaa"), "claude-sonnet-5-5", 5*time.Second)
	require.NoError(t, err)
	assert.Equal(t, OutcomeOK, res.Outcome)

	assert.Equal(t, "/v1/messages", cap.path)
	assert.Equal(t, "sk-secret-aaaaaa", cap.headers.Get("x-api-key"))
	assert.Equal(t, "2023-06-01", cap.headers.Get("anthropic-version"))
	assert.Equal(t, "application/json", cap.headers.Get("content-type"))
	// claude 协议不该带 Authorization 头。
	assert.Empty(t, cap.headers.Get("authorization"))

	assert.Equal(t, "claude-sonnet-5-5", cap.body["model"])
	assert.EqualValues(t, 1, cap.body["max_tokens"])
	msgs, ok := cap.body["messages"].([]any)
	require.True(t, ok, "messages 必须是数组")
	require.Len(t, msgs, 1)
	m := msgs[0].(map[string]any)
	assert.Equal(t, "user", m["role"])
	assert.Equal(t, "hi", m["content"])
}

func TestProbeCodex_RequestShape(t *testing.T) {
	p, cap := newTestProber(t, okCodex)

	res, err := p.Probe(context.Background(), group("sk-secret-bbbbbb"), "gpt-6.1-sol", 5*time.Second)
	require.NoError(t, err)
	assert.Equal(t, OutcomeOK, res.Outcome)

	// gpt-* 走原生 Responses API，不是 chat/completions（契约 §2）。
	assert.Equal(t, "/v1/responses", cap.path)
	assert.Equal(t, "Bearer sk-secret-bbbbbb", cap.headers.Get("authorization"))
	// responses 协议不该带 anthropic 专属头。
	assert.Empty(t, cap.headers.Get("x-api-key"))
	assert.Empty(t, cap.headers.Get("anthropic-version"))

	assert.Equal(t, "gpt-6.1-sol", cap.body["model"])
	// 字段名与另两路都不同：input 而非 messages，max_output_tokens 而非
	// max_tokens，且下限是 16（传 1 会 400，契约 §2.2）。
	assert.Equal(t, probePrompt, cap.body["input"])
	assert.EqualValues(t, 16, cap.body["max_output_tokens"])
}

func TestProbeOutcomeClassification(t *testing.T) {
	cases := []struct {
		name        string
		model       string
		handler     func(w http.ResponseWriter, r *http.Request)
		wantOutcome Outcome
		wantStatus  int
	}{
		{
			name:        "claude 2xx 且 content 非空 → ok",
			model:       "claude-sonnet-5-5",
			handler:     okClaude,
			wantOutcome: OutcomeOK,
			wantStatus:  200,
		},
		{
			name:        "responses 2xx 且 status=completed → ok",
			model:       "gpt-6.1-sol",
			handler:     okCodex,
			wantOutcome: OutcomeOK,
			wantStatus:  200,
		},
		{
			name:  "401 → http_error",
			model: "gpt-6.1-sol",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(401)
				_, _ = w.Write([]byte(`{"error":{"message":"Invalid token","type":"new_api_error"}}`))
			},
			wantOutcome: OutcomeHTTPError,
			wantStatus:  401,
		},
		{
			name:  "503 model_not_found → http_error",
			model: "gpt-6.1-sol",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(503)
				_, _ = w.Write([]byte(`{"error":{"code":"model_not_found","message":"no available channel"}}`))
			},
			wantOutcome: OutcomeHTTPError,
			wantStatus:  503,
		},
		{
			name:  "claude 2xx 且 content 为空数组 → ok（截断的正常成功）",
			model: "claude-sonnet-5-5",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				// max_tokens:1 下这就是成功的真实样子（契约 §3）。
				// 要求内容非空会把**全部**成功探针判成 bad_response，
				// 可用率归零而服务其实好着。
				_, _ = w.Write([]byte(`{"type":"message","content":[],"stop_reason":"max_tokens"}`))
			},
			wantOutcome: OutcomeOK,
			wantStatus:  200,
		},
		{
			name:  "claude 2xx 但没有 content 键 → bad_response",
			model: "claude-sonnet-5-5",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"id":"msg_x","type":"message"}`))
			},
			wantOutcome: OutcomeBadResponse,
			wantStatus:  200,
		},
		{
			name:  "兼容端点 2xx 但 choices 为空 → bad_response",
			model: "gemini-4-argon",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"choices":[]}`))
			},
			wantOutcome: OutcomeBadResponse,
			wantStatus:  200,
		},
		{
			name:  "2xx 但响应体不是合法 JSON → bad_response",
			model: "gemini-4-argon",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`<html>502 Bad Gateway</html>`))
			},
			wantOutcome: OutcomeBadResponse,
			wantStatus:  200,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := newTestProber(t, tc.handler)
			res, err := p.Probe(context.Background(), group("sk-x-aaaaaa"), tc.model, 5*time.Second)
			require.NoError(t, err, "分类失败不该返回 error，错误信息应落在 Result 里")
			assert.Equal(t, tc.wantOutcome, res.Outcome)
			assert.Equal(t, tc.wantStatus, res.HTTPStatus)
		})
	}
}

func TestProbeTimeoutIsTransportError(t *testing.T) {
	// 超时必须判 transport_error 而非 http_error：前者会参与同轮全失败的
	// probe_side 判定，后者会被当成目标站故障。分错的代价是我们自己的
	// 网络问题被显示成客户的服务故障。
	p, _ := newTestProber(t, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		okCodex(w, nil)
	})
	res, err := p.Probe(context.Background(), group("sk-x-aaaaaa"), "gpt-6.1-sol", 50*time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, OutcomeTransportError, res.Outcome)
	assert.Zero(t, res.HTTPStatus, "传输层失败没有 HTTP 状态码")
}

func TestProbeUnreachableHostIsTransportError(t *testing.T) {
	// 端口上没有监听者 → 连接被拒，属传输层。
	p := NewProber("http://127.0.0.1:1", http.DefaultClient)
	res, err := p.Probe(context.Background(), group("sk-x-aaaaaa"), "gpt-6.1-sol", 2*time.Second)
	require.NoError(t, err)
	assert.Equal(t, OutcomeTransportError, res.Outcome)
	assert.NotEmpty(t, res.ErrorMessage)
}

func TestProbeNeverLeaksSKInErrorMessage(t *testing.T) {
	// 目标站实测不回显凭据，但这只覆盖了当前网关的当前版本。
	// 探针侧必须自己兜住：错因要入库、要渲染给管理员。
	p, _ := newTestProber(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(401)
		// 构造一个会回显凭据的目标站。
		_, _ = w.Write([]byte(`{"error":{"message":"invalid key sk-leaked-999888777 rejected"}}`))
	})
	res, err := p.Probe(context.Background(), group("sk-leaked-999888777"), "gpt-6.1-sol", 5*time.Second)
	require.NoError(t, err)
	assert.NotContains(t, res.ErrorMessage, "sk-leaked-999888777")
	assert.Contains(t, res.ErrorMessage, "[已脱敏]")
}

func TestProbeErrorMessageIsBounded(t *testing.T) {
	// 错因入库，长度要有上界：目标站回一个几 MB 的 HTML 错误页时
	// 不该整篇进 SQLite。
	p, _ := newTestProber(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte(strings.Repeat("x", 100_000)))
	})
	res, err := p.Probe(context.Background(), group("sk-x-aaaaaa"), "gpt-6.1-sol", 5*time.Second)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(res.ErrorMessage), maxErrorMessageBytes+64,
		"错因长度应有上界（允许截断标记的少量余量）")
}

func TestProbeRecordsLatency(t *testing.T) {
	p, _ := newTestProber(t, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(20 * time.Millisecond)
		okCodex(w, nil)
	})
	res, err := p.Probe(context.Background(), group("sk-x-aaaaaa"), "gpt-6.1-sol", 5*time.Second)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, res.LatencyMs, int64(20))
}

func TestProbeLatencyRecordedOnFailure(t *testing.T) {
	// 失败也要记延迟：排障时"立刻 401"与"30 秒后超时"是不同的故障。
	p, _ := newTestProber(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(503)
	})
	res, err := p.Probe(context.Background(), group("sk-x-aaaaaa"), "gpt-6.1-sol", 5*time.Second)
	require.NoError(t, err)
	assert.Equal(t, OutcomeHTTPError, res.Outcome)
	assert.GreaterOrEqual(t, res.LatencyMs, int64(0))
}

func TestProbeHonorsCancelledContext(t *testing.T) {
	// 关停时在途探针要能被打断，否则 Wait() 会卡到超时。
	p, _ := newTestProber(t, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(2 * time.Second)
		okCodex(w, nil)
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := p.Probe(ctx, group("sk-x-aaaaaa"), "gpt-6.1-sol", 5*time.Second)
	require.NoError(t, err)
	assert.Equal(t, OutcomeTransportError, res.Outcome)
}
