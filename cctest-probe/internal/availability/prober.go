// Package availability 做可用性检测：自己直连目标站发最小请求，回答
// "此刻通不通"。
//
// 与 internal/scheduler 的质量检测彼此独立，互不 import。那边经 cctest.ai
// 做掺假/降智判定（小时级，每次烧 credit），这边自己发请求（分钟级，免费）。
// 两个调度器没有共享状态。
package availability

import (
	"context"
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
	// Proto 是**实际用成的**协议，不是按模型名重算的首选协议。
	//
	// 回退过的组合（responses → chat_completions）必须带着真正用成的那个
	// 走：落库处重算会记成一个对该模型失败过的协议，而它是管理员可见的。
	Proto ProtoKind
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

// NewProber 构造探针。
//
// targetURL 必须是 availability.base_url（可用性专用站），**不是**
// config.TargetURL（质量检测站）。两者是不同的站点，装配时传错会让
// 可用性看板报告另一个站的状态，而页面上看不出来。
//
// client 由调用方提供，便于测试注入与超时控制。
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
func (p *Prober) Probe(ctx context.Context, g config.Group, model string, timeout time.Duration) (Result, error) {
	// 协议按模型名前缀定，归类不出的走兼容端点——不返回 error。
	// 这与质量侧 config.ResolveProvider 的语义相反，理由见 ProtoKind 注释。
	proto := ResolveProto(model)

	res, err := p.probeWith(ctx, proto, g, model, timeout)
	if err != nil {
		return Result{}, err
	}

	// responses 协议的回退：并非所有 gpt-* 都支持 /v1/responses，部分模型
	// 返回 500 convert_request_failed / not implemented——与 gemini 原生
	// 路径同一个错误，而它们走兼容端点是 200（实测 46 个组合里 4 个如此）。
	//
	// 不回退会把它们报成持续故障，而那是我们的协议选择造成的，不是目标站
	// 的问题。只对 not implemented 回退：503 无可用渠道是真故障，回退只会
	// 多打一次请求换同一个结论。
	if proto == ProtoResponses && isProtoUnsupported(res) {
		return p.probeWith(ctx, ProtoChatCompletions, g, model, timeout)
	}
	return res, nil
}

// isProtoUnsupported 判断失败是否源自"该协议此模型不支持"。
//
// 判据是 500 加上两个标志之一：错因含 not implemented（大小写不敏感），
// 或网关的稳定错误码 convert_request_failed。
//
// 只认 500——放宽到所有 5xx 会让真实的网关错误也触发回退，那等于把每次
// 失败探针的成本翻倍。503/502/超时都过不了这一关，所以真故障不会被探两次。
//
// 认两个标志而非一个：错因入库前会被压缩并截断到 512 字节（见 sanitize），
// 网关哪天把这句话包得更深、或改成 Not Implemented，单看一个子串就会
// 静默失效——而失效的表现是那几个模型变成持续红色，与真故障同形。
func isProtoUnsupported(res Result) bool {
	if res.Outcome != OutcomeHTTPError || res.HTTPStatus != http.StatusInternalServerError {
		return false
	}
	msg := strings.ToLower(res.ErrorMessage)
	return strings.Contains(msg, "not implemented") ||
		strings.Contains(msg, "convert_request_failed")
}

// probeWith 按指定协议发一次探针。
func (p *Prober) probeWith(ctx context.Context, proto ProtoKind,
	g config.Group, model string, timeout time.Duration) (Result, error) {
	req, err := buildProbeRequestWithProto(ctx, proto, p.targetURL, g, model)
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
			Proto:        proto,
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
			Proto:        proto,
		}, nil
	}
	if readErr != nil {
		// 2xx 但响应体读不完：连接中断。归到传输层——我们没拿到完整回答。
		return Result{
			Outcome:      OutcomeTransportError,
			HTTPStatus:   resp.StatusCode,
			LatencyMs:    latency,
			ErrorMessage: sanitize(readErr.Error()),
			Proto:        proto,
		}, nil
	}

	if msg := validateBody(proto, body); msg != "" {
		return Result{
			Outcome:      OutcomeBadResponse,
			HTTPStatus:   resp.StatusCode,
			LatencyMs:    latency,
			ErrorMessage: sanitize(msg),
			Proto:        proto,
		}, nil
	}

	return Result{
		Outcome:    OutcomeOK,
		HTTPStatus: resp.StatusCode,
		LatencyMs:  latency,
		Proto:      proto,
	}, nil
}

// maxResponseBytes 限制读取的响应体大小。只用于判断结构是否符合预期，
// 不需要完整内容。
const maxResponseBytes = 64 << 10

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
