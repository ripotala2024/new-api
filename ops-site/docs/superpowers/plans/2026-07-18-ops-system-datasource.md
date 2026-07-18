# 运维系统数据源 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** ops-site 新增一类同构数据源「运维系统」（ops），复用关联系统（linked）全部逻辑，多一个「运维」菜单入口、一个配置 Tab、一个 iframe 承载页。

**Architecture:** 复用 `ds_linked_sites` 表加 `category` 列（linked/ops）区分两类站点；复用 `/api/linked/sites` 端点加 `category` 查询/请求参分流；前端克隆一个配置页片段 `ops-linked.html` 与一个承载页 `ops-view.html`，shell-nav 扩展承载页类型判定。反代 `/proxy/{id}/` 与 `_next` 兜底零改动（站点 id 全局唯一，与 category 无关）。

**Tech Stack:** Go 1.22（`net/http.ServeMux`）、SQLite（`database/sql` + modernc sqlite）、vanilla JS 内嵌 UI、testify。

## Global Constraints

- Go module 根：`github.com/QuantumNous/new-api/ops-site`（独立 module）。
- 本地表 DDL 只走 `datasourcestore.Migrations()`，SQLite `ADD COLUMN`，禁 GORM AutoMigrate（ops-site 铁律 4）。
- 命名空间固定 `datasource`（`datasourcestore.NS`）；ops-site 数据只落自有 SQLite，禁写主站库（铁律 10）。
- 前端二次确认/提示走 `window.OpsUI`，禁 `alert/confirm/prompt`；表单模态禁点遮罩关闭（铁律 11/12）。
- 不触碰 new-api / QuantumNous 品牌标识（根 CLAUDE.md Rule 5）。
- 新增/重写 Go 测试用 `github.com/stretchr/testify/require`（fatal）与 `assert`（非 fatal）。
- `category` 合法值仅 `"linked"` 与 `"ops"`；缺省一律落 `"linked"`（保证存量关联系统无感）。
- 后端测试遵循 AGENTS.md：table 测试、显式输入与精确期望、验真实契约，不刷覆盖率。

---

### Task 1: store 层加 category 迁移与 CRUD 支持

**Files:**
- Modify: `internal/shell/datasourcestore/store.go`（Migrations 追加 ADD COLUMN）
- Modify: `internal/shell/datasourcestore/linked_store.go`（struct + 五个方法）
- Test: `internal/shell/datasourcestore/store_test.go`（追加 category 表测试）

**Interfaces:**
- Consumes: 现有 `Store.db *sql.DB`、`ApplyMigrations`、`Migrations()`。
- Produces:
  - `LinkedSite.Category string`（json tag `category`）
  - `ListLinked(category string) ([]LinkedSite, error)` — 按 category 过滤
  - `GetLinked(id int64) (LinkedSite, bool, error)` — 签名不变，全局 id，SELECT 补 category 列
  - `CreateLinked(site LinkedSite) (int64, error)` / `CreateLinkedTx(tx *sql.Tx, site LinkedSite) (int64, error)` — 写入 category
  - `UpdateLinked(site LinkedSite) (bool, error)` — 更新含 category

- [ ] **Step 1: 写失败测试 —— category 过滤与写入契约**

在 `internal/shell/datasourcestore/store_test.go` 追加（若无该文件则新建，包名 `datasourcestore`）：

```go
func TestLinkedCategoryFilter(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))
	s := &Store{db: db}

	linkedID, err := s.CreateLinked(LinkedSite{Name: "关联A", URL: "https://a.example", Category: "linked"})
	require.NoError(t, err)
	opsID, err := s.CreateLinked(LinkedSite{Name: "运维B", URL: "https://b.example", Category: "ops"})
	require.NoError(t, err)

	linked, err := s.ListLinked("linked")
	require.NoError(t, err)
	assert.Len(t, linked, 1)
	assert.Equal(t, "关联A", linked[0].Name)

	ops, err := s.ListLinked("ops")
	require.NoError(t, err)
	assert.Len(t, ops, 1)
	assert.Equal(t, "运维B", ops[0].Name)

	// GetLinked 按全局 id，与 category 无关
	got, ok, err := s.GetLinked(opsID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "ops", got.Category)
	_ = linkedID
}

func TestLinkedCategoryDefaultBackfill(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))
	// 模拟存量行：不含 category 列的插入路径由 ADD COLUMN DEFAULT 'linked' 兜底
	_, err = db.Exec(`INSERT INTO ds_linked_sites (name,url,icon,region,sort,enabled,updated_at) VALUES ('旧','https://old.example','','',0,1,0)`)
	require.NoError(t, err)
	s := &Store{db: db}
	linked, err := s.ListLinked("linked")
	require.NoError(t, err)
	assert.Len(t, linked, 1)
	assert.Equal(t, "linked", linked[0].Category)
}
```

确认测试文件 import 头含：`"database/sql"`、`"testing"`、`_ "github.com/glebarez/go-sqlite"`（注册驱动名 `sqlite`，与 `store_test.go` 现有 import 一致，已有则复用）、`"github.com/stretchr/testify/require"`、`"github.com/stretchr/testify/assert"`。`Store` 结构体字段 `db` 为包内私有，测试在同包 `datasourcestore` 内可直接 `&Store{db: db}`（现有测试同款）。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run 'TestLinkedCategory' -v`
Expected: 编译失败或 FAIL —— `LinkedSite` 无 `Category` 字段、`ListLinked` 不接受参数。

- [ ] **Step 3: 迁移追加 category 列**

在 `store.go` 的 `Migrations()` 返回切片里，紧接 `enabled` 那条 `ALTER TABLE ds_linked_sites ADD COLUMN enabled ...` 之后追加一条（保持增量 ADD COLUMN 风格，靠 `ApplyMigrations` 的 duplicate-column 容错幂等）：

```go
		// category 走增量 ADD COLUMN：区分 linked（关联系统，默认）与 ops（运维系统）。
		// 存量行升级后默认落 'linked'，关联系统语义无感不变。
		`ALTER TABLE ds_linked_sites ADD COLUMN category TEXT NOT NULL DEFAULT 'linked'`,
```

- [ ] **Step 4: struct 加字段**

`linked_store.go` 的 `LinkedSite` 追加字段：

```go
type LinkedSite struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Icon     string `json:"icon"`
	Region   string `json:"region"`
	Sort     int    `json:"sort"`
	Enabled  bool   `json:"enabled"`
	Category string `json:"category"`
}
```

- [ ] **Step 5: 改 ListLinked 按 category 过滤**

```go
// ListLinked 返回指定 category 的书签，按 sort,id 升序。category 传 "linked" 或 "ops"。
func (s *Store) ListLinked(category string) ([]LinkedSite, error) {
	rows, err := s.db.Query(`SELECT id,name,url,icon,region,sort,enabled,category FROM ds_linked_sites WHERE category=? ORDER BY sort, id`, category)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LinkedSite{}
	for rows.Next() {
		var r LinkedSite
		if err := rows.Scan(&r.ID, &r.Name, &r.URL, &r.Icon, &r.Region, &r.Sort, &r.Enabled, &r.Category); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
```

- [ ] **Step 6: GetLinked 补 category 列（签名不变，全局 id）**

```go
func (s *Store) GetLinked(id int64) (LinkedSite, bool, error) {
	var r LinkedSite
	err := s.db.QueryRow(`SELECT id,name,url,icon,region,sort,enabled,category FROM ds_linked_sites WHERE id=?`, id).
		Scan(&r.ID, &r.Name, &r.URL, &r.Icon, &r.Region, &r.Sort, &r.Enabled, &r.Category)
	if err == sql.ErrNoRows {
		return LinkedSite{}, false, nil
	}
	if err != nil {
		return LinkedSite{}, false, err
	}
	return r, true, nil
}
```

- [ ] **Step 7: Create/CreateTx/Update 写入 category**

```go
func (s *Store) CreateLinked(site LinkedSite) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO ds_linked_sites (name,url,icon,region,sort,enabled,category,updated_at) VALUES (?,?,?,?,?,?,?,?)`,
		site.Name, site.URL, site.Icon, site.Region, site.Sort, site.Enabled, site.Category, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) CreateLinkedTx(tx *sql.Tx, site LinkedSite) (int64, error) {
	res, err := tx.Exec(`INSERT INTO ds_linked_sites (name,url,icon,region,sort,enabled,category,updated_at) VALUES (?,?,?,?,?,?,?,?)`,
		site.Name, site.URL, site.Icon, site.Region, site.Sort, site.Enabled, site.Category, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateLinked(site LinkedSite) (bool, error) {
	res, err := s.db.Exec(`UPDATE ds_linked_sites SET name=?,url=?,icon=?,region=?,sort=?,enabled=?,category=?,updated_at=? WHERE id=?`,
		site.Name, site.URL, site.Icon, site.Region, site.Sort, site.Enabled, site.Category, time.Now().Unix(), site.ID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
```

> 注：`CreateLinkedTx` 由 seed/migrate 调用，传入 `LinkedSite{Category:""}` 时会写空串而非 'linked'。故 Task 3 的 seed/migrate 调用点必须显式设 `Category: "linked"`（见 Task 3）。`DeleteLinked(id)` 不变（全局 id）。

- [ ] **Step 8: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/shell/datasourcestore/ -run 'TestLinkedCategory' -v`
Expected: PASS（两个测试均绿）。

- [ ] **Step 9: 全包编译与既有测试回归**

Run: `cd ops-site && go build ./... && go test ./internal/shell/datasourcestore/ -v`
Expected: 编译通过。此处**预期会暴露**其它调用 `ListLinked()` 无参的编译错误（migrate_linked.go / seed_linked.go），在 Task 2 修复——本 Task 只需 `datasourcestore` 包内测试通过；若 build 因跨包调用点失败属正常，记录待 Task 2 修复。

- [ ] **Step 10: 提交**

```bash
cd ops-site && git add internal/shell/datasourcestore/store.go internal/shell/datasourcestore/linked_store.go internal/shell/datasourcestore/store_test.go
git commit -m "feat(ops-site): ds_linked_sites 增 category 列，store 层支持 linked/ops 分类"
```

---

### Task 2: 修复 ListLinked 调用点 + handler 层 category 分流

**Files:**
- Modify: `internal/feature/datasource/migrate_linked.go`（`ListLinked("linked")` + seed 行设 category）
- Modify: `internal/feature/datasource/seed_linked.go`（`ListLinked("linked")` + `CreateLinkedTx` 行设 category）
- Modify: `internal/feature/datasource/linked_handler.go`（List 读 query、Create/Update 校验+透传 category）
- Test: `internal/feature/datasource/linked_handler_test.go`（追加 category 分流测试）

**Interfaces:**
- Consumes: Task 1 的 `ListLinked(category)`、`LinkedSite.Category`、`CreateLinked`/`UpdateLinked`。
- Produces:
  - `linkedHandler.List` 支持 `?category=ops`（缺省 `"linked"`）
  - `linkedHandler.Create` / `Update` 校验并落 category
  - 新增包内 helper `normalizeCategory(string) (string, bool)`

- [ ] **Step 1: 写失败测试 —— handler category 分流**

在 `linked_handler_test.go` 追加（复用文件现有 import 与 fixture；若需构造 store，参照文件内既有 handler 测试的建库方式）：

```go
func TestLinkedListCategoryDefault(t *testing.T) {
	// 无 category 参数 → 默认 linked
	got, ok := normalizeCategory("")
	require.True(t, ok)
	assert.Equal(t, "linked", got)
}

func TestNormalizeCategory(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"", "linked", true},
		{"linked", "linked", true},
		{"ops", "ops", true},
		{" ops ", "ops", true},
		{"bogus", "", false},
	}
	for _, c := range cases {
		got, ok := normalizeCategory(c.in)
		assert.Equal(t, c.ok, ok, "in=%q", c.in)
		if c.ok {
			assert.Equal(t, c.want, got, "in=%q", c.in)
		}
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run 'TestNormalizeCategory|TestLinkedListCategoryDefault' -v`
Expected: 编译失败 —— `normalizeCategory` 未定义。

- [ ] **Step 3: linked_handler.go 加 normalizeCategory helper**

在 `normalizeRegion` 函数后追加：

```go
// normalizeCategory 去空白并校验数据源分类；空值默认 "linked"（关联系统），
// 非法值返回 ok=false。合法值仅 "linked"（关联系统）与 "ops"（运维系统）。
func normalizeCategory(category string) (string, bool) {
	category = strings.TrimSpace(category)
	if category == "" {
		return "linked", true
	}
	if category == "linked" || category == "ops" {
		return category, true
	}
	return "", false
}
```

- [ ] **Step 4: List 读 query category**

替换 `linkedHandler.List`：

```go
// List GET /api/linked/sites?category=linked|ops — 返回指定分类站点列表（缺省 linked）。
func (h *linkedHandler) List(w http.ResponseWriter, r *http.Request) {
	category, ok := normalizeCategory(r.URL.Query().Get("category"))
	if !ok {
		http.Error(w, "category 非法：仅支持 linked 或 ops", http.StatusBadRequest)
		return
	}
	out, err := h.store.ListLinked(category)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sites": out})
}
```

- [ ] **Step 5: Create 校验并落 category**

在 `Create` 内，`region, ok := normalizeRegion(row.Region)` 校验块之后、`id, err := h.store.CreateLinked(row)` 之前，插入 category 归一：

```go
	category, catOK := normalizeCategory(row.Category)
	if !catOK {
		http.Error(w, "category 非法：仅支持 linked 或 ops", http.StatusBadRequest)
		return
	}
	row.Category = category
```

- [ ] **Step 6: Update 校验并落 category**

在 `Update` 内，同样在 region 校验之后、`ok, err := h.store.UpdateLinked(row)` 之前插入同一段（复用变量名避免冲突）：

```go
	category, catOK := normalizeCategory(row.Category)
	if !catOK {
		http.Error(w, "category 非法：仅支持 linked 或 ops", http.StatusBadRequest)
		return
	}
	row.Category = category
```

> 注：`Update` 内已有 `region, valid := normalizeRegion(...)`，故此处用 `catOK` 变量名不与之冲突。

- [ ] **Step 7: 修 seed_linked.go 调用点**

`seed_linked.go` 中 `existing, err := dst.ListLinked()` 改为 `existing, err := dst.ListLinked("linked")`（seed 仅针对关联系统，ops 不预置种子）。同一文件构造 `site := datasourcestore.LinkedSite{...}` 处补 `Category: "linked"`：

```go
			site := datasourcestore.LinkedSite{
				Name: s.Name, URL: s.URL, Icon: s.Icon, Region: region, Sort: s.Sort, Category: "linked",
			}
```

- [ ] **Step 8: 修 migrate_linked.go 调用点**

`migrate_linked.go` 中 `existing, err := dst.ListLinked()` 改为 `existing, err := dst.ListLinked("linked")`。`copyLinkedRows` 内 `var site datasourcestore.LinkedSite` 后、`dst.CreateLinkedTx(tx, site)` 前补一行 `site.Category = "linked"`（旧 portal 数据全部归入关联系统）。

- [ ] **Step 9: 运行测试确认通过 + 全包编译**

Run: `cd ops-site && go build ./... && go test ./internal/feature/datasource/ -run 'TestNormalizeCategory|TestLinkedListCategoryDefault' -v`
Expected: 编译通过（Task 1 遗留的跨包调用错误此时已全部修复），两测试 PASS。

- [ ] **Step 10: datasource 包全量回归**

Run: `cd ops-site && go test ./internal/feature/datasource/ -v`
Expected: 全绿。既有 linked handler 测试若因 List 签名从 `List(w, _)` 变为 `List(w, r)` 而需传非 nil `*http.Request`，按报错补 `httptest.NewRequest` 构造（现有测试多数已传 request）。

- [ ] **Step 11: 提交**

```bash
cd ops-site && git add internal/feature/datasource/linked_handler.go internal/feature/datasource/seed_linked.go internal/feature/datasource/migrate_linked.go internal/feature/datasource/linked_handler_test.go
git commit -m "feat(ops-site): linked handler 支持 category 分流，seed/migrate 归入 linked"
```

---

### Task 3: 反代 Referer 正则支持 ops-view

**Files:**
- Modify: `internal/feature/datasource/linked_proxy.go:57`（`refererSiteIDRe`）
- Test: `internal/feature/datasource/linked_proxy_test.go`（追加 ops-view 提取测试）

**Interfaces:**
- Consumes: 现有 `refererSiteIDRe`、`ServeRootNext`。
- Produces: 正则可从 `/f/datasource/ops-view?id={id}` 提取站点 id。

- [ ] **Step 1: 写失败测试**

在 `linked_proxy_test.go` 追加（若现有测试已覆盖 `refererSiteIDRe` 提取，仿其断言风格）：

```go
func TestRefererSiteIDReOpsView(t *testing.T) {
	cases := map[string]string{
		"https://ops/f/datasource/proxy/12/admin": "12",
		"https://ops/f/datasource/view?id=34":     "34",
		"https://ops/f/datasource/ops-view?id=56":  "56",
	}
	for ref, want := range cases {
		m := refererSiteIDRe.FindStringSubmatch(ref)
		require.NotNil(t, m, "ref=%s", ref)
		got := m[1]
		if got == "" {
			got = m[2]
		}
		assert.Equal(t, want, got, "ref=%s", ref)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run 'TestRefererSiteIDReOpsView' -v`
Expected: FAIL —— `ops-view?id=56` 提取不到（现正则 `view\?id=` 虽为 `ops-view` 的子串可能巧合命中，但需显式化以防未来 URL 改动；测试锁定行为）。

- [ ] **Step 3: 扩展正则**

`linked_proxy.go` 第 57 行改为同时匹配 `view` 与 `ops-view`：

```go
// refererSiteIDRe 从 Referer 提取代理站点 id：/f/datasource/proxy/{id}/、view?id={id} 或 ops-view?id={id}。
var refererSiteIDRe = regexp.MustCompile(`/f/datasource/(?:proxy/(\d+)(?:/|$)|(?:ops-)?view\?id=(\d+))`)
```

- [ ] **Step 4: 运行确认通过**

Run: `cd ops-site && go test ./internal/feature/datasource/ -run 'TestRefererSiteIDReOpsView' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
cd ops-site && git add internal/feature/datasource/linked_proxy.go internal/feature/datasource/linked_proxy_test.go
git commit -m "feat(ops-site): 反代 Referer 正则支持 ops-view?id= 提取站点 id"
```

---

### Task 4: 后端挂载新 UI 路由

**Files:**
- Modify: `internal/feature/datasource/feature.go`（mountUI 加两条路由）

**Interfaces:**
- Consumes: 现有 `servePage`、`mountUI`、`uiFS`。
- Produces: `GET /f/datasource/ops-linked`（配置页片段）、`GET /f/datasource/ops-view`（承载页）。

- [ ] **Step 1: mountUI 追加路由**

在 `feature.go` 的 `mountUI` 内，`/linked` 与 `/view` 之后追加：

```go
	r.Handle(http.MethodGet, "/ops-linked", servePage("ui/ops-linked.html"))
	r.Handle(http.MethodGet, "/ops-view", servePage("ui/ops-view.html"))
```

> 说明：CRUD API 路由不新增（复用 `/api/linked/sites`，靠 category 参分流，Task 2 已完成）。反代 `/proxy/{id}/` 与 `/_next/` 零改动。

- [ ] **Step 2: 编译确认（页面文件在 Task 5/6 创建，此步仅验路由语法）**

Run: `cd ops-site && go build ./...`
Expected: 编译通过。`servePage` 在运行时才 ReadFile，编译期不校验文件存在；页面文件将在 Task 5/6 落地（同一 commit 前不单独跑该路由）。

- [ ] **Step 3: 暂缓提交**

本 Task 与 Task 5/6 合并提交（路由与页面文件强耦合，单独提交会得到 404 的死路由）。跳到 Task 5。

---

### Task 5: 运维系统配置页 ops-linked.html

**Files:**
- Create: `internal/feature/datasource/ui/ops-linked.html`（克隆自 `ui/linked.html`）

**Interfaces:**
- Consumes: `/f/datasource/api/linked/sites`（Task 2 的 category 分流）、shell-nav.js 的 OpsUI。
- Produces: 数据源设置页第四个 Tab 的内嵌配置页，所有读写带 `category=ops`。

- [ ] **Step 1: 复制 linked.html 为 ops-linked.html**

```bash
cd ops-site && cp internal/feature/datasource/ui/linked.html internal/feature/datasource/ui/ops-linked.html
```

- [ ] **Step 2: 改 title（第 6 行）**

```html
<title>运维系统 · ops-site</title>
```

- [ ] **Step 3: 改 OPS_ACTIVE 标识（约第 44 行）**

```javascript
window.OPS_ACTIVE = "datasource:ops-linked";
```

- [ ] **Step 4: List 请求加 category=ops**

将 `const r = await fetch(API + '/sites');`（约第 91 行）改为：

```javascript
    const r = await fetch(API + '/sites?category=ops');
```

- [ ] **Step 5: 表单 payload 加 category（readForm 返回对象）**

在 `readForm()` 返回的对象字面量里追加 `category: 'ops'` 字段（与 `name/url/region/icon/sort/enabled` 并列）：

```javascript
  return {
    name: $('#f-name').value.trim(), url: $('#f-url').value.trim(),
    region: $('#f-region').value, icon: $('#f-icon').value.trim(), sort: parseInt($('#f-sort').value, 10) || 0,
    enabled: $('#f-enabled').checked,
    category: 'ops',
  };
```

> 这样 Create（POST）与上线/下线（PUT，`{ ...row, enabled: next }` 里 row 来自 list 已含 category）都会带上 `category:'ops'`。上线/下线的 PUT body 用的是列表回传的 row（已含 category=ops），无需额外改。

- [ ] **Step 6: 空态/文案检查**

搜索 ops-linked.html 内「关联」字样，酌情改为「运维系统」以贴合语义（如页面标题栏、空列表提示）。功能逻辑不受影响，纯文案。

- [ ] **Step 7: 暂缓提交，跳到 Task 6**

---

### Task 6: 运维系统承载页 ops-view.html + index.html 第四 Tab

**Files:**
- Create: `internal/feature/datasource/ui/ops-view.html`（克隆自 `ui/view.html`）
- Modify: `internal/feature/datasource/ui/index.html`（加第四个 Tab）

**Interfaces:**
- Consumes: `/f/datasource/api/linked/sites?category=ops`、shell-nav.js（Task 7 扩展承载页类型）。
- Produces: 运维系统 iframe 承载页；数据源设置页新增「运维系统」Tab。

- [ ] **Step 1: 复制 view.html 为 ops-view.html**

```bash
cd ops-site && cp internal/feature/datasource/ui/view.html internal/feature/datasource/ui/ops-view.html
```

- [ ] **Step 2: 改 title（第 6 行）**

```html
<title>运维系统 · ops-site</title>
```

- [ ] **Step 3: 改 OPS_ACTIVE 标识（约第 33-36 行）**

将：

```javascript
  var id = new URLSearchParams(location.search).get("id") || "";
  window.OPS_ACTIVE = id ? "linked-sites:" + id : "linked-sites";
```

改为（承载页类型改用 `ops-sites`，Task 7 的 shell-nav 会识别）：

```javascript
  var id = new URLSearchParams(location.search).get("id") || "";
  // 运维系统承载页专用标识 "ops-sites"（区别于关联系统 "linked-sites"）。
  window.OPS_ACTIVE = id ? "ops-sites:" + id : "ops-sites";
```

- [ ] **Step 4: List 请求加 category=ops（约第 187 行）**

```javascript
  fetch("/f/datasource/api/linked/sites?category=ops", { credentials: "same-origin" })
```

- [ ] **Step 5: 改空态文案（约第 198 行）**

```javascript
        showOverlay("暂无运维系统站点", "尚未配置任何上线的运维系统站点，请在「数据源设置」中添加或上线站点。");
```

> `history.replaceState` 里的 `/f/datasource/view?id=` 需同步改为 `/f/datasource/ops-view?id=`（约第 149 行），否则地址栏回退到 view 承载页。搜索 ops-view.html 内 `"/f/datasource/view"` 或 `"view?id="` 字样，改为 `ops-view`。

- [ ] **Step 6: index.html 加第四个 Tab**

`ui/index.html` 的 `#dsTabs` 内，`linked` 按钮后追加（第 21 行后）：

```html
    <button class="ops-tab" data-tab="ops-linked">运维系统</button>
```

- [ ] **Step 7: index.html TABS 数组加 ops-linked**

第 32 行 `var TABS = ["operate", "upstream", "linked"];` 改为：

```javascript
var TABS = ["operate", "upstream", "linked", "ops-linked"];
```

> `activate(tab)` 里 `frame.src = "./" + tab;` 天然支持 `./ops-linked`（Task 4 已挂该路由）。无需改 activate 逻辑。

- [ ] **Step 8: 提交 Task 4+5+6（路由 + 两页面 + Tab）**

```bash
cd ops-site && git add internal/feature/datasource/feature.go internal/feature/datasource/ui/ops-linked.html internal/feature/datasource/ui/ops-view.html internal/feature/datasource/ui/index.html
git commit -m "feat(ops-site): 新增运维系统配置页 Tab 与 iframe 承载页"
```

---

### Task 7: shell-nav 支持运维系统承载页与菜单入口

**Files:**
- Modify: `internal/shell/server/static/shell-nav.js`（承载页类型判定 + 入口 + TAB 数据源）

**Interfaces:**
- Consumes: 现有 `render()`、`fetchPortalSites()`、`fetchJSON`、`itemHTML`、`OPS_ACTIVE`。
- Produces: 识别 `ops-sites` / `ops-sites:<id>` 承载页；「运维」组新增「运维系统」入口指向 `/f/datasource/ops-view`；承载页按类型拉对应 category 站点。

> **改造原则（锁行为不锁实现）：** 现有代码用布尔 `isPortalPage` + 硬编码 `linked-sites` 前缀 + 固定拉 `category` 缺省。改造后需满足行为：承载页类型有两种（linked-sites → 关联系统、ops-sites → 运维系统），各自拉对应 category 的站点渲染顶栏 TAB，各自的菜单入口都在「运维」组，进入时该组强制展开、对应入口高亮。下面给出一种直接实现，实现者可在保持上述行为前提下调整写法。

- [ ] **Step 1: render() 顶部——承载页类型判定改造**

将现有：

```javascript
    const active = window.OPS_ACTIVE || "";
    const isPortalPage = active === "linked-sites" || active.startsWith("linked-sites:");
    const activeSiteId = active.startsWith("linked-sites:") ? active.slice("linked-sites:".length) : "";
```

改为（引入 portalKind：`""` | `"linked-sites"` | `"ops-sites"`）：

```javascript
    const active = window.OPS_ACTIVE || "";
    // 两类 iframe 承载页：linked-sites（关联系统）、ops-sites（运维系统）。
    // active 形如 "<kind>" 或 "<kind>:<siteId>"。
    let portalKind = "";
    if (active === "linked-sites" || active.startsWith("linked-sites:")) portalKind = "linked-sites";
    else if (active === "ops-sites" || active.startsWith("ops-sites:")) portalKind = "ops-sites";
    const isPortalPage = portalKind !== "";
    const prefix = portalKind + ":";
    const activeSiteId = (isPortalPage && active.startsWith(prefix)) ? active.slice(prefix.length) : "";
    // 承载页对应的数据源 category。
    const portalCategory = portalKind === "ops-sites" ? "ops" : "linked";
```

- [ ] **Step 2: fetchPortalSites 按 category 拉取**

将现有无参 `fetchPortalSites()`：

```javascript
  async function fetchPortalSites() {
    const data = await fetchJSON("/f/datasource/api/linked/sites");
    return (data && Array.isArray(data.sites)) ? data.sites : [];
  }
```

改为接收 category：

```javascript
  async function fetchPortalSites(category) {
    const data = await fetchJSON("/f/datasource/api/linked/sites?category=" + encodeURIComponent(category));
    return (data && Array.isArray(data.sites)) ? data.sites : [];
  }
```

调用处（render 内 `Promise.all`）由 `isPortalPage ? fetchPortalSites() : ...` 改为 `isPortalPage ? fetchPortalSites(portalCategory) : Promise.resolve([])`。

- [ ] **Step 3: 「运维」组新增运维系统入口**

将现有：

```javascript
    // 关联系统入口：静态子项挂在「运维」组末尾，指向 view 页。
    const linkedEntryHTML = itemHTML("linked-sites", "/f/datasource/view", "关联系统");

    const navHTML = groups
      .map((g) => groupHTML(g, g.group === "运维" ? linkedEntryHTML : ""))
      .join("");
```

改为（两个静态入口都挂「运维」组末尾）：

```javascript
    // 关联系统 / 运维系统入口：静态子项挂在「运维」组末尾，各指向对应承载页。
    const linkedEntryHTML = itemHTML("linked-sites", "/f/datasource/view", "关联系统");
    const opsEntryHTML = itemHTML("ops-sites", "/f/datasource/ops-view", "运维系统");
    const portalEntriesHTML = linkedEntryHTML + opsEntryHTML;

    const navHTML = groups
      .map((g) => groupHTML(g, g.group === "运维" ? portalEntriesHTML : ""))
      .join("");
```

> `itemHTML(id, path, title)` 内部用 `id === active` 判定高亮；`active` 为 `linked-sites:<id>` 或 `ops-sites:<id>` 时，静态入口 id（`linked-sites`/`ops-sites`）不带 `:<id>` 后缀，故承载了具体站点时侧栏入口不会高亮——这与现状一致（现状 `linked-sites` 入口在 `linked-sites:5` 时也不高亮），行为不变，无需处理。

- [ ] **Step 4: activeGroup 强制展开对两类承载页都生效**

现有：

```javascript
    const activeGroup = isPortalPage ? "运维" : (groups.find((g) => (g.items || []).some((n) => n.id === active)) || {}).group;
```

此行用 `isPortalPage`（Step 1 已让它对 ops-sites 也为 true），无需再改——两类承载页都会强制展开「运维」组。**确认保留即可，不改。**

- [ ] **Step 5: title 回退逻辑对 ops 站点生效**

现有 title 计算用 `activeSiteId` 在 `portalSites` 里找站点名：

```javascript
    let title = "运管平台";
    if (activeSiteId) {
      const st = portalSites.find((s) => String(s.id) === activeSiteId);
      if (st) title = st.name;
    }
```

`portalSites` 已按 `portalCategory` 拉取（Step 2），故 ops 承载页带 id 时能正确取到运维站点名。**确认保留即可，不改。**

- [ ] **Step 6: 顶栏 TAB 与刷新按钮**

`visibleSites`、`tabsHTML`、`refreshBtnHTML` 全部基于 `isPortalPage` + `portalSites`（已按 category 拉取），Step 1/2 改造后天然对 ops 生效。**确认保留即可，不改。**

- [ ] **Step 7: 手工验证（真浏览器）**

Run: `cd ops-site && go build ./... && ./ops-site serve`（或项目既有 dev 启动方式；确认 `OPS_FEATURES` 含 `datasource`）
逐项验证：
1. 侧栏「运维」组出现「关联系统」与「运维系统」两个入口
2. 点「运维系统」→ 进 `/f/datasource/ops-view`，顶栏 TAB 显示 ops 类站点（若未配置则空态提示「暂无运维系统站点」）
3. 数据源设置页出现第四个 Tab「运维系统」，增删改站点后仅在运维系统承载页可见，不串到关联系统
4. 关联系统入口与承载页行为不变（回归）

> 前端无自动化测试框架，Step 7 为必做的真浏览器验证（对齐 ops-site 前端约定）。如需按铁律走 agent-browser，交由 QA 阶段。

- [ ] **Step 8: 提交**

```bash
cd ops-site && git add internal/shell/server/static/shell-nav.js
git commit -m "feat(ops-site): shell-nav 支持运维系统承载页类型与菜单入口"
```

---

## 最终验收清单

- [ ] `cd ops-site && go build ./...` 通过
- [ ] `cd ops-site && go test ./internal/shell/datasourcestore/ ./internal/feature/datasource/ -v` 全绿
- [ ] 真浏览器：侧栏「运维」组含「关联系统」+「运维系统」两入口
- [ ] 真浏览器：数据源设置页四个 Tab（运营站点/上游站点/关联系统/运维系统）
- [ ] 真浏览器：运维系统站点与关联系统站点数据隔离，互不串扰
- [ ] 真浏览器：关联系统全流程回归无变化（增删改、iframe 承载、反代）
- [ ] http+IP 运维站点反代 + turbopack `_next` 加载正常（`ops-view?id=` Referer 关联生效）

## 任务依赖顺序

```
Task 1（store 迁移+CRUD）
  └→ Task 2（handler + seed/migrate 调用点修复）
       └→ Task 3（反代正则，独立可并行于 4-7）
       └→ Task 4（后端路由）+ Task 5（配置页）+ Task 6（承载页+Tab）合并提交
            └→ Task 7（shell-nav 入口与承载页类型）
```

Task 3 与 Task 4-7 无代码依赖，可在 Task 2 后并行。Task 7 依赖 Task 6 的 `ops-sites` 标识与 ops-view 页面存在才能端到端验证。

## 影响面与回归保护

- **改动现有稳定代码的点**：`ListLinked` 签名变更（连带 seed/migrate/handler 三处调用）、`linkedHandler.List` 从 `List(w,_)` 变 `List(w,r)`、`refererSiteIDRe` 正则、shell-nav 承载页判定。每处都有对应测试或回归验证覆盖。
- **零改动**：反代 `/proxy/{id}/` 路由、`/_next/` 兜底路由、`GetLinked`/`DeleteLinked` 签名、upstream/operate/monitor 全部逻辑。
- **无感迁移**：存量 `ds_linked_sites` 行经 `ADD COLUMN ... DEFAULT 'linked'` 自动归入关联系统。

## Self-Review 结论

- **Spec 覆盖**：设计 §3 数据层→Task 1；§4 API→Task 2；§5.1 第四 Tab→Task 6；§5.2 承载页→Task 6；§5.3 shell-nav→Task 7；§5.4 反代正则→Task 3；§7 测试分散在各 Task 的失败测试步骤。无遗漏。
- **占位符**：无 TBD/TODO；每个代码步骤给出完整代码。
- **类型一致**：`ListLinked(category string)`、`LinkedSite.Category`、`normalizeCategory(string)(string,bool)`、`portalKind`/`portalCategory` 在各 Task 间命名一致。
- **锁行为不锁实现**：Task 7 明确标注「保持行为前提下可调整写法」，Step 4/5/6 标注「确认保留即可」，避免过度锁死 DOM 拼接实现。

