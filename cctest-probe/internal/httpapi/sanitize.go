package httpapi

import (
	"encoding/json"
	"regexp"

	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// 公开面的失败分类。未登录用户只看到这两类，不给具体错因。
//
// 这个区分是产品底线而非技术细节：platform_error 是我们的监控失效，与服务
// 质量无关；target_error 是我们的站真有问题。把前者显示成"异常"会凭空抹黑
// 自己，把后者显示成"数据缺失"则掩盖了本该被看见的问题。
const (
	// FailureClassNoData 表示没测到（cctest 不可达、额度耗尽、超时）。
	FailureClassNoData = "no_data"
	// FailureClassAbnormal 表示测到了坏结果（目标站报错）。
	FailureClassAbnormal = "abnormal"
)

// RunView 是对外的检测记录视图。
//
// 敏感字段一律用指针 + omitempty：isAdmin=false 时置 nil，序列化后**键整个
// 消失**。这比"置零值"更强——前端拿不到键就不可能误渲染，而零值字段容易被
// 当成"值为 0"而显示出来。
type RunView struct {
	ID       int64  `json:"id"`
	TierID   string `json:"tier_id"`
	Model    string `json:"model"`
	Depth    string `json:"depth"`
	Mode     string `json:"mode"`
	Status   string `json:"status"`
	StartedAt  int64 `json:"started_at"`
	FinishedAt int64 `json:"finished_at,omitempty"`

	VerdictKey string `json:"verdict_key,omitempty"`
	TotalScore *int   `json:"total_score,omitempty"`
	LatencyMs  *int   `json:"latency_ms,omitempty"`

	// SwapSuspected、Attribution、Scores 对两种角色都开放：它们是"我们交付的
	// 是不是真模型"的直接证据，正是公开页作为信任背书的意义所在。
	//
	// Scores 一度被当成管理员专属，但那让公开页只剩一个光秃秃的分数——
	// 看到 82 分却说不出哪一维扣的分，等于要求用户无条件信任这个数字，
	// 与"全量照实"的产品前提相悖。维度名与得分本身不含凭据，可公开。
	SwapSuspected *bool           `json:"swap_suspected,omitempty"`
	Attribution   json.RawMessage `json:"attribution,omitempty"`
	Scores        json.RawMessage `json:"scores,omitempty"`

	// FailureClass 是归并后的失败分类，只在未登录时给。
	FailureClass string `json:"failure_class,omitempty"`

	// 以下仅管理员可见。
	FailureKind      string          `json:"failure_kind,omitempty"`
	ErrorMessage     *string         `json:"error_message,omitempty"`
	ResponseModel    *string         `json:"response_model,omitempty"`
	StreamChannel    *string         `json:"stream_channel,omitempty"`
	NonStreamChannel *string         `json:"non_stream_channel,omitempty"`
	TokenAudit       json.RawMessage `json:"token_audit,omitempty"`
	Provider         string          `json:"provider,omitempty"`
}

// SanitizeRun 是**唯一**允许产出对外检测记录的函数。
//
// 所有返回 run 数据的 handler 都必须经此出口。在每个 handler 里各写一遍
// 字段筛选，漏一处就是一次数据泄漏，而新增端点时漏掉几乎是必然的。
func SanitizeRun(r store.Run, isAdmin bool) RunView {
	v := RunView{
		ID:            r.ID,
		TierID:        r.TierID,
		Model:         r.Model,
		Depth:         r.Depth,
		Mode:          r.Mode,
		Status:        r.Status,
		StartedAt:     r.StartedAt,
		FinishedAt:    r.FinishedAt,
		VerdictKey:    r.VerdictKey,
		TotalScore:    r.TotalScore,
		LatencyMs:     r.LatencyMs,
		SwapSuspected: r.SwapSuspected,
		Attribution:   r.AttributionJSON,
		Scores:        r.ScoresJSON,
	}

	if !isAdmin {
		v.FailureClass = publicFailureClass(r.FailureKind)
		return v
	}

	v.Provider = r.Provider
	v.FailureKind = r.FailureKind
	v.TokenAudit = r.TokenAuditJSON
	// 即便是管理员，错因里的凭据也要脱敏：cctest 转述目标站报文时会带上
	// 我们的 sk，没有理由把它渲染到页面上。
	v.ErrorMessage = optionalString(redactCredentials(r.ErrorMessage))
	v.ResponseModel = optionalString(r.ResponseModel)
	v.StreamChannel = optionalString(r.StreamChannel)
	v.NonStreamChannel = optionalString(r.NonStreamChannel)
	return v
}

// SanitizeRuns 批量脱敏。
func SanitizeRuns(runs []store.Run, isAdmin bool) []RunView {
	out := make([]RunView, 0, len(runs))
	for _, r := range runs {
		out = append(out, SanitizeRun(r, isAdmin))
	}
	return out
}

// publicFailureClass 把三种内部失败类型归并成公开面的两类。
func publicFailureClass(kind string) string {
	switch kind {
	case store.FailurePlatform, store.FailureTimeout:
		return FailureClassNoData
	case store.FailureTarget:
		return FailureClassAbnormal
	default:
		return ""
	}
}

// credentialRe 匹配 sk- 与 cct- 开头的凭据串。
//
// 长度下界取 6 而非更长：这个函数的职责是宁可多抹也不漏。真实凭据长达数十
// 字符，但错误报文里可能出现截断形式，而把一个短串误抹成 [已脱敏] 的代价
// 远小于把真凭据渲染到页面上。
var credentialRe = regexp.MustCompile(`\b(sk|cct)-[A-Za-z0-9_\-]{6,}`)

// redactCredentials 抹掉文本里的 sk / cct- 凭据，保留其余内容。
func redactCredentials(s string) string {
	return credentialRe.ReplaceAllString(s, "[已脱敏]")
}

// optionalString 把空字符串转成 nil，让"没有这个字段"与"字段是空串"可区分。
func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
