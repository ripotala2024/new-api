---
storyKey: 2-3-error-trend-alert-rule
epic: 2
story: 3
title: 错误趋势告警阈值规则
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-2.3
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/2-1-error-aggregation-cron.md
  - docs/bmad/stories-ops-site-20260602/0-6-audit-api-and-page.md
  - docs/bmad/stories-ops-site-20260602/0-7-alert-dispatcher-and-config.md
---

# Story 2.3: 错误趋势告警阈值规则

Status: ready-for-dev

## Story

As a **运维成员**，
I want **在前端定义错误趋势阈值规则（如"渠道 X 在 5min 内错误率 > 30%"）并接入告警通道**，
so that **不依赖人盯大屏也能在错误率超阈值时被动接收（FR-9），抖动期内只发一次（防告警风暴）**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-2.3`（2 组 Given/When/Then）。

1. **AC-1（前端规则 CRUD + audit 中间件 + 抖动期默认 15min）**
   - **Given** 用户在 `/dashboard/alert-rules` 创建一条阈值规则
   - **When** 提交保存
   - **Then** 写入 alert_rule 表（type=`error_trend`，含 channel_id 可选 / error_code 可选 / window_sec 默认 300 / threshold_count 或 threshold_rate 之一 / dedup_window_sec 默认 900）
   - **And** 写动作经 audit middleware → audit_log（before/after JSON）
   - **And** 抖动期默认 15min（dedup_window_sec=900）可配；前端表单显式给出"防告警风暴"提示

2. **AC-2（聚合周期完成立即评估 + 命中告警 + dedup_key 防风暴）**
   - **Given** Story 2.1 错误聚合 cron 完成本周期写入
   - **When** 立即触发该规则评估（同步 / 异步均可，优先在 aggregator.Tick 末尾同步触发简化串接）
   - **Then** 命中后通过 §0.7 alert.Send 发送告警，载荷含渠道名 + 错误码 + 采样错误样本（取最近一条 logs.content 截断 500）+ 时间窗 + 规则 ID
   - **And** dedup_key=`error_trend:<rule_id>`，抖动期内重复命中只发一次（防告警风暴）

## Tasks / Subtasks

- [ ] **Task 1：alert_rule 表扩展（type=error_trend）**（AC: 1）
  - [ ] 1.1 校验 Story 0.7 已建 alert_rule 表，type 字段已支持枚举扩展
  - [ ] 1.2 补字段（如缺失）：window_sec / threshold_count / threshold_rate / dedup_window_sec / target_channel_id / target_error_code（PG/MySQL 用 ALTER TABLE ADD COLUMN，SQLite 同样支持 ADD COLUMN）
  - [ ] 1.3 注意：跨三库兼容遵循 ops-site CLAUDE.md Rule 2

- [ ] **Task 2：error_trend 评估器**（AC: 2）
  - [ ] 2.1 在 `internal/cron/erroragg/trend_evaluator.go` 实现 `TrendEvaluator.Evaluate(ctx)`
  - [ ] 2.2 加载所有 enabled 的 alert_rule type=`error_trend`
  - [ ] 2.3 对每条规则：从 error_aggregation 查 `WHERE bucket_ts > now()-window_sec AND (channel_id=? OR ?='') AND (error_code=? OR ?='')` 求 SUM(count)
  - [ ] 2.4 threshold_count 模式：SUM > threshold_count 即命中
  - [ ] 2.5 threshold_rate 模式：需要总流量基线（[ASSUMPTION]：从主站 logs 统计该 channel 同窗口的总请求数；走 sqlexecclient）→ rate = errors / total > threshold_rate 即命中
  - [ ] 2.6 命中 → `alert.Send(ctx, AlertPayload{ DedupKey: fmt.Sprintf("error_trend:%d", ruleID), ... })`
  - [ ] 2.7 alert dispatcher 自身负责 dedup（Story 0.7 已实现）；本 story 仅传 dedup_key

- [ ] **Task 3：aggregator 串接 trend_evaluator**（AC: 2）
  - [ ] 3.1 在 Story 2.1 aggregator.Tick 末尾调 `trendEval.Evaluate(ctx)`（不单开 cron，避免数据竞争）
  - [ ] 3.2 错误隔离：trend_evaluator 失败不影响 aggregator 主流程，仅记 cron_run_history.context.trend_eval_error

- [ ] **Task 4：CRUD endpoint**（AC: 1）
  - [ ] 4.1 在 `internal/handler/alert_rule.go` 实现 `GET/POST/PUT/DELETE /api/alert-rules?type=error_trend`
  - [ ] 4.2 走 audit middleware
  - [ ] 4.3 校验：threshold_count / threshold_rate 必填其一；window_sec ∈ [60, 3600]；dedup_window_sec ≥ window_sec

- [ ] **Task 5：前端规则编辑页**（AC: 1）
  - [ ] 5.1 在 `web/src/pages/Dashboard/AlertRules/` 实现列表 + 编辑 modal
  - [ ] 5.2 表单字段：name / target_channel_id（可空 = 全渠道）/ error_code（可空）/ window_sec / threshold_type（count/rate）/ threshold / dedup_window_sec / channels（告警通道勾选，复用 Story 0.7 通道列表）
  - [ ] 5.3 显式提示文案："防告警风暴：抖动期内同一规则只会发送一次告警"

- [ ] **Task 6：测试**（AC: 全部）
  - [ ] 6.1 单测：构造 fixture（error_aggregation + alert_rule）→ Evaluate → alert.Send 被调用 1 次 + dedup_key 正确
  - [ ] 6.2 单测：dedup window 内连续命中 2 次 → alert.Send 仅触发 1 次（验证 dispatcher dedup 实际生效）
  - [ ] 6.3 e2e：前端创建规则 → 触发 aggregator → 告警通道收到测试消息（用 mock webhook server）

## Dev Notes

### Architecture Compliance

- **FR-9**：规则定义 + 命中告警 + 防风暴 dedup
- **D2 跨切关注点**：alert dispatcher dedup_key 是公共契约，本 story 仅传 key 不重复实现 dedup
- **C2**：threshold_rate 模式拉总流量走 sqlexecclient
- **NFR-A**：规则 CRUD 必经 audit middleware

### Library Framework Requirements

- **alert dispatcher**：复用 Story 0.7 的 `internal/alert/dispatcher`
- **audit middleware**：复用 Story 0.6
- **sqlexecclient**：复用 Story 0.3

### File Structure Requirements

```
ops-site/
├── internal/
│   ├── cron/erroragg/
│   │   ├── trend_evaluator.go        (NEW)
│   │   └── trend_evaluator_test.go   (NEW)
│   └── handler/
│       ├── alert_rule.go             (UPDATE — 扩展 type=error_trend 支持)
│       └── alert_rule_test.go        (UPDATE)
└── web/src/pages/Dashboard/AlertRules/
    ├── List.tsx                      (NEW)
    └── EditModal.tsx                 (NEW)
```

### Testing Requirements

- 必须覆盖 dedup_window 实际生效的测试（fake clock 两次命中只发一次）
- threshold_rate 模式需要 total 基线，单测用 fake sqlexec 注入 1000 总请求 / 400 错误验证 0.4 > 0.3 命中

### Project Structure Notes

- Epic 2 至此完整：聚合 → 大屏 → 告警，三段闭环
- **绝对不能**在本 story 提前实现：余额监控（Epic 3）/ 令牌稽核（Epic 4）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-2.3]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-9]
- [Source: docs/bmad/stories-ops-site-20260602/0-7-alert-dispatcher-and-config.md]
- [Source: docs/bmad/stories-ops-site-20260602/2-1-error-aggregation-cron.md]

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入）

### File List

（dev-story 阶段填入）
