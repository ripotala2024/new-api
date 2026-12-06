package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gin-gonic/gin"
)

const (
	// upstreamUsageBackfillTimeout 单次回查的 HTTP 超时，留足上游响应时间，防止过早超时引发重复并发查询。
	upstreamUsageBackfillTimeout  = 30 * time.Second
	upstreamUsageBackfillDeadline = 75 * time.Second

	upstreamUsagePath       = "/api/log/usage_by_request_id"
	UsageLookupDirectHeader = "X-Oneapi-Usage-Lookup-Direct"
)

// upstreamUsageBackfillWaits 每次回查前的等待时长，按序递增重试。
//
// 两站断流收尾不同时完成，生产已出现下游结算后 5 秒上游才写日志。
// 配合单次 30 秒超时与 75 秒总期限，既能覆盖延迟落库，也能确保超时后仍有重试预算且不无限拖死。
var upstreamUsageBackfillWaits = []time.Duration{
	1000 * time.Millisecond,
	3000 * time.Millisecond,
	5000 * time.Millisecond,
}

// 使用固定错误分类，避免把渠道代理凭据或上游响应正文写进消费日志。
type upstreamUsageLookupError struct {
	reason    string
	retryable bool
}

func (e *upstreamUsageLookupError) Error() string { return e.reason }

// upstreamUsageData 上游记录的那次请求的真实用量。
type upstreamUsageData = model.UpstreamUsageLookup

func usableUpstreamUsage(result *upstreamUsageData) bool {
	return result != nil && result.PromptTokens >= 0 && result.CompletionTokens >= 0 &&
		result.CacheReadTokens >= 0 && result.CacheCreationTokens >= 0 && result.CacheCreationTokens5m >= 0 && result.CacheCreationTokens1h >= 0 &&
		result.ImageTokens >= 0 && result.AudioInputTokens >= 0 && result.InputTokensTotal >= 0 &&
		(result.PromptTokens > 0 || result.CacheReadTokens > 0 || result.CacheCreationTokens > 0 ||
			result.CacheCreationTokens5m > 0 || result.CacheCreationTokens1h > 0)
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
	if ctx == nil || usage == nil || relayInfo == nil {
		return
	}
	isLocalCount := common.GetContextKeyBool(ctx, constant.ContextKeyLocalCountTokens) || relayInfo.UsageEstimateUsed || relayInfo.UsageEstimateSuppressed || (usage.BillingUsage != nil && usage.BillingUsage.Estimated)
	billing := effectiveBillingUsage(usage)
	hasInputUsage := billing.PromptTokens > 0 || billing.PromptTokensDetails.CachedTokens > 0 || billing.GetCacheCreationTokens() > 0 || billing.ClaudeCacheCreation5mTokens > 0 || billing.ClaudeCacheCreation1hTokens > 0
	if !isLocalCount && hasInputUsage {
		// 拿到了上游真实 usage，正常路径，不产生任何额外开销
		ctx.Set("usage_backfill", map[string]any{"status": "not_needed", "reason": "upstream_usage_present", "attempts": 0, "checked_at": time.Now().Unix(), "source": "automatic"})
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
	if c == nil || usage == nil || info == nil {
		return false
	}
	if info.ChannelMeta == nil {
		c.Set("usage_backfill", map[string]any{"status": "skipped", "reason": "missing_lookup_parameters", "attempts": 0, "checked_at": time.Now().Unix(), "source": "automatic"})
		return false
	}
	// 与写入侧保持一致：api_request.go / http.go 用 c.Set(common.UpstreamRequestIdKey, ...) 存入
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	if upstreamRequestId == "" || info.ChannelBaseUrl == "" || info.ApiKey == "" {
		c.Set("usage_backfill", map[string]any{"status": "skipped", "reason": "missing_lookup_parameters", "attempts": 0, "checked_at": time.Now().Unix(), "source": "automatic"})
		logger.LogWarn(c, "upstream usage backfill skipped: missing request ID, base URL or API key")
		return false
	}

	result := waitAndFetchUpstreamUsage(c, info, upstreamRequestId)
	if result == nil {
		return false
	}
	if !replaceRecoveredBillingUsage(info, usage, result) {
		// The older lookup contract does not carry every RelayKit billing dimension.
		// Never report success or replace an existing authoritative snapshot with
		// a lossy one when the historical response cannot express those dimensions.
		details, _ := c.Get("usage_backfill")
		if audit, ok := details.(map[string]any); ok {
			audit["status"], audit["reason"] = "warning", "incomplete_billing_dimensions"
			c.Set("usage_backfill", audit)
		}
		return false
	}

	// 保留上游输出曾补算的标记，但输入和缓存已经来自上游回查。
	common.SetContextKey(c, constant.ContextKeyLocalCountTokens, result.LocalCountTokens)
	common.SetContextKey(c, constant.ContextKeyUsageBackfilledFromUpstream, true)

	logger.LogInfo(c, fmt.Sprintf(
		"usage backfilled from upstream: prompt=%d completion=%d cache_read=%d cache_creation=%d (upstream_request_id=%s)",
		usage.PromptTokens, usage.CompletionTokens, result.CacheReadTokens, result.CacheCreationTokens, upstreamRequestId))
	return true
}

// replaceRecoveredBillingUsage replaces the whole token snapshot atomically.
// Settlement reads effectiveBillingUsage, not just the client-visible usage.
// The old lookup endpoint can represent ordinary text and Claude cache splits,
// but not newer modality and cache-lifetime breakdowns. Unsupported snapshots
// are left unchanged for a later explicit reconciliation.
func replaceRecoveredBillingUsage(info *relaycommon.RelayInfo, usage *dto.Usage, result *upstreamUsageData) bool {
	if usage == nil || !usableUpstreamUsage(result) {
		return false
	}
	previous := effectiveBillingUsage(usage)
	semantic := result.UsageSemantic
	if semantic == "" {
		semantic = usageSemanticFromUsage(info, previous)
	}
	if semantic != dto.BillingUsageSemanticAnthropic && semantic != dto.BillingUsageSemanticOpenAI {
		return false
	}
	if usage.BillingUsage != nil && previous.UsageSemantic != "" && previous.UsageSemantic != semantic {
		return false
	}
	if previous.PromptTokensDetails.ImageTokens != 0 || previous.CompletionTokenDetails.ImageTokens != 0 ||
		result.ImageTokens != 0 || previous.CompletionTokenDetails.AudioTokens != 0 ||
		previous.PromptTokensDetails.CacheWrite12hTokens() != 0 ||
		(previous.PromptTokensDetails.CachedTokensDetails != nil && previous.PromptTokensDetails.CachedTokensDetails.HasTokens()) ||
		previous.Cost != nil {
		return false
	}
	if semantic == dto.BillingUsageSemanticAnthropic && (previous.PromptTokensDetails.AudioTokens != 0 || result.AudioInputTokens != 0) {
		return false
	}
	if info != nil && info.TieredBillingSnapshot != nil {
		snapshot := info.TieredBillingSnapshot
		vars := billingexpr.UsedVarsByHash(snapshot.ExprString, snapshot.ExprHash)
		// The legacy result cannot prove the breakdown for these dimensions.
		if vars["img"] || vars["img_cr"] || vars["img_o"] || vars["ao"] || vars["cc12h"] {
			return false
		}
	}
	if result.PromptTokens > math.MaxInt-result.CompletionTokens ||
		result.CacheCreationTokens5m > math.MaxInt-result.CacheCreationTokens1h {
		return false
	}
	cacheCreation := max(result.CacheCreationTokens, result.CacheCreationTokens5m+result.CacheCreationTokens1h)
	next := dto.Usage{
		PromptTokens: result.PromptTokens,
		CompletionTokens: result.CompletionTokens,
		TotalTokens: result.PromptTokens + result.CompletionTokens,
		InputTokens: result.InputTokensTotal,
		OutputTokens: result.CompletionTokens,
		UsageSemantic: semantic,
		UsageSource: "upstream_backfill",
		ClaudeCacheCreation5mTokens: result.CacheCreationTokens5m,
		ClaudeCacheCreation1hTokens: result.CacheCreationTokens1h,
	}
	next.PromptTokensDetails.CachedTokens = result.CacheReadTokens
	next.PromptTokensDetails.CachedCreationTokens = cacheCreation
	next.PromptTokensDetails.AudioTokens = result.AudioInputTokens
	if semantic == dto.BillingUsageSemanticAnthropic {
		if result.PromptTokens > math.MaxInt-result.CacheReadTokens ||
			result.PromptTokens+result.CacheReadTokens > math.MaxInt-cacheCreation {
			return false
		}
		next.BillingUsage = dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{
			InputTokens: result.PromptTokens,
			OutputTokens: result.CompletionTokens,
			CacheReadInputTokens: result.CacheReadTokens,
			CacheCreationInputTokens: cacheCreation,
			CacheCreation: &dto.ClaudeCacheCreationUsage{
				Ephemeral5mInputTokens: result.CacheCreationTokens5m,
				Ephemeral1hInputTokens: result.CacheCreationTokens1h,
			},
		})
	} else {
		if usage.BillingUsage != nil && usage.BillingUsage.Source == dto.BillingUsageSourceOAIResponses {
			next.BillingUsage = dto.NewOpenAIResponsesBillingUsage(&next)
		} else {
			next.BillingUsage = dto.NewOpenAIChatBillingUsage(&next)
		}
	}
	if next.BillingUsage == nil {
		return false
	}
	next.BillingUsage.Estimated = result.LocalCountTokens
	*usage = next
	return true
}

// waitAndFetchUpstreamUsage 按 upstreamUsageBackfillWaits 递增等待并重试回查，拿到即返回。
//
// 总期限独立于已取消的客户端 context；404、鉴权失败等确定性错误不重试。
func waitAndFetchUpstreamUsage(c *gin.Context, info *relaycommon.RelayInfo, upstreamRequestId string) *upstreamUsageData {
	parent, waits, deadline := context.Background(), upstreamUsageBackfillWaits, upstreamUsageBackfillDeadline
	manual := c.GetBool("manual_usage_backfill")
	if manual {
		waits, deadline = []time.Duration{0}, upstreamUsageBackfillTimeout
		if c.Request != nil {
			parent = c.Request.Context()
		}
	}
	ctx, cancel := context.WithTimeout(parent, deadline)
	defer cancel()
	started := time.Now()
	attempts := 0
	reason := "no_usable_usage"
	status := "failed"
	upstreamStreamStatus := ""
	upstreamStreamEndReason := ""
	recoveredFromUpstream := false
	defer func() {
		source := "automatic"
		if manual {
			source = "manual"
		}
		details := map[string]any{"status": status, "reason": reason,
			"attempts": attempts, "elapsed_ms": time.Since(started).Milliseconds(), "checked_at": time.Now().Unix(), "source": source}
		if upstreamStreamStatus != "" {
			details["upstream_stream_status"] = upstreamStreamStatus
			details["upstream_stream_end_reason"] = upstreamStreamEndReason
			if upstreamStreamStatus == "error" {
				details["upstream_stream_abnormal"] = true
			}
		}
		if recoveredFromUpstream {
			details["usage_recovered_from_upstream"] = true
		}
		c.Set("usage_backfill", details)
		if status == "failed" {
			logger.LogWarn(c, fmt.Sprintf("upstream usage backfill failed: reason=%s attempts=%d elapsed_ms=%d upstream_request_id=%s",
				reason, attempts, time.Since(started).Milliseconds(), upstreamRequestId))
		}
	}()
	for _, wait := range waits {
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			reason = "deadline_exceeded"
			return nil
		}

		attempts++
		result, err := fetchUpstreamUsage(ctx, info, upstreamRequestId, false)
		if err == nil && usableUpstreamUsage(result) {
			status, reason = "success", "usage_found"
			if result.StreamStatus != nil {
				upstreamStreamStatus = result.StreamStatus.Status
				upstreamStreamEndReason = result.StreamStatus.EndReason
			}
			if upstreamStreamStatus == "error" {
				recoveredFromUpstream = result.UsageRecoveredFromUpstream && !result.LocalCountTokens
				if recoveredFromUpstream {
					reason = "usage_recovered_from_upstream"
				} else {
					status, reason = "warning", "upstream_stream_abnormal"
				}
			}
			return result
		}
		reason = "no_usable_usage"
		if err != nil {
			var lookupErr *upstreamUsageLookupError
			if errors.As(err, &lookupErr) {
				reason = lookupErr.reason
				if !lookupErr.retryable && ctx.Err() == nil {
					return nil
				}
			} else {
				reason = "lookup_error"
			}
		}
		if ctx.Err() != nil {
			reason = "deadline_exceeded"
			return nil
		}
	}
	return nil
}

// fetchUpstreamUsage 调上游的 usage 回查接口。
// 用渠道自身的密钥鉴权，上游只会返回该密钥产生的那条记录。
func fetchUpstreamUsage(parent context.Context, info *relaycommon.RelayInfo, requestId string, direct bool) (*upstreamUsageData, error) {
	endpoint := strings.TrimSuffix(info.ChannelBaseUrl, "/") + upstreamUsagePath +
		"?request_id=" + url.QueryEscape(requestId)

	ctx, cancel := context.WithTimeout(parent, upstreamUsageBackfillTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, &upstreamUsageLookupError{reason: "invalid_lookup_url"}
	}
	req.Header.Set("Authorization", "Bearer "+info.ApiKey)
	req.Header.Set("Accept", "application/json")
	// 显式要求不压缩：中间可能存在代理/网关按请求头原样透传压缩响应，
	// 这里直接读 JSON，不做解压处理。
	req.Header.Set("Accept-Encoding", "identity")
	if direct {
		req.Header.Set(UsageLookupDirectHeader, "1")
	}

	client, err := GetHttpClientWithProxySettings(info.ChannelSetting.Proxy, info.ChannelSetting)
	if err != nil || client == nil {
		return nil, &upstreamUsageLookupError{reason: "invalid_channel_proxy"}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, &upstreamUsageLookupError{reason: "transport_error", retryable: true}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, &upstreamUsageLookupError{reason: fmt.Sprintf("http_%d", resp.StatusCode),
			retryable: resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500}
	}

	var parsed upstreamUsageResponse
	if err := common.DecodeJson(resp.Body, &parsed); err != nil {
		return nil, &upstreamUsageLookupError{reason: "invalid_json", retryable: true}
	}
	if !parsed.Success {
		return nil, &upstreamUsageLookupError{reason: "usage_not_available", retryable: true}
	}
	return &parsed.Data, nil
}
