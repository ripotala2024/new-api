# 关联系统站点：图标自动生成 + 上下线开关 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 关联系统站点无图标时自动生成 emoji（关键词启发映射），并新增上下线开关，下线站点从顶栏 TAB 隐藏但管理页仍可见可重新上线。

**Architecture:** 改动集中在 ops-site `datasource` feature + `shell-nav.js`。后端在 `ds_linked_sites` 增量加 `enabled` 列，`LinkedSite` 加 `Enabled` 字段；新增纯函数 `guessIcon` 做关键词映射，Handler 保存时对空 icon 填充；前端 `shell-nav.js` 渲染顶栏 TAB 时过滤 `enabled≠0`、对历史空 icon 用同规则 JS 兜底；管理页 `linked.html` 加状态开关列与编辑切换。

**Tech Stack:** Go 1.22（`database/sql` + glebarez/go-sqlite）、testify、vanilla JS（无构建链）。

## Global Constraints

- 数据库需兼容 SQLite/MySQL/PostgreSQL；本表只落 ops-site 自有命名空间 SQLite（`data/datasource.db`），禁止写主站库（ops-site 铁律 10）。
- SQLite 增列只能 `ALTER TABLE ... ADD COLUMN`，禁 `ALTER COLUMN`；DDL 幂等靠 `ApplyMigrations` 的 duplicate-column 容错（根 CLAUDE.md Rule 2）。
- 前端禁用原生 `alert/confirm/prompt`，二次确认走 `window.OpsUI.confirm`，提示走 `toast`（ops-site 铁律 11）。
- 表单模态禁止点遮罩关闭（ops-site 铁律 12）——现有 linked.html 已合规，保持不变。
- 后端测试用 testify `require`（setup/致命）+ `assert`（值检查），table-driven，显式输入精确期望（AGENTS.md）。
- 关联站点无凭据，明文书签；不动 iframe 池、不改 view.html。
- 品牌标识（new-api / QuantumNous）原样保留（根 CLAUDE.md Rule 5）。

## File Structure

- `internal/feature/datasource/linked_icon.go`（新增）：`guessIcon(name, url string) string` + 有序规则表 `iconRules`。纯函数，无 IO。
- `internal/feature/datasource/linked_icon_test.go`（新增）：`guessIcon` 的 table-driven 测试。
- `internal/shell/datasourcestore/linked_store.go`（改）：`LinkedSite` 加 `Enabled`；4 处 SQL 补 `enabled` 列。
- `internal/shell/datasourcestore/store.go`（改）：`Migrations()` 加 `ADD COLUMN enabled`。
- `internal/shell/datasourcestore/linked_store_test.go`（改）：补 enabled 往返断言。
- `internal/feature/datasource/migrate_linked.go`（改）：`copyLinkedRows` 老数据默认 `Enabled=true`。
- `internal/feature/datasource/linked_handler.go`（改）：Create/Update 空 icon 调 `guessIcon`。
- `internal/feature/datasource/linked_handler_test.go`（改）：补空 icon 自动生成、enabled 语义测试。
- `internal/feature/datasource/ui/linked.html`（改）：状态开关列 + 编辑表单上下线切换。
- `internal/shell/server/static/shell-nav.js`（改）：顶栏 TAB 过滤 enabled + 空 icon JS 兜底 + `LINKED_ICON_RULES`/`guessIconJS`。

---

### Task 1: 图标关键词映射纯函数 guessIcon

**Files:**
- Create: `internal/feature/datasource/linked_icon.go`
- Test: `internal/feature/datasource/linked_icon_test.go`

**Interfaces:**
- Consumes: 无。
- Produces: `func guessIcon(name, url string) string` — 入参站点名与 URL，返回一个 emoji 或首字符；`name` 与 `url` 全空时返回 `"•"`。同规则会在前端 `shell-nav.js` 以 `guessIconJS` 复刻（Task 8）。

- [ ] **Step 1: 写失败测试**

```go
// internal/feature/datasource/linked_icon_test.go
package datasource

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGuessIcon(t *testing.T) {
	cases := []struct {
		name string
		site string
		url  string
		want string
	}{
		{"地域-北京", "中国主站", "http://x", "🇨🇳"},
		{"地域-国际英文", "Intl Site", "http://us.example.com", "🌎"},
		{"地域-东京", "原东京号池", "https://kiro.tokyo.example.com", "🇯🇵"},
		{"地域-新加坡", "新加坡号池", "http://x/dashboard", "🇸🇬"},
		{"业务-号池优先于无地域", "某号池", "http://x", "🏊"},
		{"业务-CCH", "中国CCH", "http://x:30023", "🇨🇳"}, // 地域「中国」先命中，验证优先级
		{"业务-claude", "claude relay", "http://x", "🤖"},
		{"预下线", "旧节点<预下线>", "http://x", "📦"},
		{"兜底-中文首字", "杭州节点", "http://x", "杭"},
		{"兜底-英文首字母大写", "grafana", "https://g.com", "G"},
		{"全空兜底", "", "", "•"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, guessIcon(c.site, c.url))
		})
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestGuessIcon -v`
Expected: 编译失败，`undefined: guessIcon`

- [ ] **Step 3: 写实现**

规则表用有序切片保证匹配顺序确定（地域先于业务类型）。英文关键词大小写不敏感（对 `name+url` 统一小写后比对）；中文关键词原样比对。命中即返回，全不命中取名称首个 rune，空则 `"•"`。

```go
// internal/feature/datasource/linked_icon.go
package datasource

import "strings"

// iconRule 是一条图标关键词映射：任一 kw（已小写）出现在 name+url 中即命中 icon。
// 顺序即优先级：地域先于业务类型。前端 shell-nav.js 的 LINKED_ICON_RULES 必须与此保持一致。
type iconRule struct {
	kw   []string
	icon string
}

var iconRules = []iconRule{
	// 地域
	{[]string{"北京", "中国", "cn"}, "🇨🇳"},
	{[]string{"国际", "美", "us", "弗吉尼亚"}, "🌎"},
	{[]string{"东京", "日本", "jp", "tokyo"}, "🇯🇵"},
	{[]string{"新加坡", "sg"}, "🇸🇬"},
	// 业务类型
	{[]string{"号池", "pool"}, "🏊"},
	{[]string{"预下线", "下线", "deprecated"}, "📦"},
	{[]string{"cch", "claude"}, "🤖"},
	{[]string{"主站", "main"}, "🏠"},
	{[]string{"业务站", "api"}, "🚀"},
}

// guessIcon 按关键词启发映射为站点挑一个 emoji；全不命中则取名称首个字符，空名返回 "•"。
// 仅供 icon 为空时调用，绝不覆盖已有 icon。
func guessIcon(name, url string) string {
	hay := strings.ToLower(name + " " + url)
	for _, r := range iconRules {
		for _, kw := range r.kw {
			if strings.Contains(hay, kw) {
				return r.icon
			}
		}
	}
	for _, ch := range strings.TrimSpace(name) {
		return string(ch) // 首个 rune（中文首字 / 英文首字母）
	}
	return "•"
}
```

> 注意测试期望：英文首字母兜底大小写——`grafana` 期望 `"G"`。上面实现返回的是原样首字符 `"g"`。需在兜底分支对首字符做大写化：将 `return string(ch)` 改为 `return strings.ToUpper(string(ch))`。中文经 `ToUpper` 不变，安全。请用带 `ToUpper` 的版本。

修正后的兜底分支：

```go
	for _, ch := range strings.TrimSpace(name) {
		return strings.ToUpper(string(ch))
	}
	return "•"
```

- [ ] **Step 4: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run TestGuessIcon -v`
Expected: PASS，全部 11 个子用例通过

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/datasource/linked_icon.go ops-site/internal/feature/datasource/linked_icon_test.go
git commit -m "feat(ops-site/datasource): 关联站点图标关键词启发映射 guessIcon"
```

---

### Task 2: ds_linked_sites 增 enabled 列 (DDL)

**Files:**
- Modify: `internal/shell/datasourcestore/store.go`（`Migrations()` 内 `ds_linked_sites` region ADD COLUMN 之后）

**Interfaces:**
- Consumes: 无。
- Produces: `ds_linked_sites` 表新增 `enabled INTEGER NOT NULL DEFAULT 1` 列；`ApplyMigrations` 对重复列幂等容错。Task 3 的 Store 读写依赖此列存在。

- [ ] **Step 1: 加 ADD COLUMN DDL**

在 `store.go` 的 region 那条 `ALTER TABLE ds_linked_sites ADD COLUMN region ...` 之后紧跟新增一行（与 region 同款增量列，靠 duplicate-column 容错幂等）：

```go
		`ALTER TABLE ds_linked_sites ADD COLUMN region TEXT NOT NULL DEFAULT ''`,
		// enabled 走增量 ADD COLUMN：默认 1=上线，保证历史数据升级后全部可见。
		`ALTER TABLE ds_linked_sites ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1`,
```

- [ ] **Step 2: 编译确认无误**

Run: `cd ops-site && go build ./internal/shell/datasourcestore/`
Expected: 无输出（成功）

- [ ] **Step 3: 提交**

```bash
git add ops-site/internal/shell/datasourcestore/store.go
git commit -m "feat(ops-site/datasource): ds_linked_sites 增量加 enabled 列"
```

---

### Task 3: Store 层读写 enabled

**Files:**
- Modify: `internal/shell/datasourcestore/linked_store.go`
- Test: `internal/shell/datasourcestore/linked_store_test.go`

**Interfaces:**
- Consumes: `ds_linked_sites.enabled` 列（Task 2）。
- Produces: `LinkedSite` 结构含 `Enabled bool`（`json:"enabled"`）；`ListLinked`/`GetLinked` 回填 `Enabled`，`CreateLinked`/`CreateLinkedTx`/`UpdateLinked` 持久化 `Enabled`（DB 存 1/0）。Handler（Task 5）与迁移（Task 4）依赖此字段。

- [ ] **Step 1: 写失败测试（enabled 往返）**

在 `linked_store_test.go` 末尾追加：

```go
func TestLinkedEnabledRoundTrip(t *testing.T) {
	s := newTestStore(t)
	// 新建上线站点
	id, err := s.CreateLinked(LinkedSite{Name: "up", URL: "http://u", Enabled: true, Sort: 1})
	require.NoError(t, err)
	got, found, err := s.GetLinked(id)
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, got.Enabled)

	// 更新为下线
	ok, err := s.UpdateLinked(LinkedSite{ID: id, Name: "up", URL: "http://u", Enabled: false})
	require.NoError(t, err)
	require.True(t, ok)
	got, _, err = s.GetLinked(id)
	require.NoError(t, err)
	assert.False(t, got.Enabled)

	// List 也带回 Enabled
	list, err := s.ListLinked()
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.False(t, list[0].Enabled)
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run TestLinkedEnabledRoundTrip -v`
Expected: 编译失败，`LinkedSite` 无 `Enabled` 字段

- [ ] **Step 3: 结构体加字段**

```go
type LinkedSite struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Icon    string `json:"icon"`
	Region  string `json:"region"`
	Sort    int    `json:"sort"`
	Enabled bool   `json:"enabled"`
}
```

- [ ] **Step 4: ListLinked / GetLinked 补 enabled 列与 Scan**

`ListLinked` 的 SELECT 与 Scan：

```go
	rows, err := s.db.Query(`SELECT id,name,url,icon,region,sort,enabled FROM ds_linked_sites ORDER BY sort, id`)
	// ...
		if err := rows.Scan(&r.ID, &r.Name, &r.URL, &r.Icon, &r.Region, &r.Sort, &r.Enabled); err != nil {
```

`GetLinked` 同步：

```go
	err := s.db.QueryRow(`SELECT id,name,url,icon,region,sort,enabled FROM ds_linked_sites WHERE id=?`, id).
		Scan(&r.ID, &r.Name, &r.URL, &r.Icon, &r.Region, &r.Sort, &r.Enabled)
```

> `database/sql` + glebarez/go-sqlite 支持将 INTEGER 0/1 直接 Scan 进 `*bool`，无需手工转换。

- [ ] **Step 5: Create/CreateTx/Update 补 enabled**

`CreateLinked`：

```go
	res, err := s.db.Exec(`INSERT INTO ds_linked_sites (name,url,icon,region,sort,enabled,updated_at) VALUES (?,?,?,?,?,?,?)`,
		site.Name, site.URL, site.Icon, site.Region, site.Sort, site.Enabled, time.Now().Unix())
```

`CreateLinkedTx`：

```go
	res, err := tx.Exec(`INSERT INTO ds_linked_sites (name,url,icon,region,sort,enabled,updated_at) VALUES (?,?,?,?,?,?,?)`,
		site.Name, site.URL, site.Icon, site.Region, site.Sort, site.Enabled, time.Now().Unix())
```

`UpdateLinked`：

```go
	res, err := s.db.Exec(`UPDATE ds_linked_sites SET name=?,url=?,icon=?,region=?,sort=?,enabled=?,updated_at=? WHERE id=?`,
		site.Name, site.URL, site.Icon, site.Region, site.Sort, site.Enabled, time.Now().Unix(), site.ID)
```

- [ ] **Step 6: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run 'TestLinked' -v`
Expected: PASS（新增用例 + 原 TestLinkedCRUD 均通过）

> 原 `TestLinkedCRUD` 未设 `Enabled`，默认 false，不影响其断言（它不检查 enabled）。

- [ ] **Step 7: 提交**

```bash
git add ops-site/internal/shell/datasourcestore/linked_store.go ops-site/internal/shell/datasourcestore/linked_store_test.go
git commit -m "feat(ops-site/datasource): LinkedSite 持久化 enabled 字段"
```

---

### Task 4: 迁移路径老数据默认上线

**Files:**
- Modify: `internal/feature/datasource/migrate_linked.go`（`copyLinkedRows`）

**Interfaces:**
- Consumes: `LinkedSite.Enabled`（Task 3）、`CreateLinkedTx`（Task 3）。
- Produces: 从旧 `portal.db/portal_sites` 搬运的站点统一 `Enabled=true`（上线）。

- [ ] **Step 1: copyLinkedRows 补默认上线**

旧 `portal_sites` 无 enabled 概念。在 Scan 完各字段后、`CreateLinkedTx` 前显式置上线：

```go
		site.Name, site.URL, site.Icon = name.String, url.String, icon.String
		site.Enabled = true // 旧数据统一视为上线
		if _, err := dst.CreateLinkedTx(tx, site); err != nil {
			return err
		}
```

- [ ] **Step 2: 编译确认无误**

Run: `cd ops-site && go build ./internal/feature/datasource/`
Expected: 无输出（成功）

- [ ] **Step 3: 运行迁移相关测试确认未回归**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run 'Linked|Migrate|Seed' -v`
Expected: PASS

- [ ] **Step 4: 提交**

```bash
git add ops-site/internal/feature/datasource/migrate_linked.go
git commit -m "feat(ops-site/datasource): 迁移旧关联站点默认上线"
```

---

### Task 5: Handler 空 icon 自动生成 + enabled 语义

**Files:**
- Modify: `internal/feature/datasource/linked_handler.go`（`Create`、`Update`）
- Test: `internal/feature/datasource/linked_handler_test.go`

**Interfaces:**
- Consumes: `guessIcon`（Task 1）、`LinkedSite.Enabled`（Task 3）。
- Produces: Create/Update 在 `row.Icon == ""` 时用 `guessIcon(row.Name, row.URL)` 填充后再写库；`enabled` 由客户端 JSON 决定（前端表单负责默认上线，见 Task 6/7）。

- [ ] **Step 1: 写失败测试（空 icon 自动生成 + enabled 往返）**

在 `linked_handler_test.go` 末尾追加：

```go
func TestLinkedCreateAutoIcon(t *testing.T) {
	store := newDSStore(t)
	lh := &linkedHandler{store: store}

	// icon 留空 + 名称含地域关键词 → 自动生成
	body, err := json.Marshal(datasourcestore.LinkedSite{
		Name: "新加坡号池", URL: "http://sg/dashboard", Icon: "", Enabled: true, Sort: 1,
	})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	lh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/linked/sites", bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, rec.Code)

	list, err := store.ListLinked()
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "🇸🇬", list[0].Icon) // 号池但地域先命中
	assert.True(t, list[0].Enabled)
}

func TestLinkedCreateKeepsExplicitIcon(t *testing.T) {
	store := newDSStore(t)
	lh := &linkedHandler{store: store}
	body, err := json.Marshal(datasourcestore.LinkedSite{
		Name: "任意", URL: "http://x", Icon: "🎯", Enabled: true,
	})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	lh.Create(rec, httptest.NewRequest(http.MethodPost, "/api/linked/sites", bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, rec.Code)
	list, err := store.ListLinked()
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "🎯", list[0].Icon) // 已有 icon 不覆盖
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run 'TestLinkedCreateAutoIcon|TestLinkedCreateKeepsExplicitIcon' -v`
Expected: FAIL —— 自动生成用例断言 icon 为空（当前 handler 不填充）

- [ ] **Step 3: Create/Update 在校验后写库前填充空 icon**

`Create`：在 `row.Region = region` 后、`h.store.CreateLinked(row)` 前加入：

```go
	row.Icon = strings.TrimSpace(row.Icon)
	if row.Icon == "" {
		row.Icon = guessIcon(row.Name, row.URL)
	}
```

`Update`：在 `row.Region = region` 后、`h.store.UpdateLinked(row)` 前加入同样代码：

```go
	row.Icon = strings.TrimSpace(row.Icon)
	if row.Icon == "" {
		row.Icon = guessIcon(row.Name, row.URL)
	}
```

> `linked_handler.go` 已导入 `strings`，无需新增 import。

- [ ] **Step 4: 运行 handler 测试确认通过**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run 'TestLinked' -v`
Expected: PASS（现有 CRUD/region 测试 + 新增 2 个 icon 契约测试）

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/feature/datasource/linked_handler.go ops-site/internal/feature/datasource/linked_handler_test.go
git commit -m "feat(ops-site/datasource): 关联站点空图标保存时自动生成"
```

---

### Task 6: 管理页编辑表单加上下线字段

**Files:**
- Modify: `internal/feature/datasource/ui/linked.html`（说明文案、`renderModalBody`、`readForm`）

**Interfaces:**
- Consumes: List API 返回的 `site.enabled`（Task 3/5）、Create/Update 接收 `enabled`（Task 5）。
- Produces: 新增站点默认 `enabled:true` 且保存 payload 显式携带；编辑站点保持/修改当前 enabled。

- [ ] **Step 1: 更新页面说明文案**

将 L15 文案改为：

```html
<div class="ops-page-sub">关联系统站点维护，供侧栏「关联系统」顶部 TAB 内嵌导航；仅存名称/URL/图标/区域/排序/状态，无凭据</div>
```

- [ ] **Step 2: 加布尔开关 HTML helper**

在 `regionSelect` 后新增：

```js
function boolSwitch(id, checked){
  return `<label style="display:inline-flex;align-items:center;gap:8px;margin-top:6px;cursor:pointer">`
    + `<input id="${id}" type="checkbox"${checked?' checked':''}>`
    + `<span>${checked?'上线':'下线'}</span></label>`;
}
```

开关文字需实时更新：在 `renderModalBody` 设置 innerHTML 后绑定 change：

```js
  $('#f-enabled').onchange = function(){ this.nextElementSibling.textContent = this.checked ? '上线' : '下线'; };
```

- [ ] **Step 3: 新增默认上线 + 表单渲染 enabled**

将 `renderModalBody` 首行默认对象改为：

```js
  const s = editing || { id:0, name:'', url:'', icon:'', region:'', sort:0, enabled:true };
```

在图标和排序之间加入状态字段：

```js
    fieldRow('图标（可空，保存时自动生成）', textInput('f-icon', s.icon)) +
    fieldRow('状态', boolSwitch('f-enabled', s.enabled !== false && s.enabled !== 0)) +
    fieldRow('排序', textInput('f-sort', s.sort==null?0:s.sort, 'type="number"'));
  $('#f-enabled').onchange = function(){ this.nextElementSibling.textContent = this.checked ? '上线' : '下线'; };
```

> `s.enabled !== false && s.enabled !== 0` 兼容旧 API 没有 enabled 字段（`undefined` 视为上线）。

- [ ] **Step 4: readForm 显式发送 enabled**

```js
  return {
    id: editing ? editing.id : 0,
    name: $('#f-name').value.trim(), url: $('#f-url').value.trim(),
    region: $('#f-region').value, icon: $('#f-icon').value.trim(), sort: parseInt($('#f-sort').value, 10) || 0,
    enabled: $('#f-enabled').checked,
  };
```

- [ ] **Step 5: 手工语法核验**

Run: `cd ops-site && grep -n 'f-enabled\|boolSwitch\|enabled:' internal/feature/datasource/ui/linked.html`
Expected: 至少 5 处匹配，包含 helper、默认值、字段渲染、change、payload。

- [ ] **Step 6: 提交**

```bash
git add ops-site/internal/feature/datasource/ui/linked.html
git commit -m "feat(ops-site/datasource): 关联站点编辑表单加上下线字段"
```

---

### Task 7: 管理页列表加状态开关列

**Files:**
- Modify: `internal/feature/datasource/ui/linked.html`（`renderTable` columns + 新增 `toggleEnabled`）

**Interfaces:**
- Consumes: List 返回的 `row.enabled`、Update API（Task 5）。
- Produces: 列表「状态」列一键翻转上下线，复用 `PUT /sites`。

- [ ] **Step 1: columns 加状态列**

在 `region` 列与 `url` 列之间插入状态列（渲染开关按钮，`enabled` 缺省视为上线）：

```js
      { key:"region", title:"区域", render:(v)=>v?esc(v):'—' },
      { key:"enabled", title:"状态", render:(v,row)=>{
          const up = v !== false && v !== 0;
          return `<button class="ops-btn ops-btn-sm${up?'':' ops-btn-danger'}" `
            + `onclick="toggleEnabled(${row.id})" data-ops-write>${up?'🟢 上线':'⚪ 下线'}</button>`;
        } },
      { key:"url", title:"URL", render:(v)=>`<a href="${esc(v)}" target="_blank" rel="noopener">${esc(v)}</a>` },
```

- [ ] **Step 2: 新增 toggleEnabled 函数**

在 `askDelete` 之前新增（翻转当前站点 enabled 并 PUT 全量字段，避免丢字段）：

```js
window.toggleEnabled = async function(id){
  const row = allRows.find(s=>s.id===id); if(!row) return;
  const next = !(row.enabled !== false && row.enabled !== 0);
  try{
    const r = await fetch(API + '/sites', {
      method:'PUT', headers:{'Content-Type':'application/json'},
      body: JSON.stringify({ ...row, enabled: next }),
    });
    if(!r.ok) throw new Error(await responseError(r, '切换状态失败'));
    toast('已' + (next?'上线':'下线') + '站点：' + row.name); load();
  }catch(e){ setMsg('错误：' + (e.message || '切换状态失败'), true); }
};
```

> 直接展开 `...row` 携带 name/url/icon/region/sort，只改 enabled，满足 Update 的 name/url 必填校验；icon 非空不会被 guessIcon 覆盖。

- [ ] **Step 3: 手工语法核验**

Run: `cd ops-site && grep -n 'toggleEnabled\|title:"状态"' internal/feature/datasource/ui/linked.html`
Expected: 至少 3 处（列定义、按钮 onclick、函数定义）。

- [ ] **Step 4: 提交**

```bash
git add ops-site/internal/feature/datasource/ui/linked.html
git commit -m "feat(ops-site/datasource): 关联站点列表加状态开关列"
```

---

### Task 8: 顶栏 TAB 过滤下线 + 空图标前端兜底

**Files:**
- Modify: `internal/shell/server/static/shell-nav.js`（新增 `LINKED_ICON_RULES`/`guessIconJS`；改 tabsHTML 渲染块 L291-301）

**Interfaces:**
- Consumes: `/f/datasource/api/linked/sites` 返回的 `enabled`/`icon`（Task 5）。
- Produces: 顶栏 TAB 只渲染 `enabled≠0` 站点；空 icon 用 `guessIconJS` 兜底，规则与后端 `iconRules`（Task 1）一致。

- [ ] **Step 1: 新增前端规则表与 guessIconJS**

在 `fetchPortalSites` 定义附近（L128 之后）新增。规则表顺序/内容必须与 `linked_icon.go` 的 `iconRules` 完全一致：

```js
  // 与后端 linked_icon.go 的 iconRules 保持一致（顺序即优先级）。仅在站点 icon 为空时兜底。
  const LINKED_ICON_RULES = [
    { kw: ["北京","中国","cn"], icon: "🇨🇳" },
    { kw: ["国际","美","us","弗吉尼亚"], icon: "🌎" },
    { kw: ["东京","日本","jp","tokyo"], icon: "🇯🇵" },
    { kw: ["新加坡","sg"], icon: "🇸🇬" },
    { kw: ["号池","pool"], icon: "🏊" },
    { kw: ["预下线","下线","deprecated"], icon: "📦" },
    { kw: ["cch","claude"], icon: "🤖" },
    { kw: ["主站","main"], icon: "🏠" },
    { kw: ["业务站","api"], icon: "🚀" },
  ];
  function guessIconJS(name, url) {
    const hay = ((name || "") + " " + (url || "")).toLowerCase();
    for (const r of LINKED_ICON_RULES) {
      if (r.kw.some((k) => hay.includes(k))) return r.icon;
    }
    const trimmed = (name || "").trim();
    return trimmed ? [...trimmed][0].toUpperCase() : "•";
  }
```

- [ ] **Step 2: 改 tabsHTML 渲染块**

将 L291-301 的 `tabsHTML` 计算替换为（加过滤 + 空 icon 兜底）：

```js
    const tabsHTML = isPortalPage && portalSites.some((s) => s.enabled !== 0 && s.enabled !== false)
      ? `<div class="ops-topbar-tabs">` +
          portalSites
            .filter((s) => s.enabled !== 0 && s.enabled !== false)
            .map((s, i) => {
              const isActive = activeSiteId ? String(s.id) === activeSiteId : i === 0;
              const icon = s.icon || guessIconJS(s.name, s.url);
              const label = (icon ? icon + " " : "") + s.name;
              return `<button type="button" class="ops-tab${isActive ? " active" : ""}" data-id="${escapeHTML(String(s.id))}">${escapeHTML(label)}</button>`;
            })
            .join("") +
        `</div>`
      : `<div class="ops-topbar-title">${escapeHTML(title)}</div>`;
```

> 用 `.some(...)` 判定是否有上线站点：全下线时回退到 title（现有分支）。`enabled === undefined` 兼容旧数据视为上线（`!== 0 && !== false` 均为真）。

- [ ] **Step 3: 手工语法核验**

Run: `cd ops-site && grep -n 'guessIconJS\|LINKED_ICON_RULES\|filter((s)' internal/shell/server/static/shell-nav.js`
Expected: 至少 4 处（规则表、函数定义、some 判定、filter、兜底调用）。

- [ ] **Step 4: 提交**

```bash
git add ops-site/internal/shell/server/static/shell-nav.js
git commit -m "feat(ops-site/shell): 顶栏 TAB 过滤下线站点+空图标前端兜底"
```

---

### Task 9: 全量构建与测试 + CHANGELOG

**Files:**
- Modify: `ops-site/CHANGELOG.md`

**Interfaces:**
- Consumes: Task 1-8 全部产物。
- Produces: 通过整包构建与测试；CHANGELOG 记录行为变化。

- [ ] **Step 1: 整包构建**

Run: `cd ops-site && go build ./...`
Expected: 无输出（成功）

- [ ] **Step 2: 跑相关包全部测试**

Run: `cd ops-site && go test ./internal/feature/datasource/... ./internal/shell/datasourcestore/...`
Expected: `ok`（全部通过）

- [ ] **Step 3: 本地起服务人工验收（可选，非阻塞）**

启动 ops-site（按 `ops-dev.sh`/现有 dev 流程），进「关联系统」页：
- 空 icon 站点顶栏 TAB 显示自动 emoji；管理页可编辑图标覆盖。
- 管理页点某站「状态」切下线 → 顶栏该 TAB 消失；再切上线 → 恢复。
- 新增站点默认上线。

若无法本地起服务，声明「构建+单测已过，人工验收未跑」，不算完成缺口。

- [ ] **Step 4: 更新 CHANGELOG**

在 `ops-site/CHANGELOG.md` 顶部未发布区追加（保持既有格式）：

```markdown
- feat(datasource): 关联系统站点新增上下线开关，下线站点不在顶部 TAB 显示（管理页仍可见、可重新上线）；站点无图标时保存时按名称/URL 关键词自动生成 emoji 图标，顶栏对历史空图标同规则兜底。
```

- [ ] **Step 5: 提交**

```bash
git add ops-site/CHANGELOG.md
git commit -m "docs(ops-site): 记录关联站点图标自动生成与上下线开关"
```

---

## Self-Review

**1. Spec 覆盖：**
- 图标关键词映射（保存写库）→ Task 1（函数）+ Task 5（handler 填充）。✅
- 前端历史空值兜底 → Task 8（guessIconJS）。✅
- 前后端规则表一致 → Task 1 与 Task 8 规则表逐条对应，注释互指。✅
- enabled 列增量 DDL → Task 2。✅
- Store 读写 enabled → Task 3。✅
- 迁移默认上线 → Task 4。✅
- 新增站点默认上线（前端显式传值）→ Task 6。✅
- 下线仅顶栏 TAB 隐藏、管理页可见可重新上线 → Task 7（列表开关）+ Task 8（TAB 过滤）。✅
- 全下线回退 title → Task 8 的 `.some` 判定。✅
- 测试 → Task 1/3/5 均含 table-driven / 往返 / 契约测试。✅
- 无缺口。

**2. Placeholder 扫描：** 无 TBD/TODO；每个代码步骤含完整可粘贴代码；无「同 Task N」引用。✅

**3. 类型一致性：**
- `guessIcon(name, url string) string`（Task 1）↔ Task 5 调用签名一致。✅
- `LinkedSite.Enabled bool`（Task 3）↔ Task 4/5 使用一致。✅
- 前端 `guessIconJS(name, url)`（Task 8）↔ 后端同名语义，兜底大写化一致（`toUpperCase` / `strings.ToUpper`）。✅
- SQL 列 `enabled`（Task 2/3）全 Task 拼写一致。✅

**4. 行为 vs 实现检查：** 代码块多为测试契约与既有代码的精确 patch（vanilla JS/Go 无构建链，需写死路径与结构）。关键行为约束（「空则生成、非空不覆盖」「下线不进 TAB、管理页可见」「全下线回退 title」）已在测试与注释中锁定，而非仅锁实现细节。emoji 具体字符属产品选择，已在 spec 确认。✅

无遗留问题。

