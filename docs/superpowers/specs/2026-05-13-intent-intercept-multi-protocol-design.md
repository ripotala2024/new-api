# 身份意图拦截 · 多协议扩展设计文档

> 状态：Draft → 待 writing-plans 消费
> 日期：2026-05-13
> 前置：`docs/plans/done/2026-03-28-intent-intercept-design.md`（OpenAI 单协议首版，已上线 classic 前端）

## 背景

身份意图拦截（Intent Intercept）首版已落地：当客户端以 OpenAI chat completions 协议发起请求并命中身份类问题（如"你是谁"）时，网关把请求转发到运营者预配置的目标渠道与模型回答，响应中 `model` 字段被伪装回原始模型名，对客户端透明。

现存限制：

1. 仅对 `types.RelayFormatOpenAI` 生效，Claude / Gemini / OpenAI Responses 协议的请求不会被拦截
2. 响应模型名伪装只在 `relay/channel/openai/relay-openai.go` 里写了
3. 主力前端 `web/default` 未接入该配置 UI，只有 `web/classic` 旧前端可配置

## 目标

- 身份意图拦截覆盖 Chat 三协议（OpenAI / Claude / Gemini）+ OpenAI Responses 共四种 RelayFormat
- 目标渠道与源渠道必须同一协议大类（强约束），配置阶段前端过滤、后端运行时兜底
- 响应模型名伪装扩展到 Claude / Gemini / Responses 三个 channel 的响应 handler
- 主力前端 `web/default` 与旧前端 `web/classic` UI 对齐，均能配置
- 复用现有 `SystemPromptOverride` 机制，无需新增 system prompt 注入路径

非目标：

- 跨协议自动转换（明确排除：客户端 Claude 协议进来不会被切到 OpenAI 目标渠道）
- 多模态消息的非文本部分（图/音/视频/文件/tool 结果）不参与意图检测
- 拦截命中后的二次回退（target 失败不尝试其它候选）
- 拦截逻辑不引入可插拔的 detector 框架（保留 `service/intent_intercept.go` 现有分层匹配）

## 架构总览

### 触发入口

`controller/relay.go:Relay()` 中 `GetAndValidateRequest` 之后、`GenRelayInfo` 之前扩展：

```
Relay(c, relayFormat)
  ├─ request, _ := GetAndValidateRequest(c, relayFormat)
  ├─ if isInterceptableRelayFormat(relayFormat):
  │     input, ok := request.(dto.IntentInput)
  │     if ok:
  │         channelSetting := GetChannelSetting(c)
  │         originalModel  := GetOriginalModel(c)
  │         applyIntentIntercept(c, channelSetting,
  │                              input.ExtractUserTexts(),
  │                              originalModel, relayFormat)
  ├─ GenRelayInfo → relayHandler
  └─ 各协议响应 handler：读 ContextKeyPreInterceptModel 重写响应 model 字段
```

### 协议大类归一

新增工具函数 `service.ResolveIntentProtocolFamily(channelType int) types.RelayFormat`，把 `ChannelType` 归类到四个 `RelayFormat` 之一：

| 协议大类 | 包含的 ChannelType |
|----------|-------------------|
| `openai` | OpenAI / Azure / DeepSeek / Moonshot / Groq / 其它 OpenAI 兼容 |
| `claude` | Anthropic / AWS Bedrock Claude / Vertex Claude |
| `gemini` | Google Gemini / Vertex Gemini |
| `openai_responses` | Codex / 原生 Responses 渠道 |

实现采用集中式 `map[int]types.RelayFormat` 静态表，未知类型返回空串。映射表集中写在 `service/intent_intercept.go`，未来新增渠道类型时只加一行。

---

## 核心决策

| 决策项 | 方案 |
|--------|------|
| Q1 拦截范围 | Chat 三协议 + OpenAI Responses |
| Q2 跨协议策略 | 强制同协议（A） |
| Q3 目标渠道下拉 | 前端按协议大类过滤 + 后端兜底校验（A） |
| Q4 协议大类划分依据 | 按 RelayFormat（A） |
| Q5 消息提取 | 统一 IntentInput interface（B） |
| Q6 响应模型名伪装 | 各 handler 分散写（A） |
| Q7 SystemPrompt 注入 | 复用现有 SystemPromptOverride 机制（A，已跨协议支持） |
| Q8 多模态 | 只取文本 part（A） |
| Q9 前端覆盖 | classic + default 双端都做（B） |

---

## 后端设计

### 1. IntentInput 接口（新增）

位置：`dto/intent_input.go`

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
```

### 2. 四个实现

| 实现方 | 文件 | 核心逻辑 |
|--------|------|----------|
| `*GeneralOpenAIRequest` | `dto/openai_request.go` | 遍历 `Messages`，`Role == "user"` 时用 `StringContent()` 抽文本 |
| `*ClaudeRequest` | `dto/claude.go` | 遍历 `Messages`，`Role == "user"` 时：`Content` 是 string 直接取；是 ContentBlock 数组则遍历 `Type == "text"` 的 block 拼接 |
| `*GeminiChatRequest` | `dto/gemini.go` | 遍历 `Contents`，`Role == "user"` 时合并所有 `Parts[].Text` |
| `*OpenAIResponsesRequest` | `dto/openai_request.go` 或同包位置 | 遍历 `Input`，user 类型 item 抽取 text（实际字段路径 plan 阶段精确确认） |

**抽取工具函数**（`dto/intent_input.go` 内部）：

```go
func pickFirstAndLast(all []string) []string {
    if len(all) == 0 { return nil }
    if len(all) == 1 { return all }
    first, last := all[0], all[len(all)-1]
    if first == last { return []string{first} }
    return []string{first, last}
}
```

所有实现先把每条 user 消息抽出 trim 过的纯文本存到 `[]string`，最后调 `pickFirstAndLast`。

### 3. 拦截器 applyIntentIntercept 改造

位置：`controller/relay.go`

**签名变更：**

```go
// 原
func applyIntentIntercept(c *gin.Context, channelSetting dto.ChannelSettings,
    messages []dto.Message, originalModel string)

// 新
func applyIntentIntercept(c *gin.Context, channelSetting dto.ChannelSettings,
    userTexts []string, originalModel string, sourceFormat types.RelayFormat)
```

**执行顺序：**

```
1. 快速退出
   if config == nil || !config.Enabled: return
   if config.TargetChannelId <= 0 || config.TargetModel == "": return
   if len(userTexts) == 0: return

2. 身份匹配
   for text := range userTexts:
       if service.CheckIdentityIntent(text, config): matched = true; break
   if !matched: return

3. 加载目标渠道
   targetChannel, err := model.GetChannelById(config.TargetChannelId, true)
   if err != nil || targetChannel == nil:
       logger.LogWarn("target channel not found"); return
   if targetChannel.Status != ChannelStatusEnabled:
       logger.LogWarn("target channel disabled"); return

4. 协议大类一致性校验（新增）
   targetFamily := service.ResolveIntentProtocolFamily(targetChannel.Type)
   if targetFamily != sourceFormat:
       logger.LogWarn("protocol family mismatch: source=%s target=%s"); return

5. 写拦截上下文
   common.SetContextKey(c, constant.ContextKeyPreInterceptModel, originalModel)
   common.SetContextKey(c, constant.ContextKeyIntentIntercepted, true)

6. 切渠道
   if err := middleware.SetupContextForSelectedChannel(c, targetChannel, config.TargetModel); err != nil:
       logger.LogWarn(...); return

7. 注入 SystemPrompt（复用机制）
   if config.SystemPrompt != "":
       targetSetting := targetChannel.GetSetting()
       targetSetting.SystemPrompt = config.SystemPrompt
       targetSetting.SystemPromptOverride = true
       common.SetContextKey(c, constant.ContextKeyChannelSetting, targetSetting)
       common.SetContextKey(c, constant.ContextKeySystemPromptOverride, true)

8. logger.LogInfo("intent intercept: source_format=%s target_channel=%d target_model=%s")
```

**防御性兜底：**

```go
defer func() {
    if r := recover(); r != nil {
        logger.LogError(c, fmt.Sprintf("intent intercept panic: %v", r))
    }
}()
```

保障 DTO ExtractUserTexts 或下游调用若出现未预期 panic 不会打挂主流程。

### 4. 协议判定工具

位置：`service/intent_intercept.go`

```go
// ResolveIntentProtocolFamily 返回 channelType 对应的身份拦截协议大类。
// 未识别的 channelType 返回空串（触发上游校验失败）。
func ResolveIntentProtocolFamily(channelType int) types.RelayFormat

// isInterceptableRelayFormat 判断该 relayFormat 是否在拦截支持范围内。
func isInterceptableRelayFormat(f types.RelayFormat) bool
```

两函数配套单测。

### 5. 响应模型名伪装（四处 handler）

统一模式：

```go
if pre := common.GetContextKeyString(c, constant.ContextKeyPreInterceptModel); pre != "" {
    resp.Model = pre  // 字段名按协议调整
}
```

四处落点：

| 协议 | 位置 | 字段 |
|------|------|------|
| OpenAI | `relay/channel/openai/relay-openai.go`（已完成） | `simpleResponse.Model` + stream `model` |
| Claude | `relay/channel/claude/` response handler（stream + 非 stream） | `ClaudeResponse.Model` + stream `message_start` 事件的 `message.model` |
| Gemini | `relay/channel/gemini/` response handler | 非 stream `ModelVersion`；stream 每个 chunk 的 `modelVersion` |
| Responses | `relay/channel/codex/` 或 Responses 专用 handler | `Response.Model`；stream `response.created` / `response.completed` 事件里的 `response.model` |

具体方法名 plan 阶段精确定位。Claude / Gemini 的 stream 事件结构复杂，实现时在 SSE chunk 解析层做 JSON rewrite。

### 6. 可观测性

**新增日志：**

- 命中成功：`LogInfo("intent intercept: source_format=%s target_channel=%d target_model=%s")`
- 各类回退：`LogWarn("intent intercept fallback: %s")`

**Context 键：**

- `ContextKeyIntentIntercepted`（已有）= true
- `ContextKeyPreInterceptModel`（已有）= 原始模型名
- 可选新增 `ContextKeyIntentInterceptedTargetChannelId`（账单/日志定位用）

---

## 前端设计

### API 支撑

后端暴露 `GET /api/channel/intent_intercept/candidates?source_channel_id={id}`：

- 返回协议大类与源渠道相同、且处于启用状态的其它渠道
- 每项：`{ id, name, type, models: []string }`
- 复用 `ResolveIntentProtocolFamily` 做服务端过滤

Plan 阶段若发现已有 `/api/channel/` 列表接口能满足，前端直接拉全量再按 type 过滤，跳过新接口。

### classic 前端（web/classic）

文件：`web/classic/src/components/table/channels/modals/EditChannelModal.jsx`

已有完整 UI，仅需：

1. "目标渠道" Select 候选列表：按当前编辑渠道的协议大类过滤
2. 新增协议提示文案："仅支持切换到 {大类} 协议的渠道"
3. 若用户通过 API 提交了跨协议的配置，前端加入一次运行时兜底校验，避免保存成功但运行时回退

### default 前端（web/default，主力）

完全新增。涉及文件：

| 文件 | 改动 |
|------|------|
| `web/default/src/features/channels/types.ts` | 新增 `IntentInterceptConfig` 类型定义 |
| `web/default/src/features/channels/constants.ts` | 必要时定义协议大类枚举 |
| `web/default/src/features/channels/lib/channel-form.ts` | form schema 扩 intent_intercept 字段；默认值；读取 channel.setting 时反序列化；保存时序列化 |
| `web/default/src/features/channels/components/drawers/channel-mutate-drawer.tsx` | 新增"身份意图拦截"折叠区块 |
| `web/default/src/features/channels/api.ts`（或 lib/api.ts） | 候选渠道接口封装 |
| `web/default/src/i18n/locales/en.json` | 新增英文基准文案（key 即英文原文） |
| `web/default/src/i18n/locales/{zh,fr,ru,ja,vi}.json` | 同步翻译 |

**UI 结构：**

```
┌─ 身份意图拦截 ──────────────────────────────┐
│ [Switch] 启用身份意图拦截                      │
│                                              │
│ ─ 开启后展开 ─                                 │
│ 目标渠道  [Select 按协议大类过滤]               │
│ 目标模型  [Input]                             │
│ 使用内置关键词库  [Switch，默认开]              │
│ 自定义关键词  [TagInput / Chip 列表]            │
│ 注入系统提示词  [Textarea]                     │
│                                              │
│ 提示：仅支持切换到 {当前协议大类} 的渠道         │
└──────────────────────────────────────────────┘
```

Base UI 组件：`Switch / Select / Input / Textarea`；TagInput 若 Base UI 无现成组件，用现有 chip 模式（可参考 channels/constants.ts 同类字段实现）。

**表单校验：**

- `enabled=true` 时 `target_channel_id` + `target_model` 必填
- target channel 不能是自身 id
- target channel 协议大类等于当前编辑渠道协议大类（候选列表已保证，兜底再查一次）

**保存格式：**

```json
{
  "setting": {
    "intent_intercept": {
      "enabled": true,
      "target_channel_id": 42,
      "target_model": "gpt-4o-mini",
      "system_prompt": "…",
      "use_builtin_keywords": true,
      "custom_keywords": ["…"]
    }
  }
}
```

与后端 `dto.ChannelSettings.IntentIntercept` 对齐。

---

## 错误处理与边界

| 场景 | 处理 | 日志 |
|------|------|------|
| request 不实现 IntentInput | 直接 return | 不记 |
| userTexts 为空 | return | 不记 |
| 未命中身份意图 | return | 不记（高频路径） |
| 配置不完整 | return | LogWarn 一次 |
| 目标渠道不存在/禁用 | return | LogWarn |
| 协议大类不一致 | return | LogWarn |
| SetupContextForSelectedChannel 失败 | return | LogWarn |
| 任何 panic | recover + LogError | LogError |

**共同原则：拦截永远不能阻塞主请求流，失败一律回退源渠道。**

---

## 测试策略

### 单元测试

```
service/intent_intercept_test.go（扩展）
  ├─ CheckIdentityIntent（已有，保留）
  ├─ ResolveIntentProtocolFamily [新]
  │    openai/claude/gemini/responses 大类、未知类型
  └─ isInterceptableRelayFormat [新]

dto/intent_input_openai_test.go  [新]
dto/intent_input_claude_test.go  [新]
dto/intent_input_gemini_test.go  [新]
dto/intent_input_responses_test.go  [新]
  ├─ 纯文本 user 消息
  ├─ 多模态消息（图+文混合 → 只取文本）
  ├─ 多轮 user/assistant 交替（首末条正确）
  ├─ 首末同一条（去重）
  └─ 全非文本 → 空列表
```

### 集成测试

```
controller/relay_intercept_test.go [新]
  ├─ 未启用 → 不拦截
  ├─ 启用但未命中 → 不拦截
  ├─ 命中 + 协议一致 + 渠道可用 → 切换成功（断言 Context 正确）
  ├─ 命中 + 协议不一致 → 回退原渠道
  ├─ 命中 + 目标渠道禁用 → 回退
  ├─ 命中 + 目标渠道不存在 → 回退
  └─ 命中 + SystemPrompt 非空 → SystemPromptOverride 被设置
```

### 响应伪装测试

每协议一个轻量测试（mock response body + 预设 `ContextKeyPreInterceptModel` 的 gin.Context）：

- `relay/channel/claude/relay-claude_test.go`（或等价）
- `relay/channel/gemini/*_test.go`
- `relay/channel/codex/*_test.go` 或 Responses 专用 handler 测试

### 手动验收

1. 源渠道 A（OpenAI）+ 目标渠道 B（OpenAI），curl 发 `你是谁` → 走 B，响应 model 字段显示 A 的模型名
2. 源渠道 A（Claude）+ 目标渠道 B（Claude）→ 同上
3. 源渠道 A（Gemini）+ 目标渠道 B（Gemini）→ 同上
4. 源渠道 A（Responses）+ 目标渠道 B（Responses）→ 同上
5. 源 Claude 指向 OpenAI 目标：前端无法选；强行 API 保存后运行时回退源渠道
6. 目标渠道禁用 → 回退源渠道
7. 普通问题（"1+1=几"）不被拦截
8. 关闭开关 → 全部请求走源渠道

---

## 兼容性

- 原 `service.ExtractUserMessages([]dto.Message)` 只有一个调用点（controller/relay.go），迁到 `GeneralOpenAIRequest.ExtractUserTexts` 的内部实现；公共函数可删除或保留
- 原 `applyIntentIntercept` 签名变更，只有一个调用点，无外部依赖
- 原 OpenAI 响应伪装已生效，不动
- 原 classic 前端 UI 保留，仅改目标渠道过滤

---

## 涉及文件清单

### 后端

| 文件 | 改动 |
|------|------|
| `dto/intent_input.go` | 新增 IntentInput 接口 + pickFirstAndLast 工具 |
| `dto/openai_request.go` | `*GeneralOpenAIRequest` 实现 IntentInput；（新）`*OpenAIResponsesRequest` 实现 IntentInput |
| `dto/claude.go` | `*ClaudeRequest` 实现 IntentInput |
| `dto/gemini.go` | `*GeminiChatRequest` 实现 IntentInput |
| `service/intent_intercept.go` | 新增 ResolveIntentProtocolFamily / isInterceptableRelayFormat；保留 CheckIdentityIntent；删除 ExtractUserMessages（或迁为私有） |
| `controller/relay.go` | Relay() 拦截分支扩到四协议；applyIntentIntercept 签名变更 + 协议校验 + recover |
| `relay/channel/claude/*` | 响应 handler 补模型名伪装（stream + 非 stream） |
| `relay/channel/gemini/*` | 响应 handler 补模型名伪装 |
| `relay/channel/codex/*` 或 Responses handler | 响应 handler 补模型名伪装 |
| `controller/channel.go`（可选） | 新增候选渠道接口 |
| `router/api-router.go`（可选） | 注册候选渠道接口 |

### 前端 classic

| 文件 | 改动 |
|------|------|
| `web/classic/src/components/table/channels/modals/EditChannelModal.jsx` | 目标渠道下拉按协议大类过滤；提示文案 |

### 前端 default

| 文件 | 改动 |
|------|------|
| `web/default/src/features/channels/types.ts` | 新增类型 |
| `web/default/src/features/channels/constants.ts` | 协议大类枚举（必要时） |
| `web/default/src/features/channels/lib/channel-form.ts` | 表单字段扩展 |
| `web/default/src/features/channels/components/drawers/channel-mutate-drawer.tsx` | 新增拦截区块 UI |
| `web/default/src/features/channels/api.ts`（或同级 lib/api.ts） | 候选渠道接口调用 |
| `web/default/src/i18n/locales/en.json` | 新增文案 |
| `web/default/src/i18n/locales/{zh,fr,ru,ja,vi}.json` | 翻译同步（可跑 `bun run i18n:sync`） |

### 测试

| 文件 | 用途 |
|------|------|
| `dto/intent_input_openai_test.go` | |
| `dto/intent_input_claude_test.go` | |
| `dto/intent_input_gemini_test.go` | |
| `dto/intent_input_responses_test.go` | |
| `service/intent_intercept_test.go`（扩展） | ResolveIntentProtocolFamily / isInterceptableRelayFormat |
| `controller/relay_intercept_test.go` | applyIntentIntercept 集成测试 |
| `relay/channel/claude/*_test.go` | 响应伪装 |
| `relay/channel/gemini/*_test.go` | 响应伪装 |
| `relay/channel/codex/*_test.go` | 响应伪装 |

---

## 里程碑（writing-plans 消费时再细化）

1. DTO 层：IntentInput 接口 + 四个实现 + 单测
2. service 层：ResolveIntentProtocolFamily + isInterceptableRelayFormat + 单测
3. controller 层：applyIntentIntercept 签名重构 + 协议校验 + 四协议入口接入
4. 响应伪装：Claude / Gemini / Responses handler 三处落点
5. 候选渠道接口（若需新增）
6. classic 前端目标渠道过滤
7. default 前端完整接入 + i18n
8. 端到端手工验证
