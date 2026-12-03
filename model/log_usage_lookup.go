package model

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
)

// UpstreamUsageLookup 是按 request_id 回查到的一条消费日志的真实 usage。
// 供下游在流式末帧 usage 丢失时补齐计费用量，避免回落到本地估算。
// 字段与 dto.Usage 的计费相关部分对应，缓存拆分从 logs.other 还原。
type UpstreamUsageLookup struct {
	MultiModelUsage *dto.MultiModelUsageLookup `json:"multi_model_usage,omitempty"`
	LocalCountTokens bool `json:"local_count_tokens,omitempty"`
	PromptTokens     int  `json:"prompt_tokens"`
	CompletionTokens int  `json:"completion_tokens"`
	// CacheReadTokens 命中缓存读的 token（other.cache_tokens）
	CacheReadTokens int `json:"cache_read_tokens"`
	// CacheCreationTokens 缓存写入总量（other.cache_creation_tokens）
	CacheCreationTokens   int `json:"cache_creation_tokens"`
	CacheCreationTokens5m int `json:"cache_creation_tokens_5m"`
	CacheCreationTokens1h int `json:"cache_creation_tokens_1h"`
	// ImageTokens 图像输出 token（other.image_output）
	ImageTokens int `json:"image_tokens"`
	// AudioInputTokens 音频输入 token（other.audio_input_token_count）
	AudioInputTokens int `json:"audio_input_tokens"`
	// UsageSemantic 上游 usage 语义（anthropic 等），影响下游如何解释输入口径
	UsageSemantic string `json:"usage_semantic,omitempty"`
	// InputTokensTotal 上游归一化后的总输入（other.input_tokens_total），可能为 0
	InputTokensTotal int `json:"input_tokens_total,omitempty"`
	// StreamStatus 是上游日志记录的流结束状态。旧日志没有该字段时为 nil，不能解释为正常。
	StreamStatus               *UsageLookupStreamStatus `json:"stream_status,omitempty"`
	UsageRecoveredFromUpstream bool                     `json:"usage_recovered_from_upstream,omitempty"`
}

type UsageLookupStreamStatus struct {
	Status    string `json:"status"`
	EndReason string `json:"end_reason,omitempty"`
}

// ErrUsageLookupNotFound 表示按该 request_id 没有找到可用的消费日志。
var ErrUsageLookupNotFound = errors.New("usage lookup: consume log not found")

var ErrUsageLookupInvalidMetadata = errors.New("usage lookup: incomplete usage metadata")

const UsageBackfillSourceDownstreamLookup = "downstream_lookup"

// GetConsumeUsageByRequestId 按 request_id 查询一条消费日志的真实 usage。
//
// tokenId > 0 时额外限定该日志必须由这个令牌产生，用于令牌鉴权场景下的越权防护：
// 调用方只能查回自己发起的那次请求，不能借此枚举他人日志。
//
// 排除纯本地估算；断流时仅输出经过补算、输入已确认来自上游的记录仍允许回查。
func GetConsumeUsageByRequestId(requestId string, tokenId int) (*UpstreamUsageLookup, error) {
	return GetConsumeUsageByRequestIdWithContext(context.Background(), requestId, tokenId)
}

// GetConsumeUsageByRequestIdWithContext 带上下文按 request_id 查询消费日志的真实 usage。
//
// SQL 仅保留 request_id = ? 走 idx_logs_request_id 单列精准点查，不在 SQL 中带
// type、token_id 或 ORDER BY id DESC LIMIT 1，防止 PostgreSQL 优化器误选 logs_pkey 倒扫；
// type、token_id 越权校验和最新 id 选择在内存里完成。
func GetConsumeUsageByRequestIdWithContext(ctx context.Context, requestId string, tokenId int) (*UpstreamUsageLookup, error) {
	logEntry, err := FindConsumeLogForUsageLookup(ctx, requestId, tokenId)
	if err != nil {
		return nil, err
	}
	usage, err := logEntry.UsageForLookup()
	if err != nil {
		return nil, err
	}
	return usage, nil
}

func FindConsumeLogForUsageLookup(ctx context.Context, requestId string, tokenId int) (*Log, error) {
	if requestId == "" {
		return nil, ErrUsageLookupNotFound
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var rows []Log
	if err := LOG_DB.WithContext(ctx).Where("request_id = ?", requestId).Find(&rows).Error; err != nil {
		return nil, err
	}

	var matched *Log
	for i := range rows {
		row := &rows[i]
		if row.Type != LogTypeConsume {
			continue
		}
		if tokenId > 0 && row.TokenId != tokenId {
			continue
		}
		if matched == nil || row.Id > matched.Id {
			matched = row
		}
	}
	if matched == nil {
		return nil, ErrUsageLookupNotFound
	}
	return matched, nil
}

// UsageForLookup retains stream evidence even when estimated usage cannot be returned.
func (logEntry *Log) UsageForLookup() (*UpstreamUsageLookup, error) {
	result := &UpstreamUsageLookup{
		PromptTokens:     logEntry.PromptTokens,
		CompletionTokens: logEntry.CompletionTokens,
	}

	if logEntry.Other == "" {
		return result, nil
	}

	other := make(map[string]any)
	if err := common.UnmarshalJsonStr(logEntry.Other, &other); err != nil {
		// 缓存拆分损坏时不能把它伪装成零缓存的有效用量，避免回查成功后仍然多扣。
		return nil, ErrUsageLookupInvalidMetadata
	}
	if adminInfo, ok := other["admin_info"].(map[string]any); ok {
		result.LocalCountTokens, _ = adminInfo["local_count_tokens"].(bool)
		if backfill, ok := adminInfo["usage_backfill"].(map[string]any); ok {
			result.UsageRecoveredFromUpstream = backfill["source"] == UsageBackfillSourceDownstreamLookup &&
				backfill["status"] == "success" && backfill["usage_recovered_from_upstream"] == true
		}
	}

	var multiModelErr error
	result.MultiModelUsage, multiModelErr = dto.MultiModelUsageForLookup(other)
	if multiModelErr != nil {
		return nil, ErrUsageLookupInvalidMetadata
	}

	result.CacheReadTokens = otherInt(other, "cache_tokens")
	result.CacheCreationTokens = otherInt(other, "cache_creation_tokens")
	result.CacheCreationTokens5m = otherInt(other, "cache_creation_tokens_5m")
	result.CacheCreationTokens1h = otherInt(other, "cache_creation_tokens_1h")
	result.ImageTokens = otherInt(other, "image_output")
	result.AudioInputTokens = otherInt(other, "audio_input_token_count")
	result.InputTokensTotal = otherInt(other, "input_tokens_total")
	if semantic, ok := other["usage_semantic"].(string); ok {
		result.UsageSemantic = semantic
	}
	if streamStatus, ok := other["stream_status"].(map[string]any); ok {
		status, _ := streamStatus["status"].(string)
		endReason, _ := streamStatus["end_reason"].(string)
		if status != "" {
			result.StreamStatus = &UsageLookupStreamStatus{Status: status, EndReason: endReason}
		}
	}
	if result.LocalCountTokens && other["upstream_input_usage"] != true {
		return result, ErrUsageLookupNotFound
	}

	return result, nil
}

// otherInt 从 other map 中读取数值字段。
// JSON 反序列化后数字可能是 float64，也可能因 json.Number 配置成其他形态，这里统一收敛。
func otherInt(other map[string]any, key string) int {
	switch v := other[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	default:
		return 0
	}
}
