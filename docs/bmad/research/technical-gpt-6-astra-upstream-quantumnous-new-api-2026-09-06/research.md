---
title: 'technical research: gpt-6-astra upstream QuantumNous new-api'
type: 'technical'
topic: 'gpt-6-astra upstream QuantumNous new-api'
decision: '本 fork 是否需要跟进上游针对 gpt-6-astra 的提交、修复或 PR'
source: 'native-run'
status: complete
preset: 'quick'
validation: 'normal'
created: '2026-09-06'
updated: '2026-09-06'
verified_claims: 5
unverified_claims: 0
---

# technical research: gpt-6-astra upstream QuantumNous new-api

**Decision this research serves:** 本 fork 是否需要跟进上游针对 gpt-6-astra 的提交、修复或 PR

## Executive summary

**要跟。优先移植 PR [#7211](https://github.com/QuantumNous/new-api/pull/7211) 的判定逻辑，不要干等它合并；计费提交 [eb99ab1b40](https://github.com/QuantumNous/new-api/commit/eb99ab1b40343c3317bb47981cccdbb2b159a5fa) 按能力跟，不要整 commit cherry-pick。**

驱动结论的三条：

1. 上游 `main` 已在 2026-09-05 合入 `gpt-6-astra` 模型名 + 内置计价表达式（无对应 PR，直接进 main）[1]。
2. 真正的功能修复还在开着的 PR #7211：`IsOpenAIGPT5Model` 仍按 `gpt-5` 前缀判断，`gpt-6-astra` 会把 `max_tokens` 原样转发给上游并 400 [2]。本 fork 的 `dto.IsOpenAIGPT5Model` 仍是同一前缀实现。
3. Issue / Discussion 都没有 `gpt-6-astra` 条目 [4][5]。没有第二份社区讨论可等。

最大 caveat：本 fork 与上游路径已分叉（本地仍是 `dto/`，上游 PR 改 `relaykit/dto/`；本地没有 `builtin_billing.go`）。直接 cherry-pick 会打不上，必须手工移植。

## 存在与状态

上游仓库确认是 `https://github.com/QuantumNous/new-api`（本仓 `upstream` remote），默认分支 `main`，检索日 2026-09-06。

### 已合入 commit（1）

| SHA | 日期 | 说明 | PR |
|---|---|---|---|
| [`eb99ab1b40`](https://github.com/QuantumNous/new-api/commit/eb99ab1b40343c3317bb47981cccdbb2b159a5fa) | 2026-09-05 | `feat(billing): add built-in expression pricing for gpt-6-astra` | 无关联 PR（GitHub `/pulls` 为空）[1][6] |

该 commit 改动：

- `relay/channel/openai/constant.go`：`ModelList` 增加 `"gpt-6-astra"` [3]
- 新增 `setting/billing_setting/builtin_billing.go` + 测试：内置表达式
  `len <= 272000 ? tier("standard", p * 10 + c * 50 + cr * 1 + cc * 12.5) : tier("long_context", p * 20 + c * 75 + cr * 2 + cc * 25)` [3]
- 另改 `controller/option.go`、`setting/billing_setting/tiered_billing.go`（把内置表达式接到现有分层计费）

官方价目与表达式一致：标准 $10 / $50 / cached $1 / cache write $12.50 per 1M；>272K input 时整单 2× input/cache、1.5× output [7]。这不是「跟不跟」的阻塞项，只说明上游计价数字有主源。

### 未合并 PR（1，这是要跟的修复）

| PR | 状态 | 作者 | 标题 |
|---|---|---|---|
| [#7211](https://github.com/QuantumNous/new-api/pull/7211) | **OPEN** · MERGEABLE · REVIEW_REQUIRED | pdmaker | `fix(relay): treat gpt-5 and later generations alike for max_completion_tokens` [2] |

单 commit [`6b7bb194a3`](https://github.com/QuantumNous/new-api/commit/6b7bb194a3c5425429791f1ff79da6f4e0918e1b)（2026-09-05）。正文要点：

- 现状：`IsOpenAIGPT5Model` = `strings.HasPrefix(model, "gpt-5")`，`gpt-6-astra` 不命中。
- 后果（作者在 Azure OpenAI `gpt-6-astra` 2026-09-03 实测）：`max_tokens` 原样转发 → 上游 400 `Unsupported parameter: 'max_tokens' ... Use 'max_completion_tokens'`；`temperature` / `top_p` / `logprobs` 不归零也会 400；渠道「测试」按钮因硬发 `max_tokens: 16` 对健康部署报 400。对照 `gpt-5.6-luna` 为 200。
- 改法：按主版本号 `gpt-<n>` 且 n≥5 命中；`gpt-4.1` / `gpt-4o` / `gpt-oss` / `gpt-image` / `gpt-realtime` 仍排除。`buildTestRequest` 对这些模型直接发 `max_completion_tokens`。
- 文件：`relaykit/dto/openai_request.go`、`relaykit/dto/openai_request_zero_value_test.go`、`controller/channel-test.go`、新增 `controller/channel_test_request_test.go`。

### Issue / Discussion

- Issues 搜索 `gpt-6-astra`：0 [4]
- Discussions 搜索 `gpt-6` / `astra`：0（仓库讨论总数 97）[5]

### 检索假阳性（不跟）

- [#2103](https://github.com/QuantumNous/new-api/pull/2103) `fix: correct bool value for watermark`（2025-10，搜 `astra` 命中，与 gpt-6-astra 无关）
- [#6049](https://github.com/QuantumNous/new-api/pull/6049) `feat: gpt-5.6`（开着，是上一代模型，不是 Astra）

## 对本 fork 的含义

本地工作树（2026-09-06，`main` @ `a4c7e7050`）观察，**不是**上游证据：

- 生产代码无 `gpt-6-astra` 字符串；`relay/channel/openai/constant.go` 的 `ModelList` 仍从 `gpt-3.5-turbo` 起，没有 Astra。
- `dto/openai_request.go:222` 仍是 `strings.HasPrefix(modelName, "gpt-5")`。
- `controller/channel-test.go` 的 `buildTestRequest` 只对 `IsOpenAIReasoningOModel` 发 `MaxCompletionTokens`，其它模型（含若配置了的 `gpt-6-astra`）走 `MaxTokens: 16` —— 与 #7211 描述的 400 路径相同。
- 无 `setting/billing_setting/builtin_billing.go`（目录里只有 `tiered_billing.go`）；无 `relaykit/dto/`。
- `eb99ab1b40` 与 `6b7bb194a3` 均不是当前 `HEAD` 祖先。`git fetch upstream` 后 `upstream/main` 尖端就是 `eb99ab1b4`。

因此：上游已经有「能认出 + 能标价」的 Astra，但「能正确转发请求」的修复还在 PR 里；本 fork 两件都缺，且路径分叉，不能整包 cherry-pick。

## Cross-dimension insights

无独立跨维洞察。这是一次定点仓库检索，landscape / ecosystem 维度已按计划剪掉。

## Contrary evidence

未跑 red-team（`red_team=off`，validation=normal）。已核对的反向可能：

- 「上游没有 gpt-6-astra」——被 [1][3] 推翻。
- 「等 #7211 合并再动」——#7211 尚未进 main，但 bug 在本 fork 的前缀判定里已经存在；等合并不会让 cherry-pick 更容易，因为路径已经分叉。

## Recommendations

1. **现在就移植 #7211 的判定，不要等 merge。** 把 `IsOpenAIGPT5Model` 改成主版本 ≥5，并让 `buildTestRequest` 对这些模型发 `max_completion_tokens`。落点是本地 `dto/openai_request.go` 与 `controller/channel-test.go`，不是上游的 `relaykit/dto/`。依据 [2]，confidence **high**。下游：relay 适配 / 渠道测试。
2. **计费与模型列表按能力跟，不跟整 commit。** 在 `ModelList` 登记 `gpt-6-astra`；计价用本 fork 已有的 `tiered_billing` / 表达式体系接入与 [7] 一致的数字，而不是引入上游新建的 `builtin_billing.go`，除非另开一项「对齐上游内置表达式子系统」。依据 [1][3][7]，confidence **high**（数字）/ **medium**（接入方式取决于本地计费栈）。
3. **不必跟 issue/discussion。** 没有可订阅的工单 [4][5]。
4. **订阅 #7211。** 合并后只核对判定逻辑有无增量，不必再等它来「修复路径冲突」。

## Open questions

- 本 fork 的分层计费是否已能表达 `len <= 272000` 的整单涨价，而不用 `builtin_billing.go`？需要读本地 `tiered_billing.go` / `pkg/billingexpr`，本轮未拆。
- Azure 部署名是否也叫 `gpt-6-astra`，还是带日期后缀？#7211 只实测了 `gpt-6-astra`；版本号判定对 `gpt-6-astra-2026-xx-xx` 这类后缀应当仍命中，但未在上游测试里看到日期变体。
- #7211 会不会在 review 中改判定边界（例如误伤 `gpt-image`）？当前正文已声明排除，仍属 review 风险。

## Source appendix

| n | 支撑的发现 | 发布者 | 发布日 | 访问日 | 置信 |
|---|---|---|---|---|---|
| 1 | 上游 main 已有 gpt-6-astra 计费+模型名 commit | [GitHub commit eb99ab1b40](https://github.com/QuantumNous/new-api/commit/eb99ab1b40343c3317bb47981cccdbb2b159a5fa) | 2026-09-05 | 2026-09-06 | high |
| 2 | 未合并修复 PR #7211（max_completion_tokens / 版本判定） | [GitHub PR 7211](https://github.com/QuantumNous/new-api/pull/7211) | 2026-09-05 | 2026-09-06 | high |
| 3 | 代码命中：constant.go / builtin_billing.go / 测试 | [GitHub code search](https://github.com/search?q=gpt-6-astra+repo%3AQuantumNous%2Fnew-api) | 2026-09-05 | 2026-09-06 | high |
| 4 | 无 gpt-6-astra issue | [GitHub issue search](https://github.com/search?q=gpt-6-astra+repo%3AQuantumNous%2Fnew-api+type%3Aissue) | 2026-09-06 | 2026-09-06 | high |
| 5 | 无 gpt-6 / astra discussion | GitHub GraphQL Discussion search | 2026-09-06 | 2026-09-06 | high |
| 6 | eb99ab1b40 无关联 PR | [GitHub commit pulls API](https://api.github.com/repos/QuantumNous/new-api/commits/eb99ab1b40343c3317bb47981cccdbb2b159a5fa/pulls) | 2026-09-05 | 2026-09-06 | high |
| 7 | 官方价 $10/$50，>272K 整单 2×/1.5× | [OpenAI gpt-6-astra docs](https://developers.openai.com/api/docs/models/gpt-6-astra) | 2026-09-06（页面当前） | 2026-09-06 | high |

## Staleness map

`recon_kit.py staleness`（窗口：versions/compatibility=1 月，pricing=1 月；today=2026-09-06）：无过期项。最早复核 **2026-10-05**（#7211 是否已合并、`eb99ab1b40` 是否仍是 main 上的 Astra 落点）。价目与「无 issue/discussion」于 2026-10-06 复核。Refresh 工作单即此。
