package probe

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/internal/repo/opsdb/models"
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
