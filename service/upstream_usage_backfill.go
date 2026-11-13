package service

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
)

const (
	// upstreamUsageBackfillTimeout 单次回查的 HTTP 超时，防止上游无响应时把收尾拖死。
	upstreamUsageBackfillTimeout = 3 * time.Second

	upstreamUsagePath = "/api/log/usage_by_request_id"
)

// upstreamUsageBackfillWaits 每次回查前的等待时长，按序递增重试。
//
// 上游要把自己那次请求跑完、收尾、写日志，下游才查得到。实测上游落库比下游结算晚
// 250~320ms（空库），但生产上日志表体量大（千万级）、索引多、写入有排队时这个延迟会明显变长。
//
// 取 1s / 1.5s / 2s 递增，累计最长 4.5s：优先保证回查成功率，
// 宁可让这条已经断流的请求多等，也不要退回本地估算把客户的账算错。
// 拿到即返回，正常请求不进入本流程，因此不影响正常链路耗时。
var upstreamUsageBackfillWaits = []time.Duration{
	1000 * time.Millisecond,
	1500 * time.Millisecond,
	2000 * time.Millisecond,
}

// upstreamUsageData 上游记录的那次请求的真实用量。
type upstreamUsageData struct {
	LocalCountTokens      bool   `json:"local_count_tokens"`
	PromptTokens          int    `json:"prompt_tokens"`
	CompletionTokens      int    `json:"completion_tokens"`
	CacheReadTokens       int    `json:"cache_read_tokens"`
	CacheCreationTokens   int    `json:"cache_creation_tokens"`
	CacheCreationTokens5m int    `json:"cache_creation_tokens_5m"`
	CacheCreationTokens1h int    `json:"cache_creation_tokens_1h"`
	ImageTokens           int    `json:"image_tokens"`
	AudioInputTokens      int    `json:"audio_input_tokens"`
	UsageSemantic         string `json:"usage_semantic"`
	InputTokensTotal      int    `json:"input_tokens_total"`
}

// upstreamUsageResponse 上游 /api/log/usage_by_request_id 的响应体。
type upstreamUsageResponse struct {
	Success bool              `json:"success"`
	Message string            `json:"message"`
	Data    upstreamUsageData `json:"data"`
}

// backfillUpstreamUsageIfEstimated 判断本次计费用量是否来自本地估算，是则尝试回查上游真实值。
//
// 判定用两个条件取并集：
//   - ContextKeyLocalCountTokens：ResponseText2Usage 做估算时会打上这个标记，是权威信号；
//   - PromptTokens <= 0：部分兜底分支（如 openai 非流式）直接填估算值而没打标记，靠这一条兜住。
func backfillUpstreamUsageIfEstimated(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.Usage) {
	if usage == nil || relayInfo == nil {
		return
	}
	isLocalCount := common.GetContextKeyBool(ctx, constant.ContextKeyLocalCountTokens)
	if !isLocalCount && usage.PromptTokens > 0 {
		// 拿到了上游真实 usage，正常路径，不产生任何额外开销
		return
	}
	TryBackfillUsageFromUpstream(ctx, relayInfo, usage)
}

// TryBackfillUsageFromUpstream 在流式末帧 usage 丢失时，用上游请求 id 回查上游记录的真实用量。
//
// 触发条件：usage 里没有可用的输入 token（末帧没到下游），且拿到了 upstream_request_id、
// 上游地址与渠道密钥。正常请求不会进入本函数，因此不产生额外开销。
//
// 返回是否成功补齐。失败（上游不支持该接口、日志还没落库、网络异常等）时不修改 usage，
// 调用方继续沿用既有的本地估算兜底逻辑。
func TryBackfillUsageFromUpstream(c *gin.Context, info *relaycommon.RelayInfo, usage *dto.Usage) bool {
	if usage == nil || info == nil {
		return false
	}
	// 与写入侧保持一致：api_request.go / http.go 用 c.Set(common.UpstreamRequestIdKey, ...) 存入
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	if upstreamRequestId == "" || info.ChannelBaseUrl == "" || info.ApiKey == "" {
		return false
	}

	result := waitAndFetchUpstreamUsage(c, info, upstreamRequestId)
	if result == nil {
		return false
	}

	usage.PromptTokens = result.PromptTokens
	// 回查是上游已结算的完整快照，不能保留下游先前估算的输出。
	usage.CompletionTokens = result.CompletionTokens
	// 缓存拆分必须一并补齐：缓存读单价通常只有输入价的十分之一，
	// 只补总量而丢掉拆分会把便宜的缓存读按满价计费，仍然算贵。
	usage.PromptTokensDetails.CachedTokens = result.CacheReadTokens
	usage.PromptTokensDetails.CachedCreationTokens = result.CacheCreationTokens
	usage.ClaudeCacheCreation5mTokens = result.CacheCreationTokens5m
	usage.ClaudeCacheCreation1hTokens = result.CacheCreationTokens1h
	if result.AudioInputTokens > 0 {
		usage.PromptTokensDetails.AudioTokens = result.AudioInputTokens
	}
	if result.UsageSemantic != "" {
		usage.UsageSemantic = result.UsageSemantic
	}
	if result.InputTokensTotal > 0 {
		usage.InputTokens = result.InputTokensTotal
	}
	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	usage.UsageSource = "upstream_backfill"

	// 保留上游输出曾补算的标记，但输入和缓存已经来自上游回查。
	common.SetContextKey(c, constant.ContextKeyLocalCountTokens, result.LocalCountTokens)
	common.SetContextKey(c, constant.ContextKeyUsageBackfilledFromUpstream, true)

	logger.LogInfo(c, fmt.Sprintf(
		"usage backfilled from upstream: prompt=%d completion=%d cache_read=%d cache_creation=%d (upstream_request_id=%s)",
		usage.PromptTokens, usage.CompletionTokens, result.CacheReadTokens, result.CacheCreationTokens, upstreamRequestId))
	return true
}

// waitAndFetchUpstreamUsage 按 upstreamUsageBackfillWaits 递增等待并重试回查，拿到即返回。
//
// 等待必须无条件 sleep，不能监听 c.Request.Context().Done()：本函数的触发场景（断流）
// 通常伴随客户端早已断开，若监听客户端 context 就会立刻跳过等待，
// 回查打在上游落库之前，必然查空。
//
// 只有“查不到”才值得重试；上游不支持该接口（404）这类确定性失败会一直失败，
// 等待总计 4.5s，每次 HTTP 请求另有独立超时。
func waitAndFetchUpstreamUsage(c *gin.Context, info *relaycommon.RelayInfo, upstreamRequestId string) *upstreamUsageData {
	var lastErr error
	for attempt, wait := range upstreamUsageBackfillWaits {
		time.Sleep(wait)

		result, err := fetchUpstreamUsage(info.ChannelBaseUrl, info.ApiKey, upstreamRequestId)
		if err == nil && result != nil && result.PromptTokens >= 0 && result.CompletionTokens >= 0 &&
			(result.PromptTokens > 0 || result.CacheReadTokens > 0 || result.CacheCreationTokens > 0 ||
				result.CacheCreationTokens5m > 0 || result.CacheCreationTokens1h > 0) {
			if attempt > 0 {
				logger.LogDebug(c, fmt.Sprintf(
					"upstream usage backfill succeeded on attempt %d (upstream_request_id=%s)",
					attempt+1, upstreamRequestId))
			}
			return result
		}
		if err != nil {
			lastErr = err
		}
	}

	// 上游不支持该接口、日志始终没落库、网络异常都会到这里，属预期情况：回落本地估算。
	if lastErr != nil {
		logger.LogDebug(c, fmt.Sprintf("upstream usage backfill failed after %d attempts (upstream_request_id=%s): %s",
			len(upstreamUsageBackfillWaits), upstreamRequestId, lastErr.Error()))
	}
	return nil
}

// fetchUpstreamUsage 调上游的 usage 回查接口。
// 用渠道自身的密钥鉴权，上游只会返回该密钥产生的那条记录。
func fetchUpstreamUsage(baseUrl, apiKey, requestId string) (*upstreamUsageData, error) {
	endpoint := strings.TrimSuffix(baseUrl, "/") + upstreamUsagePath +
		"?request_id=" + url.QueryEscape(requestId)

	ctx, cancel := context.WithTimeout(context.Background(), upstreamUsageBackfillTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")
	// 显式要求不压缩：中间可能存在代理/网关按请求头原样透传压缩响应，
	// 这里直接读 JSON，不做解压处理。
	req.Header.Set("Accept-Encoding", "identity")

	resp, err := GetHttpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// 上游不支持该接口（404）或鉴权不通过（401）都走这里，属于预期的“查不到”
		return nil, fmt.Errorf("upstream returned status %d", resp.StatusCode)
	}

	var parsed upstreamUsageResponse
	if err := common.DecodeJson(resp.Body, &parsed); err != nil {
		return nil, err
	}
	if !parsed.Success {
		return nil, fmt.Errorf("upstream lookup unsuccessful: %s", parsed.Message)
	}
	return &parsed.Data, nil
}
