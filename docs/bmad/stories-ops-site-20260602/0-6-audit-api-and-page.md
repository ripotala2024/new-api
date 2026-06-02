---
storyKey: 0-6-audit-api-and-page
epic: 0
story: 6
title: 全局审计日志（audit API + 审计页）
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-0.6
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/prd/prd-ops-site-20260602/addendum.md
  - ops-site/CLAUDE.md
  - docs/bmad/stories-ops-site-20260602/0-1-project-skeleton.md
  - docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md
  - docs/bmad/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md
  - docs/bmad/stories-ops-site-20260602/0-5-cron-scheduler-and-runs-view.md
  - ops-site/web/src/routes/__root.tsx
  - ops-site/internal/server/server.go
---

# Story 0.6: 全局审计日志（audit API + 审计页）

Status: ready-for-dev

<!-- Validation 可选；建议进 dev-story 前用 validate-create-story 跑一遍质量检查。 -->

## Story

As a **运维成员**，
I want 一个**不可绕过**的全局审计 API（`internal/audit/auditor.go` 提供 `Write(ctx, Entry)` + `actor` 工厂 `UserActor(uid)` / `AutoActor(ruleID)` / `SystemActor()` + 替换 Story 0.4/0.5 的 audit stub）+ 三维过滤的后端只读 API（`GET /api/audit-logs?actor=&object_type=&from=&to=&limit=&offset=`）+ 前端 `/audit` 页（actor / object_type / 时间窗三维过滤、分页 ≤50、before/after JSON 可展开），
so that 任何对主站的写动作（人工 + 自动）以及 ops-site 自有配置写动作（degradation_rule / alert_rule / portal_link / balance_threshold / system_config / secret_store）都可被 100% 反查（FR-21 + UX-DR11 + NFR-A）；架构 §11.1「audit 不可绕过」由本 story 通过 grep 静态扫描 + adminclient 强依赖闭环兜底；Story 0.4/0.5 留下的 stub 由本 story 接入完整实现，签名不变零回归。

## Acceptance Criteria

> 复刻自 `epics.md#Story-0.6`（4 组 Given/When/Then），并按 PRD §4.7 FR-21 字段定义 + architecture §审计写入 `audit.Entry` 结构 + UX-DR11 三维过滤 + Story 0.4/0.5 stub 替换路径拆得更细。每条都已映射到下方 Tasks。

1. **AC-1（auditor.Write 主入口 + Entry 结构严格匹配 architecture）**
   - **Given** `ops-site/internal/audit/` 包提供 `Write(ctx context.Context, entry Entry) error` 唯一对外入口
   - **When** 上层（adminclient / cron / config-write 路径）调用
   - **Then** `Entry` 字段严格按 architecture §审计写入 [Source: architecture.md L755-764]：
     - `Actor Actor`（接口类型，下方 AC-2 详述）
     - `Action string`（**强约束格式 `<resource>.<verb>`**，例 `channel.disable` / `token.disable` / `alert_rule.update` / `portal_link.create`；非该格式 → 返回 `ErrActionFormatInvalid` sentinel error）
     - `ObjectType string` + `ObjectID string`（拆开存，对应 audit_log 表 `object_type` / `object_id` 两字段；架构示例里的 `TargetID="channel:42"` 由本 story 拆解为 ObjectType="channel" + ObjectID="42"，避免前端再拆）
     - `Before any` + `After any`（auditor 内部 `common.Marshal` 成 JSON 字符串落 `before_json` / `after_json`；任一为 nil → 落空字符串而非 SQL `NULL`，便于前端展开 JSON viewer）
     - `Context map[string]any`（额外上下文：`rule_id` / `cron_job_id` / `http_status` / `duration_ms` / `caller_ip`；序列化后落 audit_log.context 字段）
   - **And** Write 失败（DB 写入失败 / JSON 序列化失败）→ 返回包装错误 `fmt.Errorf("audit failed: %w", err)`；调用方按铁律 4「audit 失败 = 整体失败」**禁止**继续后续 admin 调用（adminclient 内已实现这一约束，本 story 只需保证 auditor 自身的失败传播正确）
   - **And** Write 成功 → 落一条 `audit_log` 行，主键 id 通过返回值 `(insertedID int64, err error)` 抛回调用方，便于 alert_history / cron_run_history 反向引用 audit_log（W3 Story 3.3 / W2 Story 2.3 会用到）
   - **And** **不**对 Action / ObjectType 做白名单校验（防过度耦合后续业务）；只校验格式 + 非空

2. **AC-2（Actor 接口三种实现 + 字符串约定）**
   - **Given** `internal/audit/actor.go`
   - **When** 上层构造 actor
   - **Then** 提供 3 个工厂函数：
     - `UserActor(mainstationUserID int) Actor` — String() 返回 `ops-site:user:<id>`（人工动作，`<id>` 从 ginCtx `c.GetInt("id")` 来；ops-site 鉴权 Story 0.8 落地）
     - `AutoActor(ruleID string) Actor` — String() 返回 `ops-site:auto:<rule-id>`（自动动作；rule-id 由 `degradation_rule.id` / `alert_rule.id` / cron job 名拼），rule-id 为空时降级为 `ops-site:auto`（与 epics §Story 0.6 AC-2 一致）
     - `SystemActor() Actor` — String() 返回 `ops-site:system`（启动期/迁移/reconcile 等系统动作；不带具体 id）
   - **And** Actor 是接口（`type Actor interface { String() string; Kind() ActorKind }`），ActorKind 是 enum `user|auto|system`，便于前端按 Kind 过滤+显示徽章
   - **And** auditor.Write 内部把 `entry.Actor.String()` 落 audit_log.actor 字段；**不**接受裸字符串 actor（强制走工厂，防止 actor 字符串拼写漂移）

3. **AC-3（替换 Story 0.4/0.5 的 audit stub，签名零变更）**
   - **Given** Story 0.4 已落 `internal/audit/stub.go`、Story 0.5 已落 `internal/alert/stub.go`（**注意**：alert stub 与 audit stub 是两个不同文件，本 story 只替换 audit stub）
   - **When** 本 story 实现完整 auditor
   - **Then** 把 `stub.go` 删除，新增 `auditor.go` / `actor.go` / `entry.go` / `repo.go`，对外暴露的函数签名（`Write` / `UserActor` / `AutoActor` / `SystemActor`）**与 stub 完全一致**，让 Story 0.4 的 adminclient 与 Story 0.5 的 cron 包**不需要任何代码修改**即可换上完整实现
   - **And** 删除 Story 0.4 stub 中的 `// TODO(Story 0.6): replaced by full auditor` 注释（因为已替换完成）；新 auditor 代码顶部注释加 `// 落地路径：替换自 0-4 / 0-5 故事中的 audit stub；签名零变更，回归保证`
   - **And** **回归测试**：`cd ops-site && go test ./internal/upstream/adminclient/... && go test ./internal/cron/...` — 两个包的所有用例不修改一行测试代码全部通过；这是签名零变更的验证手段

4. **AC-4（后端只读 API：GET /api/audit-logs，三维过滤 + 分页）**
   - **Given** ops-site 后端
   - **When** 前端通过 `GET /api/audit-logs?actor=&actor_kind=&object_type=&object_id=&from=&to=&action=&limit=&offset=` 请求
   - **Then** handler 在 `internal/handler/audit/list.go`，service 在 `internal/service/audit/list.go`，repo 在 `internal/repo/opsdb/audit_log.go`（D5 五层目录铁律）
   - **And** 查询参数：
     - `actor`（可选，精确匹配；前端三维过滤的「谁」）
     - `actor_kind`（可选，user|auto|system；前端徽章过滤）
     - `object_type`（可选，前端三维过滤的「对什么」）
     - `object_id`（可选，配合 `object_type` 用；如查"channel:42"的全部历史）
     - `from` + `to`（可选，RFC3339 时间字符串；前端三维过滤的「何时」）
     - `action`（可选；前端「动作」次级过滤，UX-DR11 mention 三维但 brief 提到也支持 action 名查）
     - `limit`（默认 50，硬上限 50；超过 → 返回 `param_invalid`，与 UX-DR11「单页 ≤ 50 条」一字对齐）
     - `offset`（默认 0；分页用）
   - **And** 响应格式遵守 ops-site 后端统一 envelope：
     ```json
     {
       "success": true,
       "data": {
         "items": [
           {
             "id": 12345,
             "ts": "2026-06-02T08:30:21Z",
             "actor": "ops-site:auto:R3",
             "actor_kind": "auto",
             "object_type": "channel",
             "object_id": "42",
             "action": "channel.disable",
             "before_json": "{...}",
             "after_json": "{...}",
             "context": {"rule_id":"R3","duration_ms":840}
           }
         ],
         "total": 178,
         "limit": 50,
         "offset": 0
       }
     }
     ```
   - **And** SQL 排序固定 `ORDER BY ts DESC, id DESC`（架构 §Naming Patterns 历史类表索引 `idx_audit_log_actor_object_time(actor, object_type, ts DESC)` 兼容；ts 同秒时用 id 兜底确定性）
   - **And** 鉴权：路由挂在 Story 0.8 的 `AdminAuth` middleware 之下；本 story 用 stub middleware（透传所有请求 + 注入 `c.Set("id", 0)` `c.Set("role", common.RoleAdminUser)`）让本 story 不阻塞 Story 0.8

5. **AC-5（前端 `/audit` 页：三维过滤 + 分页 + JSON 展开）**
   - **Given** `ops-site/web/src/routes/audit/index.tsx`（route 命名遵守 architecture §Naming Patterns 前端路由 [Source: architecture.md L950]：本 story 暂用 `routes/audit/index.tsx`；架构示例 `routes/_admin/audit.tsx` 的 `_admin` 路由分组由 Story 0.8 鉴权链路落地时统一加，本 story 不提前加避免越界）
   - **When** 用户访问 `/audit`
   - **Then** 渲染顶部三维过滤条（actor 输入框 + actor_kind dropdown + object_type 输入框 + 时间窗 from/to date picker + action 输入框 + 重置按钮）+ 中部表格（列：ts / actor + kind 徽章 / object_type:object_id / action / 展开按钮）+ 底部分页器（页大小固定 50，显示 `共 <total> 条 / 第 <X> / <Y> 页`）
   - **And** 表格行点击「展开」→ 内嵌一个 JSON viewer（用 `react-json-view-lite`；本 story 把它加进 `web/package.json` 依赖白名单）展示 before_json + after_json 的 diff（before 在左、after 在右、不同字段高亮 — 用纯 CSS 高亮简易实现，不引入 monaco/diff lib 这种重依赖）
   - **And** filter 字段任一变更 → 通过 TanStack Query `useQuery` 重发 `/api/audit-logs?...`；queryKey 严格按 architecture §前端→后端 Pattern：`['audit', 'list', { actor, actor_kind, object_type, object_id, from, to, action, limit, offset }]`
   - **And** sidebar 在 Story 0.1 已落的 6 个 nav 之外**追加**「审计」入口（lucide `ScrollText` icon），路径 `/audit`；本 story 同时为 Story 0.5 的 `/cron-status` 与 Story 0.7 的 `/alert-config` 各预留 1 个 nav 占位（注释 `// TODO(Story 0.5/0.7): wire route`），便于后续 story 平滑接入
   - **And** **空态**：filter 命中 0 条 → 显示「暂无审计记录，调整筛选条件试试」+ 一个 `重置` 按钮；不显示空表格

6. **AC-6（不可绕过强约束：grep 静态扫描 + 单测）**
   - **Given** `ops-site/scripts/check_audit_not_bypassed.sh`
   - **When** 执行扫描
   - **Then** 扫描两条规则：
     1. `grep -rEn 'adminclient\.(DisableChannel|RestoreChannel|DisableToken)' --include='*.go' ops-site/cmd ops-site/internal | grep -v '_test\.go' | grep -v 'internal/upstream/adminclient/'` — 任一调用点其**前 30 行内**必须出现 `auditor.Write(` 或 `audit.Write(` 字符串（用 `awk` 上下文比对；若 adminclient 自身已经 enforce 三联，这条 check 实际上是双重保险）
     2. `grep -rEn 'opsdbRepo\.(Update|Delete|Create).*(degradationrule|alertrule|portallink|balancethreshold|systemconfig|secretstore)'` — 同上规则，必有 auditor 前置
   - **And** 任一规则命中 0 行未匹配的"裸调用" → 退出码 0；命中"裸调用" → 退出码非 0 + 输出违规文件:行号 + 提示「audit-first 强约束 §11.1 违反」
   - **And** 该脚本接入 `ops-site/scripts/build.sh`（与 0-2 / 0-4 的两个静态扫描脚本一并），release 二进制构建前必跑
   - **And** 单测在 `internal/audit/auditor_test.go`：(1) Write happy path 落库 (2) Action 格式不合法返回 `ErrActionFormatInvalid` (3) Actor 三种工厂 String() 返回字符串符合约定 (4) Before/After 为 nil 时落空字符串非 SQL NULL (5) 并发 1000 次 Write 全部成功（goroutine + WaitGroup；用 in-memory SQLite + 跑 baseline migration）— 至少 5 个用例

7. **AC-7（自动 actor 接入 cron + adminclient 既有三联）**
   - **Given** Story 0.5 cron 包已实现写动作三联（pending → call → success/failure）；Story 0.4 adminclient 已实现 disable/restore/disable_token 三联
   - **When** 本 story 替换 stub 后两个上游模块的 actor
   - **Then** cron 内部失败钩子 `AlertOnConsecutiveFailures` 调 alert.Send 时如需写 audit（V1 不写，alert 自己落 alert_history 已够；本 story 不强制 cron 失败时写 audit）→ 本 story 仅在 dev notes 留 1 条 TODO 「未来如要审计 cron 失败本身可在此扩展，V1 不在范围」
   - **And** adminclient 三联（已在 Story 0.4 落地）使用本 story 的 `audit.UserActor` / `audit.AutoActor`；本 story 在 dev notes 提供完整调用样例（含 ginCtx 取 user_id 的标准片段）便于 dev 直接抄
   - **And** **回归校验**：本 story dev-story 阶段执行后跑一次 W0 PoC K2 集成冒烟（disable + restore channel 各一次）→ audit_log 表新增 6 行（每个写动作 3 行 audit：pending/success/failure）+ actor 字段格式正确

## Tasks / Subtasks

> 每条任务标注覆盖的 AC 编号；完成顺序按列表执行；任一 task 编译失败必须先修再进下一项。

- [ ] **Task 1：audit 包骨架 + Entry / Actor 类型**（AC: 1, 2）
  - [ ] 1.1 在 `ops-site/internal/audit/` 下新增 4 个文件：`entry.go`（Entry 结构 + Action 格式校验 + sentinel errors）/ `actor.go`（Actor 接口 + 3 个工厂 + ActorKind enum）/ `auditor.go`（Write 函数 + 调用 repo）/ `errors.go`（`ErrActionFormatInvalid` / `ErrEntryEmpty` 等 sentinel）
  - [ ] 1.2 `entry.go` 定义 `Entry struct { Actor Actor; Action string; ObjectType string; ObjectID string; Before any; After any; Context map[string]any }`；`func (e Entry) Validate() error` 校验 Action 必须匹配 regex `^[a-z_]+\.[a-z_]+$`，否则返回 `ErrActionFormatInvalid`
  - [ ] 1.3 `actor.go` 定义 `type ActorKind string; const ( ActorKindUser ActorKind = "user"; ActorKindAuto ActorKind = "auto"; ActorKindSystem ActorKind = "system" )`；定义 `type Actor interface { String() string; Kind() ActorKind }`；实现 `userActor` / `autoActor` / `systemActor` 三个非导出 struct + 3 个导出工厂
  - [ ] 1.4 `auditor.go` 实现 `func Write(ctx context.Context, entry Entry) (insertedID int64, err error)`：(a) `entry.Validate()` (b) `beforeJSON, afterJSON` 用 `common.Marshal`（与主站 CLAUDE.md Rule 1 一致；nil → 空字符串） (c) `ctxJSON, _ := common.Marshal(entry.Context)` (d) 调 repo 落库 (e) 返回 id
  - [ ] 1.5 校验：`cd ops-site && go build ./internal/audit/...` 通过；`go vet ./internal/audit/...` 全绿

- [ ] **Task 2：audit_log repo 实现**（AC: 1, 4）
  - [ ] 2.1 在 `ops-site/internal/repo/opsdb/` 已有的 `audit_log.go` 基础上扩展（Story 0.2 已落 model 与 TableName，本 task 加 CRUD 函数）：
    - `func InsertAuditLog(ctx context.Context, db *gorm.DB, row *AuditLog) (int64, error)`
    - `func ListAuditLogs(ctx context.Context, db *gorm.DB, filter ListAuditLogsFilter) (items []AuditLog, total int64, err error)`
  - [ ] 2.2 `ListAuditLogsFilter` struct：`Actor *string` / `ActorKind *string` / `ObjectType *string` / `ObjectID *string` / `Action *string` / `From *time.Time` / `To *time.Time` / `Limit int` / `Offset int`；指针类型表示"未指定"，避免空字符串歧义
  - [ ] 2.3 List 内部用 GORM `Scopes` 拼条件；每个 nil 字段 → 跳过 where；ORDER BY `ts DESC, id DESC`；limit 硬上限 50（即便调用方传 100 也截到 50，多重防护）；total 走 `db.Model(&AuditLog{}).Where(scopes).Count(&total)` 单独查
  - [ ] 2.4 `actor_kind` 过滤通过 `WHERE actor LIKE 'ops-site:user:%'` / `WHERE actor LIKE 'ops-site:auto%'` / `WHERE actor = 'ops-site:system'` 实现 — 不引入额外列；这是为了 Story 0.2 schema 不再加字段（避免 schema 漂移）
  - [ ] 2.5 校验：`cd ops-site && go build ./internal/repo/opsdb/...` 通过；扫一眼 SQL 注入风险 — 所有 LIKE / WHERE 都走 GORM 参数化绑定（`db.Where("actor LIKE ?", "ops-site:user:%")`），不拼字符串

- [ ] **Task 3：删除 Story 0.4 stub + 签名零变更回归**（AC: 3）
  - [ ] 3.1 删除 `ops-site/internal/audit/stub.go`（Story 0.4 留下的占位）；`auditor.go` 完全替代它的 Write / UserActor / AutoActor / SystemActor 签名
  - [ ] 3.2 跑回归：`cd ops-site && go build ./... && go test ./internal/upstream/adminclient/... && go test ./internal/cron/...`；adminclient 与 cron 两包的所有用例**不修改一行**全绿（如有用例失败 → 是签名漂移，必须改 auditor 而非改用例；这是 AC-3 的强约束）
  - [ ] 3.3 在 `auditor.go` 顶部加注释 `// 落地路径：替换自 0-4 / 0-5 故事中的 audit stub；签名零变更，回归保证`

- [ ] **Task 4：handler + service + repo 三层 — GET /api/audit-logs**（AC: 4）
  - [ ] 4.1 在 `ops-site/internal/handler/audit/` 新建 `list.go`：`func List(svc service.AuditService) gin.HandlerFunc`，绑定 query 参数到 `ListAuditLogsRequest` struct；非法参数走 `c.JSON(400, gin.H{"success":false,"code":"param_invalid","message":...})`
  - [ ] 4.2 在 `ops-site/internal/service/audit/` 新建 `list.go`：`AuditService` 接口 + `auditService` 实现；`func (s *auditService) List(ctx, req) (resp ListAuditLogsResponse, err error)` 调 repo + 拼 envelope.data 返回
  - [ ] 4.3 在 `ops-site/internal/server/server.go` 注册路由：`auditGroup := router.Group("/api/audit-logs", middleware.AdminAuth())` → `auditGroup.GET("", auditHandler.List)`；本 story `middleware.AdminAuth` 用 stub 实现（透传 + `c.Set("id", 0)` `c.Set("role", common.RoleAdminUser)`）
  - [ ] 4.4 校验：`curl 'http://localhost:3001/api/audit-logs?limit=10'` 返回 envelope；`curl 'http://localhost:3001/api/audit-logs?limit=999'` 返回 400 + `code:param_invalid`；`curl 'http://localhost:3001/api/audit-logs?from=2026-06-01T00:00:00Z&to=2026-06-02T00:00:00Z'` 时间过滤生效

- [ ] **Task 5：前端 `/audit` 页面 + sidebar 入口**（AC: 5）
  - [ ] 5.1 在 `ops-site/web/package.json` dependencies 追加 `react-json-view-lite@^1.4.0`（轻量 JSON viewer，<10KB gzipped；与架构白名单依赖列表对齐 — 本 story 是首次新增前端依赖，dev-story 阶段需在 Completion Notes 记录）
  - [ ] 5.2 在 `ops-site/web/src/api/` 新增 `audit.ts`：定义 `AuditLogItem` / `ListAuditLogsRequest` / `ListAuditLogsResponse` TypeScript 类型；导出 `useAuditLogs(req)` 自定义 hook（包 TanStack Query `useQuery`；queryKey 按 `['audit', 'list', req]`）
  - [ ] 5.3 在 `ops-site/web/src/routes/audit/index.tsx` 实现页面：(a) 顶部 filter 条 — 用 react-hook-form 管理；onChange debounce 300ms (b) 中部表格 — 列：ts / actor + kind 徽章 / object_type:object_id / action / 展开按钮；分页器使用 Story 0.1 已经落地的 ui 组件 (c) 展开行 — 用 `react-json-view-lite` 双列展示 before/after JSON
  - [ ] 5.4 在 `ops-site/web/src/routes/__root.tsx` 的 sidebar nav 数组追加 `{ path: '/audit', label: '审计', icon: ScrollText }`；同时为 `/cron-status`（Story 0.5）与 `/alert-config`（Story 0.7）追加 nav 占位条目并加 `disabled: true`（鼠标 hover 不响应；点击不跳转）+ 注释 `// TODO(Story 0.5/0.7): enable when route lands`
  - [ ] 5.5 校验：`cd ops-site/web && bun run build` 通过；本机起 `go run ./cmd/ops-site` + `bun run dev` → 访问 `http://localhost:5173/audit` 看到表格（即便后端是空表也能正常空态展示）；filter 三维都能改 + 列表重新拉数据

- [ ] **Task 6：grep 静态扫描脚本（不可绕过强约束）**（AC: 6）
  - [ ] 6.1 写 `ops-site/scripts/check_audit_not_bypassed.sh`（`set -euo pipefail`）：实现 AC-6 的两条规则，使用 `awk` 上下文比对（拿到匹配行后回看前 30 行）
  - [ ] 6.2 把 `bash scripts/check_audit_not_bypassed.sh` 加进 `ops-site/scripts/build.sh`（与 Story 0.2 的 `check_no_automigrate.sh`、Story 0.4 的 `check_no_main_db_writes.sh` 一并）
  - [ ] 6.3 校验：脚本退出码 0；故意往 `ops-site/internal/cron/` 临时写一个裸调用 `adminclient.DisableChannel(...)` 不带 audit → 重跑脚本退出码非 0；删除测试代码后再跑 → 0；这一来回手动验证一次，写在 dev-story Completion Notes

- [ ] **Task 7：单测全覆盖**（AC: 1, 2, 4, 6）
  - [ ] 7.1 写 `ops-site/internal/audit/auditor_test.go`：(1) Write happy path 落库 + 返回 insertedID > 0 (2) Action 格式 `channel-disable`（用 `-` 而非 `.`）→ 返回 `ErrActionFormatInvalid` (3) UserActor(42).String()=="ops-site:user:42"，AutoActor("R3").String()=="ops-site:auto:R3"，AutoActor("").String()=="ops-site:auto"，SystemActor().String()=="ops-site:system" (4) Before=nil → before_json="" 而非 SQL NULL；用 `db.Raw("SELECT before_json FROM audit_log WHERE id=?", insertedID).Scan(&s)` 验证 (5) 并发 1000 次 Write 全部 err==nil + audit_log count=1000；用 in-memory SQLite + 跑 baseline migration
  - [ ] 7.2 写 `ops-site/internal/handler/audit/list_test.go`：mock service + httptest 验证：(1) limit=999 → 400 (2) 正常 query → 200 + envelope + items 长度正确 (3) 时间过滤参数透传到 service 正确
  - [ ] 7.3 校验：`cd ops-site && go test -race ./internal/audit/... ./internal/handler/audit/...` 全绿；总用例数 ≥ 8

- [ ] **Task 8：W0 PoC 集成回归冒烟**（AC: 3, 7）
  - [ ] 8.1 dev-story 阶段执行：本机起主站 PG + 主站 dev server + ops-site → 跑 disable channel + restore channel 各一次（与 Story 0.4 K2 冒烟同一流程）→ `sqlite3 ./data/ops.db 'SELECT count(*), action FROM audit_log GROUP BY action;'` 应看到至少 6 条（每写动作 3 条）+ actor 字段格式 `ops-site:user:<id>` 或 `ops-site:auto:<rule>`
  - [ ] 8.2 把 8.1 的实测输出贴到 dev-story Completion Notes（actor 字符串、count、duration_ms 等）
  - [ ] 8.3 浏览器访问 `http://localhost:3001/audit` → 看到刚才 6 条 audit_log；点击展开 → before/after JSON 正常显示；按 actor 过滤 `ops-site:user:42` → 命中行数与 SQL count 一致

- [ ] **Task 9：env / config / .env.example 增量**（AC: 4）
  - [ ] 9.1 `ops-site/internal/config/config.go` 追加 `AuditListPageSizeMax int`（默认 50；env `OPS_SITE_AUDIT_LIST_PAGE_SIZE_MAX`；硬上限校验：环境变量超过 100 也截到 50，防止 dev 误调）
  - [ ] 9.2 `ops-site/.env.example` 追加注释化条目 `# OPS_SITE_AUDIT_LIST_PAGE_SIZE_MAX=50  # GET /api/audit-logs limit hard cap, UX-DR11 spec`
  - [ ] 9.3 校验：grep `OPS_SITE_AUDIT_LIST_PAGE_SIZE_MAX` ops-site/.env.example ops-site/internal/config/config.go 至少 2 行命中

## Dev Notes

### 架构守则（必须遵守）

- **audit-first 强约束（架构 §11.1 + 铁律 4）**：写主站任何动作 + 写 ops-site 自有配置任何动作 — **必须先 audit 后调主站**；audit 失败 = 整体失败 [Source: architecture.md L767-768 + 铁律 4 L867]
- **Action 格式刚性**：`<resource>.<verb>`，例 `channel.disable` / `token.disable` / `alert_rule.update` / `portal_link.create`；不允许 camelCase / kebab / 多 dot；这是为了前端按 `.` split 拿 resource 做徽章过滤，且让 SQL `WHERE action LIKE 'channel.%'` 这类查询可读 [Source: architecture.md §审计写入 L755]
- **Actor 字符串格式**：`ops-site:user:<id>` / `ops-site:auto:<rule-id-or-empty>` / `ops-site:system`；前缀 `ops-site:` 是为了未来跨系统审计聚合时区分来源（chb 主站本身可能也写 audit_log；预留命名空间）[Source: epics.md Story 0.6 + PRD FR-21]
- **Before / After 落 JSON 字符串**：不落 SQL NULL；nil → 空字符串 ""；前端按 length>0 判断是否展开按钮可点；这是 UX-DR11 「before/after JSON 可展开查看」的兑现路径
- **`audit_log` 永久保留**（D1.2）：本 story **不**实现归档；归档归 Story 7.1 月初 R5 自检；本 story 不要顺手加 retention 字段
- **目录铁律**：handler / service / repo 三层；audit 包是「跨切关注点」而非业务域，所以 `internal/audit/` 与 `internal/handler/audit/` / `internal/service/audit/` / `internal/repo/opsdb/audit_log.go` 是 4 个不同位置 — 不要混淆 [Source: architecture.md §Component-Boundaries + 0-1 story]

### Entry / Actor / Action 字段速查（本 story 权威源）

```go
// internal/audit/entry.go
type Entry struct {
    Actor       Actor
    Action      string                  // "channel.disable" 等
    ObjectType  string                  // "channel" / "token" / "portal_link" / ...
    ObjectID    string                  // "42" / "R3" / "default"
    Before      any                     // nil | struct | map
    After       any                     // nil | struct | map
    Context     map[string]any          // {"rule_id":"R3","duration_ms":840,...}
}

// internal/audit/actor.go
type ActorKind string
const (
    ActorKindUser   ActorKind = "user"
    ActorKindAuto   ActorKind = "auto"
    ActorKindSystem ActorKind = "system"
)
type Actor interface { String() string; Kind() ActorKind }

// 3 工厂
audit.UserActor(42).String()       // "ops-site:user:42"
audit.AutoActor("R3").String()     // "ops-site:auto:R3"
audit.AutoActor("").String()       // "ops-site:auto"
audit.SystemActor().String()       // "ops-site:system"
```

### Action 命名约定速查（本 story 起步覆盖 + 留扩展位）

| 域 | 起步 Action | 例子 |
|---|---|---|
| channel | `channel.disable` / `channel.restore` / `channel.create` / `channel.update` | Story 0.4 已用 disable + restore |
| token | `token.disable` / `token.restore` / `token.update_quota` | Story 0.4 已用 disable；其余 W4 |
| portal_link | `portal_link.create` / `portal_link.update` / `portal_link.delete` | W6 |
| alert_rule | `alert_rule.create` / `alert_rule.update` / `alert_rule.delete` | W3 |
| degradation_rule | `degradation_rule.create` / `degradation_rule.update` / `degradation_rule.delete` | W1 |
| balance_threshold | `balance_threshold.update` | W3 |
| system_config | `system_config.update` | 配置面板 |
| secret_store | `secret_store.set` / `secret_store.delete` | Story 0.4 已用 |

> 本 story **不**强制把全表枚举 enum 化；保持字符串 + Action 格式校验即可，避免与各业务 epic 耦合。

### 写动作三联落地样例（接 Story 0.4 adminclient）

```go
// adminclient.DisableChannel 内部（Story 0.4 已落，本 story 仅 actor 替换）
func (c *Client) DisableChannel(ctx context.Context, id int, reason string) error {
    actor := audit.UserActor(c.adminUserID)             // 或 audit.AutoActor(ruleID)
    auditID, err := audit.Write(ctx, audit.Entry{
        Actor:      actor,
        Action:     "channel.disable",
        ObjectType: "channel",
        ObjectID:   strconv.Itoa(id),
        Before:     map[string]int{"status": prevStatus},
        After:      nil,                                  // pending 阶段还没改
        Context:    map[string]any{"reason": reason, "phase": "pending"},
    })
    if err != nil { return fmt.Errorf("audit failed: %w", err) }

    httpStart := time.Now()
    if err := c.put(ctx, "/api/channel/", model.Channel{Id: id, Status: 2}); err != nil {
        audit.Write(ctx, audit.Entry{
            Actor: actor, Action: "channel.disable", ObjectType: "channel", ObjectID: strconv.Itoa(id),
            Before: map[string]int{"status": prevStatus}, After: nil,
            Context: map[string]any{"reason": reason, "phase": "failure", "err": err.Error(), "duration_ms": time.Since(httpStart).Milliseconds(), "audit_pending_id": auditID},
        })
        return err
    }
    audit.Write(ctx, audit.Entry{
        Actor: actor, Action: "channel.disable", ObjectType: "channel", ObjectID: strconv.Itoa(id),
        Before: map[string]int{"status": prevStatus}, After: map[string]int{"status": 2},
        Context: map[string]any{"reason": reason, "phase": "success", "duration_ms": time.Since(httpStart).Milliseconds(), "audit_pending_id": auditID},
    })
    return nil
}
```

> dev-story 阶段直接抄此样例落进 `internal/upstream/adminclient/channel.go`（Story 0.4 已起骨架）；`prevStatus` 通过 sqlexecclient 查到（Story 0.3 已落）。

### audit_log 表字段映射（与 Story 0.2 schema 对齐）

| Entry 字段 | audit_log 列 | 类型 | Note |
|---|---|---|---|
| `e.Actor.String()` | `actor` | TEXT NOT NULL | 字符串约定见上文 |
| `e.Action` | `action` | TEXT NOT NULL | 格式 `<r>.<v>` |
| `e.ObjectType` | `object_type` | TEXT NOT NULL | 如 `channel` |
| `e.ObjectID` | `object_id` | TEXT | 字符串便于 `channel:42` / `R3` 混用 |
| `JSON(e.Before)` | `before_json` | TEXT | `""` 而非 NULL |
| `JSON(e.After)` | `after_json` | TEXT | `""` 而非 NULL |
| `JSON(e.Context)` | `context` | TEXT | `""` 而非 NULL |
| `time.Now().UTC()` | `ts` | DATETIME NOT NULL | 写入时强制 UTC |
| `now()` | `created_at` | DATETIME | GORM 自动 |

> Story 0.2 已建索引 `idx_audit_log_actor_object_time(actor, object_type, ts DESC)`，本 story 的 List 查询会使用此索引（actor + object_type 是前两维过滤条件）。

### 后端 API 响应契约速查

```
GET /api/audit-logs?actor=&actor_kind=&object_type=&object_id=&action=&from=&to=&limit=50&offset=0

200 OK
{
  "success": true,
  "data": {
    "items": [
      {
        "id": 12345,
        "ts": "2026-06-02T08:30:21Z",
        "actor": "ops-site:auto:R3",
        "actor_kind": "auto",
        "object_type": "channel",
        "object_id": "42",
        "action": "channel.disable",
        "before_json": "{\"status\":1}",
        "after_json": "{\"status\":2}",
        "context": {"rule_id":"R3","duration_ms":840,"phase":"success"}
      }
    ],
    "total": 178,
    "limit": 50,
    "offset": 0
  }
}

400 BadRequest（limit > 50 / time format 错）
{ "success": false, "code": "param_invalid", "message": "limit must be in [1, 50]" }
```

### 测试标准

- 后端：单测覆盖 ≥ 8 个用例（auditor 5 + handler 3）；in-memory SQLite + 跑 baseline migration；零外部依赖
- 前端：本 story 不强制单测（沿用 0-1 / 0-5 标准 — E2E 走 W0 集成冒烟）
- 集成冒烟：dev-story 阶段跑 K2 disable+restore + audit 反查（Task 8）；落 Completion Notes

### Project Structure Notes

- **不引入新顶层包**：`internal/audit/` 在 Story 0.4 已建（stub.go），本 story 替换内容，不调整目录结构
- **handler/service/repo 三层贯彻**：handler 不做业务、service 不直接 SQL、repo 不依赖 service（D5 + Naming Patterns 严格执行）
- **前端依赖白名单首次扩张**：`react-json-view-lite` 是本 story 加入的；后续 Story 如要再加前端依赖（如 chart 库）必须在 PR 描述里写"为什么不能用现有依赖"，避免依赖膨胀（NFR-6 + 架构 §Foundational-Decisions D2）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-0.6]（4 组 Given/When/Then 原文）
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-21]（audit_log 字段定义 + 不可绕过约束 + UX-DR11 三维过滤）
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#NFR-A]（任何主站写动作必须留 audit）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#审计写入]（Entry 结构 + audit-first 顺序刚性）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md L867]（铁律 4）
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md L11.1]（不可绕过强约束）
- [Source: docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md]（audit_log 表 schema baseline）
- [Source: docs/bmad/stories-ops-site-20260602/0-4-adminclient-and-secret-store.md]（audit stub + 写动作三联）
- [Source: docs/bmad/stories-ops-site-20260602/0-5-cron-scheduler-and-runs-view.md]（cron 失败钩子接 alert，本 story 不接 audit）
- [Source: ops-site/CLAUDE.md]（铁律 4）
- [Source: ops-site/internal/server/server.go]（路由注册位置）
- [Source: ops-site/web/src/routes/__root.tsx]（sidebar nav 数组扩展位置）

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入：模型 ID + 版本）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入：实现差异 / 决策 / 后续 story 应注意的事项；含 W0 PoC K2 audit 反查实测结果 + Task 6 静态扫描手动验证结果）

### File List

（dev-story 阶段填入：本 story 创建/修改的文件清单）
