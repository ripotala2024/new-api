# ops-site 移动端适配（外壳+公共样式）Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 ops-site 增加单断点（768px）移动端适配：窄屏下侧栏变汉堡抽屉、表格横向滚动、筛选栏/统计卡/弹窗/toast 收紧，PC 端（≥769px）零字节变化。

**Architecture:** 纯 CSS 媒体查询 + 少量 JS。全部移动端样式收在 `shell.css` 末尾一段 `@media (max-width: 768px)` 内；`shell-nav.js` 在 topbar 注入汉堡按钮（桌面 CSS 隐藏）并加抽屉开合逻辑；抽屉遮罩复用现有 `.ops-drawer-overlay` 滚动锁机制，零新机制。

**Tech Stack:** vanilla CSS/JS（ops-site 零构建链），Go 静态文件服务（不改 Go 代码）。

**Spec:** `ops-site/docs/superpowers/specs/2026-07-15-ops-site-mobile-shell-design.md`

## Global Constraints

- **只改两个文件**：`ops-site/internal/shell/server/static/shell.css`、`ops-site/internal/shell/server/static/shell-nav.js`。17 个功能页 HTML 与任何 Go 代码一律不动。
- **单断点 768px**：所有新 CSS 必须在 `@media (max-width: 768px)` 块内（唯一例外：`.ops-hamburger` 与 `.ops-nav-overlay` 的基础定义放块外，但桌面态分别为 `display:none` 与不可见，对桌面渲染零影响）。
- **PC 零改动为硬验收标准**：≥769px 下与 main 分支渲染逐页一致。
- **交互行为不变**：确认弹窗遮罩/ESC 仍不关闭（铁律 11）；表单模态仍只能显式关闭（铁律 12）。抽屉导航遮罩点击关闭不受铁律 11 约束（其仅约束确认弹窗）。
- **禁用原生弹窗**（铁律 11）：本计划不涉及新弹窗，勿引入 `alert/confirm/prompt`。
- 本项目静态前端无自动化测试设施，验证方式为手工 DevTools 三档宽度检查（375px / 390px / 768px）+ PC 回归比对；每个 task 的验证步骤是必做项而非可选。

## File Structure

- `ops-site/internal/shell/server/static/shell.css` — 追加：`.ops-hamburger` / `.ops-nav-overlay` 基础定义 + `@media (max-width: 768px)` 全部移动端规则（Task 1）。
- `ops-site/internal/shell/server/static/shell-nav.js` — 修改 `render()`：topbar HTML 加汉堡按钮；prepend 之后追加抽屉开合逻辑（Task 2）。

### Task 1: shell.css 移动端样式块

**Files:**
- Modify: `ops-site/internal/shell/server/static/shell.css`（文件末尾追加，现文件 243 行）

**Interfaces:**
- Produces: class `.ops-hamburger`（汉堡按钮，桌面 display:none）、`.ops-nav-overlay`（抽屉遮罩，含 `.ops-drawer-overlay` 双 class 复用滚动锁）、`.ops-sidebar.open`（抽屉滑入态）。Task 2 的 JS 依赖这三个名字。

- [ ] **Step 1: 在 shell.css 末尾追加以下完整代码块**

```css

/* ==================================================================
   移动端适配（单断点 768px）——以下所有规则仅影响 ≤768px；
   块外仅 .ops-hamburger / .ops-nav-overlay 基础定义（桌面均不可见）。
   spec: docs/superpowers/specs/2026-07-15-ops-site-mobile-shell-design.md
   ================================================================== */

/* 汉堡按钮：桌面隐藏；窄屏由媒体查询内规则显示 */
.ops-hamburger { display: none; align-items: center; justify-content: center; width: 40px; height: 40px; border: none; background: none; font-size: 20px; color: var(--fg-strong); cursor: pointer; padding: 0; flex-shrink: 0; }

/* 抽屉遮罩：兼具 .ops-drawer-overlay 以复用 shell-nav.js 的全站滚动锁。
   桌面态 display:none；窄屏打开时 JS 切 display（滚动锁按 display 判定可见性）。 */
.ops-nav-overlay { position: fixed; inset: 0; background: rgba(0,0,0,.45); z-index: 99; display: none; }

@media (max-width: 768px) {
  /* ---- 外壳：侧栏变抽屉 ---- */
  .ops-sidebar { transform: translateX(-100%); transition: transform .2s ease; z-index: 200; }
  .ops-sidebar.open { transform: translateX(0); }
  .ops-topbar { left: 0; padding: 0 12px; gap: 8px; }
  .ops-main { margin-left: 0; width: 100%; padding: 14px 12px; }
  .ops-hamburger { display: inline-flex; }
  #ops-clock { display: none; }
  .ops-topbar-title { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; flex: 1 1 auto; }

  /* ---- 表格：容器横向滚动 ---- */
  .ops-card, .ops-tab-panel { overflow-x: auto; -webkit-overflow-scrolling: touch; }
  .ops-card table, .ops-tab-panel table { min-width: max-content; }
  thead th { padding: 9px 10px; }
  tbody td { padding: 10px 10px; }

  /* ---- 筛选栏 ---- */
  .ops-filter-bar { padding: 10px 12px; gap: 8px; }
  .ops-search { width: auto; flex: 1 1 140px; min-width: 0; }
  .ops-win-bar { margin-left: 0; flex-wrap: wrap; }

  /* ---- 统计卡：固定两列 ---- */
  .ops-stats-grid { grid-template-columns: repeat(2, 1fr); gap: 10px; }
  .ops-stat-card { padding: 12px 14px; }
  .ops-stat-value { font-size: 20px; }

  /* ---- 弹窗：左右呼吸 + 高度上限 ---- */
  .ops-modal-overlay, .ops-confirm-overlay { padding: 0 16px; }
  .ops-modal, .ops-confirm { max-height: 85vh; display: flex; flex-direction: column; }
  .ops-modal-body, .ops-modal form, .ops-confirm-msg { overflow-y: auto; }

  /* ---- toast：左右拉通 ---- */
  .ops-toast { left: 16px; right: 16px; transform: translateY(-8px); }
  .ops-toast.show { transform: translateY(0); }

  /* ---- 登录页 ---- */
  .ops-login-card { width: min(340px, calc(100vw - 32px)); }

  /* ---- 触控目标 ---- */
  button, .ops-btn { min-height: 40px; }
  .ops-btn-sm, .ops-win-btn, .ops-tab { min-height: 32px; }
  .ops-hamburger { min-height: 0; }
}
```

- [ ] **Step 2: 语法自检**

Run: `grep -c '}' ops-site/internal/shell/server/static/shell.css && node -e "const css=require('fs').readFileSync('ops-site/internal/shell/server/static/shell.css','utf8');let d=0;for(const c of css){if(c==='{')d++;if(c==='}')d--;if(d<0)throw 'unbalanced'};if(d!==0)throw 'unbalanced';console.log('css braces OK')"`
Expected: `css braces OK`

- [ ] **Step 3: PC 回归验证（桌面态零影响）**

启动 `python ops-site/ops-dev.py up ops`（若已在跑则跳过），浏览器 ≥1200px 宽打开登录页与任意 2 个功能页（建议 `/f/channel/`、`/f/dashboard/`），确认与改动前渲染一致（新增的 `.ops-hamburger` 为 display:none、`.ops-nav-overlay` 为 display:none，桌面不可见）。
Expected: 桌面渲染与 main 分支一致。

- [ ] **Step 4: 窄屏初步验证（CSS 单独生效部分）**

DevTools 切 375px：内容占满全宽（侧栏已藏）、表格可横滑、统计卡两列、筛选栏收紧。此时汉堡按钮尚未注入（Task 2），侧栏暂不可唤出——预期行为。
Expected: 上述各项成立。

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/shell/server/static/shell.css
git commit -m "feat(ops-site/mobile): shell.css 增加 768px 移动端媒体查询块"
```

### Task 2: shell-nav.js 汉堡按钮 + 抽屉开合逻辑

**Files:**
- Modify: `ops-site/internal/shell/server/static/shell-nav.js`（`render()` 内两处：topbar HTML 约 307-313 行；prepend 之后约 316 行后追加逻辑）

**Interfaces:**
- Consumes: Task 1 的 class：`.ops-hamburger`、`.ops-nav-overlay`（须同时带 `ops-drawer-overlay` 以复用 `initScrollLock` 的 `DISPLAY_SEL` 滚动锁）、`.ops-sidebar.open`。
- Produces: 无后续依赖。

- [ ] **Step 1: topbar HTML 加汉堡按钮**

将 `render()` 内 topbar 构建（现约 307-313 行）：

```js
    const topbar = el(
      `<header class="ops-topbar">` +
        tabsHTML +
        `<div class="ops-topbar-right">${refreshBtnHTML}<span id="ops-clock"></span>` +
        `<div class="ops-avatar">OP</div></div>` +
      `</header>`
    );
```

改为（在 tabsHTML 前插入汉堡按钮；桌面由 CSS 隐藏，故无需 JS 判断宽度）：

```js
    const topbar = el(
      `<header class="ops-topbar">` +
        `<button type="button" class="ops-hamburger" id="ops-hamburger" aria-label="打开导航">☰</button>` +
        tabsHTML +
        `<div class="ops-topbar-right">${refreshBtnHTML}<span id="ops-clock"></span>` +
        `<div class="ops-avatar">OP</div></div>` +
      `</header>`
    );
```

- [ ] **Step 2: prepend 之后追加抽屉开合逻辑**

在 `document.body.prepend(sidebar);`（现约 316 行）之后、「分组标题点击」注释之前插入：

```js
    // ---- 窄屏抽屉导航（≤768px 汉堡唤出侧栏；桌面态按钮被 CSS 隐藏，逻辑不触发）----
    // 遮罩兼具 ops-drawer-overlay：复用 initScrollLock 的可见性滚动锁，零新机制。
    const navOverlay = el(`<div class="ops-nav-overlay ops-drawer-overlay"></div>`);
    document.body.appendChild(navOverlay);
    function setDrawer(open) {
      sidebar.classList.toggle("open", open);
      navOverlay.style.display = open ? "block" : "none";
    }
    const hamburger = document.getElementById("ops-hamburger");
    if (hamburger) {
      hamburger.addEventListener("click", () => setDrawer(!sidebar.classList.contains("open")));
    }
    // 点遮罩关闭（抽屉是导航组件，不受铁律11「确认弹窗遮罩不关闭」约束）。
    navOverlay.addEventListener("click", () => setDrawer(false));
    // 点导航链接：跳转天然关闭；同页锚点/重复点击也显式收起，保证一致。
    sidebar.querySelectorAll(".ops-nav a").forEach((a) => {
      a.addEventListener("click", () => setDrawer(false));
    });
```

- [ ] **Step 3: 窄屏交互验证**

`python ops-site/ops-dev.py up ops`（已在跑则刷新页面），DevTools 375px 打开 `/f/channel/`：
1. 顶栏左侧出现 ☰；点击侧栏从左滑入 + 遮罩出现 + 背景滚动锁定（body 有 `ops-modal-open`）。
2. 点遮罩关闭；再开，点任一导航链接跳转后新页抽屉为收起态。
3. 再点 ☰ 二次点击可关闭。
4. 390px / 768px 两档重复第 1 步。
Expected: 全部成立。

- [ ] **Step 4: PC 回归验证**

≥1200px 宽逐页快速过 17 个功能页（侧栏常驻、无汉堡、无遮罩残留、topbar/时钟/TAB/刷新按钮如常；embed 子页 `OPS_EMBED_NO_CHROME` 路径不受影响——render() 未执行则无新增节点）。
Expected: 与 main 分支渲染一致。

- [ ] **Step 5: Commit**

```bash
git add ops-site/internal/shell/server/static/shell-nav.js
git commit -m "feat(ops-site/mobile): 窄屏汉堡抽屉导航（复用 drawer-overlay 滚动锁）"
```

### Task 3: 全站三档宽度巡检 + 残留问题清单

**Files:**
- Create: `ops-site/docs/superpowers/plans/2026-07-15-ops-site-mobile-shell-followups.md`（残留问题清单；若无残留则该文件写「无」一行也要建，作为巡检完成凭证）

**Interfaces:**
- Consumes: Task 1 + Task 2 的全部改动已合入工作区。
- Produces: 后续按页迭代的输入清单。

- [ ] **Step 1: 三档宽度逐页巡检**

对 17 个功能页（channel、dashboard、alert、logaggr、logdegrade、tokenaggr、chquality、maintenance、modeltest、sqltpl、benchmark、datasource 的 index/operate/upstream/view/linked/monitor）在 375px / 390px / 768px 三档各过一遍，检查：抽屉开合、表格横滑、筛选栏 ≤3 行、统计卡两列、弹窗不出屏可滚动、toast 不被截断。页内内嵌样式导致的局部溢出（如 logaggr 图表区）只记录不修（spec 明确范围外）。

- [ ] **Step 2: 记录残留问题清单**

按下面格式写入 followups 文件（每行一条；无残留则写「无」）：

```markdown
# ops-site 移动端适配 · 残留问题（按页迭代输入）

> 来源：2026-07-15 移动端外壳适配三档宽度巡检。以下均为页内内嵌样式问题，本次范围外。

- [ ] <feature>/<页面>：<现象>（<宽度档>）
```

- [ ] **Step 3: 最终 PC 回归**

≥1200px 全部 17 页与 main 分支比对渲染一致（硬验收标准）。
Expected: 零差异。

- [ ] **Step 4: Commit**

```bash
git add ops-site/docs/superpowers/plans/2026-07-15-ops-site-mobile-shell-followups.md
git commit -m "docs(ops-site/mobile): 移动端适配三档巡检残留问题清单"
```

