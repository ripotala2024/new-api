package logdegrade

import "fmt"

// ExplainRule 把规则参数翻译成人类可读的中文说明，供前台展示，降低误配置风险。
func ExplainRule(r Rule) string {
	scope := "所有渠道"
	if r.ChannelID != 0 {
		scope = fmt.Sprintf("渠道 #%d", r.ChannelID)
	}
	actionText := map[string]string{
		ActionDisable:       "自动禁用该渠道并告警",
		ActionAlert:         "仅发送告警（不禁用）",
		ActionNoop:          "仅记录事件（不告警不禁用）",
		ActionDisableNotify: "自动禁用该渠道并通知",
	}[r.Action]
	if actionText == "" {
		actionText = r.Action
	}
	switch r.Type {
	case TypeConsecutiveFail:
		return fmt.Sprintf("对%s：最近 %d 条请求连续失败时，%s。", scope, r.FailCount, actionText)
	case TypeWindowFailCount:
		return fmt.Sprintf("对%s：最近 %d 秒内失败达到 %d 次时，%s。", scope, r.WindowSec, r.WindowCount, actionText)
	case TypeCodeRegexWindow:
		cond := codeRegexCond(r)
		return fmt.Sprintf("对%s：最近 %d 秒内%s累计达到 %d 次时，%s。", scope, r.WindowSec, cond, r.WindowCount, actionText)
	case TypeFailureRate:
		pct := float64(r.FailRateBp) / 100
		burst := ""
		if r.StatusCodes != "" {
			burst = fmt.Sprintf("且错误码 %s 累计 ≥ %d 次", r.StatusCodes, r.WindowCount)
		}
		return fmt.Sprintf("对渠道 %s：最近 %d 秒内样本 ≥ %d 且失败率 ≥ %.2g%%%s 时，%s。",
			r.ChannelIDs, r.WindowSec, r.MinSamples, pct, burst, actionText)
	default:
		return fmt.Sprintf("未知规则类型 %q。", r.Type)
	}
}

// codeRegexCond 拼接错误码/正则的人类可读条件片段。
func codeRegexCond(r Rule) string {
	var parts []string
	if r.StatusCodes != "" {
		parts = append(parts, fmt.Sprintf("错误码匹配 %s", r.StatusCodes))
	}
	if r.MessageRegex != "" {
		parts = append(parts, fmt.Sprintf("信息匹配正则 /%s/", r.MessageRegex))
	}
	if len(parts) == 0 {
		return "错误日志"
	}
	if len(parts) == 1 {
		return parts[0] + "的错误日志"
	}
	return parts[0] + " 且 " + parts[1] + "的错误日志"
}

// ValidateRule 校验规则参数完整性，返回首个错误（nil 表示合法）。
func ValidateRule(r Rule) error {
	if r.Name == "" {
		return fmt.Errorf("name 必填")
	}
	switch r.Type {
	case TypeConsecutiveFail:
		if r.FailCount <= 0 {
			return fmt.Errorf("consecutive_fail 规则的 fail_count 必须 > 0")
		}
	case TypeWindowFailCount:
		if r.WindowSec <= 0 || r.WindowCount <= 0 {
			return fmt.Errorf("window_fail_count 规则的 window_sec 与 window_count 必须 > 0")
		}
	case TypeCodeRegexWindow:
		if r.WindowSec <= 0 || r.WindowCount <= 0 {
			return fmt.Errorf("code_regex_window 规则的 window_sec 与 window_count 必须 > 0")
		}
		if _, err := compileRegex(r.MessageRegex); err != nil {
			return fmt.Errorf("message_regex 正则编译失败: %w", err)
		}
		if r.StatusCodes == "" && r.MessageRegex == "" {
			return fmt.Errorf("code_regex_window 规则须至少指定 status_codes 或 message_regex 之一")
		}
	case TypeFailureRate:
		if r.WindowSec <= 0 {
			return fmt.Errorf("failure_rate 规则的 window_sec 必须 > 0")
		}
		if r.FailRateBp <= 0 || r.FailRateBp > 10000 {
			return fmt.Errorf("failure_rate 规则的 fail_rate_bp 必须在 (0,10000]")
		}
		if r.MinSamples <= 0 {
			return fmt.Errorf("failure_rate 规则的 min_samples 必须 > 0")
		}
		if len(r.ChannelIDList()) == 0 {
			return fmt.Errorf("failure_rate 规则必须指定渠道白名单 channel_ids")
		}
		if r.StatusCodes != "" && r.WindowCount <= 0 {
			return fmt.Errorf("failure_rate 配置了 status_codes 时 window_count 必须 > 0")
		}
	default:
		return fmt.Errorf("非法规则类型 %q（仅支持 consecutive_fail / window_fail_count / code_regex_window / failure_rate）", r.Type)
	}
	switch r.Action {
	case ActionDisable, ActionAlert, ActionNoop, ActionDisableNotify:
	default:
		return fmt.Errorf("非法处置动作 %q（仅支持 disable / alert / noop / disable_notify）", r.Action)
	}
	return nil
}
