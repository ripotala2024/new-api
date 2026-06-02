---
storyKey: 5-1-manual-model-test
epic: 5
story: 1
title: 单次模型测试触发与结果展示
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-5.1
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/3-1-balance-polling-cron.md
  - docs/bmad/stories-ops-site-20260602/1-1-probe-cron.md
---

# Story 5.1: 单次模型测试触发与结果展示

Status: ready-for-dev

## Story

As a **运维成员**，
I want **在 `/modeltest` 页面给定 channel + model + prompt 触发一次真实调用并立即看到 HTTP 状态 / 延迟 / 错误 / 采样响应片段**，
so that **排障期间快速判断 channel × model 是否真的可用（FR-19 + UJ-5），失败也只是记录、不触发自动禁用**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-5.1`（3 组 Given/When/Then）。

1. **AC-1（用 providerclient 触发真实调用 + timeout 30s + 写 probe_history source=manual）**
   - **Given** 用户在 `/modeltest` 输入 channel + model + prompt
   - **When** 点击"立即测试"
   - **Then** ops-site 通过 providerclient 发起一次真实调用（OpenAI: `POST /v1/chat/completions` / Claude: `POST /v1/messages` 等），timeout 默认 30s 可配（`OPS_SITE_MODELTEST_TIMEOUT`）
   - **And** 结果立即返回前端：`{ http_status, duration_ms, error_msg?, response_sample (前 500 char) }`
   - **And** 同步写入 probe_history，source=`manual`，与周期探活共表（FR-19）

2. **AC-2（失败仅记录，不触发自动禁用）**
   - **Given** 单次测试结果为失败（5xx / 超时 / 上游错误）
   - **When** 写库
   - **Then** 仅记录到 probe_history，**不**触发 evaluator / disabler（即使返回失败也只是记录，FR-19 强约束）
   - **And** 单测验证 evaluator 不被调用

3. **AC-3（并发独立 + 不影响周期探活）**
   - **Given** 并发测试请求
   - **When** 多个用户同时触发
   - **Then** 模型测试并发上限独立配置（`OPS_SITE_MODELTEST_CONCURRENCY`，默认 4），与周期探活独立
   - **And** 不影响周期探活节奏（独立 worker pool / semaphore）

## Tasks / Subtasks

- [ ] **Task 1：providerclient.Call 扩展**（AC: 1）
  - [ ] 1.1 在 Story 3.1 已建的 `internal/upstream/providerclient/` 下添加 `Call(ctx, channel, model, prompt) (CallResult, error)` 方法
  - [ ] 1.2 OpenAI provider：构造 `{model, messages:[{role:'user', content: prompt}], max_tokens: 32}` body，POST `/v1/chat/completions`
  - [ ] 1.3 Claude provider：POST `/v1/messages` body `{model, max_tokens:32, messages:[{role:'user', content:prompt}]}`，header `anthropic-version: 2023-06-01`
  - [ ] 1.4 通用 timeout：`context.WithTimeout(ctx, cfg.ModelTest.Timeout)`
  - [ ] 1.5 CallResult：`{ HTTPStatus, DurationMs, ErrorMsg, ResponseSample (truncate 500) }`

- [ ] **Task 2：模型测试 endpoint**（AC: 1, 2, 3）
  - [ ] 2.1 在 `internal/handler/modeltest.go` 实现 `POST /api/modeltest`
  - [ ] 2.2 入参：channel_id / model / prompt（最大 4000 char 限制）
  - [ ] 2.3 流程：semaphore.Acquire（独立并发限）→ providerclient.Call → 写 probe_history (source=`manual`, user_id) → 返回结果给前端
  - [ ] 2.4 **不**调 evaluator.Evaluate / disabler.HandleHit（不论成功/失败）
  - [ ] 2.5 semaphore Acquire 满时返回 429 + Retry-After

- [ ] **Task 3：前端模型测试页**（AC: 1）
  - [ ] 3.1 在 `web/src/pages/ModelTest/index.tsx` 实现路由 `/modeltest`
  - [ ] 3.2 表单：channel_id（带 channel 搜索 autocomplete，调 sqlexecclient）/ model（free input + 历史下拉）/ prompt（textarea）
  - [ ] 3.3 提交按钮 loading + 倒计时（30s）
  - [ ] 3.4 结果区：http_status badge（2xx green / 4xx amber / 5xx red） + 延迟 + 错误信息 + response_sample（pre-formatted）

- [ ] **Task 4：测试**（AC: 全部）
  - [ ] 4.1 单测：mock 上游 happy / 5xx / timeout 三态 → 各自 probe_history 行 source=`manual`
  - [ ] 4.2 单测：失败时 evaluator 不被调用（spy）
  - [ ] 4.3 单测：semaphore 满时 429
  - [ ] 4.4 e2e：表单提交 → 结果区渲染

## Dev Notes

### Architecture Compliance

- **FR-19**：单次手动测试 + timeout 30s + source=`manual` 共表 + 不触发自动禁用 + 并发独立
- **C5（不波及主站 SLA）**：测试请求直发上游，不通过主站

### Library Framework Requirements

- **providerclient**：复用 Story 3.1 包，扩展 Call 方法
- **HTTP**：复用 Story 1.1 transport 模板
- **semaphore**：`golang.org/x/sync/semaphore`

### File Structure Requirements

```
ops-site/
├── internal/
│   ├── upstream/providerclient/
│   │   ├── client.go            (UPDATE — 添加 Call interface 方法)
│   │   ├── openai.go            (UPDATE — 实现 Call)
│   │   ├── claude.go            (UPDATE — 实现 Call)
│   │   └── *_test.go            (UPDATE)
│   └── handler/
│       ├── modeltest.go         (NEW)
│       └── modeltest_test.go    (NEW)
└── web/src/pages/ModelTest/
    └── index.tsx                (NEW)
```

### Testing Requirements

- 必须验证 evaluator 不被调用（防止后续重构误串接）
- semaphore 满 429 路径必须有测试
- prompt 4000 char 上限边界测试

### Project Structure Notes

- providerclient.Call 与 QueryBalance 是同包不同方法 — Story 3.1 已经为此预留位置
- **绝对不能**在本 story 提前实现：portal（Epic 6）/ 数据治理（Epic 7）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-5.1]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-19]
- [Source: docs/bmad/stories-ops-site-20260602/3-1-balance-polling-cron.md]（providerclient 同包）
- [Source: docs/bmad/stories-ops-site-20260602/1-1-probe-cron.md]（probe_history 共表）

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入）

### File List

（dev-story 阶段填入）
