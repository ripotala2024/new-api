// Package cctest 是 cctest.ai 检测 API 的客户端。
//
// # 没有 SDK
//
// cctest.ai 不提供任何语言的 SDK，只有 REST API。本包用标准库 net/http 实现。
//
// # 两段式异步
//
// POST /api/v1/check 扣 1 credit 并返回 taskId；GET /api/v1/check/:taskId
// 免费轮询到 status 为 done 或 error。官方建议 2-3 秒间隔。
//
// # 两套响应体系
//
// attributionOnly（浅测，3 轮）与完整检测（11 轮）的响应结构不同：
//   - 浅测：mode="attribution"，scores 只有 model_attribution 一维，
//     verdictKey 是 attr_match / attr_uncertain，带 attribution 归因对象，
//     没有 tokenAudit
//   - 深测：mode 非 attribution，scores 含 11 维，verdictKey 是
//     official / official_flawed / unofficial / reversed / not_claude
//
// 两者的 total 不可直接比较：深测的 100 是 11 维满分，浅测的 100 只代表归因
// 一维。混在一张趋势图上会得出错误结论。
package cctest

import "encoding/json"

// 任务状态取值。
const (
	StatusPending = "pending"
	StatusRunning = "running"
	StatusDone    = "done"
	StatusError   = "error"
)

// modeAttribution 是浅测的 mode 值，用于区分两套响应体系。
const modeAttribution = "attribution"

// modeFull 是我们给深测补的 mode 值。cctest 深测响应不含 mode 字段，
// 这个值由 DisplayMode() 合成，不来自上游。
const modeFull = "full"

// CheckRequest 是发起检测的请求体。
//
// Provider 不带 omitempty：它必须始终出现。实测表明 cctest 在 provider 缺失
// 时默认按 claude 处理且不看模型名，GPT 模型会静默走错检测流程。
//
// 其余可选字段用 omitempty：发送 attributionOnly:false 可能被理解为"显式要求
// 完整检测"，与"未指定"语义不同。
type CheckRequest struct {
	URL             string `json:"url"`
	APIKey          string `json:"apiKey"`
	Model           string `json:"model"`
	Provider        string `json:"provider"`
	CheckTokenUsage bool   `json:"checkTokenUsage,omitempty"`
	AttributionOnly bool   `json:"attributionOnly,omitempty"`
	Concurrency     int    `json:"concurrency,omitempty"`
}

// AttributionCandidate 是指纹归因的一个候选模型及其概率。
type AttributionCandidate struct {
	Model       string `json:"model"`
	Probability int    `json:"probability"`
}

// Attribution 是浅测返回的指纹归因结论。
//
// SwapSuspected 是 cctest 给出的明确布尔判断，比分数更适合驱动"模型是否被换"
// 的告警：attr_uncertain 只说明置信度不足，不等于判定被换。
type Attribution struct {
	Prediction        string                 `json:"prediction"`
	Probability       int                    `json:"probability"`
	Family            string                 `json:"family"`
	FamilyProbability int                    `json:"familyProbability"`
	ClaimedInBank     bool                   `json:"claimedInBank"`
	UsedOutputs       int                    `json:"usedOutputs"`
	SwapSuspected     bool                   `json:"swapSuspected"`
	Top               []AttributionCandidate `json:"top"`
	Reason            string                 `json:"reason"`
}

// CheckResult 是轮询返回的任务状态与结果。
//
// VerdictKey 不做枚举校验：spec §12 记录了浅测可能存在未观测到的第三种取值，
// 且 cctest 可能新增判定。未知值原样保留，由展示层降级处理。
type CheckResult struct {
	Status string `json:"status"`

	// Mode 与 Provider 只有浅测响应才有（2026-10-19 实测确认）：
	// 浅测返回 mode:"attribution" + provider:"claude"/"codex"，
	// 深测**两个字段都不存在**，故二者在深测结果里恒为空串。
	// 不要据此认为解析出错——IsDeep() 正是靠这个差异判定的。
	Mode          string         `json:"mode"`
	Provider      string         `json:"provider"`
	Step          int            `json:"step"`
	StepName      string         `json:"stepName"`
	Progress      float64        `json:"progress"`
	ExpectedModel string         `json:"expectedModel"`
	ResponseModel string         `json:"responseModel"`
	Scores        map[string]int `json:"scores"`
	VerdictKey    string         `json:"verdictKey"`
	Total         int            `json:"total"`

	StreamChannel    string `json:"streamChannel"`
	NonStreamChannel string `json:"nonStreamChannel"`

	Attribution *Attribution `json:"attribution"`

	// TokenAudit 只在深测存在。保留原始 JSON 而不解析成结构体：其 rows 的
	// 字段由 cctest 决定，解析成固定结构会在他们加字段时丢信息。
	TokenAudit json.RawMessage `json:"tokenAudit"`

	Metrics Metrics `json:"metrics"`

	Error string `json:"error"`

	// LatencyMs 是从 Metrics 提升上来的首字延迟，调用方不必关心嵌套层级。
	// 由 UnmarshalJSON 填充，不参与解析。
	LatencyMs int `json:"-"`

	// Raw 是完整响应原文，供管理员查证与字段集变化时留痕。不参与 JSON 解析。
	Raw json.RawMessage `json:"-"`
}

// Metrics 是 cctest 返回的性能指标。
type Metrics struct {
	LatencyMs int `json:"latencyMs"`
}

// UnmarshalJSON 在标准解析后做两件派生：提升 LatencyMs、保留原文。
// 用别名类型避免递归调用自身。
func (r *CheckResult) UnmarshalJSON(data []byte) error {
	type plain CheckResult
	var p plain
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*r = CheckResult(p)
	r.LatencyMs = r.Metrics.LatencyMs
	r.Raw = append(json.RawMessage(nil), data...)
	return nil
}

// IsTerminal 判断任务是否已结束（无论成败），轮询据此停止。
func (r *CheckResult) IsTerminal() bool {
	return r.Status == StatusDone || r.Status == StatusError
}

// IsDeep 判断这是否为完整检测的结果。
//
// 浅测 mode == "attribution"，深测**不返回 mode 字段**（实测确认），
// 故空串归入深测。判定用 mode 而非 scores 长度：某一维检测失败时
// scores 可能不足 11 项，按长度判会把失败的深测误判成浅测。
func (r *CheckResult) IsDeep() bool {
	return r.Mode != modeAttribution
}

// DisplayMode 返回用于展示与落库的归一化 mode。
//
// 深测的 mode 字段不存在，直接存空串会让历史表出现空白格；
// 这里补成 "full"，与浅测的 "attribution" 对称。
func (r *CheckResult) DisplayMode() string {
	if r.Mode == "" {
		return modeFull
	}
	return r.Mode
}
