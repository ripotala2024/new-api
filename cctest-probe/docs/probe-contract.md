# 可用性探针请求体契约（实测记录）

- 实测日期：2026-10-20
- 目标站：`https://api.lingmiaoai.com`（`target_url`，取自环境变量 `CCP_TARGET_URL`）
- 实测用 sk：各档位真实 sk（本文件**不含任何密钥**）
- 对应设计文档：`docs/superpowers/specs/2026-10-20-cctest-probe-availability-design.md` §3.1

这份记录是 `internal/availability/prober.go` 的输入。设计文档把它列为「实施第一步必须做」：
猜错请求体形状的表现是整档位常红，而成因是我们的请求不合法而非目标站故障——
这种假故障的排查路径很长（先怀疑目标站、再怀疑网络、最后才想到自己）。

模型换代后若探针行为异常，先回来比对这份基线。

---

## 1. 选定的请求形状

### provider = claude

```
POST /v1/messages
x-api-key: <tier.sk>
anthropic-version: 2023-06-01
content-type: application/json

{"model":"<净模型名>","max_tokens":1,"messages":[{"role":"user","content":"hi"}]}
```

成功判据：HTTP 2xx 且 `content` 数组非空。

实测（`claude-sonnet-5-5`）：HTTP 200，2254ms。

```json
{"content":[{"text":"Hell","type":"text"}],
 "id":"msg_...","model":"claude-sonnet-5-5","role":"assistant",
 "stop_reason":"max_tokens","type":"message",
 "usage":{"input_tokens":70,"output_tokens":1,...}}
```

`max_tokens: 1` **真生效**：输出被截断成 `"Hell"`，`stop_reason` 为 `max_tokens`，
`usage.output_tokens` 为 1。这是探针成本最低的形态。

### provider = codex

```
POST /v1/chat/completions
Authorization: Bearer <tier.sk>
content-type: application/json

{"model":"<净模型名>","max_tokens":1,"messages":[{"role":"user","content":"hi"}]}
```

成功判据：HTTP 2xx 且 `choices` 数组非空。

---

## 2. 参数名实测：三种写法都被接受

设计文档 §3.1 担心「部分新版 GPT 模型只接受 `max_completion_tokens` 而拒绝 `max_tokens`」。
实测结论：**该担心不成立**，三种写法都回 200。

| 模型 | `max_tokens:1` | `max_completion_tokens:1` | 两者都不带 |
|------|---------------|--------------------------|-----------|
| `gpt-6.1-sol` | 200 | 200 | 200 |
| `gpt-5.6-sol` | 200 | 200 | 200 |
| `gpt-6-astra` | 200 | 200 | 未测（与上两者一致，无理由不同） |

故选 `max_tokens`，与 claude 侧同名，`prober.go` 两套协议的请求体构造可以共用同一个字段名。

---

## 3. 重要差异：codex 侧 token 上限不生效

| | claude | codex |
|---|---|---|
| `max_tokens: 1` 是否截断 | **是** | **否** |
| `finish_reason` / `stop_reason` | `max_tokens` | `stop` |
| 实际输出 token 数 | 1 | 11-13 |

实测（`gpt-6.1-sol`，`max_tokens:1`）：

```json
{"choices":[{"finish_reason":"stop",
             "message":{"content":"Hi! How can I help?"}}],
 "usage":{"prompt_tokens":7,"completion_tokens":11,"total_tokens":18}}
```

要 1 个 token，回了 11 个完整句子。`gpt-6-astra` 同样（13 个 completion token）。

**后果**：codex 侧每次探针的实际 token 消耗约为 claude 侧的 10 倍（18 vs 71 total，
但 claude 的 70 input token 是系统提示词开销，output 只有 1）。
两者都在「极小」量级，不改变设计文档 §2.4.1 的成本结论，故**不调整探针形状**。

记录在此是因为：若将来有人发现 codex 档位的 token 消耗高于预期，这不是 bug，
是上游网关对 `max_tokens` 的处理方式，改我们的请求体无法解决。

---

## 4. 错误响应形状（分类逻辑依据）

目标站是 new-api 网关，两套协议的错误体结构**统一**：

```json
{"error":{"code":"<code>","message":"<message> (request id: <id>)","type":"new_api_error"}}
```

| 场景 | HTTP | `error.code` | 说明 |
|------|------|-------------|------|
| sk 无效（两套协议皆同） | 401 | `""` | `message` 为 `Invalid token` |
| 模型不存在 | **503** | `model_not_found` | 不是 404 |
| 档位无权的模型 | **503** | `model_not_found` | 同上，message 含分组名 |

**两条对实施的影响：**

1. **模型不存在回 503 而非 404。** 四态分类里这都属 `http_error`（目标站失败），
   行为无差异，但排查时要知道：503 + `model_not_found` 是配置问题
   （给某档配了它不供的模型），不是上游真故障。

2. **档位无权的模型与模型不存在不可区分。** 都是 503 + `model_not_found`。
   这意味着给 tier2 配上 `gpt-6-astra`（它不供此模型）会得到持续的 `down` 状态，
   而成因是配置错误。`probe.yaml` 的各档 `availability_models`
   必须与该档实际供应的模型一致——照 `models` 填即可。

### 错误体不回显凭据

用伪造 sk `sk-leak-test-999888777` 请求，401 响应体里**不含该串**：

```json
{"error":{"code":"","message":"Invalid token (request id: ...)","type":"new_api_error"}}
```

目标站不回显凭据。但 `redactCredentials` 仍必须保留——
这份实测只覆盖了当前网关的当前版本，上游换实现或加了调试回显就会变，
而脱敏的代价是一次正则匹配。

---

## 5. 延迟基线

| 协议 | 模型 | 往返 |
|------|------|------|
| claude | `claude-sonnet-5-5` | 2254ms |
| codex | `gpt-6-astra` | 2085-2314ms |

均在 2-3 秒量级。设计文档的 `probe_timeout` 默认 30s 有充足余量；
若将来发现探针频繁超时，30s 这个值不是瓶颈，该查上游。
