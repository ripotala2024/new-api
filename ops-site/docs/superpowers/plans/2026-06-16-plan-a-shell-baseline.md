# Plan A · ops-site 外壳基线 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 ops-site 外壳建立菜单分组、退出按钮、共享表格组件三项基线，作为后续所有 Feature 页对齐的根。

**Architecture:** 不改 `shell.Feature` 接口签名。分组归属放外壳侧映射表；`/api/nav` 升级为分组数组；`shell-nav.js` 渲染分组标题 + 退出按钮；新增 `shell-table.js` 共享表格组件以 channel 页为视觉基线。

**Tech Stack:** Go 1.22+ `net/http.ServeMux`、vanilla JS（无构建链）、embed 静态资源、Go testing。

**Spec:** `docs/superpowers/specs/2026-06-16-ops-site-ux-iteration-design.md` §2（外壳横切基线）。

**前置铁律：** 改的是横切外壳（有充分理由：分组/退出/表格统一是横切需求）。遵守 ops-site/CLAUDE.md 第5条（功能页实现 Feature 接口）——本 plan 不新增 Feature，只改外壳渲染与共享静态资源。

---

## File Structure

- `internal/shell/server/server.go` — 修改：`navItem` 增 group 信息；新增 `featureGroup` 映射 + `navGroup` 结构；`handleNav` 返回分组数组；新增 `POST /logout`。
- `internal/shell/server/group.go` — 新建：分组归属映射表 + 排序逻辑（与 server.go 分离，单一职责）。
- `internal/shell/server/nav_test.go` — 修改：适配分组结构断言。
- `internal/shell/server/server_nav_test.go` — 修改：`/api/features` 仍返回扁平，断言不变；新增 `/api/nav` 分组断言。
- `internal/shell/server/logout_test.go` — 新建：退出清 cookie + 302 测试。
- `internal/shell/server/static/shell-nav.js` — 修改：分组渲染 + 底部退出按钮。
- `internal/shell/server/static/shell-table.js` — 新建：共享表格渲染组件。
- `internal/shell/server/static/shell.css` — 修改：增 `.ops-nav-group`、退出按钮、表格组件补充样式。

---

## Task 1: 分组归属映射表

**Files:**
- Create: `internal/shell/server/group.go`
- Test: `internal/shell/server/group_test.go`

- [ ] **Step 1: 写失败测试**

```go
package server

import "testing"

// TestFeatureGroupAssignsAll 验证所有已知 feature 都有分组归属，且分组顺序固定。
func TestFeatureGroupAssignsAll(t *testing.T) {
	ids := []string{
		"dashboard", "balance", "logdegrade",
		"channel", "maintenance", "sqltpl",
		"modeltest", "alert", "benchmark",
		"portal", "report",
	}
	for _, id := range ids {
		if g := groupOf(id); g == "" {
			t.Errorf("feature %q 无分组归属", id)
		}
	}
	// 未知 feature 落「其他」组，不丢失。
	if groupOf("unknown_xyz") != groupOther {
		t.Errorf("未知 feature 应落 %q 组", groupOther)
	}
	// 分组顺序：监控 < 运维 < 测试 < 入口 < 其他
	if !(groupOrder(groupMonitor) < groupOrder(groupOps) &&
		groupOrder(groupOps) < groupOrder(groupTest) &&
		groupOrder(groupTest) < groupOrder(groupEntry) &&
		groupOrder(groupEntry) < groupOrder(groupOther)) {
		t.Error("分组顺序不符合 监控<运维<测试<入口<其他")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/shell/server/ -run TestFeatureGroupAssignsAll -v`
Expected: FAIL，`undefined: groupOf`。

- [ ] **Step 3: 写最小实现**

```go
// Package server 分组归属：按职能把 feature 归入侧栏分组。
package server

// 分组键（中文展示名直接用作 key，渲染时即标题）。
const (
	groupMonitor = "监控"
	groupOps     = "运维"
	groupTest    = "测试"
	groupEntry   = "入口"
	groupOther   = "其他"
)

// featureGroup 是 feature id → 分组键 的映射（spec §2.1 四分组）。
var featureGroup = map[string]string{
	"dashboard":   groupMonitor,
	"balance":     groupMonitor,
	"logdegrade":  groupMonitor,
	"channel":     groupOps,
	"maintenance": groupOps,
	"sqltpl":      groupOps,
	"modeltest":   groupTest,
	"alert":       groupTest,
	"benchmark":   groupTest,
	"portal":      groupEntry,
	"report":      groupEntry,
}

// groupOrder 决定分组在侧栏的先后；未知组落最后。
var groupOrderMap = map[string]int{
	groupMonitor: 1, groupOps: 2, groupTest: 3, groupEntry: 4, groupOther: 5,
}

// groupOf 返回 feature 的分组键，未登记的落「其他」。
func groupOf(id string) string {
	if g, ok := featureGroup[id]; ok {
		return g
	}
	return groupOther
}

// groupOrder 返回分组排序权重，未知组排在最后。
func groupOrder(g string) int {
	if o, ok := groupOrderMap[g]; ok {
		return o
	}
	return 99
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/shell/server/ -run TestFeatureGroupAssignsAll -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/shell/server/group.go ops-site/internal/shell/server/group_test.go
git commit -m "feat(ops-site/shell): 新增 feature 分组归属映射表"
```

## Task 2: `/api/nav` 升级为分组数组

**Files:**
- Modify: `internal/shell/server/server.go`（`navItem` 不变，新增 `navGroup`；`handleNav` 改造）
- Modify: `internal/shell/server/nav_test.go`（适配分组结构）

- [ ] **Step 1: 写失败测试（改 nav_test.go 的 TestNavAPIListsEnabledFeatures）**

替换 `internal/shell/server/nav_test.go` 中 `TestNavAPIListsEnabledFeatures` 的解码与断言部分为分组结构：

```go
func TestNavAPIListsEnabledFeatures(t *testing.T) {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw",
		Features:    []string{"channel", "balance"},
		AllFeatures: []shell.Feature{fakeFeature{id: "channel"}, fakeFeature{id: "balance"}, fakeFeature{id: "report"}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := authedGet(t, ts, m, "/api/nav")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/nav status = %d", resp.StatusCode)
	}
	var groups []struct {
		Group string `json:"group"`
		Order int    `json:"order"`
		Items []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
			Path  string `json:"path"`
		} `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&groups); err != nil {
		t.Fatal(err)
	}
	// channel 属「运维」、balance 属「监控」，report 未启用不出现。
	// 分组按 order 升序：监控(1) 在 运维(2) 前。
	if len(groups) != 2 {
		t.Fatalf("groups len = %d, want 2", len(groups))
	}
	if groups[0].Group != "监控" || groups[0].Items[0].ID != "balance" {
		t.Errorf("groups[0] = %+v, want 监控/balance", groups[0])
	}
	if groups[1].Group != "运维" || groups[1].Items[0].ID != "channel" {
		t.Errorf("groups[1] = %+v, want 运维/channel", groups[1])
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/shell/server/ -run TestNavAPIListsEnabledFeatures -v`
Expected: FAIL，解码出的是裸数组而非分组结构（断言 len/group 失败）。

- [ ] **Step 3: 改 server.go 的 handleNav**

在 `internal/shell/server/server.go` 新增 `navGroup` 类型与分组逻辑，替换 `handleNav`：

```go
// navGroup 是一组同分组的导航项，供 shell-nav.js 渲染分组侧栏。
type navGroup struct {
	Group string    `json:"group"`
	Order int       `json:"order"`
	Items []navItem `json:"items"`
}

// handleNav 把已启用 feature 按分组聚合后返回（分组按 order 升序，组内保挂载序）。
func (s *Server) handleNav(w http.ResponseWriter, _ *http.Request) {
	byGroup := map[string]*navGroup{}
	for _, it := range s.nav {
		g := groupOf(it.ID)
		grp, ok := byGroup[g]
		if !ok {
			grp = &navGroup{Group: g, Order: groupOrder(g)}
			byGroup[g] = grp
		}
		grp.Items = append(grp.Items, it)
	}
	out := make([]navGroup, 0, len(byGroup))
	for _, g := range byGroup {
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	writeJSON(w, out)
}
```

在 `server.go` import 块加 `"sort"`。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/shell/server/ -run TestNavAPIListsEnabledFeatures -v`
Expected: PASS。

- [ ] **Step 5: 跑全包回归**

Run: `cd ops-site && go test ./internal/shell/server/ -v`
Expected: 全 PASS（`/api/features` 仍返回扁平 `s.nav`，未受影响）。

- [ ] **Step 6: 提交**

```bash
git add ops-site/internal/shell/server/server.go ops-site/internal/shell/server/nav_test.go
git commit -m "feat(ops-site/shell): /api/nav 升级为分组数组结构"
```

## Task 3: 退出端点 `POST /logout`

**Files:**
- Modify: `internal/shell/server/server.go`（注册 `POST /logout` + handler）
- Test: `internal/shell/server/logout_test.go`

- [ ] **Step 1: 写失败测试**

```go
package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
)

// TestLogoutClearsCookieAndRedirects 验证 POST /logout 清 cookie 并 302 跳 /login。
func TestLogoutClearsCookieAndRedirects(t *testing.T) {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw",
		Features:    []string{"channel"},
		AllFeatures: []shell.Feature{fakeFeature{id: "channel"}},
	})
	rec := httptest.NewRecorder()
	req := authedReq(t, srv, "/logout")
	req.Method = http.MethodPost
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("/logout code = %d, want 302", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("/logout redirect = %q, want /login", loc)
	}
	// 必须下发一个过期的同名 cookie（MaxAge<0）以清除浏览器会话。
	var cleared bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Error("/logout 未下发清除 cookie（MaxAge<0）")
	}
}
```

注：`authedReq` 已在 `server_nav_test.go` 定义（同包可用）。

- [ ] **Step 2: 运行测试确认失败**

Run: `cd ops-site && go test ./internal/shell/server/ -run TestLogoutClearsCookieAndRedirects -v`
Expected: FAIL，`/logout` 未注册返回 404 而非 302。

- [ ] **Step 3: 在 server.go 注册路由 + handler**

在 `New()` 的 `s.mux.HandleFunc("GET /api/nav", s.handleNav)` 之后加：

```go
	s.mux.HandleFunc("POST /logout", s.handleLogout)
```

新增 handler：

```go
// handleLogout 清除会话 cookie 并 302 跳 /login。
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: auth.CookieName, Value: "", Path: "/",
		MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/login", http.StatusFound)
}
```

确认 `server.go` 已 import `"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"`（已有）。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd ops-site && go test ./internal/shell/server/ -run TestLogoutClearsCookieAndRedirects -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/shell/server/server.go ops-site/internal/shell/server/logout_test.go
git commit -m "feat(ops-site/shell): 新增 POST /logout 清会话跳登录"
```

## Task 4: `shell-nav.js` 分组渲染 + 退出按钮

**Files:**
- Modify: `internal/shell/server/static/shell-nav.js`（render 改造）
- Modify: `internal/shell/server/static/shell.css`（增 `.ops-nav-group`、`.ops-logout`）

vanilla JS 无 Go 测试框架，本任务用 dev 起服务后人工 + agent-browser 验证。

- [ ] **Step 1: 改 shell-nav.js 的 render 函数**

`/api/nav` 现返回分组数组 `[{group,order,items:[{id,title,path}]}]`。替换 `render()` 中拼 `links` 与 `sidebar` 的部分：

```js
  async function render() {
    const groups = (await fetchJSON("/api/nav")) || [];
    const active = window.OPS_ACTIVE || "";
    // 从分组里找当前页标题。
    let title = "运管平台";
    for (const g of groups) {
      const hit = (g.items || []).find((n) => n.id === active);
      if (hit) { title = hit.title; break; }
    }

    const navHTML = groups
      .map((g) => {
        const links = (g.items || [])
          .map(
            (n) =>
              `<a href="${n.path}" class="${n.id === active ? "active" : ""}">${escapeHTML(
                n.title
              )}</a>`
          )
          .join("");
        return `<div class="ops-nav-group">${escapeHTML(g.group)}</div>${links}`;
      })
      .join("");

    const sidebar = el(
      `<aside class="ops-sidebar">` +
        `<div class="ops-logo">` +
          `<div class="ops-logo-icon">运</div>` +
          `<div><div class="ops-logo-text">运管平台</div>` +
          `<div class="ops-logo-sub">ops-site</div></div>` +
        `</div>` +
        `<nav class="ops-nav">${navHTML}</nav>` +
        `<div class="ops-logout"><button id="ops-logout-btn" type="button">退出登录</button></div>` +
      `</aside>`
    );
```

- [ ] **Step 2: 在 render 末尾（时钟逻辑后）绑定退出**

在 `shell-nav.js` 时钟 `setInterval` 之后、`render` 函数结束前加：

```js
    const logoutBtn = document.getElementById("ops-logout-btn");
    if (logoutBtn) {
      logoutBtn.addEventListener("click", () => {
        fetch("/logout", { method: "POST", credentials: "same-origin", redirect: "manual" })
          .finally(() => window.location.assign("/login"));
      });
    }
```

- [ ] **Step 3: 在 shell.css 增分组标题 + 退出按钮样式**

追加到 shell.css 的 `.ops-nav a.active::before` 规则之后：

```css
.ops-nav-group { padding: 14px 22px 6px; font-size: 11px; font-weight: 600; color: var(--fg-faint); text-transform: none; letter-spacing: .04em; }
.ops-nav-group:first-child { padding-top: 4px; }
.ops-logout { padding: 14px 18px; border-top: 1px solid var(--border); }
.ops-logout button { width: 100%; justify-content: center; color: var(--fg-muted); }
.ops-logout button:hover { background: #fee2e2; color: #dc2626; border-color: #fecaca; }
```

- [ ] **Step 4: 起 dev 服务人工验证**

Run: `cd ops-site && python3 ops-dev.py start`（或参照 `ops-dev.py` 的实际子命令；若已运行先 restart）。
Expected: 服务起在 `OPS_SITE_PORT`（默认 3001）。

验证（agent-browser 打开 `http://localhost:3001/`，登录后看侧栏）：
- 侧栏出现「监控/运维/测试/入口」分组标题（仅含已启用 feature 的组）。
- 侧栏底部出现「退出登录」按钮。
- 点退出 → 跳转 `/login`，再访问任意页被拦回登录。

- [ ] **Step 5: 提交**

```bash
git add ops-site/internal/shell/server/static/shell-nav.js ops-site/internal/shell/server/static/shell.css
git commit -m "feat(ops-site/shell): 侧栏分组渲染 + 退出登录按钮"
```

## Task 5: `shell-table.js` 共享表格组件

**Files:**
- Create: `internal/shell/server/static/shell-table.js`

以 channel 页表格为视觉基线（`ops-card` + `ops-table-head` + `<table>` + `ops-empty` 空态），抽成可复用渲染函数，供各 Feature 页传列定义 + 数据即用。vanilla 全局函数，无模块系统。

- [ ] **Step 1: 创建 shell-table.js**

```js
// shell-table.js — 共享表格组件，视觉基线 = channel 页。
// 用法：
//   OpsTable.render("#mount", {
//     columns: [{key:"id", title:"ID"}, {key:"name", title:"名称", render:(v,row)=>...}],
//     rows: [...],
//     title: "渠道列表",
//     empty: "暂无数据",
//   });
(function () {
  function esc(s) {
    return String(s == null ? "" : s).replace(/[&<>"']/g, (c) => ({
      "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
    }[c]));
  }

  function render(mount, opts) {
    const host = typeof mount === "string" ? document.querySelector(mount) : mount;
    if (!host) return;
    const cols = opts.columns || [];
    const rows = opts.rows || [];
    const title = opts.title || "";
    const empty = opts.empty || "暂无数据";

    const head =
      `<div class="ops-table-head">` +
      `<span class="ops-table-title">${esc(title)}</span>` +
      `<span class="ops-table-count">${rows.length ? "共 " + rows.length + " 条" : ""}</span>` +
      `</div>`;

    const thead =
      `<thead><tr>` +
      cols.map((c) => `<th>${esc(c.title)}</th>`).join("") +
      `</tr></thead>`;

    let tbody;
    if (!rows.length) {
      tbody = `<tbody><tr><td colspan="${cols.length}"><div class="ops-empty">${esc(empty)}</div></td></tr></tbody>`;
    } else {
      tbody =
        `<tbody>` +
        rows
          .map((row) => {
            const tds = cols
              .map((c) => {
                // render 返回的是已构造好的 HTML 片段，调用方负责转义；
                // 无 render 时默认按文本转义 row[c.key]。
                const cell = c.render ? c.render(row[c.key], row) : esc(row[c.key]);
                return `<td>${cell}</td>`;
              })
              .join("");
            return `<tr>${tds}</tr>`;
          })
          .join("") +
        `</tbody>`;
    }

    host.innerHTML = `<div class="ops-card">${head}<table>${thead}${tbody}</table></div>`;
  }

  window.OpsTable = { render: render, esc: esc };
})();
```

- [ ] **Step 2: 起 dev 验证组件可用（用 channel 页临时验证或新建探针页）**

最快验证：浏览器 console（agent-browser）在任意已登录页执行：

```js
var d = document.createElement("div"); d.id = "t"; document.body.appendChild(d);
OpsTable.render("#t", {title:"测试", columns:[{key:"a",title:"列A"},{key:"b",title:"列B"}], rows:[{a:1,b:"x"},{a:2,b:"<y>"}]});
d.querySelector(".ops-table-title").textContent === "测试" && d.querySelectorAll("tbody tr").length === 2;
```

Expected: 返回 `true`；`<y>` 被转义为文本不破坏 DOM；空 rows 时显示 `.ops-empty`。

- [ ] **Step 3: 提交**

```bash
git add ops-site/internal/shell/server/static/shell-table.js
git commit -m "feat(ops-site/shell): 新增 shell-table.js 共享表格组件（channel 为基线）"
```

---

## Plan A 自检结果

- **Spec 覆盖**：①菜单分组（Task 1+2+4）、①退出按钮（Task 3+4）、⑦表格统一组件（Task 5）。⑨纠偏属 Plan C（依赖各页改造完）。
- **类型一致性**：`navItem{ID,Title,Path}` 全程不变；`navGroup{Group,Order,Items}` 在 server.go 定义、nav_test.go 与 shell-nav.js 一致消费；`groupOf/groupOrder` 在 group.go 定义、server.go 调用。
- **无占位符**：所有步骤含完整代码与命令。
- **依赖关系**：Task 2 依赖 Task 1（groupOf/groupOrder）；Task 4 依赖 Task 2（/api/nav 分组）+ Task 3（/logout）；Task 5 独立。

## Plan A 完成判据

- `go test ./internal/shell/server/ -v` 全 PASS。
- dev 服务侧栏显示 4 分组 + 退出按钮，退出可清会话。
- `OpsTable.render` 在浏览器可渲染表格、空态、转义正确。
- 后续 Plan B 各页可直接引入 `shell-table.js`。

