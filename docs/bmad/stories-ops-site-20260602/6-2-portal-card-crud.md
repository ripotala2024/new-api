---
storyKey: 6-2-portal-card-crud
epic: 6
story: 2
title: Portal 卡片管理（CRUD + 校验 + 审计）
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-6.2
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/6-1-portal-browse-page.md
  - docs/bmad/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md
  - docs/bmad/stories-ops-site-20260602/0-6-audit-api-and-page.md
---

# Story 6.2: Portal 卡片管理（CRUD + 校验 + 审计）

Status: ready-for-dev

## Story

As a **运维成员**，
I want **在 `/portal/admin` 新增 / 编辑 / 禁用 portal_link 卡片**，
so that **配套系统的门户可被持续维护（FR-2），name 必填 / url 校验合法 + secret 不进 url 字段明文**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-6.2`（3 组 Given/When/Then）。

1. **AC-1（新增校验 + 经 audit middleware）**
   - **Given** 用户提交新增 portal_link
   - **When** 校验输入
   - **Then** name 必填；url 校验为合法 http(s) URL（`url.Parse` + scheme ∈ {http, https}）；非法输入拒绝并给出可读错误
   - **And** 写动作经 audit middleware → audit_log（before=null / after=新记录 JSON）

2. **AC-2（编辑 / 禁用 + 立即生效 + audit）**
   - **Given** 用户编辑或禁用某 portal_link
   - **When** 提交
   - **Then** 写动作经 audit middleware → audit_log（before=旧记录 / after=新记录 JSON）
   - **And** 禁用后立即不在 §6.1 浏览页可见（无需重启进程；通过让 §6.1 的 GET endpoint 不缓存或带 ≤ 5s TTL 实现）

3. **AC-3（secret 不进 url 等业务字段明文）**
   - **Given** secret 字段（若 portal_link 含访问密钥）
   - **When** 检查表结构
   - **Then** secret 不进 portal_link.url 等业务字段明文（NFR-S 强约束）；如需密钥跳转走 secret store 引用（Story 0.4）
   - **And** 表单层校验：url 中含明显 secret 模式（`?token=xxx` / `?key=xxx`）时弹警告 modal 提示走 secret store

## Tasks / Subtasks

- [ ] **Task 1：CRUD endpoint**（AC: 1, 2）
  - [ ] 1.1 在 `internal/handler/portal_admin.go` 实现 `POST/PUT/DELETE /api/portal/links`
  - [ ] 1.2 走 audit middleware（Story 0.6）
  - [ ] 1.3 入参校验：name 长度 1-64 / url 必填且合法 http(s) / category 长度 1-32 / display_order 非负整数 / icon 长度 ≤ 32
  - [ ] 1.4 删除（DELETE）实际为软删（enabled=false），保留行便于审计回查

- [ ] **Task 2：URL 合法性校验**（AC: 1）
  - [ ] 2.1 在 `internal/service/urlvalidator/validate.go` 实现 `Validate(url string) error`
  - [ ] 2.2 用 `net/url` 解析，scheme 必须是 http/https，host 不能为空
  - [ ] 2.3 单测：覆盖 happy / 无 scheme / ftp / 空字符串 / IDN 边界

- [ ] **Task 3：secret 模式检测**（AC: 3）
  - [ ] 3.1 在 `internal/service/urlvalidator/secret_pattern.go` 实现 `LooksLikeSecret(url string) bool`
  - [ ] 3.2 正则匹配 query string 中的 `token=` / `key=` / `apikey=` / `secret=` / `Bearer `（path/query 都查）
  - [ ] 3.3 仅前端做 warning（让用户决定），不强制拒绝（避免误拦合法用例如带 share token 的内部链接）

- [ ] **Task 4：浏览页缓存 invalidate 钩子**（AC: 2）
  - [ ] 4.1 在 Story 6.1 endpoint 上加 ≤ 5s TTL 内存缓存
  - [ ] 4.2 写动作（CRUD）后调 `cache.Invalidate("portal_links")`
  - [ ] 4.3 单测：编辑后再 GET → 立即返回新结果

- [ ] **Task 5：前端管理页**（AC: 1, 2, 3）
  - [ ] 5.1 在 `web/src/pages/Portal/Admin/index.tsx` 实现路由 `/portal/admin`（auth 限制 admin role）
  - [ ] 5.2 表格 + 编辑 modal（name / url / category / icon / display_order / enabled）
  - [ ] 5.3 url 输入 onBlur 调 LooksLikeSecret → 命中弹警告 modal："url 中疑似含密钥，建议走 secret store 引用，仍然提交吗？"
  - [ ] 5.4 删除按钮二次确认（即软删）

- [ ] **Task 6：测试**（AC: 全部）
  - [ ] 6.1 单测：urlvalidator 5 种边界
  - [ ] 6.2 单测：LooksLikeSecret 4 种 pattern
  - [ ] 6.3 e2e：新增 → 立即在 §6.1 浏览页出现；禁用 → 立即不可见（验证 cache invalidate）
  - [ ] 6.4 e2e：url 含 token=xxx → 警告 modal 出现

## Dev Notes

### Architecture Compliance

- **FR-2**：CRUD + 校验 + 审计 + 立即生效
- **NFR-S**：secret 不进 url 明文（前端预警，不强制拒绝）
- **NFR-A**：所有写动作经 audit middleware

### Library Framework Requirements

- **audit middleware**：复用 Story 0.6
- **secret store**：复用 Story 0.4（本 story 不直接调用，仅前端 warning 引导）
- **前端**：复用 Story 6.1 已建路由结构

### File Structure Requirements

```
ops-site/
├── internal/
│   ├── handler/
│   │   ├── portal_admin.go              (NEW)
│   │   └── portal_admin_test.go         (NEW)
│   └── service/urlvalidator/
│       ├── validate.go                  (NEW)
│       ├── secret_pattern.go            (NEW)
│       └── *_test.go                    (NEW)
└── web/src/pages/Portal/
    ├── Admin/
    │   ├── index.tsx                    (NEW)
    │   └── EditModal.tsx                (NEW)
    └── api/cache.ts                     (UPDATE — 5s TTL invalidate)
```

### Testing Requirements

- urlvalidator 必须有 IDN / 边界（空字符串）测试
- LooksLikeSecret 不强制拒绝是 V1 决策，单测中显式断言"返回 true 时仍能写入"
- cache invalidate e2e 强校验

### Project Structure Notes

- Epic 6 至此完整：浏览 + 管理
- **绝对不能**在本 story 提前实现：归档 cron（Story 7.1）/ 月度自检（Story 7.2）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-6.2]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-2]
- [Source: docs/bmad/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md]
- [Source: docs/bmad/stories-ops-site-20260602/0-6-audit-api-and-page.md]
- [Source: docs/bmad/stories-ops-site-20260602/6-1-portal-browse-page.md]

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入）

### File List

（dev-story 阶段填入）
