---
storyKey: 2-1-error-aggregation-cron
epic: 2
story: 1
title: 错误聚合 cron 与 error_aggregation 表
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-2.1
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md
  - docs/bmad/stories-ops-site-20260602/0-3-sqlexec-readonly-client.md
  - docs/bmad/stories-ops-site-20260602/0-5-cron-scheduler-and-runs-view.md
  - docs/bmad/stories-ops-site-20260602/0-7-alert-dispatcher-and-config.md
---

# Story 2.1: 错误聚合 cron 与 error_aggregation 表

Status: ready-for-dev

## Story

As a **ops-site 后端**，
I want **一个 5 分钟周期的错误聚合 cron 从主站 PG 拉取增量错误日志按渠道 × 错误码 × 时间窗聚合写入 error_aggregation 表**，
so that **报错大屏前端读自身库即可，不阻塞主站（FR-7），并把 24h 视图的渲染压力从主站日志表隔离开**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-2.1`（2 组 Given/When/Then）。

1. **AC-1（5min 周期 + 增量拉取 + 聚合写入 + 95P ≤ 30s）**
   - **Given** 一个 cron job `error_aggregation` 注册到 §0.5 调度框架，间隔默认 5 分钟可配（`OPS_SITE_ERROR_AGG_INTERVAL`）
   - **When** job 触发
   - **Then** 通过 sqlexecclient 拉取主站 `logs` 表自上次运行以来的增量错误日志（条件：`type IN ('error', 'system_error')` AND `created_at > last_watermark`）
   - **And** 按 `(channel_id, error_code, time_bucket=floor(created_at / 60s))` 聚合后写入 error_aggregation 表（字段：channel_id / error_code / bucket_ts / count / sample_message_truncated_500）
   - **And** 单次聚合作业 95P ≤ 30s（[ASSUMPTION] NFR-2）；cron_run_history 中 duration_ms 字段可观察

2. **AC-2（主站不可达时 ops-site 端记录失败 + 告警 + 不写主站）**
   - **Given** 主站 PG 不可达或返回 5xx
   - **When** 聚合 job 触发
   - **Then** ops-site 端记录失败到 cron_run_history（status=failed + error_msg）+ 触发告警（dedup_key=`cron:error_aggregation:failed`）
   - **And** 不向主站写任何数据（FR-7 强约束）；watermark 不前进，下一次 tick 重新拉取从同一时间起的增量

## Tasks / Subtasks

- [ ] **Task 1：error_aggregation 表 GORM model + watermark 表**（AC: 1）
  - [ ] 1.1 校验 Story 0.2 baseline 已含 error_aggregation 表 + 索引（idx_err_agg_bucket / idx_err_agg_channel_bucket / idx_err_agg_code_bucket）
  - [ ] 1.2 新增 `cron_watermark` 表（job_name PK / last_ts / updated_at）记录每个 cron 的 watermark
  - [ ] 1.3 GORM model：`internal/repo/opsdb/models/error_aggregation.go` + `cron_watermark.go`

- [ ] **Task 2：聚合执行器 aggregator**（AC: 1）
  - [ ] 2.1 在 `internal/cron/erroragg/aggregator.go` 实现 `Aggregator.Tick(ctx)`
  - [ ] 2.2 取 watermark：`SELECT last_ts FROM cron_watermark WHERE job_name='error_aggregation'`，无记录初始为 now() − 24h
  - [ ] 2.3 sqlexecclient 拉取主站 logs 增量（参数化 SQL：`SELECT id, channel_id, type, content, created_at FROM logs WHERE type IN (?, ?) AND created_at > ? ORDER BY created_at LIMIT 10000`）
  - [ ] 2.4 解析 error_code：从 logs.content 字符串中按规则提取（详见 ops-site CLAUDE.md 错误码解析约定，或先用兜底 `unknown`）；`time_bucket = created_at - (created_at % 60)`
  - [ ] 2.5 聚合：在内存 map[channel_id][error_code][bucket]count + sample_message
  - [ ] 2.6 批量 upsert 到 error_aggregation（GORM `OnConflict { DoUpdates: count = count + EXCLUDED.count }`，跨 SQLite/MySQL/PG 兼容）
  - [ ] 2.7 更新 watermark：取本批最大 created_at 作为新 last_ts

- [ ] **Task 3：cron 注册 + 限制单次拉取量**（AC: 1, 2）
  - [ ] 3.1 在 `cmd/ops-site/main.go` 调 `scheduler.Register("error_aggregation", "*/5 * * * *", aggregator.Tick)`
  - [ ] 3.2 单次最多拉 10000 行（避免主站 PG 压力突增）；如本批触顶则 watermark 推进到本批最大 created_at，下个 tick 立即继续
  - [ ] 3.3 为单 tick 加全局 timeout 60s（context.WithTimeout）；超时即视为失败

- [ ] **Task 4：失败处理 + 告警**（AC: 2）
  - [ ] 4.1 sqlexec 失败 / GORM 写失败 / context 超时 → 不更新 watermark + cron_run_history 记 failed + alert.Send dedup_key=`cron:error_aggregation:failed`
  - [ ] 4.2 alert payload 含错误信息 + 上次成功时间（last_ts）

- [ ] **Task 5：测试**（AC: 全部）
  - [ ] 5.1 单测：fake sqlexec 返回 N 条 logs → aggregator 聚合后 error_aggregation 行数 = 唯一 (channel,code,bucket) 数
  - [ ] 5.2 单测：fake sqlexec 返回 5xx → cron_run_history failed + watermark 不变 + alert 触发
  - [ ] 5.3 性能测试：本地 mock 1000 行 logs → Tick 耗时 ≤ 30s（NFR-2 落地）

## Dev Notes

### Architecture Compliance

- **FR-7（不写主站）**：聚合作业只读主站 logs，结果全部落自有库；任何写主站表的代码路径都违反约束
- **C2（直连主站 PG 仅只读）**：走 sqlexecclient
- **NFR-2**：5min 周期下 95P ≤ 30s；本 story 限制单 tick 拉取量 10000 行 + 60s 全局 timeout
- **D1.4 缓存策略**：watermark 即"增量游标"，无需额外缓存

### Library Framework Requirements

- **GORM Upsert**：`gorm.io/gorm` v1.25.2 已支持 `clause.OnConflict`，跨三库行为一致
- **sqlexecclient**：复用 Story 0.3
- **scheduler**：复用 Story 0.5

### File Structure Requirements

```
ops-site/
├── internal/
│   ├── cron/erroragg/
│   │   ├── aggregator.go        (NEW)
│   │   └── aggregator_test.go   (NEW)
│   └── repo/opsdb/models/
│       ├── error_aggregation.go (NEW)
│       └── cron_watermark.go    (NEW)
└── .env.example                 (UPDATE — OPS_SITE_ERROR_AGG_INTERVAL)
```

### Testing Requirements

- 三种边界：空批 / 命中触顶 10000 行 / 主站 5xx
- watermark 推进幂等性测试（同一时间窗多次 Tick 不重复 count）

### Project Structure Notes

- Story 2.2（前端大屏）依赖本 story 的 error_aggregation 表
- Story 2.3（阈值告警）依赖本 story 完成后的实时数据流
- **绝对不能**在本 story 提前实现：大屏视图（Story 2.2）/ 趋势告警规则（Story 2.3）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-2.1]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-7]
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#NFR-2]
- [Source: docs/bmad/stories-ops-site-20260602/0-3-sqlexec-readonly-client.md]
- [Source: docs/bmad/stories-ops-site-20260602/0-5-cron-scheduler-and-runs-view.md]

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入）

### File List

（dev-story 阶段填入）
