# 视频模型接入 — 实施计划交接提示词

> 用途：在新会话中据此编写合并实施计划。配套三份 SPEC 见同目录 `2026-11-02-video-0{0,1,2}-*.md`。

---

请用 superpowers 的 writing-plans 流程，为视频模型接入写**一份合并的实施计划**。

## 输入

三份已定稿的 spec（在 `docs/specs/`，分支 `docs/video-models-specs`，已推送）：

- `2026-11-02-video-00-common-spec.md` — 公共基础（架构决策、三条计费口径、`channelId2Models` 缺口、加固提交、Go 环境前置、veo 现状评估）
- `2026-11-02-video-01-seedance-spec.md` — 豆包 seedance
- `2026-11-02-video-02-grok-spec.md` — xAI Grok Imagine

**三份都要完整读。** 公共篇是两份 provider 篇的前提，provider 篇大量引用公共篇章节号而不重复内容。

## 要求

合并成一份 plan，不要拆三份——公共篇是两者的共同前置，拆开会重复前置任务。

按公共篇 § 7 的依赖顺序组织：

```
Go 环境（阻塞全部）
  → 公共篇 § 3 模型列表缺口（两份 provider 的前提）
    → seedance ∥ grok（二者无相互依赖）
      → 公共篇 § 4 加固提交（可选）
        → 验收与 PR
```

## 已知约束，写进 Global Constraints

- **本机无 Go 工具链**（`go` 命令不存在；`bun 1.4.4` / `node v22.23.4` 可用）。这是阻塞前置，装不上就不能进入后续任务，且交付时必须声明「未编译、未测试」。
- 本机 `github.com` 主站不可达（仅 `api.github.com` 通），`origin` 指向 cnb.cool 无 upstream remote——加固提交的 cherry-pick 可能取不到 patch。
- 本机 `docs.x.ai` / `api.x.ai` 完全不可达（DNS 污染），grok 的协议信息来自官方 SDK 反推，spec 中标 `[低]` 的四项只能人工实测。
- JSON 必须走 `common/json.go` 包装函数，不得直接用 `encoding/json`。
- 测试用 testify（`require` 前置 / `assert` 值校验），确定性表格测试，禁止手写断言辅助函数。
- 禁止改 `web/classic`、禁止 `web/default` → `web/` 重排、禁止合并上游 main。
- 受保护标识 `new-api` / `QuantumNous` 不得修改。
- 提交信息末尾附 `Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>`；PR 描述末尾附 `🤖 Generated with [Claude Code](https://claude.com/claude-code)`。
- git user 是 `chb`，本仓库第一大作者（1618 commits），属历史核心开发者，**PR 无需标注 AI 生成**。
- `origin` 在 cnb.cool，建 PR 必须用 `cnb-pr` skill，不得手搓 curl、不得用 `gh`。

## 几处容易写错的地方，plan 里要钉死

1. **seedance 基准价必须进 `defaultModelRatio`，不是 `defaultModelPrice`**。sora 和 veo 在按次表里，照抄会让 seedance 被打上 `PerCallBilling` 标记、跳过差额结算。
2. **grok 定价同理必须进 `ModelRatio`**。已核实 `settleTaskBillingOnComplete`（`service/task_polling.go:634`）的 `PerCallBilling` 判定在第 0 档、早于 `AdjustBillingOnComplete`，配进按次表会让「按上游实际花费结算」方案彻底失效。
3. **`channelId2Models` 的填充范围**：按「`ChannelType2APIType` 未注册」判定，不是对所有返回非 nil 的 TaskAdaptor 无条件并集——否则 `sora-2` 会灌进 OpenAI 渠道、`veo-*` 灌进 Gemini/Vertex、seedance 灌进 VolcEngine。需要回归护栏测试。
4. **不得修改 `common/api_type.go` 的 `ChannelType2APIType`**，会污染 `/v1/models` 同步模型列表。同样需要护栏。
5. **grok 不得发 `seed`/`fps`/`n` 字段**，xAI 官方明确不支持（PR #4217 发了 `seed`，是必须修掉的缺陷）。
6. **grok 的 `status` 字段可能缺失**，需要「`status` 空但 `video.url` 非空 → 视为完成」的兜底。

## 产出

- 计划存到 `docs/superpowers/plans/`
- 每个 task 要有独立可测的交付物、明确的验收标准、TDD 步骤
- Review Focus 要覆盖 spec 里标注的回归护栏
- 人工验收部分要写清「缺少真实渠道凭据时必须声明什么」——spec 里几处明确区分了「代码自洽」和「可正常转发且正确计费」
- 最后让我 review 并选执行方式
