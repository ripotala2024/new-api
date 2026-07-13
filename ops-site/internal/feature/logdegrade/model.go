package logdegrade

import (
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// Rule 类型常量。
const (
	TypeConsecutiveFail = "consecutive_fail"
	TypeWindowFailCount = "window_fail_count"
	TypeCodeRegexWindow = "code_regex_window" // 错误码精确匹配 ∧ content 正则，窗口累计 N 次
	TypeFailureRate     = "failure_rate"      // 窗口失败率≥阈值 且 样本量≥下限 且（错误码突发满足或未配）时命中
)

// Action 常量。
const (
	ActionDisable       = "disable"
	ActionAlert         = "alert"
	ActionNoop          = "noop"
	ActionDisableNotify = "disable_notify" // 禁用渠道 + 必发通知（区别于纯 disable）
)

// Event kind 常量。
const (
	EventKindDegrade = "degrade" // 降级触发事件
	EventKindRecover = "recover" // 自动恢复事件
)

// Rule 是降级规则。channel_id=0 表示对所有渠道生效。
type Rule struct {
	ID          int64
	Name        string
	Type        string
	ChannelID   int64
	FailCount   int
	WindowSec   int
	WindowCount int
	Action      string
	Enabled     bool
	CreatedAt   int64

	// 增强字段（code_regex_window 用）。
	StatusCodes  string // 错误码精确匹配，逗号分隔/范围串，如 "429" 或 "500-599"；空=不限
	MessageRegex string // content 正则(RE2)；空=不限
	Priority     int    // 小=先；多规则按此升序，先命中先执行

	// 实时失败率 + 站点白名单增强字段（failure_rate 用）。
	StationID      string // 规则作用站点 id；空=默认站
	ChannelIDs     string // 渠道白名单 CSV，如 "12,15"；failure_rate 必填
	MinSamples     int    // 最小样本量，窗口内 total < 此值不判定
	FailRateBp     int    // 失败率阈值，基点(万分比)，如 3000=30%
	RecoverEnabled bool   // 是否自动恢复
	RecoverWindows int    // 连续 N 个窗口健康才恢复
}

// Probe 是评估器输入的一次"探测点"。
// logdegrade 数据源是错误日志，每条错误日志映射为 Success=false 的 Probe；
// 纯函数评估器保留 Success 字段以忠实复刻 legacy consecutive 语义，便于将来接入全状态日志。
type Probe struct {
	ID      int64
	TS      int64 // 秒级 unix
	Success bool
}

// FailureRateSample 是一个站点+渠道在窗口内的聚合快照（源自 upstream.LogStat）。
type FailureRateSample struct {
	Total      int64
	Failed     int64
	ErrorCodes []upstream.LogStatErrCode // 错误码分布，供错误突发叠加判定
}

// RuleHit 是一次规则命中结果。
type RuleHit struct {
	RuleID      int64
	RuleName    string
	ChannelID   int64
	Action      string
	Threshold   int
	ActualValue int
	ProbeIDs    []int64
	WindowStart int64 // window_fail_count 才有，秒级；0 表示无
}

// Event 是写入 degrade_event 的命中事件。
type Event struct {
	ID          int64
	RuleID      int64
	RuleName    string
	ChannelID   int64
	Action      string
	Threshold   int
	ActualValue int
	StationID   string // 命中事件所属站点
	Kind        string // degrade | recover
	DetailJSON  string
	CreatedAt   int64
}

// ChannelIDList 解析 ChannelIDs CSV 为渠道 id 列表，跳过空白与非法项。
func (r Rule) ChannelIDList() []int64 {
	var out []int64
	for _, tok := range strings.Split(r.ChannelIDs, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		if n, err := strconv.ParseInt(tok, 10, 64); err == nil && n > 0 {
			out = append(out, n)
		}
	}
	return out
}

