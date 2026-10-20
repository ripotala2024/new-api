package availability

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
)

// ProtoKind 是探针用的协议，按模型名前缀决定。
//
// # 为什么不复用 config.ResolveProvider
//
// 那个函数是给质量检测用的：cctest.ai 只认 claude / codex 两类，归类不出
// 就无法发起检测，所以它返回 error。而可用性侧的目标站对**任何**模型都
// 接受 OpenAI 兼容端点——实测 116 个模型里有 75 个（gemini / qwen /
// deepseek / glm / kimi / grok / minimax / doubao / mco / mcs / mch /
// mgg / mog / text-embedding）用 ResolveProvider 会报错，但它们全都能
// 探通（契约 §2.3）。
//
// 用那条规则会让这 75 个模型一个都探不出去，而表现是"配置错误"而非
// "探针失败"——连一条失败记录都不会落库。
type ProtoKind int

const (
	// ProtoChatCompletions 是**默认**：OpenAI 兼容端点，什么模型都收。
	// 零值刻意落在这里，新增模型家族不必改代码。
	ProtoChatCompletions ProtoKind = iota
	// ProtoAnthropic 原生 Messages，claude-* 用。
	ProtoAnthropic
	// ProtoResponses 原生 Responses，gpt-* / codex-* 用。
	ProtoResponses
)

func (p ProtoKind) String() string {
	switch p {
	case ProtoAnthropic:
		return "anthropic"
	case ProtoResponses:
		return "responses"
	default:
		return "chat_completions"
	}
}

// 三路的端点路径。实测形状见契约 §2。
const (
	pathAnthropic       = "/v1/messages"
	pathResponses       = "/v1/responses"
	pathChatCompletions = "/v1/chat/completions"
)

// responsesMinTokens 是 /v1/responses 的 max_output_tokens 下限。
//
// 实测传 1 直接 400：
//
//	{"code":"integer_below_min_value","message":"Invalid 'max_output_tokens':
//	 integer below minimum value. Expected a value >= 16, but got 1 instead."}
//
// 这是三路请求体无法统一成最省形态的唯一原因（契约 §2.2）。
const responsesMinTokens = 16

// ResolveProto 按模型名前缀选协议。
//
// **不返回 error**：这是与 config.ResolveProvider 的关键区别。归类不出的
// 模型走兼容端点，而不是被拒绝。
func ResolveProto(model string) ProtoKind {
	m := strings.TrimSpace(model)
	switch {
	case strings.HasPrefix(m, "claude-"):
		return ProtoAnthropic
	case strings.HasPrefix(m, "gpt-"), strings.HasPrefix(m, "codex-"):
		return ProtoResponses
	default:
		return ProtoChatCompletions
	}
}

// BuildProbeRequest 为一个 (分组, 模型) 构造最小探针请求。
//
// 请求体按协议分三种形状——照实测的最省形态写死，不做可配置：探针的
// 请求形状是契约而非策略，可配置只会让"为什么这个分组探不通"多一个
// 需要排查的变量。
func BuildProbeRequest(ctx context.Context, baseURL string, g config.Group, model string) (*http.Request, error) {
	return buildProbeRequestWithProto(ctx, ResolveProto(model), baseURL, g, model)
}

// buildProbeRequestWithProto 按**指定**协议构造请求。
//
// 单独一个入口是为了支持回退：responses 协议对部分模型返回
// not implemented，此时要用兼容端点重发一次（见 Prober.Probe）。
func buildProbeRequestWithProto(ctx context.Context, proto ProtoKind,
	baseURL string, g config.Group, model string) (*http.Request, error) {
	path, payload := protoShape(proto, model)

	// client_profile 在请求体上也要加字段（metadata.user_id 是四信号之一），
	// 故 profile 必须在 Marshal 之前介入。
	applyProfileBody(payload, g.ClientProfile)

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("构造探针请求体: %w", err)
	}

	url := strings.TrimRight(baseURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("构造探针请求: %w", err)
	}

	req.Header.Set("content-type", "application/json")
	if proto == ProtoAnthropic {
		req.Header.Set("x-api-key", g.SK)
		req.Header.Set("anthropic-version", anthropicVersion)
	} else {
		req.Header.Set("authorization", "Bearer "+g.SK)
	}
	applyProfileHeaders(req, g.ClientProfile)

	return req, nil
}

// protoShape 返回该协议的端点路径与请求体骨架。
func protoShape(proto ProtoKind, model string) (string, map[string]any) {
	switch proto {
	case ProtoAnthropic:
		return pathAnthropic, map[string]any{
			"model":      model,
			"max_tokens": probeMaxTokens,
			"messages": []map[string]string{
				{"role": "user", "content": probePrompt},
			},
		}
	case ProtoResponses:
		// 字段名与另两路都不同：input 而非 messages，
		// max_output_tokens 而非 max_tokens。
		return pathResponses, map[string]any{
			"model":             model,
			"input":             probePrompt,
			"max_output_tokens": responsesMinTokens,
		}
	default:
		return pathChatCompletions, map[string]any{
			"model":      model,
			"max_tokens": probeMaxTokens,
			"messages": []map[string]string{
				{"role": "user", "content": probePrompt},
			},
		}
	}
}

// validateBody 检查 2xx 响应的结构是否符合该协议的预期。
// 返回空串表示通过，否则返回判为 bad_response 的原因。
//
// # 判据是"结构符合"，不是"内容非空"
//
// max_tokens:1 会让响应在内容产出前就被截断，于是**成功**响应的内容体
// 常常是空的（契约 §3）：
//
//	anthropic      content: []        stop_reason: "max_tokens"
//	兼容端点        content: ""        finish_reason: "length"
//
// 以"有内容"为判据会把全部成功探针判成 bad_response，可用率归零而服务
// 其实好着。所以这里只看键是否存在、类型是否对。
//
// 内容对不对是质量检测的事，不是这里的事。
func validateBody(proto ProtoKind, body []byte) string {
	switch proto {
	case ProtoAnthropic:
		var parsed struct {
			Content *[]json.RawMessage `json:"content"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return "响应体不是合法 JSON: " + err.Error()
		}
		// 指针区分三态：缺键 / null（结构不对）与 []（截断的正常成功）。
		if parsed.Content == nil {
			return "响应缺少 content 字段"
		}
		return ""

	case ProtoResponses:
		var parsed struct {
			Status string            `json:"status"`
			Output []json.RawMessage `json:"output"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return "响应体不是合法 JSON: " + err.Error()
		}
		// completed 是实测的成功态。另有 incomplete 等中间态，对"通不通"
		// 而言它们也算通——但 output 必须在，否则是个空壳。
		if parsed.Status == "completed" || len(parsed.Output) > 0 {
			return ""
		}
		return "响应 status=" + parsed.Status + " 且无 output"

	default:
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
}
