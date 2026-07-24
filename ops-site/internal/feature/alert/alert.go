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

// CaptchaMarkdown RPA 站点登录页检测到验证码告警（供 balance poll job）。
func CaptchaMarkdown(targetName, siteURL string) string {
	return fmt.Sprintf(
		"### 🔐 RPA 登录验证码告警\n\n"+
			"- 站点：**%s**\n"+
			"- 余额页：%s\n\n"+
			"> 系统自动打开标签后检测到验证码，无法自动登录。\n"+
			"> 请登录 browser-rpa 的 noVNC 界面手动完成登录。\n",
		targetName, siteURL)
}

// AuthExpiredMarkdown RPA 站点登录态失效告警（供 balance poll job）。
func AuthExpiredMarkdown(targetName, siteURL string) string {
	return fmt.Sprintf(
		"### 🚨 RPA 登录态失效告警\n\n"+
			"- 站点：**%s**\n"+
			"- 余额页：%s\n\n"+
			"> 系统检测到登录态已失效（跳转到登录页或接口返回 401/403）。\n"+
			"> 请登录 browser-rpa 的 noVNC 界面手动重新登录，或暂停该站点采集。\n",
		targetName, siteURL)
}

// QueryFailedMarkdown 余额采集失败告警（上次成功→本次失败的状态跳变，供 balance poll job）。
func QueryFailedMarkdown(targetName, errMsg string) string {
	return fmt.Sprintf(
		"### ❌ 余额采集失败告警\n\n"+
			"- 站点：**%s**\n"+
			"- 错误：%s\n\n"+
			"> 请检查站点连通性或登录状态，必要时暂停该站点采集。\n",
		targetName, errMsg)
}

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
