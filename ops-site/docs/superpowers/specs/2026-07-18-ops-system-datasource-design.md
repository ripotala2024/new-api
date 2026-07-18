# 运维系统数据源 —— 设计文档

> 状态：已批准（brainstorm 阶段）
> 日期：2026-07-18
> 范围：ops-site 子站 · datasource feature
> 前置阅读：`2026-06-15-ops-site-shell-design.md`（架构权威）、`2026-07-12-portal-sites-iframe-nav-design.md`（关联系统承载页）、`docs/superpowers/plans/_shared-contract.md`

## 1. 背景与目标

ops-site 现有「关联系统」（linked）是最轻档的数据源：纯站点链接入口，明文入 SQLite，无凭据，支持对 `http + IP` 站点做服务端反代 + iframe 内嵌承载。

本需求新增一类同构数据源「运维系统」（ops）：逻辑与关联系统完全一致，只是多一个菜单入口、多一类数据源分类。运维系统同样是纯链接入口档，不含 upstream 档的加密 SK / 余额监控 / 采集 job。

**一句话验收**：「运维」菜单组下新增「运维系统」入口，点进是与「关联系统」同款的 iframe 承载页，站点在「数据源设置」页新增的第四个 Tab 里维护；两类站点数据隔离、互不串扰。

## 2. 关键决策（brainstorm 已确认）

| 维度 | 决策 |
|---|---|
| 数据模型 | 完全复刻 linked（`name/url/icon/region/sort/enabled`），含服务端反代 |
| 存储隔离 | **复用 `ds_linked_sites` 表**，新增 `category` 列区分 linked/ops |
| 配置入口 | 数据源设置页**新增第四个 Tab「运维系统」** |
| 导航/承载页 | 「运维」组新增「运维系统」入口 → **新增独立承载页** `ops-view.html` |
| CRUD API | **复用 `/api/linked/sites`**，增加 `category` 参数 |
| region 白名单 | ops 站点**沿用同一套** `linkedRegions` |

## 3. 数据层设计

### 3.1 迁移

```sql
ALTER TABLE ds_linked_sites ADD COLUMN category TEXT NOT NULL DEFAULT 'linked'
```

- 走 `Feature.Migrations()` 的 SQLite `ADD COLUMN`（`migrate_linked.go` 已有同款模式），禁用 GORM AutoMigrate（ops-site 铁律 4）。
- `category` ∈ {`linked`（默认，关联系统）, `ops`（运维系统）}。
- 存量行迁移后自动落 `linked`，关联系统语义无感不变。

### 3.2 struct 与 store

- `LinkedSite` struct 新增 `Category string` 字段。
- `ListLinked(category)`：按 category 过滤（本次核心不变量）。
- `CreateLinked` / `CreateLinkedTx`：写入指定 category。
- `GetLinked(id)` / `UpdateLinked` / `DeleteLinked`：按**全局 id** 操作，category 不参与定位（id 全局唯一）。
- 由此 `/proxy/{id}/` 反代与 `_next` 兜底**天然零改动**——它们按全局 id 用 `GetLinked` 定位站点，与 category 无关。

## 4. 后端 API 与 handler

复用 `/api/linked/sites`，引入 `category` 参数：

| 方法 | 端点 | category 处理 |
|---|---|---|
| GET | `/api/linked/sites?category=ops` | 无参默认 `linked`；按 category 调 `ListLinked` |
| POST | `/api/linked/sites` | 请求体带 `category`，校验 ∈ {linked, ops}，缺省 `linked` |
| PUT | `/api/linked/sites` | 按全局 id 更新，category 可改（一般不需要） |
| DELETE | `/api/linked/sites` | 按全局 id 删除，category 无关 |

region 校验：ops 沿用 `linkedRegions` 同一套白名单，空串合法。

### 改动面清单（触现有稳定代码，逐一列出便于评审）

- `datasourcestore/linked_store.go`：`ListLinked` 加 category 过滤参数；`CreateLinked`/`CreateLinkedTx` 写入 category；struct 加字段
- `datasource/linked_handler.go`：List 读 query 参数；Create 校验 + 透传 category
- `datasource/feature.go`：CRUD 路由不变（复用同端点），仅新增 UI 页路由（见 §5）
- `datasource/seed_linked.go` + `linked_seed.yaml`：存量种子默认落 `linked`（无需改数据，读取时缺省即可）

## 5. 前端 UI

### 5.1 数据源设置页新增第四个 Tab「运维系统」

- `feature.go` mountUI 新增 `r.Handle(GET, "/ops-linked", servePage("ui/ops-linked.html"))`
- 新增 `ui/ops-linked.html`：克隆 `linked.html`，所有 `/api/linked/sites` 调用带 `?category=ops`，Create 请求体带 `category:"ops"`
- 壳页 `ui/index.html`（承载三 Tab）新增第四个 Tab 指向 ops-linked 片段

### 5.2 新增独立承载页 `ops-view.html`

- `feature.go` mountUI 新增 `r.Handle(GET, "/ops-view", servePage("ui/ops-view.html"))`
- 克隆 `view.html`：iframe 保活池逻辑完全一致，仅拉列表接口改为 `/api/linked/sites?category=ops`
- 反代 `/proxy/{id}/` 与 `_next` 兜底复用现有路由（id 全局唯一，无需新路由）

### 5.3 导航菜单 shell-nav.js

- 「运维」组在「关联系统」虚拟子项后再加「运维系统」，指向 `/f/datasource/ops-view`
- 承载页 active 标识扩展：现认 `linked-sites` / `linked-sites:<id>`，新增第二套 `ops-sites` / `ops-sites:<id>`；标题渲染、顶栏 TAB、强制展开「运维」组均覆盖 ops 分支
- `fetchPortalSites` 按当前承载页类型拉对应 category（linked-sites → linked，ops-sites → ops）

### 5.4 反代 Referer 正则扩展（复刻反代的关键点）

- `_next` 兜底靠 `refererSiteIDRe` 从 Referer 提取站点 id，现匹配 `/f/datasource/proxy/{id}/` 与 `view?id=`
- ops-view 的 URL 是 `ops-view?id=`，现正则匹配不到 → turbopack 站点 `_next` chunk 会失败
- **必须把 `ops-view?id=` 加进 `refererSiteIDRe`**

## 6. 错误处理

复刻 linked 现有行为，无新增语义：

- category 非法值（非 linked/ops）→ Create 时 400，缺省落 linked
- List 未知 category → 返回空列表，不报错
- 反代 / iframe：ops 站点走与 linked 完全相同的 `isProxyableIPHTTP` 判定与内嵌失败浮层，无新分支

## 7. 测试

遵循 AGENTS.md 后端测试铁律（table 测试 + testify require/assert + 验真实契约）：

- `linked_store`：`ListLinked("ops")` 只返 ops 行、`ListLinked("linked")` 不含 ops 行、`CreateLinked` 正确落 category（核心过滤不变量）
- 迁移测试：`migrate_linked` 加列后存量行 category 落 `linked`（无感迁移契约）
- handler 测试：`List` 带/不带 category 参数的分流、`Create` category 校验与缺省
- `refererSiteIDRe` 扩展：`ops-view?id=123` 能提取到 123（反代关键回归点）
- 复用现有 `linked_handler_test.go` / `linked_store` 测试脚手架

## 8. 明确不做（YAGNI）

- 不加 ops 专属监控 / 采集 job（那是 upstream 重档逻辑；运维系统是纯链接入口）
- 不做 category 之间的迁移 / 转换 UI
- 不改反代路由结构（复用现有 `/proxy/{id}/`）

## 9. 遵守的 ops-site 铁律

- 铁律 4：本地表 DDL 走 `Feature.Migrations()`，命名空间 `datasource`，SQLite `ADD COLUMN`，禁生产 AutoMigrate
- 铁律 5：新增功能仅改 datasource Feature 内部，不动横切外壳（shell-nav.js 属公共导航，本次必要扩展）
- 铁律 10：ops-site 数据只落自有命名空间 SQLite，不写主站库（运维系统站点纯本地明文数据）
- 铁律 11/12：新增 Tab 表单模态禁点遮罩关闭，二次确认走 `OpsUI`
- 根 CLAUDE.md Rule 5：不触碰 new-api / QuantumNous 品牌标识
