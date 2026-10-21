package availability

import (
	"net/http"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
)

// 客户端 profile：按分组可选附加「我是 Claude Code」的请求特征。
//
// # 为什么需要它
//
// 有的上游渠道配了客户端白名单，只放行 Claude Code。不带完整特征的请求
// 返回：
//
//	400 {"error":{"message":"Client not allowed (detected: <UA>)"}}
//
// 实测只有 tier2-g1（1-Claude专属2-CC专用）有这个限制，其余 22 个分组
// 任意 UA 均放行。
//
// # 判据是四项同时满足
//
// 逐项加减实测（每项单独去掉都变 400，四项齐全则 200，契约 §4.1）：
//
//  1. User-Agent 前缀 claude-cli/
//  2. Anthropic-Beta 头存在
//  3. X-App: cli
//  4. 请求体 metadata.user_id 非空
//
// 判据与 claude-code-hub 的 client-detector.ts:136-182 完全一致——它用
// 这四个信号判「是否真 Claude Code」，上游渠道用的是同一套或等价规则。
//
// **只改 User-Agent 命中 1/4，必然失败。** 这是之前 13 种 UA/header 组合
// 全部被拒的原因：缺的是请求体里那一项，而不是 header 不够像。
//
// # 为什么做成分组级可选
//
// 判据属于目标站策略，会变。其余 22 个分组不需要它，无条件给所有 claude
// 分组附加会在上游调整策略时让 23 个分组同时受影响，也让探针流量更难与
// 真实客户端流量区分。
//
// # 不需要的东西
//
// cc-hub 的探测请求还带 system、tools:[]、content 数组、stream:true、
// max_tokens:20。实测这些都**不是**放行条件——各自去掉仍返 200
// （契约 §4.2）。故这里只加四项必需信号，探针保持最省形态。
const (
	// claudeCodeUA 的前缀 claude-cli/ 是信号 1 的判据。版本号部分不影响
	// 放行，取一个真实存在的版本便于在目标站日志里对照。
	claudeCodeUA = "claude-cli/2.1.246 (external, cli)"
	// claudeCodeBeta 只需"存在"，内容不参与判定。取 cc-hub 用的那串，
	// 与真实客户端保持一致。
	claudeCodeBeta = "oauth-2025-04-20,interleaved-thinking-2025-05-14"
	// claudeCodeApp 是信号 3。
	claudeCodeApp = "cli"
	// probeUserID 是信号 4 的值。
	//
	// 用固定串而非随机值：它只需非空，固定下来便于在目标站日志与计费
	// 记录里辨认探针流量。随机值会让每条探针看起来像不同用户。
	probeUserID = "cctest-probe"
)

// applyProfileHeaders 按 profile 附加 header。
//
// 附加而非替换：认证头（x-api-key / authorization）与 anthropic-version
// 由调用方先设好，这里只补客户端特征。
func applyProfileHeaders(req *http.Request, profile string) {
	if profile != config.ClientProfileClaudeCode {
		return
	}
	req.Header.Set("User-Agent", claudeCodeUA)
	req.Header.Set("Anthropic-Beta", claudeCodeBeta)
	req.Header.Set("X-App", claudeCodeApp)
}

// applyProfileBody 按 profile 往请求体里加字段。
//
// 必须在 json.Marshal 之前调用——metadata.user_id 是四信号之一，加在
// header 上不算。
func applyProfileBody(payload map[string]any, profile string) {
	if profile != config.ClientProfileClaudeCode {
		return
	}
	payload["metadata"] = map[string]any{"user_id": probeUserID}
}
