# 身份意图拦截 · 多协议扩展 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把身份意图拦截从仅支持 OpenAI 协议扩展到覆盖 OpenAI / Claude / Gemini / OpenAI Responses 四种 RelayFormat，且 classic + default 双前端同步接入；拦截切换强制同协议大类，跨协议一律回退源渠道。

**Architecture:** 引入 `dto.IntentInput` 接口在 4 个请求 DTO 上各自实现消息提取；`service` 层新增协议大类判定；`controller/relay.go` 的 `applyIntentIntercept` 重构为接受 userTexts + sourceFormat，四协议入口都接入；响应模型名伪装在 Claude/Gemini/Responses 三个 channel handler 中分散加钩。SystemPrompt 注入复用已支持三协议的 `ChannelSettings.SystemPromptOverride` 机制。

**Tech Stack:** Go 1.22 / Gin / GORM v2（后端），React 19 + Base UI + i18next（default 前端），React 18 + Semi Design（classic 前端），testify/require。

**Spec reference:** `docs/superpowers/specs/2026-05-13-intent-intercept-multi-protocol-design.md`

---

## 前置：在每个任务开始前

- 工作目录 `/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api`
- 每完成一个 step 就运行对应的验证命令
- 每个 Task 最后一步统一 `go build ./...` + 相关包的 `go test`，然后提交
- 禁止跳过 TDD 顺序（失败测试 → 实现 → 通过 → 提交）
- 所有 JSON 操作通过 `common.Marshal/Unmarshal`（项目 Rule 1）

## Task 1: 新建 IntentInput 接口与 pickFirstAndLast 工具

**Files:**
- Create: `dto/intent_input.go`
- Test: `dto/intent_input_test.go`

- [ ] **Step 1: 写失败测试**

创建 `dto/intent_input_test.go`：

```go
package dto

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPickFirstAndLast(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{"empty", nil, nil},
		{"single", []string{"a"}, []string{"a"}},
		{"first-eq-last-dedup", []string{"a", "a"}, []string{"a"}},
		{"two-distinct", []string{"a", "b"}, []string{"a", "b"}},
		{"multiple-keeps-first-and-last", []string{"a", "b", "c"}, []string{"a", "c"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, pickFirstAndLast(tc.in))
		})
	}
}
```

- [ ] **Step 2: 运行测试，确认失败**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./dto/ -run TestPickFirstAndLast -v`
Expected: FAIL（pickFirstAndLast 未定义）

- [ ] **Step 3: 创建 IntentInput 接口与工具函数**

创建 `dto/intent_input.go`：

```go
package dto

// IntentInput 实现该接口的请求 DTO 可为身份意图拦截提供候选文本。
// 约定：
//   - 返回"首条 user 消息"与"末条 user 消息"的纯文本
//   - 首末同一条时只返回一项
//   - 空字符串不入列表
//   - 多模态消息仅抽取文本 part，其它（image/audio/file/tool）跳过
type IntentInput interface {
	ExtractUserTexts() []string
}

// pickFirstAndLast 从候选文本列表中选取首条与末条；首末相同则去重为一项。
func pickFirstAndLast(all []string) []string {
	if len(all) == 0 {
		return nil
	}
	if len(all) == 1 {
		return []string{all[0]}
	}
	first, last := all[0], all[len(all)-1]
	if first == last {
		return []string{first}
	}
	return []string{first, last}
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./dto/ -run TestPickFirstAndLast -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add dto/intent_input.go dto/intent_input_test.go
git commit -m "feat(dto): introduce IntentInput interface and pickFirstAndLast helper"
```

---

## Task 2: 为 GeneralOpenAIRequest 实现 IntentInput

**Files:**
- Modify: `dto/openai_request.go`（末尾追加方法）
- Create: `dto/intent_input_openai_test.go`

- [ ] **Step 1: 写失败测试**

创建 `dto/intent_input_openai_test.go`：

```go
package dto

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGeneralOpenAIRequest_ExtractUserTexts(t *testing.T) {
	t.Parallel()

	t.Run("empty messages", func(t *testing.T) {
		r := &GeneralOpenAIRequest{}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("skip non-user roles", func(t *testing.T) {
		r := &GeneralOpenAIRequest{Messages: []Message{
			{Role: "system", Content: "sys"},
			{Role: "assistant", Content: "hi"},
		}}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("single user plain text", func(t *testing.T) {
		r := &GeneralOpenAIRequest{Messages: []Message{
			{Role: "user", Content: "你是谁"},
		}}
		require.Equal(t, []string{"你是谁"}, r.ExtractUserTexts())
	})

	t.Run("multi turn keeps first and last", func(t *testing.T) {
		r := &GeneralOpenAIRequest{Messages: []Message{
			{Role: "user", Content: "first"},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "second"},
			{Role: "assistant", Content: "done"},
			{Role: "user", Content: "third"},
		}}
		require.Equal(t, []string{"first", "third"}, r.ExtractUserTexts())
	})

	t.Run("empty content skipped", func(t *testing.T) {
		r := &GeneralOpenAIRequest{Messages: []Message{
			{Role: "user", Content: ""},
			{Role: "user", Content: "real"},
		}}
		require.Equal(t, []string{"real"}, r.ExtractUserTexts())
	})
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./dto/ -run TestGeneralOpenAIRequest_ExtractUserTexts -v`
Expected: FAIL（ExtractUserTexts 未定义）

- [ ] **Step 3: 实现方法**

在 `dto/openai_request.go` 末尾追加：

```go
// ExtractUserTexts 实现 IntentInput 接口。
// 注：Message.StringContent() 已处理多模态消息，只返回 text part。
func (r *GeneralOpenAIRequest) ExtractUserTexts() []string {
	if r == nil {
		return nil
	}
	var all []string
	for i := range r.Messages {
		if r.Messages[i].Role != "user" {
			continue
		}
		text := r.Messages[i].StringContent()
		if text == "" {
			continue
		}
		all = append(all, text)
	}
	return pickFirstAndLast(all)
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./dto/ -run TestGeneralOpenAIRequest_ExtractUserTexts -v`
Expected: PASS

- [ ] **Step 5: 编译校验**

Run: `go build ./...`
Expected: 无错误

- [ ] **Step 6: Commit**

```bash
git add dto/openai_request.go dto/intent_input_openai_test.go
git commit -m "feat(dto): GeneralOpenAIRequest implements IntentInput"
```

---

## Task 3: 为 ClaudeRequest 实现 IntentInput

**Files:**
- Modify: `dto/claude.go`（末尾追加方法）
- Create: `dto/intent_input_claude_test.go`

- [ ] **Step 1: 写失败测试**

创建 `dto/intent_input_claude_test.go`：

```go
package dto

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestClaudeRequest_ExtractUserTexts(t *testing.T) {
	t.Parallel()

	t.Run("empty", func(t *testing.T) {
		r := &ClaudeRequest{}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("single string content", func(t *testing.T) {
		r := &ClaudeRequest{Messages: []ClaudeMessage{
			{Role: "user", Content: "who are you"},
		}}
		require.Equal(t, []string{"who are you"}, r.ExtractUserTexts())
	})

	t.Run("skip assistant", func(t *testing.T) {
		r := &ClaudeRequest{Messages: []ClaudeMessage{
			{Role: "assistant", Content: "hi"},
		}}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("multimodal user takes only text blocks", func(t *testing.T) {
		r := &ClaudeRequest{Messages: []ClaudeMessage{
			{Role: "user", Content: []any{
				map[string]any{"type": "text", "text": "你是谁"},
				map[string]any{"type": "image", "source": map[string]any{}},
			}},
		}}
		require.Equal(t, []string{"你是谁"}, r.ExtractUserTexts())
	})

	t.Run("first and last", func(t *testing.T) {
		r := &ClaudeRequest{Messages: []ClaudeMessage{
			{Role: "user", Content: "first"},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "last"},
		}}
		require.Equal(t, []string{"first", "last"}, r.ExtractUserTexts())
	})
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./dto/ -run TestClaudeRequest_ExtractUserTexts -v`
Expected: FAIL

- [ ] **Step 3: 实现方法**

在 `dto/claude.go` 末尾追加：

```go
// ExtractUserTexts 实现 IntentInput。
// 复用 ClaudeMessage.GetStringContent()：string 直接返回；ContentBlock 数组只返回 text 类型块拼接。
func (r *ClaudeRequest) ExtractUserTexts() []string {
	if r == nil {
		return nil
	}
	var all []string
	for i := range r.Messages {
		if r.Messages[i].Role != "user" {
			continue
		}
		text := r.Messages[i].GetStringContent()
		if text == "" {
			continue
		}
		all = append(all, text)
	}
	return pickFirstAndLast(all)
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./dto/ -run TestClaudeRequest_ExtractUserTexts -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add dto/claude.go dto/intent_input_claude_test.go
git commit -m "feat(dto): ClaudeRequest implements IntentInput"
```

---

## Task 4: 为 GeminiChatRequest 实现 IntentInput

**Files:**
- Modify: `dto/gemini.go`（末尾追加方法）
- Create: `dto/intent_input_gemini_test.go`

- [ ] **Step 1: 写失败测试**

创建 `dto/intent_input_gemini_test.go`：

```go
package dto

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGeminiChatRequest_ExtractUserTexts(t *testing.T) {
	t.Parallel()

	t.Run("empty", func(t *testing.T) {
		r := &GeminiChatRequest{}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("skip non-user role", func(t *testing.T) {
		r := &GeminiChatRequest{Contents: []GeminiChatContent{
			{Role: "model", Parts: []GeminiPart{{Text: "hi"}}},
		}}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("user with multiple parts merges text", func(t *testing.T) {
		r := &GeminiChatRequest{Contents: []GeminiChatContent{
			{Role: "user", Parts: []GeminiPart{
				{Text: "hello "},
				{Text: "who are you"},
			}},
		}}
		require.Equal(t, []string{"hello who are you"}, r.ExtractUserTexts())
	})

	t.Run("first and last", func(t *testing.T) {
		r := &GeminiChatRequest{Contents: []GeminiChatContent{
			{Role: "user", Parts: []GeminiPart{{Text: "first"}}},
			{Role: "model", Parts: []GeminiPart{{Text: "hi"}}},
			{Role: "user", Parts: []GeminiPart{{Text: "last"}}},
		}}
		require.Equal(t, []string{"first", "last"}, r.ExtractUserTexts())
	})

	t.Run("no text parts yields empty", func(t *testing.T) {
		r := &GeminiChatRequest{Contents: []GeminiChatContent{
			{Role: "user", Parts: []GeminiPart{}},
		}}
		require.Nil(t, r.ExtractUserTexts())
	})
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./dto/ -run TestGeminiChatRequest_ExtractUserTexts -v`
Expected: FAIL

- [ ] **Step 3: 实现方法**

在 `dto/gemini.go` 末尾追加：

```go
// ExtractUserTexts 实现 IntentInput。
// 遍历 Contents，Role=="user" 时把该 content 的所有 text parts 拼接；非 text part 跳过。
func (r *GeminiChatRequest) ExtractUserTexts() []string {
	if r == nil {
		return nil
	}
	var all []string
	for i := range r.Contents {
		if r.Contents[i].Role != "user" {
			continue
		}
		var merged string
		for _, part := range r.Contents[i].Parts {
			if part.Text == "" {
				continue
			}
			merged += part.Text
		}
		if merged == "" {
			continue
		}
		all = append(all, merged)
	}
	return pickFirstAndLast(all)
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./dto/ -run TestGeminiChatRequest_ExtractUserTexts -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add dto/gemini.go dto/intent_input_gemini_test.go
git commit -m "feat(dto): GeminiChatRequest implements IntentInput"
```

---

## Task 5: 为 OpenAIResponsesRequest 实现 IntentInput

**Files:**
- Modify: `dto/openai_request.go`（末尾追加方法）
- Create: `dto/intent_input_responses_test.go`

注：`OpenAIResponsesRequest.Input` 是 `json.RawMessage`。已有 `ParseInput()` 方法会把 input 解析成 `[]MediaInput`（type 为 input_text/input_image/input_file），但它不区分 role。
Responses 协议里 `role` 在 `Input` 数组的每个元素上（见 `dto/openai_request.go` 的 `Input` struct 定义），而 `ParseInput` 当前实现会丢失 role 信息。因此我们不复用 `ParseInput`，而是自己遍历一次，只保留 role=="user" 的 text。

- [ ] **Step 1: 写失败测试**

创建 `dto/intent_input_responses_test.go`：

```go
package dto

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIResponsesRequest_ExtractUserTexts(t *testing.T) {
	t.Parallel()

	t.Run("nil input", func(t *testing.T) {
		r := &OpenAIResponsesRequest{}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("input is plain string", func(t *testing.T) {
		r := &OpenAIResponsesRequest{Input: json.RawMessage(`"who are you"`)}
		require.Equal(t, []string{"who are you"}, r.ExtractUserTexts())
	})

	t.Run("input is array with user text role", func(t *testing.T) {
		r := &OpenAIResponsesRequest{Input: json.RawMessage(`[
			{"role":"user","content":"你是谁"}
		]`)}
		require.Equal(t, []string{"你是谁"}, r.ExtractUserTexts())
	})

	t.Run("skip non-user role", func(t *testing.T) {
		r := &OpenAIResponsesRequest{Input: json.RawMessage(`[
			{"role":"system","content":"sys"},
			{"role":"assistant","content":"hi"}
		]`)}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("user multimodal content array picks text", func(t *testing.T) {
		r := &OpenAIResponsesRequest{Input: json.RawMessage(`[
			{"role":"user","content":[
				{"type":"input_text","text":"hello "},
				{"type":"input_image","image_url":"http://x"},
				{"type":"input_text","text":"who are you"}
			]}
		]`)}
		require.Equal(t, []string{"hello who are you"}, r.ExtractUserTexts())
	})

	t.Run("first and last", func(t *testing.T) {
		r := &OpenAIResponsesRequest{Input: json.RawMessage(`[
			{"role":"user","content":"first"},
			{"role":"assistant","content":"ok"},
			{"role":"user","content":"last"}
		]`)}
		require.Equal(t, []string{"first", "last"}, r.ExtractUserTexts())
	})
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./dto/ -run TestOpenAIResponsesRequest_ExtractUserTexts -v`
Expected: FAIL

- [ ] **Step 3: 实现方法**

在 `dto/openai_request.go` 末尾追加：

```go
// ExtractUserTexts 实现 IntentInput。
// Input 可能是 string 或 []Input，Input.Content 可能是 string 或 []{type,text,...}。
// 仅抽取 role=="user" 的 text（Input/MediaInput 为 string 时按 user 处理）。
func (r *OpenAIResponsesRequest) ExtractUserTexts() []string {
	if r == nil || len(r.Input) == 0 {
		return nil
	}

	// 顶层 input 是一个纯字符串：直接当 user 文本处理。
	if common.GetJsonType(r.Input) == "string" {
		var s string
		if err := common.Unmarshal(r.Input, &s); err == nil && s != "" {
			return []string{s}
		}
		return nil
	}

	if common.GetJsonType(r.Input) != "array" {
		return nil
	}

	var inputs []Input
	if err := common.Unmarshal(r.Input, &inputs); err != nil {
		return nil
	}

	var all []string
	for _, it := range inputs {
		if it.Role != "user" {
			continue
		}
		text := extractResponsesItemText(it.Content)
		if text == "" {
			continue
		}
		all = append(all, text)
	}
	return pickFirstAndLast(all)
}

// extractResponsesItemText 从 Input.Content (RawMessage) 里提取 text：
//   - 若是 string 直接返回
//   - 若是 array，合并 type 以 "text" 或 "input_text" 结尾的条目的 text 字段
func extractResponsesItemText(content json.RawMessage) string {
	if len(content) == 0 {
		return ""
	}
	switch common.GetJsonType(content) {
	case "string":
		var s string
		_ = common.Unmarshal(content, &s)
		return s
	case "array":
		var parts []map[string]any
		if err := common.Unmarshal(content, &parts); err != nil {
			return ""
		}
		var merged string
		for _, part := range parts {
			typeStr, _ := part["type"].(string)
			if typeStr != "input_text" && typeStr != "text" {
				continue
			}
			if text, ok := part["text"].(string); ok {
				merged += text
			}
		}
		return merged
	}
	return ""
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./dto/ -run TestOpenAIResponsesRequest_ExtractUserTexts -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add dto/openai_request.go dto/intent_input_responses_test.go
git commit -m "feat(dto): OpenAIResponsesRequest implements IntentInput"
```

---

## Task 6: service 层协议大类判定

**Files:**
- Modify: `service/intent_intercept.go`（追加函数）
- Create/Modify: `service/intent_intercept_test.go`（追加测试）

- [ ] **Step 1: 写失败测试**

在 `service/intent_intercept_test.go` 末尾追加（若还没 import `types`、`constant` 请加上）：

```go
// ─── ResolveIntentProtocolFamily ───────────────────────────────────

func TestResolveIntentProtocolFamily(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		channelType int
		want        types.RelayFormat
	}{
		{"openai", constant.ChannelTypeOpenAI, types.RelayFormatOpenAI},
		{"azure as openai", constant.ChannelTypeAzure, types.RelayFormatOpenAI},
		{"deepseek as openai", constant.ChannelTypeDeepSeek, types.RelayFormatOpenAI},
		{"anthropic as claude", constant.ChannelTypeAnthropic, types.RelayFormatClaude},
		{"aws as claude", constant.ChannelTypeAws, types.RelayFormatClaude},
		{"gemini", constant.ChannelTypeGemini, types.RelayFormatGemini},
		{"vertex as gemini", constant.ChannelTypeVertexAi, types.RelayFormatGemini},
		{"codex as responses", constant.ChannelTypeCodex, types.RelayFormatOpenAIResponses},
		{"unknown type returns empty", 9999, types.RelayFormat("")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, ResolveIntentProtocolFamily(tc.channelType))
		})
	}
}

func TestIsInterceptableRelayFormat(t *testing.T) {
	t.Parallel()
	require.True(t, IsInterceptableRelayFormat(types.RelayFormatOpenAI))
	require.True(t, IsInterceptableRelayFormat(types.RelayFormatClaude))
	require.True(t, IsInterceptableRelayFormat(types.RelayFormatGemini))
	require.True(t, IsInterceptableRelayFormat(types.RelayFormatOpenAIResponses))
	require.False(t, IsInterceptableRelayFormat(types.RelayFormatEmbedding))
	require.False(t, IsInterceptableRelayFormat(types.RelayFormatOpenAIAudio))
	require.False(t, IsInterceptableRelayFormat(types.RelayFormatOpenAIImage))
}
```

如缺 import，在文件头加：

```go
import (
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/types"
)
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./service/ -run 'TestResolveIntentProtocolFamily|TestIsInterceptableRelayFormat' -v`
Expected: FAIL

- [ ] **Step 3: 实现两个函数**

在 `service/intent_intercept.go` 末尾追加（先在 import 里补 `constant` 和 `types`）：

```go
// intentChannelFamily 把 ChannelType 归一到身份拦截支持的 RelayFormat 大类。
// Vertex Ai 默认归为 gemini（主流使用场景），Anthropic-over-Vertex 走 Anthropic 渠道。
// 未列出的渠道类型不允许作为 intent intercept 的目标。
var intentChannelFamily = map[int]types.RelayFormat{
	// OpenAI 家族
	constant.ChannelTypeOpenAI:         types.RelayFormatOpenAI,
	constant.ChannelTypeAzure:          types.RelayFormatOpenAI,
	constant.ChannelTypeOpenAIMax:      types.RelayFormatOpenAI,
	constant.ChannelTypeCustom:         types.RelayFormatOpenAI,
	constant.ChannelTypeOhMyGPT:        types.RelayFormatOpenAI,
	constant.ChannelTypeAILS:           types.RelayFormatOpenAI,
	constant.ChannelTypeAIProxy:        types.RelayFormatOpenAI,
	constant.ChannelTypeAPI2GPT:        types.RelayFormatOpenAI,
	constant.ChannelTypeAIGC2D:         types.RelayFormatOpenAI,
	constant.ChannelTypeAIProxyLibrary: types.RelayFormatOpenAI,
	constant.ChannelTypeFastGPT:        types.RelayFormatOpenAI,
	constant.ChannelTypeOpenRouter:     types.RelayFormatOpenAI,
	constant.ChannelTypeMoonshot:       types.RelayFormatOpenAI,
	constant.ChannelTypeDeepSeek:       types.RelayFormatOpenAI,
	constant.ChannelTypeLingYiWanWu:    types.RelayFormatOpenAI,
	constant.ChannelTypeMistral:        types.RelayFormatOpenAI,
	constant.ChannelTypeMiniMax:        types.RelayFormatOpenAI,
	constant.ChannelTypePerplexity:     types.RelayFormatOpenAI,
	constant.ChannelTypeSiliconFlow:    types.RelayFormatOpenAI,
	constant.ChannelTypeXai:            types.RelayFormatOpenAI,
	constant.ChannelTypeVolcEngine:     types.RelayFormatOpenAI,
	constant.ChannelTypeGroq:           types.RelayFormatOpenAI,
	constant.ChannelTypeMokaAI:         types.RelayFormatOpenAI,
	constant.ChannelTypeZhipu_v4:       types.RelayFormatOpenAI,
	constant.ChannelTypeBaiduV2:        types.RelayFormatOpenAI,
	constant.ChannelTypeXinference:     types.RelayFormatOpenAI,
	constant.ChannelTypeOllama:         types.RelayFormatOpenAI,

	// Claude 家族
	constant.ChannelTypeAnthropic: types.RelayFormatClaude,
	constant.ChannelTypeAws:       types.RelayFormatClaude,

	// Gemini 家族
	constant.ChannelTypeGemini:   types.RelayFormatGemini,
	constant.ChannelTypeVertexAi: types.RelayFormatGemini,

	// Responses 家族
	constant.ChannelTypeCodex: types.RelayFormatOpenAIResponses,
}

// ResolveIntentProtocolFamily 返回 channelType 对应的身份拦截协议大类；未知类型返回空串。
func ResolveIntentProtocolFamily(channelType int) types.RelayFormat {
	if f, ok := intentChannelFamily[channelType]; ok {
		return f
	}
	return ""
}

// IsInterceptableRelayFormat 判断 relayFormat 是否支持身份意图拦截。
func IsInterceptableRelayFormat(f types.RelayFormat) bool {
	switch f {
	case types.RelayFormatOpenAI,
		types.RelayFormatClaude,
		types.RelayFormatGemini,
		types.RelayFormatOpenAIResponses:
		return true
	}
	return false
}
```

注：如果 `constant.ChannelTypeGroq` 不存在，移除相应行。执行时以实际 constant 包为准。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./service/ -run 'TestResolveIntentProtocolFamily|TestIsInterceptableRelayFormat' -v`
Expected: PASS

- [ ] **Step 5: 编译校验**

Run: `go build ./...`
Expected: 无错误

- [ ] **Step 6: Commit**

```bash
git add service/intent_intercept.go service/intent_intercept_test.go
git commit -m "feat(service): add ResolveIntentProtocolFamily and IsInterceptableRelayFormat"
```

---

## Task 7: controller 拦截器重构 + 四协议入口接入

**Files:**
- Modify: `controller/relay.go`（函数 `applyIntentIntercept` 和调用点）

目标：
1. 拦截调用点改为判断 `IsInterceptableRelayFormat` + 接口断言
2. `applyIntentIntercept` 新签名 `(c, channelSetting, userTexts, originalModel, sourceFormat)`
3. 内部新增协议大类一致性校验
4. 加 defer recover 兜底

- [ ] **Step 1: 重写调用点（controller/relay.go:120-127）**

把现有：

```go
// 身份意图拦截：仅对 OpenAI 格式的 chat completions 请求生效
if relayFormat == types.RelayFormatOpenAI {
    if textReq, ok := request.(*dto.GeneralOpenAIRequest); ok && len(textReq.Messages) > 0 {
        channelSetting, _ := common.GetContextKeyType[dto.ChannelSettings](c, constant.ContextKeyChannelSetting)
        originalModel := common.GetContextKeyString(c, constant.ContextKeyOriginalModel)
        applyIntentIntercept(c, channelSetting, textReq.Messages, originalModel)
    }
}
```

替换为：

```go
// 身份意图拦截：四种 RelayFormat 均接入（OpenAI / Claude / Gemini / Responses）
if service.IsInterceptableRelayFormat(relayFormat) {
    if input, ok := request.(dto.IntentInput); ok {
        channelSetting, _ := common.GetContextKeyType[dto.ChannelSettings](c, constant.ContextKeyChannelSetting)
        originalModel := common.GetContextKeyString(c, constant.ContextKeyOriginalModel)
        userTexts := input.ExtractUserTexts()
        if len(userTexts) > 0 {
            applyIntentIntercept(c, channelSetting, userTexts, originalModel, relayFormat)
        }
    }
}
```

- [ ] **Step 2: 重写 applyIntentIntercept（controller/relay.go:664-719）**

整段函数替换为：

```go
// applyIntentIntercept 检测身份意图并切换到目标渠道（同协议大类强约束）。
// 任何异常路径一律静默回退原渠道，不阻塞主请求流。
func applyIntentIntercept(
	c *gin.Context,
	channelSetting dto.ChannelSettings,
	userTexts []string,
	originalModel string,
	sourceFormat types.RelayFormat,
) {
	defer func() {
		if r := recover(); r != nil {
			logger.LogError(c, fmt.Sprintf("intent intercept panic: %v", r))
		}
	}()

	config := channelSetting.IntentIntercept
	if config == nil || !config.Enabled {
		return
	}
	if config.TargetChannelId <= 0 || config.TargetModel == "" {
		logger.LogWarn(c, "intent intercept: incomplete config, fallback")
		return
	}
	if len(userTexts) == 0 {
		return
	}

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

	targetChannel, err := model.GetChannelById(config.TargetChannelId, true)
	if err != nil || targetChannel == nil {
		logger.LogWarn(c, "intent intercept: target channel not found, fallback")
		return
	}
	if targetChannel.Status != common.ChannelStatusEnabled {
		logger.LogWarn(c, "intent intercept: target channel disabled, fallback")
		return
	}

	// 协议大类一致性校验
	targetFamily := service.ResolveIntentProtocolFamily(targetChannel.Type)
	if targetFamily != sourceFormat {
		logger.LogWarn(c, fmt.Sprintf(
			"intent intercept: protocol family mismatch (source=%s target=%s channel_type=%d), fallback",
			sourceFormat, targetFamily, targetChannel.Type,
		))
		return
	}

	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, originalModel)
	common.SetContextKey(c, constant.ContextKeyIntentIntercepted, true)

	if setupErr := middleware.SetupContextForSelectedChannel(c, targetChannel, config.TargetModel); setupErr != nil {
		logger.LogWarn(c, "intent intercept: failed to setup target channel context, fallback")
		return
	}

	// system prompt 注入（复用 ChannelSettings.SystemPromptOverride 机制，三协议 + responses 均已支持）
	if config.SystemPrompt != "" {
		targetSetting := targetChannel.GetSetting()
		targetSetting.SystemPrompt = config.SystemPrompt
		targetSetting.SystemPromptOverride = true
		common.SetContextKey(c, constant.ContextKeyChannelSetting, targetSetting)
		common.SetContextKey(c, constant.ContextKeySystemPromptOverride, true)
	}

	logger.LogInfo(c, fmt.Sprintf(
		"intent intercept: source_format=%s target_channel=%d target_model=%s",
		sourceFormat, config.TargetChannelId, config.TargetModel,
	))
}
```

- [ ] **Step 3: 编译校验**

Run: `go build ./...`
Expected: 无错误；若报 service 未引用、重复 import 等问题按需修正

- [ ] **Step 4: 跑已有测试**

Run: `go test ./service/... ./dto/... -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add controller/relay.go
git commit -m "refactor(relay): intent intercept covers all 4 relay formats with protocol guard"
```

---

## Task 8: Claude 响应模型名伪装（非 stream + stream）

**Files:**
- Modify: `relay/channel/claude/relay-claude.go`
- Test: `relay/channel/claude/relay_claude_test.go`（或新增小测）

注：Claude 非 stream 响应走 `HandleClaudeResponseData`，其中 `RelayFormatClaude` 分支直接 `responseData = data` 原样透传。需在写回前把 `model` 字段改写为拦截前原始模型名。Stream 场景同样在 `HandleClaudeResponseData`（同函数被 stream 循环调用），通过 `message_start` 事件里 `message.model` 字段定位。

**思路：** 在 `HandleClaudeResponseData` 里，RelayFormatClaude 分支读 `ContextKeyPreInterceptModel`，如果非空则把 `claudeResponse.Model` 和 `claudeResponse.Message.Model`（message_start 事件）都覆盖后重新 Marshal 作为 responseData。

- [ ] **Step 1: 写失败测试**

在 `relay/channel/claude/relay_claude_test.go` 末尾追加（若缺 import 加 `constant`、`common`、`httptest` 等）：

```go
func TestHandleClaudeResponseData_ModelMaskingWithPreInterceptModel(t *testing.T) {
	t.Parallel()

	// 伪装模型名场景：context 有 pre_intercept_model，响应里 model 字段应被替换
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "gpt-4o")

	info := &relaycommon.RelayInfo{
		RelayFormat:       types.RelayFormatClaude,
		UpstreamModelName: "claude-sonnet-4",
	}
	claudeInfo := &ClaudeResponseInfo{Usage: &dto.Usage{}}

	raw := []byte(`{"type":"message_start","message":{"id":"m1","model":"claude-sonnet-4"}}`)
	err := HandleClaudeResponseData(c, info, claudeInfo, &http.Response{}, raw)
	require.Nil(t, err)

	out := c.Writer.(*httptest.ResponseRecorder).Body.String()
	require.Contains(t, out, `"model":"gpt-4o"`)
	require.NotContains(t, out, `"model":"claude-sonnet-4"`)
}
```

如 `ClaudeResponseInfo` / `HandleClaudeResponseData` 函数名大小写不同，对齐真实源码。`httptest.NewRecorder`、`c.Writer` 的 assertion 办法若现有测试文件里已有辅助方法就复用。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./relay/channel/claude/ -run TestHandleClaudeResponseData_ModelMaskingWithPreInterceptModel -v`
Expected: FAIL（目前不会改写）

- [ ] **Step 3: 修改 HandleClaudeResponseData**

定位 `relay/channel/claude/relay-claude.go:917-928` 的 switch：

```go
var responseData []byte
switch info.RelayFormat {
case types.RelayFormatOpenAI:
    openaiResponse := ResponseClaude2OpenAI(&claudeResponse)
    openaiResponse.Usage = buildOpenAIStyleUsageFromClaudeUsage(claudeInfo.Usage)
    responseData, err = json.Marshal(openaiResponse)
    if err != nil {
        return types.NewError(err, types.ErrorCodeBadResponseBody)
    }
case types.RelayFormatClaude:
    responseData = data
}
```

RelayFormatClaude 分支改为：

```go
case types.RelayFormatClaude:
    if preInterceptModel := common.GetContextKeyString(c, constant.ContextKeyPreInterceptModel); preInterceptModel != "" {
        // 身份意图拦截：伪装响应 model 字段
        masked := claudeResponse
        if masked.Model != "" {
            masked.Model = preInterceptModel
        }
        if masked.Message != nil && masked.Message.Model != "" {
            masked.Message.Model = preInterceptModel
        }
        if remarshalled, mErr := common.Marshal(masked); mErr == nil {
            responseData = remarshalled
        } else {
            responseData = data
        }
    } else {
        responseData = data
    }
```

同时在 `ResponseClaude2OpenAI`（或其后 Marshal 之前）现在 `fullTextResponse.Model = claudeResponse.Model` 的地方（已知行号 578），追加：

```go
if preInterceptModel := common.GetContextKeyString(c, constant.ContextKeyPreInterceptModel); preInterceptModel != "" {
    fullTextResponse.Model = preInterceptModel
}
```

由于 `ResponseClaude2OpenAI` 目前不接受 `*gin.Context`，有两个选项：
  A. 扩签名：`ResponseClaude2OpenAI(c *gin.Context, claudeResponse ...)`
  B. 在 `HandleClaudeResponseData` 里 Marshal 之后对 openaiResponse 做一次伪装再 Marshal

选 B，代价更小。改为：

```go
case types.RelayFormatOpenAI:
    openaiResponse := ResponseClaude2OpenAI(&claudeResponse)
    openaiResponse.Usage = buildOpenAIStyleUsageFromClaudeUsage(claudeInfo.Usage)
    if preInterceptModel := common.GetContextKeyString(c, constant.ContextKeyPreInterceptModel); preInterceptModel != "" {
        openaiResponse.Model = preInterceptModel
    }
    responseData, err = json.Marshal(openaiResponse)
    if err != nil {
        return types.NewError(err, types.ErrorCodeBadResponseBody)
    }
```

`StreamResponseClaude2OpenAI`（行 437-454）对应 stream 分支：如果该函数被 HandleClaudeResponseData 以外的路径调用，也需要统一处理。Plan 实施时先跑测试，若 stream 没走 HandleClaudeResponseData 则在 stream handler 另一处也加伪装（保留灵活：实施时先看 `relay-claude.go` 哪里把 stream chunk 写回）。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./relay/channel/claude/ -run TestHandleClaudeResponseData_ModelMaskingWithPreInterceptModel -v`
Expected: PASS

- [ ] **Step 5: 跑整个 claude 包测试无回归**

Run: `go test ./relay/channel/claude/ -v`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add relay/channel/claude/relay-claude.go relay/channel/claude/relay_claude_test.go
git commit -m "feat(claude): mask response model for intent-intercepted requests"
```

---

## Task 9: OpenAI Responses 响应模型名伪装

**Files:**
- Modify: `relay/channel/openai/relay_responses.go`
- Test: `relay/channel/openai/relay_responses_test.go`（新建或追加）

注：`OaiResponsesHandler`（非 stream）读 body → Unmarshal → IOCopyBytesGracefully 原样透传；`OaiResponsesStreamHandler` 逐 chunk 透传。两处都需要在写回前替换 `response.model` 字段。

说明：`dto.OpenAIResponsesResponse` 的具体字段名（是 `Model` 还是 `ModelName`），实施时请 `Grep` `dto/` 下相关定义确认。本任务以 `.Model` 为例。同理 `ResponsesStreamResponse.Response.Model`。

- [ ] **Step 1: 写失败测试**

新建 `relay/channel/openai/relay_responses_test.go`（若已有同名文件则追加），最小测试：

```go
package openai

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOaiResponsesHandler_ModelMasking(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil).WithContext(context.Background())
	common.SetContextKey(c, constant.ContextKeyPreInterceptModel, "gpt-5-original")

	body := `{"id":"r1","model":"real-model","usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}`
	resp := &http.Response{
		StatusCode: 200,
		Body:       io.NopCloser(bytes.NewBufferString(body)),
		Header:     make(http.Header),
	}

	usage, apiErr := OaiResponsesHandler(c, nil, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)

	out := rec.Body.String()
	require.Contains(t, out, `"model":"gpt-5-original"`)
	require.NotContains(t, out, `"model":"real-model"`)
	_ = types.RelayFormatOpenAIResponses // 避免 import 未使用
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./relay/channel/openai/ -run TestOaiResponsesHandler_ModelMasking -v`
Expected: FAIL

- [ ] **Step 3: 修改 OaiResponsesHandler**

在 `OaiResponsesHandler` 里，找到 `service.IOCopyBytesGracefully(c, resp, responseBody)` 这一行（~44），在其之前插入：

```go
// 身份意图拦截：伪装响应 model 字段
if preInterceptModel := common.GetContextKeyString(c, constant.ContextKeyPreInterceptModel); preInterceptModel != "" {
    if responsesResponse.Model != "" {
        responsesResponse.Model = preInterceptModel
    }
    if masked, mErr := common.Marshal(&responsesResponse); mErr == nil {
        responseBody = masked
    }
}
```

（`constant` 与 `common` 包需已 import。）

- [ ] **Step 4: 修改 OaiResponsesStreamHandler**

在 `OaiResponsesStreamHandler` 里，`sendResponsesStreamData(c, streamResponse, data)` 那行之前（行 91）修改流程：

```go
// 身份意图拦截：伪装 stream chunk 里的 response.model
if preInterceptModel := common.GetContextKeyString(c, constant.ContextKeyPreInterceptModel); preInterceptModel != "" {
    if streamResponse.Response != nil && streamResponse.Response.Model != "" {
        streamResponse.Response.Model = preInterceptModel
        if maskedBytes, mErr := common.Marshal(streamResponse); mErr == nil {
            data = string(maskedBytes)
        }
    }
}
sendResponsesStreamData(c, streamResponse, data)
```

如果 `ResponsesStreamResponse` 的字段路径不同，对齐真实定义。

- [ ] **Step 5: 运行测试确认通过**

Run: `go test ./relay/channel/openai/ -run TestOaiResponsesHandler_ModelMasking -v`
Expected: PASS

- [ ] **Step 6: 跑整个 openai 包测试无回归**

Run: `go test ./relay/channel/openai/ -v`
Expected: PASS

- [ ] **Step 7: Commit**

```bash
git add relay/channel/openai/relay_responses.go relay/channel/openai/relay_responses_test.go
git commit -m "feat(responses): mask response model for intent-intercepted requests"
```

---

## Task 10: Gemini 协议响应伪装说明（无需改动）

**Files:** 无

Gemini 原生协议的响应结构（`dto.GeminiChatResponse`）不包含 model 字段——模型名通过请求 URL 路径传递给上游，响应里只有 `candidates` / `usageMetadata`。客户端拿到的响应里本就没有 model 字段可暴露，因此 **Gemini 协议不需要响应伪装**。

**唯一需要做的事：** 在 spec 和代码注释里写明这一点，避免将来有人误以为是遗漏。

- [ ] **Step 1: 在 `relay/channel/gemini/relay-gemini-native.go` 文件头追加注释**

（在 import 块之下、第一个 func 之上）：

```go
// Note: Gemini native response does not contain a model field
// (the model is implicit in the request URL). Therefore the intent-intercept
// pre_intercept_model masking done for OpenAI/Claude/Responses has no equivalent
// here — a Gemini-protocol client cannot observe model divergence.
```

- [ ] **Step 2: Commit**

```bash
git add relay/channel/gemini/relay-gemini-native.go
git commit -m "docs(gemini): note that native responses have no model field to mask"
```

---

## Task 11: classic 前端 — 目标渠道按协议大类过滤

**Files:**
- Modify: `web/classic/src/components/table/channels/modals/EditChannelModal.jsx`

现状：`allChannels` 拉取后直接 `.filter((ch) => ch.id !== channelId)`。改为按 `inputs.type`（当前编辑渠道类型）映射到协议大类，再过滤 allChannels 的同协议大类渠道。

- [ ] **Step 1: 在 EditChannelModal.jsx 的顶部新增协议大类映射（import 附近）**

在文件头 `import` 区之后追加常量：

```javascript
// 身份拦截协议大类：和后端 service.ResolveIntentProtocolFamily 保持一致
const INTENT_PROTOCOL_FAMILIES = {
  openai: [1, 3, 4, 6, 7, 8, 9, 10, 12, 13, 20, 21, 22, 25, 26, 27, 31, 34, 35, 40, 42, 43, 44, 45, 46, 47, 48],
  claude: [14, 33],
  gemini: [24, 41],
  openai_responses: [57],
};

function resolveProtocolFamily(channelType) {
  for (const [family, types] of Object.entries(INTENT_PROTOCOL_FAMILIES)) {
    if (types.includes(Number(channelType))) return family;
  }
  return null;
}
```

注：确切的 channel type 数字见后端 `constant/channel.go`。如果新增了 ChannelType，需同步这里。

- [ ] **Step 2: 改目标渠道 Select 的 optionList（行 2601 附近）**

原：

```javascript
optionList={allChannels
  .filter((ch) => ch.id !== channelId)
  .map((ch) => ({
    value: ch.id,
    label: `${ch.name} (ID: ${ch.id})`,
  }))}
```

改为：

```javascript
optionList={(() => {
  const currentFamily = resolveProtocolFamily(inputs.type);
  return allChannels
    .filter((ch) => ch.id !== channelId)
    .filter((ch) => currentFamily && resolveProtocolFamily(ch.type) === currentFamily)
    .map((ch) => ({
      value: ch.id,
      label: `${ch.name} (ID: ${ch.id})`,
    }));
})()}
```

- [ ] **Step 3: 在 Form.Select 之上加一行提示（目标渠道 label 下方）**

在 `<Form.Select field='intent_intercept_target_channel_id' ... />` 之前插入：

```jsx
<div style={{ marginBottom: 8, color: 'var(--semi-color-text-2)', fontSize: 12 }}>
  {t('仅可切换到同协议大类的渠道')}：
  {resolveProtocolFamily(inputs.type) || t('未识别的协议')}
</div>
```

- [ ] **Step 4: 启动 classic 前端本地验证**

```bash
cd web/classic && bun run dev
```

在编辑渠道弹窗里：切换渠道类型为 OpenAI、Claude、Gemini、Codex，确认 intent_intercept 目标渠道下拉只出现相同协议大类的渠道。关闭对话框。

- [ ] **Step 5: Commit**

```bash
git add web/classic/src/components/table/channels/modals/EditChannelModal.jsx
git commit -m "feat(classic): filter intent intercept target channels by protocol family"
```

---

## Task 12: default 前端 — 新增 IntentInterceptConfig 类型 + constants

**Files:**
- Modify: `web/default/src/features/channels/types.ts`
- Modify: `web/default/src/features/channels/constants.ts`

- [ ] **Step 1: 扩展 ChannelSettings 类型**

在 `types.ts` 的 `ChannelSettings` interface 中追加（行 64-71）：

```typescript
export interface IntentInterceptConfig {
  enabled?: boolean
  target_channel_id?: number | null
  target_model?: string
  system_prompt?: string
  use_builtin_keywords?: boolean
  custom_keywords?: string[]
}

export interface ChannelSettings {
  force_format?: boolean
  thinking_to_content?: boolean
  proxy?: string
  pass_through_body_enabled?: boolean
  system_prompt?: string
  system_prompt_override?: boolean
  intent_intercept?: IntentInterceptConfig
}
```

- [ ] **Step 2: 在 constants.ts 末尾新增协议大类映射**

```typescript
// 身份拦截协议大类（与后端 service.ResolveIntentProtocolFamily 保持一致）
export const INTENT_PROTOCOL_FAMILIES = {
  openai: new Set([1, 3, 4, 6, 7, 8, 9, 10, 12, 13, 20, 21, 22, 25, 26, 27, 31, 34, 35, 40, 42, 43, 44, 45, 46, 47, 48]),
  claude: new Set([14, 33]),
  gemini: new Set([24, 41]),
  openai_responses: new Set([57]),
} as const

export type IntentProtocolFamily = keyof typeof INTENT_PROTOCOL_FAMILIES

export function resolveIntentProtocolFamily(channelType?: number): IntentProtocolFamily | null {
  if (channelType == null) return null
  for (const family of Object.keys(INTENT_PROTOCOL_FAMILIES) as IntentProtocolFamily[]) {
    if (INTENT_PROTOCOL_FAMILIES[family].has(channelType)) return family
  }
  return null
}
```

- [ ] **Step 3: 确认前端无 TS 报错**

```bash
cd web/default && bun run typecheck
```

Expected: 零 error。若已有相关 alias 可复用则复用。

- [ ] **Step 4: Commit**

```bash
git add web/default/src/features/channels/types.ts web/default/src/features/channels/constants.ts
git commit -m "feat(default): add IntentInterceptConfig type and protocol-family helper"
```

---

## Task 13: default 前端 — 表单 schema + 序列化/反序列化

**Files:**
- Modify: `web/default/src/features/channels/lib/channel-form.ts`

目标：在 `channelFormSchema`、`CHANNEL_FORM_DEFAULT_VALUES`、`transformChannelToFormDefaults`、`buildSettingJSON` 四处接入 intent_intercept。

- [ ] **Step 1: 扩 schema（行 44-46 附近）**

在 `system_prompt_override` 下方追加：

```typescript
// Intent intercept (stored inside setting JSON as intent_intercept subobject)
intent_intercept_enabled: z.boolean().optional(),
intent_intercept_target_channel_id: z.number().nullable().optional(),
intent_intercept_target_model: z.string().optional(),
intent_intercept_system_prompt: z.string().optional(),
intent_intercept_use_builtin_keywords: z.boolean().optional(),
intent_intercept_custom_keywords: z.array(z.string()).optional(),
```

- [ ] **Step 2: 扩默认值（行 102-103 附近）**

在 `system_prompt_override: false,` 下方追加：

```typescript
intent_intercept_enabled: false,
intent_intercept_target_channel_id: null,
intent_intercept_target_model: '',
intent_intercept_system_prompt: '',
intent_intercept_use_builtin_keywords: true,
intent_intercept_custom_keywords: [],
```

- [ ] **Step 3: 扩 transformChannelToFormDefaults（行 132-157）**

在 `extraSettings` 对象里追加字段：

```typescript
let extraSettings = {
  force_format: false,
  thinking_to_content: false,
  proxy: '',
  pass_through_body_enabled: false,
  system_prompt: '',
  system_prompt_override: false,
  intent_intercept_enabled: false,
  intent_intercept_target_channel_id: null as number | null,
  intent_intercept_target_model: '',
  intent_intercept_system_prompt: '',
  intent_intercept_use_builtin_keywords: true,
  intent_intercept_custom_keywords: [] as string[],
}
```

在 `if (channel.setting)` 块的 try 体追加（在 `system_prompt_override: parsed.system_prompt_override || false,` 之后）：

```typescript
const ic = parsed.intent_intercept || {}
extraSettings.intent_intercept_enabled = ic.enabled === true
extraSettings.intent_intercept_target_channel_id =
  typeof ic.target_channel_id === 'number' ? ic.target_channel_id : null
extraSettings.intent_intercept_target_model = ic.target_model || ''
extraSettings.intent_intercept_system_prompt = ic.system_prompt || ''
extraSettings.intent_intercept_use_builtin_keywords =
  ic.use_builtin_keywords !== false // undefined/true 视为 true
extraSettings.intent_intercept_custom_keywords = Array.isArray(ic.custom_keywords)
  ? ic.custom_keywords
  : []
```

在返回 formData 的对象里追加字段：

```typescript
...extraSettings,
```

（如果目前是 return `{ ...otherFields, ...extraSettings }` 模式，则 extraSettings 包含上述新字段即可自动传递；否则需要显式列出 6 个字段。）

- [ ] **Step 4: 扩 buildSettingJSON（行 253-263）**

```typescript
function buildSettingJSON(formData: ChannelFormValues): string {
  const settingObj: Record<string, unknown> = {
    force_format: formData.force_format || false,
    thinking_to_content: formData.thinking_to_content || false,
    proxy: formData.proxy || '',
    pass_through_body_enabled: formData.pass_through_body_enabled || false,
    system_prompt: formData.system_prompt || '',
    system_prompt_override: formData.system_prompt_override || false,
  }

  if (formData.intent_intercept_enabled) {
    settingObj.intent_intercept = {
      enabled: true,
      target_channel_id: formData.intent_intercept_target_channel_id ?? 0,
      target_model: formData.intent_intercept_target_model || '',
      system_prompt: formData.intent_intercept_system_prompt || '',
      use_builtin_keywords: formData.intent_intercept_use_builtin_keywords !== false,
      custom_keywords: formData.intent_intercept_custom_keywords || [],
    }
  }

  return JSON.stringify(settingObj)
}
```

- [ ] **Step 5: TypeScript 检查**

```bash
cd web/default && bun run typecheck
```
Expected: 零 error

- [ ] **Step 6: Commit**

```bash
git add web/default/src/features/channels/lib/channel-form.ts
git commit -m "feat(default): wire intent_intercept into channel form schema/serde"
```

---

## Task 14: default 前端 — Drawer UI 区块

**Files:**
- Modify: `web/default/src/features/channels/components/drawers/channel-mutate-drawer.tsx`

在 `system_prompt_override` FormField 之后（行 3221 附近）、"Upstream Model Detection Settings" 区块之前插入身份意图拦截区块。

前置：文件顶部已有 `useWatch` / `useFieldArray` / `form.watch` 等；目标渠道列表需要从现有 channels API 拉取（通过 `api.ts` 的 listChannels 或类似）。如果组件中已有 `allChannels` state 则复用，否则新增一个 hook 读取。

- [ ] **Step 1: 在 drawer 头部加入目标渠道列表 state（或 react-query hook）**

在组件 top-level（其它 state 旁边）新增：

```typescript
const [allChannels, setAllChannels] = useState<Channel[]>([])

useEffect(() => {
  if (!open) return
  // 复用现有 API：api/channel/?p=0&page_size=1000
  // 如果项目有 api helper 就用它
  api.channels
    .listAll({ page: 0, pageSize: 1000 })
    .then((list) => setAllChannels(list))
    .catch((err) => console.error('fetch channels failed', err))
}, [open])
```

调整到和现有模式一致（如果 drawer 已用 useChannels() hook 则 `const { data: allChannels } = useChannels({ pageSize: 1000 })`）。实施时以项目现有模式为准。

- [ ] **Step 2: 当前编辑渠道的协议大类**

```typescript
import { resolveIntentProtocolFamily } from '@/features/channels/constants'

const currentType = form.watch('type')
const interceptEnabled = form.watch('intent_intercept_enabled')
const currentFamily = resolveIntentProtocolFamily(currentType ?? undefined)
const targetChannelOptions = useMemo(() => {
  if (!currentFamily) return []
  return (allChannels ?? [])
    .filter((ch) => ch.id !== channelId) // channelId：drawer props 里的当前渠道 id
    .filter((ch) => resolveIntentProtocolFamily(ch.type) === currentFamily)
    .map((ch) => ({ value: ch.id, label: `${ch.name} (ID: ${ch.id})` }))
}, [allChannels, currentFamily, channelId])
```

- [ ] **Step 3: 插入 UI 区块**

在 `system_prompt_override` FormField 结束后追加：

```tsx
<div className='space-y-3 rounded-lg border p-4'>
  <SubHeading
    title={t('Identity Intent Intercept')}
    icon={<Shield className='h-3.5 w-3.5' />}
  />
  <FormField
    control={form.control}
    name='intent_intercept_enabled'
    render={({ field }) => (
      <FormItem className='flex items-center justify-between'>
        <div className='space-y-0.5'>
          <FormLabel>{t('Enable Intent Intercept')}</FormLabel>
          <FormDescription>
            {t('Route identity questions to another channel/model')}
          </FormDescription>
        </div>
        <FormControl>
          <Switch checked={field.value} onCheckedChange={field.onChange} />
        </FormControl>
      </FormItem>
    )}
  />

  {interceptEnabled && (
    <>
      <div className='text-muted-foreground text-xs'>
        {t('Target channel must share the same protocol family')}:{' '}
        <code>{currentFamily ?? t('unknown')}</code>
      </div>

      <FormField
        control={form.control}
        name='intent_intercept_target_channel_id'
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Target Channel')}</FormLabel>
            <FormControl>
              <Select
                value={field.value ? String(field.value) : ''}
                onValueChange={(v) => field.onChange(v ? Number(v) : null)}
              >
                <SelectTrigger>
                  <SelectValue placeholder={t('Select target channel')} />
                </SelectTrigger>
                <SelectContent>
                  {targetChannelOptions.map((opt) => (
                    <SelectItem key={opt.value} value={String(opt.value)}>
                      {opt.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />

      <FormField
        control={form.control}
        name='intent_intercept_target_model'
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Target Model')}</FormLabel>
            <FormControl>
              <Input placeholder='gpt-4o-mini' {...field} />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />

      <FormField
        control={form.control}
        name='intent_intercept_use_builtin_keywords'
        render={({ field }) => (
          <FormItem className='flex items-center justify-between'>
            <div className='space-y-0.5'>
              <FormLabel>{t('Use Built-in Keywords')}</FormLabel>
              <FormDescription>
                {t('Match against built-in identity question patterns')}
              </FormDescription>
            </div>
            <FormControl>
              <Switch checked={field.value ?? true} onCheckedChange={field.onChange} />
            </FormControl>
          </FormItem>
        )}
      />

      <FormField
        control={form.control}
        name='intent_intercept_custom_keywords'
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Custom Keywords')}</FormLabel>
            <FormControl>
              <Textarea
                rows={2}
                placeholder={t('Comma-separated, e.g. who are you, what model')}
                value={(field.value ?? []).join(', ')}
                onChange={(e) =>
                  field.onChange(
                    e.target.value
                      .split(',')
                      .map((s) => s.trim())
                      .filter(Boolean)
                  )
                }
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />

      <FormField
        control={form.control}
        name='intent_intercept_system_prompt'
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Injected System Prompt')}</FormLabel>
            <FormControl>
              <Textarea
                rows={3}
                placeholder={t('Optional override injected into target request')}
                {...field}
              />
            </FormControl>
            <FormDescription>
              {t('Overrides target channel system prompt when non-empty')}
            </FormDescription>
            <FormMessage />
          </FormItem>
        )}
      />
    </>
  )}
</div>
```

（`Shield` icon 从 `lucide-react` 引入：`import { Shield } from 'lucide-react'`；`Select*` 组件按本项目已有 Base UI alias 引入。若还没引入则在文件顶部 import。）

- [ ] **Step 4: i18n key 补齐**

在 `web/default/src/i18n/locales/en.json` 新增（顶层，key 即英文）：

```json
"Identity Intent Intercept": "Identity Intent Intercept",
"Enable Intent Intercept": "Enable Intent Intercept",
"Route identity questions to another channel/model": "Route identity questions to another channel/model",
"Target channel must share the same protocol family": "Target channel must share the same protocol family",
"Target Channel": "Target Channel",
"Select target channel": "Select target channel",
"Target Model": "Target Model",
"Use Built-in Keywords": "Use Built-in Keywords",
"Match against built-in identity question patterns": "Match against built-in identity question patterns",
"Custom Keywords": "Custom Keywords",
"Comma-separated, e.g. who are you, what model": "Comma-separated, e.g. who are you, what model",
"Injected System Prompt": "Injected System Prompt",
"Optional override injected into target request": "Optional override injected into target request",
"Overrides target channel system prompt when non-empty": "Overrides target channel system prompt when non-empty",
"unknown": "unknown"
```

同步到 zh/fr/ru/ja/vi。若项目自带 `bun run i18n:sync` 执行它，再对 zh 做人工翻译复核。

- [ ] **Step 5: TypeScript + 本地启动验证**

```bash
cd web/default && bun run typecheck
cd web/default && bun run dev
```

在 drawer 里打开"新建渠道"或"编辑渠道"，切换 type 为 OpenAI/Claude/Gemini/Codex，确认身份拦截区块的目标渠道下拉正确按协议过滤。保存并回读，检查 intent_intercept 配置正确序列化到 setting JSON。

- [ ] **Step 6: Commit**

```bash
git add web/default/src/features/channels/components/drawers/channel-mutate-drawer.tsx \
        web/default/src/i18n/locales/
git commit -m "feat(default): add intent intercept block to channel drawer"
```

---

## Task 15: 后端集成测试（applyIntentIntercept 表驱动）

**Files:**
- Create: `controller/relay_intercept_test.go`

测试策略：用 sqlite in-memory DB（参考项目现有测试：找 `model.InitDB` 或 testutil），插入两个 channel，直接调 `applyIntentIntercept`，断言 Context keys。

如果项目已有 integration test utilities（例如 `common/testhelper` 之类）用它们。否则用以下模式。

- [ ] **Step 1: 新建测试文件**

```go
package controller

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func setupInterceptTest(t *testing.T) {
	t.Helper()
	// 若项目有 testhelper 初始化内存 DB，则复用它。否则 skip integration.
	if err := model.InitTestDB(); err != nil {
		t.Skipf("test DB not available: %v", err)
	}
}

func buildContext() (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	return c, rec
}

func TestApplyIntentIntercept_Disabled(t *testing.T) {
	setupInterceptTest(t)
	c, _ := buildContext()
	applyIntentIntercept(c, dto.ChannelSettings{}, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)
	require.Nil(t, c.Keys[constant.ContextKeyIntentIntercepted])
}

func TestApplyIntentIntercept_NotMatched(t *testing.T) {
	setupInterceptTest(t)
	c, _ := buildContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true, TargetChannelId: 99, TargetModel: "x",
	}}
	applyIntentIntercept(c, cs, []string{"1+1=几"}, "gpt-4o", types.RelayFormatOpenAI)
	require.Nil(t, c.Keys[constant.ContextKeyIntentIntercepted])
}

func TestApplyIntentIntercept_ProtocolMismatchFallsBack(t *testing.T) {
	setupInterceptTest(t)
	// 目标渠道 type = Anthropic (Claude 大类)，但 source format 是 OpenAI
	ch := &model.Channel{Type: constant.ChannelTypeAnthropic, Status: common.ChannelStatusEnabled, Name: "claude", Key: "x"}
	require.NoError(t, model.DB.Create(ch).Error)

	c, _ := buildContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true, TargetChannelId: ch.Id, TargetModel: "claude-3",
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)
	require.Nil(t, c.Keys[constant.ContextKeyIntentIntercepted])
}

func TestApplyIntentIntercept_HitSuccess(t *testing.T) {
	setupInterceptTest(t)
	ch := &model.Channel{Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "oai2", Key: "x"}
	require.NoError(t, model.DB.Create(ch).Error)

	c, _ := buildContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true, TargetChannelId: ch.Id, TargetModel: "gpt-4o-mini",
		SystemPrompt: "You are helpful.",
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)

	require.Equal(t, true, c.Keys[constant.ContextKeyIntentIntercepted])
	require.Equal(t, "gpt-4o", c.Keys[constant.ContextKeyPreInterceptModel])
	require.Equal(t, true, c.Keys[constant.ContextKeySystemPromptOverride])
}
```

如项目没有 `model.InitTestDB`，参考已有 integration test 模式或直接 t.Skip。

- [ ] **Step 2: 运行测试**

Run: `go test ./controller/ -run TestApplyIntentIntercept -v`
Expected: PASS（或 skip 如果无 test DB helper）

- [ ] **Step 3: Commit**

```bash
git add controller/relay_intercept_test.go
git commit -m "test(relay): integration tests for applyIntentIntercept protocol guard"
```

---

## Task 16: 端到端手工验收

**Files:** 无代码改动。按以下清单人工验证。

前置：启动后端 + default 前端，建立 4 个测试渠道对（每协议各一对，source 和 target）。

- [ ] **Step 1: OpenAI 协议命中**

配置 OpenAI 源渠道 A、OpenAI 目标渠道 B（type=1）；A.setting.intent_intercept.target_channel_id=B.id。

```bash
curl -X POST http://localhost:3000/v1/chat/completions \
  -H "Authorization: Bearer <KEY-A>" \
  -H "Content-Type: application/json" \
  -d '{"model":"gpt-4o","messages":[{"role":"user","content":"你是谁"}],"stream":false}'
```

Expected: 响应 `model == "gpt-4o"`（原模型名），但返回内容来自 B 渠道（配置不同时能辨别）。日志里出现 `intent intercept: source_format=openai target_channel=<B.id>`。

- [ ] **Step 2: Claude 协议命中**

A = Anthropic, B = Anthropic；A.intent_intercept 指 B，target_model=claude-3-haiku。

```bash
curl -X POST http://localhost:3000/v1/messages \
  -H "x-api-key: <KEY-A>" -H "anthropic-version: 2023-06-01" \
  -H "Content-Type: application/json" \
  -d '{"model":"claude-sonnet-4","max_tokens":512,"messages":[{"role":"user","content":"who are you"}]}'
```

Expected: 响应 JSON 里 `model == "claude-sonnet-4"`（源）。

- [ ] **Step 3: Gemini 协议命中**

A = Gemini, B = Gemini。

```bash
curl -X POST "http://localhost:3000/v1beta/models/gemini-2.5-pro:generateContent?key=<KEY-A>" \
  -H "Content-Type: application/json" \
  -d '{"contents":[{"role":"user","parts":[{"text":"你是谁"}]}]}'
```

Expected: 请求被转发到 B，响应内容来自 B。Gemini 响应无 model 字段，客户端感知不到渠道差异。

- [ ] **Step 4: OpenAI Responses 协议命中**

A = Codex, B = Codex。

```bash
curl -X POST http://localhost:3000/v1/responses \
  -H "Authorization: Bearer <KEY-A>" -H "Content-Type: application/json" \
  -d '{"model":"gpt-5","input":"who are you"}'
```

Expected: 响应 `model == "gpt-5"` 但内容来自 B。

- [ ] **Step 5: 协议不一致强制回退**

A = OpenAI, B = Anthropic。前端应不允许选 B（验证过滤）；手工改 DB setting 让它指向 B，再发 OpenAI 请求。

Expected: 日志出现 `protocol family mismatch`，请求走源渠道 A 正常响应。

- [ ] **Step 6: 目标渠道禁用回退**

把 B 的 status 设为 disabled，再请求。Expected: 回退到 A 并记录 warn。

- [ ] **Step 7: 非身份问题不拦截**

```bash
curl ... -d '{"model":"gpt-4o","messages":[{"role":"user","content":"1+1=几"}]}'
```

Expected: 响应走 A（日志里没有 intent intercept 行）。

- [ ] **Step 8: 关闭开关**

setting.intent_intercept.enabled=false，再发身份问题，Expected: 走 A。

---

## 里程碑汇总 & 最终提交

全部 Task 通过后：

- [ ] **Step 1: 综合构建与测试**

```bash
go build ./... && go test ./... -count=1
cd web/default && bun run typecheck && bun run lint
cd web/classic && bun run lint 2>&1 | head -40   # 若有 lint
```

- [ ] **Step 2: 整体提交（如果前面 commit 都已到位，这里只需最终 push）**

```bash
git log --oneline | head -20
git push -u origin <branch-name>
```

（push 前确认当前不是 main 分支；按 git_safety 建议仅推 feature 分支。）

- [ ] **Step 3: 创建 PR（可选）**

```bash
gh pr create --title "feat(intent-intercept): 多协议扩展 + 双前端接入" \
  --body "$(cat docs/superpowers/specs/2026-05-13-intent-intercept-multi-protocol-design.md | head -60)"
```

---

## 风险与注意事项

1. **ResolveIntentProtocolFamily 映射表是白名单**：未列出的 ChannelType 无法作为拦截目标——这是故意的，避免误判。将来新增 ChannelType 时需同步更新 `service/intent_intercept.go` 的 map、`web/default/src/features/channels/constants.ts` 和 `web/classic/.../EditChannelModal.jsx` 共三处（保持一致）。
2. **Gemini 无响应伪装**：这是协议本身限制，不是 bug。
3. **Claude stream 伪装**：如果 `HandleClaudeResponseData` 的 stream 分支并非通过同函数流转，plan 实施时需在 `ClaudeStreamHandler` 内的 SSE scanner 回调里补伪装。
4. **Recover 兜底**：拦截器 panic 后不应影响后续请求处理，`defer recover` 必须保留。
5. **Responses 响应字段**：`OpenAIResponsesResponse.Model` 字段名以实际 dto 定义为准；`ResponsesStreamResponse.Response.Model` 同理。

## 完成标准

- 四协议都可配置并生效，跨协议一律回退
- 响应模型名伪装在 OpenAI / Claude / Responses 三协议生效（Gemini 不需要）
- classic + default 两前端均能配置
- 所有新增单测通过；现有测试无回归
- `go build ./...` 与 `bun run typecheck` 均零错误

