package logdegrade

import "fmt"

// EvaluateConsecutiveFail 复刻 _legacy evaluateConsecutiveFail：
// 取最近 failCount 条探测点（probes 须按时间倒序，最新在前），若数量不足返回 nil；
// 仅当这 failCount 条"全部失败"才命中。
func EvaluateConsecutiveFail(rule Rule, channelID int64, latestN []Probe) (*RuleHit, error) {
	if rule.FailCount <= 0 {
		return nil, fmt.Errorf("invalid fail_count for consecutive_fail rule")
	}
	if len(latestN) < rule.FailCount {
		return nil, nil // 记录不足，不触发
	}
	// 只看最近 failCount 条
	window := latestN[:rule.FailCount]
	var failedIDs []int64
	for _, p := range window {
		if !p.Success {
			failedIDs = append(failedIDs, p.ID)
		}
	}
	if len(failedIDs) == rule.FailCount {
		return &RuleHit{
			RuleID: rule.ID, RuleName: rule.Name, ChannelID: channelID, Action: rule.Action,
			Threshold: rule.FailCount, ActualValue: len(failedIDs), ProbeIDs: failedIDs,
		}, nil
	}
	return nil, nil
}

// EvaluateWindowFailCount 复刻 _legacy evaluateWindowFailCount：
// 统计 windowProbes（窗口内全部探测点）中的失败数，失败数 >= windowCount 即命中。
// windowStart 为窗口起点秒级 unix，由调用方算好传入（便于审计与测试）。
func EvaluateWindowFailCount(rule Rule, channelID int64, windowProbes []Probe, windowStart int64) (*RuleHit, error) {
	if rule.WindowSec <= 0 || rule.WindowCount <= 0 {
		return nil, fmt.Errorf("invalid window_sec or window_count for window_fail_count rule")
	}
	var failedIDs []int64
	for _, p := range windowProbes {
		if !p.Success {
			failedIDs = append(failedIDs, p.ID)
		}
	}
	if len(failedIDs) >= rule.WindowCount {
		return &RuleHit{
			RuleID: rule.ID, RuleName: rule.Name, ChannelID: channelID, Action: rule.Action,
			Threshold: rule.WindowCount, ActualValue: len(failedIDs), ProbeIDs: failedIDs,
			WindowStart: windowStart,
		}, nil
	}
	return nil, nil
}
