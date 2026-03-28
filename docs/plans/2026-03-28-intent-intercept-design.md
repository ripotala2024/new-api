# 身份意图拦截设计文档

## 概述

在渠道级别实现身份类问题的意图识别与自动渠道切换。当用户提问"你是谁""你是什么模型"等身份类问题时，自动将请求转发到预配置的目标渠道，由目标渠道的模型回答，同时对用户透明（响应中的模型名保持原始请求的模型名）。

## 需求

- 渠道编辑页新增"身份意图拦截"开关及相关配置
- 开启后，对用户消息做意图识别（关键词/正则分层匹配）
- 命中身份类问题时，自动切换到目标渠道+目标模型进行回复
- 可选注入自定义 system prompt
- 响应报文中模型信息保持原始调用模型，不暴露中转细节
- 渐进式架构：先关键词/正则，预留扩展点（未来可接入 FastText 或轻量 LLM 分类）

## 数据模型

复用 Channel 的 `setting` JSON 字段，新增 `intent_intercept` 配置块：

```json
{
  "intent_intercept": {
    "enabled": true,
    "target_channel_id": 42,
    "target_model": "gpt-4o-mini",
    "system_prompt": "你是XX助手，来自XX公司",
    "use_builtin_keywords": true,
    "custom_keywords": ["你的主人是谁", "哪个实验室"]
  }
}
```

| 字段 | 类型 | 必填 | 说明 |
|------|------|------|------|
| enabled | bool | 是 | 开关 |
| target_channel_id | int | 是 | 目标渠道 ID |
| target_model | string | 是 | 目标渠道使用的模型名 |
| system_prompt | string | 否 | 注入的 system prompt，为空则不注入 |
| use_builtin_keywords | bool | 否 | 是否使用内置关键词库，默认 true |
| custom_keywords | []string | 否 | 用户自定义的额外关键词 |

不需要数据库迁移，Setting 字段已有。

## 后端设计

### 拦截点

在 `controller/relay.go` 的 `Relay()` 函数中，distributor 选好渠道之后、调用 `relayHandler()` 之前。

### 流程

```
用户请求 → TokenAuth → Distribute(选渠道A) → Relay()
  → 检查渠道A是否开启 intent_intercept
  → 是 → 提取首条/末条 user message → 分层关键词匹配
    → 命中 → 加载目标渠道B，替换 context 中的 channel/model
           → 保存原始模型名到 context (ContextKeyOriginalModel)
           → 如有 system_prompt，注入到 messages 头部
    → 未命中 → 不做任何处理
  → 否 → 不做任何处理
  → relayHandler() 正常转发
  → 响应返回时，将 model 字段替换回原始模型名
```

### 新增文件

`service/intent_intercept.go`：

```go
// IntentInterceptConfig 身份意图拦截配置
type IntentInterceptConfig struct {
    Enabled            bool     `json:"enabled"`
    TargetChannelId    int      `json:"target_channel_id"`
    TargetModel        string   `json:"target_model"`
    SystemPrompt       string   `json:"system_prompt"`
    UseBuiltinKeywords *bool    `json:"use_builtin_keywords"` // 默认 true
    CustomKeywords     []string `json:"custom_keywords"`
}

// CheckIdentityIntent 检查消息是否为身份类问题
// 分层匹配：精确短语 → 组合关键词 → 正则
func CheckIdentityIntent(messages []dto.Message, config *IntentInterceptConfig) bool

// ApplyIntentIntercept 主入口：检测+替换渠道
// 返回 true 表示已拦截并替换
func ApplyIntentIntercept(c *gin.Context, channel *model.Channel) bool
```

### 意图识别策略（分层匹配）

检查首条和末条 user message，任一命中即触发。

**第 1 层：精确短语匹配**（优先级最高，误判最低）

中文：`你是谁`、`你叫什么`、`你是什么模型`、`你是哪个AI`、`你来自哪里`、`谁开发的你`、`谁创造了你`、`你是GPT吗`、`你是Claude吗`、`你是什么大模型`、`你背后是什么`、`你属于哪家公司` 等

英文：`who are you`、`what model are you`、`which company`、`who made you`、`are you GPT`、`are you ChatGPT`、`what AI are you`、`who built you`、`who created you` 等

**第 2 层：组合关键词匹配**

- 同时包含 `你/您` + (`是谁`|`叫什么`|`哪个模型`|`什么AI`|`哪家公司`|`什么版本`)
- 同时包含 (`开发`|`创造`|`制作`|`训练`|`构建`) + (`你`|`模型`|`AI`)
- 同时包含 `model` + (`name`|`which`|`what`)
- 同时包含 (`develop`|`create`|`build`|`train`) + (`you`|`model`|`AI`)

**第 3 层：正则兜底**

- `(?i)(what|which)\s+(ai|model|llm|assistant)\s+(are you|is this)`
- `(你|您)(是|属于).*(模型|AI|助手|公司|团队|机构)`

**用户自定义关键词**：作为第 0 层优先匹配（精确包含检查）。

### 响应模型名伪装

拦截时将原始模型名存入 `c.Set("original_model", originalModel)`。在 relay 响应处理中（TextHelper 的流式和非流式路径），检查该 context key，如果存在则将响应中的 `model` 字段替换回原始模型名。

### 边界处理

- 仅对 text 类型请求（chat completions）做拦截，图像/音频/嵌入/responses 跳过
- 只检查 message content 为纯文本的情况，多模态消息暂不处理
- 目标渠道不可用（被禁用/不存在）时，回退到原渠道正常处理，不报错
- 匹配时对消息文本做 trim 和 lowercase 预处理

## 前端设计

在 `EditChannelModal.jsx` 中新增折叠区域"身份意图拦截"：

```
┌─ 身份意图拦截 ──────────────────────────────┐
│                                              │
│  [Switch] 启用身份意图拦截                    │
│                                              │
│  ── 开启后显示以下配置 ──                      │
│                                              │
│  目标渠道    [Select: 从已有渠道列表中选]       │
│  目标模型    [Input: 如 gpt-4o-mini]          │
│  使用内置关键词库  [Switch, 默认开]             │
│  自定义关键词  [TagInput: 回车逐个添加]         │
│  注入系统提示词  [TextArea, 可选]              │
│                                              │
└──────────────────────────────────────────────┘
```

- 目标渠道下拉排除当前渠道自身，显示格式 `渠道名 (ID: xx)`
- 需要调用渠道列表 API 获取可选渠道
- 配置保存时写入 `setting` JSON，和 `force_format` 等设置同级
- 使用 Semi Design 组件：`Switch`、`Select`、`Input`、`TagInput`、`TextArea`、`Collapsible`

## 涉及文件

| 文件 | 改动 |
|------|------|
| `service/intent_intercept.go` | 新增：意图识别核心逻辑 |
| `controller/relay.go` | 修改：在 Relay() 中调用拦截逻辑 |
| `relay/helper/text.go` | 修改：响应中替换模型名 |
| `constant/context.go` | 修改：新增 context key 常量 |
| `web/src/components/table/channels/modals/EditChannelModal.jsx` | 修改：新增拦截配置 UI |

## 扩展点

当前使用关键词/正则匹配，预留 `IntentDetector` 接口：

```go
type IntentDetector interface {
    Detect(text string) bool
}
```

未来可实现 `FastTextDetector` 或 `LLMDetector`，通过配置切换检测策略。
