# Epic 6 配套系统门户（Portal）设计文档

| 项 | 值 |
|---|---|
| Spec | `docs/superpowers/specs/2026-06-04-epic-6-portal-design.md` |
| 关联 Epic | Epic 6（epics-ops-site-20260602/epics.md） |
| 关联 Story | `6-1-portal-browse-page` / `6-2-portal-card-crud` |
| 项目 | ops-site |
| 日期 | 2026-06-04 |
| 状态 | approved-design |
| 作者 | chb + Claude（superpowers-brainstorming） |

---

## 1. 范围与目标

### 1.1 范围内（V1）
- **浏览页 `/portal`**：所有登录用户可见，按 category 分 TAB，按 display_order 排序卡片，点击新标签页打开
- **管理页 `/_admin/portal-links`**：admin 角色可新增 / 编辑 / 软删 portal_link
- **后端**：`GET / POST / PUT / DELETE /api/portal-links`，所有写动作过 audit middleware
- **url 合法性校验**：http(s) scheme + 非空 host
- **baseline 数据**：5 条 starter portal_link 占位（GORM 程序化 seed）

### 1.2 范围外（明确不做）
- 任何缓存层（YAGNI，直查 DB；V1 ≤ 50 卡片，索引查询足够）
- secret 模式检测 / warning modal（用户决策：portal 只负责跳转，鉴权交目标系统）
- secret store 引用机制（与 portal_link 设计错配）
- 归档 cron / 月度自检（属 Epic 7）

### 1.3 成功标准
- 浏览页 50 卡片首次加载 ≤ 1s（NFR-2）
- 写动作 100% 落 audit_log，before/after JSON 完整
- 跨库（SQLite / MySQL / PostgreSQL）兼容（遵循 ops-site CLAUDE.md Rule 2）
- `enabled=false` link 在浏览页不可见
- 管理页可恢复（启用）已禁用的 link

---

## 2. 设计决策（Brainstorming 阶段已锁）

| 议题 | 决策 | 原因 |
|---|---|---|
| 管理页路由 | `/_admin/portal-links` | 与现有 `_admin/audit.tsx` / `alert-config/` 同构；不严格按 epics.md 字面 `/portal/admin` |
| API 路径 | 扁平 `/api/portal-links`，所有动作同前缀 | 与 alert_rule / audit / cron 同构 |
| 浏览鉴权 | 所有登录用户（不限 admin role） | portal 是团队入口，普通成员也要看 |
| 写动作鉴权 | admin role only | 防误改 |
| 缓存策略 | 不加缓存，直查 DB | YAGNI；V1 ≤ 50 行，索引查询 < 1ms |
| secret 处置 | 不做检测，团队约定不在 url 写 secret | 浏览器跳转 URL 用不上 secret store；目标系统自己鉴权 |
| 管理页是否显示 disabled 行 | 是，含 disabled 全部显示 | 软删语义 = 保留 + 可恢复 |
| seed 实现 | GORM 程序化（migrate.go 检测空表插入） | 跨库 boolean 零风险，遵循 CLAUDE.md Rule 2 |

---

## 3. 后端架构

### 3.1 目录结构（新增 / 改动）

```
ops-site/internal/
├── handler/portal/
│   ├── portal.go              (NEW — HTTP handler: List/Create/Update/Delete)
│   ├── dto.go                 (NEW — CreateReq/UpdateReq/LinkItem/GroupedResponse)
│   └── portal_test.go         (NEW)
├── service/portal/
│   ├── service.go             (NEW — ListGrouped/ListAll/Create/Update/SoftDelete)
│   └── service_test.go        (NEW)
├── service/urlvalidator/
│   ├── validate.go            (NEW — Validate(url string) error)
│   └── validate_test.go       (NEW)
└── repo/opsdb/
    ├── portal_link.go         (EXISTS — model + TableName)
    └── portal_link_repo.go    (NEW — DAO)
```

`portal_link` GORM model + `TableName()` 已在 Story 0.2 落地，本次只补 repo + service + handler 三层。

### 3.2 分层职责

| 层 | 职责 | 关键 API |
|---|---|---|
| handler | HTTP 解析 / 错误码映射 / 调 audit / 调 service | `List` / `Create` / `Update` / `Delete` |
| service | 业务校验 / 拼装 / 调 repo | `ListGrouped(ctx)` / `ListAll(ctx)` / `Create(ctx, in)` / `Update(ctx, id, in)` / `SoftDelete(ctx, id)` |
| repo | 纯 DB 调用，无业务逻辑 | `FindEnabled` / `FindAll` / `FindByID` / `Insert` / `Update` / `SetEnabled` |
| urlvalidator | 通用工具，可被其他模块复用 | `Validate(url string) error` |

### 3.3 路由挂载

在 `internal/server/server.go`（或现有等价位置）：

```go
authRequired := r.Group("/api", authMiddleware)
{
  authRequired.GET("/portal-links", portalHandler.List)
}

adminRequired := r.Group("/api", authMiddleware, requireAdminRole)
{
  adminRequired.POST("/portal-links",       auditMW("portal_link.create"), portalHandler.Create)
  adminRequired.PUT("/portal-links/:id",    auditMW("portal_link.update"), portalHandler.Update)
  adminRequired.DELETE("/portal-links/:id", auditMW("portal_link.delete"), portalHandler.Delete)
}
```

`include_disabled=1` 通过 query 参数分流，仅 admin role 才允许传（handler 内部做 role 二次校验，避免普通用户看到 disabled link）。

### 3.4 audit middleware 接入

- **action 命名**（铁律 `<resource>.<verb>`）：`portal_link.create` / `portal_link.update` / `portal_link.delete`
- **before / after**：
  - `create`：before = `""`，after = 新记录 JSON
  - `update`：handler 在调 service 前用 `repo.FindByID(id)` 查旧记录注入 ctx；service 调用后查新记录；middleware 在请求结束时统一序列化落库
  - `delete`（软删）：before = 旧记录，after = `enabled: false` 的记录
- **actor**：`ops-site:user:<uid>`（由 audit middleware 从 auth context 取，本 story 不实现）
- 与 alert_rule / audit / cron handler 同构

### 3.5 跨库兼容

- repo 层全部用 GORM 抽象（`db.Where("enabled = ?", true).Find(...)`），让 GORM driver 处理 `true/1` 差异
- 不写 raw SQL（避免 `commonTrueVal/commonFalseVal` 手动分支）
- 遵循 ops-site CLAUDE.md Rule 2

---

## 4. 数据契约

### 4.1 表结构（baseline 已建，无变更）

```
portal_link
├─ id            INT64       主键
├─ name          VARCHAR(64) 卡片名
├─ url           TEXT        跳转 URL
├─ category      VARCHAR(32) 分组（TAB）
├─ icon          VARCHAR(32) lucide-react 图标名（可空）
├─ display_order INT         同 category 内排序，数小靠前
├─ enabled       BOOL        软删标志
├─ created_at    TIMESTAMP
└─ updated_at    TIMESTAMP

INDEX idx_portal_link_category_order (category, display_order)
```

### 4.2 DTO

```go
// internal/handler/portal/dto.go
type CreateReq struct {
    Name         string `json:"name"          binding:"required,min=1,max=64"`
    URL          string `json:"url"           binding:"required"`
    Category     string `json:"category"      binding:"required,min=1,max=32"`
    Icon         string `json:"icon"          binding:"max=32"`
    DisplayOrder int    `json:"display_order" binding:"gte=0"`
    Enabled      *bool  `json:"enabled"`        // nil → 默认 true
}

type UpdateReq struct {
    Name         *string `json:"name"          binding:"omitempty,min=1,max=64"`
    URL          *string `json:"url"`
    Category     *string `json:"category"      binding:"omitempty,min=1,max=32"`
    Icon         *string `json:"icon"          binding:"omitempty,max=32"`
    DisplayOrder *int    `json:"display_order" binding:"omitempty,gte=0"`
    Enabled      *bool   `json:"enabled"`
}

type LinkItem struct {
    ID           int64  `json:"id"`
    Name         string `json:"name"`
    URL          string `json:"url"`
    Category     string `json:"category"`
    Icon         string `json:"icon"`
    DisplayOrder int    `json:"display_order"`
    Enabled      bool   `json:"enabled"`        // 仅 admin list 返回
}

type CategoryGroup struct {
    Name  string         `json:"name"`
    Links []LinkItemLite `json:"links"`
}

type LinkItemLite struct {                       // 浏览页用，省略 enabled
    ID           int64  `json:"id"`
    Name         string `json:"name"`
    URL          string `json:"url"`
    Icon         string `json:"icon"`
    DisplayOrder int    `json:"display_order"`
}

type GroupedResponse struct {
    Categories []CategoryGroup `json:"categories"`
}
```

**字段决策（遵循 CLAUDE.md Rule 6）：**
- `UpdateReq` 全部字段指针 → PATCH 语义；显式零值（如 `display_order: 0`）保留
- `CreateReq.Enabled` 指针 → nil 默认 true；显式 false 也能正确创建为 disabled

### 4.3 API 形态

| 方法 | 路径 | 鉴权 | 请求体 | 响应 |
|---|---|---|---|---|
| GET | `/api/portal-links` | 所有登录用户 | — | `GroupedResponse`（仅 enabled） |
| GET | `/api/portal-links?include_disabled=1` | admin | — | `[]LinkItem`（含 enabled 字段） |
| POST | `/api/portal-links` | admin | `CreateReq` | `LinkItem` |
| PUT | `/api/portal-links/:id` | admin | `UpdateReq` | `LinkItem` |
| DELETE | `/api/portal-links/:id` | admin | — | `{ ok: true }`（软删） |

### 4.4 GET 响应（浏览页）样例

```json
{
  "categories": [
    {
      "name": "号池",
      "links": [
        { "id": 1, "name": "号池-A", "url": "https://...", "icon": "Database", "display_order": 0 }
      ]
    },
    {
      "name": "工具",
      "links": [
        { "id": 2, "name": "Token", "url": "https://...", "icon": "Key", "display_order": 0 },
        { "id": 3, "name": "Logs",  "url": "https://...", "icon": "FileText", "display_order": 1 }
      ]
    }
  ]
}
```

服务端按 `category` 字典序、同 category 内按 `display_order, id` 排序，前端不需要二次排序。

### 4.5 错误响应

```json
{ "error": { "code": "INVALID_URL", "message": "url 必须是合法的 http/https 地址" } }
```

| code | HTTP | 触发条件 |
|---|---|---|
| `INVALID_NAME` | 400 | name 为空或超长 |
| `INVALID_URL` | 400 | urlvalidator.Validate 失败 |
| `INVALID_CATEGORY` | 400 | category 为空或超长 |
| `INVALID_ORDER` | 400 | display_order 负数 |
| `NOT_FOUND` | 404 | id 不存在 |
| 401/403 | — | 鉴权（middleware 统一） |

---

## 5. 前端架构

### 5.1 目录结构

```
ops-site/web/src/
├── routes/
│   ├── portal/
│   │   └── index.tsx                  (UPDATE — 改为完整浏览页 BrowsePage)
│   └── _admin/
│       └── portal-links.tsx           (NEW — TanStack file-based 路由)
├── pages/Portal/                      (NEW)
│   ├── BrowsePage.tsx                 (NEW)
│   ├── PortalCard.tsx                 (NEW)
│   ├── AdminPage.tsx                  (NEW)
│   └── EditModal.tsx                  (NEW)
└── api/
    └── portalLinks.ts                 (NEW — react-query hooks)
```

### 5.2 API client（react-query）

```ts
// api/portalLinks.ts
export const portalLinksKeys = {
  all: ['portal-links'] as const,
  list: () => [...portalLinksKeys.all, 'list'] as const,
  adminList: () => [...portalLinksKeys.all, 'admin-list'] as const,
};

export function usePortalLinksGrouped() { /* GET /api/portal-links */ }
export function usePortalLinksAdmin()   { /* GET /api/portal-links?include_disabled=1 */ }
export function useCreatePortalLink()   { /* POST + invalidateQueries(all) */ }
export function useUpdatePortalLink()   { /* PUT  + invalidateQueries(all) */ }
export function useDeletePortalLink()   { /* DELETE + invalidateQueries(all) */ }
```

- `staleTime: 0` + mutation `onSuccess: invalidateQueries(all)`：写后浏览/管理页都立即重取
- 所有 mutation 走 `lib/notify.ts`（成功 / 失败 toast；遵循架构 CC-10 强制路径）
- 删除二次确认走 `lib/confirm.ts`

### 5.3 浏览页（`BrowsePage.tsx`）

- Base UI Tabs = categories
- 当前 tab 下 grid（响应式：sm 2 列 / md 3 列 / lg 4 列）
- 卡片：`<a href={url} target="_blank" rel="noopener noreferrer">` + 图标 + 名称
- 图标：`lucide-react` 按 `icon` 字段动态映射；找不到用 `Globe`
- 空状态：所有 enabled link 为空时提示"暂无配套系统入口，请前往 /_admin/portal-links 配置"
- loading：骨架屏占位（沿用项目 skeleton 组件）

### 5.4 管理页（`AdminPage.tsx`）

- Base UI Table 列：name / url / category / icon / display_order / enabled (Switch) / 操作（编辑 / 删除）
- 顶部"新增"按钮 → 弹 `EditModal`（同一组件复用 create / update）
- enabled Switch 直接调 update API（不进 modal，单字段切换最顺）
- 删除按钮 → `confirm()` → `useDeletePortalLink()` → 行 enabled 切 false（不消失，保持可见可恢复）
- 默认显示全部行（含 disabled），enabled=false 行视觉灰显

### 5.5 EditModal（`EditModal.tsx`）

- 字段：name / url / category（input + 现有 categories distinct 下拉建议） / icon / display_order / enabled
- 提交时 client 侧用 `new URL(url).protocol` 做 http/https 预校验
- 服务端返回 400 时把后端错误展示在对应字段下（react-hook-form `setError` 风格）

---

## 6. baseline starter 数据

`migrate.go` 启动时检测：若 `portal_link` 表行数 = 0，则程序化插入 5 条占位：

```go
starter := []opsdb.PortalLink{
    {Name: "号池-A",     URL: "https://example.invalid/numpool-a",   Category: "号池", Icon: "Database", DisplayOrder: 0, Enabled: true},
    {Name: "工具-Token", URL: "https://example.invalid/tools/token", Category: "工具", Icon: "Key",      DisplayOrder: 0, Enabled: true},
    {Name: "工具-Logs",  URL: "https://example.invalid/tools/logs",  Category: "工具", Icon: "FileText", DisplayOrder: 1, Enabled: true},
    {Name: "其它-A",     URL: "https://example.invalid/region-a",    Category: "其它", Icon: "Globe",    DisplayOrder: 0, Enabled: true},
    {Name: "其它-B",     URL: "https://example.invalid/region-b",    Category: "其它", Icon: "Globe",    DisplayOrder: 1, Enabled: true},
}
db.Create(&starter)
```

URL 用 `example.invalid`（RFC 6761 保留），admin 上线后替换为真实 URL。

---

## 7. 测试策略

| 层 | 框架 | 测试内容 | 文件 |
|---|---|---|---|
| urlvalidator | go test | happy / 无 scheme / `ftp://` / 空 / `javascript:` / IDN / host 为空 | `validate_test.go` |
| portal_link_repo | go test + sqlite-in-memory | FindEnabled 排序 / FindAll / FindByID / Insert / Update / SetEnabled | `portal_link_repo_test.go` |
| service.portal | go test + repo fake | ListGrouped 过滤 enabled / 分组排序 / Create 调 urlvalidator / Update PATCH 语义 | `service_test.go` |
| handler.portal | go test + httptest | 鉴权分流 / include_disabled 分支 / 错误码映射 | `portal_test.go` |
| audit 集成 | go test | POST 后 audit_log 落库正确（action / before / after / actor） | `portal_audit_test.go` |
| 前端 e2e | Playwright | tabs 切换 / target=_blank / 新增立即出现 / 禁用立即不可见 / disabled 行可恢复 | `web/tests/portal.spec.ts` |
| 性能（手测） | devtools | 50 卡片首次加载 ≤ 1s | 记录到 `docs/testing/` |

### 7.1 强断言（防回归）

1. `enabled=false` link 不出现在 `GET /api/portal-links` 响应（service 层过滤）
2. `target="_blank" rel="noopener noreferrer"`（防后续重构改 iframe / 同窗口，破坏 UX-DR6）
3. audit_log 的 action 严格 `portal_link.create` / `portal_link.update` / `portal_link.delete`（防 camelCase 退化）
4. URL 校验拒绝 `ftp://`、空字符串、`javascript:`、无 scheme

---

## 8. 风险与缓解

| 风险 | 概率 | 缓解 |
|---|---|---|
| `_admin/*` 鉴权 middleware 状态依赖 Story 0.8 | 中 | 启动前确认 0-8 已合；若未合则先实现 admin role check 占位 |
| react-query `invalidateQueries` key 命名不当导致缓存不刷 | 低 | 集中式 keys factory + e2e 兜底 |
| audit middleware before 取值时机（PUT 必须先查老记录） | 中 | handler 在调 service 前同步查 `repo.FindByID` 注入 ctx；与 alert_rule_handler 同构 |
| `category` 字段无外键 / 枚举约束，admin 输错出现"工具" vs "工 具"两个 tab | 低 | 前端 EditModal 提供已有 category distinct 下拉建议，但允许新增 |

---

## 9. 实施步骤（建议拆分给 plan 阶段）

1. urlvalidator + 单测（独立，零依赖）
2. portal_link_repo + 单测（依赖 0-2 已合 schema）
3. service.portal（list-only 分支） + 单测
4. handler.portal `GET` + 路由注册 + 单测
5. baseline starter seed（migrate.go 改动）
6. 前端 api client（GET 部分） + BrowsePage
7. service.portal CRUD + 单测
8. handler.portal POST/PUT/DELETE + audit 集成 + 单测
9. 前端 api client（CRUD 部分） + AdminPage + EditModal
10. e2e Playwright 套件
11. 手测性能（50 卡片 ≤ 1s）

### 9.1 Story 边界

- **Story 6.1（浏览页）** = 步骤 1, 2, 3, 4, 5, 6 → 浏览页 demo 跑通
- **Story 6.2（CRUD）** = 步骤 7, 8, 9, 10

---

## 10. 与 epics.md / story 文件的偏离记录

| 项 | story 字面 | 本设计 | 原因 |
|---|---|---|---|
| 管理页路由 | `/portal/admin` | `/_admin/portal-links` | 与现有 `_admin/*` 同构 |
| API 路径 | `/api/portal/links` | `/api/portal-links` | 与现有 alert_rule / audit / cron 同构 |
| 缓存层 | 5s TTL + invalidate 钩子（Task 4） | 不加缓存直查 DB | YAGNI；V1 ≤ 50 行 |
| secret 模式检测 | LooksLikeSecret + warning modal（Task 3, 5.3） | 完全砍掉 | portal 只跳转，鉴权交目标系统二次登录 |
| seed 实现 | SQL migration 加 5 条 | GORM 程序化（migrate.go 检测空表） | 跨库 boolean 零风险，遵循 CLAUDE.md Rule 2 |

实施完成后建议 PM/SM 反向更新 story 文件 `inputs` 段落，把这些偏离回灌（brownfield 常规动作）。

---

## 11. 引用

- `docs/bmad/epics-ops-site-20260602/epics.md#Epic-6`
- `docs/bmad/stories-ops-site-20260602/6-1-portal-browse-page.md`
- `docs/bmad/stories-ops-site-20260602/6-2-portal-card-crud.md`
- `docs/bmad/architecture/architecture-ops-site-20260602/architecture.md`（UX-DR6 / CC-10 / 铁律 4）
- `docs/bmad/prd/prd-ops-site-20260602/prd.md#FR-1` / `#FR-2` / `#NFR-2`
- `ops-site/CLAUDE.md` Rule 2（跨库兼容）/ Rule 6（pointer for optional fields）
