package logdegrade

import "fmt"

// ExplainRule 把规则参数翻译成人类可读的中文说明，供前台展示，降低误配置风险。
func ExplainRule(r Rule) string {
	scope := "所有渠道"
	if r.ChannelID != 0 {
		scope = fmt.Sprintf("渠道 #%d", r.ChannelID)
	}
	actionText := map[string]string{
		ActionDisable: "自动禁用该渠道并告警",
		ActionAlert:   "仅发送告警（不禁用）",
		ActionNoop:    "仅记录事件（不告警不禁用）",
	}[r.Action]
	if actionText == "" {
		actionText = r.Action
	}
	switch r.Type {
	case TypeConsecutiveFail:
		return fmt.Sprintf("对%s：最近 %d 条请求连续失败时，%s。", scope, r.FailCount, actionText)
	case TypeWindowFailCount:
		return fmt.Sprintf("对%s：最近 %d 秒内失败达到 %d 次时，%s。", scope, r.WindowSec, r.WindowCount, actionText)
	default:
		return fmt.Sprintf("未知规则类型 %q。", r.Type)
	}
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
	default:
		return fmt.Errorf("非法规则类型 %q（仅支持 consecutive_fail / window_fail_count）", r.Type)
	}
	switch r.Action {
	case ActionDisable, ActionAlert, ActionNoop:
	default:
		return fmt.Errorf("非法处置动作 %q（仅支持 disable / alert / noop）", r.Action)
	}
	return nil
}
