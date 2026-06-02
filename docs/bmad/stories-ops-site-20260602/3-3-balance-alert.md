---
storyKey: 3-3-balance-alert
epic: 3
story: 3
title: 余额预警告警（跳变即时 + 长期停留重提醒）
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-3.3
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/3-1-balance-polling-cron.md
  - docs/bmad/stories-ops-site-20260602/3-2-balance-status-classification.md
  - docs/bmad/stories-ops-site-20260602/0-7-alert-dispatcher-and-config.md
---

# Story 3.3: 余额预警告警（跳变即时 + 长期停留重提醒）

Status: ready-for-dev

## Story

As a **运维成员**，
I want **余额状态从"充足/预警"跳到"不足"或长时间停留在"不足"时被告警通道通知**，
so that **闭环到充值或停用决策（FR-12 + UJ-3），不依赖人去翻余额页面**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-3.3`（2 组 Given/When/Then）。

1. **AC-1（状态跳变即时告警 + dedup_key 去抖）**
   - **Given** 同一渠道连续两次 balance_history 跨过阈值（前一条 status ∈ {`sufficient`, `warning`}，后一条 status=`insufficient`）
   - **When** 状态从"充足/预警"跳到"不足"
   - **Then** 即时通过 §0.7 alert.Send 发告警，载荷含渠道名 + 当前余额 + 阈值
   - **And** dedup_key=`balance:<channel_id>:<status>`，去抖窗内只发一次

2. **AC-2（长期停留 insufficient → 默认 6h 重提醒）**
   - **Given** 某渠道状态长时间停留在"不足"
   - **When** 时间累积达到可配频率（默认 6 小时，`OPS_SITE_BALANCE_REMINDER_INTERVAL`）
   - **Then** 重提醒一次，写 alert_history
   - **And** 重提醒 dedup_key=`balance:<channel_id>:insufficient:reminder`，间隔到点才允许下一次

## Tasks / Subtasks

- [ ] **Task 1：跳变检测器**（AC: 1）
  - [ ] 1.1 在 `internal/cron/balance/transition.go` 实现 `TransitionDetector.Detect(ctx)`
  - [ ] 1.2 对每个 channel 取 balance_history 最近 2 条 + balance_threshold 算 status 序列
  - [ ] 1.3 复用 Story 3.2 `balancestatus.Classify`
  - [ ] 1.4 检测：prev ∈ {sufficient, warning}, curr == insufficient → 调 alert.Send dedup_key=`balance:<id>:insufficient`

- [ ] **Task 2：长期停留重提醒**（AC: 2）
  - [ ] 2.1 在 `internal/cron/balance/reminder.go` 实现独立 cron job `balance_reminder_tick`，间隔 30 min（保证 ≤ 重提醒间隔精度）
  - [ ] 2.2 取所有当前 status=`insufficient` 的 channel
  - [ ] 2.3 查 alert_history 该 channel + dedup_key=`balance:<id>:insufficient:reminder` 的最近一条 → 间隔已超 6h → alert.Send
  - [ ] 2.4 dedup_key=`balance:<channel_id>:insufficient:reminder`，节流由 alert dispatcher dedup_window_sec 控制（取 6h）

- [ ] **Task 3：cron 串接**（AC: 1）
  - [ ] 3.1 在 Story 3.1 balanceJob.Tick 末尾调 `transition.Detect(ctx)`，避免独立 cron 与轮询数据竞争
  - [ ] 3.2 错误隔离：detect 失败不影响 polling 主流程

- [ ] **Task 4：alert payload**（AC: 1, 2）
  - [ ] 4.1 跳变 payload：`{ channelName, channelID, amount, currency, threshold:{sufficient,warning}, transition:"warning→insufficient", ts }`
  - [ ] 4.2 重提醒 payload：`{ channelName, channelID, amount, currency, sinceTS, hoursStuck, ts }`
  - [ ] 4.3 渠道名走 ChannelCache（避免每次查主站）

- [ ] **Task 5：测试**（AC: 全部）
  - [ ] 5.1 单测：transition 各种 prev/curr 组合（s→i / w→i / i→i / s→s / s→w）→ 仅 s→i 与 w→i 触发告警
  - [ ] 5.2 单测：reminder 在 6h 间隔生效（fake clock）
  - [ ] 5.3 e2e：mock balance_history 注入跳变 → alert 触发 + alert_history 出现 1 行

## Dev Notes

### Architecture Compliance

- **FR-12**：跳变即时 + 长期停留重提醒
- **D2 dedup**：dedup_key 是公共契约，Story 0.7 dispatcher 负责实际去抖
- **不引入额外 state 表**：transition 状态从 balance_history + classify 即时算出

### Library Framework Requirements

- **alert dispatcher**：复用 Story 0.7
- **balancestatus**：复用 Story 3.2
- **scheduler**：复用 Story 0.5

### File Structure Requirements

```
ops-site/
├── internal/cron/balance/
│   ├── transition.go        (NEW)
│   ├── transition_test.go   (NEW)
│   ├── reminder.go          (NEW)
│   ├── reminder_test.go     (NEW)
│   └── job.go               (UPDATE — 串接 transition)
└── .env.example             (UPDATE — OPS_SITE_BALANCE_REMINDER_INTERVAL)
```

### Testing Requirements

- transition 5 种状态组合必须全部覆盖
- reminder 用 fake clock 模拟 6h 间隔（避免 sleep）

### Project Structure Notes

- Epic 3 至此完整：轮询 → 分类 → 告警三段闭环
- **绝对不能**在本 story 提前实现：令牌跨用户稽核（Epic 4）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-3.3]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-12]
- [Source: docs/bmad/stories-ops-site-20260602/3-1-balance-polling-cron.md]
- [Source: docs/bmad/stories-ops-site-20260602/3-2-balance-status-classification.md]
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
