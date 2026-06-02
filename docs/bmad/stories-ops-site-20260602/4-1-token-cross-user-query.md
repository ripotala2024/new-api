---
storyKey: 4-1-token-cross-user-query
epic: 4
story: 1
title: 令牌跨用户查询页
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-4.1
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/0-3-sqlexec-readonly-client.md
  - docs/bmad/stories-ops-site-20260602/0-8-auth-pipeline-and-frontend-shell.md
---

# Story 4.1: 令牌跨用户查询页

Status: ready-for-dev

## Story

As a **运维成员**，
I want **在 `/token` 页面按用户 / 状态 / 额度区间 / 创建时间窗过滤主站全部令牌**，
so that **跨用户视角排查异常额度（FR-15 + UJ-4），客服反馈"某用户额度异常"时能定位问题**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-4.1`（3 组 Given/When/Then）。

1. **AC-1（走 SqlExecAPI 只读 + 分页 + 优雅降级）**
   - **Given** 用户在 `/token` 页面输入过滤条件（user_id / status / quota_min/max / created_at_start/end）
   - **When** 提交查询
   - **Then** 通过 sqlexecclient 走 SqlExecAPI 只读模式查询（**不**直接 SELECT 主站 PG）
   - **And** 分页返回，单页 ≤ 200 条；总条数大时（> 10000）优雅降级（前端给出 "结果过多请缩小范围" 提示，仅返回 count + 前 200 条）

2. **AC-2（敏感字段脱敏遵循主站策略）**
   - **Given** 含敏感字段（如 token 全文）
   - **When** 渲染列表
   - **Then** 遵循主站 admin 已有的脱敏策略，ops-site **不增加**可见性（NFR-S）
   - **And** 默认仅展示 token 前 8 + 后 4 字符（与主站 admin 一致）；明文需要二次点击 reveal（同主站行为）

3. **AC-3（虚拟滚动 + 首屏 ≤ 2s）**
   - **Given** 表格走 `@tanstack/react-virtual`
   - **When** 单页 200 条数据渲染
   - **Then** 滚动流畅，首屏 ≤ 2s

## Tasks / Subtasks

- [ ] **Task 1：令牌查询 endpoint**（AC: 1, 2）
  - [ ] 1.1 在 `internal/handler/token_query.go` 实现 `GET /api/tokens`
  - [ ] 1.2 入参：user_id / status / quota_min / quota_max / created_start / created_end / page / page_size（默认 page_size=50，最大 200）
  - [ ] 1.3 走 sqlexecclient 参数化 SQL：`SELECT id,user_id,name,key,status,remain_quota,used_quota,created_time FROM tokens WHERE ... ORDER BY created_time DESC LIMIT ? OFFSET ?`
  - [ ] 1.4 同时拉总数（COUNT(*)），如 > 10000 → 标记 truncated=true，仅返回前 200 条
  - [ ] 1.5 跨库兼容：参数化 SQL；遵循 ops-site CLAUDE.md Rule 2（注意 `user_id` / `created_time` 在 PG 用 `"user_id"` 引号视情况）

- [ ] **Task 2：脱敏函数**（AC: 2）
  - [ ] 2.1 在 `internal/service/tokenmask/mask.go` 实现 `Mask(key string) string`
  - [ ] 2.2 规则与主站 admin 一致：长度 < 12 → 全脱；否则 prefix 8 + "..." + suffix 4
  - [ ] 2.3 单测覆盖（短/标准/超长）

- [ ] **Task 3：前端令牌页**（AC: 1, 3）
  - [ ] 3.1 在 `web/src/pages/Tokens/index.tsx` 实现路由 `/token`
  - [ ] 3.2 顶部 Filter Form：user_id（带主站用户搜索 autocomplete）/ status / quota range / 时间范围
  - [ ] 3.3 表格走 `@tanstack/react-table` + `@tanstack/react-virtual`
  - [ ] 3.4 列：ID / user_id (+username) / name / key（脱敏 + reveal） / status / remain/used / created_time
  - [ ] 3.5 truncated=true 时顶部红色 banner："结果过多请缩小范围（仅展示前 200 条）"

- [ ] **Task 4：reveal 交互**（AC: 2）
  - [ ] 4.1 reveal 不调主站，仅前端取数据库已返回的明文（主站 admin 已经把脱敏决策放在了字段层；ops-site 不重新决策）
  - [ ] 4.2 reveal 操作不写 audit_log（与主站 admin 行为对齐 — admin 看令牌不计入审计）

- [ ] **Task 5：测试**（AC: 全部）
  - [ ] 5.1 后端单测：fake sqlexec 注入 100 行 → 过滤 / 分页正确
  - [ ] 5.2 后端单测：注入 11000 行 → truncated=true + 仅 200 条
  - [ ] 5.3 前端单测：Mask 函数 + 表格渲染 200 行 不卡顿
  - [ ] 5.4 e2e（Playwright）：filter + 翻页 + reveal

## Dev Notes

### Architecture Compliance

- **FR-15**：分页 ≤ 200 + 总条数大时降级
- **NFR-S**：脱敏不增加可见性
- **C2**：走 sqlexecclient

### Library Framework Requirements

- **sqlexecclient**：复用 Story 0.3
- **前端表格**：`@tanstack/react-table` + `@tanstack/react-virtual`（已在 0.1 白名单）

### File Structure Requirements

```
ops-site/
├── internal/
│   ├── handler/
│   │   ├── token_query.go        (NEW)
│   │   └── token_query_test.go   (NEW)
│   └── service/tokenmask/
│       ├── mask.go               (NEW)
│       └── mask_test.go          (NEW)
└── web/src/pages/Tokens/
    ├── index.tsx                 (NEW)
    ├── FilterForm.tsx            (NEW)
    └── TokenTable.tsx            (NEW)
```

### Testing Requirements

- 必须验证 truncated 降级路径
- 脱敏单测覆盖 boundary（key 长度恰好 12 / 11）
- 不写主站表的 grep 检查复用 Story 1.3 脚本

### Project Structure Notes

- Story 4.2（令牌写动作）依赖本页的 reveal/编辑入口
- **绝对不能**在本 story 提前实现：禁用 / 改额度（Story 4.2）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-4.1]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-15]
- [Source: docs/bmad/stories-ops-site-20260602/0-3-sqlexec-readonly-client.md]

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入）

### File List

（dev-story 阶段填入）
