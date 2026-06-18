package logdegrade

// Rule 类型常量。
const (
	TypeConsecutiveFail = "consecutive_fail"
	TypeWindowFailCount = "window_fail_count"
	TypeCodeRegexWindow = "code_regex_window" // 错误码精确匹配 ∧ content 正则，窗口累计 N 次
)

// Action 常量。
const (
	ActionDisable       = "disable"
	ActionAlert         = "alert"
	ActionNoop          = "noop"
	ActionDisableNotify = "disable_notify" // 禁用渠道 + 必发通知（区别于纯 disable）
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
}

// Probe 是评估器输入的一次"探测点"。
// logdegrade 数据源是错误日志，每条错误日志映射为 Success=false 的 Probe；
// 纯函数评估器保留 Success 字段以忠实复刻 legacy consecutive 语义，便于将来接入全状态日志。
type Probe struct {
	ID      int64
	TS      int64 // 秒级 unix
	Success bool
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
	DetailJSON  string
	CreatedAt   int64
}
