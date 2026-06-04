package probe

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
)

// setupTestDB 创建内存数据库用于测试
func setupTestDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)

	// 迁移表结构
	err = db.AutoMigrate(&models.DegradationRule{}, &models.ProbeHistory{})
	require.NoError(t, err)

	return db
}

// TestEvaluateConsecutiveFail_ExactlyN_ShouldTrigger 测试恰好 N 次失败应触发规则
func TestEvaluateConsecutiveFail_ExactlyN_ShouldTrigger(t *testing.T) {
	// Arrange
	db := setupTestDB(t)
	ruleRepo := opsdb.NewDegradationRuleRepo(db)
	probeRepo := opsdb.NewProbeHistoryRepo(db)

	evaluator := NewEvaluator(ruleRepo, probeRepo, 5*time.Second)

	failCount := int64(3)
	rule := models.DegradationRule{
		Name:      "Test Consecutive Fail Rule",
		Type:      "consecutive_fail",
		FailCount: &failCount,
		Action:    "disable",
		Enabled:   true,
	}
	err := ruleRepo.Create(context.Background(), &rule)
	require.NoError(t, err)

	channelID := int64(100)
	now := time.Now()

	// 插入 3 条探活记录，全部失败（HTTPStatus >= 300）
	probes := []models.ProbeHistory{
		{ChannelID: int(channelID), HTTPStatus: 500, TS: now.Add(-10 * time.Second)},
		{ChannelID: int(channelID), HTTPStatus: 404, TS: now.Add(-20 * time.Second)},
		{ChannelID: int(channelID), HTTPStatus: 503, TS: now.Add(-30 * time.Second)},
	}
	for i := range probes {
		err := probeRepo.Insert(context.Background(), &probes[i])
		require.NoError(t, err)
	}

	ctx := context.Background()

	// Act
	hit, err := evaluator.evaluateConsecutiveFail(ctx, rule, channelID)

	// Assert
	assert.NoError(t, err)
	assert.NotNil(t, hit, "应该触发规则")
	if hit != nil {
		assert.Equal(t, rule.ID, hit.RuleID)
		assert.Equal(t, rule.Name, hit.RuleName)
		assert.Equal(t, channelID, hit.ChannelID)
		assert.Equal(t, rule.Action, hit.Action)
		assert.Equal(t, 3, hit.Detail.Threshold)
		assert.Equal(t, 3, hit.Detail.ActualValue)
		assert.Len(t, hit.Detail.ProbeIDs, 3)
	}
}

// TestEvaluateConsecutiveFail_NMinus1_ShouldNotTrigger 测试 N-1 次失败不应触发规则
func TestEvaluateConsecutiveFail_NMinus1_ShouldNotTrigger(t *testing.T) {
	// Arrange
	db := setupTestDB(t)
	ruleRepo := opsdb.NewDegradationRuleRepo(db)
	probeRepo := opsdb.NewProbeHistoryRepo(db)

	evaluator := NewEvaluator(ruleRepo, probeRepo, 5*time.Second)

	failCount := int64(3)
	rule := models.DegradationRule{
		Name:      "Test Consecutive Fail Rule",
		Type:      "consecutive_fail",
		FailCount: &failCount,
		Action:    "disable",
		Enabled:   true,
	}
	err := ruleRepo.Create(context.Background(), &rule)
	require.NoError(t, err)

	channelID := int64(100)
	now := time.Now()

	// 插入 3 条探活记录，只有 2 条失败（第一条成功 HTTPStatus 200）
	probes := []models.ProbeHistory{
		{ChannelID: int(channelID), HTTPStatus: 200, TS: now.Add(-10 * time.Second)}, // 成功
		{ChannelID: int(channelID), HTTPStatus: 404, TS: now.Add(-20 * time.Second)}, // 失败
		{ChannelID: int(channelID), HTTPStatus: 503, TS: now.Add(-30 * time.Second)}, // 失败
	}
	for i := range probes {
		err := probeRepo.Insert(context.Background(), &probes[i])
		require.NoError(t, err)
	}

	ctx := context.Background()

	// Act
	hit, err := evaluator.evaluateConsecutiveFail(ctx, rule, channelID)

	// Assert
	assert.NoError(t, err)
	assert.Nil(t, hit, "不应该触发规则（只有 2 次失败）")
}

// TestEvaluateConsecutiveFail_InsufficientRecords_ShouldNotTrigger 测试记录不足不应触发规则
func TestEvaluateConsecutiveFail_InsufficientRecords_ShouldNotTrigger(t *testing.T) {
	// Arrange
	db := setupTestDB(t)
	ruleRepo := opsdb.NewDegradationRuleRepo(db)
	probeRepo := opsdb.NewProbeHistoryRepo(db)

	evaluator := NewEvaluator(ruleRepo, probeRepo, 5*time.Second)

	failCount := int64(3)
	rule := models.DegradationRule{
		Name:      "Test Consecutive Fail Rule",
		Type:      "consecutive_fail",
		FailCount: &failCount,
		Action:    "disable",
		Enabled:   true,
	}
	err := ruleRepo.Create(context.Background(), &rule)
	require.NoError(t, err)

	channelID := int64(100)
	now := time.Now()

	// 插入只有 2 条探活记录（少于阈值 3），全部失败
	probes := []models.ProbeHistory{
		{ChannelID: int(channelID), HTTPStatus: 500, TS: now.Add(-10 * time.Second)},
		{ChannelID: int(channelID), HTTPStatus: 503, TS: now.Add(-20 * time.Second)},
	}
	for i := range probes {
		err := probeRepo.Insert(context.Background(), &probes[i])
		require.NoError(t, err)
	}

	ctx := context.Background()

	// Act
	hit, err := evaluator.evaluateConsecutiveFail(ctx, rule, channelID)

	// Assert
	assert.NoError(t, err)
	assert.Nil(t, hit, "不应该触发规则（记录不足）")
}

// TestEvaluateWindowFailCount_ExactlyM_ShouldTrigger 测试窗口内恰好 M 次失败应触发规则
func TestEvaluateWindowFailCount_ExactlyM_ShouldTrigger(t *testing.T) {
	// Arrange
	db := setupTestDB(t)
	ruleRepo := opsdb.NewDegradationRuleRepo(db)
	probeRepo := opsdb.NewProbeHistoryRepo(db)

	evaluator := NewEvaluator(ruleRepo, probeRepo, 5*time.Second)

	windowSec := int64(60)    // 60 秒窗口
	windowCount := int64(3)   // 窗口内 3 次失败触发
	rule := models.DegradationRule{
		Name:        "Test Window Fail Count Rule",
		Type:        "window_fail_count",
		WindowSec:   &windowSec,
		WindowCount: &windowCount,
		Action:      "alert",
		Enabled:     true,
	}
	err := ruleRepo.Create(context.Background(), &rule)
	require.NoError(t, err)

	channelID := int64(200)
	now := time.Now()

	// 插入 5 条探活记录，窗口内有 3 条失败（在 60 秒内）
	probes := []models.ProbeHistory{
		{ChannelID: int(channelID), HTTPStatus: 500, TS: now.Add(-10 * time.Second)}, // 失败，窗口内
		{ChannelID: int(channelID), HTTPStatus: 200, TS: now.Add(-20 * time.Second)}, // 成功，窗口内
		{ChannelID: int(channelID), HTTPStatus: 404, TS: now.Add(-30 * time.Second)}, // 失败，窗口内
		{ChannelID: int(channelID), HTTPStatus: 503, TS: now.Add(-40 * time.Second)}, // 失败，窗口内
		{ChannelID: int(channelID), HTTPStatus: 200, TS: now.Add(-50 * time.Second)}, // 成功，窗口内
	}
	for i := range probes {
		err := probeRepo.Insert(context.Background(), &probes[i])
		require.NoError(t, err)
	}

	ctx := context.Background()

	// Act
	hit, err := evaluator.evaluateWindowFailCount(ctx, rule, channelID)

	// Assert
	assert.NoError(t, err)
	assert.NotNil(t, hit, "应该触发规则（窗口内 3 次失败）")
	if hit != nil {
		assert.Equal(t, rule.ID, hit.RuleID)
		assert.Equal(t, rule.Name, hit.RuleName)
		assert.Equal(t, channelID, hit.ChannelID)
		assert.Equal(t, rule.Action, hit.Action)
		assert.Equal(t, 3, hit.Detail.Threshold)
		assert.Equal(t, 3, hit.Detail.ActualValue)
		assert.Len(t, hit.Detail.ProbeIDs, 3)
		assert.NotNil(t, hit.Detail.WindowStart)
	}
}

// TestEvaluateWindowFailCount_MMinus1_ShouldNotTrigger 测试窗口内 M-1 次失败不应触发规则
func TestEvaluateWindowFailCount_MMinus1_ShouldNotTrigger(t *testing.T) {
	// Arrange
	db := setupTestDB(t)
	ruleRepo := opsdb.NewDegradationRuleRepo(db)
	probeRepo := opsdb.NewProbeHistoryRepo(db)

	evaluator := NewEvaluator(ruleRepo, probeRepo, 5*time.Second)

	windowSec := int64(60)
	windowCount := int64(3)
	rule := models.DegradationRule{
		Name:        "Test Window Fail Count Rule",
		Type:        "window_fail_count",
		WindowSec:   &windowSec,
		WindowCount: &windowCount,
		Action:      "alert",
		Enabled:     true,
	}
	err := ruleRepo.Create(context.Background(), &rule)
	require.NoError(t, err)

	channelID := int64(200)
	now := time.Now()

	// 插入 4 条探活记录，窗口内只有 2 条失败（M-1 次）
	probes := []models.ProbeHistory{
		{ChannelID: int(channelID), HTTPStatus: 500, TS: now.Add(-10 * time.Second)}, // 失败，窗口内
		{ChannelID: int(channelID), HTTPStatus: 200, TS: now.Add(-20 * time.Second)}, // 成功，窗口内
		{ChannelID: int(channelID), HTTPStatus: 404, TS: now.Add(-30 * time.Second)}, // 失败，窗口内
		{ChannelID: int(channelID), HTTPStatus: 200, TS: now.Add(-40 * time.Second)}, // 成功，窗口内
	}
	for i := range probes {
		err := probeRepo.Insert(context.Background(), &probes[i])
		require.NoError(t, err)
	}

	ctx := context.Background()

	// Act
	hit, err := evaluator.evaluateWindowFailCount(ctx, rule, channelID)

	// Assert
	assert.NoError(t, err)
	assert.Nil(t, hit, "不应该触发规则（窗口内只有 2 次失败）")
}

// TestEvaluateWindowFailCount_OutsideWindow_ShouldNotTrigger 测试窗口外失败不应计入
func TestEvaluateWindowFailCount_OutsideWindow_ShouldNotTrigger(t *testing.T) {
	// Arrange
	db := setupTestDB(t)
	ruleRepo := opsdb.NewDegradationRuleRepo(db)
	probeRepo := opsdb.NewProbeHistoryRepo(db)

	evaluator := NewEvaluator(ruleRepo, probeRepo, 5*time.Second)

	windowSec := int64(60)
	windowCount := int64(3)
	rule := models.DegradationRule{
		Name:        "Test Window Fail Count Rule",
		Type:        "window_fail_count",
		WindowSec:   &windowSec,
		WindowCount: &windowCount,
		Action:      "alert",
		Enabled:     true,
	}
	err := ruleRepo.Create(context.Background(), &rule)
	require.NoError(t, err)

	channelID := int64(200)
	now := time.Now()

	// 插入 5 条探活记录，窗口内只有 2 条失败，窗口外有 2 条失败（不应计入）
	probes := []models.ProbeHistory{
		{ChannelID: int(channelID), HTTPStatus: 500, TS: now.Add(-10 * time.Second)},  // 失败，窗口内
		{ChannelID: int(channelID), HTTPStatus: 200, TS: now.Add(-20 * time.Second)},  // 成功，窗口内
		{ChannelID: int(channelID), HTTPStatus: 404, TS: now.Add(-30 * time.Second)},  // 失败，窗口内
		{ChannelID: int(channelID), HTTPStatus: 503, TS: now.Add(-70 * time.Second)},  // 失败，窗口外（70秒前）
		{ChannelID: int(channelID), HTTPStatus: 500, TS: now.Add(-80 * time.Second)},  // 失败，窗口外（80秒前）
	}
	for i := range probes {
		err := probeRepo.Insert(context.Background(), &probes[i])
		require.NoError(t, err)
	}

	ctx := context.Background()

	// Act
	hit, err := evaluator.evaluateWindowFailCount(ctx, rule, channelID)

	// Assert
	assert.NoError(t, err)
	assert.Nil(t, hit, "不应该触发规则（窗口外的失败不应计入）")
}
