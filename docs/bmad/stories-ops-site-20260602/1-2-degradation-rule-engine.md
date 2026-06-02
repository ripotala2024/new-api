---
storyKey: 1-2-degradation-rule-engine
epic: 1
story: 2
title: degradation rule 引擎与编辑
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-1.2
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/1-1-probe-cron.md
  - docs/bmad/stories-ops-site-20260602/0-6-audit-api-and-page.md
---

# Story 1.2: degradation rule 引擎与编辑

Status: ready-for-dev

## Story

As a **运维成员**，
I want **定义/编辑失败趋势规则（至少两条 starter rule）**，
so that **ops-site 能客观判定渠道是否需要禁用（FR-4 + SM-C2 不允许默认值 = "1 次失败即禁用"），避免误杀正常瞬时抖动**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-1.2`（4 组 Given/When/Then）。

1. **AC-1（baseline starter rules ≥ 2 条）**
   - **Given** ops-site 首次启动
   - **When** baseline 迁移完成
   - **Then** degradation_rule 表预置至少 2 条 starter rule：
     - rule-1：连续 N 次失败（默认 N=5），enabled
     - rule-2：5 分钟窗口 ≥ M 次失败（默认 M=10），enabled
   - **And** starter rule 通过 baseline migration 写入（非代码硬编码运行时 upsert），可被用户编辑或禁用

2. **AC-2（探活后立即评估 + 评估结果落 audit_log）**
   - **Given** 探活 cron（Story 1.1）完成一次
   - **When** 触发规则评估
   - **Then** 立即对每个被探测的渠道按全部 enabled 规则评估
   - **And** 命中规则 ID + 判定动作（disable / alert / noop）写 audit_log（actor=`ops-site:auto`，object_type=`channel`，object_id=channel_id，action=`degradation_rule_hit`，context 含 rule_id + 命中明细）
   - **And** 评估**不**直接调用主站 admin API（写动作由 Story 1.3 接管）；本 story 仅产出"应禁用"判定 + audit_log

3. **AC-3（写动作经 audit middleware + 立即生效）**
   - **Given** 运维在前端编辑或禁用某规则
   - **When** 提交保存
   - **Then** 写动作经 audit middleware → 落 degradation_rule + audit_log（before/after JSON）
   - **And** 下一次探活立即按新规则评估，无需重启进程（评估器从 DB 实时读取 enabled 规则，不缓存或带 ≤ 5s TTL）

4. **AC-4（默认规则不允许激进化 — SM-C2 警告）**
   - **Given** 默认规则不允许激进化
   - **When** 用户在前端尝试创建"1 次失败即禁用"规则（fail_count=1 或 window_count=1）
   - **Then** 前端给出 SM-C2 警告 modal："1 次失败即禁用 = 误杀正常瞬时抖动的高风险"
   - **And** 要求用户在 modal 中输入"我确认"二次确认才允许提交（防止手滑）

## Tasks / Subtasks

- [ ] **Task 1：degradation_rule 表 GORM model 与 baseline starter rules**（AC: 1）
  - [ ] 1.1 在 `internal/repo/opsdb/models/degradation_rule.go` 定义 GORM struct（ID / Name / Type / FailCount / WindowSec / WindowCount / Action / Enabled / CreatedAt / UpdatedAt）
  - [ ] 1.2 校验 Story 0.2 baseline 包含 degradation_rule 表；如缺失补 migration
  - [ ] 1.3 在 `migrations/` 添加 `0001_seed_degradation_starter_rules.up.sql`：插入 2 条 starter rule（如已存在则 ON CONFLICT DO NOTHING / NOT EXISTS）
  - [ ] 1.4 校验：本地 reset SQLite + 重启 → degradation_rule 表恰好 2 行 + 全部 enabled

- [ ] **Task 2：评估引擎 evaluator**（AC: 2）
  - [ ] 2.1 在 `internal/cron/probe/evaluator.go` 实现 `Evaluator.Evaluate(ctx, channelID, latestProbe) []RuleHit`
  - [ ] 2.2 type=`consecutive_fail`：从 probe_history 取该 channel 最近 N 条，全部失败则命中
  - [ ] 2.3 type=`window_fail_count`：从 probe_history 取该 channel 最近 WindowSec 秒，统计失败数 ≥ WindowCount 则命中
  - [ ] 2.4 命中后写 audit_log（复用 Story 0.6 的 `audit.Log(ctx, entry)` 接口），不直接发起写动作
  - [ ] 2.5 单测：构造 probe_history fixture 验证 4 种边界（恰好 N / N-1 / 全成功 / 混合）

- [ ] **Task 3：探活后串接评估**（AC: 2）
  - [ ] 3.1 在 `internal/cron/probe/job.go` Tick 末尾，对刚探完的渠道列表调 `evaluator.Evaluate`
  - [ ] 3.2 RuleHit.Action=`disable` 的判定先**只**写 audit_log + 内存事件（暂不调 adminclient——留给 Story 1.3）
  - [ ] 3.3 单测：integration_test.go 验证一次完整流程（探活失败 → 命中 rule-1 → audit_log 出现 1 条）

- [ ] **Task 4：CRUD endpoint + audit middleware**（AC: 3）
  - [ ] 4.1 在 `internal/handler/degradation_rule.go` 实现 `GET/POST/PUT/DELETE /api/degradation-rules`
  - [ ] 4.2 写动作经 audit middleware（Story 0.6 的 `middleware.AuditWrite`）自动写 audit_log
  - [ ] 4.3 evaluator 加载规则时不带 TTL 缓存 ≥ 5s（保证编辑后立即生效）
  - [ ] 4.4 单测：编辑规则后立即 Evaluate，确认走新规则

- [ ] **Task 5：前端规则编辑页 + SM-C2 警告**（AC: 3, 4）
  - [ ] 5.1 在 `web/src/pages/DegradationRules/` 用 Base UI Table + Form 实现列表 + 编辑 modal
  - [ ] 5.2 提交校验：fail_count ≥ 1 + window_count ≥ 1；fail_count==1 或 window_count==1 时弹 SM-C2 警告 modal
  - [ ] 5.3 SM-C2 modal 文案严格按 PRD §SM-C2：标题"激进化规则确认"，body 列出风险，输入"我确认"才放过
  - [ ] 5.4 视觉：tailwind + Base UI；危险态用 §0.8 设计 token 中的 danger 色

- [ ] **Task 6：集成测试**（AC: 全部）
  - [ ] 6.1 baseline 测试：reset 库 + 启动 → 验证 2 条 starter rule
  - [ ] 6.2 e2e 测试：mock 一个 channel 连续 5 次失败 → audit_log 命中 rule-1
  - [ ] 6.3 前端 SM-C2 modal 用 Playwright（agent-browser）验证

## Dev Notes

### Architecture Compliance

- **FR-4 落地**：starter rule ≥ 2 条 + 探活后立即评估 + 编辑立即生效（无需重启）
- **SM-C2（counter-metric）**：不允许默认 1 次失败即禁用——前端二次确认 + baseline 默认 N=5 / M=10
- **C2**：评估器读 probe_history（自有库），不读主站 PG
- **Story 1.3 边界**：本 story 只产出 RuleHit + 写 audit_log，**不**调 adminclient.DisableChannel；防止评估和动作耦合

### Library Framework Requirements

- **GORM**：`gorm.io/gorm@v1.25.2`（主站对齐）
- **migrate 工具**：使用 Story 0.2 已选定的 migration 框架（如 `gorm.AutoMigrate` 或独立 `migrate` 工具，跟随 Story 0.2 决策）
- **前端 form**：Base UI Field + react-hook-form（架构 §Frontend Starter Decision 已选定，跟随 Story 0.1）

### File Structure Requirements

```
ops-site/
├── internal/
│   ├── cron/probe/
│   │   ├── evaluator.go        (NEW)
│   │   ├── evaluator_test.go   (NEW)
│   │   └── job.go              (UPDATE — Tick 末尾调 Evaluate)
│   ├── repo/opsdb/models/
│   │   └── degradation_rule.go (NEW)
│   ├── handler/
│   │   ├── degradation_rule.go        (NEW)
│   │   └── degradation_rule_test.go   (NEW)
│   └── server/server.go        (UPDATE — 注册 /api/degradation-rules 路由)
├── migrations/
│   └── 0001_seed_degradation_starter_rules.up.sql (NEW)
└── web/src/pages/DegradationRules/
    ├── List.tsx                (NEW)
    ├── EditModal.tsx           (NEW)
    └── ConfirmAggressiveModal.tsx (NEW — SM-C2)
```

### Testing Requirements

- 单测：evaluator 4 种边界 + handler CRUD 4 种动作（C/R/U/D）
- 集成测试：probe → evaluator → audit_log 链路
- 前端：SM-C2 modal Playwright 验证（手滑防御）

### Project Structure Notes

- 本 story 完成后 Story 1.3 才能接 RuleHit → adminclient.DisableChannel
- evaluator 仅产判定，不产副作用，便于 Story 1.3 单元化测试
- **绝对不能**在本 story 提前实现：自动禁用渠道（Story 1.3）/ 元数据比对（Story 1.4）/ 手动恢复（Story 1.5）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-1.2]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#SM-C2]（counter-metric "1 次失败即禁用"）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#C2-数据流约束]
- [Source: docs/bmad/stories-ops-site-20260602/1-1-probe-cron.md]（probe_history schema）
- [Source: docs/bmad/stories-ops-site-20260602/0-6-audit-api-and-page.md]（audit middleware）

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入）

### File List

（dev-story 阶段填入）
