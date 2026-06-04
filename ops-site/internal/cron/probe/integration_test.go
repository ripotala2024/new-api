package probe

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
)

// TestIntegration_ProbeFailure_RuleEvaluation_AuditLog 端到端集成测试
// 验证：探活失败 → 规则评估 → audit_log 写入的完整流程
func TestIntegration_ProbeFailure_RuleEvaluation_AuditLog(t *testing.T) {
	// === Arrange ===
	db := setupIntegrationDB(t)

	// 初始化 audit 包全局 DB（必须在 Write 前调用）
	audit.Init(db)

	ruleRepo := opsdb.NewDegradationRuleRepo(db)
	probeRepo := opsdb.NewProbeHistoryRepo(db)
	evaluator := NewEvaluator(ruleRepo, probeRepo, 1*time.Second)

	// 创建两条规则
	consecutiveFailCount := int64(3)
	windowSec := int64(60)
	windowCount := int64(2)

	rules := []models.DegradationRule{
		{
			Name:      "连续失败规则",
			Type:      "consecutive_fail",
			FailCount: &consecutiveFailCount,
			Action:    "disable",
			Enabled:   true,
		},
		{
			Name:        "窗口失败规则",
			Type:        "window_fail_count",
			WindowSec:   &windowSec,
			WindowCount: &windowCount,
			Action:      "alert",
			Enabled:     true,
		},
	}
	for i := range rules {
		err := ruleRepo.Create(context.Background(), &rules[i])
		require.NoError(t, err)
	}

	// 插入探活记录：渠道 100 连续 3 次失败（全部在窗口外，仅触发规则1）
	// 失败记录时间：70s, 80s, 90s 前（超出 60s 窗口）
	channelID := int64(100)
	now := time.Now()
	probes := []models.ProbeHistory{
		{ChannelID: int(channelID), HTTPStatus: 500, TS: now.Add(-70 * time.Second), Source: "test"},
		{ChannelID: int(channelID), HTTPStatus: 503, TS: now.Add(-80 * time.Second), Source: "test"},
		{ChannelID: int(channelID), HTTPStatus: 404, TS: now.Add(-90 * time.Second), Source: "test"},
	}
	for i := range probes {
		err := probeRepo.Insert(context.Background(), &probes[i])
		require.NoError(t, err)
	}

	// 插入探活记录：渠道 200 窗口内 2 次失败 + 最新一次成功（仅触发规则2）
	// 最新记录成功，阻止连续失败规则触发
	channelID2 := int64(200)
	probes2 := []models.ProbeHistory{
		{ChannelID: int(channelID2), HTTPStatus: 200, TS: now.Add(-5 * time.Second), Source: "test"},  // 最新成功
		{ChannelID: int(channelID2), HTTPStatus: 500, TS: now.Add(-15 * time.Second), Source: "test"}, // 失败
		{ChannelID: int(channelID2), HTTPStatus: 404, TS: now.Add(-25 * time.Second), Source: "test"}, // 失败
	}
	for i := range probes2 {
		err := probeRepo.Insert(context.Background(), &probes2[i])
		require.NoError(t, err)
	}

	ctx := context.Background()

	// === Act ===
	hits, err := evaluator.EvaluateAll(ctx, []int64{channelID, channelID2})
	require.NoError(t, err)

	// === Assert: 验证命中结果 ===
	assert.Len(t, hits, 2, "应该命中 2 条规则")

	// 验证规则1命中（连续失败）
	hit1 := findHitByRuleName(hits, "连续失败规则")
	require.NotNil(t, hit1, "应该命中连续失败规则")
	assert.Equal(t, rules[0].ID, hit1.RuleID)
	assert.Equal(t, channelID, hit1.ChannelID)
	assert.Equal(t, "disable", hit1.Action)
	assert.Equal(t, 3, hit1.Detail.Threshold)
	assert.Equal(t, 3, hit1.Detail.ActualValue)
	assert.Len(t, hit1.Detail.ProbeIDs, 3)

	// 验证规则2命中（窗口失败）
	hit2 := findHitByRuleName(hits, "窗口失败规则")
	require.NotNil(t, hit2, "应该命中窗口失败规则")
	assert.Equal(t, rules[1].ID, hit2.RuleID)
	assert.Equal(t, channelID2, hit2.ChannelID)
	assert.Equal(t, "alert", hit2.Action)
	assert.Equal(t, 2, hit2.Detail.Threshold)
	assert.Equal(t, 2, hit2.Detail.ActualValue)
	assert.Len(t, hit2.Detail.ProbeIDs, 2)
	assert.NotNil(t, hit2.Detail.WindowStart)

	// === Assert: 验证 audit_log 写入 ===
	var auditLogs []opsdb.AuditLog
	err = db.Find(&auditLogs).Error
	require.NoError(t, err)
	assert.Len(t, auditLogs, 2, "应该写入 2 条 audit_log")

	// 验证审计记录内容
	for _, log := range auditLogs {
		assert.Contains(t, log.Actor, "ops-site:auto:R", "Actor 应该包含规则 ID")
		assert.Equal(t, "degradation_rule.hit", log.Action)
		assert.Equal(t, "channel", log.ObjectType)
		assert.NotEmpty(t, log.ObjectId)
		assert.NotEmpty(t, log.Context, "Context 应该包含规则详情")

		// 验证 Context JSON 包含必要字段
		assert.Contains(t, log.Context, "rule_id")
		assert.Contains(t, log.Context, "rule_name")
		assert.Contains(t, log.Context, "threshold")
		assert.Contains(t, log.Context, "actual_value")
		assert.Contains(t, log.Context, "probe_ids")
	}
}

// setupIntegrationDB 创建集成测试数据库（包含所有必要的表）
func setupIntegrationDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)

	// 迁移所有相关表
	err = db.AutoMigrate(
		&models.DegradationRule{},
		&models.ProbeHistory{},
		&opsdb.AuditLog{},
	)
	require.NoError(t, err)

	return db
}

// findHitByRuleName 从命中列表中查找指定规则名的命中
func findHitByRuleName(hits []RuleHit, name string) *RuleHit {
	for i := range hits {
		if hits[i].RuleName == name {
			return &hits[i]
		}
	}
	return nil
}
