---
storyKey: 7-1-rolling-archive-cron
epic: 7
story: 1
title: 90 天滚动归档 cron
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-7.1
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md
  - docs/bmad/stories-ops-site-20260602/0-5-cron-scheduler-and-runs-view.md
---

# Story 7.1: 90 天滚动归档 cron

Status: ready-for-dev

## Story

As a **ops-site 自身**，
I want **一个月初触发的归档 cron 把 90 天前的历史类数据滚动到 `ops-site-archive-YYYYMM.db` 并从主库清理**，
so that **自有库不会无限膨胀，归档可被审计回查（C5 + PRD §6.1）；audit_log 与 secret_store 永远不归档（C5 强约束）**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-7.1`（3 组 Given/When/Then）。

1. **AC-1（月初 cron + 5 张历史表 + 90 天前数据导出 + 主库删除）**
   - **Given** 一个 cron job `archive_rotate` 注册到 §0.5 调度框架，schedule=`0 0 1 * *`（每月 1 日 00:00）
   - **When** job 触发
   - **Then** 把 5 张历史类表中 90 天前的数据导出到 `ops-site-archive-YYYYMM.db`（独立 SQLite 文件，YYYYMM 为归档时刻所在月）：
     - probe_history
     - error_aggregation
     - balance_history
     - alert_history
     - cron_run_history
   - **And** 导出成功后**才**从主库删除（事务保护：导出 + 删除是原子单元，任一失败不删主库）

2. **AC-2（audit_log + secret_store 永久保留 — 不归档不滚动）**
   - **Given** audit_log 与 secret_store 表
   - **When** 归档 job 触发
   - **Then** **不**滚动、**不**归档（永久保留，C5 强约束）
   - **And** 单测：归档前后 audit_log / secret_store 行数不变

3. **AC-3（归档文件命名 + 不参与运行时查询）**
   - **Given** 归档文件
   - **When** 检查
   - **Then** 文件名严格匹配 `ops-site-archive-YYYYMM.db` 格式（如 `ops-site-archive-202603.db`）
   - **And** 归档库不参与运行时查询（仅供事后审计）；ops-site 启动时不挂载归档库；查询接口仅访问主库

## Tasks / Subtasks

- [ ] **Task 1：archive 服务**（AC: 1, 2, 3）
  - [ ] 1.1 在 `internal/service/archive/archiver.go` 实现 `Archiver.Run(ctx, now time.Time)`
  - [ ] 1.2 流程：
     1. 计算 cutoff = now − 90d
     2. 创建 `<dataDir>/ops-site-archive-YYYYMM.db` SQLite 文件（YYYYMM 取 now）
     3. 在归档库 ATTACH + 创建 5 张表（schema 与主库一致）
     4. 对 5 张表逐一：`INSERT INTO archive.<table> SELECT * FROM main.<table> WHERE ts < cutoff`（用 GORM tx 包裹）
     5. 主库 `DELETE FROM <table> WHERE ts < cutoff`
     6. 失败回滚 + 不删归档文件（保留排查痕迹）
  - [ ] 1.3 audit_log / secret_store **不**进入流程（硬编码白名单）

- [ ] **Task 2：跨 SQLite + GORM 兼容**（AC: 1）
  - [ ] 2.1 ATTACH DATABASE 是 SQLite-specific；需要在 `glebarez/sqlite` 驱动下用 raw exec：`db.Exec("ATTACH DATABASE ? AS archive", path)`
  - [ ] 2.2 注意：ops-site 自有库默认 SQLite（架构 D5.1）；如果未来切到 PG（不在 V1 范围），归档策略需要重写——本 story **仅**支持 SQLite

- [ ] **Task 3：cron 注册**（AC: 1）
  - [ ] 3.1 `cmd/ops-site/main.go` 调 `scheduler.Register("archive_rotate", "0 0 1 * *", archiver.Run)`
  - [ ] 3.2 schedule 不可配（PRD §6.1 强约束 — 月初 00:00），仅 cutoff 天数可配（`OPS_SITE_ARCHIVE_DAYS`，默认 90）

- [ ] **Task 4：归档文件目录管理**（AC: 3）
  - [ ] 4.1 默认目录：`<OPS_SITE_DATA_DIR>/archives/`，由 .env 配置
  - [ ] 4.2 ops-site 启动时**不**挂载 archives/ 下任何文件
  - [ ] 4.3 README 说明手动挂载查询步骤（`sqlite3 ops-site-archive-202603.db`）

- [ ] **Task 5：测试**（AC: 全部）
  - [ ] 5.1 单测：fake clock = 2026-04-01 + 注入 100 行 probe_history（50 行 ts < cutoff）→ Run → 归档库出现 50 行 + 主库剩 50 行
  - [ ] 5.2 单测：audit_log + secret_store 注入 10 行 → Run → 两表行数不变 + 归档库不存在这两张表
  - [ ] 5.3 单测：模拟 INSERT 失败 → 主库不删数据 + 归档文件保留（排查用）
  - [ ] 5.4 文件名格式断言：YYYYMM 严格 6 位

## Dev Notes

### Architecture Compliance

- **C5（不滚不删 audit_log + secret_store）**：硬编码白名单，不允许通过配置绕过
- **PRD §6.1**：90 天滚动 + YYYYMM 命名
- **D5.1 部署形态**：SQLite 单文件 + ATTACH 方案

### Library Framework Requirements

- **GORM + glebarez/sqlite**：复用 Story 0.2
- **scheduler**：复用 Story 0.5
- **不引入** SQLite VACUUM 操作（避免归档过程中 DB 锁）；让自然写入复用空间

### File Structure Requirements

```
ops-site/
├── internal/service/archive/
│   ├── archiver.go              (NEW)
│   └── archiver_test.go         (NEW)
└── .env.example                 (UPDATE — OPS_SITE_ARCHIVE_DAYS / OPS_SITE_DATA_DIR)
```

### Testing Requirements

- 必须用 fake clock 验证 cutoff 计算（不能用 time.Now() 带误差）
- audit_log 不归档必须有显式测试（防止后续重构误把它加进白名单）
- 失败回滚路径必须有测试

### Project Structure Notes

- Story 7.2（月度自检）会检查归档文件存在性 — **保持文件命名 YYYYMM.db 稳定**
- **绝对不能**在本 story 提前实现：月度自检（Story 7.2）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-7.1]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#§6.1]
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#C5-数据治理]

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入）

### File List

（dev-story 阶段填入）
