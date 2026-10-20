// Package availability 做可用性检测：自己直连目标站发最小请求，回答
// "此刻通不通"。
//
// 与 internal/scheduler 的质量检测彼此独立，互不 import。那边经 cctest.ai
// 做掺假/降智判定（小时级，每次烧 credit），这边自己发请求（分钟级，免费）。
// 两个调度器没有共享状态。
package availability

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/redact"
)

// Outcome 是单次探针的四态结果。
//
// 四态而非成功/失败两态，是因为 transport_error 与另外两种失败的归因不同：
// 它可能是我们自己的网络问题。同轮全是 transport_error 时整轮判为探针侧
// 异常，不计入客户看到的可用率（见 state.go 的 round verdict）。
type Outcome string

const (
	// OutcomeOK 2xx 且响应体结构符合预期。
	OutcomeOK Outcome = "ok"
	// OutcomeHTTPError 收到了响应但状态码非 2xx。目标站侧失败。
	OutcomeHTTPError Outcome = "http_error"
	// OutcomeBadResponse 2xx 但响应体不是预期结构（空 content/choices、
	// 非 JSON）。目标站侧失败——通了但没给出可用的回答。
	OutcomeBadResponse Outcome = "bad_response"
	// OutcomeTransportError 没能拿到响应：连接被拒、超时、DNS 失败、
	// context 取消。可能是我们这侧的问题。
	OutcomeTransportError Outcome = "transport_error"
)

// maxErrorMessageBytes 限制错因长度。错因要入库且渲染给管理员，目标站回
// 一个几 MB 的 HTML 错误页时不该整篇进 SQLite。
const maxErrorMessageBytes = 512

// 探针请求体的固定参数。照 docs/probe-contract.md 的实测结果写死。
const (
	// probeMaxTokens 取 1 是最省的形态。实测 claude 侧真截断
	// （stop_reason=max_tokens，output 1 token）；codex 侧目标站忽略此上限
	// （回 11-13 token），这是上游网关行为，改请求体无法解决。
	probeMaxTokens = 1
	// probePrompt 用最短的问候语。内容无关紧要——我们只关心"通不通"，
	// 不关心答得对不对（那是质量检测的事）。
	probePrompt = "hi"

	anthropicVersion = "2023-06-01"
	claudePath       = "/v1/messages"
	codexPath        = "/v1/chat/completions"
)

// Result 是单次探针的结果。
//
// 失败不返回 error——失败是正常的业务结果，要落库、要参与状态机。只有
// "无法发起探针"（模型名归类不出 provider）才返回 error，那是配置错误。
type Result struct {
	Outcome Outcome
	// HTTPStatus 收到响应时的状态码；传输层失败为 0。
	HTTPStatus int
	LatencyMs  int64
	// ErrorMessage 已脱敏且已截断，可直接入库。成功时为空。
	ErrorMessage string
}

// Prober 对目标站发单次最小请求。
//
// 刻意不做重试：连败阈值（fail_threshold）已经承担了抗抖动的职责，探针
// 内部再重试会让"连续失败 2 次"的实际含义变成"连续失败 2×N 次"，阈值
// 失去意义。这与质量侧对平台错误做退避重试的策略相反，是有意的。
type Prober struct {
	targetURL string
	client    *http.Client
}

// NewProber 构造探针。client 由调用方提供，便于测试注入与超时控制。
func NewProber(targetURL string, client *http.Client) *Prober {
	return &Prober{
		targetURL: strings.TrimRight(targetURL, "/"),
		client:    client,
	}
}

// Probe 对一个 (档位, 模型) 组合发一次探针。
//
// timeout 作用于单次请求的完整往返。ctx 取消会让在途请求立即返回，
// 结果是 transport_error——关停时不该让 Wait() 卡住。
func (p *Prober) Probe(ctx context.Context, tier config.Tier, model string, timeout time.Duration) (Result, error) {
	provider, cleanModel, err := config.ResolveProvider(model)
	if err != nil {
		// 归类不出 provider 就无法构造请求。这是配置错误而非探针结果，
		// 不该落库成一次"失败的探针"。
		return Result{}, fmt.Errorf("无法为模型 %q 定出 provider: %w", model, err)
	}

	req, err := p.buildRequest(ctx, provider, cleanModel, tier.SK)
	if err != nil {
		return Result{}, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req = req.WithContext(reqCtx)

	start := time.Now()
	resp, err := p.client.Do(req)
	if err != nil {
		// 没拿到响应：连接被拒、超时、DNS、ctx 取消。延迟仍然记录——
		// 超时场景下它等于 timeout，是有用的信息。
		return Result{
			Outcome:      OutcomeTransportError,
			LatencyMs:    time.Since(start).Milliseconds(),
			ErrorMessage: sanitize(err.Error()),
		}, nil
	}
	defer func() { _ = resp.Body.Close() }()

	// 读满响应体再判定。body 有上界，避免目标站回超大响应时吃满内存。
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	latency := time.Since(start).Milliseconds()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Result{
			Outcome:      OutcomeHTTPError,
			HTTPStatus:   resp.StatusCode,
			LatencyMs:    latency,
			ErrorMessage: sanitize(string(body)),
		}, nil
	}
	if readErr != nil {
		// 2xx 但响应体读不完：连接中断。归到传输层——我们没拿到完整回答。
		return Result{
			Outcome:      OutcomeTransportError,
			HTTPStatus:   resp.StatusCode,
			LatencyMs:    latency,
			ErrorMessage: sanitize(readErr.Error()),
		}, nil
	}

	if msg := validateBody(provider, body); msg != "" {
		return Result{
			Outcome:      OutcomeBadResponse,
			HTTPStatus:   resp.StatusCode,
			LatencyMs:    latency,
			ErrorMessage: sanitize(msg),
		}, nil
	}

	return Result{
		Outcome:    OutcomeOK,
		HTTPStatus: resp.StatusCode,
		LatencyMs:  latency,
	}, nil
}

// maxResponseBytes 限制读取的响应体大小。只用于判断结构是否符合预期，
// 不需要完整内容。
const maxResponseBytes = 64 << 10

// buildRequest 按 provider 构造请求。两套协议的端点、认证头、响应结构
// 都不同，但请求体的字段名一致（实测 codex 侧 max_tokens 与
// max_completion_tokens 都被接受，取前者与 claude 同名）。
func (p *Prober) buildRequest(ctx context.Context, provider, cleanModel, sk string) (*http.Request, error) {
	payload := map[string]any{
		"model":      cleanModel,
		"max_tokens": probeMaxTokens,
		"messages": []map[string]string{
			{"role": "user", "content": probePrompt},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("构造探针请求体: %w", err)
	}

	var path string
	switch provider {
	case config.ProviderClaude:
		path = claudePath
	case config.ProviderCodex:
		path = codexPath
	default:
		// ResolveProvider 只会返回这两种，走到这里说明它变了而这里没跟上。
		return nil, fmt.Errorf("未知 provider %q，无法选择探针端点", provider)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.targetURL+path, bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("构造探针请求: %w", err)
	}
	req.Header.Set("content-type", "application/json")
	if provider == config.ProviderClaude {
		req.Header.Set("x-api-key", sk)
		req.Header.Set("anthropic-version", anthropicVersion)
	} else {
		req.Header.Set("authorization", "Bearer "+sk)
	}
	return req, nil
}

// validateBody 检查 2xx 响应的结构是否符合该 provider 的预期。
// 返回空串表示通过，否则返回判为 bad_response 的原因。
//
// 判据照实测的成功响应形状（docs/probe-contract.md §1）：claude 看
// content 数组，codex 看 choices 数组。只要求非空，不校验内容——
// 内容对不对是质量检测的事。
func validateBody(provider string, body []byte) string {
	if provider == config.ProviderClaude {
		var parsed struct {
			Content []json.RawMessage `json:"content"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return "响应体不是合法 JSON: " + err.Error()
		}
		if len(parsed.Content) == 0 {
			return "响应 content 为空"
		}
		return ""
	}

	var parsed struct {
		Choices []json.RawMessage `json:"choices"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "响应体不是合法 JSON: " + err.Error()
	}
	if len(parsed.Choices) == 0 {
		return "响应 choices 为空"
	}
	return ""
}

// sanitize 把文本整理成可入库的错因：抹凭据，压空白，截断。
//
// 脱敏放在这里而不是落库前，是因为 Result.ErrorMessage 可能经多条路径
// 到达页面（看板、气泡、日志），在出口处逐个脱敏必然漏一处。
func sanitize(s string) string {
	s = redact.Credentials(strings.TrimSpace(s))
	// 错误报文常含换行与连续空白，压成单行便于入库和单行展示。
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxErrorMessageBytes {
		// 按字节截断可能切断多字节字符，故回退到最近的字符边界。
		s = strings.ToValidUTF8(s[:maxErrorMessageBytes], "")
		s += "…（已截断）"
	}
	return s
}
