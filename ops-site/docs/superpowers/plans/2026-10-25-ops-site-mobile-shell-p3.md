# ops-site 移动端骨架与逐页改造（P3）实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 ops-site 的 24 个功能页在 390px 手机上可用——三层壳（顶栏 52 + 可选分段条 52 + 底部 tab 56）、六个底部 tab 入口、表格转卡片，PC 端（≥769px）渲染零变化。

**Architecture:** 新增一个无状态 `mhome` Feature 承载移动端首页网格（消费现有 `/api/nav`，权限自动继承）；底部 tab 栏与二级分段条作为全站共用外壳构件加进 `shell-nav.js`；表格卡片态下沉到 `shell-table.js`，由 `columns[].mobile` 标注主次，已接入 `OpsTable` 的页零改动受益。全部样式落在 `shell.css` 的 `@media (max-width:768px)` 块内。

**Tech Stack:** Go 1.22（`net/http.ServeMux`、`embed`）、vanilla JS（零构建链）、CSS 媒体查询、testify（`require`/`assert`）、agent-browser（移动端实测）

**Spec:** `docs/superpowers/specs/2026-10-25-ops-site-mobile-shell-p3-design.md`（P3 章节；路径相对 `ops-site/`）
**视觉真值:** `docs/superpowers/specs/mockups/mobile-_skeleton.html`（骨架基线，先读）、`mobile-userbalance.html`、`mobile-channel.html`

**Tier:** 2（`.aib-session-state.json` 的 `tier` 为 null，按 Tier 2 处理）

## Global Constraints

- **PC 零回归是硬验收标准**：所有移动端样式必须落在 `@media (max-width: 768px)` 内；≥769px 走现有代码路径，渲染与改造前逐页一致（沿用 2026-07-15 适配口径）。
- **铁律 5**：新增功能 = 新增一个实现 `Feature` 的包并在外壳注册。动横切外壳（`shell-nav.js` / `shell.css` / `server/`）须有充分理由并在该 task 中写明。
- **铁律 11**：禁用 `alert()` / `confirm()` / `prompt()`（含 `window.*` 形式）。确认走 `window.OpsUI.confirm(...)`，提示走 `OpsUI.toast(...)`。确认弹窗遮罩点击与 ESC **一律不关闭**，删除等不可逆操作传 `danger:true`。
- **铁律 12**：承载用户输入的模态禁止点遮罩关闭，只能经显式「取消」或右上角关闭键。
- **设计 token 不分叉**：色彩/字体/圆角一律用 `shell.css:2-16` 已有变量（`--bg` `--surface` `--border` `--border-soft` `--fg` `--fg-strong` `--fg-muted` `--fg-faint` `--accent` `--accent-hover` `--accent-soft`）。新增仅限移动端尺寸变量，命名前缀 `--m-`：`--m-topbar-h:52px`、`--m-subbar-h:52px`、`--m-tabbar-h:56px`、`--m-tap:40px`、`--m-gap:10px`、`--m-pad:12px`。
- **触控目标 ≥40px，验收必须用 `elementFromPoint` 实测真实命中高度，不能只看 CSS 声明值。** 祖先元素的 `overflow:hidden` 会裁掉 `::before` 外扩热区——骨架 mockup 开发中有两处（分段按钮、开关）CSS 看着达标但热区被裁，只有实测暴露。需保持小视觉的控件（开关胶囊）做法是：容器撑满 40px、视觉用 `::before` 居中绘制。
- **JSON 包**：Go 侧 marshal/unmarshal 一律走 `common/*` 包装（本子站 `internal/shell/server/server.go` 现用 `json.NewEncoder`，沿用该文件既有风格，不在本计划内改造）。
- **测试**：新增/改写的 Go 测试用 `github.com/stretchr/testify/require`（setup 与致命断言）+ `assert`（非致命值检查）。测试命令 `cd ops-site && go test ./...`。
- **本地验收环境**：`./ops-dev.sh up ops`（端口取 `.env` 的 `OPS_SITE_PORT`，默认 3002），收尾 `./ops-dev.sh down`。
- **品牌保护（根 CLAUDE.md Rule 5）**：页面标题、logo 文案等既有标识原样保留。

## Review Focus

spec 蕴含但无任务测试覆盖、最可能咬到使用者的五类输入／失效模式，按可能性排序。每条已把对应测试挂到拥有该代码的 task。

1. **mhome 自身会污染侧栏导航**：`visibleNav` 无排除机制，`s.nav` 由全部已挂载 feature 构成，mhome 未登记进 `featureGroup` 会落「其他」组，PC 侧栏凭空多一项「移动端首页」。→ 测试挂 Task 2。
2. **非超管用户打开移动端首页看到空白或越权入口**：首页网格消费 `/api/nav`，该接口按 `PermLevel` 过滤。只读用户必须看到入口但写按钮禁用；无任何权限的用户必须看到可理解的空态而非白屏。→ 测试挂 Task 3。
3. **子视图切换在某一侧接口 500 / 超时时整个 tab 卡死**：局部替换意味着一侧失败不该让另一侧也不可用，更不该把上次数据留在屏上造成误判（运维按旧数据做处置是真实伤害）。→ 测试挂 Task 5。
4. **窗口从手机宽度拖到桌面宽度（或横屏）时底部 tab 残留**：tab 栏由 JS 注入、CSS 控制显隐；若 JS 只在初始化时按 `matchMedia` 判断一次，跨断点后会留下错位的固定定位元素遮挡内容。→ 测试挂 Task 4。
5. **卡片态下未标注 `mobile` 的列被静默丢弃**：`columns[].mobile` 是新增可选字段，已有页面的 `columns` 全都没有它。缺省行为必须是「全部列进折叠区」而不是「只显示前两列、其余丢弃」——后者会让运维在手机上看不到关键字段却毫无察觉。→ 测试挂 Task 1。

---

## File Structure

| 文件 | 责任 | 动作 |
|---|---|---|
| `internal/shell/server/static/shell-table.js` | 共享表格组件，新增窄屏卡片态渲染 | 修改（现 79 行） |
| `internal/shell/server/static/shell-table-card.test.html` | 卡片态的浏览器内断言页（无 JS 测试框架，用自断言页 + agent-browser） | 新建 |
| `internal/feature/mhome/feature.go` | mhome Feature 契约实现（无状态，`Jobs()`/`Migrations()` 返回 nil） | 新建 |
| `internal/feature/mhome/embed.go` | `//go:embed ui/index.html` | 新建 |
| `internal/feature/mhome/ui/index.html` | 首页网格 + 总览条，消费 `/api/nav` | 新建 |
| `internal/shell/server/group.go` | 登记 mhome 的 nav 排除 | 修改 |
| `internal/shell/server/server.go` | nav 构建时跳过排除项 | 修改 |
| `internal/shell/server/nav_mhome_test.go` | mhome 不入侧栏 + 权限过滤的断言 | 新建 |
| `cmd/ops-site/serve.go` | 注册 mhome Feature | 修改（`:50-68` 列表） |
| `internal/shell/server/static/shell.css` | 移动端块扩写：底部 tab、分段条、首页网格、系统网格 | 修改（`@media` 块在 `:283-333`） |
| `internal/shell/server/static/shell-nav.js` | 底部 tab 渲染 + 跨断点响应 + 子视图切换 | 修改（现 ~27KB） |
| `internal/feature/userbalance/ui/index.html` + `app.js` | 裸 `<table>` 迁 `OpsTable`，获得卡片态 | 修改 |
| `internal/feature/chquality/ui/index.html` | `.layout.drill` 窄屏折叠 | 修改（`:22`） |
| `internal/feature/modeltest/ui/index.html` | `.layout` 窄屏折叠 | 修改（`:8`） |
| `internal/feature/dashboard/ui/index.html` | `.health-card` 溢出修正 | 修改 |

**模块深度说明（codebase-design 词汇）**：

- `shell-table.js` 的卡片态是**深模块**：接口只增加一个可选字段 `columns[].mobile`，内部承担「三层卡片 DOM 结构 + 折叠交互 + 空态」全部行为。deletion test——若把它内联回各页，24 个页面各写一遍卡片 DOM，复杂度是被搬走而非消除，故该保留。
- mhome 是**浅但正当的模块**：它本身只是「拉 `/api/nav` 渲染网格」，但它是铁律 5 要求的形态（新增功能必须是 Feature），且它的 seam 价值在于——未来首页要加总览数据、快捷操作，都在这个包内扩，不碰外壳。
- 底部 tab 放 `shell-nav.js` 而非 mhome：它是**全站共用外壳构件**（6 个 tab 在每一页都要出现）。放单个 feature 里会导致 24 个页面各自引入，locality 反而更差。这是本计划唯一动横切外壳的正当理由。

---

## Task 1: `shell-table.js` 卡片态

**Files:**
- Modify: `internal/shell/server/static/shell-table.js`
- Test: `internal/shell/server/static/shell-table-card.test.html`（新建，浏览器内自断言页）

**Interfaces:**
- Consumes: 无（最底层）
- Produces: `OpsTable.render(mount, opts)` 的 `opts.columns[]` 新增可选字段 `mobile`，取值 `"primary"` | `"secondary"` | `"fold"`；缺省视为 `"fold"`。窄屏（`matchMedia("(max-width:768px)")` 命中）时渲染卡片，否则维持现有 `<table>` 输出不变。`OpsTable.esc(s)` 签名不变。

卡片结构（与 `mobile-channel.html` 的 `.m-card` 一致）：`primary` 列进 `.ops-card-top`（首列为标题、次列为右侧数值），`secondary` 列进 `.ops-card-meta` 徽章行，`fold` 列进 `.ops-card-detail` 折叠区（点「详情」展开）。

- [ ] **Step 1: 写失败测试**

新建 `internal/shell/server/static/shell-table-card.test.html`：引入 `shell-table.js`，内联一组 `columns`/`rows`，用 `window.__RESULTS__` 收集断言结果（`[{name, pass, detail}]`），页面渲染后把 JSON 挂到 `window.__RESULTS__`。四个断言：

```javascript
// t1_wide_unchanged: 宽屏仍渲染 table（断言 mount.querySelector("table") 非 null）
// t2_narrow_renders_card: 窄屏渲染卡片（断言 .ops-card-top 存在、table 为 null）
// t3_mobile_layering: mobile:"primary"/"secondary"/"fold" 三类分别落到
//   .ops-card-top / .ops-card-meta / .ops-card-detail
// t4_missing_mobile_all_fold: columns 全不带 mobile 时，
//   渲染出的卡片里每一列的 title 与值都能在 DOM 中找到（一列不丢）
//   —— 这条是 Review Focus #5，缺省必须是「全进折叠」而非「只留前两列」
```

- [ ] **Step 2: 跑测试确认失败**

```bash
cd ops-site/internal/shell/server/static
agent-browser set device "iPhone 12"
agent-browser open "file://$PWD/shell-table-card.test.html"
agent-browser wait --load networkidle
agent-browser eval 'JSON.stringify(window.__RESULTS__)'
```

Expected: `t2`/`t3`/`t4` 为 `pass:false`（卡片态未实现）；`t1` 应已 pass（现有 table 行为）。

- [ ] **Step 3: 在 `shell-table.js` 实现卡片态**

在现有 `render(mount, opts)` 内分流：窄屏走新增的卡片渲染路径，宽屏保持现有 `<div class="ops-card">{head}<table>...` 输出**逐字节不变**（PC 零回归）。

行为约束（不锁实现）：
- 窄屏判定用 `matchMedia("(max-width: 768px)")`，与 `shell.css` 的断点同值。
- `mobile` 缺省时该列进折叠区——**绝不丢列**。
- `render` 返回值与副作用维持现状（写 `host.innerHTML`）。
- 折叠交互用事件委托绑在 `host` 上，不给每张卡片单独绑，避免重渲染后监听泄漏。
- 卡片 DOM 的 class 命名与 `mobile-channel.html` 的 `.m-card*` 对齐，但前缀改 `ops-card*` 以与全站公共样式一致（mockup 的 `m-` 前缀仅为原型隔离）。

- [ ] **Step 4: 跑测试确认通过**

同 Step 2 命令。Expected: 四个断言全 `pass:true`。

补一条真实页面回归（channel 已走 `OpsTable`，应零改动受益）：

```bash
cd ops-site && ./ops-dev.sh up ops   # 等端口就绪
agent-browser set device "iPhone 12"
agent-browser open "http://localhost:3002/f/channel/"
agent-browser wait --load networkidle
agent-browser eval 'JSON.stringify({cards:document.querySelectorAll(".ops-card-top").length, table:!!document.querySelector("#tableMount table"), ovf:document.documentElement.scrollWidth-document.documentElement.clientWidth})'
```

Expected: `cards > 0`、`table === false`、`ovf === 0`。

- [ ] **Step 5: 宽屏零回归验证**

```bash
agent-browser set viewport 1280 900
agent-browser open "http://localhost:3002/f/channel/"
agent-browser wait --load networkidle
agent-browser eval 'JSON.stringify({table:!!document.querySelector("#tableMount table"), cards:document.querySelectorAll(".ops-card-top").length, cols:document.querySelectorAll("#tableMount thead th").length})'
```

Expected: `table === true`、`cards === 0`、`cols === 10`（channel 的 10 列）。

- [ ] **Step 6: Commit**

```bash
git add internal/shell/server/static/shell-table.js internal/shell/server/static/shell-table-card.test.html
git commit -m "feat(ops-site): shell-table 支持窄屏卡片态，columns 新增 mobile 字段"
```

---

## Task 2: mhome Feature 骨架 + nav 排除

**Files:**
- Create: `internal/feature/mhome/feature.go`、`internal/feature/mhome/embed.go`、`internal/feature/mhome/ui/index.html`（本 task 先放最小可渲染骨架，网格在 Task 3）
- Modify: `internal/shell/server/group.go`、`internal/shell/server/server.go`、`cmd/ops-site/serve.go`
- Test: `internal/shell/server/nav_mhome_test.go`（新建）

**Interfaces:**
- Consumes: `shell.Feature` 接口（`internal/shell/feature.go:16`）、`shell.Router`、`shell.Deps`
- Produces: `mhome.NewFeature() *mhome.Feature`，`ID()` 返回 `"mhome"`，`Title()` 返回 `"移动端首页"`，`Jobs()`/`Migrations()` 返回 nil，`Mount` 在 `/f/mhome/` 挂 `GET /`。`group.go` 导出（包内）`navExcluded(id string) bool`，mhome 为 true。

**为什么要动 `server.go`（铁律 5 例外理由）**：`visibleNav` 按 `s.nav` 过滤，而 `s.nav` 由全部已挂载 feature 构成，没有排除机制。mhome 是移动端入口页，不该出现在 PC 侧栏。不加排除，PC 侧栏会凭空多一项——这是 Review Focus #1。改动面限于 nav 构建处跳过排除项，不碰鉴权与路由。

- [ ] **Step 1: 写失败测试**

新建 `internal/shell/server/nav_mhome_test.go`，沿用 `nav_test.go` 的 `authedGet` 范式：

```go
// TestNavExcludesMobileHome 验证 mhome 已挂载但不出现在 /api/nav 与 /api/features。
// mhome 是移动端入口页，混进 PC 侧栏会多一项无意义导航（Review Focus #1）。
func TestNavExcludesMobileHome(t *testing.T) {
    // 构 Server：features 含 mhome.NewFeature() 与一个普通 feature
    // GET /api/nav → 断言所有 group 的 items 里不含 id=="mhome"
    // GET /api/features → 同样不含
    // 但 GET /f/mhome/ → 200（路由仍挂载）
}

// TestMobileHomeMounted 验证 mhome 路由可达且返回 HTML。
func TestMobileHomeMounted(t *testing.T) {
    // GET /f/mhome/ → 200，Content-Type 含 text/html
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd ops-site && go test ./internal/shell/server/ -run 'TestNavExcludesMobileHome|TestMobileHomeMounted' -v`
Expected: 编译失败（`mhome` 包不存在）。

- [ ] **Step 3: 创建 mhome 包**

`internal/feature/mhome/feature.go` 以 `internal/feature/chquality/feature.go` 为模板（最薄的无状态 feature）：`Feature struct{}`、`NewFeature()`、四个契约方法、`Mount` 挂 `GET /` 写 `indexHTML`。

`internal/feature/mhome/embed.go` 照 `chquality/embed.go`：`//go:embed ui/index.html` + `var indexHTML []byte`。

`internal/feature/mhome/ui/index.html` 本 task 只需最小骨架：`<!DOCTYPE html>` + viewport meta + 引 `/static/shell.css` 与 `/static/shell-nav.js` + `<body class="ops-shell">` + 空 `<main class="ops-main">` + `window.OPS_ACTIVE='mhome'`。网格在 Task 3 填。

- [ ] **Step 4: 实现 nav 排除**

在 `internal/shell/server/group.go` 加 `navExcluded(id string) bool`——用一个与 `featureGroup` 并列的 map 登记不进侧栏的 feature id，mhome 为其首个成员。在 `server.go` 构建 `s.nav` 的位置跳过 `navExcluded` 为 true 的项。

约束：排除只影响 nav 列表，**不影响路由挂载与 authz**（`/f/mhome/` 仍过 `Auth.Require` + `authzGate`）。

- [ ] **Step 5: 注册 Feature**

在 `cmd/ops-site/serve.go` 的 feature 列表（`:50-68`）加 `mhome.NewFeature()`，并补 import。

- [ ] **Step 6: 跑测试确认通过**

Run: `cd ops-site && go test ./internal/shell/server/ -run 'TestNavExcludesMobileHome|TestMobileHomeMounted' -v`
Expected: PASS

Run: `cd ops-site && go test ./...`
Expected: 全绿（既有 `nav_test.go` / `nav_level_test.go` / `group_test.go` 不得被打破——`group_test.go` 断言分组全覆盖，mhome 若被它扫到需同步）。

- [ ] **Step 7: Commit**

```bash
git add internal/feature/mhome/ internal/shell/server/group.go internal/shell/server/server.go internal/shell/server/nav_mhome_test.go cmd/ops-site/serve.go
git commit -m "feat(ops-site): 新增 mhome 移动端首页 Feature，排除出 PC 侧栏导航"
```

---

## Task 3: 首页网格（消费 `/api/nav`）

**Files:**
- Modify: `internal/feature/mhome/ui/index.html`
- Modify: `internal/shell/server/static/shell.css`（首页网格样式，`@media` 块内）
- Test: `internal/shell/server/nav_mhome_test.go`（追加权限用例）

**Interfaces:**
- Consumes: Task 2 的 mhome 骨架；现有 `GET /api/nav` 返回 `[{group, order, items:[{id,title,path,level}]}]`（`server.go:325` `handleNav`，已按 `group.go` 7 分组聚合、已过 `visibleNav` 权限过滤、已注入 `datasource-monitor` 虚拟项）
- Produces: 无（叶子页面）

**权限自动继承**：网格直接渲染 `/api/nav` 返回的分组与条目，不自行判权。`level === "read"` 的项正常可点（进去后页面自己禁用写按钮）。

- [ ] **Step 1: 写失败测试**

在 `nav_mhome_test.go` 追加：

```go
// TestNavFiltersByPermForMobileHome 验证只读用户从 /api/nav 拿到的项带 level=read，
// 无任何权限的用户拿到空数组而非 500——首页网格据此渲染空态而非白屏（Review Focus #2）。
func TestNavFiltersByPermForMobileHome(t *testing.T) {
    // 构带 Authz 的 Server，造一个对 channel 仅 read 的普通用户
    // GET /api/nav（该用户 cookie）→ channel 项 level=="read"
    // 另造一个无任何 perm 的用户 → 返回 200 且 groups 为空（或各组 items 为空），不是 500
}
```

- [ ] **Step 2: 跑测试确认失败／通过**

Run: `cd ops-site && go test ./internal/shell/server/ -run TestNavFiltersByPermForMobileHome -v`
Expected: 若 `handleNav` 已正确处理空权限则直接 PASS（此为回归锁）；若返回 500 或 `null` 则 FAIL，在 Step 3 修。

- [ ] **Step 3: 实现首页网格**

`mhome/ui/index.html` 内联 JS：`fetch('/api/nav')` → 按返回顺序渲染分组标题 + 4 列图标网格。视觉对齐 `mobile-_skeleton.html` 的视图①（`.m-sec-hd` + `.m-grid`，实现时类名改 `ops-mgrid*` 前缀）。

行为约束：
- 分组与排序**完全由 `/api/nav` 决定**，前端不重排、不硬编码分组名。
- 图标映射用一个 `id -> emoji` 常量表；未登记的 id 落一个默认图标，**不得因此不渲染该项**（新增 feature 时首页必须自动出现）。
- 空数组渲染可理解空态（文案含「暂无可访问的功能」+ 提示联系管理员），不是白屏。
- `fetch` 失败时显示错误态 + 重试按钮，不静默空白。

`shell.css` 的 `@media` 块内加网格样式，沿用 `--m-*` 与既有色彩变量。

- [ ] **Step 4: 实测验收**

```bash
cd ops-site && ./ops-dev.sh up ops
agent-browser set device "iPhone 12"
agent-browser open "http://localhost:3002/f/mhome/"
agent-browser wait --load networkidle
agent-browser eval '(()=>{const hitH=(el)=>{const b=el.getBoundingClientRect(),cx=b.left+b.width/2;let t=b.top,bo=b.bottom;for(let y=b.top;y>b.top-14;y--){const e=document.elementFromPoint(cx,y);if(e===el||el.contains(e))t=y;else break;}for(let y=b.bottom;y<b.bottom+14;y++){const e=document.elementFromPoint(cx,y);if(e===el||el.contains(e))bo=y;else break;}return Math.round(bo-t);};const items=[...document.querySelectorAll(".ops-mgrid a")];return JSON.stringify({items:items.length,groups:document.querySelectorAll(".ops-msec-hd").length,ovf:document.documentElement.scrollWidth-document.documentElement.clientWidth,tap_lt40:items.filter(a=>hitH(a)<40).length});})()'
```

Expected: `items >= 16`、`groups >= 4`、`ovf === 0`、`tap_lt40 === 0`。

- [ ] **Step 5: 跑全量测试**

Run: `cd ops-site && go test ./...`
Expected: 全绿

- [ ] **Step 6: Commit**

```bash
git add internal/feature/mhome/ui/index.html internal/shell/server/static/shell.css internal/shell/server/nav_mhome_test.go
git commit -m "feat(ops-site): 移动端首页功能入口网格，消费 /api/nav 继承权限"
```

---

## Task 4: 底部 tab 栏 + 跨断点响应

**Files:**
- Modify: `internal/shell/server/static/shell-nav.js`
- Modify: `internal/shell/server/static/shell.css`
- Test: `internal/shell/server/static/shell-nav-tabbar.test.html`（新建，自断言页）

**Interfaces:**
- Consumes: 现有 `shell-nav.js` 的 `matchMedia` 分支与 `window.OPS_ACTIVE`
- Produces: 窄屏时在每页注入 `.ops-tabbar`（6 个 `<a>`）。tab 定义为模块内常量数组，每项 `{key, label, icon, href, badgeFrom}`，六项依次：

| key | label | href |
|---|---|---|
| `mhome` | 首页 | `/f/mhome/` |
| `bigscreen` | 大屏 | 无（置灰，点击 `OpsUI.toast('数据大屏开发中')`） |
| `balance` | 余额 | `/f/datasource/monitor` |
| `errors` | 报错 | `/f/errmon/` |
| `monitor` | 监控 | 监控聚合页（Task 6） |
| `linked` | 系统 | `/f/datasource/linked` |

**为什么放 `shell-nav.js`（铁律 5 例外理由）**：底部 tab 是全站共用外壳构件，24 个页面每页都要出现。放单个 feature 会导致各页重复引入，locality 更差。改动收在窄屏分支内，PC 路径零字节变化。

- [ ] **Step 1: 写失败测试**

新建 `shell-nav-tabbar.test.html`，`window.__RESULTS__` 收集：

```javascript
// t1_narrow_injects_tabbar: 窄屏注入 .ops-tabbar，6 个 <a>
// t2_wide_no_tabbar: 宽屏不注入（或 display:none），且不占据布局高度
// t3_active_from_OPS_ACTIVE: window.OPS_ACTIVE 命中的 tab 带 .active
// t4_cross_breakpoint_cleanup: 宽→窄→宽 三次 matchMedia 变更后，
//   宽屏态下 .ops-tabbar 的 getBoundingClientRect().height === 0
//   —— 这条是 Review Focus #4，防跨断点残留固定定位元素遮挡内容
// t5_bigscreen_no_dead_link: 大屏 tab 的 href 不是会 404 的真实路径
```

- [ ] **Step 2: 跑测试确认失败**

```bash
cd ops-site/internal/shell/server/static
agent-browser set device "iPhone 12"
agent-browser open "file://$PWD/shell-nav-tabbar.test.html"
agent-browser wait --load networkidle
agent-browser eval 'JSON.stringify(window.__RESULTS__)'
```

Expected: `t1`/`t3`/`t4`/`t5` FAIL。

- [ ] **Step 3: 实现底部 tab**

在 `shell-nav.js` 构建外壳的位置追加 tab 栏注入。行为约束：
- 显隐由 CSS 媒体查询负责（`.ops-tabbar { display:none }` + `@media` 内 `display:grid`），**不靠 JS 增删 DOM**——避免跨断点残留（Review Focus #4）。JS 只负责注入一次和设置 `.active`。
- 内容区需为 tab 栏留出底部空间：`@media` 内给 `.ops-main` 加 `padding-bottom`，值等于 `--m-tabbar-h` 加安全区（`env(safe-area-inset-bottom)`）。
- `.active` 由 `window.OPS_ACTIVE` 匹配；无匹配时不高亮任何项（不默认高亮首页，避免误导当前位置）。
- 大屏 tab 置灰（`opacity:.45`）且点击走 `OpsUI.toast`，**不跳 404**。
- 六项等分 `grid-template-columns: repeat(6, 1fr)`（390px 下每格 65px，已在骨架 mockup 实测文字无截断、角标不越界）。

- [ ] **Step 4: 跑测试确认通过**

同 Step 2 命令。Expected: 五条全 PASS。

- [ ] **Step 5: 全站抽查 + PC 零回归**

```bash
cd ops-site && ./ops-dev.sh up ops
agent-browser set device "iPhone 12"
for p in channel errmon dashboard userbalance mhome; do
  agent-browser open "http://localhost:3002/f/$p/"; agent-browser wait --load networkidle
  agent-browser eval 'JSON.stringify({tabs:document.querySelectorAll(".ops-tabbar a").length, ovf:document.documentElement.scrollWidth-document.documentElement.clientWidth})'
done
agent-browser set viewport 1280 900
agent-browser open "http://localhost:3002/f/channel/"; agent-browser wait --load networkidle
agent-browser eval 'JSON.stringify({tabbar_h:document.querySelector(".ops-tabbar")?Math.round(document.querySelector(".ops-tabbar").getBoundingClientRect().height):0, sidebar_w:Math.round(document.querySelector(".ops-sidebar").getBoundingClientRect().width)})'
```

Expected: 窄屏五页均 `tabs === 6`、`ovf === 0`；宽屏 `tabbar_h === 0`、`sidebar_w === 240`。

- [ ] **Step 6: Commit**

```bash
git add internal/shell/server/static/shell-nav.js internal/shell/server/static/shell.css internal/shell/server/static/shell-nav-tabbar.test.html
git commit -m "feat(ops-site): 移动端底部 tab 栏，CSS 控显隐防跨断点残留"
```

---

## Task 5: 二级分段条 + 子视图局部替换

**Files:**
- Modify: `internal/shell/server/static/shell-nav.js`
- Modify: `internal/shell/server/static/shell.css`
- Test: `internal/shell/server/static/shell-nav-subview.test.html`（新建，自断言页，`fetch` 打桩）

**Interfaces:**
- Consumes: Task 4 的 tab 栏；Task 1 的 `OpsTable.render` 卡片态
- Produces: `window.OpsSubview.init({tabKey, views})` —— `views` 为 `[{label, api, badgeKey, render}]`，渲染 52px 分段条并在切换时 `fetch(api)` → 调对应 `render` 换内容区。左项为默认。

三个可切换 tab 的子视图（API 全部已存在，零新建）：

| tab | 子视图（左为默认） | API |
|---|---|---|
| 余额 | 渠道余额 / 用户余额 | `/f/datasource/api/upstream/targets` · `/f/userbalance/api/watches` |
| 报错 | 报错监控 / 延迟预警 | `/f/errmon/api/events` · `/f/latmon/api/events` |
| 监控 | 模型智力 / 可用性 | 外站 iframe（Task 6） |

- [ ] **Step 1: 写失败测试**

新建 `shell-nav-subview.test.html`，打桩 `window.fetch`：

```javascript
// t1_renders_segbar: 分段条渲染，按钮数 === views.length，左项带 .on
// t2_switch_calls_api: 点第二项 → fetch 收到第二个 view 的 api
// t3_tap_target_40: 分段按钮真实命中高度 ≥40（elementFromPoint 实测，
//   不是 CSS 声明值 —— 全局约束要求）
// t4_api_500_shows_error_not_stale: 首项加载成功后切到第二项，
//   第二项 fetch 返回 500 → 内容区显示错误态，
//   且首项的数据不得残留在屏上（Review Focus #3：运维按旧数据处置是真实伤害）
// t5_api_500_other_view_still_usable: 承 t4，切回首项仍能正常加载
```

- [ ] **Step 2: 跑测试确认失败**

```bash
cd ops-site/internal/shell/server/static
agent-browser set device "iPhone 12"
agent-browser open "file://$PWD/shell-nav-subview.test.html"
agent-browser wait --load networkidle
agent-browser eval 'JSON.stringify(window.__RESULTS__)'
```

Expected: 五条全 FAIL（`OpsSubview` 未定义）。

- [ ] **Step 3: 实现 `OpsSubview`**

行为约束：
- 分段条高度 **52px**，内层按钮净高 ≥40px。**不用 `::before` 外扩热区**——分段条需 `overflow:hidden` 做圆角裁剪，会把伪元素外扩裁掉（骨架 mockup 实测 `elementFromPoint` 命中高度等于视觉高度）。直接给足高度。
- 切换时先清空内容区再渲染，**任何失败路径都不得留下上一个子视图的数据**。
- 失败态含错误摘要 + 重试按钮；一侧失败不影响另一侧可用。
- 切换不改 URL 层级（不 pushState），刷新回默认子视图——与 tab 语义一致。
- 有分段条时内容区高度扣除 `--m-subbar-h`（骨架实测：壳 104px / 16%）。

- [ ] **Step 4: 跑测试确认通过**

同 Step 2。Expected: 五条全 PASS。

- [ ] **Step 5: 真实页面接线验收**

把余额与报错两个 tab 接到 `OpsSubview`，然后：

```bash
cd ops-site && ./ops-dev.sh up ops
agent-browser set device "iPhone 12"
agent-browser open "http://localhost:3002/f/datasource/monitor"; agent-browser wait --load networkidle
agent-browser eval 'JSON.stringify({seg:document.querySelectorAll(".ops-subseg button").length, shell:Math.round(document.querySelector(".ops-topbar").getBoundingClientRect().height)+Math.round(document.querySelector(".ops-subbar").getBoundingClientRect().height), ovf:document.documentElement.scrollWidth-document.documentElement.clientWidth})'
agent-browser click ".ops-subseg button:nth-child(2)"; agent-browser wait --load networkidle
agent-browser eval 'document.querySelectorAll(".ops-card-top,.ops-empty").length > 0'
```

Expected: `seg === 2`、`shell` 约 104、`ovf === 0`；切换后内容非空。

- [ ] **Step 6: Commit**

```bash
git add internal/shell/server/static/shell-nav.js internal/shell/server/static/shell.css internal/shell/server/static/shell-nav-subview.test.html
git commit -m "feat(ops-site): 二级分段条与子视图局部替换，失败态不留陈旧数据"
```

---

## Task 6: 监控 tab 外站内嵌 + 系统图标网格

**Files:**
- Modify: `internal/feature/mhome/ui/index.html`（或新增 `ui/monitor.html`，由实现者按 mhome 包内组织决定）
- Modify: `internal/feature/datasource/ui/linked.html`（移动端图标网格分支）
- Modify: `internal/shell/server/static/shell.css`

**Interfaces:**
- Consumes: Task 5 的 `OpsSubview`；现有 `linked_proxy.go` 的 iframe 反代（`internal/feature/datasource/linked_proxy.go:25`，已含 SSRF 白名单与混合内容处理）；现有 `GET /f/datasource/api/linked/sites`
- Produces: 无（叶子视图）

- [ ] **Step 1: 实现监控 tab 两个外站子视图**

两个子视图分别内嵌 `cctest.lingmiaoai.com`（模型智力，默认）与其 `/availability`（可用性），**经 `linked_proxy` 反代**，不裸 iframe 公网地址。

行为约束：
- 两站须先登记进关联站点表（走现有 `/f/datasource/linked` 管理页），由 `linked_proxy` 的白名单放行——**不在代码里硬编码外站地址**（铁律 6：寻址单一来源）。
- 顶栏提供「↗ 新窗口」逃生门：外站自身的移动端适配不属 ops-site 范围，窄屏体验不佳时用户可跳出。
- iframe 加载失败（反代不可达 / 站点未登记）显示可理解错误态 + 逃生门，不白屏。

- [ ] **Step 2: 实现系统图标网格**

`linked.html` 窄屏分支改 3 列图标网格直接跳转，**不沿用 PC 的 iframe 标签页机制**——窄屏里 iframe 套 iframe 无可用性。图标与底色复用 `linked_icon.go` 的规则（与 PC 同源），站点列表取自 `/f/datasource/api/linked/sites`。

- [ ] **Step 3: 实测验收**

```bash
cd ops-site && ./ops-dev.sh up ops
agent-browser set device "iPhone 12"
agent-browser open "http://localhost:3002/f/datasource/linked"; agent-browser wait --load networkidle
agent-browser eval 'JSON.stringify({cards:document.querySelectorAll(".ops-sysgrid a").length, ovf:document.documentElement.scrollWidth-document.documentElement.clientWidth, iframe:document.querySelectorAll("iframe").length})'
```

Expected: `cards > 0`、`ovf === 0`、`iframe === 0`（窄屏不套 iframe）。

- [ ] **Step 4: 跑全量测试**

Run: `cd ops-site && go test ./...`
Expected: 全绿

- [ ] **Step 5: Commit**

```bash
git add internal/feature/mhome/ui/ internal/feature/datasource/ui/linked.html internal/shell/server/static/shell.css
git commit -m "feat(ops-site): 监控 tab 外站内嵌与系统图标网格移动视图"
```

---

## Task 7: userbalance 迁 `OpsTable`

**Files:**
- Modify: `internal/feature/userbalance/ui/index.html`（`:115` 的裸 `<table>`、`:84-108` 的筛选栏）
- Modify: `internal/feature/userbalance/ui/app.js`（`:166` 的 `<tr>` 拼接、`:178` 的 `#tbody` 写入）

**Interfaces:**
- Consumes: Task 1 的 `OpsTable.render` 与 `columns[].mobile`；Task 5 的 `OpsSubview`
- Produces: 无（叶子页面）

该页现为手写 `<table>` 且**未引 `shell-table.js`**，走不通「公共卡片态按需启用」。迁 `OpsTable` 后自动获得卡片态。

九列的 `mobile` 标注（依 `mobile-userbalance.html` 的三层卡片）：

| 列 | key | mobile |
|---|---|---|
| 对象 | `name` | `primary` |
| 剩余额度 | `balance` | `primary` |
| 类型 | `kind` | `secondary` |
| 站点 | `station` | `secondary` |
| 状态 | 徽章列 | `secondary` |
| 已用 | `used` | `fold` |
| 生效阈值 | `threshold` | `fold` |
| 过期时间 | `expire` | `fold` |
| 监控（操作） | 操作列 | `secondary` |

- [ ] **Step 1: 迁 `OpsTable`**

`index.html` 引 `/static/shell-table.js`，`<table>` 换挂载点 `<div id="tableMount">`。`app.js` 的行拼接改 `OpsTable.render('#tableMount', {columns, rows, title, empty, rowKey})`，每列的 `render` 保留现有单元格 HTML 构造逻辑（含 `balHtml`、`expireCell`、徽章、`ackAlerts` 按钮）。

约束：
- 表头排序（`.sortable` + `data-k`）现有行为必须保留——`columns` 需承载排序键，排序交互逻辑留在页内。
- 写操作按钮的 `data-ops-write` 属性必须随 `render` 保留（authz 前端禁用依赖它）。
- 筛选栏窄屏收进底部抽屉（视觉见 `mobile-userbalance.html`），抽屉为**表单型模态，点遮罩不关闭**（铁律 12），只能点「取消」。

- [ ] **Step 2: 宽屏零回归验证**

```bash
cd ops-site && ./ops-dev.sh up ops
agent-browser set viewport 1280 900
agent-browser open "http://localhost:3002/f/userbalance/"; agent-browser wait --load networkidle
agent-browser eval 'JSON.stringify({cols:document.querySelectorAll("#tableMount thead th").length, sortable:document.querySelectorAll("#tableMount th.sortable").length, write_btns:document.querySelectorAll("[data-ops-write]").length})'
```

Expected: `cols === 9`、`sortable === 6`（现有 6 个可排序列）、`write_btns` 与改造前一致。

- [ ] **Step 3: 窄屏卡片态验收**

```bash
agent-browser set device "iPhone 12"
agent-browser open "http://localhost:3002/f/userbalance/"; agent-browser wait --load networkidle
agent-browser eval '(()=>{const hitH=(el)=>{const b=el.getBoundingClientRect(),cx=b.left+b.width/2;let t=b.top,bo=b.bottom;for(let y=b.top;y>b.top-14;y--){const e=document.elementFromPoint(cx,y);if(e===el||el.contains(e))t=y;else break;}for(let y=b.bottom;y<b.bottom+14;y++){const e=document.elementFromPoint(cx,y);if(e===el||el.contains(e))bo=y;else break;}return Math.round(bo-t);};const btns=[...document.querySelectorAll("button,a,input,select")].filter(e=>e.getBoundingClientRect().height>0);return JSON.stringify({cards:document.querySelectorAll(".ops-card-top").length, table:!!document.querySelector("#tableMount table"), ovf:document.documentElement.scrollWidth-document.documentElement.clientWidth, tap_lt40:btns.filter(e=>hitH(e)<40).length});})()'
```

Expected: `cards > 0`、`table === false`、`ovf === 0`、`tap_lt40 === 0`。

- [ ] **Step 4: 铁律 11/12 检查**

```bash
grep -nE "(^|[^.a-zA-Z])(alert|confirm|prompt)\(" internal/feature/userbalance/ui/*.html internal/feature/userbalance/ui/*.js
```

Expected: 无输出（零原生弹窗）。另人工确认筛选抽屉点遮罩不关闭。

- [ ] **Step 5: Commit**

```bash
git add internal/feature/userbalance/ui/
git commit -m "refactor(ops-site): userbalance 迁 OpsTable，窄屏获得卡片态"
```

---

## Task 8: 逐页订正 + 32px 豁免撤销

**Files:**
- Modify: `internal/feature/chquality/ui/index.html`（`:22`）
- Modify: `internal/feature/modeltest/ui/index.html`（`:8`）
- Modify: `internal/feature/dashboard/ui/index.html`（`.health-card` 溢出）
- Modify: `internal/shell/server/static/shell.css`（`:331` 的 32px 豁免）

**Interfaces:**
- Consumes: 前序 task 的全部外壳构件
- Produces: 无

- [ ] **Step 1: 双列折叠（两条处方，注意特异性）**

- `chquality`：**必须针对 `.layout.drill`**。该页 `.layout` 基线本就是 `1fr`（`:21`），双列来自 JS 在 `:170` 动态加的 `.drill` class。写 `.layout`（特异性 0,1,0）盖不住 `.layout.drill`（0,2,0），不生效。
- `modeltest`：针对 `.layout`（`:8` 的 `380px 1fr`）即可。

- [ ] **Step 2: dashboard 溢出修正**

实测 `scrollWidth=449` 超视口 59px，溢出源为 `.ops-tab` 外溢（`right=1072`）与 `.health-card`（`right=449`）。TAB 条交由 Task 4/5 的分段条范式承接；本步只修 `.health-card` 窄屏宽度。

- [ ] **Step 3: 撤销 32px 豁免**

`shell.css:331` 现为 `.ops-btn-sm, .ops-win-btn, .ops-tab { min-height: 32px; }`。改为 40px，或移除该行让其继承 `:330` 的 `button, .ops-btn { min-height: 40px }`。实现者择一。

- [ ] **Step 4: 三档宽度逐页巡检**

```bash
cd ops-site && ./ops-dev.sh up ops
agent-browser set device "iPhone 12"
for p in dashboard channel errmon latmon userbalance chquality modeltest logaggr tokenaggr logdegrade logsync datasource sqltpl alert benchmark mhome; do
  agent-browser open "http://localhost:3002/f/$p/" >/dev/null 2>&1; agent-browser wait --load networkidle >/dev/null 2>&1
  echo -n "$p: "; agent-browser eval 'document.documentElement.scrollWidth-document.documentElement.clientWidth' 2>/dev/null
done
```

Expected: 每页输出 `0`。`datasource` 的 4 个 `OPS_EMBED_NO_CHROME` iframe 子页按 followups 记录本就不渲染外壳，不在枚举内。

- [ ] **Step 5: PC 零回归终验**

```bash
agent-browser set viewport 1280 900
for p in dashboard channel errmon userbalance chquality modeltest; do
  agent-browser open "http://localhost:3002/f/$p/" >/dev/null 2>&1; agent-browser wait --load networkidle >/dev/null 2>&1
  echo -n "$p: "; agent-browser eval 'JSON.stringify({sidebar:Math.round(document.querySelector(".ops-sidebar").getBoundingClientRect().width), ham:getComputedStyle(document.getElementById("ops-hamburger")).display, tabbar:document.querySelector(".ops-tabbar")?Math.round(document.querySelector(".ops-tabbar").getBoundingClientRect().height):0})' 2>/dev/null
done
```

Expected: 每页 `sidebar === 240`、`ham === "none"`、`tabbar === 0`。

- [ ] **Step 6: 全量测试 + 收尾**

```bash
cd ops-site && go test ./...
./ops-dev.sh down
```

Expected: 测试全绿。

- [ ] **Step 7: Commit**

```bash
git add internal/feature/chquality/ui/index.html internal/feature/modeltest/ui/index.html internal/feature/dashboard/ui/index.html internal/shell/server/static/shell.css
git commit -m "fix(ops-site): 双列窄屏折叠、dashboard 溢出、撤销 32px 触控豁免"
```

---

## 明确不做（已核实无必要，勿顺手改）

- **benchmark 补引 `shell-nav.js`**：`benchmark/ui/index.html` 不是外壳页而是 iframe 子文档，真正首页是 `benchmark/handler.go:52` 的 `benchShellHTML`（已引 `shell-nav.js` + 设 `window.OPS_ACTIVE`）。补引会在 iframe 内二次注入侧栏顶栏，造双层外壳。
- **导航分组**：`internal/shell/server/group.go` 已有 7 组 + `groupOrderMap`，`shell-nav.js:336` 的 `groupHTML` 与 `:437` 点击折叠已实现，`group_test.go` 断言全覆盖。
- **抽屉宽度改 `min()`**：`logaggr/index.html:29` 与 `tokenaggr/index.html:28` 同一条规则上已有 `max-width:96vw`，今天不溢出。改 `min(860px,100vw)` 比现状更宽，是回退。窄屏是否从 96vw 贴满 100vw 属体验微调，非缺陷，不在本计划内。

## 任务依赖

```
Task 1 (shell-table 卡片态) ──┬─→ Task 7 (userbalance 迁 OpsTable)
                               └─→ Task 5 (子视图渲染用卡片)
Task 2 (mhome + nav 排除) ────→ Task 3 (首页网格)
Task 4 (底部 tab) ────────────→ Task 5 (分段条) ──→ Task 6 (监控/系统视图)
Task 8 (逐页订正) 依赖 Task 4/5 的分段条范式承接 TAB 条
```

Task 1 与 Task 2 可并行起步（互不依赖）。
