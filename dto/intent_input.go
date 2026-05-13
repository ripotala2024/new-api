package dto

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
