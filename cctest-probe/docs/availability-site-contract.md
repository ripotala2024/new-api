# 可用性检测目标站契约（zyapi.xmsxb.com）

实测日期 2026-10-20。本文件**不含任何 sk**；凭据一律走 `.env` 的
`CCP_AVAIL_SK_<TIER>_G<N>` 占位符。

质量检测的目标站契约另见 `probe-contract.md`（lingmiaoai，不受本文件影响）。

## 为什么要单独一份

可用性检测改为直连 `https://zyapi.xmsxb.com`（`availability.base_url`，取自
环境变量 `CCP_AVAIL_BASE_URL`），与质量检测的 lingmiaoai
完全分离：base_url、sk、模型清单、分组维度都不共享。两站的行为差异大到
不能靠一份契约覆盖——下面每一节都是两者不同的地方。

## 1. 结构是三层

`档位 → 分组 → 模型`，而质量侧是 `档位 → 模型` 两层。

| 档位 | 分组数 | (分组,模型) 组合数 |
|---|---|---|
| tier1 | 12 | 152 |
| tier2 | 7 | 130 |
| tier3 | 4 | 67 |
| **合计** | **23** | **349** |

分组是渠道配置的实际边界：同一个 `claude-opus-4-6` 在 8 个分组里可用性
彼此独立（各自绑不同上游渠道）。所以存储主键必须是三元组
`(tier_id, group_id, model)`，二元组会把不同分组的结果互相覆盖。

23 个分组里有 1 对复用同一个 sk（`tier2-g2` 与 `tier2-g6`）。仍给各自
独立的 env 变量名——共用一个变量会让以后换其中一个 sk 时误改另一个。

分组名是中文且含 `-`（如 `1-Claude专属2-CC专用`），不能直接当主键或
env 变量名，故另给结构化 `group_id`（`tier1-g1` … `tier3-g4`）。

## 2. 探针按模型前缀三路分流

| 模型前缀 | 端点 | 认证 | 请求体 |
|---|---|---|---|
| `claude-` | `POST /v1/messages` | `x-api-key` + `anthropic-version: 2023-06-01` | `{model, max_tokens:1, messages:[{role:user,content:"hi"}]}` |
| `gpt-` / `codex-` | `POST /v1/responses` | `Authorization: Bearer` | `{model, input:"hi", max_output_tokens:16}` |
| 其余全部 | `POST /v1/chat/completions` | `Authorization: Bearer` | `{model, max_tokens:1, messages:[{role:user,content:"hi"}]}` |

### 2.1 为什么 gemini 走兼容端点而非原生

gemini 原生 `generateContent` 在这个网关**没有实现**。四种写法全部返回
`500 {"code":"convert_request_failed","message":"not implemented"}`：

- `/v1beta/models/<model>:generateContent` + `Authorization: Bearer`
- 同上 + `x-goog-api-key`
- `/v1/models/<model>:generateContent` + `Authorization: Bearer`
- gemini 专用分组的 key（同样 500，排除了"key 不对"的可能）

而同一个 `gemini-4-argon` 走 `/v1/chat/completions` 返 200。所以 gemini
归入"其余"一类，不是疏漏。

### 2.2 `max_output_tokens` 下限是 16

`/v1/responses` 传 `max_output_tokens: 1` 直接 400：

```json
{"error":{"code":"integer_below_min_value",
  "message":"Invalid 'max_output_tokens': integer below minimum value. Expected a value >= 16, but got 1 instead."}}
```

故 gpt 一路只能用 16，拿不到与另两路一致的"最省形态"。这是三路请求体
不统一的唯一原因。

### 2.3 非 claude/gpt 的模型不需要 provider 归类

116 个唯一模型名里有 75 个（gemini / qwen / deepseek / glm / kimi / grok /
minimax / doubao / mco / mcs / mch / mgg / mog / text-embedding）无法用
质量侧的 `ResolveProvider` 归类。这在本站**不是问题**：只有 claude 与
gpt 两类需要分流，其余一律走兼容端点，不必扩充前缀表。

不要复用 `config.ResolveProvider` 做可用性探针的分流——它会对这 75 个
模型返回 error，而它们全都是可探通的。

## 3. 成功响应的内容体常为空

这是最容易写出误判的一处。`max_tokens:1` 会让响应在内容产出前就被截断：

| 协议 | 成功响应的内容字段 |
|---|---|
| anthropic | `content: []`（空数组），`stop_reason: "max_tokens"` |
| OpenAI 兼容 | `choices[0].message.content: ""`（空串），`finish_reason: "length"` |
| responses | `output[0].content[0].text` 有真实文本（因下限 16，没被截断） |

**判定口径必须是"HTTP 2xx 且响应体是预期 JSON 结构"，不能要求内容非空。**
以"有内容"为准会把 anthropic 与兼容端点的全部成功探针判成 `bad_response`。

## 4. 客户端限制：`tier2-g1` 需要四信号

分组 `1-Claude专属2-CC专用`（`tier2-g1`）对不带完整信号的请求返回：

```
400 {"error":{"type":"<nil>","message":"Client not allowed (detected: <UA>)"}}
```

其余 22 个分组不做此检查（任意 UA 均放行，含 `Mozilla/5.0`）。

### 4.1 判据是四项同时满足

逐项加减实测（每项单独去掉都会变 400，四项齐全则 200）：

| 要素 | 必需 | 值 |
|---|---|---|
| `User-Agent` 前缀 `claude-cli/` | 是 | `claude-cli/2.1.246 (external, cli)` |
| `Anthropic-Beta` 头存在 | 是 | `oauth-2025-04-20,interleaved-thinking-2025-05-14` |
| `X-App` | 是 | `cli` |
| 请求体 `metadata.user_id` 非空 | 是 | 任意非空串，如 `cctest-probe` |

判据与 claude-code-hub 的 `client-detector.ts:136-182` 完全一致（它用这
四个信号判「是否真 Claude Code」，普通请求要求四个全中）。上游渠道用的
是同一套或等价规则。

**只改 User-Agent 命中 1/4，必然失败。** 这是之前 13 种 UA/header 组合
全部 400 的原因——缺的是请求体里那一项，而不是 header 不够像。

### 4.2 不需要的东西

cc-hub 的探测请求带了 `system`、`tools: []`、content 数组、`stream: true`、
`max_tokens: 20`。实测这些**都不是放行条件**：各自去掉仍返 200。

故 `tier2-g1` 的探针与其余分组保持同一形状即可，只多带三个 header 和一个
`metadata` 字段：

```
POST /v1/messages
x-api-key / anthropic-version: 2023-06-01
User-Agent: claude-cli/2.1.246 (external, cli)
Anthropic-Beta: oauth-2025-04-20,interleaved-thinking-2025-05-14
X-App: cli

{"model":"<model>","max_tokens":1,"metadata":{"user_id":"cctest-probe"},
 "messages":[{"role":"user","content":"hi"}]}
```

非流式、`max_tokens:1` 均被放行，无需读 SSE。

### 4.3 带四信号后的结果

20 个模型从 0/20 变成 **11/20**。剩余 9 个是真实渠道故障，错误形状已变：

- `503 No available providers` — `claude-haiku-4-5`、`claude-opus-4-5`、
  `mch-1`、`mco-1`、`mco-4`、`mco-7`、`mcs-1`、`mcs-5`
- `503 model_not_found` — `claude-sonnet-5`

即这个分组本身是通的，部分模型确实没有可用渠道。这正是可用性检测应当
报告的内容，不再是客户端拦截造成的假故障。

### 4.4 这四项要配置化，不要写死在探针里

判据属于目标站策略，会变。四信号应作为分组级可选配置（如
`client_profile: claude_code`），而不是对所有 claude 分组无条件附加——
其余 22 个分组不需要它，无条件带上会让探针请求与真实客户端流量更难
区分，也会在上游调整策略时同时影响 23 个分组。

## 5. 延迟与一轮耗时

全量 349 组合、并发 16，墙上时间 **113 秒**。

| 指标 | 值 |
|---|---|
| p50 | 1.9 s |
| p95 | 11.5 s |
| max | 60.5 s（撞上 60s 客户端超时） |
| 首次冷启动 | 22.8 s（同组合随后三次均 1.6-1.7 s） |

现有的 30 s 单次超时**不够**：p95 已达 11.5 s，且有 10 个组合在 60 s
仍未返回。现有 `*/5` 节奏也不够：一轮 113 s 虽能跑完，但余量太薄。

## 6. 当前成功率基线 63.9%

223 / 349 成功。状态码分布：

| 状态 | 数量 | 含义 |
|---|---|---|
| 200 | 223 | 可用 |
| 503 | 81 | 无可用渠道（`no available channel` / `No available providers`） |
| 400 | 25 | 其中 20 个是 `tier2-g1` 的客户端白名单，5 个为参数问题 |
| 0 | 10 | 客户端超时（60 s） |
| 500 | 4 | 网关内部错误 |
| 404 | 4 | `model_not_found`（如 `qwen3-max`） |
| 502 | 2 | 上游网关错误 |

失败率最高的分组：

| 档位 | 分组 | 失败/总数 |
|---|---|---|
| tier2 | 1-Claude专属2-CC专用 | 20/20（客户端白名单） |
| tier2 | 1-Claude专属2-稳定性强 | 18/18（无可用渠道） |
| tier1 | 5-企业级国产大模型-优质-原价直连 | 9/10 |
| tier1 | 最新模型尝鲜测试 | 6/9 |
| tier2 | 3-OpenAI专用2-普通 | 11/18 |

**这个基线有两层含义。** 一是它正是可用性检测该发现的东西，不是实现
缺陷；二是"同轮全失败判为探针侧异常"这条规则在 63.9% 的成功率下几乎
永不触发，豁免粒度必须下移到分组（见设计文档）。

## 7. `/v1/models` 在本站是可信的

与质量侧相反。拿 `tier1-g1` 的 key 调 `/v1/models` 返 9 个，与表格里
该分组配的 9 个**完全一致**（9/9 命中）。

质量侧的 lingmiaoai 则不一致（tier3 的清单里没有它正在正常探通的
`gpt-5.6-sol` / `gpt-6.1-sol`），所以那边的候选只能当提示。本站的候选
可以当准确来源，但仍保留手输——两站共用同一个前端组件。
