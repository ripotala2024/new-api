// Package alert 把业务事件渲染成统一钉钉 Markdown，供 balance/logdegrade job 复用。
// 不重建 webhook（复用 P0 notify.DingTalk）；收敛去重由 datasource.alertGate 负责，
// 本包只在文案尾部渲染收敛尾注（seq<=0 时不加，兼容 gate 降级路径）。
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

// throttleFooter 渲染收敛尾注；seq<=0（次序未知/降级）不加。
// 每个告警只发一次，恢复或人工确认前不再重发。
func throttleFooter(seq int) string {
	if seq <= 0 {
		return ""
	}
	return "\n> 仅提醒一次，恢复或人工确认前不再重发。\n"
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

// ErrorEventArgs 是报错事件告警的文案字段。字段偏多（6 项业务维度 + 2 个时间 + 次序），
// 用结构体而非长参数列表，避免调用方顺序传错——都是 string，编译器挡不住。
type ErrorEventArgs struct {
	StationName string // 数据站名
	Token       string // 令牌名，上游未回令牌时可能为空
	Model       string
	Channel     string
	Content     string // 状态码 + 报错原文（调用方已截断）
	FirstSeen   string // 首次触发时间，已格式化
	LastSeen    string // 最近触发时间，已格式化
	LogCount    int64  // 累计报错条数
	DetailURL   string // 「快速处理」链接
	Seq         int    // 第几次告警；1 为首报，>=2 为再次告警，<=0 为次序未知

	// 再次告警规则与本次触发数据。规则两项为 0 表示未开启，文案按「仅提醒一次」渲染。
	NewLogs          int64 // 再次告警时，上次提醒后窗口内新增的报错条数
	RealertWindowMin int   // 再次告警统计窗口（分钟）
	RealertMinLogs   int   // 再次告警条数阈值
}

// ErrorEventMarkdown 业务站报错事件告警（供 errmon poll job）。
//
// 时间同时给首次与最近两个：一个持续存在的事件只告警一次，接收方要从这条消息
// 判断「这问题从何时开始、最近一次是什么时候」，只给一个都不够。两者相同时（只报错过一次）折成一行。
func ErrorEventMarkdown(a ErrorEventArgs) string {
	return fmt.Sprintf(
		"### ⚠️ %s\n\n"+
			"%s"+
			"- 站点：**%s**\n"+
			"- 令牌：%s\n"+
			"- 模型：%s\n"+
			"- 渠道：%s\n"+
			"- 报错：`%s`\n"+
			"%s"+
			"- [快速处理](%s)\n",
		errorEventTitle(a.Seq), errorEventRealertLine(a),
		a.StationName, a.Token, a.Model, a.Channel, a.Content,
		errorEventTimeLines(a.FirstSeen, a.LastSeen, a.LogCount),
		a.DetailURL) + errorEventFooter(a)
}

// errorEventTitle 区分首报与再次告警：接收方要一眼看出这是「老问题又爆了」而不是新问题。
func errorEventTitle(seq int) string {
	if seq >= 2 {
		return "报错事件再次告警"
	}
	return "报错事件告警"
}

// errorEventRealertLine 渲染再次告警的触发说明，首报不渲染。
func errorEventRealertLine(a ErrorEventArgs) string {
	if a.Seq < 2 {
		return ""
	}
	return fmt.Sprintf("- 再次告警：第 %d 次，上次提醒后近 %d 分钟新增 **%d** 条报错\n",
		a.Seq, a.RealertWindowMin, a.NewLogs)
}

// errorEventFooter 渲染报错事件告警的收敛尾注：开启再次告警时说明重发条件，
// 否则沿用「仅提醒一次」；seq<=0（gate 降级，次序未知）不加。
func errorEventFooter(a ErrorEventArgs) string {
	if a.Seq < 1 {
		return ""
	}
	if a.RealertWindowMin <= 0 || a.RealertMinLogs <= 0 {
		return errorEventThrottleFooter(a.Seq)
	}
	return fmt.Sprintf("> 处置前，若 %d 分钟内新增报错达到 %d 条将再次提醒。\n",
		a.RealertWindowMin, a.RealertMinLogs)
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

// errorEventThrottleFooter 渲染事件类告警的收敛尾注。
// 只发一次，故不再区分报次；seq<=0（gate 降级，次序未知）不加。
func errorEventThrottleFooter(seq int) string {
	if seq < 1 {
		return ""
	}
	return "> 仅提醒一次，处置或恢复前不再重发。\n"
}

// LatencyEventArgs 是延迟预警告警的文案字段（供 latmon poll job）。
type LatencyEventArgs struct {
	StationName  string // 主站名
	Channel      string // 渠道「名称(#id)」，调用方已拼好
	Model        string
	ThresholdMs  int64 // 判定阈值（毫秒）
	RatioPct     int   // 触发时实际超标占比
	SampleHit    int64 // 窗口内超标条数
	SampleTotal  int64 // 窗口内总有效调用数
	MaxLatencyMs int64 // 历史最大延迟
	AvgLatencyMs int64 // 命中样本平均延迟
	HitCount     int64 // 事件累计命中样本数（跨轮累加，非本窗口值）
	StreamHits   int64 // 命中里的流式条数
	NonStreamHit int64 // 命中里的非流式条数
	WindowSec    int   // 判定窗口（秒）
	FirstSeen    string
	LastSeen     string
	DetailURL    string
	Seq          int // 收敛次序 1..3
}

// LatencyEventMarkdown 渠道模型延迟预警告警。
//
// 占比与样本量同时给：只说「62% 超标」无从判断严重性，可能是 100 次里 62 次，
// 也可能是 8 次里 5 次，后者更可能是抽样偶然。
//
// 流式/非流式命中数分列，因为两者口径不同——流式测的是首字延迟，非流式测的是
// 整个请求耗时。全是非流式命中时，很可能只是长文本请求正常偏慢而非故障。
func LatencyEventMarkdown(a LatencyEventArgs) string {
	return fmt.Sprintf(
		"### 🐢 延迟预警\n\n"+
			"- 站点：**%s**\n"+
			"- 渠道：%s\n"+
			"- 模型：%s\n"+
			"- 超标占比：**%d%%**（近 %s 内 %d/%d 次 ≥ %s）\n"+
			"%s"+
			"%s"+
			"%s"+
			"- [查看详情](%s)\n",
		a.StationName, a.Channel, a.Model,
		a.RatioPct, formatDurationSec(a.WindowSec), a.SampleHit, a.SampleTotal,
		formatLatency(a.ThresholdMs),
		latencyStatLine(a.MaxLatencyMs, a.AvgLatencyMs),
		latencyStreamLine(a.StreamHits, a.NonStreamHit),
		errorEventTimeLines(a.FirstSeen, a.LastSeen, a.HitCount),
		a.DetailURL) + errorEventThrottleFooter(a.Seq)
}

// latencyStatLine 渲染最大/平均延迟行。两者都为 0（无样本）时整行省略，
// 避免印出「最大 0ms」这种误导性文本。
func latencyStatLine(maxMs, avgMs int64) string {
	if maxMs <= 0 && avgMs <= 0 {
		return ""
	}
	if avgMs <= 0 {
		return fmt.Sprintf("- 最大延迟：%s\n", formatLatency(maxMs))
	}
	return fmt.Sprintf("- 延迟：最大 %s / 平均 %s\n",
		formatLatency(maxMs), formatLatency(avgMs))
}

// latencyStreamLine 渲染流式/非流式命中构成。只有一类时不拆分，
// 拆了也是「流式 5 / 非流式 0」这种半边为零的噪声。
func latencyStreamLine(streamHits, nonStreamHits int64) string {
	if streamHits > 0 && nonStreamHits > 0 {
		return fmt.Sprintf("- 构成：流式首字 %d 次 / 非流式耗时 %d 次\n",
			streamHits, nonStreamHits)
	}
	if streamHits > 0 {
		return fmt.Sprintf("- 构成：流式首字 %d 次\n", streamHits)
	}
	if nonStreamHits > 0 {
		return fmt.Sprintf("- 构成：非流式耗时 %d 次\n", nonStreamHits)
	}
	return ""
}

// formatLatency 把毫秒渲染成可读文本：≥1s 用秒（一位小数），否则用毫秒。
// 阈值场景下的数值多在几十秒量级，「30.0s」比「30000ms」好读。
func formatLatency(ms int64) string {
	if ms <= 0 {
		return "0ms"
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000)
}

// formatDurationSec 把秒渲染成可读窗口文本（整分钟折成「N 分钟」）。
func formatDurationSec(sec int) string {
	if sec <= 0 {
		return "0 秒"
	}
	if sec%60 == 0 {
		return fmt.Sprintf("%d 分钟", sec/60)
	}
	return fmt.Sprintf("%d 秒", sec)
}
