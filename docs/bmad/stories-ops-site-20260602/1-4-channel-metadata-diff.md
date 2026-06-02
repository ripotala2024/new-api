---
storyKey: 1-4-channel-metadata-diff
epic: 1
story: 4
title: 渠道详情：系统侧 vs 上游侧元数据比对
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-1.4
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/1-1-probe-cron.md
  - docs/bmad/stories-ops-site-20260602/0-3-sqlexec-readonly-client.md
  - docs/bmad/stories-ops-site-20260602/0-8-auth-pipeline-and-frontend-shell.md
---

# Story 1.4: 渠道详情：系统侧 vs 上游侧元数据比对

Status: ready-for-dev

## Story

As a **运维成员**，
I want **在渠道详情页同时看到主站记录的渠道配置（系统侧）与最近一次成功探活拿到的上游元数据（上游侧）并标记差异**，
so that **一眼判断主站配置是否与上游真实状态对齐（FR-6 + UX-DR7），降低"主站配置漂移"导致的误判**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-1.4`（2 组 Given/When/Then）。

1. **AC-1（双栏渲染 + 三类字段比对 + 差异视觉标记）**
   - **Given** 某渠道最近一次探活成功（probe_history 中存在该 channel + source ∈ {`auto`, `manual`} + http_status 2xx + metadata_json 非空 的最新记录）
   - **When** 用户访问 `/channels/:id` 详情页
   - **Then** 页面分两栏渲染：
     - 左栏 = 主站 channels 表元数据（来自 sqlexecclient `SELECT id,name,type,base_url,models,group,priority,weight FROM channels WHERE id = ?`）
     - 右栏 = 上游元数据（来自 probe_history.metadata_json 解析）
   - **And** 至少覆盖三类字段比对：模型列表（models）、可用 region、限流配置（rate_limit / RPM / TPM 任一可得）；差异字段以视觉标记区分（UX-DR7：左侧黄色 badge "系统侧独有" / 右侧黄色 badge "上游侧独有" / 两侧不一致用红色文字 + diff icon）

2. **AC-2（上游侧字段缺失 → unavailable + 不报错）**
   - **Given** 上游侧某字段未能获取（metadata_json 缺失该 key 或解析失败）
   - **When** 渲染该字段
   - **Then** 显示为 "unavailable"（灰色文字 + tooltip "上游未返回此字段或解析失败"），不报错
   - **And** 页面整体不因部分字段缺失而失败（例如：右栏 region 缺失时左栏 region 仍正常渲染）

## Tasks / Subtasks

- [ ] **Task 1：渠道详情数据 endpoint**（AC: 1, 2）
  - [ ] 1.1 在 `internal/handler/channel_detail.go` 实现 `GET /api/channels/:id/detail`
  - [ ] 1.2 内部并行：(a) sqlexecclient 查主站 channels 表 (b) opsdb 查 probe_history 该 channel 最新成功记录
  - [ ] 1.3 返回结构：`{ system: {...}, upstream: {...}, lastProbeTS: "..." }`；upstream 字段缺失时返回 null（前端识别为 unavailable）
  - [ ] 1.4 错误处理：sqlexecclient 失败返回 502 + ops-site 错误码；probe_history 无记录返回 system + upstream=null + lastProbeTS=null

- [ ] **Task 2：metadata 解析器**（AC: 1, 2）
  - [ ] 2.1 在 `internal/cron/probe/metadata.go` 定义 `Metadata struct{ Models []string; Region string; RateLimit *RateLimit }`
  - [ ] 2.2 从 probe_history.metadata_json 反序列化；缺字段保持 zero value（不报错）
  - [ ] 2.3 上游响应解析：复用 prober 已采集的 OpenAI `/v1/models` / Claude `/v1/models` JSON 字段（Story 1.1 已落地 metadata_json）

- [ ] **Task 3：前端详情页**（AC: 1, 2）
  - [ ] 3.1 在 `web/src/pages/ChannelDetail/index.tsx` 实现路由 `/channels/:id`
  - [ ] 3.2 双栏布局：CSS grid `grid-cols-2 gap-6`；左栏标题"系统侧（主站）"，右栏"上游侧（最近一次探活：{lastProbeTS}）"
  - [ ] 3.3 字段比对组件 `<DiffField label name systemValue upstreamValue />`：
     - 两侧相等 → 普通文字
     - 两侧都有但不等 → 红色文字 + diff icon
     - 仅一侧有 → 另一侧 "—"，存在的一侧打 "系统侧独有 / 上游侧独有" badge
     - 上游侧 null → 显示 "unavailable" 灰色 + tooltip
  - [ ] 3.4 模型列表用 chip cloud（模型多时虚拟滚动）；region 单值；RateLimit 嵌套展示 RPM/TPM/CONCURRENT

- [ ] **Task 4：单测 + 前端 snapshot**（AC: 全部）
  - [ ] 4.1 后端：handler 单测 mock sqlexec + opsdb，覆盖 4 种场景（双侧齐全 / 上游缺 region / 上游全缺 / 主站不存在）
  - [ ] 4.2 前端：`<DiffField>` 单元测试（react-testing-library）覆盖 5 种渲染态
  - [ ] 4.3 Playwright 验证 unavailable tooltip + 差异红色高亮

## Dev Notes

### Architecture Compliance

- **FR-6**：三类字段比对（模型列表 / region / 限流配置）+ 差异视觉标记 + unavailable 兜底
- **UX-DR7**：差异用色彩 + badge 而非纯文字，方便瞥一眼判断
- **C2**：主站元数据走 sqlexecclient（只读）

### Library Framework Requirements

- **前端**：复用 Story 0.8 已选定的 React 19 + Base UI + Tailwind；不引入额外 diff 库
- **图标**：`lucide-react`（已在 0.1 白名单）

### File Structure Requirements

```
ops-site/
├── internal/
│   ├── handler/
│   │   ├── channel_detail.go        (NEW)
│   │   └── channel_detail_test.go   (NEW)
│   └── cron/probe/
│       └── metadata.go              (NEW)
└── web/src/pages/ChannelDetail/
    ├── index.tsx                    (NEW)
    ├── DiffField.tsx                (NEW)
    └── DiffField.test.tsx           (NEW)
```

### Testing Requirements

- 后端 4 场景 + 前端 5 渲染态 + e2e 1 用例（Playwright）
- e2e 仅覆盖 unavailable + 红色差异高亮两条 UX-DR7 关键交互

### Project Structure Notes

- Story 1.5（手动探活按钮）会在本页加按钮，**勿在本 story 提前实现**
- DiffField 是公共组件，Story 4.2 令牌差异可考虑复用（但本 story 不为复用做抽象）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-1.4]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-6]
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#UX-DR7]
- [Source: docs/bmad/stories-ops-site-20260602/1-1-probe-cron.md]（probe_history.metadata_json 来源）

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入）

### File List

（dev-story 阶段填入）
