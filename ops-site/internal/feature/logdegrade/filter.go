package logdegrade

import "fmt"

// ErrorLog 是从 report.error_logs_recent 拉来的一条错误日志（精简字段）。
type ErrorLog struct {
	ID         int64
	CreatedAt  int64 // 秒级 unix
	ChannelID  int64
	Model      string
	StatusCode int    // 解析自 other.status_code（缺失=0）
	Content    string // 脱敏错误文本，供正则匹配
}

// ErrorLogsToProbes 把错误日志序列映射为失败探测点（Success=false）。
// 入参 logs 须按 created_at 倒序（最新在前），输出保持同序，供 consecutive 评估。
// 语义说明：数据源仅含错误日志(type=5)，故每条都是失败点；这是 D-LOG-1 决策的等价转换：
// window_fail_count 与 legacy 完全等价（数失败数）；consecutive_fail 在"全错日志"下恒满足
// "全部失败"，因此其阈值语义退化为"窗口内错误日志条数 >= failCount"——与 window 类似但无时间窗，
// 仍忠实保留纯函数完整 Success 语义以备将来接入成功/失败混合日志。
func ErrorLogsToProbes(logs []ErrorLog) []Probe {
	probes := make([]Probe, 0, len(logs))
	for _, l := range logs {
		probes = append(probes, Probe{ID: l.ID, TS: l.CreatedAt, Success: false})
	}
	return probes
}

// FilterByChannel 从混合渠道的错误日志里筛出指定 channelID 的子集（保持原序）。
// channelID=0 表示不筛，原样返回。
func FilterByChannel(logs []ErrorLog, channelID int64) []ErrorLog {
	if channelID == 0 {
		return logs
	}
	out := make([]ErrorLog, 0, len(logs))
	for _, l := range logs {
		if l.ChannelID == channelID {
			out = append(out, l)
		}
	}
	return out
}

// DedupKey 降级事件去重键：degrade:{ruleID}:{channelID}。
func DedupKey(ruleID, channelID int64) string {
	return fmt.Sprintf("degrade:%d:%d", ruleID, channelID)
}
