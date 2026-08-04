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

// ErrorEventArgs 是报错事件告警的文案字段。字段偏多（7 项业务维度 + 2 个时间 + 次序），
// 用结构体而非长参数列表，避免调用方顺序传错——都是 string，编译器挡不住。
type ErrorEventArgs struct {
	StationName string // 数据站名
	Kind        string // public | user
	Token       string // 令牌名，公共故障档可能为空
	Model       string
	Channel     string
	Content     string // 状态码 + 报错原文（调用方已截断）
	FirstSeen   string // 首次触发时间，已格式化
	LastSeen    string // 最近触发时间，已格式化
	LogCount    int64  // 累计报错条数
	DetailURL   string // 「快速处理」链接
	Seq         int    // 收敛次序 1..3
}

// ErrorEventMarkdown 业务站报错事件告警（供 errmon poll job）。
//
// 时间同时给首次与最近两个：收敛到第 2、3 报时，接收方要判断「这问题从何时开始、
// 最近一次是什么时候」，只给一个都不够。两者相同时（只报错过一次）折成一行。
func ErrorEventMarkdown(a ErrorEventArgs) string {
	kindText := map[string]string{
		"public": "🔴 公共故障",
		"user":   "🟠 用户侧",
	}[a.Kind]
	if kindText == "" {
		kindText = a.Kind
	}
	return fmt.Sprintf(
		"### ⚠️ 报错事件告警\n\n"+
			"- 站点：**%s**\n"+
			"- 档位：%s\n"+
			"- 令牌：%s\n"+
			"- 模型：%s\n"+
			"- 渠道：%s\n"+
			"- 报错：`%s`\n"+
			"%s"+
			"- [快速处理](%s)\n",
		a.StationName, kindText, a.Token, a.Model, a.Channel, a.Content,
		errorEventTimeLines(a.FirstSeen, a.LastSeen, a.LogCount),
		a.DetailURL) + errorEventThrottleFooter(a.Seq)
}

// errorEventTimeLines 渲染触发时间行。首次与最近相同时（只触发过一次）折成一行，
// 避免出现两行完全一样的时间。
func errorEventTimeLines(firstSeen, lastSeen string, logCount int64) string {
	if firstSeen == "" && lastSeen == "" {
		return ""
	}
	if firstSeen == lastSeen || lastSeen == "" {
		return fmt.Sprintf("- 触发时间：%s\n", firstSeen)
	}
	if firstSeen == "" {
		return fmt.Sprintf("- 最近触发：%s\n", lastSeen)
	}
	return fmt.Sprintf(
		"- 首次触发：%s\n"+
			"- 最近触发：%s（累计 %d 条）\n",
		firstSeen, lastSeen, logCount)
}

func errorEventThrottleFooter(seq int) string {
	if seq < 1 || seq > 3 {
		return ""
	}
	if seq == 1 {
		return "> 首次上报，后续 5 分钟内不再重发。\n"
	}
	if seq == 2 {
		return "> 第 2 报（距上次 ≥5 分钟），后续 30 分钟内不再重发。\n"
	}
	return "> 第 3 报（距上次 ≥30 分钟），后续静默直至人工处置。\n"
}
