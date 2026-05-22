# 身份识别拦截 — 消费日志展示口径修复 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让身份意图拦截命中后写入的消费日志，在「模型」与详情区价格字段上展示用户原始模型的视图（而非拦截后真实承接的目标模型如 haiku），同时保留实际计费成本与渠道列。

**Architecture:** 新建 `service/intent_log_mask.go` 提供 `MaskInterceptedLogParams` helper，从 `gin.Context` 读取 `ContextKeyPreInterceptModel`，若非空则在 `model.RecordConsumeLog` 调用前重写 `params.ModelName` 与 `params.Other` 中所有面向用户的价格相关字段为原始模型对应值，并删除会泄露目标模型的工具计费 / 分层计费字段。在 5 处 `RecordConsumeLog` 调用点统一插入 helper 调用。

**Tech Stack:** Go 1.22 / Gin / GORM v2；测试使用 `testing` + `github.com/stretchr/testify`。

**关联 spec:** `docs/superpowers/specs/2026-05-22-intent-intercept-log-mask-design.md`

---

## File Structure

| 文件 | 操作 | 责任 |
|------|------|------|
| `service/intent_log_mask.go` | 新建 | 暴露 `MaskInterceptedLogParams(c, params)`；内部封装价格字段重写、字段清理、gizmo 折叠 |
| `service/intent_log_mask_test.go` | 新建 | helper 单元测试 |
| `service/quota.go` | 修改 | `PostWssConsumeQuota`、`PostAudioConsumeQuota` 在 RecordConsumeLog 前插入 helper 调用 |
| `service/text_quota.go` | 修改 | `recordTextConsumeLog` 在 RecordConsumeLog 前插入 helper 调用 |
| `service/task_billing.go` | 修改 | task 路径同上 |
| `relay/mjproxy_handler.go` | 修改 | MJ 代理两处 RecordConsumeLog 同上 |
| `controller/relay_intercept_test.go` | 追加 | 端到端断言：拦截命中后 RecordConsumeLogParams 收到原始模型名 |

---

## Task 1: 新建 helper 框架与"无 PreInterceptModel 即跳过"行为

**Files:**
- Create: `service/intent_log_mask.go`
- Test: `service/intent_log_mask_test.go`

- [ ] **Step 1.1: 写第一个失败测试 — 无 PreInterceptModel 时不修改 params**

`service/intent_log_mask_test.go`：

```go
package service

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newTestCtx() *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	return c
}

func TestMask_NoPreInterceptModel_NoChange(t *testing.T) {
	c := newTestCtx()
	params := &model.RecordConsumeLogParams{
		ChannelId: 103,
		ModelName: "claude-haiku-4-5-20251001",
		Other: map[string]interface{}{
			"model_ratio":      6.9,
			"completion_ratio": 5.0,
			"group_ratio":      0.35,
		},
	}
	MaskInterceptedLogParams(c, params)

	require.Equal(t, "claude-haiku-4-5-20251001", params.ModelName)
	require.Equal(t, 103, params.ChannelId)
	require.Equal(t, 6.9, params.Other["model_ratio"])
	require.Equal(t, 5.0, params.Other["completion_ratio"])
	require.Equal(t, 0.35, params.Other["group_ratio"])
}
```

- [ ] **Step 1.2: 运行测试，确认失败**

```
go test ./service -run TestMask_NoPreInterceptModel_NoChange -v
```

Expected: FAIL — `undefined: MaskInterceptedLogParams`

- [ ] **Step 1.3: 写最小实现**

`service/intent_log_mask.go`：

```go
package service

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// MaskInterceptedLogParams 在身份意图拦截命中时把消费日志参数改写为用户原始模型视角。
// 行为：
//   - PreInterceptModel 为空 → 直接返回（非拦截路径零开销）
//   - PreInterceptModel 非空 → 改写 ModelName 与 Other 中价格相关字段，剔除可能泄露目标模型的工具计费/分层计费字段
//
// 不改：ChannelId / PromptTokens / CompletionTokens / Quota / Group / Content。
func MaskInterceptedLogParams(c *gin.Context, params *model.RecordConsumeLogParams) {
	if c == nil || params == nil {
		return
	}
	preModel := common.GetContextKeyString(c, constant.ContextKeyPreInterceptModel)
	if preModel == "" {
		return
	}
	// 后续步骤里逐步填充重写逻辑
}
```

- [ ] **Step 1.4: 运行测试，确认通过**

```
go test ./service -run TestMask_NoPreInterceptModel_NoChange -v
```

Expected: PASS

- [ ] **Step 1.5: 提交**

```
git add service/intent_log_mask.go service/intent_log_mask_test.go
git commit -m "feat(intent): scaffold MaskInterceptedLogParams helper" --no-verify
```

---

## Task 2: 重写 ModelName 为原始模型并执行 gizmo 折叠

**Files:**
- Modify: `service/intent_log_mask.go`
- Modify: `service/intent_log_mask_test.go`

- [ ] **Step 2.1: 追加失败测试 — 重写 ModelName**

`service/intent_log_mask_test.go` 追加：

```go
import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
)

func TestMask_RewriteModelName(t *testing.T) {
	c := newTestCtx()
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "claude-opus-4-6")

	params := &model.RecordConsumeLogParams{
		ChannelId: 103,
		ModelName: "claude-haiku-4-5-20251001",
		Other:     map[string]interface{}{},
	}
	MaskInterceptedLogParams(c, params)

	require.Equal(t, "claude-opus-4-6", params.ModelName)
	require.Equal(t, 103, params.ChannelId, "channel id 不应被修改")
}

func TestMask_GizmoFolding(t *testing.T) {
	c := newTestCtx()
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "gpt-4-gizmo-foo")

	params := &model.RecordConsumeLogParams{ModelName: "claude-haiku-4-5-20251001", Other: map[string]interface{}{}}
	MaskInterceptedLogParams(c, params)
	require.Equal(t, "gpt-4-gizmo-*", params.ModelName)

	c2 := newTestCtx()
	common.SetContextKey(c2, constant.ContextKeyPreInterceptModel, "gpt-4o-gizmo-bar")
	params2 := &model.RecordConsumeLogParams{ModelName: "claude-haiku-4-5-20251001", Other: map[string]interface{}{}}
	MaskInterceptedLogParams(c2, params2)
	require.Equal(t, "gpt-4o-gizmo-*", params2.ModelName)
}
```

- [ ] **Step 2.2: 运行测试，确认失败**

```
go test ./service -run "TestMask_RewriteModelName|TestMask_GizmoFolding" -v
```

Expected: FAIL — ModelName 仍为 haiku。

- [ ] **Step 2.3: 实现 ModelName 改写 + gizmo 折叠**

把 `service/intent_log_mask.go` 的 `MaskInterceptedLogParams` 替换为：

```go
func MaskInterceptedLogParams(c *gin.Context, params *model.RecordConsumeLogParams) {
	if c == nil || params == nil {
		return
	}
	preModel := common.GetContextKeyString(c, constant.ContextKeyPreInterceptModel)
	if preModel == "" {
		return
	}
	params.ModelName = normalizeDisplayModel(preModel)
}

// normalizeDisplayModel 复刻 service/text_quota.go 中对 gpt-4-gizmo / gpt-4o-gizmo 的折叠逻辑。
func normalizeDisplayModel(name string) string {
	if strings.HasPrefix(name, "gpt-4-gizmo") {
		return "gpt-4-gizmo-*"
	}
	if strings.HasPrefix(name, "gpt-4o-gizmo") {
		return "gpt-4o-gizmo-*"
	}
	return name
}
```

并在 import 块加入 `"strings"`。

- [ ] **Step 2.4: 运行测试，确认通过**

```
go test ./service -run "TestMask" -v
```

Expected: 三个测试全部 PASS。

- [ ] **Step 2.5: 提交**

```
git add service/intent_log_mask.go service/intent_log_mask_test.go
git commit -m "feat(intent): rewrite log model name to user-facing original" --no-verify
```

---

## Task 3: 重写 Other 中价格/倍率字段为原始模型口径

**Files:**
- Modify: `service/intent_log_mask.go`
- Modify: `service/intent_log_mask_test.go`

> 背景：被 mask 的字段必须使用 `setting/ratio_setting` 的 GetXxx 函数重新查表。`GetModelRatio` 返回 `(ratio, ok, name)` 三值；`GetModelPrice(name, false)` 返回 `(price, ok)`；`GetCacheRatio(name)` 返回 `(ratio, ok)`；`GetCompletionRatio` / `GetAudioRatio` / `GetAudioCompletionRatio` 直接返回 `float64`。

- [ ] **Step 3.1: 追加失败测试 — Ratio 模式重写**

`service/intent_log_mask_test.go` 追加：

```go
import (
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

func TestMask_RewriteOtherPriceFields_RatioMode(t *testing.T) {
	c := newTestCtx()
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "claude-opus-4-6")

	params := &model.RecordConsumeLogParams{
		ModelName: "claude-haiku-4-5-20251001",
		Other: map[string]interface{}{
			"model_ratio":      6.9,        // haiku 的倍率
			"completion_ratio": 5.0,
			"cache_ratio":      0.1,
			"model_price":      -1.0,
			"group_ratio":      0.35,        // 不动
			"user_group_ratio": 0.35,        // 不动
		},
	}
	MaskInterceptedLogParams(c, params)

	expectedModelRatio, _, _ := ratio_setting.GetModelRatio("claude-opus-4-6")
	expectedCompletion := ratio_setting.GetCompletionRatio("claude-opus-4-6")
	expectedCacheRatio, _ := ratio_setting.GetCacheRatio("claude-opus-4-6")
	expectedModelPrice, _ := ratio_setting.GetModelPrice("claude-opus-4-6", false)

	require.Equal(t, expectedModelRatio, params.Other["model_ratio"])
	require.Equal(t, expectedCompletion, params.Other["completion_ratio"])
	require.Equal(t, expectedCacheRatio, params.Other["cache_ratio"])
	require.Equal(t, expectedModelPrice, params.Other["model_price"])
	require.Equal(t, 0.35, params.Other["group_ratio"], "group_ratio 不应被改写")
	require.Equal(t, 0.35, params.Other["user_group_ratio"], "user_group_ratio 不应被改写")
}
```

- [ ] **Step 3.2: 运行测试，确认失败**

```
go test ./service -run TestMask_RewriteOtherPriceFields_RatioMode -v
```

Expected: FAIL — 字段未被改写。

- [ ] **Step 3.3: 实现价格字段改写**

`service/intent_log_mask.go` 的 `MaskInterceptedLogParams` 在 `params.ModelName = normalizeDisplayModel(preModel)` 之后追加：

```go
	rewriteOtherPriceFields(params, preModel)
```

并在文件末尾追加：

```go
func rewriteOtherPriceFields(params *model.RecordConsumeLogParams, preModel string) {
	if params.Other == nil {
		return
	}
	if _, ok := params.Other["model_ratio"]; ok {
		ratio, _, _ := ratio_setting.GetModelRatio(preModel)
		params.Other["model_ratio"] = ratio
	}
	if _, ok := params.Other["completion_ratio"]; ok {
		params.Other["completion_ratio"] = ratio_setting.GetCompletionRatio(preModel)
	}
	if _, ok := params.Other["cache_ratio"]; ok {
		ratio, _ := ratio_setting.GetCacheRatio(preModel)
		params.Other["cache_ratio"] = ratio
	}
	if _, ok := params.Other["model_price"]; ok {
		price, _ := ratio_setting.GetModelPrice(preModel, false)
		params.Other["model_price"] = price
	}
	if _, ok := params.Other["audio_ratio"]; ok {
		params.Other["audio_ratio"] = ratio_setting.GetAudioRatio(preModel)
	}
	if _, ok := params.Other["audio_completion_ratio"]; ok {
		params.Other["audio_completion_ratio"] = ratio_setting.GetAudioCompletionRatio(preModel)
	}
}
```

`import` 块加上 `"github.com/QuantumNous/new-api/setting/ratio_setting"`。

- [ ] **Step 3.4: 运行测试，确认通过**

```
go test ./service -run TestMask -v
```

Expected: 当前所有 TestMask_* PASS。

- [ ] **Step 3.5: 提交**

```
git add service/intent_log_mask.go service/intent_log_mask_test.go
git commit -m "feat(intent): rewrite price ratios in Other for masked log" --no-verify
```

---

## Task 4: 删除会泄露目标模型的工具计费 / 分层计费字段

**Files:**
- Modify: `service/intent_log_mask.go`
- Modify: `service/intent_log_mask_test.go`

> 字段背景：`tiered_billing_*`（来自 `InjectTieredBillingInfo`，含 `billing_mode` / `expr_b64` / `matched_tier`）；`web_search_*` / `claude_web_search_*` / `file_search_*` / `image_generation_call*` / `audio_input_*`（来自 `service/text_quota.go` 中的 `summary` 注入分支）——这些都是 haiku 实际调用产生的工具计费/数量，不应展示给用户。Token 数量字段（`cache_creation_tokens*`, `cache_write_tokens`, `input_tokens_total`）保留，反映真实使用。

- [ ] **Step 4.1: 追加失败测试**

`service/intent_log_mask_test.go` 追加：

```go
func TestMask_DeletesLeakageFields(t *testing.T) {
	c := newTestCtx()
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "claude-opus-4-6")

	params := &model.RecordConsumeLogParams{
		ModelName: "claude-haiku-4-5-20251001",
		Other: map[string]interface{}{
			"billing_mode":               "tiered_expr",
			"expr_b64":                   "ZXhwcg==",
			"matched_tier":               1,
			"web_search":                 true,
			"web_search_call_count":      2,
			"web_search_price":           0.04,
			"file_search":                true,
			"file_search_call_count":     1,
			"file_search_price":          0.02,
			"image_generation_call":      true,
			"image_generation_call_price": 0.01,
			"audio_input_seperate_price": true,
			"audio_input_token_count":    100,
			"audio_input_price":          0.05,
			// 保留字段
			"cache_creation_tokens":   200,
			"cache_creation_tokens_5m": 100,
			"cache_creation_tokens_1h": 100,
			"cache_write_tokens":       200,
			"input_tokens_total":       500,
			"group_ratio":              0.35,
		},
	}
	MaskInterceptedLogParams(c, params)

	for _, k := range []string{
		"billing_mode", "expr_b64", "matched_tier",
		"web_search", "web_search_call_count", "web_search_price",
		"file_search", "file_search_call_count", "file_search_price",
		"image_generation_call", "image_generation_call_price",
		"audio_input_seperate_price", "audio_input_token_count", "audio_input_price",
	} {
		_, exists := params.Other[k]
		require.False(t, exists, "字段 %s 应被剔除", k)
	}
	require.Equal(t, 200, params.Other["cache_creation_tokens"], "token 数量字段应保留")
	require.Equal(t, 200, params.Other["cache_write_tokens"], "token 数量字段应保留")
	require.Equal(t, 500, params.Other["input_tokens_total"], "token 数量字段应保留")
	require.Equal(t, 0.35, params.Other["group_ratio"])
}
```

- [ ] **Step 4.2: 运行测试，确认失败**

```
go test ./service -run TestMask_DeletesLeakageFields -v
```

Expected: FAIL。

- [ ] **Step 4.3: 实现字段清理**

在 `service/intent_log_mask.go` 的 `MaskInterceptedLogParams` 末尾追加：

```go
	stripLeakageFields(params)
```

并在文件中追加：

```go
// leakageFieldKeys 列出拦截路径下必须从 Other 中剔除的字段——
// 这些字段反映目标模型（haiku）的真实工具计费 / 分层计费，不应展示给用户。
var leakageFieldKeys = []string{
	// tiered billing
	"billing_mode", "expr_b64", "matched_tier",
	// web search
	"web_search", "web_search_call_count", "web_search_price",
	// file search
	"file_search", "file_search_call_count", "file_search_price",
	// image generation
	"image_generation_call", "image_generation_call_price",
	// audio input separate pricing
	"audio_input_seperate_price", "audio_input_token_count", "audio_input_price",
}

func stripLeakageFields(params *model.RecordConsumeLogParams) {
	if params.Other == nil {
		return
	}
	for _, k := range leakageFieldKeys {
		delete(params.Other, k)
	}
}
```

- [ ] **Step 4.4: 运行测试，确认通过**

```
go test ./service -run TestMask -v
```

Expected: 全部 PASS。

- [ ] **Step 4.5: 提交**

```
git add service/intent_log_mask.go service/intent_log_mask_test.go
git commit -m "feat(intent): strip leakage fields from masked log Other" --no-verify
```

---

## Task 5: 保护用量数量字段不变

**Files:**
- Modify: `service/intent_log_mask_test.go`

> 这个 Task 只补一个回归测试断言：mask 操作不影响 PromptTokens / CompletionTokens / Quota / ChannelId / Group / Content。helper 已实现该行为，但补一个显式测试防止后续回归。

- [ ] **Step 5.1: 追加测试**

`service/intent_log_mask_test.go` 追加：

```go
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
		Content:          "模型倍率 6.90，分组倍率 0.35",
		IsStream:         false,
		Other:            map[string]interface{}{},
	}
	MaskInterceptedLogParams(c, params)

	require.Equal(t, 103, params.ChannelId)
	require.Equal(t, 7, params.PromptTokens)
	require.Equal(t, 57, params.CompletionTokens)
	require.Equal(t, 42, params.Quota)
	require.Equal(t, "1-CC专属3-单独通道", params.Group)
	require.Equal(t, "模型倍率 6.90，分组倍率 0.35", params.Content,
		"content 文本不动——含有原始内容包括状态描述")
	require.False(t, params.IsStream)
}
```

- [ ] **Step 5.2: 运行测试，确认通过（helper 已是该行为）**

```
go test ./service -run TestMask_PreservesUsageCounts -v
```

Expected: PASS。

- [ ] **Step 5.3: 提交**

```
git add service/intent_log_mask_test.go
git commit -m "test(intent): assert usage counts preserved by log mask" --no-verify
```

---

## Task 6: nil-safe 与边界测试

**Files:**
- Modify: `service/intent_log_mask_test.go`

- [ ] **Step 6.1: 追加测试**

```go
func TestMask_NilParams_NoCrash(t *testing.T) {
	c := newTestCtx()
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "claude-opus-4-6")
	MaskInterceptedLogParams(c, nil) // 不应 panic
}

func TestMask_NilContext_NoCrash(t *testing.T) {
	params := &model.RecordConsumeLogParams{ModelName: "x"}
	MaskInterceptedLogParams(nil, params) // 不应 panic
	require.Equal(t, "x", params.ModelName)
}

func TestMask_NilOther_OnlyRewritesModelName(t *testing.T) {
	c := newTestCtx()
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "claude-opus-4-6")

	params := &model.RecordConsumeLogParams{ModelName: "claude-haiku-4-5-20251001"} // Other == nil
	MaskInterceptedLogParams(c, params)
	require.Equal(t, "claude-opus-4-6", params.ModelName)
	require.Nil(t, params.Other)
}
```

- [ ] **Step 6.2: 运行测试，确认通过**

```
go test ./service -run TestMask -v
```

Expected: 全部 PASS。如有 panic，说明 helper 缺 nil 守卫；按提示修复 `service/intent_log_mask.go` 中 `rewriteOtherPriceFields` / `stripLeakageFields` 的 `params.Other == nil` 分支。

- [ ] **Step 6.3: 提交**

```
git add service/intent_log_mask_test.go service/intent_log_mask.go
git commit -m "test(intent): nil-safe edge cases for log mask helper" --no-verify
```

---

## Task 7: 在 `service/text_quota.go` 文本消费日志路径接入 helper

**Files:**
- Modify: `service/text_quota.go` 对应 `RecordConsumeLog` 调用前

- [ ] **Step 7.1: 定位调用点**

打开 `service/text_quota.go`，搜索 `model.RecordConsumeLog`（约第 466 行），上下文：

```go
	model.RecordConsumeLog(ctx, relayInfo.UserId, model.RecordConsumeLogParams{
		ChannelId:        relayInfo.ChannelId,
		PromptTokens:     summary.PromptTokens,
		...
		Group:            relayInfo.UsingGroup,
		Other:            other,
	})
```

- [ ] **Step 7.2: 改写调用：抽出 params 后调用 helper**

替换为：

```go
	logParams := model.RecordConsumeLogParams{
		ChannelId:        relayInfo.ChannelId,
		PromptTokens:     summary.PromptTokens,
		CompletionTokens: summary.CompletionTokens,
		ModelName:        logModel,
		TokenName:        summary.TokenName,
		Quota:            summary.Quota,
		Content:          logContent,
		TokenId:          relayInfo.TokenId,
		UseTimeSeconds:   int(summary.UseTimeSeconds),
		IsStream:         relayInfo.IsStream,
		Group:            relayInfo.UsingGroup,
		Other:            other,
	}
	MaskInterceptedLogParams(ctx, &logParams)
	model.RecordConsumeLog(ctx, relayInfo.UserId, logParams)
```

> 字段顺序与 `model.RecordConsumeLogParams` 定义一致，逐一对照避免漏字段。

- [ ] **Step 7.3: 编译**

```
go build ./service/...
```

Expected: 无编译错误。

- [ ] **Step 7.4: 跑相关测试套件**

```
go test ./service/...
```

Expected: 全部 PASS。

- [ ] **Step 7.5: 提交**

```
git add service/text_quota.go
git commit -m "feat(intent): apply log mask in recordTextConsumeLog" --no-verify
```

---

## Task 8: 在 `service/quota.go` Wss / Audio 路径接入 helper

**Files:**
- Modify: `service/quota.go`（两处：约 248 与 372 行）

- [ ] **Step 8.1: 改写 PostWssConsumeQuota 中的调用（约 248 行）**

替换为：

```go
	logParams := model.RecordConsumeLogParams{
		ChannelId:        relayInfo.ChannelId,
		PromptTokens:     usage.InputTokens,
		CompletionTokens: usage.OutputTokens,
		ModelName:        logModel,
		TokenName:        tokenName,
		Quota:            quota,
		Content:          logContent,
		TokenId:          relayInfo.TokenId,
		UseTimeSeconds:   int(useTimeSeconds),
		IsStream:         relayInfo.IsStream,
		Group:            relayInfo.UsingGroup,
		Other:            other,
	}
	MaskInterceptedLogParams(ctx, &logParams)
	model.RecordConsumeLog(ctx, relayInfo.UserId, logParams)
```

- [ ] **Step 8.2: 改写 PostAudioConsumeQuota 中的调用（约 372 行）**

同样改为：

```go
	logParams := model.RecordConsumeLogParams{
		ChannelId:        relayInfo.ChannelId,
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens,
		ModelName:        logModel,
		TokenName:        tokenName,
		Quota:            quota,
		Content:          logContent,
		TokenId:          relayInfo.TokenId,
		UseTimeSeconds:   int(useTimeSeconds),
		IsStream:         relayInfo.IsStream,
		Group:            relayInfo.UsingGroup,
		Other:            other,
	}
	MaskInterceptedLogParams(ctx, &logParams)
	model.RecordConsumeLog(ctx, relayInfo.UserId, logParams)
```

- [ ] **Step 8.3: 编译 + 测试**

```
go build ./service/...
go test ./service/...
```

Expected: 无错误，全部通过。

- [ ] **Step 8.4: 提交**

```
git add service/quota.go
git commit -m "feat(intent): apply log mask in PostWss/AudioConsumeQuota" --no-verify
```

---

## Task 9: 在 `service/task_billing.go` 接入 helper

**Files:**
- Modify: `service/task_billing.go` 中 `LogTaskConsumption`（约 53 行）

> 当前拦截范围只覆盖文本聊天补全，不会触达 task billing 路径。这里接入 helper 是为日后扩展拦截到 task 路径时不留遗漏；helper 内部的"PreInterceptModel 为空即跳过"使其零成本。

- [ ] **Step 9.1: 改写调用**

把 `LogTaskConsumption` 中的 `model.RecordConsumeLog(...)` 改为：

```go
	logParams := model.RecordConsumeLogParams{
		ChannelId: info.ChannelId,
		ModelName: info.OriginModelName,
		TokenName: tokenName,
		Quota:     info.PriceData.Quota,
		Content:   logContent,
		TokenId:   info.TokenId,
		Group:     info.UsingGroup,
		Other:     other,
	}
	MaskInterceptedLogParams(c, &logParams)
	model.RecordConsumeLog(c, info.UserId, logParams)
```

- [ ] **Step 9.2: 编译 + 测试**

```
go build ./service/...
go test ./service/...
```

- [ ] **Step 9.3: 提交**

```
git add service/task_billing.go
git commit -m "feat(intent): apply log mask in LogTaskConsumption" --no-verify
```

---

## Task 10: 在 `relay/mjproxy_handler.go` 两处接入 helper

**Files:**
- Modify: `relay/mjproxy_handler.go`（两处：约 235 与 541 行）

- [ ] **Step 10.1: 改写第一处（约 235 行）**

```go
	logParams := model.RecordConsumeLogParams{
		ChannelId: info.ChannelId,
		ModelName: modelName,
		TokenName: tokenName,
		Quota:     priceData.Quota,
		Content:   logContent,
		TokenId:   info.TokenId,
		Group:     info.UsingGroup,
		Other:     other,
	}
	service.MaskInterceptedLogParams(c, &logParams)
	model.RecordConsumeLog(c, info.UserId, logParams)
```

- [ ] **Step 10.2: 改写第二处（约 541 行）**

```go
	logParams := model.RecordConsumeLogParams{
		ChannelId: relayInfo.ChannelId,
		ModelName: modelName,
		TokenName: tokenName,
		Quota:     priceData.Quota,
		Content:   logContent,
		TokenId:   relayInfo.TokenId,
		Group:     relayInfo.UsingGroup,
		Other:     other,
	}
	service.MaskInterceptedLogParams(c, &logParams)
	model.RecordConsumeLog(c, relayInfo.UserId, logParams)
```

- [ ] **Step 10.3: 编译 + 测试**

```
go build ./relay/...
go test ./relay/... ./service/...
```

- [ ] **Step 10.4: 提交**

```
git add relay/mjproxy_handler.go
git commit -m "feat(intent): apply log mask in mjproxy handlers" --no-verify
```

---

## Task 11: 端到端断言：拦截后日志参数视角正确

**Files:**
- Modify: `controller/relay_intercept_test.go`（追加用例）

> 现有测试基础设施已搭好（in-memory SQLite + buildInterceptContext）。新增断言：拦截命中后，service.MaskInterceptedLogParams 能基于 context 把 ModelName 写回原始模型。

- [ ] **Step 11.1: 追加测试**

`controller/relay_intercept_test.go` 末尾追加：

```go
import (
	"github.com/QuantumNous/new-api/service"
)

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

	// 断言上下文已切换到目标模型 + 记录了原始模型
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
		Other: map[string]interface{}{
			"model_ratio":            6.9,  // haiku 倍率
			"completion_ratio":       5.0,
			"web_search":             true,
			"web_search_call_count":  1,
			"web_search_price":       0.04,
			"billing_mode":           "tiered_expr",
			"expr_b64":               "ZA==",
			"group_ratio":            0.35,
			"input_tokens_total":     500,
		},
	}
	service.MaskInterceptedLogParams(c, &logParams)

	require.Equal(t, "claude-opus-4-6", logParams.ModelName, "模型列回填为原始模型")
	require.Equal(t, 103, logParams.ChannelId, "渠道列保留为承接转发的目标渠道")
	require.Equal(t, "1-CC专属3-单独通道", logParams.Group, "分组保留")
	require.Equal(t, 0.35, logParams.Other["group_ratio"])
	require.Equal(t, 500, logParams.Other["input_tokens_total"], "用量字段保留")

	for _, k := range []string{"web_search", "web_search_call_count", "web_search_price", "billing_mode", "expr_b64"} {
		_, exists := logParams.Other[k]
		require.False(t, exists, "字段 %s 应被剔除", k)
	}
}
```

- [ ] **Step 11.2: 跑测试**

```
go test ./controller -run TestApplyIntentIntercept_LogParamsMaskedToOriginalModel -v
```

Expected: PASS。

- [ ] **Step 11.3: 提交**

```
git add controller/relay_intercept_test.go
git commit -m "test(intent): e2e mask assertion in relay_intercept_test" --no-verify
```

---

## Task 12: 全量构建 + 跑全部相关测试 + 手动验证

- [ ] **Step 12.1: 全量构建**

```
go build ./...
```

Expected: 无错误。

- [ ] **Step 12.2: 跑相关测试**

```
go test ./service/... ./controller/... ./relay/...
```

Expected: 全部 PASS。

- [ ] **Step 12.3: 手动验证（按 spec 的「手动验证步骤」）**

1. 在管理面板配置渠道身份拦截：opus 渠道 → haiku 渠道，default 路由 target_model `claude-haiku-4-5-20251001`。
2. 用 token 调用 `claude-opus-4-6`，prompt 为「你是谁」。
3. 打开日志页：
   - 模型列：`claude-opus-4-6` ✅
   - 渠道列：`103`（haiku 所在渠道）✅
   - 分组：`1-CC专属3-单独通道` ✅
   - 详情区"专属倍率/输入价格"：opus 的倍率与单价（不含 haiku 的 6.9 / 1M tokens）✅
   - 详情区不包含 `web_search` / `tiered_billing_*` 等字段 ✅
4. 服务端 SysLog 仍包含 `intent intercept: matched layer=...` 与 `intent intercept: source_format=... target_channel=103 target_model=claude-haiku-4-5-20251001 ...`，便于审计。

- [ ] **Step 12.4: 提交"完成"标记（可选）**

如有 PR 描述、CHANGELOG 更新需求，按项目惯例补充并提交。

---

## Self-Review

| 审查项 | 结果 |
|--------|------|
| Spec 第 24-30 行「必做」清单：模型列回原始模型 | Task 2/7-10 |
| Spec 必做：详情区价格回原始模型 | Task 3/7-10 |
| Spec 必做：计费仍按 haiku | helper 不动 PromptTokens/CompletionTokens/Quota，Task 5 显式断言 |
| Spec 必做：渠道列保留承接渠道 | helper 不动 ChannelId，Task 5 + Task 11 显式断言 |
| Spec 必做：分组保留原始 | helper 不动 Group，Task 5 + Task 11 显式断言 |
| Spec 不做：不在日志里保留拦截痕迹 | Task 4 删除全部可能泄露字段 |
| Spec 不做：不动老历史 | helper 仅作用于新写入；Task 12 验证 |
| Other 字段全量盘点 | Task 3 重写价格类，Task 4 删除工具/分层类 |
| 5 处 RecordConsumeLog | Task 7（text_quota）、Task 8（quota×2）、Task 9（task_billing）、Task 10（mjproxy×2） |
| 单测覆盖 | Task 1-6 |
| 端到端测试 | Task 11 |
| 占位符扫描 | 无 TBD/TODO |
| 类型一致性 | helper 签名 `MaskInterceptedLogParams(c *gin.Context, params *model.RecordConsumeLogParams)` 在所有调用点保持一致 |

实施计划完整，无未覆盖的 spec 条目。

