---
storyKey: 6-1-portal-browse-page
epic: 6
story: 1
title: Portal 卡片浏览页（region-tabs 形态）
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-6.1
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md
  - docs/bmad/stories-ops-site-20260602/0-8-auth-pipeline-and-frontend-shell.md
---

# Story 6.1: Portal 卡片浏览页（region-tabs 形态）

Status: ready-for-dev

## Story

As a **团队成员**，
I want **在 ops-site 首页（`/portal`）看到所有 enabled 的 portal_link，按 category 分组（顶部 TAB 切换）+ 按 display_order 排序的卡片，点击新标签页打开**，
so that **团队所有配套子系统入口收口到一个门面，无需翻钉钉历史链接（FR-1 + UJ-6 + UX-DR6）**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-6.1`（2 组 Given/When/Then）。

1. **AC-1（顶部 TAB 按 category + 当前 TAB 卡片按 display_order + 隐藏 link 不可见 + 首页 ≤ 1s）**
   - **Given** portal_link 表已有若干条记录
   - **When** 用户访问 `/portal`
   - **Then** 顶部 TAB = `portal_link.category`（去重 + 按字典序）；当前 TAB 下卡片 = 同 category 的 enabled link 按 display_order 排序
   - **And** 首页加载 ≤ 1s（V1 ≤ 50 卡片，NFR-2）；时间从导航开始到所有卡片首次渲染完成
   - **And** 隐藏（enabled=false）的 link 不出现在前端

2. **AC-2（点击新标签页打开 + 不用 iframe）**
   - **Given** 用户点击某卡片
   - **When** 触发跳转
   - **Then** 默认在新标签页打开（`<a target="_blank" rel="noopener noreferrer">`，避开 X-Frame-Options 限制，UX-DR6）
   - **And** 不使用 iframe（架构 D4.6 / UX-DR6 强约束）

## Tasks / Subtasks

- [ ] **Task 1：portal_link 表 GORM model + baseline**（AC: 1）
  - [ ] 1.1 校验 Story 0.2 已含 portal_link 表（id / name / url / category / icon / display_order / enabled / created_at / updated_at）
  - [ ] 1.2 GORM struct：`internal/repo/opsdb/models/portal_link.go`
  - [ ] 1.3 baseline migration 加 5 条 starter 卡片（号池 / 工具 / 其它 region 占位）便于演示

- [ ] **Task 2：portal 列表 endpoint**（AC: 1）
  - [ ] 2.1 在 `internal/handler/portal.go` 实现 `GET /api/portal/links`
  - [ ] 2.2 SQL：`SELECT id,name,url,category,icon,display_order FROM portal_link WHERE enabled = true ORDER BY category, display_order, id`
  - [ ] 2.3 注意跨库 boolean：用 `commonTrueVal` / GORM 抽象处理（遵循 ops-site CLAUDE.md Rule 2）
  - [ ] 2.4 服务端按 category 分组返回：`{ categories: [{ name, links: [...] }, ...] }`

- [ ] **Task 3：前端门户页**（AC: 1, 2）
  - [ ] 3.1 在 `web/src/pages/Portal/index.tsx` 实现路由 `/portal`（默认首页）
  - [ ] 3.2 顶部 Tabs（Base UI Tabs）= categories；当前 tab 下 grid 4 列卡片
  - [ ] 3.3 卡片组件：`<PortalCard name url icon />`，点击 `<a href={url} target="_blank" rel="noopener noreferrer">`
  - [ ] 3.4 icon 用 `lucide-react` 名称字符串映射；找不到 icon 用默认 `Globe`
  - [ ] 3.5 性能：列表数据用 react-query 缓存；首次加载并发跑（不阻塞 sidebar/topbar 渲染）
  - [ ] 3.6 校验：单测 + Playwright 验证 50 卡片渲染 ≤ 1s

- [ ] **Task 4：测试**（AC: 全部）
  - [ ] 4.1 后端单测：fake opsdb 注入 enabled=true/false 混合 → 仅返回 enabled
  - [ ] 4.2 前端 e2e（Playwright）：tabs 切换 + 卡片点击新标签页打开（验证 `target="_blank"`）
  - [ ] 4.3 性能（手测）：50 卡片首次加载 ≤ 1s

## Dev Notes

### Architecture Compliance

- **FR-1**：分组 + 排序 + 隐藏 link 不可见 + 首页 ≤ 1s
- **UX-DR6**：不用 iframe（避开 X-Frame-Options）
- **NFR-2**：≤ 1s

### Library Framework Requirements

- **Base UI Tabs**：复用 Story 0.8 已选定 Base UI
- **lucide-react**：已在 0.1 白名单
- **react-query**：已在 0.1 白名单

### File Structure Requirements

```
ops-site/
├── internal/
│   ├── handler/
│   │   ├── portal.go              (NEW)
│   │   └── portal_test.go         (NEW)
│   └── repo/opsdb/models/
│       └── portal_link.go         (NEW)
└── web/src/pages/Portal/
    ├── index.tsx                  (NEW)
    └── PortalCard.tsx             (NEW)
```

### Testing Requirements

- enabled=false 不可见必须有断言
- target="_blank" 必须有 e2e 断言（防止后续重构误改成 iframe / 同窗口）

### Project Structure Notes

- Story 6.2（CRUD）依赖本页结构
- portal 是默认首页（与架构 §Information Architecture 一致）；Story 0.8 frontend shell 已为此预留路由位
- **绝对不能**在本 story 提前实现：CRUD（Story 6.2）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-6.1]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-1]
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#UX-DR6]

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入）

### File List

（dev-story 阶段填入）
