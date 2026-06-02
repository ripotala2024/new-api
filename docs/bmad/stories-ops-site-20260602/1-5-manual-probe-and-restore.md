---
storyKey: 1-5-manual-probe-and-restore
epic: 1
story: 5
title: 手动触发探活与撤销自动禁用
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-1.5
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/1-1-probe-cron.md
  - docs/bmad/stories-ops-site-20260602/1-3-auto-disable-channel.md
  - docs/bmad/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md
  - docs/bmad/stories-ops-site-20260602/0-6-audit-api-and-page.md
---

# Story 1.5: 手动触发探活与撤销自动禁用

Status: ready-for-dev

## Story

As a **运维成员**，
I want **在渠道详情页手动触发一次探活 + 在被自动禁用的渠道上一键恢复（走主站 admin API）**，
so that **排障期间可以即时验证状态、误杀渠道可以快速恢复（OQ-6 默认：V1 不做自动恢复，只人工恢复）**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-1.5`（3 组 Given/When/Then）。

1. **AC-1（手动探活立即返回 + 写 probe_history source=manual + 不影响 cron 节奏）**
   - **Given** 用户在渠道列表 / 详情页点击"立即探活"
   - **When** ops-site 接收 `POST /api/channels/:id/probe`
   - **Then** 立即对该渠道发起一次探活（复用 Story 1.1 prober），结果写 probe_history（source=`manual`）
   - **And** 不影响周期 cron 节奏（手动探活独立 goroutine 同步执行 + 立即返回结果给前端）
   - **And** 手动探活结果**不**触发 evaluator/disabler（仅记录 + 显示给当前用户）

2. **AC-2（恢复禁用走 admin API + 留审计 + 限定原 actor=`ops-site:auto`）**
   - **Given** 某渠道被自动禁用（最近一条相关 audit_log actor=`ops-site:auto` 且 action=`disable`）
   - **When** 用户在详情页点击"恢复（启用）"
   - **Then** ops-site 调 `adminclient.RestoreChannel(ctx, id)`，写动作经 audit middleware → audit_log（actor=`ops-site:user:<uid>`，action=`restore`，context 含原命中规则 ID）
   - **And** V1 不做"自动恢复"——只人工恢复（OQ-6 默认）；前端按钮只对 actor=`ops-site:auto` 禁用的渠道显示"恢复"，对管理员手动禁用的渠道显示"前往主站操作"

3. **AC-3（审计页反查触发原因 — 链到 probe_history）**
   - **Given** 审计页查询某次自动禁用记录
   - **When** 用户点击"反查触发原因"
   - **Then** 可下钻到对应的命中规则 ID + 触发时刻前后窗口（默认 ±10 min）的 probe_history（满足 FR-21 落地约束 §4.2 注 audit_log 反查链路）
   - **And** 反查页直接展示 N 条 probe_history（按 ts 降序）+ 命中规则的人类可读描述

## Tasks / Subtasks

- [ ] **Task 1：手动探活 endpoint**（AC: 1）
  - [ ] 1.1 在 `internal/handler/channel_probe.go` 实现 `POST /api/channels/:id/probe`
  - [ ] 1.2 内部：从 ChannelCache 取 channel 元数据 → 调 prober.Probe → 写 probe_history（source=`manual`，user_id=当前登录用户）→ 返回结果给前端
  - [ ] 1.3 不调 evaluator / disabler（即使探活失败也只是记录）
  - [ ] 1.4 单测：mock prober 返回成功 / 失败两种 → 验证 probe_history source=`manual` + 不触发评估

- [ ] **Task 2：恢复禁用 endpoint + adminclient 扩展**（AC: 2）
  - [ ] 2.1 在 Story 0.4 adminclient 添加 `RestoreChannel(ctx, id)` 方法（PUT 主站 `/api/channel/?status=1`）
  - [ ] 2.2 在 `internal/handler/channel_restore.go` 实现 `POST /api/channels/:id/restore`
  - [ ] 2.3 校验：查最近一条 audit_log（object_type=`channel` + object_id + action=`disable`），actor 必须 `ops-site:auto`，否则返回 409 + 文案"该渠道由管理员禁用，请前往主站操作"
  - [ ] 2.4 走 audit middleware 自动写 audit_log（actor=`ops-site:user:<uid>`，action=`restore`，context.original_rule_id = 原 audit_log.context.rule_id）
  - [ ] 2.5 成功后调 ChannelCache.Invalidate()（恢复后下一轮 cron 会探活该渠道）

- [ ] **Task 3：审计反查链路**（AC: 3）
  - [ ] 3.1 在 `internal/handler/audit_drilldown.go` 实现 `GET /api/audit/:id/drilldown`
  - [ ] 3.2 仅对 audit_log.action=`disable` + actor=`ops-site:auto` 的记录有效；返回：
     - rule：从 degradation_rule 表查 rule_id 对应 name + type + 阈值
     - probes：从 probe_history 查 channel_id + ts ∈ [audit.ts − 10min, audit.ts + 10min] 的记录（按 ts desc）
  - [ ] 3.3 单测：构造 audit + probe_history fixture，验证返回结构

- [ ] **Task 4：前端按钮 + 反查页**（AC: 1, 2, 3）
  - [ ] 4.1 在 `web/src/pages/ChannelDetail/index.tsx`（Story 1.4 已建）顶部加 `<ProbeButton />` + `<RestoreButton />`
  - [ ] 4.2 ProbeButton：点击调 `POST /api/channels/:id/probe`，loading 态用 spinner，结果用 toast + 刷新本页 probe_history 列表
  - [ ] 4.3 RestoreButton：仅当渠道当前 status=disabled + 最近 disable audit_log actor=`ops-site:auto` 时显示
  - [ ] 4.4 RestoreButton 点击弹确认 modal："此操作会调用主站 admin API 启用渠道并清空命中计数，确认？"
  - [ ] 4.5 在 `web/src/pages/Audit/Drilldown.tsx` 实现反查页：tab 切换 "命中规则 / probe 时间线"

- [ ] **Task 5：集成测试**（AC: 全部）
  - [ ] 5.1 e2e：手动探活 → probe_history 新增 source=manual 记录
  - [ ] 5.2 e2e：fake admin API + 创建一条 auto disable audit → 调 restore endpoint → audit_log 出现 restore + ChannelCache invalidated
  - [ ] 5.3 e2e：管理员手动禁用的渠道（actor != `ops-site:auto`）调 restore → 返回 409
  - [ ] 5.4 反查链路 e2e：构造 audit + probe → drilldown 返回正确 rule + probe 时间线

## Dev Notes

### Architecture Compliance

- **OQ-6**：V1 不做自动恢复——只人工恢复，前端按 actor 区分按钮显隐
- **C2 / C3**：恢复走 adminclient（HTTP），不直写主站 PG
- **NFR-A**：恢复动作必经 audit middleware

### Library Framework Requirements

- **adminclient**：复用 Story 0.4
- **audit middleware**：复用 Story 0.6
- **前端**：复用 Story 1.4 已建详情页 + Story 0.8 框架

### File Structure Requirements

```
ops-site/
├── internal/
│   ├── handler/
│   │   ├── channel_probe.go         (NEW)
│   │   ├── channel_probe_test.go    (NEW)
│   │   ├── channel_restore.go       (NEW)
│   │   ├── channel_restore_test.go  (NEW)
│   │   └── audit_drilldown.go       (NEW)
│   └── repo/mainstation/adminclient/
│       └── adminclient.go           (UPDATE — 添加 RestoreChannel)
└── web/src/pages/
    ├── ChannelDetail/
    │   ├── ProbeButton.tsx          (NEW)
    │   └── RestoreButton.tsx        (NEW)
    └── Audit/
        └── Drilldown.tsx            (NEW)
```

### Testing Requirements

- restore 409 路径必须有测试覆盖（防止误恢复管理员手动禁用的渠道）
- 反查链路时间窗 ±10min 是默认值，单测中显式断言
- e2e 测试不依赖真实主站，全部用 httptest

### Project Structure Notes

- Epic 1 至此（Story 1.1-1.5）形成闭环：自动探活 → 自动禁用 → 可视化比对 → 手动探活 / 恢复
- **绝对不能**在本 story 提前实现：错误聚合（Epic 2）/ 余额监控（Epic 3）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-1.5]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#OQ-6]（V1 不做自动恢复）
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-21]（audit_log 反查链路）
- [Source: docs/bmad/stories-ops-site-20260602/1-3-auto-disable-channel.md]（disabler 已写入 audit_log 含 rule_id）
- [Source: docs/bmad/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md]
- [Source: docs/bmad/stories-ops-site-20260602/0-6-audit-api-and-page.md]

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入）

### File List

（dev-story 阶段填入）
