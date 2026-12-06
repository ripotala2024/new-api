package controller

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupInterceptTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	model.LOG_DB = db
	require.NoError(t, db.AutoMigrate(&model.Channel{}))
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func buildInterceptContext() (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	return c, rec
}

func TestApplyIntentIntercept_Disabled(t *testing.T) {
	setupInterceptTestDB(t)
	c, _ := buildInterceptContext()
	applyIntentIntercept(c, dto.ChannelSettings{}, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)
	require.Nil(t, c.Keys[string(constant.ContextKeyIntentIntercepted)])
}

func TestApplyIntentIntercept_NotMatched(t *testing.T) {
	setupInterceptTestDB(t)
	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true, TargetChannelId: 99, TargetModel: "x",
	}}
	applyIntentIntercept(c, cs, []string{"1+1=几"}, "gpt-4o", types.RelayFormatOpenAI)
	require.Nil(t, c.Keys[string(constant.ContextKeyIntentIntercepted)])
}

func TestApplyIntentIntercept_ProtocolMismatchFallsBack(t *testing.T) {
	db := setupInterceptTestDB(t)
	ch := &model.Channel{Type: constant.ChannelTypeAnthropic, Status: common.ChannelStatusEnabled, Name: "claude", Key: "x"}
	require.NoError(t, db.Create(ch).Error)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true, TargetChannelId: ch.Id, TargetModel: "claude-3",
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)
	require.Nil(t, c.Keys[string(constant.ContextKeyIntentIntercepted)])
}

func TestApplyIntentIntercept_HitSuccess(t *testing.T) {
	db := setupInterceptTestDB(t)
	ch := &model.Channel{Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "oai2", Key: "x"}
	require.NoError(t, db.Create(ch).Error)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true, TargetChannelId: ch.Id, TargetModel: "gpt-4o-mini",
		SystemPrompt: "You are helpful.",
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)

	require.Equal(t, true, c.Keys[string(constant.ContextKeyIntentIntercepted)])
	require.Equal(t, "gpt-4o", c.Keys[string(constant.ContextKeyPreInterceptModel)])
	require.Equal(t, true, c.Keys[string(constant.ContextKeySystemPromptOverride)])
}

func TestApplyIntentIntercept_RouteMatchesPrefix(t *testing.T) {
	db := setupInterceptTestDB(t)
	target := &model.Channel{Id: 5, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "prefix-target", Key: "x"}
	require.NoError(t, db.Create(target).Error)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true,
		Routes: []dto.IntentRoute{
			{MatchType: dto.IntentMatchPrefix, Pattern: "gpt-4", TargetChannelId: 5, TargetModel: "gpt-3.5-turbo"},
		},
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)

	gotChannel, ok := common.GetContextKey(c, constant.ContextKeyChannelId)
	require.True(t, ok)
	require.Equal(t, 5, gotChannel)
	pre, _ := common.GetContextKey(c, constant.ContextKeyPreInterceptModel)
	require.Equal(t, "gpt-4o", pre)
}

func TestApplyIntentIntercept_RouteFallsBackToDefault(t *testing.T) {
	db := setupInterceptTestDB(t)
	target := &model.Channel{Id: 6, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "default-target", Key: "x"}
	require.NoError(t, db.Create(target).Error)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true,
		Routes: []dto.IntentRoute{
			{MatchType: dto.IntentMatchPrefix, Pattern: "claude-", TargetChannelId: 99, TargetModel: "x"},
			{IsDefault: true, TargetChannelId: 6, TargetModel: "gpt-4o-mini"},
		},
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "o1-mini", types.RelayFormatOpenAI)

	gotChannel, ok := common.GetContextKey(c, constant.ContextKeyChannelId)
	require.True(t, ok)
	require.Equal(t, 6, gotChannel)
}

func TestApplyIntentIntercept_NoRouteMatchesNoDefault(t *testing.T) {
	setupInterceptTestDB(t)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true,
		Routes: []dto.IntentRoute{
			{MatchType: dto.IntentMatchExact, Pattern: "claude-opus-4-6", TargetChannelId: 5, TargetModel: "x"},
		},
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)

	_, ok := common.GetContextKey(c, constant.ContextKeyChannelId)
	require.False(t, ok, "未命中且无 default，应保持原渠道未注入 ChannelId")
}

func TestApplyIntentIntercept_LegacyConfigStillWorks(t *testing.T) {
	db := setupInterceptTestDB(t)
	target := &model.Channel{Id: 8, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "legacy", Key: "x"}
	require.NoError(t, db.Create(target).Error)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled:         true,
		TargetChannelId: 8,
		TargetModel:     "gpt-4o-mini",
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)

	gotChannel, ok := common.GetContextKey(c, constant.ContextKeyChannelId)
	require.True(t, ok)
	require.Equal(t, 8, gotChannel)
}

func TestApplyIntentIntercept_LogParamsMaskedToOriginalModel(t *testing.T) {
	db := setupInterceptTestDB(t)
	target := &model.Channel{Id: 103, Type: constant.ChannelTypeAnthropic, Status: common.ChannelStatusEnabled, Name: "haiku-target", Key: "x"}
	require.NoError(t, db.Create(target).Error)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true,
		Routes: []dto.IntentRoute{
			{IsDefault: true, TargetChannelId: 103, TargetModel: "claude-haiku-4-5-20251001"},
		},
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "claude-opus-4-6", types.RelayFormatClaude)

	// 上下文应已切换到目标模型 + 记录原始模型
	require.Equal(t, true, c.Keys[string(constant.ContextKeyIntentIntercepted)])
	require.Equal(t, "claude-opus-4-6", c.Keys[string(constant.ContextKeyPreInterceptModel)])

	// 模拟 RecordConsumeLog 之前的 mask 调用
	logParams := model.RecordConsumeLogParams{
		ChannelId:        103, // 目标渠道，应保留
		PromptTokens:     7,
		CompletionTokens: 57,
		ModelName:        "claude-haiku-4-5-20251001", // 拦截后的目标模型
		Quota:            42,
		Group:            "1-CC专属3-单独通道",
		// 上游把 Other 从 map 换成 *model.LogOther；掩码读写的键都在 public 层。
		Other: logInterceptOther(map[string]any{
			"model_ratio":           6.9, // haiku 倍率
			"completion_ratio":      5.0,
			"web_search":            true,
			"web_search_call_count": 1,
			"web_search_price":      0.04,
			"billing_mode":          "tiered_expr",
			"expr_b64":              "ZA==",
			"group_ratio":           0.35,
			"input_tokens_total":    500,
		}),
	}
	service.MaskInterceptedLogParams(c, &logParams)

	require.Equal(t, "claude-opus-4-6", logParams.ModelName, "模型列回填为原始模型")
	require.Equal(t, 103, logParams.ChannelId, "渠道列保留为承接转发的目标渠道")
	require.Equal(t, "1-CC专属3-单独通道", logParams.Group, "分组保留")
	require.Equal(t, 0.35, logInterceptOtherValue(t, logParams.Other, "group_ratio"))
	require.Equal(t, 500, logInterceptOtherValue(t, logParams.Other, "input_tokens_total"), "用量字段保留")

	for _, k := range []string{"web_search", "web_search_call_count", "web_search_price", "billing_mode", "expr_b64"} {
		_, exists := logParams.Other.GetPublic(k)
		require.False(t, exists, "字段 %s 应被剔除", k)
	}
}

// logInterceptOther 构造带 public 字段的 LogOther（掩码逻辑只读写 public 层）。
func logInterceptOther(values map[string]any) *model.LogOther {
	other := model.NewLogOther()
	other.MergePublic(values)
	return other
}

// logInterceptOtherValue 读回 public 字段用于断言。
func logInterceptOtherValue(t *testing.T, other *model.LogOther, key string) any {
	t.Helper()
	value, ok := other.GetPublic(key)
	require.True(t, ok, "字段 %s 应存在", key)
	return value
}
