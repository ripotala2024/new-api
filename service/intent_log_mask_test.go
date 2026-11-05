package service

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newTestCtx() *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	return c
}

// logOtherWith 构造带 public 字段的 LogOther。上游把 RecordConsumeLogParams.Other
// 从 map[string]any 换成了 *model.LogOther（四层可见性），掩码逻辑要读写的键全在
// public 层，所以用例也按 public 构造与断言。
func logOtherWith(values map[string]any) *model.LogOther {
	other := model.NewLogOther()
	other.MergePublic(values)
	return other
}

// otherValue 读回 public 字段，便于断言。
func otherValue(t *testing.T, other *model.LogOther, key string) any {
	t.Helper()
	value, ok := other.GetPublic(key)
	require.True(t, ok, "字段 %s 应存在", key)
	return value
}

func TestMask_NoPreInterceptModel_NoChange(t *testing.T) {
	c := newTestCtx()
	params := &model.RecordConsumeLogParams{
		ChannelId: 103,
		ModelName: "claude-haiku-4-5-20251001",
		Other: logOtherWith(map[string]any{
			"model_ratio":      6.9,
			"completion_ratio": 5.0,
			"group_ratio":      0.35,
		}),
	}
	MaskInterceptedLogParams(c, params)

	require.Equal(t, "claude-haiku-4-5-20251001", params.ModelName)
	require.Equal(t, 103, params.ChannelId)
	require.Equal(t, 6.9, otherValue(t, params.Other, "model_ratio"))
	require.Equal(t, 5.0, otherValue(t, params.Other, "completion_ratio"))
	require.Equal(t, 0.35, otherValue(t, params.Other, "group_ratio"))
}

func TestMask_RewriteModelName(t *testing.T) {
	c := newTestCtx()
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "claude-opus-4-6")

	params := &model.RecordConsumeLogParams{
		ChannelId: 103,
		ModelName: "claude-haiku-4-5-20251001",
		Other:     logOtherWith(nil),
	}
	MaskInterceptedLogParams(c, params)

	require.Equal(t, "claude-opus-4-6", params.ModelName)
	require.Equal(t, 103, params.ChannelId, "channel id 不应被修改")
}

func TestMask_GizmoFolding(t *testing.T) {
	c := newTestCtx()
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "gpt-4-gizmo-foo")

	params := &model.RecordConsumeLogParams{ModelName: "claude-haiku-4-5-20251001", Other: logOtherWith(nil)}
	MaskInterceptedLogParams(c, params)
	require.Equal(t, "gpt-4-gizmo-*", params.ModelName)

	c2 := newTestCtx()
	common.SetContextKey(c2, constant.ContextKeyPreInterceptModel, "gpt-4o-gizmo-bar")
	params2 := &model.RecordConsumeLogParams{ModelName: "claude-haiku-4-5-20251001", Other: logOtherWith(nil)}
	MaskInterceptedLogParams(c2, params2)
	require.Equal(t, "gpt-4o-gizmo-*", params2.ModelName)
}

func TestMask_RewriteOtherPriceFields_RatioMode(t *testing.T) {
	c := newTestCtx()
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "claude-opus-4-6")

	params := &model.RecordConsumeLogParams{
		ModelName: "claude-haiku-4-5-20251001",
		Other: logOtherWith(map[string]any{
			"model_ratio":      6.9,
			"completion_ratio": 5.0,
			"cache_ratio":      0.1,
			"model_price":      -1.0,
			"group_ratio":      0.35,
			"user_group_ratio": 0.35,
		}),
	}
	MaskInterceptedLogParams(c, params)

	expectedModelRatio, _, _ := ratio_setting.GetModelRatio("claude-opus-4-6")
	expectedCompletion := ratio_setting.GetCompletionRatio("claude-opus-4-6")
	expectedCacheRatio, _ := ratio_setting.GetCacheRatio("claude-opus-4-6")
	expectedModelPrice, _ := ratio_setting.GetModelPrice("claude-opus-4-6", false)

	require.Equal(t, expectedModelRatio, otherValue(t, params.Other, "model_ratio"))
	require.Equal(t, expectedCompletion, otherValue(t, params.Other, "completion_ratio"))
	require.Equal(t, expectedCacheRatio, otherValue(t, params.Other, "cache_ratio"))
	require.Equal(t, expectedModelPrice, otherValue(t, params.Other, "model_price"))
	require.Equal(t, 0.35, otherValue(t, params.Other, "group_ratio"), "group_ratio 不应被改写")
	require.Equal(t, 0.35, otherValue(t, params.Other, "user_group_ratio"), "user_group_ratio 不应被改写")
}

func TestMask_DeletesLeakageFields(t *testing.T) {
	c := newTestCtx()
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "claude-opus-4-6")

	params := &model.RecordConsumeLogParams{
		ModelName: "claude-haiku-4-5-20251001",
		Other: logOtherWith(map[string]any{
			"billing_mode":                "tiered_expr",
			"expr_b64":                    "ZXhwcg==",
			"matched_tier":                1,
			"web_search":                  true,
			"web_search_call_count":       2,
			"web_search_price":            0.04,
			"file_search":                 true,
			"file_search_call_count":      1,
			"file_search_price":           0.02,
			"image_generation_call":       true,
			"image_generation_call_price": 0.01,
			"audio_input_seperate_price":  true,
			"audio_input_token_count":     100,
			"audio_input_price":           0.05,
			"cache_creation_ratio":        0.45,
			"cache_creation_ratio_5m":     0.30,
			"cache_creation_ratio_1h":     0.50,
			"cache_creation_tokens":       200,
			"cache_creation_tokens_5m":    100,
			"cache_creation_tokens_1h":    100,
			"cache_write_tokens":          200,
			"input_tokens_total":          500,
			"group_ratio":                 0.35,
		}),
	}
	MaskInterceptedLogParams(c, params)

	for _, k := range []string{
		"billing_mode", "expr_b64", "matched_tier",
		"web_search", "web_search_call_count", "web_search_price",
		"file_search", "file_search_call_count", "file_search_price",
		"image_generation_call", "image_generation_call_price",
		"audio_input_seperate_price", "audio_input_token_count", "audio_input_price",
		"cache_creation_ratio", "cache_creation_ratio_5m", "cache_creation_ratio_1h",
	} {
		_, exists := params.Other.GetPublic(k)
		require.False(t, exists, "字段 %s 应被剔除", k)
	}
	require.Equal(t, 200, otherValue(t, params.Other, "cache_creation_tokens"), "cache token 数量字段应保留")
	require.Equal(t, 100, otherValue(t, params.Other, "cache_creation_tokens_5m"), "cache token 数量字段应保留")
	require.Equal(t, 100, otherValue(t, params.Other, "cache_creation_tokens_1h"), "cache token 数量字段应保留")
	require.Equal(t, 200, otherValue(t, params.Other, "cache_write_tokens"), "token 数量字段应保留")
	require.Equal(t, 500, otherValue(t, params.Other, "input_tokens_total"), "token 数量字段应保留")
	require.Equal(t, 0.35, otherValue(t, params.Other, "group_ratio"))
}

func TestMask_PreservesUsageCounts(t *testing.T) {
	c := newTestCtx()
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "claude-opus-4-6")

	params := &model.RecordConsumeLogParams{
		ChannelId:        103,
		PromptTokens:     7,
		CompletionTokens: 57,
		Quota:            42,
		ModelName:        "claude-haiku-4-5-20251001",
		Group:            "1-CC专属3-单独通道",
		Content:          []*common.Message{common.NewMessage("Model ratio {{model_ratio}}, group ratio {{group_ratio}}", map[string]any{"model_ratio": "6.90", "group_ratio": "0.35"})},
		IsStream:         false,
		Other:            logOtherWith(nil),
	}
	MaskInterceptedLogParams(c, params)

	require.Equal(t, 103, params.ChannelId)
	require.Equal(t, 7, params.PromptTokens)
	require.Equal(t, 57, params.CompletionTokens)
	require.Equal(t, 42, params.Quota)
	require.Equal(t, "1-CC专属3-单独通道", params.Group)
	require.Len(t, params.Content, 1, "Content 不应被掩码改动")
	require.Equal(t, "Model ratio {{model_ratio}}, group ratio {{group_ratio}}", params.Content[0].Key)
	require.False(t, params.IsStream)
}

func TestMask_NilParams_NoCrash(t *testing.T) {
	c := newTestCtx()
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "claude-opus-4-6")
	MaskInterceptedLogParams(c, nil)
}

func TestMask_NilContext_NoCrash(t *testing.T) {
	params := &model.RecordConsumeLogParams{ModelName: "x"}
	MaskInterceptedLogParams(nil, params)
	require.Equal(t, "x", params.ModelName)
}

func TestMask_NilOther_OnlyRewritesModelName(t *testing.T) {
	c := newTestCtx()
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "claude-opus-4-6")

	params := &model.RecordConsumeLogParams{ModelName: "claude-haiku-4-5-20251001"}
	MaskInterceptedLogParams(c, params)
	require.Equal(t, "claude-opus-4-6", params.ModelName)
	require.Nil(t, params.Other)
}
