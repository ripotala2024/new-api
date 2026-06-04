package probe

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
)

// Evaluator 规则评估器
type Evaluator struct {
	ruleRepo  *opsdb.DegradationRuleRepo
	probeRepo *opsdb.ProbeHistoryRepo
	// TODO: 添加 audit.Auditor 依赖（internal/audit 包暂未实现）
	// auditClient audit.Auditor

	// 规则缓存（5s TTL）
	cacheMu       sync.RWMutex
	cachedRules   []models.DegradationRule
	cacheExpireAt time.Time
	cacheTTL      time.Duration
}

func NewEvaluator(
	ruleRepo *opsdb.DegradationRuleRepo,
	probeRepo *opsdb.ProbeHistoryRepo,
	// auditClient audit.Auditor, // TODO: 恢复此参数
	cacheTTL time.Duration,
) *Evaluator {
	return &Evaluator{
		ruleRepo:  ruleRepo,
		probeRepo: probeRepo,
		// auditClient: auditClient, // TODO: 恢复此赋值
		cacheTTL: cacheTTL,
	}
}

// loadRules 从缓存或 DB 加载规则
func (e *Evaluator) loadRules(ctx context.Context) ([]models.DegradationRule, error) {
	e.cacheMu.RLock()
	if time.Now().Before(e.cacheExpireAt) && len(e.cachedRules) > 0 {
		rules := e.cachedRules
		e.cacheMu.RUnlock()
		return rules, nil
	}
	e.cacheMu.RUnlock()

	// 缓存过期，重新加载
	rules, err := e.ruleRepo.GetEnabled(ctx)
	if err != nil {
		return nil, fmt.Errorf("load enabled rules: %w", err)
	}

	e.cacheMu.Lock()
	e.cachedRules = rules
	e.cacheExpireAt = time.Now().Add(e.cacheTTL)
	e.cacheMu.Unlock()

	return rules, nil
}

// EvaluateAll 评估所有渠道，返回命中结果
func (e *Evaluator) EvaluateAll(ctx context.Context, channelIDs []int64) ([]RuleHit, error) {
	rules, err := e.loadRules(ctx)
	if err != nil {
		return nil, fmt.Errorf("load rules: %w", err)
	}

	var hits []RuleHit
	for _, channelID := range channelIDs {
		for _, rule := range rules {
			if !rule.Enabled {
				continue
			}
			hit, err := e.evaluateRule(ctx, rule, channelID)
			if err != nil {
				// 记录错误但继续评估（故障隔离）
				// TODO: 添加日志框架后记录
				// logger.Errorf("evaluate rule %d (%s) for channel %d: %v", rule.ID, rule.Name, channelID, err)
				continue
			}
			if hit != nil {
				hits = append(hits, *hit)
			}
		}
	}

	// 批量写 audit_log
	for _, hit := range hits {
		if err := e.writeAuditLog(ctx, hit); err != nil {
			return nil, fmt.Errorf("write audit log: %w", err) // audit-first 原则
		}
	}

	return hits, nil
}

// evaluateRule 单个规则评估单个渠道
func (e *Evaluator) evaluateRule(ctx context.Context, rule models.DegradationRule, channelID int64) (*RuleHit, error) {
	switch rule.Type {
	case "consecutive_fail":
		return e.evaluateConsecutiveFail(ctx, rule, channelID)
	case "window_fail_count":
		return e.evaluateWindowFailCount(ctx, rule, channelID)
	default:
		return nil, fmt.Errorf("unknown rule type: %s", rule.Type)
	}
}

// writeAuditLog 写入 audit_log（占位实现，等待 internal/audit 包）
func (e *Evaluator) writeAuditLog(ctx context.Context, hit RuleHit) error {
	// TODO: 恢复以下实现
	// contextJSON, _ := json.Marshal(map[string]interface{}{
	// 	"rule_id":      hit.RuleID,
	// 	"rule_name":    hit.RuleName,
	// 	"threshold":    hit.Detail.Threshold,
	// 	"actual_value": hit.Detail.ActualValue,
	// 	"probe_ids":    hit.Detail.ProbeIDs,
	// 	"window_start": hit.Detail.WindowStart,
	// })
	//
	// entry := audit.Entry{
	// 	Actor:      audit.AutoActor(fmt.Sprintf("R%d", hit.RuleID)),
	// 	Action:     "degradation_rule_hit",
	// 	ObjectType: "channel",
	// 	ObjectID:   fmt.Sprintf("%d", hit.ChannelID),
	// 	Context:    contextJSON,
	// }
	//
	// _, err := e.auditClient.Write(ctx, entry)
	// return err
	return nil
}

// evaluateConsecutiveFail 评估连续失败规则
func (e *Evaluator) evaluateConsecutiveFail(ctx context.Context, rule models.DegradationRule, channelID int64) (*RuleHit, error) {
	if rule.FailCount == nil || *rule.FailCount <= 0 {
		return nil, fmt.Errorf("invalid fail_count for consecutive_fail rule")
	}

	failCount := *rule.FailCount
	probes, err := e.probeRepo.GetLatestN(ctx, channelID, int(failCount))
	if err != nil {
		return nil, fmt.Errorf("get latest %d probes: %w", failCount, err)
	}

	if len(probes) < int(failCount) {
		return nil, nil // 记录不足，不触发
	}

	// 检查是否全部失败
	var failedProbeIDs []int64
	for _, p := range probes {
		if !p.Success() {
			failedProbeIDs = append(failedProbeIDs, p.ID)
		}
	}

	if len(failedProbeIDs) == int(failCount) {
		return &RuleHit{
			RuleID:    rule.ID,
			RuleName:  rule.Name,
			ChannelID: channelID,
			Action:    rule.Action,
			Detail: RuleHitDetail{
				Threshold:   int(failCount),
				ActualValue: len(failedProbeIDs),
				ProbeIDs:    failedProbeIDs,
			},
		}, nil
	}

	return nil, nil
}

// evaluateWindowFailCount 评估窗口失败数规则
func (e *Evaluator) evaluateWindowFailCount(ctx context.Context, rule models.DegradationRule, channelID int64) (*RuleHit, error) {
	if rule.WindowSec == nil || *rule.WindowSec <= 0 || rule.WindowCount == nil || *rule.WindowCount <= 0 {
		return nil, fmt.Errorf("invalid window_sec or window_count for window_fail_count rule")
	}

	windowSec := *rule.WindowSec
	windowCount := *rule.WindowCount
	windowStart := time.Now().Add(-time.Duration(windowSec) * time.Second)

	probes, err := e.probeRepo.GetSince(ctx, channelID, windowStart)
	if err != nil {
		return nil, fmt.Errorf("get probes since %v: %w", windowStart, err)
	}

	// 统计失败数
	var failedProbeIDs []int64
	for _, p := range probes {
		if !p.Success() {
			failedProbeIDs = append(failedProbeIDs, p.ID)
		}
	}

	if len(failedProbeIDs) >= int(windowCount) {
		return &RuleHit{
			RuleID:    rule.ID,
			RuleName:  rule.Name,
			ChannelID: channelID,
			Action:    rule.Action,
			Detail: RuleHitDetail{
				Threshold:   int(windowCount),
				ActualValue: len(failedProbeIDs),
				ProbeIDs:    failedProbeIDs,
				WindowStart: &windowStart,
			},
		}, nil
	}

	return nil, nil
}
