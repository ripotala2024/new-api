package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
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
			result.CacheCreationTokens5m > 0 || result.CacheCreationTokens1h > 0 ||
			(result.MultiModelUsage != nil && result.MultiModelUsage.Version == dto.MultiModelBillingVersion &&
				result.MultiModelUsage.Status == dto.MultiModelComplete && result.MultiModelUsage.AdvisorCalls > 0))
}

// ResolveConsumeUsageLookup checks ownership before trying one extra hop for an abnormal stream.
func ResolveConsumeUsageLookup(ctx context.Context, requestID string, tokenID int, allowUpstream bool) (*model.UpstreamUsageLookup, error) {
	if tokenID <= 0 {
		return nil, model.ErrUsageLookupNotFound
	}
	entry, err := model.FindConsumeLogForUsageLookup(ctx, requestID, tokenID)
	if err != nil {
		return nil, err
	}
	local, localErr := entry.UsageForLookup()
	if allowUpstream && local != nil && !local.UsageRecoveredFromUpstream && local.StreamStatus != nil && local.StreamStatus.Status == "error" &&
		entry.SourceId == 0 && entry.UpstreamRequestId != "" {
		if recovered := recoverAbnormalLookup(ctx, entry, local); recovered != nil {
			return recovered, nil
		}
	}
	if localErr != nil {
		return nil, localErr
	}
	return local, nil
}

func recoverAbnormalLookup(ctx context.Context, entry *model.Log, local *model.UpstreamUsageLookup) *model.UpstreamUsageLookup {
	var other map[string]any
	if common.UnmarshalJsonStr(entry.Other, &other) != nil {
		return nil
	}
	// The scalar recovery path must never project a single-model receipt
	// onto a multi-model log. A dedicated recovery path will provide the
	// complete iteration evidence before any adjustment.
	if dto.HasMultiModelBilling(other) {
		return nil
	}
	channel, err := model.GetChannelById(entry.ChannelId, true)
	if err != nil || channel.GetBaseURL() == "" {
		return nil
	}
	key, err := reconciliationChannelKey(channel, other)
	if err != nil {
		return nil
	}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelBaseUrl: channel.GetBaseURL(), ApiKey: key, ChannelSetting: channel.GetSetting(),
	}}
	hopCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	recovered, err := fetchUpstreamUsage(hopCtx, info, entry.UpstreamRequestId, true)
	if err != nil || !usableUpstreamUsage(recovered) || recovered.LocalCountTokens ||
		recovered.UsageRecoveredFromUpstream || recovered.StreamStatus == nil || recovered.StreamStatus.Status != "ok" ||
		(local.UsageSemantic != "" && local.UsageSemantic != recovered.UsageSemantic) {
		return nil
	}
	if err := model.RecordUsageLookupRecovery(ctx, entry, recovered); err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("could not save recovered usage for log %d: %v", entry.Id, err))
	}
	if err := applyDownstreamUsageRecovery(entry, other, local, recovered); err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("could not reconcile recovered usage for log %d: %v", entry.Id, err))
	}
	recovered.UsageRecoveredFromUpstream = true
	recovered.StreamStatus = local.StreamStatus
	return recovered
}

// applyDownstreamUsageRecovery adjusts the original bill only after its first settlement completed.
func applyDownstreamUsageRecovery(entry *model.Log, other map[string]any, local, recovered *upstreamUsageData) error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return nil
	}
	if dto.HasMultiModelBilling(other) {
		return errors.New("multi_model_reconciliation_required: automatic scalar correction refused")
	}
	admin, _ := other["admin_info"].(map[string]any)
	if admin["billing_settlement_status"] != "settled" || other["is_task"] == true {
		return errors.New("original log is not eligible for automatic reconciliation")
	}
	// An unsuccessful log projection is retried from its receipt. An existing manual receipt also wins.
	if receipt, err := model.GetUsageReconciliation(entry.RequestId); err == nil {
		return model.ProjectUsageReconciliation(receipt)
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	unique, err := model.GetLocalConsumeLogByRequestId(entry.RequestId)
	if err != nil {
		return err
	}
	if unique.Id != entry.Id {
		return model.ErrUsageReconciliationConflict
	}
	usage := &dto.Usage{UsageSemantic: local.UsageSemantic}
	copyUpstreamUsage(usage, recovered)
	const operatorID = 0 // Automatic adjustment has no administrator actor.
	backfill := map[string]any{
		"status": "success", "source": model.UsageBackfillSourceDownstreamLookup,
		"reason": "usage_recovered_from_upstream", "usage_recovered_from_upstream": true,
		"upstream_stream_status": recovered.StreamStatus.Status, "checked_at": time.Now().Unix(),
	}
	corrected, err := buildReconciledUsageLog(entry, other, usage, backfill, false, operatorID)
	if err != nil {
		return err
	}
	if !local.LocalCountTokens && corrected.Quota == entry.Quota && sameUpstreamTokenUsage(local, recovered) {
		return nil
	}
	receipt, _, err := model.ApplyUsageReconciliation(entry, corrected, operatorID)
	if err != nil {
		return err
	}
	return model.ProjectUsageReconciliation(receipt)
}

func sameUpstreamTokenUsage(a, b *upstreamUsageData) bool {
	first, second := *a, *b
	first.StreamStatus, second.StreamStatus = nil, nil
	firstMulti, secondMulti := first.MultiModelUsage, second.MultiModelUsage
	first.MultiModelUsage, second.MultiModelUsage = nil, nil
	return first == second && reflect.DeepEqual(firstMulti, secondMulti)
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
	if advisorUsageNeedsBackfill(CurrentClaudeAdvisorPlan(ctx), relayInfo.ClaudeIterations) {
		TryBackfillUsageFromUpstream(ctx, relayInfo, usage)
		return
	}
	isLocalCount := common.GetContextKeyBool(ctx, constant.ContextKeyLocalCountTokens)
	hasInputUsage := usage.PromptTokens > 0 || usage.PromptTokensDetails.CachedTokens > 0 || usage.PromptTokensDetails.CachedCreationTokens > 0 || usage.ClaudeCacheCreation5mTokens > 0 || usage.ClaudeCacheCreation1hTokens > 0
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
	if usage == nil || info == nil || info.ChannelMeta == nil {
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
	if plan := CurrentClaudeAdvisorPlan(c); plan != nil {
		if result.LocalCountTokens || result.UsageSemantic != "anthropic" ||
			(result.StreamStatus != nil && result.StreamStatus.Status != "ok" && !result.UsageRecoveredFromUpstream) {
			return false
		}
		recovered, err := validateRecoveredAdvisorUsage(plan, info.ClaudeIterations, result.MultiModelUsage)
		if err != nil { return false }
		// Replace both dimensions only after the entire report is validated.
		info.ClaudeIterations = recovered
		plan.UsageRecovered = true
	} else if result.MultiModelUsage != nil {
		// An older/unadmitted caller must not mistake multi-model usage for
		// a complete scalar snapshot. Keep its existing fallback untouched.
		return false
	}
	copyUpstreamUsage(usage, result)

	// 保留上游输出曾补算的标记，但输入和缓存已经来自上游回查。
	common.SetContextKey(c, constant.ContextKeyLocalCountTokens, result.LocalCountTokens)
	common.SetContextKey(c, constant.ContextKeyUsageBackfilledFromUpstream, true)

	logger.LogInfo(c, fmt.Sprintf(
		"usage backfilled from upstream: prompt=%d completion=%d cache_read=%d cache_creation=%d (upstream_request_id=%s)",
		usage.PromptTokens, usage.CompletionTokens, result.CacheReadTokens, result.CacheCreationTokens, upstreamRequestId))
	return true
}

func copyUpstreamUsage(usage *dto.Usage, result *upstreamUsageData) {
	usage.PromptTokens = result.PromptTokens
	// 回查是上游已结算的完整快照，不能保留下游先前估算的输出。
	usage.CompletionTokens = result.CompletionTokens
	// 缓存拆分必须一并补齐：缓存读单价通常只有输入价的十分之一，
	// 只补总量而丢掉拆分会把便宜的缓存读按满价计费，仍然算贵。
	usage.PromptTokensDetails.CachedTokens = result.CacheReadTokens
	usage.PromptTokensDetails.CachedCreationTokens = result.CacheCreationTokens
	usage.ClaudeCacheCreation5mTokens = result.CacheCreationTokens5m
	usage.ClaudeCacheCreation1hTokens = result.CacheCreationTokens1h
	usage.CompletionTokenDetails.ImageTokens = result.ImageTokens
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
}

// waitAndFetchUpstreamUsage 按 upstreamUsageBackfillWaits 递增等待并重试回查，拿到即返回。
//
// 总期限独立于已取消的客户端 context；404、鉴权失败等确定性错误不重试。
func waitAndFetchUpstreamUsage(c *gin.Context, info *relaycommon.RelayInfo, upstreamRequestId string) *upstreamUsageData {
	parent, waits, deadline := context.Background(), upstreamUsageBackfillWaits, upstreamUsageBackfillDeadline
	manual := c.GetBool("manual_usage_backfill")
	if manual {
		parent, waits, deadline = c.Request.Context(), []time.Duration{0}, upstreamUsageBackfillTimeout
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
			if plan := CurrentClaudeAdvisorPlan(c); plan != nil {
				if result.MultiModelUsage == nil || result.MultiModelUsage.Version != dto.MultiModelBillingVersion {
					reason = "multi_model_usage_unsupported"
					return nil
				}
				if _, validationErr := validateRecoveredAdvisorUsage(plan, info.ClaudeIterations, result.MultiModelUsage); validationErr != nil ||
					result.LocalCountTokens || result.UsageSemantic != "anthropic" ||
					(result.StreamStatus != nil && result.StreamStatus.Status != "ok" && !result.UsageRecoveredFromUpstream) {
					reason = "multi_model_usage_incomplete"
					continue
				}
			} else if result.MultiModelUsage != nil {
				reason = "multi_model_admission_missing"
				return nil
			}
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

	client, err := GetHttpClientWithProxy(info.ChannelSetting.Proxy)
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
