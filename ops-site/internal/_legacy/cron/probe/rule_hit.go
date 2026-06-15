package probe

import "time"

// RuleHit 规则命中结果
type RuleHit struct {
	RuleID    int64
	RuleName  string
	ChannelID int64
	Action    string // disable | alert | noop
	Detail    RuleHitDetail
}

// RuleHitDetail 命中明细（用于 audit_log context）
type RuleHitDetail struct {
	Threshold   int        // 规则阈值
	ActualValue int        // 实际触发值
	ProbeIDs    []int64    // 相关 probe_history ID 列表
	WindowStart *time.Time // 窗口类规则的起始时间（可选）
}
