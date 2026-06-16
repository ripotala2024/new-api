# Plan B · ops-site 各 Feature 改造 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 完成 6 个 Feature 的功能改造：portal 改名+可编辑、alert webhook 在线调试、modeltest 模板可编辑、balance CSV/xlsx 导入、benchmark 重写为 Feature；每页改造后套用 Plan A 的 `shell-table.js`。

**Architecture:** modeltest/portal/benchmark 从无库升级为有状态 Feature（实现 `Migrations()` + `serve.go` 注册 NS）；alert 用请求体 webhook 临时 override（不持久化）；balance 加导入三步流程（模板/预览/提交）。遵守铁律：modeltest 模板不含 SK、benchmark relay SK 独立不入 stations.yaml。

**Tech Stack:** Go 1.22+、命名空间 SQLite（`Deps.LocalDB(ns)`）、`xuri/excelize/v2`（xlsx）、vanilla JS + `shell-table.js`。

**Spec:** `docs/superpowers/specs/2026-06-16-ops-site-ux-iteration-design.md` §3。

**前置依赖：** Plan A 已完成（`shell-table.js` 可用）。

**铁律红线（违反 = PR 拒绝）：**
- modeltest 模板表**无 url/sk 列**（铁律8）。
- benchmark 用独立 `OPS_BENCH_SK`，**不入 stations.yaml**，注释标注 relay 例外（铁律7例外）。
- 新增有状态 Feature 的 NS 必须登记到 `cmd/ops-site/serve.go` 的 `featureMigrations()` 与 `integration_test.go` 的 `statefulFeatures`。
- 跨 DB：本地 SQLite DDL 用 `INTEGER PRIMARY KEY AUTOINCREMENT`（沿用 balance 既有模式）。

---

## File Structure

- `internal/feature/portal/` — 改 `Title()`→"关联系统"；新增 `migrations.go`/`store.go`，站点入库，UI 加增删改。
- `internal/feature/alert/handler.go` + `ui/` — Send 支持请求体 `webhook` override；UI 加 webhook 输入框（默认带出 env 值打码）。
- `internal/feature/modeltest/` — 新增 `migrations.go`/`store.go`/`template_handler.go`，模板入库；UI 加模板增删改弹窗 + 中文分类。
- `internal/feature/balance/import.go` + `import_test.go` — 模板下载/预览/提交三端点；UI 加导入入口。
- `internal/feature/benchmark/` — 新建整包（feature.go/store.go/migrations.go/runner.go/handler.go/ui），移植原 `benchmark/` 能力。
- `cmd/ops-site/serve.go` — 注册 `portal.NS`/`modeltest.NS`/`benchmark.NS`；`allFeatures()` 加 benchmark。
- `cmd/ops-site/integration_test.go` — `statefulFeatures` 增 portal/modeltest/benchmark。

---

## Task 1: portal 改名「关联系统」

**Files:**
- Modify: `internal/feature/portal/feature.go:22`
- Test: `internal/feature/portal/feature_title_test.go`（新建）

- [ ] **Step 1: 写失败测试**

```go
package portal

import "testing"

func TestTitleIsAssociatedSystem(t *testing.T) {
	if got := NewFeature().Title(); got != "关联系统" {
		t.Errorf("Title() = %q, want 关联系统", got)
	}
	if got := NewFeature().ID(); got != "portal" {
		t.Errorf("ID() = %q, want portal（路由兼容不可变）", got)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `cd ops-site && go test ./internal/feature/portal/ -run TestTitleIsAssociatedSystem -v`
Expected: FAIL，`Title() = "号池入口"`。

- [ ] **Step 3: 改 feature.go**

`internal/feature/portal/feature.go:22` 改为：

```go
func (f *Feature) Title() string { return "关联系统" }
```

- [ ] **Step 4: 运行确认通过 + 提交**

Run: `cd ops-site && go test ./internal/feature/portal/ -v`
Expected: PASS。

```bash
git add ops-site/internal/feature/portal/feature.go ops-site/internal/feature/portal/feature_title_test.go
git commit -m "feat(ops-site/portal): 号池入口 改名 关联系统（ID 保持 portal）"
```

---

## Task 2: portal 站点入库（升级有状态）

**Files:**
- Create: `internal/feature/portal/migrations.go`
- Create: `internal/feature/portal/store.go`
- Test: `internal/feature/portal/store_test.go`

- [ ] **Step 1: 写 migrations.go**

```go
package portal

// NS 是 portal 的本地 SQLite 命名空间（data/portal.db）。
const NS = "portal"

// Migrations 返回 portal 站点表 DDL（幂等）。
func Migrations() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS portal_site (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			name       TEXT    NOT NULL,
			url        TEXT    NOT NULL,
			icon       TEXT,
			sort       INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL
		)`,
	}
}
```

- [ ] **Step 2: 写失败测试 store_test.go**

```go
package portal

import (
	"context"
	"database/sql"
	"testing"

	_ "github.com/glebarez/go-sqlite"
)

func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range Migrations() {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestStoreCRUD(t *testing.T) {
	db := newTestDB(t)
	s := NewStore(db)
	ctx := context.Background()

	id, err := s.Create(ctx, SiteRow{Name: "主站A", URL: "https://a.example", Icon: "A", Sort: 1})
	if err != nil || id == 0 {
		t.Fatalf("Create err=%v id=%d", err, id)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "主站A" {
		t.Fatalf("List err=%v list=%+v", err, list)
	}
	if err := s.Update(ctx, SiteRow{ID: id, Name: "主站A2", URL: "https://a2.example", Sort: 2}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	list, _ = s.List(ctx)
	if len(list) != 0 {
		t.Fatalf("after delete list=%+v", list)
	}
}
```

注：driver `github.com/glebarez/go-sqlite`（注册名 `"sqlite"`），与 localstore 一致。

- [ ] **Step 3: 运行确认失败**

Run: `cd ops-site && go test ./internal/feature/portal/ -run TestStoreCRUD -v`
Expected: FAIL，`undefined: NewStore / SiteRow`。

- [ ] **Step 4: 写 store.go**

```go
package portal

import (
	"context"
	"database/sql"
	"time"
)

// SiteRow 是入库的站点行（含 id/sort，区别于 yaml 的 Site）。
type SiteRow struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Icon      string `json:"icon"`
	Sort      int    `json:"sort"`
	CreatedAt int64  `json:"created_at"`
}

// Store 封装 portal_site 表读写。
type Store struct{ db *sql.DB }

// NewStore 构造 Store。
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func (s *Store) Create(ctx context.Context, r SiteRow) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO portal_site(name, url, icon, sort, created_at) VALUES(?,?,?,?,?)`,
		r.Name, r.URL, r.Icon, r.Sort, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) List(ctx context.Context) ([]SiteRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, url, COALESCE(icon,''), sort, created_at FROM portal_site ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteRow{}
	for rows.Next() {
		var r SiteRow
		if err := rows.Scan(&r.ID, &r.Name, &r.URL, &r.Icon, &r.Sort, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) Update(ctx context.Context, r SiteRow) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE portal_site SET name=?, url=?, icon=?, sort=? WHERE id=?`,
		r.Name, r.URL, r.Icon, r.Sort, r.ID)
	return err
}

func (s *Store) Delete(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM portal_site WHERE id=?`, id)
	return err
}

// SeedFromYAML 在表为空时把 yaml 站点导入一次（幂等：非空则跳过）。
func (s *Store) SeedFromYAML(ctx context.Context, sites []Site) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM portal_site`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	for i, st := range sites {
		if _, err := s.Create(ctx, SiteRow{Name: st.Name, URL: st.URL, Sort: i}); err != nil {
			return err
		}
	}
	return nil
}
```

- [ ] **Step 5: 运行确认通过 + 提交**

Run: `cd ops-site && go test ./internal/feature/portal/ -v`
Expected: PASS。

```bash
git add ops-site/internal/feature/portal/migrations.go ops-site/internal/feature/portal/store.go ops-site/internal/feature/portal/store_test.go
git commit -m "feat(ops-site/portal): 站点入库 store + 表 DDL + yaml seed"
```

## Task 3: portal 接线 Migrations + CRUD 路由 + serve.go 注册

**Files:**
- Modify: `internal/feature/portal/feature.go`
- Modify: `internal/feature/portal/handler.go`
- Modify: `cmd/ops-site/serve.go`（`featureMigrations()` 加 `portal.NS`）
- Modify: `cmd/ops-site/integration_test.go`（`statefulFeatures` 加 portal）

- [ ] **Step 1: 改 feature.go Mount + Migrations**

```go
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	// yaml 作为首次 seed 来源。
	path := os.Getenv("OPS_PORTAL_CONFIG")
	if path == "" {
		path = filepath.Join(".", "portal.yaml")
	}
	seed, err := loadPortalConfig(path)
	if err != nil && deps.Logger != nil {
		deps.Logger.Warn("portal config load failed", "err", err)
	}
	db := deps.LocalDB(NS)
	f.h = newHandler(db)
	if db != nil {
		_ = f.h.store.SeedFromYAML(context.Background(), seed)
	}

	r.Handle(http.MethodGet, "/api/sites", f.h.List)
	r.Handle(http.MethodPost, "/api/sites", f.h.Create)
	r.Handle(http.MethodPut, "/api/sites", f.h.Update)
	r.Handle(http.MethodDelete, "/api/sites", f.h.Delete)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

func (f *Feature) Jobs() []jobs.Job     { return nil }
func (f *Feature) Migrations() []string { return Migrations() }
```

feature.go import 增 `"context"`（`os`/`filepath` 已有）。删除旧 `sites []Site` 字段与 `sitesHandler`（移到 handler.go）。

- [ ] **Step 2: 改 handler.go 为基于 store 的 CRUD**

```go
package portal

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
)

type handler struct{ store *Store }

func newHandler(db *sql.DB) *handler {
	if db == nil {
		return &handler{}
	}
	return &handler{store: NewStore(db)}
}

func (h *handler) List(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeJSON(w, map[string]any{"sites": []SiteRow{}})
		return
	}
	list, err := h.store.List(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"sites": list})
}

func (h *handler) Create(w http.ResponseWriter, r *http.Request) {
	var row SiteRow
	if err := json.NewDecoder(r.Body).Decode(&row); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	id, err := h.store.Create(r.Context(), row)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"id": id})
}

func (h *handler) Update(w http.ResponseWriter, r *http.Request) {
	var row SiteRow
	if err := json.NewDecoder(r.Body).Decode(&row); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if err := h.store.Update(r.Context(), row); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (h *handler) Delete(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err := h.store.Delete(r.Context(), id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

var _ = context.Background
```

更新/删除旧 `handler_test.go` 中针对老 `sitesHandler` 的断言（改为打 `List` 返回 `{sites:[]}` 结构）。

- [ ] **Step 3: serve.go 注册 NS**

`cmd/ops-site/serve.go` 的 `featureMigrations()` 加一行：

```go
		portal.NS: portal.Migrations(),
```

（`portal` 包已在 serve.go import）。

- [ ] **Step 4: integration_test.go 加 portal**

`cmd/ops-site/integration_test.go` 的 `statefulFeatures` 切片加：

```go
	{NS: "portal", Table: "portal_site"},
```

（字段名以该文件实际结构体为准。）

- [ ] **Step 5: 跑测试 + 提交**

Run: `cd ops-site && go test ./internal/feature/portal/ ./cmd/ops-site/ -v`
Expected: 全 PASS。

```bash
git add ops-site/internal/feature/portal/ ops-site/cmd/ops-site/serve.go ops-site/cmd/ops-site/integration_test.go
git commit -m "feat(ops-site/portal): 站点 CRUD 路由 + NS 注册 + seed 接线"
```

## Task 4: portal UI 增删改 + shell-table

**Files:**
- Modify: `internal/feature/portal/ui/index.html`

- [ ] **Step 1: 重写 index.html 用 shell-table.js + 编辑弹窗**

页面结构：filter-bar 放「新增站点」按钮；`#mount` 用 `OpsTable.render` 列出站点（列：名称/URL/图标/排序/操作）；操作列含「编辑」「删除」按钮；编辑走一个简单 prompt 或内联弹窗 `<dialog>`。引入两脚本：

```html
<script src="/static/shell-nav.js"></script>
<script src="/static/shell-table.js"></script>
```

核心 JS（列定义 + CRUD fetch）：

```js
window.OPS_ACTIVE = "portal";
const esc = OpsTable.esc;
async function load() {
  const r = await fetch('/f/portal/api/sites');
  const { sites } = await r.json();
  OpsTable.render('#mount', {
    title: '关联系统站点', empty: '暂无站点，点右上「新增站点」',
    columns: [
      { key: 'name', title: '名称' },
      { key: 'url', title: 'URL', render: (v) => `<a href="${esc(v)}" target="_blank" rel="noopener">${esc(v)}</a>` },
      { key: 'icon', title: '图标' },
      { key: 'sort', title: '排序' },
      { key: 'id', title: '操作', render: (id, row) =>
        `<button class="ops-btn ops-btn-sm" onclick='edit(${JSON.stringify(row)})'>编辑</button>` +
        `<button class="ops-btn-danger ops-btn-sm" onclick="del(${id})">删除</button>` },
    ],
    rows: sites,
  });
}
async function save(row) {
  const method = row.id ? 'PUT' : 'POST';
  await fetch('/f/portal/api/sites', { method, headers: {'Content-Type':'application/json'}, body: JSON.stringify(row) });
  load();
}
function edit(row) {
  const name = prompt('名称', row.name || ''); if (name === null) return;
  const url = prompt('URL', row.url || ''); if (url === null) return;
  const icon = prompt('图标(可空)', row.icon || '') || '';
  const sort = parseInt(prompt('排序', row.sort || 0) || '0', 10);
  save({ id: row.id || 0, name, url, icon, sort });
}
async function del(id) {
  if (!confirm('确认删除？')) return;
  await fetch('/f/portal/api/sites?id=' + id, { method: 'DELETE' });
  load();
}
document.querySelector('#add').onclick = () => edit({});
load();
```

（用 `prompt` 是最小实现；若 mockup 有弹窗设计则按 mockup 做 `<dialog>`，Plan C 纠偏阶段对齐。）

- [ ] **Step 2: 起 dev 验证 + 提交**

Run: agent-browser 打开 `/f/portal/`，新增/编辑/删除一个站点，刷新后持久。

```bash
git add ops-site/internal/feature/portal/ui/index.html
git commit -m "feat(ops-site/portal): UI 站点增删改 + shell-table 渲染"
```

---

## Task 5: alert 钉钉 webhook 在线调试

**Files:**
- Modify: `internal/feature/alert/handler.go`
- Modify: `internal/feature/alert/feature.go`（Mount 传 env 默认 webhook 给 UI）
- Modify: `internal/feature/alert/ui/index.html`
- Test: `internal/feature/alert/handler_test.go`

设计要点（spec §3.4）：env 默认 + 请求体 override，**override 不持久化**。

- [ ] **Step 1: 读现有 handler.go 与 notify.Webhook**

先 Read `internal/feature/alert/handler.go` 与 `internal/shell/notify/notify.go`。现有 `Send` 用注入的 `deps.Notify`（固定 env webhook）。需新增「用请求体 webhook 临时发」的路径。

- [ ] **Step 2: 写失败测试（override 不污染默认 Notify）**

```go
// TestSendWithOverrideWebhookDoesNotPersist 验证请求体 webhook 仅本次生效。
func TestSendWithOverrideWebhookDoesNotPersist(t *testing.T) {
	var gotURL string
	// fakeNotifyFactory: 给定 url 返回一个记录 url 的 sender。
	h := NewHandler(notify.Noop{})
	h.senderFor = func(url string) notify.DingTalk {
		gotURL = url
		return notify.Noop{}
	}
	body := `{"webhook":"https://oapi.dingtalk.com/robot/send?access_token=TEST","text":"hi"}`
	req := httptest.NewRequest(http.MethodPost, "/f/alert/api/send", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.Send(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d", rec.Code)
	}
	if gotURL != "https://oapi.dingtalk.com/robot/send?access_token=TEST" {
		t.Errorf("override webhook 未生效, gotURL=%q", gotURL)
	}
	// 默认 Notify 仍是注入的 Noop，未被 override 替换（h.def 不变）。
}
```

- [ ] **Step 3: 改 handler.go**

`Handler` 增字段 `def notify.DingTalk`（注入默认）+ `senderFor func(url string) notify.DingTalk`（按 url 造临时 sender，默认实现用 `notify.NewWebhook`）。`Send` 解析请求体：有 `webhook` 字段则 `senderFor(webhook).Send(...)`，否则 `def.Send(...)`。**不写任何持久化**。

```go
type Handler struct {
	def       notify.DingTalk
	senderFor func(url string) notify.DingTalk
}

func NewHandler(def notify.DingTalk) *Handler {
	return &Handler{
		def: def,
		senderFor: func(url string) notify.DingTalk {
			return notify.NewWebhook(url, &http.Client{Timeout: 10 * time.Second})
		},
	}
}
```

`Send` 内：

```go
	var req struct {
		Webhook string `json:"webhook"`
		Text    string `json:"text"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	sender := h.def
	if strings.TrimSpace(req.Webhook) != "" {
		sender = h.senderFor(req.Webhook)
	}
	if err := sender.Send(r.Context(), req.Text); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
```

- [ ] **Step 4: feature.go 暴露 env 默认 webhook（打码）给 UI**

新增 `GET /api/webhook-hint` 返回 env webhook 的打码串（如 `https://oapi.dingtalk.com/robot/send?access_token=****1234`），UI 默认带出。打码函数：保留协议+host，token 仅留尾 4 位。env 值从 `os.Getenv("OPS_DINGTALK_WEBHOOK")` 读。

- [ ] **Step 5: UI 加 webhook 输入框**

`ui/index.html` filter-bar 加 `<input id="webhook" placeholder="钉钉 webhook（留空用默认）">`，页面加载 `GET /api/webhook-hint` 填入 placeholder；发送时把 `webhook` 值随 body 发。

- [ ] **Step 6: 测试 + 提交**

Run: `cd ops-site && go test ./internal/feature/alert/ -v`
Expected: PASS。

```bash
git add ops-site/internal/feature/alert/
git commit -m "feat(ops-site/alert): 钉钉 webhook 在线调试（env 默认+临时 override 不持久化）"
```

## Task 6: modeltest 模板入库（铁律8：无 url/sk 列）

**Files:**
- Create: `internal/feature/modeltest/migrations.go`
- Create: `internal/feature/modeltest/template_store.go`
- Test: `internal/feature/modeltest/template_store_test.go`

- [ ] **Step 1: 写 migrations.go**

```go
package modeltest

// NS 是 modeltest 模板的本地 SQLite 命名空间（data/modeltest.db）。
// 铁律8：本表只存模板体，绝无 url/sk/token 任何凭证列。
const NS = "modeltest"

// Migrations 返回模板表 DDL（幂等）。无任何凭证列。
func Migrations() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS modeltest_template (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			name       TEXT    NOT NULL,
			category   TEXT    NOT NULL DEFAULT '',
			prompt     TEXT    NOT NULL DEFAULT '',
			params     TEXT    NOT NULL DEFAULT '',
			expect     TEXT    NOT NULL DEFAULT '',
			sort       INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL
		)`,
	}
}
```

- [ ] **Step 2: 写失败测试 template_store_test.go**

```go
package modeltest

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	_ "github.com/glebarez/go-sqlite"
)

func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, _ := sql.Open("sqlite", ":memory:")
	for _, ddl := range Migrations() {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestTemplateStoreCRUD(t *testing.T) {
	db := newTestDB(t)
	s := NewTemplateStore(db)
	ctx := context.Background()
	id, err := s.Create(ctx, Template{Name: "对话基础", Category: "对话", Prompt: "你好", Sort: 1})
	if err != nil || id == 0 {
		t.Fatalf("Create err=%v id=%d", err, id)
	}
	list, _ := s.List(ctx)
	if len(list) != 1 || list[0].Category != "对话" {
		t.Fatalf("List=%+v", list)
	}
}

// TestSchemaHasNoCredentialColumns 铁律8守卫：表里绝不能有 url/sk/token 列。
func TestSchemaHasNoCredentialColumns(t *testing.T) {
	for _, ddl := range Migrations() {
		low := strings.ToLower(ddl)
		for _, bad := range []string{" sk ", " url ", "token", "secret", "api_key"} {
			if strings.Contains(low, bad) {
				t.Errorf("modeltest 模板表含疑似凭证列 %q（违反铁律8）", bad)
			}
		}
	}
}
```

- [ ] **Step 3: 运行确认失败**

Run: `cd ops-site && go test ./internal/feature/modeltest/ -run 'TestTemplateStoreCRUD|TestSchemaHasNoCredentialColumns' -v`
Expected: `TestTemplateStoreCRUD` FAIL（`undefined: NewTemplateStore/Template`）；`TestSchemaHasNoCredentialColumns` PASS。

- [ ] **Step 4: 写 template_store.go**

```go
package modeltest

import (
	"context"
	"database/sql"
	"time"
)

// Template 是可编辑测试模板（不含任何凭证）。
type Template struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Category  string `json:"category"`
	Prompt    string `json:"prompt"`
	Params    string `json:"params"`
	Expect    string `json:"expect"`
	Sort      int    `json:"sort"`
	CreatedAt int64  `json:"created_at"`
}

type TemplateStore struct{ db *sql.DB }

func NewTemplateStore(db *sql.DB) *TemplateStore { return &TemplateStore{db: db} }

func (s *TemplateStore) Create(ctx context.Context, t Template) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO modeltest_template(name, category, prompt, params, expect, sort, created_at)
		 VALUES(?,?,?,?,?,?,?)`,
		t.Name, t.Category, t.Prompt, t.Params, t.Expect, t.Sort, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *TemplateStore) List(ctx context.Context) ([]Template, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, category, prompt, params, expect, sort, created_at
		 FROM modeltest_template ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Template{}
	for rows.Next() {
		var t Template
		if err := rows.Scan(&t.ID, &t.Name, &t.Category, &t.Prompt, &t.Params, &t.Expect, &t.Sort, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *TemplateStore) Update(ctx context.Context, t Template) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE modeltest_template SET name=?, category=?, prompt=?, params=?, expect=?, sort=? WHERE id=?`,
		t.Name, t.Category, t.Prompt, t.Params, t.Expect, t.Sort, t.ID)
	return err
}

func (s *TemplateStore) Delete(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM modeltest_template WHERE id=?`, id)
	return err
}
```

- [ ] **Step 5: 运行确认通过 + 提交**

Run: `cd ops-site && go test ./internal/feature/modeltest/ -v`
Expected: 全 PASS。

```bash
git add ops-site/internal/feature/modeltest/migrations.go ops-site/internal/feature/modeltest/template_store.go ops-site/internal/feature/modeltest/template_store_test.go
git commit -m "feat(ops-site/modeltest): 模板入库 store（铁律8 守卫：无凭证列）"
```

## Task 7: modeltest 模板路由 + NS 注册 + UI

**Files:**
- Modify: `internal/feature/modeltest/feature.go`、`handler.go`
- Modify: `internal/feature/modeltest/ui/index.html`
- Modify: `cmd/ops-site/serve.go`、`integration_test.go`

铁律8守卫：`Run` handler 仍不接 store、不落 url/sk；新增模板 CRUD 走独立 handler 持 store。

- [ ] **Step 1: feature.go 接线**

```go
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	f.h = New(deps.Logger) // Run/Catalog/Prompts 仍零持久化
	db := deps.LocalDB(NS)
	f.t = newTemplateHandler(db) // 仅模板 CRUD 持有 store

	r.Handle(http.MethodGet, "/api/catalog", f.h.Catalog)
	r.Handle(http.MethodGet, "/api/prompts", f.h.Prompts)
	r.Handle(http.MethodPost, "/api/run", f.h.Run)
	r.Handle(http.MethodGet, "/api/templates", f.t.List)
	r.Handle(http.MethodPost, "/api/templates", f.t.Create)
	r.Handle(http.MethodPut, "/api/templates", f.t.Update)
	r.Handle(http.MethodDelete, "/api/templates", f.t.Delete)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

func (f *Feature) Migrations() []string { return Migrations() }
```

`Feature` struct 加字段 `t *templateHandler`。

- [ ] **Step 2: 写 template_handler.go**

CRUD handler，结构同 portal 的 handler（List 返回 `{templates:[]}`，Create/Update 解析 `Template` JSON，Delete 用 `?id=`）。db 为 nil 时 List 返回空、写操作返回 503。复用 modeltest 包已有的 `writeJSON(w, code, v)` 签名（注意 modeltest 的 writeJSON 是三参，与 portal 不同）。

- [ ] **Step 3: serve.go + integration_test.go 注册**

`featureMigrations()` 加 `modeltest.NS: modeltest.Migrations()`；`statefulFeatures` 加 `{NS:"modeltest", Table:"modeltest_template"}`。

- [ ] **Step 4: UI 加模板管理弹窗 + 中文分类**

`ui/index.html` 加「测试模板」区：用 `OpsTable.render` 列出模板（列：名称/分类(中文)/提示词摘要/操作）；「新增模板」按钮 + 编辑弹窗（字段 name/category/prompt/params/expect/sort，category 为自由中文输入）。选某模板「用此模板」→ 把 prompt/params 填入测试表单。引入 `shell-table.js`。

- [ ] **Step 5: 测试 + 提交**

Run: `cd ops-site && go test ./internal/feature/modeltest/ ./cmd/ops-site/ -v`
Expected: 全 PASS（含 `TestSchemaHasNoCredentialColumns`、`persistence_test.go` 仍守 Run 零持久化）。

```bash
git add ops-site/internal/feature/modeltest/ ops-site/cmd/ops-site/serve.go ops-site/cmd/ops-site/integration_test.go
git commit -m "feat(ops-site/modeltest): 模板 CRUD 路由 + NS 注册 + UI 模板管理（中文分类）"
```

---

## Task 8: balance CSV/xlsx 导入（上传→预览→确认）

**Files:**
- Create: `internal/feature/balance/import.go`
- Test: `internal/feature/balance/import_test.go`
- Modify: `internal/feature/balance/feature.go`（挂三端点）
- Modify: `internal/feature/balance/ui/index.html`（导入入口）
- Modify: `go.mod`（加 `github.com/xuri/excelize/v2`）

模板列对齐 `balance_target`：`name / base_url / sk / threshold / enabled`，唯一键 `name`。

- [ ] **Step 1: 加 excelize 依赖**

Run: `cd ops-site && go get github.com/xuri/excelize/v2@latest`
（China mirror：`GOPROXY=https://goproxy.cn,direct`。）

- [ ] **Step 2: 写失败测试 import_test.go**

```go
package balance

import (
	"strings"
	"testing"
)

func TestParseCSVRows(t *testing.T) {
	csv := "name,base_url,sk,threshold,enabled\n" +
		"主站A,https://a.example,sk-aaa,10,1\n" +
		"主站B,https://b.example,sk-bbb,5,0\n"
	rows, errs := parseImportCSV(strings.NewReader(csv))
	if len(errs) != 0 {
		t.Fatalf("errs=%v", errs)
	}
	if len(rows) != 2 || rows[0].Name != "主站A" || rows[0].Threshold != 10 || !rows[0].Enabled {
		t.Fatalf("rows=%+v", rows)
	}
	if rows[1].Enabled {
		t.Errorf("主站B enabled 应为 false")
	}
}

func TestParseCSVMissingColumn(t *testing.T) {
	csv := "name,base_url\n主站A,https://a.example\n"
	_, errs := parseImportCSV(strings.NewReader(csv))
	if len(errs) == 0 {
		t.Error("缺列应报错")
	}
}

// TestDiffPreview 验证预览能区分新增/更新。
func TestDiffPreview(t *testing.T) {
	existing := map[string]bool{"主站A": true}
	rows := []ImportRow{{Name: "主站A"}, {Name: "主站C"}}
	pre := diffPreview(rows, existing)
	if pre.Update != 1 || pre.Insert != 1 {
		t.Errorf("preview=%+v, want update=1 insert=1", pre)
	}
}
```

- [ ] **Step 3: 运行确认失败**

Run: `cd ops-site && go test ./internal/feature/balance/ -run 'TestParseCSV|TestDiffPreview' -v`
Expected: FAIL，`undefined: parseImportCSV / ImportRow / diffPreview`。

- [ ] **Step 4: 写 import.go**

```go
package balance

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ImportRow 是导入的一行（对齐 balance_target 列）。
type ImportRow struct {
	Name      string  `json:"name"`
	BaseURL   string  `json:"base_url"`
	SK        string  `json:"sk"`
	Threshold float64 `json:"threshold"`
	Enabled   bool    `json:"enabled"`
}

// Preview 是导入预览统计。
type Preview struct {
	Insert int      `json:"insert"`
	Update int      `json:"update"`
	Errors []string `json:"errors"`
}

var importHeader = []string{"name", "base_url", "sk", "threshold", "enabled"}

// parseImportCSV 解析 CSV，校验表头与每行；返回行 + 错误清单。
func parseImportCSV(r io.Reader) ([]ImportRow, []string) {
	cr := csv.NewReader(r)
	records, err := cr.ReadAll()
	if err != nil {
		return nil, []string{"CSV 解析失败: " + err.Error()}
	}
	if len(records) == 0 {
		return nil, []string{"空文件"}
	}
	if !headerMatches(records[0]) {
		return nil, []string{fmt.Sprintf("表头必须为: %s", strings.Join(importHeader, ","))}
	}
	return parseRecords(records[1:])
}

func headerMatches(h []string) bool {
	if len(h) < len(importHeader) {
		return false
	}
	for i, want := range importHeader {
		if strings.TrimSpace(strings.ToLower(h[i])) != want {
			return false
		}
	}
	return true
}

func parseRecords(recs [][]string) ([]ImportRow, []string) {
	var rows []ImportRow
	var errs []string
	for i, rec := range recs {
		if len(rec) < 5 {
			errs = append(errs, fmt.Sprintf("第 %d 行列数不足", i+2))
			continue
		}
		th, _ := strconv.ParseFloat(strings.TrimSpace(rec[3]), 64)
		en := strings.TrimSpace(rec[4]) == "1" || strings.EqualFold(strings.TrimSpace(rec[4]), "true")
		name := strings.TrimSpace(rec[0])
		if name == "" {
			errs = append(errs, fmt.Sprintf("第 %d 行 name 为空", i+2))
			continue
		}
		rows = append(rows, ImportRow{
			Name: name, BaseURL: strings.TrimSpace(rec[1]),
			SK: strings.TrimSpace(rec[2]), Threshold: th, Enabled: en,
		})
	}
	return rows, errs
}

// diffPreview 按已存在 name 集合统计新增/更新。
func diffPreview(rows []ImportRow, existing map[string]bool) Preview {
	var p Preview
	for _, r := range rows {
		if existing[r.Name] {
			p.Update++
		} else {
			p.Insert++
		}
	}
	return p
}
```

- [ ] **Step 5: 运行确认通过**

Run: `cd ops-site && go test ./internal/feature/balance/ -run 'TestParseCSV|TestDiffPreview' -v`
Expected: PASS。

- [ ] **Step 6: 加 xlsx 解析 + 三端点接线**

import.go 加 `parseImportXLSX(r io.Reader)`（用 `excelize.OpenReader`，读首 sheet，同样校验表头复用 `headerMatches`/`parseRecords`）。feature.go Mount 加：

```go
	r.Handle(http.MethodGet, "/api/import/template", f.h.ImportTemplate)  // ?fmt=csv|xlsx 下载空模板
	r.Handle(http.MethodPost, "/api/import/preview", f.h.ImportPreview)   // multipart 上传 → Preview
	r.Handle(http.MethodPost, "/api/import/commit", f.h.ImportCommit)     // 确认 → upsert
```

handler 侧：preview 解析上传文件 → `diffPreview`（existing 来自 `store.ListAllTargets`）→ 返回 `Preview` + 解析行（**SK 打码回显**：`maskSK` 保留尾 4 位）；commit 按 `name` upsert（存在则 `UpdateTarget` 否则 `CreateTarget`）。upsert 需 store 加 `GetTargetByName` 或在 commit 内先 List 建 name→id 映射。

- [ ] **Step 7: UI 导入入口**

`ui/index.html` 加「导入」按钮 → 弹窗：下载模板链接（csv/xlsx）+ 文件选择 + 上传预览（显示 insert/update/errors，SK 列打码）+ 确认导入按钮。

- [ ] **Step 8: 测试 + 提交**

Run: `cd ops-site && go test ./internal/feature/balance/ -v`
Expected: 全 PASS。

```bash
git add ops-site/internal/feature/balance/ ops-site/go.mod ops-site/go.sum
git commit -m "feat(ops-site/balance): CSV/xlsx 导入（模板下载→预览→确认 upsert，SK 打码回显）"
```

## Task 9: benchmark 重写为 ops-site Feature

**Files:**
- Create: `internal/feature/benchmark/`（feature.go / migrations.go / runner.go / handler.go / ui/index.html）
- Copy/移植: 原 `benchmark/internal/{client,worker,prompts,metrics,recorder,store}` → `internal/feature/benchmark/internal/`
- Modify: `cmd/ops-site/serve.go`（`allFeatures()` 加 benchmark、`featureMigrations()` 加 benchmark.NS）
- Modify: `cmd/ops-site/integration_test.go`（statefulFeatures 加 benchmark）
- Modify: `.env.example`（加 `OPS_BENCH_SK`）

benchmark 原是独立 module（`benchmark/`），有完整 worker/scheduler/store/server/UI。移植策略：业务内核（worker/prompts/metrics/client）几乎原样搬入 ops-site 包；server.go 的路由改成 Feature.Mount；config 从独立 .env 改为读 ops-site 的 `OPS_BENCH_SK`。

**铁律7例外：** benchmark 用独立 `OPS_BENCH_SK`，绝不入 stations.yaml，feature.go 顶部注释明确标注 relay 权限例外。

- [ ] **Step 1: 移植业务内核包**

把原 `benchmark/internal/{client,worker,prompts,metrics,recorder,store}` 整体复制到 `ops-site/internal/feature/benchmark/internal/`，逐文件改 import path 前缀：
`<old benchmark module>/internal/...` → `github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/...`

先确认原 module 名：`head -1 benchmark/go.mod`。

Run（移植后编译验证）：`cd ops-site && go build ./internal/feature/benchmark/internal/...`
Expected: 编译通过（仅内核包，不含 Feature 包装）。

- [ ] **Step 2: 写 migrations.go**

benchmark store 原 schema 有 `runs` + `requests` 两表（见原 `internal/store/store.go:11,18`）。改为 ops-site NS 模式：

```go
package benchmark

// NS 是 benchmark 本地 SQLite 命名空间（data/benchmark.db）。
const NS = "benchmark"

// Migrations 返回 benchmark 两表 DDL（移植自原 benchmark store schema）。
func Migrations() []string {
	return []string{
		// 与原 benchmark/internal/store/store.go 的 runs / requests 建表语句保持一致，
		// 去掉原 schemaSQL 里的 PRAGMA（由 localstore 统一管理 WAL）。
		`CREATE TABLE IF NOT EXISTS bench_runs ( ... )`,    // 照搬原 runs 列
		`CREATE TABLE IF NOT EXISTS bench_requests ( ... )`, // 照搬原 requests 列
	}
}
```

实施时打开原 `benchmark/internal/store/store.go` 第 11/18 行的建表语句，原样填入（表名加 `bench_` 前缀避免歧义，store 查询同步改名）。

- [ ] **Step 3: 写 feature.go（Feature 包装 + relay 例外注释）**

```go
// Package benchmark 是 ops-site 的 token 压测 Feature（移植自独立 benchmark 工具）。
//
// 铁律7例外：本 Feature 是 ops-site 中唯一依赖 relay 真实调用权限的功能。
// 它使用独立的 OPS_BENCH_SK（绝不入 stations.yaml，不复用 station SK），仅用于压测。
// 其余任何 Feature 严禁依赖 relay 权限。
package benchmark

import (
	"net/http"
	"os"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

type Feature struct {
	h *Handler
}

func NewFeature() *Feature { return &Feature{} }

func (f *Feature) ID() string    { return "benchmark" }
func (f *Feature) Title() string { return "性能压测" }

func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	sk := os.Getenv("OPS_BENCH_SK") // relay 例外 SK
	db := deps.LocalDB(NS)
	f.h = newHandler(db, sk, deps.Logger)
	// 路由对齐原 benchmark server（去掉独立 /api 前缀，挂到 feature 前缀下）。
	r.Handle(http.MethodGet, "/api/config", f.h.GetConfig)
	r.Handle(http.MethodGet, "/api/groups", f.h.Groups)
	r.Handle(http.MethodPost, "/api/groups/start", f.h.StartGroup)
	r.Handle(http.MethodPost, "/api/groups/stop", f.h.StopGroup)
	r.Handle(http.MethodPost, "/api/groups/start-all", f.h.StartAll)
	r.Handle(http.MethodPost, "/api/groups/stop-all", f.h.StopAll)
	r.Handle(http.MethodGet, "/api/metrics", f.h.Metrics)
	r.Handle(http.MethodGet, "/api/timeseries", f.h.Timeseries)
	r.Handle(http.MethodGet, "/api/recent", f.h.Recent)
	r.Handle(http.MethodGet, "/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})
}

// Jobs 返回按天清理旧压测数据的周期任务（interval-only，移植自原 prune 逻辑）。
func (f *Feature) Jobs() []jobs.Job     { return f.h.Jobs() }
func (f *Feature) Migrations() []string { return Migrations() }
```

- [ ] **Step 4: 写 handler.go + runner.go**

handler.go 把原 `benchmark/internal/server/server.go` 的各 handler 方法搬过来，构造函数改为 `newHandler(db, sk, logger)`（原从独立 config 取 SK，改为传入的 `OPS_BENCH_SK`）。runner.go 封装原 worker/scheduler 的启停。周期清理用 `jobs.Job`（interval-only），不自起 ticker（铁律3）。

- [ ] **Step 5: 移植 UI**

原 `benchmark/internal/server/ui.go` 的内嵌单页 HTML 搬入 `internal/feature/benchmark/ui/index.html`，套 ops-site 外壳（加 `shell-nav.js` + `window.OPS_ACTIVE="benchmark"`，表格用 `shell-table.js`，配色对齐 shell.css）。

- [ ] **Step 6: serve.go + integration_test.go + .env.example 接线**

```go
// allFeatures() 加：
		benchmark.NewFeature(),
// featureMigrations() 加：
		benchmark.NS: benchmark.Migrations(),
```

integration_test.go statefulFeatures 加 `{NS:"benchmark", Table:"bench_runs"}`；`.env.example` 加：

```env
OPS_BENCH_SK=<benchmark 专用 relay SK，relay 权限例外，绝不入 stations.yaml>
```

- [ ] **Step 7: 编译 + 测试 + 移植测试**

Run: `cd ops-site && go build ./... && go test ./internal/feature/benchmark/... ./cmd/ops-site/ -v`
Expected: 编译通过、测试 PASS（移植原 benchmark 的关键单测）。

- [ ] **Step 8: 提交**

```bash
git add ops-site/internal/feature/benchmark/ ops-site/cmd/ops-site/ ops-site/.env.example
git commit -m "feat(ops-site/benchmark): 移植 benchmark 为 ops-site Feature（relay SK 例外，NS 注册）"
```

注：原 `benchmark/` 目录的删除在 Plan C 末进行（确认集成无回归后再删）。

---

## Plan B 自检结果

- **Spec 覆盖**：②modeltest 模板（Task 6+7）、③portal 改名+编辑（Task 1+2+3+4）、④balance 导入（Task 8）、⑤alert webhook（Task 5）、⑥benchmark（Task 9）。⑦表格统一在各 Task 的 UI 步骤用 `shell-table.js`。⑧sqltpl 属 Plan C。
- **类型一致性**：各 store 方法签名（Create/List/Update/Delete）跨 portal/modeltest 一致；`ImportRow`/`Preview`/`diffPreview` 在 import.go 内自洽；benchmark handler 方法名与 feature.go 路由一致。
- **NS 注册三处同步**：每个新有状态 Feature（portal/modeltest/benchmark）都在 `featureMigrations()` + `statefulFeatures` 登记——Task 3/7/9 均含此步。
- **铁律守卫**：modeltest 有 `TestSchemaHasNoCredentialColumns`；benchmark 有 relay 例外注释 + 独立 SK。
- **无占位符**：benchmark 的 DDL/handler 标注"照搬原文件第 N 行"，因属移植非新写，实施时需打开原文件填入——这是移植任务的固有形态，已给出准确源锚点。

## Plan B 完成判据

- `go build ./... && go test ./... -v` 全 PASS。
- 5 个 Feature 页 dev 验证功能可用。
- portal/modeltest/benchmark 三个 NS 在 data/ 下生成对应 .db。
- 原 benchmark/ 暂保留（Plan C 删）。

