// Package alert 把业务事件渲染成统一钉钉 Markdown，供 balance/logdegrade job 复用。
// 不重建 webhook（复用 P0 notify.DingTalk）；收敛去重由 datasource.alertGate 负责，
// 本包只在文案尾部渲染第 N/3 报次序（seq<=0 时不加，兼容 gate 降级路径）。
package alert

import "fmt"

// BalanceMarkdown 余额跌破阈值告警（供 balance poll job）。seq 为收敛次序 1..3。
func BalanceMarkdown(targetName string, balance, threshold float64, seq int) string {
	return fmt.Sprintf(
		"### ⚠️ 余额不足告警\n\n"+
			"- 站点：**%s**\n"+
			"- 当前余额：**%.2f USD**\n"+
			"- 告警阈值：%.2f USD\n",
		targetName, balance, threshold) + throttleFooter(seq)
}

// CaptchaMarkdown RPA 站点登录页检测到验证码告警（供 balance poll job）。
func CaptchaMarkdown(targetName, siteURL string, seq int) string {
	return fmt.Sprintf(
		"### 🔐 RPA 登录验证码告警\n\n"+
			"- 站点：**%s**\n"+
			"- 余额页：%s\n\n"+
			"> 系统自动打开标签后检测到验证码，无法自动登录。\n"+
			"> 请登录 browser-rpa 的 noVNC 界面手动完成登录。\n",
		targetName, siteURL) + throttleFooter(seq)
}

// AuthExpiredMarkdown RPA 站点登录态失效告警（供 balance poll job）。
func AuthExpiredMarkdown(targetName, siteURL string, seq int) string {
	return fmt.Sprintf(
		"### 🚨 RPA 登录态失效告警\n\n"+
			"- 站点：**%s**\n"+
			"- 余额页：%s\n\n"+
			"> 系统检测到登录态已失效（跳转到登录页或接口返回 401/403）。\n"+
			"> 请登录 browser-rpa 的 noVNC 界面手动重新登录，或暂停该站点采集。\n",
		targetName, siteURL) + throttleFooter(seq)
}

// QueryFailedMarkdown 余额采集失败告警（供 balance poll job）。
func QueryFailedMarkdown(targetName, errMsg string, seq int) string {
	return fmt.Sprintf(
		"### ❌ 余额采集失败告警\n\n"+
			"- 站点：**%s**\n"+
			"- 错误：%s\n\n"+
			"> 请检查站点连通性或登录状态，必要时暂停该站点采集。\n",
		targetName, errMsg) + throttleFooter(seq)
}

// throttleFooter 渲染收敛次序尾注；seq<=0（次序未知/降级）不加。
func throttleFooter(seq int) string {
	if seq <= 0 {
		return ""
	}
	return fmt.Sprintf("\n> 第 %d/3 次提醒，此后静默至恢复或人工确认。\n", seq)
}

// UserBalanceMarkdown 主站用户额度跌破阈值告警（供 userbalance poll job）。seq 为收敛次序 1..3。
// balance/threshold 是调用方按站点显示口径格式化好的金额文本（如 "¥8,026.58"），
// 本模板只排版不换算——货币口径归属业务数据，不该散落到通用告警模板里。
// 与 BalanceMarkdown 的区别：那个是 ops 在上游供应商的账户余额，这个是主站自己的用户额度。
func UserBalanceMarkdown(stationName, username, balance, threshold string, seq int) string {
	return fmt.Sprintf(
		"### ⚠️ 用户额度不足告警\n\n"+
			"- 站点：**%s**\n"+
			"- 用户：**%s**\n"+
			"- 剩余额度：**%s**\n"+
			"- 告警阈值：%s\n",
		stationName, username, balance, threshold) + throttleFooter(seq)
}

// TokenBalanceMarkdown 主站令牌额度跌破阈值告警（供 userbalance poll job）。seq 为收敛次序 1..3。
func TokenBalanceMarkdown(stationName, tokenName, owner, balance, threshold string, seq int) string {
	return fmt.Sprintf(
		"### ⚠️ 令牌额度不足告警\n\n"+
			"- 站点：**%s**\n"+
			"- 令牌：**%s**\n"+
			"- 所属用户：%s\n"+
			"- 剩余额度：**%s**\n"+
			"- 告警阈值：%s\n",
		stationName, tokenName, owner, balance, threshold) + throttleFooter(seq)
}

// TokenExpiryMarkdown 主站令牌临期/已过期告警（供 userbalance poll job）。seq 为收敛次序 1..3。
// expired=true 表示已过期，false 表示还有 daysLeft 天到期。
func TokenExpiryMarkdown(stationName, tokenName, owner, expireAt string, daysLeft int, expired bool, seq int) string {
	if expired {
		return fmt.Sprintf(
			"### 🚫 令牌已过期\n\n"+
				"- 站点：**%s**\n"+
				"- 令牌：**%s**\n"+
				"- 所属用户：%s\n"+
				"- 过期时间：%s\n\n"+
				"> 该令牌已失效，调用会被拒绝。如需继续使用请到主站延期。\n",
			stationName, tokenName, owner, expireAt) + throttleFooter(seq)
	}
	return fmt.Sprintf(
		"### ⏳ 令牌即将过期\n\n"+
			"- 站点：**%s**\n"+
			"- 令牌：**%s**\n"+
			"- 所属用户：%s\n"+
			"- 过期时间：%s\n"+
			"- 剩余：**%d 天**\n\n"+
			"> 请提前确认是否需要延期，避免业务中断。\n",
		stationName, tokenName, owner, expireAt, daysLeft) + throttleFooter(seq)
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
