---
storyKey: 7-2-monthly-selfcheck
epic: 7
story: 2
title: R5 月度自检 cron + 兜底邮件
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-7.2
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/7-1-rolling-archive-cron.md
  - docs/bmad/stories-ops-site-20260602/0-3-sqlexec-readonly-client.md
  - docs/bmad/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md
  - docs/bmad/stories-ops-site-20260602/0-5-cron-scheduler-and-runs-view.md
  - docs/bmad/stories-ops-site-20260602/0-7-alert-dispatcher-and-config.md
---

# Story 7.2: R5 月度自检 cron + 兜底邮件

Status: ready-for-dev

## Story

As a **chb**，
I want **一个月初触发的 R5 月度自检 cron 验证 4 项关键路径（PG 连通 / admin API 连通 / 告警通道连通 / 归档完整性），任意失败走兜底邮件**，
so that **ops-site 自身的健康可被周期性回声验证（PRD §11.3 + Counter-metric SM-5），SM-5 月度自测可达率 100% 是 V1 收口标准之一**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-7.2`（3 组 Given/When/Then）。

1. **AC-1（月初 cron 4 项验证）**
   - **Given** 一个 cron job `selfcheck` 注册到 §0.5 调度框架，schedule=`0 1 1 * *`（每月 1 日 01:00，避开 archive_rotate）
   - **When** job 触发
   - **Then** 依次执行 4 项验证：
     1. **PG 连通**：sqlexecclient 调主站 PG 跑 `SELECT 1` 测试 query
     2. **admin API 连通**：adminclient 调主站 admin API 健康 endpoint（如 `/api/status`）
     3. **告警通道连通**：§0.7 告警通道分发器对每个 enabled channel 发一条测试消息（payload 标注 `[selfcheck]`，subject="ops-site 月度自检测试消息"）
     4. **归档完整性**：检查上月归档文件 `ops-site-archive-YYYYMM.db`（YYYYMM=上月）存在且非空（size > 0 且能 ATTACH 打开）

2. **AC-2（任一失败 → 兜底邮件 → 不参与 dedup → 不走通用 channels）**
   - **Given** 任一项验证失败
   - **When** 失败发生
   - **Then** 直接走**兜底邮件**（独立 SMTP 配置 `OPS_SITE_FALLBACK_SMTP_*`，不参与 dedup，绕过通用 alert_rule.channels）
   - **And** 邮件载荷含失败项 + 错误信息 + 时间戳；邮件主题：`[ops-site 月度自检失败] {YYYYMM}`
   - **And** 失败也写 cron_run_history（status=failed + error_msg 含失败项列表）

3. **AC-3（全部通过 → 不告警 + 不写 alert_history）**
   - **Given** 全部 4 项通过
   - **When** 验证完成
   - **Then** 写 cron_run_history 状态=success；不发告警；不写 alert_history
   - **And** 兜底邮件月度自测可达率 100%（SM-5 验证依据）

## Tasks / Subtasks

- [ ] **Task 1：兜底邮件发送器**（AC: 2）
  - [ ] 1.1 在 `internal/alert/fallbackmail/sender.go` 实现 `Send(ctx, subject, body string) error`
  - [ ] 1.2 SMTP 配置独立：`OPS_SITE_FALLBACK_SMTP_HOST` / `_PORT` / `_USER` / `_PASS` / `_FROM` / `_TO`（多个 to 用逗号分隔）
  - [ ] 1.3 用 `net/smtp` 标准库（避免引入 mail 三方库）；TLS 模式：STARTTLS 或 SSL 自动识别
  - [ ] 1.4 与 Story 0.7 通用 alert dispatcher 完全独立（不共享配置 / 不共享发送器）

- [ ] **Task 2：4 项验证函数**（AC: 1）
  - [ ] 2.1 在 `internal/service/selfcheck/check.go` 实现 4 个独立函数：
     - `CheckMainstationPG(ctx, sqlexecClient) error`
     - `CheckMainstationAdminAPI(ctx, adminClient) error`
     - `CheckAlertChannels(ctx, dispatcher) []ChannelResult`
     - `CheckPriorMonthArchive(ctx, dataDir, now time.Time) error`
  - [ ] 2.2 每个函数严格独立，可单独单测
  - [ ] 2.3 CheckPriorMonthArchive：
     - 计算 lastMonth = now.AddDate(0, -1, 0)
     - 文件路径 = `{dataDir}/archives/ops-site-archive-{YYYYMM}.db`
     - 检查 os.Stat 存在 + size > 0 + sqlite open + COUNT(*) ≥ 0（任一表）

- [ ] **Task 3：selfcheck 总编排**（AC: 1, 2, 3）
  - [ ] 3.1 在 `internal/service/selfcheck/runner.go` 实现 `Runner.Run(ctx, now time.Time)`
  - [ ] 3.2 串行执行 4 项 → 收集失败列表
  - [ ] 3.3 失败列表非空 → 兜底邮件 + cron_run_history failed
  - [ ] 3.4 全部通过 → cron_run_history success；**不**调用通用 alert dispatcher
  - [ ] 3.5 测试消息（CheckAlertChannels）发送结果不视为失败的硬条件——仅当所有 enabled channel 都失败才算失败（避免单个 channel down 导致月度告警风暴）；[ASSUMPTION]

- [ ] **Task 4：cron 注册**（AC: 1）
  - [ ] 4.1 `cmd/ops-site/main.go` 调 `scheduler.Register("selfcheck", "0 1 1 * *", runner.Run)`
  - [ ] 4.2 schedule 不可配（PRD §11.3 强约束）

- [ ] **Task 5：测试**（AC: 全部）
  - [ ] 5.1 单测：4 个 Check 函数各自的 happy / failed 路径
  - [ ] 5.2 单测：runner 全部成功 → cron_run_history success + 兜底邮件不发
  - [ ] 5.3 单测：runner 任一失败 → cron_run_history failed + 兜底邮件发 1 次
  - [ ] 5.4 单测：兜底邮件 SMTP 配置缺失 → fail-fast（启动期 / 调用期都校验）
  - [ ] 5.5 集成测试（手动）：跑一次 runner.Run(ctx, now) → 真实收到邮件（chb 验证 SM-5 100% 可达率的依据）

## Dev Notes

### Architecture Compliance

- **PRD §11.3**：月初自检 + 兜底邮件 + 4 项关键路径
- **SM-5（counter-metric）**：兜底邮件月度自测可达率 100% 是 V1 收口硬指标
- **C5**：兜底邮件配置不存进 audit_log / 不通过通用 dispatcher（避免单点故障级联）

### Library Framework Requirements

- **net/smtp**：Go 标准库，避免三方 mail 库
- **scheduler**：复用 Story 0.5
- **sqlexecclient / adminclient / dispatcher**：复用 Story 0.3 / 0.4 / 0.7

### File Structure Requirements

```
ops-site/
├── internal/
│   ├── alert/fallbackmail/
│   │   ├── sender.go              (NEW)
│   │   └── sender_test.go         (NEW)
│   └── service/selfcheck/
│       ├── check.go               (NEW — 4 个独立函数)
│       ├── check_test.go          (NEW)
│       ├── runner.go              (NEW)
│       └── runner_test.go         (NEW)
└── .env.example                   (UPDATE — OPS_SITE_FALLBACK_SMTP_*)
```

### Testing Requirements

- 兜底邮件 SMTP 缺失要 fail-fast（防止月度自检静默失败）
- 4 个 Check 函数独立单测，方便后续单独触发（如手动 `/api/admin/selfcheck/run`，本 story 不实现）
- 集成测试要求 chb 在 W6 前手动触发一次（V1 收口前的硬验证）

### Project Structure Notes

- Epic 7 至此完整：归档 + 自检
- 至此**全部** Epic 1-7 的 18 个 story 已 ready-for-dev；下一阶段进入 W1-W6 实施期
- **绝对不能**在本 story 提前实现：自检失败的自动恢复（V2 范围）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-7.2]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#§11.3]（R5 月度自检策略）
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#SM-5]（兜底邮件月度可达率 100%）
- [Source: docs/bmad/stories-ops-site-20260602/7-1-rolling-archive-cron.md]（归档文件命名）
- [Source: docs/bmad/stories-ops-site-20260602/0-7-alert-dispatcher-and-config.md]

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入）

### File List

（dev-story 阶段填入）
