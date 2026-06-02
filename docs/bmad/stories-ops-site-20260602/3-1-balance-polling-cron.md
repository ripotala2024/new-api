---
storyKey: 3-1-balance-polling-cron
epic: 3
story: 1
title: 余额轮询 cron 与 providerclient
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-3.1
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md
  - docs/bmad/stories-ops-site-20260602/0-3-sqlexec-readonly-client.md
  - docs/bmad/stories-ops-site-20260602/0-5-cron-scheduler-and-runs-view.md
---

# Story 3.1: 余额轮询 cron 与 providerclient

Status: ready-for-dev

## Story

As a **ops-site 后端**，
I want **一个每小时周期的余额轮询 cron + providerclient（按上游类型路由到不同的余额查询 endpoint）**，
so that **余额数据自动落库供前端展示（FR-10），不支持余额查询的上游显式标注 unsupported（不重复尝试也不报错）**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-3.1`（3 组 Given/When/Then）。

1. **AC-1（providerclient 按上游类型路由 + 主流上游真实余额 + unsupported 显式标注）**
   - **Given** providerclient 已实现于 `internal/upstream/providerclient/`，按上游类型（OpenAI / Claude / Azure / 其它）路由
   - **When** 调用 `providerclient.QueryBalance(ctx, channel)`
   - **Then** 主流上游返回真实余额（[ASSUMPTION]）：
     - OpenAI：`GET /v1/dashboard/billing/credit_grants` 或 `/dashboard/billing/subscription`（[ASSUMPTION] OpenAI 该 endpoint 在 2026-06 仍可用，否则 fallback `/v1/usage`）
     - Claude（Anthropic）：当前**不**对外开放余额 endpoint → source=`unsupported`
     - Azure OpenAI：通过 Azure cost management API（如配置）→ 否则 `unsupported`
   - **And** 不支持余额查询的上游显式标注 source=`unsupported`（不重复尝试也不报错）

2. **AC-2（cron 每小时 + 写 balance_history）**
   - **Given** 一个 cron job `balance_poll` 注册到 §0.5 调度框架，间隔默认每小时可配（`OPS_SITE_BALANCE_INTERVAL`）
   - **When** job 触发
   - **Then** 遍历所有 enabled 渠道（走 ChannelCache，复用 Story 1.1）
   - **And** 写入 balance_history（字段：ts / channel_id / amount / currency / source ∈ {`auto`, `unsupported`, `error`}）

3. **AC-3（上游 5xx/超时 → source=error + 不阻塞 + 不重试）**
   - **Given** 上游 5xx 或超时
   - **When** providerclient 调用失败
   - **Then** balance_history 记录 source=`error` + error_msg；不阻塞下一渠道
   - **And** **不重试**（避免对上游限流加压）；下一周期 cron 自然重试

## Tasks / Subtasks

- [ ] **Task 1：balance_history 表 GORM model + baseline 检查**（AC: 2, 3）
  - [ ] 1.1 校验 Story 0.2 baseline 已含 balance_history 表 + 索引（idx_balance_channel_ts）
  - [ ] 1.2 GORM struct：`internal/repo/opsdb/models/balance_history.go`（ID / ChannelID / Amount float64 / Currency string / Source string / ErrorMsg string / TS time.Time）

- [ ] **Task 2：providerclient 抽象 + 各上游实现**（AC: 1, 3）
  - [ ] 2.1 在 `internal/upstream/providerclient/client.go` 定义 `Provider interface { QueryBalance(ctx, channel) (BalanceResult, error) }`
  - [ ] 2.2 `BalanceResult{ Amount float64; Currency string; Source string }`
  - [ ] 2.3 实现 OpenAI provider（`openai.go`）：调 `GET {base_url}/dashboard/billing/credit_grants`，鉴权用 channel.Key；解析 total_available 字段；timeout 5s
  - [ ] 2.4 实现 Claude provider（`claude.go`）：直接返回 `BalanceResult{Source: "unsupported"}`，**不发**任何 HTTP 请求
  - [ ] 2.5 实现 Azure provider（`azure.go`）：先按"unsupported"实现兜底，后续可扩展（[ASSUMPTION] V1 不要求真实余额）
  - [ ] 2.6 工厂函数：`Resolve(channelType) Provider`，未知类型返回 unsupportedProvider
  - [ ] 2.7 单测：mock httptest server 验证每个 provider 的 happy + 5xx + timeout 三态

- [ ] **Task 3：余额轮询 cron**（AC: 2, 3）
  - [ ] 3.1 在 `internal/cron/balance/job.go` 实现 `BalanceJob.Tick(ctx)`
  - [ ] 3.2 拉 ChannelCache.GetEnabled → 遍历每个渠道 → providerclient.QueryBalance → 写 balance_history
  - [ ] 3.3 并发：worker pool，默认 8（独立于探活并发 32）
  - [ ] 3.4 错误捕获：单渠道失败仅写 source=`error`，不影响其它渠道
  - [ ] 3.5 不重试（与 AC-3 强约束一致）

- [ ] **Task 4：注册 cron + 配置**（AC: 2）
  - [ ] 4.1 `cmd/ops-site/main.go` 调 `scheduler.Register("balance_poll", "0 * * * *", balanceJob.Tick)`
  - [ ] 4.2 `.env.example` 添加 `OPS_SITE_BALANCE_INTERVAL=1h` + `OPS_SITE_BALANCE_WORKERS=8`

- [ ] **Task 5：测试**（AC: 全部）
  - [ ] 5.1 单测：3 个 provider 各 1 个 happy + 1 个 error
  - [ ] 5.2 集成测试：fake 50 个 channel（10 OpenAI / 20 Claude / 20 其它）→ Tick → balance_history 50 行 + 各 source 分布正确
  - [ ] 5.3 验证：不重试——mock 第一次 5xx，确认 only 1 次 HTTP 调用

## Dev Notes

### Architecture Compliance

- **FR-10**：每小时轮询 + 写 balance_history + unsupported 显式标注
- **C5（不波及主站 SLA）**：本 story 调用上游 API 不通过主站；不引入主站负担
- **不重试是关键设计**：避免对上游限流加压；让自然 cron 周期承担重试

### Library Framework Requirements

- **HTTP**：复用 Story 1.1 的 `net/http` + Transport 模板
- **scheduler**：复用 Story 0.5
- **ChannelCache**：复用 Story 1.1

### File Structure Requirements

```
ops-site/
├── internal/
│   ├── upstream/providerclient/
│   │   ├── client.go            (NEW — interface + factory)
│   │   ├── openai.go            (NEW)
│   │   ├── claude.go            (NEW — unsupported)
│   │   ├── azure.go             (NEW — unsupported V1)
│   │   ├── unsupported.go       (NEW — fallback)
│   │   └── *_test.go            (NEW)
│   ├── cron/balance/
│   │   ├── job.go               (NEW)
│   │   └── job_test.go          (NEW)
│   └── repo/opsdb/models/
│       └── balance_history.go   (NEW)
└── .env.example                 (UPDATE)
```

### Testing Requirements

- providerclient 是公共组件（Story 5.1 模型测试也要用 — providerclient.Call ≠ QueryBalance，但同包），保持接口稳定
- 不重试断言用调用计数（fake server）

### Project Structure Notes

- Story 5.1（模型测试）会复用 providerclient 包但加 `Call(ctx, channel, model, prompt)` 方法 — **保持包路径稳定，勿在本 story 占用 Call 命名**
- Story 3.2 / 3.3 依赖本 story 的 balance_history 数据
- **绝对不能**在本 story 提前实现：阈值分类（Story 3.2）/ 余额告警（Story 3.3）/ 模型测试 Call（Story 5.1）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-3.1]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-10]
- [Source: docs/bmad/stories-ops-site-20260602/1-1-probe-cron.md]（HTTP transport 模板 + ChannelCache）

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入）

### File List

（dev-story 阶段填入）
