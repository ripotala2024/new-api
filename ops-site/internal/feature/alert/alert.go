// Package alert 把业务事件渲染成统一钉钉 Markdown，供 balance/logdegrade job 复用。
// 不重建 webhook（复用 P0 notify.DingTalk），不做去重（balance 在状态机层去重、logdegrade 命中即审计）。
package alert

import "fmt"

// BalanceMarkdown 余额跌破阈值告警（供 balance poll job）。
func BalanceMarkdown(targetName string, balance, threshold float64) string {
	return fmt.Sprintf(
		"### ⚠️ 余额不足告警\n\n"+
			"- 站点：**%s**\n"+
			"- 当前余额：**%.2f USD**\n"+
			"- 告警阈值：%.2f USD\n",
		targetName, balance, threshold)
}

// DegradeMarkdown 降级规则命中告警（供 logdegrade scan job）。
func DegradeMarkdown(ruleName string, channelID int64, action string, actual int) string {
	actionText := map[string]string{
		"disable": "已自动禁用渠道",
		"alert":   "仅告警（未禁用）",
		"noop":    "仅记录",
	}[action]
	if actionText == "" {
		actionText = action
	}
	return fmt.Sprintf(
		"### 🔻 渠道降级命中\n\n"+
			"- 规则：**%s**\n"+
			"- 渠道 ID：**%d**\n"+
			"- 失败计数：%d\n"+
			"- 处置：**%s**\n"+
			"> 自动禁用不自动恢复，确认无误后请到渠道页人工恢复。\n",
		ruleName, channelID, actual, actionText)
}
