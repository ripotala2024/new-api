---
storyKey: 2-2-error-dashboard-view
epic: 2
story: 2
title: 报错大屏视图（趋势图 + Top-N + 下钻）
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-2.2
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/2-1-error-aggregation-cron.md
  - docs/bmad/stories-ops-site-20260602/0-8-auth-pipeline-and-frontend-shell.md
---

# Story 2.2: 报错大屏视图（趋势图 + Top-N + 下钻）

Status: ready-for-dev

## Story

As a **运维成员**，
I want **报错大屏首屏展示 24h 错误趋势 + Top-N 渠道 + Top-N 错误码 + 错误样本下钻**，
so that **不登服务器、不写 SQL 即可判断渠道健康（FR-8 + UJ-1），团队成员到岗第一件事看大屏，30 秒内得出"今天有/没有事故"结论**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-2.2`（3 组 Given/When/Then）。

1. **AC-1（默认 24h + 时间窗切换 + 双维度趋势 + Top-N + 首屏 ≤ 2s）**
   - **Given** error_aggregation 表已被 Story 2.1 聚合 cron 写入
   - **When** 用户访问 `/dashboard`
   - **Then** 默认时间窗 24h；用户可切换 1h / 24h / 7d
   - **And** 同时渲染：
     - 渠道维度趋势图（x=时间，y=count，每条线一个 channel，仅画 Top-10）
     - 错误码维度趋势图（同上结构，每条线一个 error_code，仅画 Top-10）
     - Top-N 渠道（默认 N=10，柱状）
     - Top-N 错误码（默认 N=10，柱状）
   - **And** 首屏 ≤ 2s（NFR-2 + UX-DR8）；时间从访问 `/dashboard` 到 4 个图表全部首次渲染完成

2. **AC-2（趋势图节点点击下钻 + 虚拟滚动 + 不二次脱敏）**
   - **Given** 用户在某趋势图节点点击下钻
   - **When** 触发下钻
   - **Then** 弹 drawer / 跳路由展示对应 (channel, code, bucket) 窗口内的具体错误样本（仅展示主站日志已有字段：created_at / channel_id / type / content / user_id 等，ops-site **不**二次脱敏，[ASSUMPTION]）
   - **And** 下钻样本表格走 `@tanstack/react-virtual` 虚拟滚动（NFR-2 + UX-DR8）；单页最多 200 条

3. **AC-3（图表库 chunk + 路由级 lazy load）**
   - **Given** 图表渲染机制（架构 D4.5）
   - **When** 检查 bundle
   - **Then** 图表库（ECharts，由架构 Step 7 决策）走单独 chunk（rsbuild splitChunks）+ 路由级 dynamic import lazy load（`React.lazy(() => import('./Dashboard'))`）
   - **And** 主 bundle 不应直接 import echarts；首页（`/portal`）打开**不**触发 echarts 加载

## Tasks / Subtasks

- [ ] **Task 1：聚合查询 endpoint**（AC: 1）
  - [ ] 1.1 在 `internal/handler/dashboard.go` 实现 `GET /api/dashboard/series?window=24h&dim=channel|code&topN=10`
  - [ ] 1.2 SQL：`SELECT bucket_ts, channel_id|error_code AS dim, SUM(count) FROM error_aggregation WHERE bucket_ts > now() - window GROUP BY bucket_ts, dim ORDER BY bucket_ts`
  - [ ] 1.3 服务端先算 Top-N dim（按窗口内总 count 排序），再仅返回 Top-N dim 的时间序列（避免长尾打线）
  - [ ] 1.4 跨库兼容：`now()` 在 SQLite 用 `CURRENT_TIMESTAMP`，在 PG/MySQL 也兼容；如有差异用 Go 端计算时间戳传参

- [ ] **Task 2：Top-N endpoint**（AC: 1）
  - [ ] 2.1 在 `internal/handler/dashboard.go` 实现 `GET /api/dashboard/top?window=24h&dim=channel|code&n=10`
  - [ ] 2.2 SQL：`SELECT dim, SUM(count) AS total FROM error_aggregation WHERE bucket_ts > ? GROUP BY dim ORDER BY total DESC LIMIT n`
  - [ ] 2.3 渠道名映射：返回时附 channel_name（来自 sqlexecclient 缓存的 ChannelCache，避免每次查主站）

- [ ] **Task 3：错误样本下钻 endpoint**（AC: 2）
  - [ ] 3.1 在 `internal/handler/dashboard.go` 实现 `GET /api/dashboard/drill?channel=&code=&start=&end=&page=&pageSize=`
  - [ ] 3.2 走 sqlexecclient 查主站 logs（参数化）：`SELECT id,channel_id,type,content,user_id,created_at FROM logs WHERE channel_id=? AND created_at BETWEEN ? AND ? AND ... LIMIT ? OFFSET ?`
  - [ ] 3.3 不二次脱敏（FR-8 落地约束）；按主站既有字段直接透传

- [ ] **Task 4：前端大屏页**（AC: 1, 2, 3）
  - [ ] 4.1 在 `web/src/pages/Dashboard/index.tsx` 实现路由 `/dashboard`，用 `React.lazy` 懒加载
  - [ ] 4.2 顶部时间窗 ToggleButtonGroup（1h / 24h / 7d）+ TopN 数字选择
  - [ ] 4.3 grid 布局：上半 2 个折线图（channel / code），下半 2 个柱状图
  - [ ] 4.4 ECharts：`echarts/core` + 按需 import LineChart/BarChart/GridComponent/TooltipComponent/LegendComponent
  - [ ] 4.5 节点点击 → 弹 Drawer 调 drill endpoint，TanStack Table + react-virtual 渲染
  - [ ] 4.6 首屏性能：用 Performance API 记录从路由 mount 到 4 个图 onFinished 总耗时；在 dev 模式打印 console.log（CI 不强制）

- [ ] **Task 5：bundle 分包验证**（AC: 3）
  - [ ] 5.1 在 `rsbuild.config.ts` 加 splitChunks：`echarts` 单独 chunk
  - [ ] 5.2 build 后用 `bun run build:analyze`（或 rsbuild 内置 BundleAnalyzer）确认 echarts 不在主 bundle
  - [ ] 5.3 验证：访问 `/portal` 不加载 echarts.js；访问 `/dashboard` 才加载

- [ ] **Task 6：测试**（AC: 全部）
  - [ ] 6.1 后端 handler 单测：mock opsdb fixture 验证 series / top / drill 返回结构
  - [ ] 6.2 前端 e2e（Playwright）：访问 `/dashboard` → 4 个图渲染 → 点击节点 → drawer 出现 → 列表数据正确
  - [ ] 6.3 性能：手测首屏 ≤ 2s（条件：本机 SQLite + 24h 内 ≤ 1000 行 error_aggregation）

## Dev Notes

### Architecture Compliance

- **NFR-2**：首屏 ≤ 2s，靠"自身库已聚合 + Top-N 服务端裁剪 + 图表 lazy load"三层共同实现
- **UX-DR8**：图表 + 虚拟滚动是大数据量下的标准模式
- **D4.5**：ECharts 路由级懒加载

### Library Framework Requirements

- **图表**：`echarts@^5.5.0`（架构 Step 7 已决策）+ `echarts-for-react@^3.0.2` 或直接用 echarts/core 按需 import
- **表格虚拟滚动**：`@tanstack/react-virtual`（已在 0.1 白名单）
- **路由懒加载**：React 19 + `React.lazy` + Suspense
- **后端**：复用 Story 2.1 的 error_aggregation 表 + Story 0.3 的 sqlexecclient

### File Structure Requirements

```
ops-site/
├── internal/handler/
│   ├── dashboard.go        (NEW — 3 个 endpoint)
│   └── dashboard_test.go   (NEW)
└── web/src/pages/Dashboard/
    ├── index.tsx              (NEW — lazy entry)
    ├── ChannelTrend.tsx       (NEW)
    ├── CodeTrend.tsx          (NEW)
    ├── TopN.tsx               (NEW)
    └── DrillDrawer.tsx        (NEW — virtual scroll)
```

### Testing Requirements

- 后端：3 个 endpoint 各 1 个 happy path + 1 个边界（空数据 / 跨日 bucket）
- 前端：Playwright 1 条 e2e（Story 0-9 W0 PoC sign-off 时再补真实数据下的首屏 ≤ 2s）

### Project Structure Notes

- Story 2.3 趋势告警依赖本 story 的 error_aggregation 数据流（不直接依赖前端组件）
- **绝对不能**在本 story 提前实现：阈值告警规则（Story 2.3）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-2.2]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-8]
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#D4.5-图表懒加载]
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
