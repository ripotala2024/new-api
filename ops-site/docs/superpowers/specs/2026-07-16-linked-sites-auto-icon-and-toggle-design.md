# 关联系统站点：图标自动生成 + 上下线开关 — 设计

- 日期：2026-07-16
- 范围：ops-site `datasource` feature 的关联系统（linked sites）
- 状态：待实现

## 1. 背景与目标

ops-site 侧栏「运维」组的「关联系统」承载页（`/f/datasource/view`）顶部用横向 TAB 展现各关联站点，点击 TAB 在 iframe 池内嵌浏览对应站点。关联站点是无凭据的明文书签，存于 `data/datasource.db` 的 `ds_linked_sites` 表（字段 `name/url/icon/region/sort`）。

现状痛点：

1. `icon` 需人工手填（emoji 或图标名），大量站点留空，顶栏 TAB 只剩纯文字，辨识度低。
2. 站点没有「上下线」概念，一旦加入就永久出现在顶栏 TAB，无法临时隐藏已停用/预下线站点。

目标：

1. 站点无图标时自动生成合适的 emoji 图标（关键词启发映射），保存时写库、渲染时对历史空值兜底。
2. 新增上下线开关，下线的站点不在顶栏 TAB 显示，但管理页仍可见并可重新上线。

## 2. 非目标（YAGNI）

- 不做图标图片上传/自定义 SVG，仅 emoji 或文字前缀。
- 不引入前后端规则表的自动同步/代码生成机制（规则极少变，手动保持一致）。
- 不改 iframe 池、不改 view.html 的站点切换与保活逻辑。
- 下线过滤只作用于顶栏 TAB，不改后端 List API 的返回集合。

## 3. 改动落点总览

| 层 | 文件 | 改动 |
|---|---|---|
| DDL | `internal/shell/datasourcestore/store.go` | `ds_linked_sites` 增量 `ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1` |
| Store | `internal/shell/datasourcestore/linked_store.go` | `LinkedSite` 加 `Enabled`；各 SQL 读写补 `enabled` 列 |
| 图标生成 | `internal/feature/datasource/linked_icon.go`（新增） | 关键词启发映射 `guessIcon(name, url) string` |
| Handler | `internal/feature/datasource/linked_handler.go` | Create/Update 空 icon 调 `guessIcon` 填充；接收 `enabled` |
| 迁移 | `internal/feature/datasource/migrate_linked.go` | `copyLinkedRows` 老数据默认 `Enabled=true` |
| 管理页 | `internal/feature/datasource/ui/linked.html` | 列表「状态」开关列 + 编辑表单上下线切换 |
| 顶栏 TAB | `internal/shell/server/static/shell-nav.js` | 渲染前过滤 `enabled≠0`；历史空 icon 前端兜底 |

不动横切外壳其它部分，符合 ops-site 铁律「多数需求只该新增/改一个 Feature」。

## 4. 架构与数据流

```
linked.html (管理页)
   │  POST/PUT { name, url, icon?, region, sort, enabled }
   ▼
linked_handler Create/Update
   │  icon == "" ？ ──► guessIcon(name, url) 填充
   ▼
ds_linked_sites (+enabled 列)   ← 写库，icon 已填充、enabled 已定

shell-nav.js TAB 渲染
   │  GET /f/datasource/api/linked/sites  （返回全部站点，含 enabled）
   ▼
过滤 enabled≠0  +  空icon前端兜底(guessIconJS)   ← 仅作用于顶栏 TAB
```

## 5. 图标生成规则（关键词启发映射）

函数签名：`guessIcon(name, url string) string`。匹配优先级从具体到通用，命中即返回。规则表用**有序数组**（非 map）保证匹配顺序确定。

```
1. 地域关键词（name 或 url 命中）：
   北京 / 中国 / cn        → 🇨🇳
   国际 / 美 / us / 弗吉尼亚 → 🌎
   东京 / 日本 / jp / tokyo → 🇯🇵
   新加坡 / sg             → 🇸🇬
2. 业务类型关键词：
   号池 / pool             → 🏊
   业务站 / api            → 🚀
   主站 / main             → 🏠
   CCH / cc / claude       → 🤖
   预下线 / 下线 / deprecated → 📦
3. 全不命中 → 取名称首个有意义字符：
   []rune(name)[0]（中文首字 / 英文首字母），空名兜底 "•"
```

约束：

- 大小写不敏感匹配（统一 `strings.ToLower` 后比对英文关键词；中文原样）。
- 只在 `icon == ""` 时调用，已有 icon（含用户手填）绝不覆盖。
- 首字兜底用 `[]rune` 防中文字节截断。

### 5.1 前后端一致性（唯一重复点）

- 后端 Go：`linked_icon.go` 内 `iconRules []struct{ kw []string; icon string }`。
- 前端 JS：`shell-nav.js` 内同结构常量 `LINKED_ICON_RULES` + `guessIconJS()`。
- 两份**手动保持一致**，规则表短（约 10 条），双向注释互指。不引入同步机制（YAGNI）。
- 前端兜底仅在 `icon` 为空时触发；正常新数据后端已填充，前端这层几乎不跑，只保护历史遗留空值。

## 6. 上下线开关

### 6.1 DDL（增量，遵循 SQLite ADD COLUMN 铁律）

```sql
ALTER TABLE ds_linked_sites ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1
```

放在 `Migrations()` 中 region 那条 `ADD COLUMN` 之后，靠 localstore 的 duplicate-column 容错保证幂等（与现有 region 列同款处理）。默认 1 = 上线，保证历史数据升级后全部保持可见。

### 6.2 Store 层

- `LinkedSite` 加 `Enabled bool`（`json:"enabled"`），DB 存 0/1。
- `ListLinked` / `GetLinked`：SELECT 补 `enabled`，Scan 到 `Enabled`。
- `CreateLinked` / `CreateLinkedTx` / `UpdateLinked`：INSERT/UPDATE 补 `enabled`。

### 6.3 迁移

`copyLinkedRows` 从老 `portal_sites` 搬运时，老表无 enabled 概念，统一 `site.Enabled = true`（上线）。

### 6.4 Handler 层

- Create/Update 解析 JSON 的 `enabled`。
- **新增站点默认上线的处理**：Go bool 零值为 false，若前端不传会误判下线。采用**前端表单默认勾选上线 + 显式传 `enabled` 值**，保持后端解析简单，不做「缺省即上线」的特殊分支。
- icon 为空 → `guessIcon(name, url)` 填充后再写库。

### 6.5 管理页 linked.html

- 列表加「状态」列：上线/下线开关，点击调 Update 翻转 `enabled`。
- 编辑表单加上下线切换控件，新增时默认勾选上线。
- 二次确认/提示统一走 `window.OpsUI.confirm/toast`，禁用原生 `alert/confirm/prompt`（铁律 11）。
- 表单模态不点遮罩即关闭（铁律 12）。

### 6.6 顶栏 TAB（shell-nav.js）

在 L291 渲染 TAB 前插入过滤与兜底：

```js
portalSites
  .filter((s) => s.enabled !== 0 && s.enabled !== false)   // 下线过滤
  .map((s, i) => {
    const icon = s.icon || guessIconJS(s.name, s.url);      // 历史空 icon 兜底
    const isActive = activeSiteId ? String(s.id) === activeSiteId : i === 0;
    const label = (icon ? icon + " " : "") + s.name;
    return `<button ... data-id="${...}">${escapeHTML(label)}</button>`;
  })
```

连带影响确认：

- 默认高亮首站 `i === 0`：过滤后首个 = 首个**上线**站点，符合预期。
- view.html 的 iframe 池按 `data-id` 取站；下线站点不在 TAB，其 id 不会被 iframe 渲染，天然一致，**无需改 view.html**。
- 全部站点下线时 `portalSites.length` 过滤后为 0，回退到 `ops-topbar-title` 展示页标题（现有分支已覆盖）。

## 7. 错误处理

- `guessIcon` / `guessIconJS` 纯函数，无 IO，不失败；空名返回 `"•"`。
- Store 读写错误沿用现有 `http.Error` 500 路径。
- region 非法校验、name/url 必填校验保持不变。

## 8. 测试

遵循 AGENTS.md 后端测试规范：testify `require`（setup/致命）+ `assert`（值检查），table-driven，显式输入与精确期望。

- `linked_icon_test.go`（新增）：
  - 各地域/业务关键词命中及优先级（具体优先于通用）。
  - 中文首字、英文首字母兜底。
  - 空名 → "•"。
  - 已有 icon 时不覆盖（`guessIcon` 只由 handler 在空值时调用，测 handler 或直接测「空则生成」契约）。
  - 英文大小写不敏感。
- `linked_store_test.go`（扩充）：
  - `enabled` 列读写往返（Create→List/Get→Update 翻转→再读）。
  - 迁移路径老数据默认上线。

## 9. 验证方式

- `go build ./...` + `go test ./internal/feature/datasource/... ./internal/shell/datasourcestore/...`。
- 本地起 ops-site，进关联系统页：空 icon 站点 TAB 显示自动 emoji；管理页切下线后该 TAB 消失、重新上线后恢复。

## 10. 风险与回滚

- 风险低：改动集中在单 feature + shell-nav 渲染，无凭据、不写主站库、不动 iframe 保活。
- 前后端规则表需人工同步（唯一重复点），已用注释互指降低漂移风险。
- 回滚：`enabled` 列增量、默认上线，回退代码后不影响数据；旧代码忽略该列即可。
