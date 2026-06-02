---
storyKey: 4-2-token-audit-actions
epic: 4
story: 2
title: 令牌稽核动作（禁用 / 改额度 + 审计）
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-4.2
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/4-1-token-cross-user-query.md
  - docs/bmad/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md
  - docs/bmad/stories-ops-site-20260602/0-6-audit-api-and-page.md
  - docs/bmad/stories-ops-site-20260602/0-7-alert-dispatcher-and-config.md
---

# Story 4.2: 令牌稽核动作（禁用 / 改额度 + 审计）

Status: ready-for-dev

## Story

As a **运维成员**，
I want **在令牌列表对某令牌做禁用 / 改额度等写动作 + 留审计**，
so that **写动作走主站 admin API、ops-site 不直接写主站表（FR-16），before/after 由 ops-site 在调用前后查询拼接**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-4.2`（3 组 Given/When/Then）。

1. **AC-1（写动作走 admin API + before/after 自拼接）**
   - **Given** 用户对某令牌点击"禁用"或"改额度"
   - **When** 提交
   - **Then** ops-site 调主站 admin API 完成写动作（PUT `/api/token/?status=2` 禁用 / PUT `/api/token/` body 改额度）
   - **And** audit_log 的 before/after 由 ops-site 在调用前后查询拼接（不依赖主站返回）：
     - 调用前：sqlexecclient 查 token 当前状态作为 before
     - 调用后：sqlexecclient 查 token 新状态作为 after
     - 写 audit_log（actor=`ops-site:user:<uid>`，action=`token_disable` / `token_update_quota`）

2. **AC-2（grep 验证不存在主站 tokens 表写动作）**
   - **Given** ops-site 代码仓库
   - **When** 检查写主站表的代码路径
   - **Then** 不存在任何对 tokens 表的 UPDATE / INSERT / DELETE（C2 + FR-16 强约束）
   - **And** CI grep 脚本（Story 1.3 已建）扩展检查 `tokens` 表

3. **AC-3（admin API 失败重试 + 最终失败告警）**
   - **Given** admin API 调用失败
   - **When** 失败原因为 5xx 或超时
   - **Then** 指数退避重试最多 3 次（1s/2s/4s）；最终失败写 audit_log（action=`token_*_failed`）+ 触发告警（dedup_key=`token:<id>:write-failed`）

## Tasks / Subtasks

- [ ] **Task 1：adminclient 扩展**（AC: 1, 3）
  - [ ] 1.1 在 Story 0.4 adminclient 添加 `DisableToken(ctx, id)` / `UpdateTokenQuota(ctx, id, quota)`
  - [ ] 1.2 复用 Story 0.4 已有的 5s timeout + 重试退避（避免本 story 重写）
  - [ ] 1.3 单测：mock 主站 endpoint，分别覆盖 happy / 5xx 重试 / 全失败

- [ ] **Task 2：令牌写 endpoint**（AC: 1, 3）
  - [ ] 2.1 在 `internal/handler/token_action.go` 实现 `POST /api/tokens/:id/disable` 与 `POST /api/tokens/:id/quota`
  - [ ] 2.2 流程：
     1. before = sqlexec 查 token
     2. adminclient 调用
     3. after = sqlexec 查 token
     4. 走 audit middleware 写 audit_log（before/after JSON）
  - [ ] 2.3 失败路径：adminclient 全 3 次失败 → audit_log（action=`token_*_failed`）+ alert.Send dedup_key=`token:<id>:write-failed`
  - [ ] 2.4 校验入参：quota 必须 ≥ 0；status 必须 ∈ {1, 2, 3}

- [ ] **Task 3：CI grep 扩展**（AC: 2）
  - [ ] 3.1 在 `ops-site/scripts/check-no-mainstation-write.sh` 添加 tokens 表正则
  - [ ] 3.2 本地试跑 → 应返回 0
  - [ ] 3.3 失败用例（自我验证）：临时插入一行 `db.Exec("UPDATE tokens ...")` → 脚本应非零退出

- [ ] **Task 4：前端列表按钮**（AC: 1）
  - [ ] 4.1 在 Story 4.1 表格行末加 "禁用 / 改额度" 按钮
  - [ ] 4.2 改额度弹 modal（输入新 quota + 确认 modal 显示 before/after diff）
  - [ ] 4.3 禁用弹确认 modal："此操作会调用主站 admin API 禁用令牌，是否继续？"

- [ ] **Task 5：测试**（AC: 全部）
  - [ ] 5.1 e2e：fake admin API + 禁用流程 → audit_log before.status=1 / after.status=2
  - [ ] 5.2 e2e：fake admin API 5xx 全失败 → audit_log token_disable_failed + alert 触发
  - [ ] 5.3 grep 脚本本地试跑

## Dev Notes

### Architecture Compliance

- **FR-16**：写动作走 admin API；before/after 自查拼接
- **C2 / C3**：与 Story 1.3 共享同一规则
- **NFR-A**：成功 / 失败两路径都必须有 audit_log

### Library Framework Requirements

- **adminclient**：复用 Story 0.4（含 5s timeout + 重试退避）
- **audit middleware**：复用 Story 0.6
- **alert.Send**：复用 Story 0.7

### File Structure Requirements

```
ops-site/
├── internal/
│   ├── handler/
│   │   ├── token_action.go         (NEW)
│   │   └── token_action_test.go    (NEW)
│   └── repo/mainstation/adminclient/
│       └── adminclient.go          (UPDATE — 添加 DisableToken / UpdateTokenQuota)
├── scripts/
│   └── check-no-mainstation-write.sh (UPDATE — 增加 tokens 表正则)
└── web/src/pages/Tokens/
    ├── DisableButton.tsx           (NEW)
    └── EditQuotaModal.tsx          (NEW)
```

### Testing Requirements

- before/after 拼接的正确性必须有断言（不允许 before 与 after 相同的"假成功"）
- grep 自我验证：人为破坏后脚本必须非零退出

### Project Structure Notes

- Epic 4 至此完整：跨用户查询 + 稽核动作
- **绝对不能**在本 story 提前实现：模型测试（Epic 5）/ portal（Epic 6）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-4.2]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-16]
- [Source: docs/bmad/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md]
- [Source: docs/bmad/stories-ops-site-20260602/4-1-token-cross-user-query.md]

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入）

### File List

（dev-story 阶段填入）
