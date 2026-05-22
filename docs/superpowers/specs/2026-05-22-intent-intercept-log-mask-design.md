# 身份识别拦截 — 消费日志展示口径修复设计

- 日期：2026-05-22
- 范围：身份意图拦截转发后，消费日志展示信息的展示口径
- 关联：
  - `docs/plans/done/2026-03-28-intent-intercept-design.md`
  - `docs/superpowers/specs/2026-05-13-intent-intercept-multi-protocol-design.md`
  - `docs/superpowers/specs/2026-05-14-intent-intercept-enhance-design.md`

---

## 背景

管理员可在渠道上启用「身份识别拦截」功能：当检测到用户向模型询问身份（"你是谁"、"who are you"、…）时，请求会被路由到管理员配置的目标渠道与目标模型，由该目标模型回答身份。

当前问题：拦截命中后，消费日志列表里展示的是**拦截后的目标模型与渠道**，而不是用户实际请求的原始模型。如截图，用户调用 `claude-opus-4-6` 时被拦截转发到 `claude-haiku-4-5-20251001`（渠道 103），日志列里显示的"模型"列即为 haiku，且详情区暴露了 haiku 的专属倍率与单价。这会：

1. 误导用户：日志里看到 haiku，但用户从未直接调用过它；
2. 暴露后台拦截链路：让用户看到内部转发的真实上游模型与价格；
3. 让基于日志的统计分析（按模型聚合）失真。

## 范围与目标

### 必做

- 拦截命中后，消费日志的「模型」列展示**用户原始请求的模型名**（如 `claude-opus-4-6`）。
- 日志详情区的所有面向用户的价格信息（模型倍率、补全倍率、模型价格、缓存倍率、音频倍率等）展示**原始模型对应的价格**，不暴露目标模型（haiku）的任何价格、倍率、表达式。
- 计费逻辑保持不变：实际扣除的 quota、实际消耗的 token 数仍按目标模型（haiku）真实成本结算。
- 渠道列保留为实际承接转发的渠道（例如 103），不动。
- 分组列保持为用户当次请求所使用的分组（已正确，不需改）。

### 不做

- 不在消费日志中保留任何「这条记录被身份拦截过」的痕迹（前端、Other JSON、详情区均不展示）。审计需求由现有的服务端 SysLog 日志（`logger.LogInfo` "intent intercept: ..." 行）覆盖。
- 不修改 `applyIntentIntercept` 的渠道切换、key 选择、上游请求构造等核心链路。
- 不修改老历史数据。本变更仅影响新写入的日志条目。
- 不调整前端列定义、不动 i18n、不动 CSV 导出列。

### 关键设计取舍

- 计费按目标模型（真实上游成本）扣 quota，而非按原始模型——管理员的拦截是受信操作，扣实际成本是正确语义；展示给用户的"价格×token"与扣的 quota 之间会出现表面上对不上的情况，但这是用户视角下的"零费用拦截"良性偏差，可接受。

## 整体方案

新增 helper：

```go
// service/intent_log_mask.go
package service

func MaskInterceptedLogParams(c *gin.Context, params *model.RecordConsumeLogParams)
```

在 `model.RecordConsumeLog` 的所有调用点之前调用本 helper。

行为：

```
preModel := common.GetContextKeyString(c, constant.ContextKeyPreInterceptModel)
若 preModel 为空 → 直接返回（非拦截路径零开销）
否则：
  params.ModelName       = applyDisplayNormalize(preModel)         // 折叠 gizmo 等
  // 重写 Other 中所有面向用户展示的价格相关字段为 preModel 对应的值
  params.Other["model_ratio"]              = ratio_setting.GetModelRatio(preModel)
  params.Other["completion_ratio"]         = ratio_setting.GetCompletionRatio(preModel)
  params.Other["model_price"], usePrice    = ratio_setting.GetModelPrice(preModel, false)
  params.Other["cache_ratio"]              = ratio_setting.GetCacheRatio(preModel)         // 若已存在
  params.Other["cache_creation_ratio"]     = …                                              // 若已存在
  params.Other["cache_creation_ratio_5m"]  = …
  params.Other["cache_creation_ratio_1h"]  = …
  params.Other["audio_ratio"]              = ratio_setting.GetAudioRatio(preModel)         // 若已存在
  params.Other["audio_completion_ratio"]   = ratio_setting.GetAudioCompletionRatio(preModel) // 若已存在
  params.Other["group_ratio"]              不动
  params.Other["group_special_ratio"]      不动
  // 删除可能暴露目标模型表达式 / 单价的字段
  delete(params.Other, "tiered_billing_*")               // 拦截路径不展示分层计费
  delete(params.Other, "web_search_price"…)              // 仅当价格来自 haiku 时；保守起见拦截路径全部清掉
```

> 注：实际字段名清单按 `service/text_quota.go` `service/quota.go` 中已写入 Other 的所有 key 全量盘点；详见"任务清单"小节。

## 调用点改造

在以下 5 处 `RecordConsumeLog` 调用前各加一行：

```go
service.MaskInterceptedLogParams(ctx, &params)
model.RecordConsumeLog(ctx, userId, params)
```

| # | 文件 | 行号 | 函数 |
|---|------|------|------|
| 1 | `service/quota.go` | 248 | `PostWssConsumeQuota` |
| 2 | `service/quota.go` | 372 | `PostAudioConsumeQuota` |
| 3 | `service/text_quota.go` | 466 | `recordTextConsumeLog`（文本主路径） |
| 4 | `service/task_billing.go` | 53 | task 类计费 |
| 5 | `relay/mjproxy_handler.go` | 235 / 541 | MJ 代理 |

#1、#2、#4、#5 在当前拦截范围（仅文本聊天补全，见 `applyIntentIntercept`）下不会触发 PreInterceptModel 非空，但 helper 内部已有空值短路；统一加上是为了将来扩展拦截到其他协议时不留遗漏。

## 关键不变量

1. 调用 helper 后，`params.ChannelId` 不变 — 仍是承接转发的目标渠道（103）。
2. `params.PromptTokens`、`params.CompletionTokens`、`params.Quota` 不变 — 反映真实上游消耗。
3. `params.Group`（UsingGroup）不变 — 用户当次请求分组。
4. `params.Content` 文本不动 — 含异常状态描述（如「可能是上游超时」）。
5. helper 仅在 `PreInterceptModel != ""` 时生效；其余路径完全不进入分支。

## Other 字段全量盘点

需要重写为原始模型价格的字段（来自 `service.GenerateTextOtherInfo`/`GenerateWssOtherInfo`/`GenerateAudioOtherInfo` 与 `service/text_quota.go` 中后续 patch）：

- `model_ratio`
- `completion_ratio`
- `model_price`
- `cache_ratio`
- `cache_creation_ratio` / `cache_creation_ratio_5m` / `cache_creation_ratio_1h`
- `audio_ratio`
- `audio_completion_ratio`
- `audio_input_price`
- `claude_web_search_price`
- `web_search_price`
- `file_search_price`
- `image_generation_call_price`

需要直接删除（不该出现在拦截展示里）的字段：

- 所有 `tiered_billing_*`
- 所有 `web_search_*` / `file_search_*` / `image_generation_call*`（这些都来源于 haiku 调用产生的工具计费，原始模型未实际发生）
- `audio_input_seperate_price` 及 `audio_input_token_count` / `audio_input_price`（同上，原始模型未发生此次 audio 调用）

不动的字段：

- `group_ratio`、`group_special_ratio`
- `cache_creation_tokens` / `cache_creation_tokens_5m` / `cache_creation_tokens_1h` / `cache_write_tokens`（token 数量是真实计量）
- `input_tokens_total`
- `system_prompt_overridden`（如有）

## 数据流

```
relay 入口
  └─ applyIntentIntercept 命中
       ├─ context: PreInterceptModel = 用户原始模型
       └─ context: 切到目标渠道 / 目标模型
           ↓
   上游请求 → haiku 返回（已由 relay-claude/relay-openai 在响应体里做模型名 mask）
           ↓
   PostConsumeQuota / recordTextConsumeLog 等
       └─ params := …                            // 此刻 params.ModelName = haiku
       └─ MaskInterceptedLogParams(c, &params)   // ← 新增
            ├─ params.ModelName  := preModel
            └─ params.Other      := 重写为 preModel 价格视图
       └─ model.RecordConsumeLog(c, userId, params)
            └─ 写库 + LogQuotaData(model = preModel)
```

## 测试

### 单元测试 `service/intent_log_mask_test.go`

- `TestMask_NoPreInterceptModel_NoChange`：context 无 PreInterceptModel，params 完全不变。
- `TestMask_RewriteModelName`：context 有 PreInterceptModel，params.ModelName 被改回原始模型。
- `TestMask_RewriteOtherPriceFields_RatioMode`：Other 含 model_ratio/completion_ratio，重写为原始模型对应倍率。
- `TestMask_RewriteOtherPriceFields_PriceMode`：Other 走 model_price 模式，重写为原始模型 ModelPrice。
- `TestMask_DeletesTieredBillingFields`：Other 含 tiered_billing_*，重写后被删除。
- `TestMask_DeletesToolPriceFields`：Other 含 web_search_price 等，重写后被删除。
- `TestMask_PreservesUsageCounts`：PromptTokens/CompletionTokens/Quota/ChannelId/Group 不变。
- `TestMask_GizmoFolding`：原始模型为 `gpt-4-gizmo-foo`，重写后折叠为 `gpt-4-gizmo-*`。

### 集成测试 `controller/relay_intercept_test.go`（追加）

- 模拟拦截命中走完一次 PostConsumeQuota，断言 `LogConsumed` 收到的 `ModelName == 用户原始模型`，且 Other 不含 haiku 价格 / tiered 字段。

### 手动验证步骤

1. 现有截图复现：用户 `claude-opus-4-6`，被拦截到 `claude-haiku-4-5-20251001`。
2. 期望日志列表「模型」列：`claude-opus-4-6`；渠道列：103；分组：`1-CC专属3-单独通道`。
3. 详情区「专属倍率」「输入价格」展示原始模型 opus 的倍率与单价；不出现 haiku 的 ¥6.9 单价或任何 haiku 字样。
4. 服务端 SysLog 仍正确写出 `intent intercept: matched layer=...` 与 `intent intercept: source_format=... target_channel=103 target_model=claude-haiku-4-5-20251001 ...`，便于审计。

## 兼容性

- 老历史日志：不动，仍以 haiku 写入。运维如需回溯可识别为历史数据。
- 数据导出 `LogQuotaData`：因 helper 在 `RecordConsumeLog` 内部之前已 mask，导出表里 model 列会自动是原始模型。
- 前端：零改动。
- API：无新增字段、无字段语义变更。

## 风险与对策

| 风险 | 对策 |
|------|------|
| Other 字段以后又新增、忘记加 mask 名单 | helper 内部对"价格/单价/倍率"类字段使用前缀清单 + 显式重写，单测覆盖；新增展示字段时通过 `service/text_quota.go` 的注入函数集中维护 |
| 原始模型不存在于价格表（如未配置） | `ratio_setting.GetModelRatio` 等函数在未配置时返回 0/默认值；视同未配置，前端展示 0 倍率，不报错 |
| 拦截后 ws/audio/task 路径以后启用，遗漏字段 | 任务清单中已对所有 RecordConsumeLog 调用点统一插入 helper，未来扩展自动覆盖 |

## 任务清单（高层）

1. 新建 `service/intent_log_mask.go` 与 `service/intent_log_mask_test.go`，实现 helper + 全部单测。
2. 在 5 处 RecordConsumeLog 调用前插入 helper 调用。
3. 在 `controller/relay_intercept_test.go` 追加端到端断言用例。
4. `go build ./... && go test ./service/... ./controller/...` 通过。
5. 截图复现验证。

详细分步实现计划由 writing-plans 流程产出。
