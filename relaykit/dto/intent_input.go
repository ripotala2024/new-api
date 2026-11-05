package dto

// 本文件随上游 dto/ -> relaykit/dto 的整体搬迁而来（原 dto/intent_input.go）。
// 身份意图拦截需要从各协议的请求 DTO 里抽取候选用户文本，而实现
// ExtractUserTexts 的 OpenAIResponsesRequest / ClaudeRequest / GeminiChatRequest
// 都已随搬迁进入本包，故接口与共用辅助函数也必须落在这里。
//
// 注意：relaykit 是独立 module（relaykit/go.mod），不能 import 主模块的
// common 包。JSON 相关调用一律走 relaykit/relayconvert/kitutil。

// IntentInput 实现该接口的请求 DTO 可为身份意图拦截提供候选文本。
// 约定：
//   - 返回"首条 user 消息"与"末条 user 消息"的纯文本
//   - 首末同一条时只返回一项
//   - 空字符串不入列表
//   - 多模态消息仅抽取文本 part，其它（image/audio/file/tool）跳过
type IntentInput interface {
	ExtractUserTexts() []string
}

// pickFirstAndLast 从候选文本列表中选取首条与末条；首末相同则去重为一项。
func pickFirstAndLast(all []string) []string {
	if len(all) == 0 {
		return nil
	}
	if len(all) == 1 {
		return []string{all[0]}
	}
	first, last := all[0], all[len(all)-1]
	if first == last {
		return []string{first}
	}
	return []string{first, last}
}
