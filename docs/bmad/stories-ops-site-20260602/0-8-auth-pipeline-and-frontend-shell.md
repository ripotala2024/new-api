---
storyKey: 0-8-auth-pipeline-and-frontend-shell
epic: 0
story: 8
title: 鉴权链路与前端外壳
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-0.8
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/prd/prd-ops-site-20260602/addendum.md
  - ops-site/CLAUDE.md
  - docs/bmad/stories-ops-site-20260602/0-1-project-skeleton.md
  - docs/bmad/stories-ops-site-20260602/0-6-audit-api-and-page.md
  - middleware/auth.go
  - controller/user.go
  - router/api-router.go
  - ops-site/internal/server/server.go
  - ops-site/internal/server/middleware.go
  - ops-site/web/src/routes/__root.tsx
  - ops-site/web/src/styles/tokens.css
  - ops-site/web/src/styles/global.css
---

# Story 0.8: 鉴权链路与前端外壳

Status: ready-for-dev

<!-- Validation 可选；建议进 dev-story 前用 validate-create-story 跑一遍质量检查。 -->

## Story

As a **运维成员**，
I want 复用主站 admin 登录的鉴权链路（ops-site 后端 `internal/server/middleware/auth.go` 把请求 `Authorization` header / cookie session 透传到主站 `GET /api/user/self`，带 60s 本地缓存防雪崩；非 admin 角色 → 403；token 失效 → 401 + 前端跳主站登录 + 登录回跳）+ 沿用原型设计语言的前端外壳（Story 0.1 已落首版骨架；本 story 在其上做 sidebar 8 项 nav 定型 / 6 子路由占位定型 / 设计 token 数字化 / 401 全局拦截 / sidebar 之外的运维子页 `_admin/{cron-status,audit,alert-config,sql-templates}` 占位 + UJ-1 跳转策略），
so that 不引入二套登录系统（D2.1）；视觉与原型一致（UX-DR1/2/3/4/5）；6 业务页 + 4 运维子页可被 W1-W7 持续填充而不再返工外壳；W0 PoC K6（真实主站用户登录 → 调 ops-site `/api/v1/portal-links` 200 + audit_log actor=`ops-site:user:<uid>` 正确）由本 story 兑现；Epic 0 收尾铺路。

## Acceptance Criteria

> 复刻自 `epics.md#Story-0.8`（4 组 Given/When/Then），并按 architecture §D2.1 + §鉴权流程 §817-821 + UX-DR1/2/4/5 + W0 PoC K6 + Story 0.1 已落基线拆得更细。每条都已映射到下方 Tasks。

1. **AC-1（后端 auth middleware：透传主站 /api/user/self + 60s 缓存 + 401/403 envelope）**
   - **Given** `ops-site/internal/server/middleware/auth.go`（**注意**：Story 0.1 已落 `internal/server/middleware.go` 平铺；本 story 把 auth 单独拆到 `middleware/auth.go` 子文件，与 RequestID / CORS 同级 — 不动 Story 0.1 已有 `RequestIDMiddleware` / `CORSMiddleware` 函数签名）
   - **When** 受保护路由请求进入
   - **Then** middleware 流程：(a) 提取凭据 — 优先 `Authorization: Bearer <access_token>` header 与 `New-Api-User: <uid>` header；其次 cookie session（透传 `session_id` cookie，由主站 sessions middleware 解 — ops-site 与主站同源时此路径生效，跨域走 access_token 路径）(b) **缓存命中检查**：以 `<token-or-cookie-hash>` 为 key 查 `sync.Map`，TTL 60s 内的 cache hit → 直接 `c.Set` 用户字段进 ginCtx 后 `c.Next()` (c) **缓存穿透**：HTTP GET `${OPS_SITE_MAIN_STATION_URL}/api/user/self`，header 透传 `Authorization` + `New-Api-User`（或 `Cookie`）；超时 3s（不是 5s — 鉴权链路要更激进） (d) 主站返回 200 + `success=true` 且 `data.role >= 10`（admin role，[Source: common/constants.go L194 RoleAdminUser=10]）→ 缓存 60s + `c.Set("id", data.id)` / `c.Set("username", ...)` / `c.Set("role", ...)` (e) 主站返回 401 / `success=false` → 写 401 envelope `{success:false, code:"unauthorized", message:"main station auth failed"}` + `c.Abort()` (f) 主站返回 200 但 `data.role < 10` → 写 403 envelope `{success:false, code:"role_forbidden", message:"admin role required"}` + `c.Abort()`
   - **And** 缓存 TTL 通过 env `OPS_SITE_AUTH_CACHE_TTL_SEC`（默认 60，下限 0 即关闭、上限 300）可调；缓存通过 `sync.Map` + 后台 goroutine 每 30s 扫一次清过期项（避免内存泄漏）
   - **And** 主站 `/api/user/self` 调用本身的错误（连接失败 / 5xx / parse 错）→ middleware 返 502 envelope `{success:false, code:"main_station_unreachable", message:"..."}` + `c.Abort()`；这种"工具不可用"与"鉴权失败"区分对待（前端可以分别提示）
   - **And** **不可绕过路径**：所有 `/api/v1/**` 路由必须挂这个 middleware；通过 grep 静态扫描兜底（Task 7）：检查 `internal/server/router_v1.go` 的所有 `apiV1.GET/POST/PUT/DELETE` 调用上方必须有 `apiV1.Use(middleware.MainStationAuth())` 或 group 级生效；空缺 → 静态扫描非 0 退出

2. **AC-2（前端 401/403 全局拦截 + 跳主站登录 + 回跳）**
   - **Given** 前端 `web/src/lib/http.ts`（axios instance）+ TanStack Query 全局 onError
   - **When** 任意 API 调用返回 401 / 403
   - **Then** axios interceptor 全局捕获：(a) 401 → `window.location.href = "${OPS_SITE_MAIN_STATION_URL}/login?redirect=" + encodeURIComponent(window.location.href)`（跳主站登录 + 把当前 ops-site URL 编码成 redirect 参数，登录成功后回跳；主站 Login 函数已支持 `redirect` query 参数，详见 [Source: controller/user.go]，本 story 不修改主站，只配合现有约定） (b) 403 → 渲染 `<RoleForbiddenPage>` 全屏占位（不跳转，因为用户已登录但角色不够；显示"需要 admin 角色 / 联系管理员"提示 + 主站个人中心链接）
   - **And** **TanStack Query 全局 onError**：`QueryClient.defaultOptions.queries.retry: (count, e) => e.status>=500 && count<3`（4xx 不重试 — 包括 401，避免 retry 时反复跳转）
   - **And** 401 跳转**只在用户实际访问受保护路由时触发**；首页 `/` 与 `/auth/forbidden` 路由本身不要求登录（避免无限跳转死循环）
   - **And** 跳转前用 `sonner.toast.warning("登录已失效，正在跳转主站登录...")` 1.5s，避免无提示突兀跳走（NFR-2 友好度）

3. **AC-3（前端外壳：sidebar 8 nav + 4 运维子页占位定型，沿用 Story 0.1 设计 token）**
   - **Given** Story 0.1 已落 `web/src/routes/__root.tsx`（sidebar+topbar 三段布局 + 6 个业务 nav）+ `web/src/styles/tokens.css` / `global.css`
   - **When** 本 story 在外壳上扩展
   - **Then** sidebar nav 升级为 **2 段共 8 项**：
     - 业务段（6 项，复用 Story 0.1）：Portal / 渠道管理 / 报错大屏 / 余额监控 / 令牌管理 / 模型测试
     - **运维段（2 项，本 story 新增）**：cron 状态（→ `/_admin/cron-status`）、审计（→ `/_admin/audit`）；**alert-config 与 sql-templates 占位但默认折叠在"更多"二级菜单**（避免 sidebar 长度超过两屏；`_admin` URL 前缀架构 §1181 明文）
   - **And** 新增 4 个运维子路由占位文件 `web/src/routes/_admin/{cron-status,audit,alert-config,sql-templates}/index.tsx`（仅 `<h1>{页面名} (placeholder)</h1>`，业务 epic 自己填充）；**注意**：`_admin` 是 TanStack Router 的 layout 段（前缀下划线 = pathless layout group），需在 `web/src/routes/_admin.tsx` 落一个 layout 文件渲染 `<Outlet/>` + 顶部加一个"运维子页"次级标题，而不是和业务页混在 main 区
   - **And** Story 0.1 落的 `tokens.css` 调色板检查升级 — 本 story 强约束**所有 nav 项 hover/active 视觉**严格走原型 `号池入口.html` 同款（sidebar nav active = `bg-color-primary-100 text-color-primary-700 border-l-2 border-color-primary-600`，CC-9 + UX-DR2）；变更走 `tokens.css` 不写 inline className 颜色
   - **And** 7 色 badge（degradation 红 / warn 橙 / ok 绿 / info 蓝 / muted 灰 / accent 紫 / brand 蓝紫）的 CSS variables 命名稳定 — 后续 W1 渠道管理 / W2 报错大屏直接 `bg-(--ops-color-badge-degradation)`，不再调色板返工

4. **AC-4（UJ-1 跳转策略落地：portal 卡片"新标签页"打开 + region tabs 形态占位）**
   - **Given** 架构 §149 明确 PRD §4.1 portal 跳转**默认新标签页**（不是 iframe）
   - **When** 本 story 落 `/portal` 占位
   - **Then** `/portal/index.tsx` 渲染 region-tabs 形态占位（顶部 3 tab：默认 / 国内 / 海外；下方网格区域空白 placeholder）；tab 切换通过 search param `?region=` 实现，URL 直达友好（UX-DR3）
   - **And** 占位卡片渲染最小 `<a href="https://example.com" target="_blank" rel="noopener noreferrer">` — `rel="noopener noreferrer"` 是安全约束（防 `window.opener` 反向操控），写进 ESLint 规则 `react/jsx-no-target-blank` 自动校验
   - **And** 本 story 仅落 region-tabs 静态形态 + 1 个 hardcoded 占位卡片；**真实 portal_link CRUD 与 region 数据**留给 Epic 6 Story 6.1 / 6.2

5. **AC-5（W0 PoC K6 端到端冒烟：真实主站登录 → ops-site 调用 → audit 正确）**
   - **Given** 本机起主站（dev mode + admin 用户已注册）+ 起 ops-site
   - **When** 浏览器流程：
     1. 访问 `http://localhost:3000/`（主站）→ 登录 admin 账号 → 拿到 cookie session
     2. 访问 `http://localhost:3001/portal`（ops-site）→ 同源 cookie 透传 → ops-site middleware 校 main station `/api/user/self` → 200
     3. ops-site 前端用 access_token 调 `GET /api/v1/portal-links` → 200（返回空 list 也算）
     4. 检查 ops-site 的 `audit_log` 表：`SELECT * FROM audit_log WHERE actor LIKE 'ops-site:user:%' ORDER BY id DESC LIMIT 1`
   - **Then** audit_log 顶部记录的 `actor` 字段精确匹配 `ops-site:user:<主站admin用户的id>`；`object_type='portal_link'` 或本 story 接受**任意**只读 read-list 操作的审计 — 因 GET /portal-links 是只读，本 story 接受**只对受保护路由的"鉴权通过事件"自动写一条 `auth.success` 类型的轻量审计**（避免每次 GET 都写真审计；这是审计噪声防火墙），audit_log 一行 `action=auth.success / object_type=session / object_id=<request_id>` 即满足 K6 判据
   - **And** 跨域 cookie 不通时（`OPS_SITE_PORT` ≠ 主站端口且未在主站 CORS 白名单）→ 改走 access_token + `New-Api-User` header 路径，K6 用例同样跑通
   - **And** Token 失效场景：手动 expire access_token → 浏览器再访问 → 前端 sonner 提示 + 跳主站登录 → 登录回跳 ops-site → 自动恢复

6. **AC-6（middleware/auth.go 单测 + 前端 401 拦截 e2e）**
   - **Given** `ops-site/internal/server/middleware/auth_test.go` + `web/src/lib/http.test.ts`
   - **When** 跑测试套件
   - **Then** 后端单测至少 6 用例：
     1. 主站 200 + role=10 + 有 cache → cache hit 跳过 HTTP
     2. 主站 200 + role=10 + 无 cache → HTTP 一次 + 写 cache + c.Next()
     3. 主站 200 + role=1（普通用户）→ 403 envelope
     4. 主站 401 → 401 envelope + 不写 cache
     5. 主站 5xx / timeout → 502 envelope
     6. 缺失 Authorization 与 cookie → 401 envelope
   - **And** 前端测试用 `vitest` + `msw` mock fetch；至少 3 用例：401 触发 `window.location.href` 跳转、403 触发 `<RoleForbiddenPage>` 渲染、500 触发 sonner 红色 toast
   - **And** 用例都用 `httptest.NewServer` mock 主站 `/api/user/self` 端点；零真实主站依赖，CI 内可跑过

7. **AC-7（不可绕过强约束 + grep 静态扫描）**
   - **Given** ops-site 后端代码仓库
   - **When** 执行 `bash scripts/check_auth_middleware.sh`
   - **Then** 脚本扫描 `internal/server/router_v1.go`（或等价文件）所有 `apiV1.GET|POST|PUT|DELETE` 调用，**断言**这些调用必须在 `apiV1.Use(middleware.MainStationAuth())` 或子 group `*.Use(middleware.MainStationAuth())` 之后；任一路由未挂载 → 脚本非 0 退出
   - **And** 同时扫描 `internal/server/middleware/auth.go` 不引入 `gorm.io/gorm` 或 `database/sql`（auth middleware 不应直接读 DB；用户信息只来自主站 /api/user/self 接口；缓存只在内存）— 命中即非 0 退出
   - **And** 脚本接进 `bash scripts/build.sh` 前置步骤（Story 0.2 已建立的静态扫描接入模式）

## Tasks / Subtasks

> 每条任务标注覆盖的 AC 编号；完成顺序按列表执行；任一 task 编译失败必须先修再进下一项。

- [ ] **Task 1：后端 auth middleware（主站透传 + 60s cache）**（AC: 1）
  - [ ] 1.1 在 `ops-site/internal/server/middleware/` 下新增 `auth.go`（如 Story 0.1 已平铺，则把 RequestID / CORS 一并迁到 `middleware/` 子目录，保持 import path 整洁）
  - [ ] 1.2 实现 `func MainStationAuth() gin.HandlerFunc`：包含 cache 实例 `var authCache sync.Map`、cache 项类型 `cacheEntry struct { user UserInfo; expireAt time.Time }`、UserInfo struct `{ Id int; Username string; Role int }`
  - [ ] 1.3 实现 cache 后台清理 goroutine `go cleanAuthCache(ttl)`：每 30s 扫一次 sync.Map 删除 `expireAt < now()` 项
  - [ ] 1.4 实现主站 `/api/user/self` HTTP 调用：`http.Client{Timeout: 3*time.Second}`、透传 `Authorization` + `New-Api-User` 或 `Cookie`、解析响应 `{success, data:{id, username, role, ...}}`
  - [ ] 1.5 实现错误分支：401 / 403 / 502 / 500 各自 envelope；`c.Abort()` 不让请求穿到 handler
  - [ ] 1.6 写 `auth.go` 顶部注释：`// 落地路径：D2.1 复用主站 admin 登录；不引入二套登录系统；缓存防雪崩 60s`

- [ ] **Task 2：后端 router_v1 接入 auth middleware**（AC: 1, 7）
  - [ ] 2.1 在 `internal/server/server.go` 中新增 `apiV1 := router.Group("/api/v1"); apiV1.Use(middleware.MainStationAuth())`；后续所有业务 handler 都挂在 apiV1 上
  - [ ] 2.2 临时占位：`apiV1.GET("/portal-links", func(c *gin.Context) { c.JSON(200, gin.H{"success": true, "data": []any{}}) })`（仅供 K6 冒烟用，业务 epic 自己替换）
  - [ ] 2.3 校验：`go build ./...` + 手动 curl `http://localhost:3001/api/v1/portal-links` → 401（无 token）；带 token → 200

- [ ] **Task 3：前端 axios + TanStack Query 全局拦截**（AC: 2）
  - [ ] 3.1 写 `web/src/lib/http.ts`：`axios.create({ baseURL: "/api/v1", withCredentials: true })`；request interceptor 注入 `Authorization` header（如本地有 access_token 则用，否则走 cookie）；response interceptor 401 → 跳主站登录、403 → 跳 `/auth/forbidden`、5xx → toast
  - [ ] 3.2 写 `web/src/main.tsx` 中的 `QueryClient.defaultOptions.queries.retry: (count, e) => e.status>=500 && count<3` + 全局 onError → toast
  - [ ] 3.3 写 `web/src/routes/auth/forbidden.tsx`：`<RoleForbiddenPage>` 全屏占位，含主站个人中心链接 + i18n 文案
  - [ ] 3.4 校验：`bun run typecheck` + 手动模拟 401 → 浏览器跳 `${OPS_SITE_MAIN_STATION_URL}/login?redirect=...`；模拟 403 → 渲染 ForbiddenPage

- [ ] **Task 4：sidebar 8 nav + 4 运维子路由占位**（AC: 3）
  - [ ] 4.1 修改 `web/src/routes/__root.tsx`：sidebar 拆 2 段（业务 6 项 + 运维 2 项）；运维段标题"运维"+ 灰字小标
  - [ ] 4.2 新增 `web/src/routes/_admin.tsx`：layout 文件，渲染 `<Outlet/>` + 顶部"运维子页"次级标题
  - [ ] 4.3 新增 4 个占位 `web/src/routes/_admin/{cron-status,audit,alert-config,sql-templates}/index.tsx`，每个 `<h1>{页面名} (placeholder)</h1>`
  - [ ] 4.4 校验：`bun run dev` + 浏览器访问 `/_admin/cron-status` 等 4 个 URL → 渲染 `<Outlet/>` + 占位文案

- [ ] **Task 5：portal region-tabs 占位 + UJ-1 跳转策略**（AC: 4）
  - [ ] 5.1 修改 `web/src/routes/portal/index.tsx`：渲染 3 个 tab（默认/国内/海外）+ 1 个 hardcoded 占位卡片 `<a href="https://example.com" target="_blank" rel="noopener noreferrer">示例链接</a>`
  - [ ] 5.2 tab 切换：`useSearch()` 拿 `region` query → 切换内容；URL 直达 `/portal?region=overseas` 友好
  - [ ] 5.3 ESLint 配置：在 `eslint.config.js` 加 `react/jsx-no-target-blank: ['error', { allowReferrer: false, enforceDynamicLinks: 'always' }]`
  - [ ] 5.4 校验：`bun run lint` 全绿；手动改一个 `<a target="_blank">` 缺 `rel` → lint 报错

- [ ] **Task 6：单测覆盖（后端 + 前端）**（AC: 6）
  - [ ] 6.1 写 `internal/server/middleware/auth_test.go`：覆盖 AC-6 的 6 个用例；用 `httptest.NewServer` 起本地 mock 主站；`go test ./internal/server/middleware/...` 全过
  - [ ] 6.2 写 `web/src/lib/http.test.ts`：覆盖 401/403/500 三个用例；`bun run test` 全过
  - [ ] 6.3 集成到 CI（如 Story 0.1 已建 Makefile / build.sh）

- [ ] **Task 7：grep 静态扫描脚本**（AC: 7）
  - [ ] 7.1 写 `ops-site/scripts/check_auth_middleware.sh`：扫描 `internal/server/router_v1.go` 或 `server.go` 中所有 `apiV1.{GET|POST|PUT|DELETE}` 调用必须在 `apiV1.Use(middleware.MainStationAuth())` 之后
  - [ ] 7.2 同时扫 `auth.go` 不含 `gorm.io/gorm` / `database/sql`
  - [ ] 7.3 接进 `scripts/build.sh` 前置步骤（与 Story 0.2 / 0.6 静态扫描合并执行）

- [ ] **Task 8：W0 PoC K6 端到端冒烟脚本**（AC: 5）
  - [ ] 8.1 写 `ops-site/scripts/smoke_w0_k6.sh`：依赖本机已起主站（dev）+ ops-site；脚本流程见 AC-5 步骤 1-4；最终 SQL 验证 audit_log 顶部一条 actor 匹配
  - [ ] 8.2 K6 通过判据：actor LIKE `ops-site:user:%` 且 user_id 与主站登录用户匹配；audit_log 行数 ≥ 1
  - [ ] 8.3 dev-story 阶段执行人记录手动浏览器流程实测结果到 Completion Notes

- [ ] **Task 9：env / config / .env.example 增量**（AC: 1）
  - [ ] 9.1 `internal/config/config.go` 新增字段：`AuthCacheTTLSec int`（env `OPS_SITE_AUTH_CACHE_TTL_SEC`，默认 60，下限 0 上限 300）
  - [ ] 9.2 `MainStationAuthEndpoint string`（env `OPS_SITE_MAIN_STATION_AUTH_ENDPOINT`，默认 `/api/user/self`，便于主站若有自定义 endpoint 时不写死）
  - [ ] 9.3 同步追加到 `ops-site/.env.example` + ops-site CLAUDE.md「关键 env 变量」段（追加 2 行）
  - [ ] 9.4 校验：`go build ./...` 通过；`grep -nE 'OPS_SITE_AUTH' .env.example` 命中 2 行

## Dev Notes

### 架构守则（必须遵守）

- **D2.1 复用主站登录**：不引入二套登录系统；ops-site auth middleware **只**做透传 + 缓存，**不**自己存用户表 [Source: architecture.md L384-388]
- **缓存防雪崩 60s**：每请求都打主站会把主站打挂；60s 缓存是架构 §820 明文 [Source: architecture.md L820]
- **5 层目录铁律**：本 story 后端只动 `server/middleware/auth.go`，**不**碰 handler / service / repo / upstream（鉴权是横切关注点，独立成 middleware 子目录）
- **前端 `lib/notify` / `lib/confirm`**：401 跳转前的 toast 必须走 `lib/notify`（Story 0.1 已建立）；禁用 `window.alert` / `window.confirm`（铁律 8 + ESLint 规则） [Source: architecture.md L825-852]
- **审计 actor 命名**：`ops-site:user:<id>` 严格按 Story 0.6 AC-2 工厂 `audit.UserActor(uid)` 构造；ginCtx 里的 `c.GetInt("id")` 来自本 story 落的 auth middleware [Source: 0-6-audit-api-and-page.md AC-2]

### auth middleware 调用链（含 cache 路径）

```
请求进入 → middleware.MainStationAuth()
  ├─ 提取凭据（Authorization / Cookie）
  │
  ├─ cache 命中？(60s TTL)
  │   ├─ 是 → c.Set(id/username/role) → c.Next()
  │   └─ 否 → 调主站 /api/user/self（HTTP timeout 3s）
  │           ├─ 200 + success=true + role>=10 → 写 cache + c.Set + c.Next()
  │           ├─ 200 + role<10            → 403 envelope + Abort
  │           ├─ 401 / success=false      → 401 envelope + Abort
  │           └─ 5xx / timeout / parse-err → 502 envelope + Abort
  │
  └─ ginCtx 里的 id/username/role 由 audit.UserActor(c.GetInt("id")) 接住
```

> **不变量**：c.GetInt("id") **必有值**当请求穿过 auth middleware 后；下游 handler 不需要再判 nil（与 Story 0.6 audit 工厂的强假设一致）。

### 主站 /api/user/self 响应契约（本 story 权威源）

```json
GET /api/user/self
Authorization: Bearer <access_token>
New-Api-User: <user_id>

→ 200
{
  "success": true,
  "message": "",
  "data": {
    "id": 42,
    "username": "admin",
    "display_name": "Admin",
    "role": 10,        // 10=admin, 100=root, 1=common（[Source: common/constants.go L193-195]）
    "status": 1,
    "email": "...",
    "group": "default",
    ...
  }
}

→ 401 (token 失效)
{
  "success": false,
  "message": "auth: access token invalid"
}
```

### 前端外壳目录结构（Story 0.1 基线 + 本 story 增量）

```
ops-site/web/src/
├── routes/
│   ├── __root.tsx                    # Story 0.1 落；本 story 修改 sidebar 8 nav
│   ├── index.tsx                     # Story 0.1 落
│   ├── auth/forbidden.tsx            # 本 story 新增（403 全屏占位）
│   ├── portal/index.tsx              # Story 0.1 落 placeholder；本 story 升级 region-tabs
│   ├── channel|dashboard|balance|token|modeltest/index.tsx  # Story 0.1 占位（不动）
│   └── _admin.tsx                    # 本 story 新增（layout）
│       ├── cron-status/index.tsx     # 本 story 新增 placeholder
│       ├── audit/index.tsx           # 本 story 新增 placeholder
│       ├── alert-config/index.tsx    # 本 story 新增 placeholder
│       └── sql-templates/index.tsx   # 本 story 新增 placeholder
├── lib/
│   ├── http.ts                       # 本 story 新增（axios + interceptor）
│   ├── notify.ts                     # Story 0.1 落
│   └── confirm.ts                    # Story 0.1 落
└── styles/
    ├── tokens.css                    # Story 0.1 落（不动；本 story 仅消费）
    └── global.css                    # Story 0.1 落（不动；本 story 仅消费）
```

### W0 PoC K6 通过判据

```bash
# 1. 起主站 + ops-site
make -C ops-site dev   # 端口 3001
# 主站起 dev mode 端口 3000，已注册 admin 用户

# 2. 浏览器登录主站 admin → 拿 access_token / cookie

# 3. 调 ops-site
curl -H "Authorization: Bearer <access_token>" \
     -H "New-Api-User: <admin_user_id>" \
     http://localhost:3001/api/v1/portal-links
# expect: 200 {"success":true,"data":[]}

# 4. SQL 验证 audit_log（注意：仅当 audit middleware 也写 auth.success 类轻审计时此条命中）
sqlite3 ops-site.db \
  "SELECT actor, object_type, action FROM audit_log
     WHERE actor LIKE 'ops-site:user:%' ORDER BY id DESC LIMIT 1"
# expect: ops-site:user:<id> | session | auth.success
#         (或任一只读触发的轻审计)
```

### 测试标准

- 后端：单测覆盖 ≥ 6 个用例（AC-6）；用 `httptest.NewServer` mock 主站；零外部依赖
- 前端：vitest + msw 覆盖 401/403/500 三个用例；本 story 不强制 e2e（业务 epic 自己起）

### Project Structure Notes

- 沿用 Story 0.1 落地的 5 层目录与前端目录结构；本 story 新增 `internal/server/middleware/auth.go` 与 `web/src/lib/http.ts` + 5 个 layout/route 占位文件
- `_admin` URL 前缀严格按 architecture §1181 [Source: architecture.md L1181] — TanStack Router 的 pathless layout group `_admin` 不出现在 URL，但 4 个子页 URL 是 `/_admin/cron-status` 等；这是与 architecture「sidebar 之外的运维子页」一致的实现路径
- **Story 0.1 已落 sidebar 6 nav 不返工**：本 story 在 `__root.tsx` 内拆 2 段、追加 2 项运维 nav，**不**重写整个 sidebar；diff 应该是局部增删

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-0.8]
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#D2.1-操作员认证]
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#鉴权流程 L817-821]
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#K6-鉴权链路 L1350]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#UX-DR1 三段布局]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#UX-DR4 lucide-react 单一图标库]
- [Source: docs/bmad/prd/prd-ops-site-20260602/prd.md#UX-DR5 路由直达]
- [Source: middleware/auth.go#authHelper - 主站 access_token 鉴权路径]
- [Source: controller/user.go#GetSelf - 主站 /api/user/self handler]
- [Source: router/api-router.go#L83 - selfRoute.GET("/self")]
- [Source: common/constants.go#L193-195 - RoleAdminUser=10]
- [Source: ops-site/web/src/routes/__root.tsx - Story 0.1 落地的三段布局基线]
- [Source: docs/bmad/stories-ops-site-20260602/0-1-project-skeleton.md - 前端外壳基线]
- [Source: docs/bmad/stories-ops-site-20260602/0-6-audit-api-and-page.md#AC-2 - actor 工厂]

## Dev Agent Record

### Agent Model Used

{{agent_model_name_version}}

### Debug Log References

### Completion Notes List

（dev-story 阶段填入：实现差异 / 决策 / 后续 story 应注意的事项；含 W0 PoC K6 浏览器流程实测截图与 audit_log 实测）

### File List

（dev-story 阶段填入：本 story 创建/修改的文件清单）
