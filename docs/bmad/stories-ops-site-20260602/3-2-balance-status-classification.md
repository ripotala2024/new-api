---
storyKey: 3-2-balance-status-classification
epic: 3
story: 2
title: 余额状态分类 + balance_threshold 编辑
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-3.2
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/3-1-balance-polling-cron.md
  - docs/bmad/stories-ops-site-20260602/0-6-audit-api-and-page.md
  - docs/bmad/stories-ops-site-20260602/0-8-auth-pipeline-and-frontend-shell.md
---

# Story 3.2: 余额状态分类 + balance_threshold 编辑

Status: ready-for-dev

## Story

As a **运维成员**，
I want **为每个渠道在前端配置三态余额阈值（充足 / 预警 / 不足）并按状态着色排序**，
so that **大屏一眼看到红色渠道（FR-11），状态来源时间戳与原值同时呈现避免误判**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-3.2`（2 组 Given/When/Then）。

1. **AC-1（balance_threshold CRUD + audit + 立即评估）**
   - **Given** 用户在 `/balance` 页面对某渠道设置阈值
   - **When** 提交保存
   - **Then** 写入 balance_threshold 表（channel_id PK / sufficient_min / warning_min / currency / updated_at）
   - **And** 写动作经 audit middleware → audit_log（before/after）
   - **And** 状态评估**立即**按最新阈值计算（无需等下一轮 cron）：前端拉取最新 balance_history + 最新 threshold 即时算 status

2. **AC-2（按状态着色 + 排序 + 状态来源 ts 与原值同时呈现）**
   - **Given** balance_history 最新一条数据
   - **When** 前端渲染余额列表
   - **Then** 按"不足 → 预警 → 充足"排序优先级展示，颜色按 §0.8 设计 token 中的 7 色 badge 规则（不足=red / 预警=amber / 充足=green）
   - **And** 状态来源（balance_history.ts 时间戳）与原值同时呈现（避免误判）：每行显示"$12.34（USD，2026-06-02 14:00）"

## Tasks / Subtasks

- [ ] **Task 1：balance_threshold 表 + GORM model**（AC: 1）
  - [ ] 1.1 校验 Story 0.2 baseline 含 balance_threshold；如缺失补 migration
  - [ ] 1.2 GORM struct：`internal/repo/opsdb/models/balance_threshold.go`（ChannelID uint primary_key / SufficientMin float64 / WarningMin float64 / Currency string / UpdatedAt time.Time）
  - [ ] 1.3 校验：sufficient_min > warning_min（DB 层加约束 + Go 层提交校验）

- [ ] **Task 2：余额列表 endpoint**（AC: 1, 2）
  - [ ] 2.1 在 `internal/handler/balance.go` 实现 `GET /api/balance`
  - [ ] 2.2 SQL：每个 channel 取 balance_history 最新一条 + 关联 balance_threshold 最新阈值（如无阈值则 status=`unconfigured`）
  - [ ] 2.3 跨库窗口函数：用 GORM 子查询 + ROW_NUMBER 模式或 LATERAL JOIN（PG）/ 简单 GROUP BY MAX(ts)（兼容三库）；遵循 ops-site CLAUDE.md Rule 2
  - [ ] 2.4 返回结构：`[{ channel_id, channel_name, amount, currency, ts, status, threshold }, ...]`，按 status 优先级（insufficient > warning > sufficient > unconfigured）排序

- [ ] **Task 3：状态分类函数**（AC: 1）
  - [ ] 3.1 在 `internal/service/balancestatus/classify.go` 实现 `Classify(amount, threshold) string`
  - [ ] 3.2 amount < warning_min → `insufficient`；amount < sufficient_min → `warning`；else `sufficient`
  - [ ] 3.3 单测：边界（恰好等于 warning_min / sufficient_min）+ 货币不匹配兜底

- [ ] **Task 4：threshold CRUD endpoint**（AC: 1）
  - [ ] 4.1 在 `internal/handler/balance_threshold.go` 实现 `PUT /api/balance/:channelId/threshold`
  - [ ] 4.2 走 audit middleware
  - [ ] 4.3 校验失败返回 400 + 可读错误（"sufficient_min 必须大于 warning_min"）

- [ ] **Task 5：前端余额页**（AC: 2）
  - [ ] 5.1 在 `web/src/pages/Balance/index.tsx` 实现路由 `/balance`
  - [ ] 5.2 表格 + Base UI Badge 着色：red / amber / green / gray（unconfigured）
  - [ ] 5.3 每行末尾按钮"设置阈值"→ 弹 modal 编辑（current sufficient_min / warning_min）
  - [ ] 5.4 时间戳渲染："$X.YY ({CCY}, {YYYY-MM-DD HH:mm})" 用 dayjs 本地化

- [ ] **Task 6：测试**（AC: 全部）
  - [ ] 6.1 单测：classify 边界 + 阈值未配置场景
  - [ ] 6.2 e2e：编辑阈值后 list 立即按新状态排序（无需等 cron）
  - [ ] 6.3 e2e：渲染 ts 与 amount 同行显示

## Dev Notes

### Architecture Compliance

- **FR-11**：三态阈值 + 状态着色排序 + 即时评估（无需重启）
- **NFR-A**：阈值变更必经 audit
- **UX-DR**：状态来源 ts 同时呈现避免误判

### Library Framework Requirements

- **GORM**：保持与 Rule 2 一致，避免 PG-only 函数
- **前端**：Base UI Badge + dayjs

### File Structure Requirements

```
ops-site/
├── internal/
│   ├── handler/
│   │   ├── balance.go              (NEW — list)
│   │   ├── balance_test.go         (NEW)
│   │   ├── balance_threshold.go    (NEW — PUT)
│   │   └── balance_threshold_test.go (NEW)
│   ├── service/balancestatus/
│   │   ├── classify.go             (NEW)
│   │   └── classify_test.go        (NEW)
│   └── repo/opsdb/models/
│       └── balance_threshold.go    (NEW)
└── web/src/pages/Balance/
    ├── index.tsx                   (NEW)
    └── ThresholdModal.tsx          (NEW)
```

### Testing Requirements

- classify 必须有边界测试（amount === sufficient_min / amount === warning_min 归入哪态）
- e2e 验证立即评估（编辑阈值不等 cron）

### Project Structure Notes

- Story 3.3 依赖 classify 服务做"状态跳变"判定
- **绝对不能**在本 story 提前实现：余额告警（Story 3.3）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-3.2]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-11]
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#§0.8-设计-token]

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入）

### File List

（dev-story 阶段填入）
