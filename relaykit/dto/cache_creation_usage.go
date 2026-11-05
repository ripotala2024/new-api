package dto

// 本文件随上游 dto/ -> relaykit/dto 的整体搬迁而来（原在 dto/openai_response.go）。
// 保留原因：上游 Usage 虽然已有 CachedCreationTokens / CacheWriteTokens 两个
// 明细字段，但没有把它们归一化成单一「本次缓存写入量」的方法，而计费链路
// （service/text_quota.go 的 cache creation 计费、BuildTieredTokenParams 的 cc
// 变量）必须拿到一个确定值。缺了它，不同上游用不同别名上报时会少算或重复算。
//
// 由 service/cache_creation_billing_test.go 锁定（cache_write / cache_creation
// 两种别名都必须走到同一个计费额度）。

// GetCacheCreationTokens normalizes upstream aliases for the same cache write
// bucket. Prefer token details and never add aliases together.
//
// 取值优先级（命中即返回，刻意不相加——两个别名指的是同一桶 token，
// 相加会把缓存写入量算成两倍）：
//
//  1. prompt_tokens_details.cached_creation_tokens   (Chat Completions)
//
//  2. prompt_tokens_details.cache_write_tokens       (OpenAI 原生别名)
//
//  3. input_tokens_details.cached_creation_tokens    (Responses)
//
//  4. input_tokens_details.cache_write_tokens        (Responses 原生别名)
//
//  5. 顶层 cache_creation_tokens（兜底，部分上游不用 *_tokens_details 上报）
func (u *Usage) GetCacheCreationTokens() int {
	if u == nil {
		return 0
	}
	if u.PromptTokensDetails.CachedCreationTokens != 0 {
		return u.PromptTokensDetails.CachedCreationTokens
	}
	if u.PromptTokensDetails.CacheWriteTokens != 0 {
		return u.PromptTokensDetails.CacheWriteTokens
	}
	if u.InputTokensDetails != nil {
		if u.InputTokensDetails.CachedCreationTokens != 0 {
			return u.InputTokensDetails.CachedCreationTokens
		}
		if u.InputTokensDetails.CacheWriteTokens != 0 {
			return u.InputTokensDetails.CacheWriteTokens
		}
	}
	return u.CacheCreationTokens
}
