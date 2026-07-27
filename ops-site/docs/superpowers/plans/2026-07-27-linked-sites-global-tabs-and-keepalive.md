# 关联系统全局顶栏 TAB + 承载页全量保活（Step 1）实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让任何 feature 页顶栏都能直接点进各关联系统，并让关联系统承载页内已点开过的站点互切永不重载。

**Architecture:** 不动 ops-site 多页架构与后端权限模型。前端在共享外壳 `shell-nav.js` 里把「站点列表」抽成一层 localStorage 长效缓存 + 顶栏三态渲染；承载页 `view.html` 把 iframe 保活池上限由固定 5 改为按可见站点数动态取值，并改为「同步读缓存立即建 frame + 后台校准」；后端仅收窄反代禁压缩范围一处。

**Tech Stack:** Go 1.22 `net/http/httputil.ReverseProxy`、vanilla ES5 内嵌 JS（无构建链、无前端测试框架）、原生 CSS、testify（`require` 做 setup/fatal，`assert` 做值检查）、SQLite（`datasourcestore`）。

**权威 spec:** `ops-site/docs/superpowers/specs/2026-07-27-linked-sites-global-tabs-and-keepalive-design.md`

## Global Constraints

- 工作目录一律 `ops-site/`（独立 Go module `github.com/QuantumNous/new-api/ops-site`）。所有 `go test` 命令在该目录下执行。
- 铁律 11：严禁 `alert()` / `confirm()` / `prompt()`，一切提示走 `window.OpsUI.toast(text, {type})`。
- 铁律 5：改动限于 `datasource` feature 与共享外壳静态资源，不新增 Feature、不改 `Feature` 接口。
- 无 DDL 变更、无新 job、无 `/f/datasource/api/linked/sites` 响应契约变更、无后端权限模型变更。
- 不预加载站点：iframe 只在用户首次点击该站点时创建。
- 前端为 vanilla 内嵌 JS，**不为其新建测试基建**；前端行为一律走真浏览器验证（`agent-browser`）。
- 后端新增测试必须用 `github.com/stretchr/testify/require`（setup/fatal）与 `assert`（值检查），沿用 `linked_proxy_test.go` 已有的 `newLinkedTestStore` / `newProxyMux` fixture。
- 前端代码风格沿用现有文件：ES5 语法（`var` / `function`）、中文注释解释「为什么」、localStorage 读写全部 try-catch 静默降级。
- 每个 task 结束提交一次，commit message 用中文、前缀 `feat(ops-site/linked):` 或 `perf(ops-site/linked):` 或 `fix(ops-site/linked):`。

## File Structure

| 文件 | 责任 | 本次改动 |
|---|---|---|
| `internal/feature/datasource/linked_proxy.go` | 关联站点服务端反代（改写 HTML/cookie/Location） | 收窄 `Del("Accept-Encoding")` 为仅 HTML 请求（Task 1） |
| `internal/feature/datasource/linked_proxy_test.go` | 反代行为契约测试 | 新增 Accept-Encoding 收窄表测试（Task 1） |
| `internal/shell/server/static/shell-nav.js` | 共享外壳：侧栏 + 顶栏渲染、OpsUI、OpsPerm | 新增站点列表 localStorage 缓存层（Task 2）；顶栏三态渲染 + 非承载页跳转委托（Task 3） |
| `internal/shell/server/static/shell.css` | 全站外壳样式 | title + TAB 并排的分隔线与窄屏收缩规则（Task 3） |
| `internal/feature/datasource/ui/view.html` | 关联系统 iframe 承载页 | 池上限动态化（Task 4）；同步读缓存立即建 frame + 后台校准 + 刷新清缓存（Task 5） |

Task 1 是唯一有服务端行为契约、可自动化测试的改动，独立先做。Task 2 建立 Task 3/5 共用的缓存层，必须在两者之前。Task 4 单独成 task 因为它一行改动即可独立验证痛点 1，是最小可验收增量。

---

### Task 1: 反代收窄禁压缩范围（仅 HTML 请求删 Accept-Encoding）

**背景：** `linked_proxy.go:165` 无条件 `pr.Out.Header.Del("Accept-Encoding")`，目的是让 `rewriteHTML` 能读到明文 HTML 以注入 `<base>` 与 runtime patch 脚本。但它对 JS/CSS/字体等静态资源同样生效，白丢 gzip 传输。收窄后静态资源恢复压缩。

**Files:**
- Modify: `internal/feature/datasource/linked_proxy.go:165`
- Test: `internal/feature/datasource/linked_proxy_test.go`（追加新测试函数）

**Interfaces:**
- Consumes: 现有 `newLinkedTestStore(t)`、`newProxyMux(t, store, siteURL)`、`proxyMountPrefix` 常量（均已存在于 `linked_proxy_test.go`）
- Produces: 无新导出符号。仅改变 `ReverseProxy.Rewrite` 内部行为。

- [ ] **Step 1: 写失败测试**

在 `internal/feature/datasource/linked_proxy_test.go` 末尾追加。测试用一个 httptest 上游记录收到的 `Accept-Encoding`，表驱动覆盖三种客户端 `Accept`：

```go
// TestProxy_AcceptEncodingOnlyStrippedForHTML 契约：仅 HTML 请求需要删 Accept-Encoding
// （便于 rewriteHTML 读明文注入 <base> 与 patch 脚本）；静态资源必须保留客户端原始
// Accept-Encoding，否则 JS/CSS/字体全部以未压缩传输，白丢带宽。
func TestProxy_AcceptEncodingOnlyStrippedForHTML(t *testing.T) {
	cases := []struct {
		name       string
		accept     string
		wantAccEnc string // 上游实际收到的 Accept-Encoding
	}{
		{name: "html 文档请求：删除", accept: "text/html,application/xhtml+xml,*/*;q=0.8", wantAccEnc: ""},
		{name: "css 资源请求：保留", accept: "text/css,*/*;q=0.1", wantAccEnc: "gzip, br"},
		{name: "通配 Accept：保留", accept: "*/*", wantAccEnc: "gzip, br"},
		{name: "空 Accept：保留", accept: "", wantAccEnc: "gzip, br"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotAccEnc string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotAccEnc = r.Header.Get("Accept-Encoding")
				w.WriteHeader(http.StatusOK)
			}))
			defer upstream.Close()

			store := newLinkedTestStore(t)
			mux, id := newProxyMux(t, store, upstream.URL)

			req := httptest.NewRequest(http.MethodGet, proxyMountPrefix+strconv.FormatInt(id, 10)+"/a.css", nil)
			req.Header.Set("Accept-Encoding", "gzip, br")
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}
			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, req)

			require.Equal(t, http.StatusOK, rr.Result().StatusCode)
			assert.Equal(t, tc.wantAccEnc, gotAccEnc)
		})
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/feature/datasource/ -run TestProxy_AcceptEncodingOnlyStrippedForHTML -v`

Expected: FAIL。三个「保留」子用例都报 `expected: "gzip, br"  actual: ""`（当前无条件删除）。「html 文档请求：删除」子用例应 PASS。

- [ ] **Step 3: 实现收窄**

`internal/feature/datasource/linked_proxy.go` 第 165 行，把无条件删除改为按请求 `Accept` 判断。替换这一行：

```go
			pr.Out.Header.Del("Accept-Encoding") // 便于 HTML <base> 注入
```

为：

```go
			// 仅 HTML 文档请求需要明文响应体（rewriteHTML 要注入 <base> 与 runtime patch
			// 脚本）；JS/CSS/字体等静态资源保留客户端原始 Accept-Encoding，否则全部以未
			// 压缩传输。判据用请求 Accept 而非响应 Content-Type——Rewrite 阶段还拿不到响应。
			if strings.Contains(strings.ToLower(pr.In.Header.Get("Accept")), "text/html") {
				pr.Out.Header.Del("Accept-Encoding")
			}
```

`strings` 包 `linked_proxy.go` 已导入（`singleJoiningSlash` 等在用），无需改 import。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/feature/datasource/ -run TestProxy_AcceptEncodingOnlyStrippedForHTML -v`
Expected: PASS，四个子用例全绿。

- [ ] **Step 5: 运行反代全量回归**

Run: `go test ./internal/feature/datasource/ -run TestProxy -v`

Expected: 全部 PASS。特别确认 `TestProxy_IPHTTPSite_ForwardsRootAndInjectsBase` 仍绿——它断言 `<base>` 与 patch 脚本注入成功，是这条改动最主要的回归风险点（若 HTML 请求误走了保留分支，上游返回 gzip 响应体，`rewriteHTML` 会对压缩字节做正则改写从而注入失效、SPA 白屏）。

若该测试的请求未显式设 `Accept` 头而失败，说明 httptest 默认无 Accept 头，走了「保留」分支。此时不要改测试去迁就实现——改判据为「Accept 含 text/html **或** Accept 为空/通配」，因为浏览器导航请求必带 `text/html`，而无 Accept 头的请求按 HTML 保守处理才安全（宁可丢压缩，不可白屏）。同步更新 Step 1 表测试里「通配 Accept」「空 Accept」两行的 `wantAccEnc` 为 `""`，并在测试注释里写明这个保守取向。

- [ ] **Step 6: 运行 module 全量测试**

Run: `go test ./...`
Expected: 全部 PASS。

- [ ] **Step 7: 提交**

```bash
git add internal/feature/datasource/linked_proxy.go internal/feature/datasource/linked_proxy_test.go
git commit -m "perf(ops-site/linked): 反代仅对 HTML 请求禁压缩，静态资源恢复 gzip"
```

---

### Task 2: 站点列表 localStorage 长效缓存层

**背景：** 承载页与非承载页顶栏都需要站点列表。当前只有 `fetchPortalSites(category)` 一条异步路径（`shell-nav.js:128`），导致 iframe 的 `src` 必须等一个 await 才能赋值。抽一层同步可读的长效缓存，供 Task 3 与 Task 5 共用。

**Files:**
- Modify: `internal/shell/server/static/shell-nav.js`（在 `fetchPortalSites` 附近新增缓存读写 + 暴露到 `window.OpsPortalSites`）

**Interfaces:**
- Consumes: 现有 `fetchJSON(url)`（同文件顶部）、`readCollapsed`/`writeCollapsed` 的 try-catch 容错写法作为风格参照
- Produces: 挂到 `window.OpsPortalSites` 的对象，供 `view.html` 使用：
  - `OpsPortalSites.readCache(category) -> Array|null` — 同步读，未命中/结构不符/读失败一律返回 `null`
  - `OpsPortalSites.writeCache(category, sites) -> void` — 写失败静默
  - `OpsPortalSites.clearCache(category) -> void`
  - `OpsPortalSites.fetch(category) -> Promise<Array>` — 拉取并写缓存，失败返回 `[]`
  - `OpsPortalSites.visible(sites) -> Array` — 过滤上线站点（`enabled !== false && enabled !== 0`）

- [ ] **Step 1: 实现缓存层**

在 `shell-nav.js` 的 `fetchPortalSites` 定义之后（约第 131 行后）插入。注意 `fetchPortalSites` 保持原样不动，供 `render()` 现有调用点继续使用，本 task 只新增不改调用方：

```javascript
  // ---- OpsPortalSites：承载页站点列表的长效本地缓存 ----
  // 动机：iframe 的 src 越早赋值越好（上游站点 TTFB 实测 1.6~2.4s），而原流程必须先
  // await 一次 /api/linked/sites 才知道要建哪个 frame。缓存让首帧同步拿到列表。
  // 无 TTL（长效）：站点列表是低频维护的书签数据，只由顶栏刷新按钮显式清除。
  const PORTAL_SITES_KEY_PREFIX = "ops-portal-sites:";
  const OpsPortalSites = (function () {
    function keyOf(category) { return PORTAL_SITES_KEY_PREFIX + category; }

    // readCache 同步读；未命中、JSON 损坏、结构不符（非数组）一律返回 null 让调用方走 fetch。
    function readCache(category) {
      try {
        const raw = localStorage.getItem(keyOf(category));
        if (!raw) return null;
        const obj = JSON.parse(raw);
        if (!obj || !Array.isArray(obj.sites)) return null;
        return obj.sites;
      } catch (_) { return null; }
    }

    function writeCache(category, sites) {
      if (!Array.isArray(sites)) return;
      try {
        localStorage.setItem(keyOf(category), JSON.stringify({ sites: sites, ts: Date.now() }));
      } catch (_) {}
    }

    function clearCache(category) {
      try { localStorage.removeItem(keyOf(category)); } catch (_) {}
    }

    // fetch 拉取并回写缓存。失败返回 []（不清缓存——网络抖动不该毁掉可用的旧列表）。
    function fetchSites(category) {
      return fetchPortalSites(category).then(function (sites) {
        if (sites.length) writeCache(category, sites);
        return sites;
      });
    }

    // visible 上线站点集：与顶栏 TAB、承载页默认选站的判据保持唯一真相。
    // enabled 缺省视为上线，兼容 category 列引入前的旧数据。
    function visible(sites) {
      return (sites || []).filter(function (s) { return s.enabled !== false && s.enabled !== 0; });
    }

    return { readCache: readCache, writeCache: writeCache, clearCache: clearCache, fetch: fetchSites, visible: visible };
  })();
  window.OpsPortalSites = OpsPortalSites;
```

- [ ] **Step 2: 让 render() 的现有取数走缓存回写**

`shell-nav.js` 第 261 行，`render()` 里的 `Promise.all` 第二项当前是 `isPortalPage ? fetchPortalSites(portal.category) : Promise.resolve([])`。改为走 `OpsPortalSites.fetch` 以便顺带回写缓存（承载页每次进入都会校准一次缓存）：

```javascript
      isPortalPage ? OpsPortalSites.fetch(portal.category) : Promise.resolve([]),
```

同时把第 326 行的 `visibleSites` 计算改为复用缓存层的判据，消除重复逻辑：

```javascript
    const visibleSites = OpsPortalSites.visible(portalSites);
```

- [ ] **Step 3: 真浏览器验证缓存层生效**

启动本地 ops-site（用项目现成脚本：`./ops-dev.sh` 或 `python3 ops-dev.py`，具体入口以脚本 usage 为准；不要新造启动方式）。用 `agent-browser` 打开关联系统承载页 `/f/datasource/view`，在控制台执行并逐条核对：

```javascript
// 1. 缓存已由 render() 回写
JSON.parse(localStorage.getItem("ops-portal-sites:linked")).sites.length   // 期望 9
// 2. 同步读可用
window.OpsPortalSites.readCache("linked").length                          // 期望 9
// 3. 上线过滤判据
window.OpsPortalSites.visible(window.OpsPortalSites.readCache("linked")).length  // 期望 9
// 4. 损坏缓存容错：写入垃圾后必须返回 null 而非抛错
localStorage.setItem("ops-portal-sites:linked", "{oops");
window.OpsPortalSites.readCache("linked")                                 // 期望 null
// 5. 清除
window.OpsPortalSites.clearCache("linked");
localStorage.getItem("ops-portal-sites:linked")                           // 期望 null
```

再刷新页面，确认 TAB 与 iframe 正常（第 4/5 步破坏缓存后仍能靠 fetch 兜底），控制台无报错。

- [ ] **Step 4: 提交**

```bash
git add internal/shell/server/static/shell-nav.js
git commit -m "feat(ops-site/linked): 站点列表 localStorage 长效缓存层 OpsPortalSites"
```

---

### Task 3: 顶栏三态渲染 + 非承载页 TAB 跳转

**背景：** 需求 1。当前顶栏左侧是 `isPortalPage ? TAB : title` 二选一（`shell-nav.js:328-341`）。改为三态，让有 `datasource` 权限的账号在任何 feature 页都看到关联系统按钮。

**权限判据（零后端改动）：** 关联站点权限就是 `datasource` feature 权限。`/api/nav` 已下发每项 `level`，`OpsPerm.level("datasource")` 非空即有权限。与既有 `datasource-monitor` 虚拟项复用 `datasource` level 的做法一致。

**只渲染 linked：** 全局顶栏只渲染 `category=linked`。不渲染 `ops`——ops 站点当前全部 `enabled=0`，且 ops 承载页语义是卡片网格（`PORTALS` 里 `renderTabs: false`），混排会糊掉分类语义。`ops-view` 行为完全保持现状。

**Files:**
- Modify: `internal/shell/server/static/shell-nav.js`（`render()` 内的 `tabsHTML` 计算与新增跳转委托）
- Modify: `internal/shell/server/static/shell.css`（title + TAB 并排样式）

**Interfaces:**
- Consumes: Task 2 产出的 `OpsPortalSites.readCache(category)` / `.fetch(category)` / `.visible(sites)`；现有 `OpsPerm.ready()` 与 `OpsPerm.level(featureId)`；现有 `escapeHTML(s)`、`guessIconJS(name, url)`、`el(html)`
- Produces: 无新导出符号。DOM 契约：非承载页 TAB 按钮同样是 `.ops-topbar-tabs .ops-tab[data-id]`，与承载页一致（承载页 `view.html` 的 click 委托依赖这个选择器，不能改）。

- [ ] **Step 1: 抽出 TAB HTML 生成，改为三态**

`shell-nav.js` 第 326-341 行整段替换。原逻辑保留在「承载页」分支里语义不变，新增非承载页分支：

```javascript
    const visibleSites = OpsPortalSites.visible(portalSites);

    // tabButtonsHTML 生成一排站点按钮。activeId 为空串时不高亮任何项（非承载页场景：
    // 当前不在任何站点上下文中）。选择器 .ops-topbar-tabs .ops-tab[data-id] 是与
    // view.html click 委托的 DOM 契约，两处渲染必须一致。
    const tabButtonsHTML = (sites, curId, defaultFirst) =>
      `<div class="ops-topbar-tabs">` +
        sites.map((s, i) => {
          const isActive = curId ? String(s.id) === curId : (defaultFirst && i === 0);
          // icon 为空时前端兜底生成，与后端 linked_icon.go 规则一致，保证 TAB 永不缺图标。
          const label = (s.icon ? s.icon : guessIconJS(s.name, s.url)) + " " + s.name;
          return `<button type="button" class="ops-tab${isActive ? " active" : ""}" data-id="${escapeHTML(String(s.id))}">${escapeHTML(label)}</button>`;
        }).join("") +
      `</div>`;

    // 顶栏左侧三态：
    //  1) 关联系统承载页 → 仅 TAB（该页 title 就是站点名，与 TAB 高亮冗余）
    //  2) 其它 feature 页且有 datasource 权限 → title + 分隔线 + TAB（title 必须保留，
    //     否则用户在日志聚合页只看到一排站点按钮、不知身处何页）
    //  3) 无权限 / 运维系统承载页 → 仅 title
    const titleHTML = `<div class="ops-topbar-title">${escapeHTML(title)}</div>`;
    let tabsHTML;
    if (isPortalPage && portal.renderTabs && visibleSites.length) {
      tabsHTML = tabButtonsHTML(visibleSites, activeSiteId, true);
    } else {
      // 非承载页的站点列表异步补渲染（见 Step 2），首帧先只放 title。
      tabsHTML = titleHTML;
    }
```

- [ ] **Step 2: 非承载页补渲染 TAB + 绑跳转**

在 `render()` 末尾（现有 refreshBtn 的 `animationend` 监听之后、函数 `}` 之前）插入。命中缓存时同步渲染，未命中才等 fetch：

```javascript
    // ---- 非承载页的全局关联系统 TAB（需求1）----
    // 有 datasource 权限即渲染；TAB 是辅助导航，晚一帧出现可接受，不阻塞页面主体。
    // 只渲染 category=linked：ops 类承载页是卡片网格语义（renderTabs:false），混排会糊掉分类。
    if (!isPortalPage && OpsPerm.level("datasource")) {
      const mountGlobalTabs = (sites) => {
        const vis = OpsPortalSites.visible(sites);
        if (!vis.length) return;
        // 已渲染过则先移除旧的，避免后台校准重复插入。
        const old = topbar.querySelector(".ops-topbar-tabs");
        if (old) old.remove();
        const sep = topbar.querySelector(".ops-topbar-sep");
        if (sep) sep.remove();
        const titleEl = topbar.querySelector(".ops-topbar-title");
        // curId 传空串：非承载页不高亮任何站点。defaultFirst 传 false。
        const tabs = el(tabButtonsHTML(vis, "", false));
        const sepEl = el(`<div class="ops-topbar-sep"></div>`);
        if (titleEl && titleEl.parentNode) {
          titleEl.parentNode.insertBefore(sepEl, titleEl.nextSibling);
          sepEl.parentNode.insertBefore(tabs, sepEl.nextSibling);
        }
      };

      const cached = OpsPortalSites.readCache("linked");
      if (cached) mountGlobalTabs(cached);
      // 无论是否命中缓存都后台校准一次，保证站点增删在下次进页可见。
      OpsPortalSites.fetch("linked").then((sites) => { if (sites.length) mountGlobalTabs(sites); });

      // 非承载页点 TAB 整页跳承载页。承载页一律不绑此委托——那里由 view.html 的
      // click 委托接管做池内显隐，两条路径靠 isPortalPage 互斥，无双重绑定。
      topbar.addEventListener("click", (e) => {
        const tab = e.target && e.target.closest ? e.target.closest(".ops-topbar-tabs .ops-tab") : null;
        if (!tab) return;
        const tid = tab.getAttribute("data-id");
        if (tid) window.location.assign("/f/datasource/view?id=" + encodeURIComponent(tid));
      });
    }
```

注意：`title` 变量在 `render()` 里已算好（第 265-275 行），`topbar` 是已 prepend 到 body 的 header 元素，`el()` 与 `tabButtonsHTML` 均在作用域内。

- [ ] **Step 3: CSS 并排样式**

`internal/shell/server/static/shell.css`，在现有 `.ops-topbar-tabs` 规则块（约第 59 行起）之后追加：

```css
/* title + TAB 并排（非承载页全局关联系统入口）：title 不压缩不换行，
   TAB 区吸收所有剩余空间并可横向滚动，保证窄屏下不撑破顶栏高度。 */
.ops-topbar-title{flex:0 0 auto;white-space:nowrap;}
.ops-topbar-sep{flex:0 0 auto;width:1px;height:18px;margin:0 12px;background:var(--border,#e2e8f0);}
.ops-topbar .ops-topbar-tabs{min-width:0;}
@media (max-width:768px){
  /* 窄屏：分隔线收紧，title 允许省略号截断以给 TAB 让位（汉堡按钮已占固定宽度）。 */
  .ops-topbar-sep{margin:0 8px;}
  .ops-topbar-title{overflow:hidden;text-overflow:ellipsis;max-width:38vw;}
}
```

实施前先读 `shell.css` 里 `.ops-topbar`、`.ops-topbar-title`、`.ops-topbar-tabs` 三个现有规则块，确认 flex 容器方向与既有 `flex` 值，若与上面假设不符（例如 title 已有 `flex:1`）以现有布局为准调整，不要硬套。CSS 变量名（`--border`）同样先在文件里确认实际命名，用不存在的变量会静默失效。

- [ ] **Step 4: 真浏览器验证三态**

用 `agent-browser` 逐项核对（超管账号）：

1. 打开日志聚合页 `/f/logaggr/` → 顶栏同时出现 title「日志聚合」（文案以 nav 实际返回为准）+ 分隔线 + 9 个站点 TAB，且**无任何 TAB 高亮**
2. 点其中一个 TAB → 跳到 `/f/datasource/view?id=<该id>`，落到对应站点，该 TAB 在承载页里高亮
3. 打开关联系统承载页 → 顶栏**只有** TAB、无 title（与改动前一致）
4. 打开运维系统承载页 `/f/datasource/ops-view` → 顶栏**只有** title、无 TAB（现状不变）
5. 打开数据源设置页 `/f/datasource/` → 顶栏 title + TAB（它是普通 feature 页，有 datasource 权限所以有 TAB）
6. 控制台确认整个过程无报错

- [ ] **Step 5: 无权限账号验证**

用一个无 `datasource` 权限的普通账号登录（经 `/admin/` 控制台建角色/授权，只授某个别的 feature 如 `logaggr` 的 read）：

1. 打开其可见的 feature 页 → 顶栏**只有** title、无 TAB
2. 控制台 `window.OpsPerm.level("datasource")` → 期望空串
3. 控制台无报错

这一步必做：需求原文是「有关联系统权限的账号」才显示，漏验等于没实现权限约束。

- [ ] **Step 6: 窄屏验证**

`agent-browser` 视口设 375×667，打开日志聚合页：

1. 汉堡按钮 + title + TAB 三者并排在同一行，顶栏高度未被撑高（对比 `--topbar-h` 计算值）
2. TAB 区可横向滚动，能滚到第 9 个站点
3. 点汉堡 → 抽屉正常唤出、点遮罩正常收起（回归现有行为）

- [ ] **Step 7: 提交**

```bash
git add internal/shell/server/static/shell-nav.js internal/shell/server/static/shell.css
git commit -m "feat(ops-site/linked): 顶栏全局关联系统 TAB，有 datasource 权限即常驻显示"
```

---

### Task 4: iframe 保活池上限动态化

**背景：** 这是用户痛点「不是每个系统都生效」的直接病因。`view.html:89` 的 `MAX_KEEPALIVE = 5` 小于 linked 站点数 9，切到第 6 个站点就开始 LRU 淘汰最旧的，转回去必重载。

**这不是预加载：** `createFrame()` 仍只在首次点击该站点时调用，所以只有用户实际点过的站点占内存。9 个全点过才有 9 个 iframe，此后互切永不重载。

**Files:**
- Modify: `internal/feature/datasource/ui/view.html:89`（`MAX_KEEPALIVE` 定义）、以及 `visible` 计算之后设定其值的位置

**Interfaces:**
- Consumes: `view.html` 内既有的 `visible` 数组（第 195 行附近由 `sites.filter` 得出）、`evictIfNeeded(currentId)`（第 105 行起）
- Produces: 无。`MAX_KEEPALIVE` 仍是同文件内的模块级变量。

- [ ] **Step 1: 改为动态上限**

`view.html` 第 89 行，把常量改为可写的下限值并补注释：

```javascript
  // 保活池上限。下限 5 兜底（站点列表还没拉到时也能保活几个）；拿到站点列表后按可见
  // 站点数抬高（见下方 fetch 回调），确保「每个站点点开过一次就永不重载」。
  // 注意这不是预加载：createFrame 仍只在首次点击该站点时调用，未点过的站点不占内存。
  var MAX_KEEPALIVE = 5;
```

然后在 `visible` 计算之后（第 195-196 行附近，`if (!visible.length)` 判断之前）插入一行抬高上限：

```javascript
      MAX_KEEPALIVE = Math.max(MAX_KEEPALIVE, visible.length);
```

- [ ] **Step 2: 真浏览器验证保活（核心验收）**

用 `agent-browser` 打开 `/f/datasource/view`，开 Network 面板：

1. 依次点击全部 9 个站点 TAB，每个都等到 iframe 出现内容
2. 控制台确认 `MAX_KEEPALIVE`（若被闭包封住则改查 `document.querySelectorAll('.pv-frame-wrap iframe').length`）→ 期望 9 个 iframe 同时存在于 DOM
3. 清空 Network 记录，回切前 3 个站点 → **确认无任何新的文档请求**（这是保活生效的判据；改动前会看到重新加载）
4. 确认回切后的站点保留了滚动位置与登录态（若该站点已登录）

若第 2 步只有 5 个 iframe，说明 `MAX_KEEPALIVE` 抬高的那行插在了 `evictIfNeeded` 已执行之后或作用域不对，检查插入位置。

- [ ] **Step 3: 提交**

```bash
git add internal/feature/datasource/ui/view.html
git commit -m "fix(ops-site/linked): iframe 保活池上限按站点数动态化，消除切站重载"
```

---

### Task 5: 承载页同步读缓存立即建 frame + 后台校准 + 刷新清缓存

**背景：** 当前 `view.html` 末尾是 `fetch(...).then(拿列表).then(loadSite)` 的串行链，iframe 的 `src` 必须等一个 await 才能赋值。上游 TTFB 实测 1.6~2.4s，越早发起越好。

**Files:**
- Modify: `internal/feature/datasource/ui/view.html`（末尾的 fetch 链改造 + `OPS_REFRESH_ACTIVE` 补清缓存）

**Interfaces:**
- Consumes: Task 2 的 `window.OpsPortalSites.readCache/fetch/clearCache/visible`；本文件既有 `loadSite(site)`、`showOverlay(title, desc)`、`pool`、`activeId`、`MAX_KEEPALIVE`（Task 4 已动态化）
- Produces: 无新导出符号。`window.OPS_REFRESH_ACTIVE` 签名不变（`() -> boolean`），供 `shell-nav.js` 刷新按钮调用。

- [ ] **Step 1: 抽出「拿到列表后」的公共逻辑**

`view.html` 末尾整段 `fetch("/f/datasource/api/linked/sites", ...)` 链（约第 208 行到文件末的 IIFE 收尾）替换为：

```javascript
  // applySites：拿到站点列表后的统一入口。首次调用（bootstrapped=false）负责选站建 frame
  // 并绑 TAB 委托；后台校准的二次调用只更新列表引用，不重建 frame——用户正在浏览的站点
  // 不能因为一次后台校准而重载。
  var allSites = [];
  var bootstrapped = false;

  function applySites(sites) {
    allSites = sites || [];
    var visible = window.OpsPortalSites.visible(allSites);
    MAX_KEEPALIVE = Math.max(MAX_KEEPALIVE, visible.length);

    if (bootstrapped) return;
    if (!visible.length) {
      showOverlay("暂无关联站点", "尚未配置任何上线的关联站点，请在「数据源设置」中添加或上线站点。");
      return;
    }
    bootstrapped = true;

    // 带 id 时允许精确命中任意站点（含下线，兼容旧链接）；无 id/无效 id 默认首个上线站点。
    var site = id
      ? allSites.filter(function (s) { return String(s.id) === String(id); })[0]
      : null;
    if (!site) site = visible[0];

    // TAB 点击切换：事件委托监听 shell-nav.js 渲染的 .ops-topbar-tabs。
    // 用 allSites 而非闭包快照查找，保证后台校准新增的站点也能点。
    document.addEventListener("click", function (e) {
      var tab = e.target && e.target.closest ? e.target.closest(".ops-topbar-tabs .ops-tab") : null;
      if (!tab) return;
      var tid = tab.getAttribute("data-id");
      var target = allSites.filter(function (s) { return String(s.id) === String(tid); })[0];
      if (target) loadSite(target);
    });

    loadSite(site);
  }

  // 首帧：命中长效缓存则同步建 frame，让 iframe src 在 DOM ready 当刻就赋值
  // （上游 TTFB 实测 1.6~2.4s，早发起一个 await 的时间就是净收益）。
  var cachedSites = window.OpsPortalSites.readCache("linked");
  if (cachedSites && cachedSites.length) applySites(cachedSites);

  // 无论是否命中缓存都后台校准一次：站点增删在本次进页即生效（TAB 由 shell-nav.js 重渲染，
  // 本处只更新 allSites 供点击查找）。未命中缓存时这次 fetch 就是首帧数据源。
  window.OpsPortalSites.fetch("linked").then(function (sites) {
    if (sites.length) applySites(sites);
    else if (!bootstrapped) showOverlay("站点服务暂不可用", "无法获取站点信息。");
  });
})();
```

注意：`OpsPortalSites.fetch` 内部的 `fetchPortalSites` 已用 try-catch 吞掉网络异常并返回 `[]`，所以这里不需要 `.catch`；`503` 同样会被 `fetchJSON` 的 `!r.ok` 判为 `null` → `[]`，走上面的 `showOverlay` 分支。原代码里区分 503 与其它错误的两条文案合并为一条「站点服务暂不可用」——差异对用户无意义，且缓存层不透传 status。

- [ ] **Step 2: 刷新按钮补清站点列表缓存**

`view.html` 的 `window.OPS_REFRESH_ACTIVE` 函数体内，在 `entry.frame.src = bustCacheURL(entry.baseSrc);` 之前插入：

```javascript
    // 清站点列表缓存并重新拉取：用户点刷新的意图包含「站点配置可能变了」。
    // 只清列表缓存，不清整池——清整池会把其它站点的登录态与滚动位置一起冲掉，
    // 代价远大于收益（用户已确认此语义）。
    window.OpsPortalSites.clearCache("linked");
    window.OpsPortalSites.fetch("linked").then(function (sites) {
      if (sites.length) applySites(sites);
    });
```

`applySites` 在 `bootstrapped=true` 后只更新 `allSites` 与 `MAX_KEEPALIVE`，不会重建任何 frame，符合「只刷当前站点」语义。

- [ ] **Step 3: 真浏览器验证**

`agent-browser` 打开 `/f/datasource/view`，Network 面板：

1. **缓存命中路径**：先正常进一次页（回写缓存），再硬刷新（Cmd+R）→ 确认 TAB 与首站 iframe 正常显示，控制台无报错；Network 里 `api/linked/sites` 请求存在（后台校准），但 iframe 的文档请求发起时间应不晚于它
2. **缓存未命中路径**：控制台 `window.OpsPortalSites.clearCache("linked")` 后硬刷新 → 确认仍正常显示（fetch 兜底）
3. **深链**：直接访问 `/f/datasource/view?id=7` → 落到「新加坡号池」
4. **无效 id**：访问 `/f/datasource/view?id=99999` → 回落首个上线站点，不白屏
5. **刷新语义**：点开 3 个站点，停在第 2 个，点顶栏刷新 → 只有第 2 个站点发新文档请求，第 1、3 个无新请求；`localStorage.getItem("ops-portal-sites:linked")` 被重新写入（ts 更新）
6. **空列表态**：在数据源设置页把全部 linked 站点下线（或临时清库前先备份 `data/datasource.db`），进承载页 → 显示「暂无关联站点」浮层。**验完必须恢复上线状态。** 若不便改数据，改用控制台 `window.OpsPortalSites.writeCache("linked", [])` + 硬刷新模拟，验完 `clearCache`

- [ ] **Step 4: 提交**

```bash
git add internal/feature/datasource/ui/view.html
git commit -m "perf(ops-site/linked): 承载页同步读缓存立即建 frame，刷新按钮清站点列表缓存"
```

---

### Task 6: 全量回归 + 反代压缩实测 + CHANGELOG

**Files:**
- Modify: `ops-site/CHANGELOG.md`

**Interfaces:**
- Consumes: Task 1-5 的全部改动
- Produces: 无代码产出。

- [ ] **Step 1: Go 全量测试**

Run: `go test ./...`
Expected: 全部 PASS。

- [ ] **Step 2: 反代压缩实测（Task 1 的真实环境验证）**

先确认本地 ops-site 在跑，取一个 http+IP 反代站点（如 id=3 中国主站）：

```bash
# 静态资源必须带 content-encoding: gzip
curl -s -D- -o /dev/null -H 'Accept-Encoding: gzip' -H 'Accept: text/css,*/*;q=0.1' \
  'http://127.0.0.1:3001/f/datasource/proxy/3/static/css/main.css' | grep -i 'content-encoding\|HTTP/'
```

资源路径要先在浏览器 Network 面板里找一个该站点真实存在的静态资源 URL，不要照抄上面的示例路径（404 响应可能不带压缩头，会误判）。

Expected: 响应含 `content-encoding: gzip`（改动前无此头）。

- [ ] **Step 3: HTML 注入未回归（Task 1 最大风险点）**

```bash
curl -s -H 'Accept-Encoding: gzip' -H 'Accept: text/html,*/*;q=0.8' \
  'http://127.0.0.1:3001/f/datasource/proxy/3/' | head -c 2000
```

Expected: 输出是**明文 HTML**（非乱码二进制），且含 runtime patch 脚本特征串（`__webpack_public_path__=` 或 `window.fetch=`）。若输出为乱码，说明 HTML 请求误走了保留 `Accept-Encoding` 的分支，`rewriteHTML` 正在对压缩字节做正则改写——必须回到 Task 1 修判据，否则线上 SPA 白屏。

再用 `agent-browser` 打开该站点的承载页 TAB，确认页面正常渲染、不白屏。

- [ ] **Step 4: 全量 feature 页冒烟（改了共享外壳的必要代价）**

`shell-nav.js` 与 `shell.css` 被全部 19 个 feature 页引入。用 `agent-browser` 逐个打开侧栏里当前账号可见的每个 feature 页，每页确认三件事：

1. 侧栏与顶栏正常渲染（无 FOUC 残留、无骨架占位卡住）
2. 浏览器控制台无 JS 报错
3. 顶栏 title 正确、TAB 按预期出现或不出现

重点关注 `datasource` 的四个 `OPS_EMBED_NO_CHROME` 子页（`operate` / `upstream` / `linked` / `ops-linked`）——它们跳过 chrome 渲染但仍加载 `shell-nav.js`，Task 2/3 的新代码必须不在这条分支上报错（新增的全局 TAB 逻辑在 `render()` 内，embed 分支不执行 `render()`，但 `OpsPortalSites` 的 IIFE 会执行，确认它无副作用）。

- [ ] **Step 5: 更新 CHANGELOG**

在 `ops-site/CHANGELOG.md` 顶部按现有格式追加条目（先读文件确认版本号与日期格式，沿用之，不要自造格式）。内容要点：

- 顶栏新增全局关联系统入口：有 `datasource` 权限的账号在任何页面都可直接点进各关联系统
- 关联系统承载页 iframe 保活池上限改为按站点数动态取值，修复站点数超 5 时切站重复加载
- 站点列表加本地长效缓存，进页首帧即可发起 iframe 加载；点顶栏刷新清缓存并重拉
- 关联站点反代仅对 HTML 请求禁用压缩，静态资源恢复 gzip 传输
- 已知限制：离开承载页再返回仍会重新加载（多页架构约束，根治需外壳 SPA 化，见 spec 第 3 部分）

- [ ] **Step 6: 提交**

```bash
git add CHANGELOG.md
git commit -m "docs(ops-site/linked): CHANGELOG 记录全局顶栏 TAB 与保活优化"
```

---

## 验收标准

| # | 判据 | 对应需求 |
|---|---|---|
| 1 | 有 `datasource` 权限的账号在任何 feature 页顶栏都能看到并点进关联系统 | 需求 1 |
| 2 | 无 `datasource` 权限的账号顶栏无 TAB | 需求 1 |
| 3 | 承载页内 9 个站点各点开一次后，互相切换无任何新文档请求 | 需求 2（痛点主因） |
| 4 | 点顶栏刷新只重载当前站点，其它站点保活不受影响，站点列表缓存被重建 | 需求 2 刷新语义 |
| 5 | 反代站点静态资源带 `content-encoding: gzip`，且 HTML 注入未回归、页面不白屏 | 首屏耗时 |
| 6 | `go test ./...` 全绿；19 个 feature 页控制台无报错 | 回归 |

**明确不在验收范围**：离开承载页去其它 feature 页再返回，iframe 仍会重载。这是 ops-site 多页架构的物理约束，Step 1 不解决，根治方案（外壳 SPA 化）见 spec 第 3 部分，待 Step 1 实际使用后另行评估立项。

