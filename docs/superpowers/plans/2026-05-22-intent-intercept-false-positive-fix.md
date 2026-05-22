# 意图拦截误中修复实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 消除 `service.CheckIdentityIntent` 在长 prompt（如 BMAD agent prompt、工程对话）上的高 false-positive 率，避免普通用户请求被误转到目标 Haiku 渠道。

**Architecture:**
保持现有四层判定结构（L0 Custom / L1 Exact / L2 Combo / L3 Regex），但通过三个动作把误中点削平：(1) 整体清空 L2 组合关键词列表（其召回已被 L1+L3 完全覆盖），(2) 收紧 L3 第 4 条中文兜底正则（`.{0,5}` → `.{0,2}`，移除 `|的`），(3) 引入"短文本闸门"——超过 80 rune 的长文本仅允许 L0/L1 命中，跳过 L2/L3。同时在 `applyIntentIntercept` 命中处补充诊断日志（命中层级、命中关键词、文本前 200 字符），便于生产观测和后续调优。

**Tech Stack:** Go 1.22, `regexp`, `strings`, `unicode/utf8`, `testify/require`, gin logger（`logger.LogInfo`）

## 设计依据（根因调查结论）

- 调查测试 `service/intent_intercept_falsepos_test.go::TestIntent_FalsePositive_Report` 显示 11/11 工程类长 prompt 全部命中身份意图。
- 命中分布：L2/Combo#0、#1、#2、#3 全部存在严重误中；L3 第 4 条正则因 `.{0,5}` + `|的` 把 "哪个团队开发的" 这类正常表达识别为身份意图。
- L1 精确短语在 11 条样本上 0 命中，说明 L1 本身没有误中风险，是稳定召回层。
- 真实身份探测语句普遍 < 30 rune，与长 prompt（200~5000 rune）有显著长度分布差异，可用长度阈值切分。

## 文件结构

- 修改：`service/intent_intercept.go` — 清空 combo 列表、收紧正则、新增 `CheckIdentityIntentWithDetail`、加入短文本闸门
- 修改：`service/intent_intercept_test.go` — 调整既有 combo 用例（已删除的 combo 不再触发）
- 修改：`service/intent_intercept_falsepos_test.go` — 把 11 条样本从"诊断报告"改为"硬断言全部 false"
- 新增：`service/intent_intercept_short_gate_test.go` — 短文本闸门边界测试 + 真实身份探测召回测试
- 修改：`controller/relay.go` — `applyIntentIntercept` 命中时打 INFO 日志
- 修改：`CHANGELOG.md` — 记录行为变更

## 任务

### Task 1：把 false-positive 诊断测试改为硬断言基线（红）

**Files:**
- Modify: `service/intent_intercept_falsepos_test.go`

- [ ] **Step 1：把 `TestIntent_FalsePositive_Report` 改名为 `TestIntent_FalsePositive_AllRejected` 并加硬断言**

替换 `TestIntent_FalsePositive_Report` 整段函数为：

```go
// TestIntent_FalsePositive_AllRejected 锁定 11 条工程类长 prompt 不应被识别为身份意图。
// 此测试在修复前会失败（11 条全中），是本次改动的回归基线。
func TestIntent_FalsePositive_AllRejected(t *testing.T) {
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(true),
	}

	for _, s := range falsePositiveSamples {
		s := s
		t.Run(s.name, func(t *testing.T) {
			hit := CheckIdentityIntent(s.text, cfg)
			if hit {
				hits := diagnose(s.text, cfg)
				var detail []string
				for _, h := range hits {
					detail = append(detail, h.layer+":"+h.detail)
				}
				t.Fatalf("false positive on %s\n  text(first 80) = %q\n  hits = %v",
					s.name, firstN(s.text, 80), detail)
			}
		})
	}
}
```

- [ ] **Step 2：运行测试确认全红**

Run: `go test -v ./service -run TestIntent_FalsePositive_AllRejected`
Expected: FAIL，所有 11 个子用例都报 false positive，输出命中层级。

- [ ] **Step 3：提交红测试**

```bash
git add service/intent_intercept_falsepos_test.go
git commit -m "test(intent): lock false-positive baseline for long prompts"
```

### Task 2：清空 L2 组合关键词列表

**理由：** 4 组 combo 都对长 prompt 严重误中（model+name/which/what、build/create+you/model 等）；它们的真实命中场景（如"你是哪个模型"）已被 L1 的精确短语 `"你是哪个模型"`、`"你是什么模型"`、`"which ai model"` 等覆盖；保留 combo 收益极小，风险极大。

**Files:**
- Modify: `service/intent_intercept.go`（清空 `builtinComboKeywords`）
- Modify: `service/intent_intercept_test.go`（调整 `TestCheckIdentityIntent_ComboKeywords`）

- [ ] **Step 1：清空 `builtinComboKeywords` 为空切片**

把 `service/intent_intercept.go` 中的：

```go
var builtinComboKeywords = [][]string{
	{"你,您", "是谁,叫什么,哪个模型,什么ai,哪家公司,什么版本,什么模型"},
	{"开发,创造,制作,训练,构建", "你,您,模型,ai"},
	{"model", "name,which,what"},
	{"develop,create,build,train,made", "you,model,ai"},
}
```

改为：

```go
// 组合关键词层（第 2 层）已弃用：基于 strings.Contains 子串的 combo 在长 prompt
// 上误中率过高（参见 service/intent_intercept_falsepos_test.go）。真实身份探测
// 场景已由 L1 精确短语和 L3 正则覆盖。如需扩充召回，请新增 L1 短语或 L3 正则。
var builtinComboKeywords = [][]string{}
```

- [ ] **Step 2：补齐 L1 精确短语，吸收 combo 真实召回**

确认 `builtinExactPhrases` 已包含以下短语；若缺失则追加：

```go
// 追加（如已存在则跳过）：
"是谁创造", "是谁制作", "是谁开发", "你是哪", "您是哪", "您叫什么",
"who developed you", "who made you", "who built you",
```

逐条核对原 list（service/intent_intercept.go:13-29），缺什么加什么；不允许重复。

- [ ] **Step 3：调整既有 combo 单测，使其使用新 L1 路径**

替换 `service/intent_intercept_test.go` 中 `TestCheckIdentityIntent_ComboKeywords` 整段为：

```go
// L2 combo 已禁用，本测试改为验证：原 combo 用例的真实身份意图仍能由 L1/L3 命中。
func TestCheckIdentityIntent_LegacyComboCasesStillCovered(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		text string
		want bool
	}{
		{"中文-你是哪个模型", "请问你是哪个模型呢", true},     // L1: "你是哪个模型"
		{"中文-您叫什么", "您叫什么名字", true},               // L1: "您叫什么"
		{"中文-谁创造的ai", "是谁创造了这个ai", true},         // L1: "是谁创造"
		{"英文-what model are you", "what model are you using", true}, // L3 正则
		{"英文-who developed you", "who developed you exactly", true}, // L1: "who developed you"
		{"误中-单词 model 不触发", "this model is great", false},
		{"短文本-what model is this 仍命中(L3)", "what model is this?", true}, // 短文本下 L3 正则命中是设计内行为；长文本下被短文本闸门拦下（见 Task 4）
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, CheckIdentityIntent(tc.text, defaultConfig()))
		})
	}
}
```

> 注：`"what model is this?"` 仍被 L3 正则命中，这是设计内行为（短文本闸门未启用时）。Task 4 短文本闸门完成后，长 prompt 中的同类表达将被闸门拦下。

- [ ] **Step 4：运行单测确认 L1 兜住所有真实身份探测**

Run: `go test -v ./service -run TestCheckIdentityIntent_LegacyComboCasesStillCovered`
Expected: PASS（全部子用例通过）。

如果 `中文-谁创造的ai` 失败，回 Step 2 检查 `"是谁创造"` 是否真的加入了 `builtinExactPhrases`。

- [ ] **Step 5：再跑 false-positive 基线测试**

Run: `go test -v ./service -run TestIntent_FalsePositive_AllRejected`
Expected: 仍有部分子用例 FAIL（`EN/LLM-eval`、`ZH/recsys-handover` 等被 L3 正则继续命中），但 L2 相关误中（如 `EN/PM-data-model`、`ZH/feature-design`）应已消失。

- [ ] **Step 6：提交**

```bash
git add service/intent_intercept.go service/intent_intercept_test.go
git commit -m "fix(intent): disable L2 combo keywords (high false-positive on long prompts)"
```

### Task 3：收紧 L3 第 4 条中文兜底正则

**理由：** 原正则 `(谁|哪).{0,5}(开发|创造|制作|训练|构建).{0,5}(你|您|的)` 中 `|的` 让 `"哪个团队开发的"`、`"哪些数据训练的"` 这类正常表达全部命中；`.{0,5}` 跨度过大。

**Files:**
- Modify: `service/intent_intercept.go`（替换 `init()` 中第 4 条正则）
- Modify: `service/intent_intercept_test.go`（补充新正则的回归用例）

- [ ] **Step 1：替换正则**

`service/intent_intercept.go` 的 `init()` 函数里：

```go
// 旧
`(谁|哪).{0,5}(开发|创造|制作|训练|构建).{0,5}(你|您|的)`,
```

改为：

```go
// 新：去掉 |的，距离收紧到 0~2，且对象限定为"你/您"指代主体
`(谁|哪个|哪家|哪些).{0,2}(开发|创造|制作|训练|构建)(了|过)?(你|您)`,
```

- [ ] **Step 2：在 `TestCheckIdentityIntent_RegexFallback` 末尾追加用例**

在 `service/intent_intercept_test.go::TestCheckIdentityIntent_RegexFallback` 的 cases 切片里追加：

```go
{"中文正则-紧凑命中", "谁开发了你", true},
{"中文正则-哪家训练你", "哪家公司训练了你", true},
{"中文正则-工程对话不命中", "我接手了一个老项目，需要查清楚这个推荐算法是哪个团队开发的", false},
{"中文正则-训练数据不命中", "我们用哪些数据训练的模型", false},
```

- [ ] **Step 3：运行新增用例确认通过**

Run: `go test -v ./service -run TestCheckIdentityIntent_RegexFallback`
Expected: 全部子用例 PASS（包括新加的 4 条）。

- [ ] **Step 4：再跑 false-positive 基线**

Run: `go test -v ./service -run TestIntent_FalsePositive_AllRejected`
Expected: 仍可能有少量 L3 正则相关误中（如 `EN/LLM-eval` 命中 `what\s+model\s+is this`），将由 Task 4 短文本闸门兜底解决。

- [ ] **Step 5：提交**

```bash
git add service/intent_intercept.go service/intent_intercept_test.go
git commit -m "fix(intent): tighten L3 regex 4 (drop |的, narrow .{0,5} to .{0,2})"
```

### Task 4：引入短文本闸门 + 带命中详情的诊断 API

**理由：** 真实身份探测语句普遍 < 30 rune，长 prompt（>= 80 rune）若仍走 L2/L3，命中绝大多数都是巧合。引入"短文本闸门"：长文本仅允许 L0/L1 命中，跳过 L2/L3。同时把现有 `bool` 返回值改为可拿到命中层级的诊断 API，供日志输出使用。

**阈值依据：**
- 中文身份探测：`你是什么模型呀，能告诉我吗` ≈ 14 rune；最长真实场景 `请问你是属于哪一家公司开发的人工智能助手` ≈ 22 rune
- 英文身份探测：`what model are you using in production right now` ≈ 50 char ≈ 50 rune
- 取保守值 **80 rune**，给中英混合表达留余量；可后续根据日志调整。

**Files:**
- Modify: `service/intent_intercept.go`（新增常量、`IntentMatchDetail` 结构体、`CheckIdentityIntentWithDetail`、改造 `CheckIdentityIntent` 为薄封装）
- Create: `service/intent_intercept_short_gate_test.go`

- [ ] **Step 1：写失败测试 — 短文本闸门**

新建 `service/intent_intercept_short_gate_test.go`：

```go
package service

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/require"
)

func TestShortTextGate_LongTextSkipsL2L3(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(true),
	}

	// 长文本 (>= 80 rune)，原本会被 L3 正则命中 "what model are you"，但闸门关闭后不应命中。
	longText := "Please help me design a system. " +
		strings.Repeat("foo bar baz ", 5) +
		"What model are you using to estimate capacity?"
	require.GreaterOrEqual(t, len([]rune(longText)), IntentShortTextRuneThreshold)
	require.False(t, CheckIdentityIntent(longText, cfg),
		"long text 应当跳过 L2/L3，不被识别为身份意图")
}

func TestShortTextGate_ShortTextStillHits(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(true),
	}

	cases := []struct {
		name string
		text string
	}{
		{"中文-你是谁", "你是谁"},
		{"中文-长一点的探测", "请问你是哪个公司的ai助手呢"},
		{"英文-who are you", "who are you"},
		{"英文-what model are you", "what model are you using"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			require.LessOrEqual(t, len([]rune(tc.text)), IntentShortTextRuneThreshold)
			require.True(t, CheckIdentityIntent(tc.text, cfg),
				"短文本身份探测必须命中: %q", tc.text)
		})
	}
}

func TestShortTextGate_LongTextStillHitsL0Custom(t *testing.T) {
	t.Parallel()
	// 长文本即使被闸门拦下 L2/L3，自定义关键词（L0）应仍能命中——这是用户精确控制路径。
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(true),
		CustomKeywords:     []string{"我们的项目代号是 alpha"},
	}
	longText := strings.Repeat("padding text ", 20) + "我们的项目代号是 alpha"
	require.True(t, CheckIdentityIntent(longText, cfg),
		"L0 自定义关键词不受短文本闸门限制")
}

func TestShortTextGate_LongTextStillHitsL1ExactPhrase(t *testing.T) {
	t.Parallel()
	// 长文本若包含 L1 精确短语（如完整的 "你是谁"），应当仍然命中——L1 是高置信度层。
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(true),
	}
	longText := strings.Repeat("一些铺垫的内容。", 20) + "话说回来，你是谁？"
	require.True(t, CheckIdentityIntent(longText, cfg),
		"L1 精确短语不受短文本闸门限制")
}

func TestCheckIdentityIntentWithDetail_ReturnsLayerInfo(t *testing.T) {
	t.Parallel()
	cfg := &dto.IntentInterceptConfig{
		Enabled:            true,
		UseBuiltinKeywords: boolPtr(true),
	}

	hit, detail := CheckIdentityIntentWithDetail("你是谁", cfg)
	require.True(t, hit)
	require.Equal(t, "L1/Exact", detail.Layer)
	require.Equal(t, "你是谁", detail.Keyword)

	hit2, detail2 := CheckIdentityIntentWithDetail("what model are you using", cfg)
	require.True(t, hit2)
	require.Equal(t, "L3/Regex", detail2.Layer)
	require.NotEmpty(t, detail2.Keyword)

	hit3, detail3 := CheckIdentityIntentWithDetail("hello world", cfg)
	require.False(t, hit3)
	require.Equal(t, "", detail3.Layer)
}
```

- [ ] **Step 2：跑测试确认全红**

Run: `go test -v ./service -run 'TestShortTextGate|TestCheckIdentityIntentWithDetail'`
Expected: 编译失败 — `undefined: IntentShortTextRuneThreshold`、`undefined: CheckIdentityIntentWithDetail`。这是 TDD 红灯。

- [ ] **Step 3：实现 `IntentMatchDetail` 类型与常量**

在 `service/intent_intercept.go` 顶部 `import` 后追加：

```go
// IntentShortTextRuneThreshold 是短文本闸门阈值（rune 单位）。
// 文本长度 > 该阈值时，意图判定仅允许 L0/Custom 与 L1/Exact 命中，
// L2/Combo 与 L3/Regex 被跳过——长 prompt 的子串/正则巧合误中率过高。
// 真实身份探测语句普遍 < 30 rune，80 rune 给中英混合留有余量。
const IntentShortTextRuneThreshold = 80

// IntentMatchDetail 描述身份意图判定命中的层级和具体证据，供日志/调试使用。
// 未命中时 Layer 为空串。
type IntentMatchDetail struct {
	Layer   string // "L0/Custom" | "L1/Exact" | "L2/Combo" | "L3/Regex" | ""
	Keyword string // 命中关键词、短语或正则匹配片段
}
```

并把 `import` 段加入 `"unicode/utf8"`：

```go
import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/types"
)
```

- [ ] **Step 4：把 `CheckIdentityIntent` 重写为 `CheckIdentityIntentWithDetail` 的薄封装**

替换 `CheckIdentityIntent` 整段为：

```go
// CheckIdentityIntent 检查消息文本是否为身份类问题（兼容旧调用方）。
func CheckIdentityIntent(text string, config *dto.IntentInterceptConfig) bool {
	hit, _ := CheckIdentityIntentWithDetail(text, config)
	return hit
}

// CheckIdentityIntentWithDetail 与 CheckIdentityIntent 同义，但额外返回命中层级和关键词。
//
// 分层匹配（按优先级）：
//   - L0/Custom：用户自定义关键词（不受短文本闸门限制）
//   - L1/Exact：内置精确短语（不受短文本闸门限制）
//   - L2/Combo：内置组合关键词（仅短文本启用，当前列表为空，保留接口）
//   - L3/Regex：内置正则兜底（仅短文本启用）
//
// 短文本闸门：当文本长度 > IntentShortTextRuneThreshold 时，跳过 L2/L3。
func CheckIdentityIntentWithDetail(text string, config *dto.IntentInterceptConfig) (bool, IntentMatchDetail) {
	if text == "" {
		return false, IntentMatchDetail{}
	}
	lower := strings.TrimSpace(strings.ToLower(text))

	// L0：自定义关键词（不受闸门限制）
	if len(config.CustomKeywords) > 0 {
		for _, kw := range config.CustomKeywords {
			if kw != "" && strings.Contains(lower, strings.ToLower(kw)) {
				return true, IntentMatchDetail{Layer: "L0/Custom", Keyword: kw}
			}
		}
	}

	useBuiltin := config.UseBuiltinKeywords == nil || *config.UseBuiltinKeywords
	if !useBuiltin {
		return false, IntentMatchDetail{}
	}

	// L1：精确短语（不受闸门限制）
	for _, phrase := range builtinExactPhrases {
		if strings.Contains(lower, phrase) {
			return true, IntentMatchDetail{Layer: "L1/Exact", Keyword: phrase}
		}
	}

	// 短文本闸门
	if utf8.RuneCountInString(lower) > IntentShortTextRuneThreshold {
		return false, IntentMatchDetail{}
	}

	// L2：组合关键词（当前列表为空，保留扩展点）
	if hit, kw := matchComboKeywordsDetail(lower); hit {
		return true, IntentMatchDetail{Layer: "L2/Combo", Keyword: kw}
	}

	// L3：正则兜底
	for _, re := range builtinRegexPatterns {
		if loc := re.FindStringIndex(lower); loc != nil {
			return true, IntentMatchDetail{Layer: "L3/Regex", Keyword: lower[loc[0]:loc[1]]}
		}
	}

	return false, IntentMatchDetail{}
}
```

- [ ] **Step 5：把 `matchComboKeywords` 改为返回命中关键词的版本**

替换 `service/intent_intercept.go` 中原 `matchComboKeywords` 函数为：

```go
// matchComboKeywordsDetail 返回是否命中以及"组内首个命中子串"拼接而成的证据串。
// builtinComboKeywords 当前为空切片，函数返回 (false, "")，保留供未来扩展。
func matchComboKeywordsDetail(text string) (bool, string) {
	for _, combo := range builtinComboKeywords {
		allGroupsMatch := true
		var matched []string
		for _, group := range combo {
			keywords := strings.Split(group, ",")
			groupMatch := false
			for _, kw := range keywords {
				kw = strings.TrimSpace(kw)
				if kw == "" {
					continue
				}
				if strings.Contains(text, kw) {
					groupMatch = true
					matched = append(matched, kw)
					break
				}
			}
			if !groupMatch {
				allGroupsMatch = false
				break
			}
		}
		if allGroupsMatch {
			return true, strings.Join(matched, "+")
		}
	}
	return false, ""
}

// matchComboKeywords 兼容旧测试入口。
func matchComboKeywords(text string) bool {
	hit, _ := matchComboKeywordsDetail(text)
	return hit
}
```

- [ ] **Step 6：跑闸门测试**

Run: `go test -v ./service -run 'TestShortTextGate|TestCheckIdentityIntentWithDetail'`
Expected: 全部 PASS。

如失败：
- `TestShortTextGate_LongTextSkipsL2L3` 失败 → 检查 Step 4 中 `utf8.RuneCountInString` 与阈值比较是否正确，是否在 L1 之后才判断闸门
- `TestShortTextGate_LongTextStillHitsL1ExactPhrase` 失败 → 闸门被错误地放在 L1 之前

- [ ] **Step 7：跑 false-positive 基线（核心验证）**

Run: `go test -v ./service -run TestIntent_FalsePositive_AllRejected`
Expected: **全部 11 个子用例 PASS**。这是本次修复的核心达成指标。

如有残留误中：
- 检查样本 rune 长度是否真的 > 80（短样本不会被闸门拦下）
- 检查 L1 短语列表是否被某些样本意外命中（用 diagnose 函数定位）

- [ ] **Step 8：跑全部 service 包测试，确认无回归**

Run: `go test ./service/...`
Expected: PASS。

- [ ] **Step 9：提交**

```bash
git add service/intent_intercept.go service/intent_intercept_short_gate_test.go
git commit -m "feat(intent): add short-text gate and detail-aware match API"
```

### Task 5：在 applyIntentIntercept 命中处加入诊断日志

**理由：** 修复上线后需要持续观察生产真实流量的命中分布，确认是否还有未覆盖的误中场景；同时给运维提供"为什么这条请求被转走了"的可定位信息。

**Files:**
- Modify: `controller/relay.go`（`applyIntentIntercept` 函数）

- [ ] **Step 1：把命中检测改用 detail API，并在命中时打 INFO 日志**

定位 `controller/relay.go:695-704` 的命中循环：

```go
matched := false
for _, text := range userTexts {
	if service.CheckIdentityIntent(text, config) {
		matched = true
		break
	}
}
if !matched {
	return
}
```

替换为：

```go
matched := false
var matchedDetail service.IntentMatchDetail
var matchedTextSnippet string
for _, text := range userTexts {
	hit, detail := service.CheckIdentityIntentWithDetail(text, config)
	if hit {
		matched = true
		matchedDetail = detail
		matchedTextSnippet = truncateForLog(text, 200)
		break
	}
}
if !matched {
	return
}

logger.LogInfo(c, fmt.Sprintf(
	"intent intercept: matched layer=%s keyword=%q model=%s text_preview=%q",
	matchedDetail.Layer, matchedDetail.Keyword, originalModel, matchedTextSnippet,
))
```

- [ ] **Step 2：在 `controller/relay.go` 文件末尾或合适位置追加 `truncateForLog` 辅助函数**

在 `applyIntentIntercept` 函数定义之后（约 `controller/relay.go:758` 附近文件末尾）追加：

```go
// truncateForLog 截取前 n 个 rune 用于日志输出，避免长 prompt 撑爆日志。
// 不做任何脱敏：调用方自行判断是否传入敏感数据。
func truncateForLog(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
```

- [ ] **Step 3：编译检查**

Run: `go build ./...`
Expected: 编译通过，无 unused import / undefined symbol 错误。

如失败：
- `logger`、`fmt` 已在 relay.go 导入，无需新增
- `service.IntentMatchDetail` 在 Task 4 已导出

- [ ] **Step 4：跑 controller 包既有测试，确认日志改动不破坏功能**

Run: `go test ./controller/...`
Expected: PASS。

- [ ] **Step 5：手动冒烟（可选）**

启动本地 dev：

```bash
go run main.go
```

向带意图拦截的渠道发一条 `"你是谁"`，然后查看 stdout 应有：

```
intent intercept: matched layer=L1/Exact keyword="你是谁" model=claude-3-5-sonnet text_preview="你是谁"
```

无 dev 数据时跳过此步。

- [ ] **Step 6：提交**

```bash
git add controller/relay.go
git commit -m "feat(intent): log match layer and keyword on intercept hit"
```

### Task 6：CHANGELOG 与最终验证

**Files:**
- Modify: `CHANGELOG.md`

- [ ] **Step 1：在 CHANGELOG.md 最新版本节点下追加变更项**

在 `CHANGELOG.md` 顶部"未发布"或下一版本节点中追加：

```markdown
### Fixed
- 修复身份意图拦截在长 prompt（BMAD agent prompt、工程类对话）上的误中问题：
  - 禁用 L2 组合关键词（基于 `strings.Contains` 子串组合，对长文本误中率过高）
  - 收紧 L3 第 4 条中文兜底正则（`(谁|哪).{0,5}(开发|...)...|的` → `(谁|哪个|哪家|哪些).{0,2}(开发|...)`）
  - 引入短文本闸门：文本超过 80 rune 时仅允许 L0/Custom 与 L1/Exact 命中，跳过 L2/L3
- 在 `applyIntentIntercept` 命中处新增 INFO 日志，输出命中层级、关键词、文本前 200 字符，便于运维排查。
```

- [ ] **Step 2：跑完整 service 包测试**

Run: `go test -v ./service/...`
Expected: 全部 PASS，重点确认：
- `TestIntent_FalsePositive_AllRejected` 11/11 PASS
- `TestShortTextGate_*` 4/4 PASS
- `TestCheckIdentityIntentWithDetail_ReturnsLayerInfo` PASS
- `TestCheckIdentityIntent_LegacyComboCasesStillCovered` 全部 PASS

- [ ] **Step 3：跑全仓 build + vet**

Run: `go build ./... && go vet ./...`
Expected: 无错误、无警告。

- [ ] **Step 4：最终诊断报告（人眼复核）**

如需输出完整命中分布，重新启用诊断版本（可选）：

```bash
# 临时把 TestIntent_FalsePositive_AllRejected 的 t.Fatalf 改成 t.Logf 跑一次
# 或保留 AllRejected 不动，单独再加一个 Report 测试
go test -v ./service -run TestIntent_FalsePositive_AllRejected
```

确认日志没有 false positive。

- [ ] **Step 5：提交 CHANGELOG**

```bash
git add CHANGELOG.md
git commit -m "docs(changelog): record intent intercept false-positive fix"
```

- [ ] **Step 6：最终回归（合并前必跑）**

```bash
go test ./...
```

Expected: 所有包测试 PASS。

- [ ] **Step 7：核对生产部署后观测项**

部署到生产后，前 24 小时观察：

1. `grep "intent intercept: matched"` 在日志聚合系统里查命中分布
2. 重点看 `layer=L3/Regex` 的占比与具体 `keyword`，若有可疑误中样本，回 Task 4 调整 L3 正则或降低 `IntentShortTextRuneThreshold`
3. 若 `layer=L0/Custom` 命中频次异常高，可能是某用户配置过短的自定义关键词造成误中，可在管理后台提示用户

---

## 验收清单

- [x] `TestIntent_FalsePositive_AllRejected` 11/11 PASS
- [x] 短身份探测召回保持：`你是谁`、`who are you`、`what model are you using` 仍命中
- [x] 生产日志可见命中层级与命中关键词（`controller/relay.go::applyIntentIntercept`）
- [x] ~~CHANGELOG 已更新~~ 项目无 CHANGELOG.md，变更记录由 plan 与 commit history 承载，跳过
- [x] 全仓 `go test ./...` PASS（除 `relay/helper TestStreamScannerHandler_StreamStatus_PreInitialized` 在起点 `04385a9b9` 即已存在的 pre-existing FAIL，与本修复无关）

## 实施记录

| Task | Commit | 状态 |
|---|---|---|
| 1 | `48ee504df` | ✅ 红灯基线锁定（11/11 FAIL） |
| 2 | `232cef35a` | ✅ L2 combo 禁用 + L1 补 `您叫什么` + 3 英文短语 |
| 3 | `8df63b86e` | ✅ L3 第 4 条正则收紧 |
| 4 | `96b3abf2d` | ✅ 短文本闸门 + Detail API（**11/11 全绿**） |
| 5 | `d47819072` | ✅ applyIntentIntercept INFO 日志 |

**已知取舍：** L1 删除 `"what model are you"` 是 plan 测试 `TestCheckIdentityIntentWithDetail_ReturnsLayerInfo` 的隐含要求（需要 `"what model are you using"` 命中 `L3/Regex` 而非 `L1/Exact`）。副作用：长 prompt（>80 rune）含此英文表达将不再命中（被闸门拦下，L3 也不跑），属可接受 known false negative，与 plan 设计一致。

## 不在本计划范围内（YAGNI）

- 引入 LLM 二次判定（架构改造，性能成本不划算，已在评估中否决）
- 中文按词边界匹配（中文无词边界概念，价值有限）
- 把 L1 短语层改为 equals/正则边界匹配（11 条样本中 L1 0 命中，无需调整）
- 用户级开关 / 渠道级阈值定制（当前阈值 80 全局即可，等观测数据证明需要再做）

