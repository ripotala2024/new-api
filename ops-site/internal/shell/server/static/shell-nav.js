// shell-nav.js — 共享外壳导航：渲染 sidebar + topbar，供各 feature 页面引入。
// 用法：页面设置 window.OPS_ACTIVE = "<feature-id>"，body 加 class="ops-shell"，
// 业务内容放在 <main class="ops-main">...</main>。脚本会自动注入 sidebar/topbar。
(function () {
  async function fetchJSON(url) {
    try {
      const r = await fetch(url, { credentials: "same-origin" });
      if (!r.ok) return null;
      return await r.json();
    } catch (_) { return null; }
  }

  function el(html) {
    const t = document.createElement("template");
    t.innerHTML = html.trim();
    return t.content.firstChild;
  }

  function escapeHTML(s) {
    return String(s).replace(/[&<>"']/g, (c) => ({
      "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
    }[c]));
  }

  // 原生 feature 页面之间仍通过同源链接切换。导航开始前只遮住主内容区，
  // 保留顶栏和底部 tab，避免网络较慢时用户误以为整个平台失去响应。
  function showRouteLoading() {
    const main = document.querySelector(".ops-main");
    if (!main) return;
    let loading = main.querySelector(".ops-route-loading");
    if (!loading) {
      loading = el(
        `<div class="ops-route-loading" role="status" aria-live="polite">` +
          `<div class="ops-route-loading-card">` +
            `<div class="ops-route-loading-head"><span class="ops-route-spinner" aria-hidden="true"></span><span>正在切换页面…</span></div>` +
            `<div class="ops-route-skeleton ops-route-skeleton-title"></div>` +
            `<div class="ops-route-skeleton ops-route-skeleton-line"></div>` +
            `<div class="ops-route-skeleton ops-route-skeleton-panel"></div>` +
          `</div>` +
        `</div>`
      );
      main.appendChild(loading);
    }
    main.setAttribute("aria-busy", "true");
    document.body.classList.add("ops-route-pending");
  }

  function initRouteLoading() {
    // 捕获阶段先于各导航自身的 location.assign 执行，确保慢跳转时也能显示过渡层。
    document.addEventListener("click", (event) => {
      if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
      const link = event.target && event.target.closest ? event.target.closest("a[href]") : null;
      if (!link || link.target === "_blank" || link.hasAttribute("download")) return;
      let target;
      try { target = new URL(link.href, window.location.href); } catch (_) { return; }
      if (target.origin !== window.location.origin) return;
      if (target.href === window.location.href) return;
      showRouteLoading();
      if (link.matches(".ops-tabbar-item, .ops-nav a")) {
        event.preventDefault();
        const go = () => window.location.assign(target.href);
        if (typeof window.requestAnimationFrame === "function") window.requestAnimationFrame(go);
        else window.setTimeout(go, 0);
      }
    }, true);
  }

  // 外壳保持可见时滚动续期 OPS Site 会话，避免用户长时间停留在关联系统后突然失效。
  function initSessionKeepalive() {
    var interval = 5 * 60 * 1000;
    var checking = false;
    function check() {
      if (checking || document.visibilityState === "hidden") return;
      checking = true;
      fetch("/api/session/keepalive", { credentials: "same-origin", cache: "no-store" })
        .then(function (res) {
          if (res.status === 401) window.top.location.assign("/login?expired=1");
        })
        .catch(function () {})
        .finally(function () { checking = false; });
    }
    check();
    window.setInterval(check, interval);
    document.addEventListener("visibilitychange", function () {
      if (document.visibilityState === "visible") check();
    });
  }

  // ---- OpsUI：全站统一的二次确认 / toast 入口 ----
  // 铁律：禁用原生 alert/confirm，一切二次确认走 OpsUI.confirm（Promise 化）。
  // 遮罩点击、ESC 一律不误关，只能显式点确认/取消——避免误触丢操作。
  const OpsUI = (function () {
    let toastTimer = null;

    function ensureToastEl() {
      let t = document.getElementById("ops-shared-toast");
      if (!t) {
        t = document.createElement("div");
        t.id = "ops-shared-toast";
        t.className = "ops-toast";
        document.body.appendChild(t);
      }
      return t;
    }

    // toast(text) 或 toast(text, { type:"ok"|"err"|"", duration:2200 })
    function toast(text, opts) {
      const o = opts || {};
      const t = ensureToastEl();
      t.className = "ops-toast" + (o.type === "err" ? " is-err" : o.type === "ok" ? " is-ok" : "");
      t.textContent = text;
      // 触发重排以便重复调用也能重放动画。
      void t.offsetWidth;
      t.classList.add("show");
      clearTimeout(toastTimer);
      toastTimer = setTimeout(() => t.classList.remove("show"), o.duration || 2200);
    }

    // confirm(message) 或 confirm({ title, message, confirmText, cancelText, danger })
    // 返回 Promise<boolean>：确认 => true，取消 => false。
    function confirm(arg) {
      const cfg = typeof arg === "string" ? { message: arg } : (arg || {});
      const title = cfg.title || "请确认";
      const message = cfg.message || "";
      const confirmText = cfg.confirmText || "确认";
      // cancelText 显式传 null/false 时隐藏取消按钮（用于 alert 单按钮告知）。
      const showCancel = !(cfg.cancelText === null || cfg.cancelText === false);
      const cancelText = cfg.cancelText || "取消";
      const danger = cfg.danger !== false; // 默认按危险操作处理（多为删除）

      return new Promise((resolve) => {
        const overlay = el(
          `<div class="ops-confirm-overlay">` +
            `<div class="ops-confirm${danger ? " is-danger" : ""}">` +
              `<div class="ops-confirm-title"></div>` +
              `<div class="ops-confirm-msg"></div>` +
              `<div class="ops-confirm-footer">` +
                (showCancel ? `<button type="button" class="ops-btn" data-act="cancel"></button>` : "") +
                `<button type="button" class="ops-btn ${danger ? "ops-btn-danger" : "ops-btn-primary"}" data-act="ok"></button>` +
              `</div>` +
            `</div>` +
          `</div>`
        );
        overlay.querySelector(".ops-confirm-title").textContent = title;
        overlay.querySelector(".ops-confirm-msg").textContent = message;
        const btnCancel = overlay.querySelector('[data-act="cancel"]');
        const btnOk = overlay.querySelector('[data-act="ok"]');
        if (btnCancel) btnCancel.textContent = cancelText;
        btnOk.textContent = confirmText;

        function cleanup(result) {
          document.removeEventListener("keydown", onKey);
          overlay.classList.remove("show");
          overlay.remove();
          resolve(result);
        }
        function onKey(e) {
          if (e.key === "Escape") cleanup(false);
          else if (e.key === "Enter") cleanup(true);
        }
        // 遮罩点击不关闭：只吞掉事件，防误触。
        overlay.addEventListener("click", (e) => { if (e.target === overlay) e.stopPropagation(); });
        if (btnCancel) btnCancel.addEventListener("click", () => cleanup(false));
        btnOk.addEventListener("click", () => cleanup(true));
        document.addEventListener("keydown", onKey);

        document.body.appendChild(overlay);
        void overlay.offsetWidth;
        overlay.classList.add("show");
        btnOk.focus();
      });
    }

    // alert(message)：单按钮告知，同样走自研弹窗。返回 Promise<void>。
    function alert(arg) {
      const cfg = typeof arg === "string" ? { message: arg } : (arg || {});
      return confirm({
        title: cfg.title || "提示",
        message: cfg.message || "",
        confirmText: cfg.confirmText || "知道了",
        cancelText: null,
        danger: false,
      }).then(() => undefined);
    }

    return { toast, confirm, alert };
  })();
  window.OpsUI = OpsUI;

  // 查询条件逐项清空：仅增强显式查询区，不改各页原有的查询时机与默认值。
  const OpsClearable = (function () {
    const INPUT_SELECTOR = [
      'input[type="text"]', 'input[type="number"]', 'input[type="search"]',
      'input[type="date"]', 'input[type="datetime-local"]', 'input.ops-search',
    ].join(",");
    const CONTAINER_SELECTOR = [
      ".ops-filter-bar", ".ops-toolbar", ".em-filter", ".lm-filter",
    ].join(",");

    function refresh(input, button) {
      const hasValue = String(input.value || "").trim() !== "";
      button.hidden = !hasValue;
      button.tabIndex = hasValue ? 0 : -1;
    }

    function queryButton(container) {
      return container.querySelector("#btn-query, #btn-audit-search");
    }

    function clearInput(input, container) {
      input.value = "";
      input.dispatchEvent(new Event("input", { bubbles: true }));
      input.dispatchEvent(new Event("change", { bubbles: true }));
      const query = queryButton(container);
      if (query && !query.disabled) query.click();
      input.focus();
    }

    function enhance(input) {
      if (input.dataset.opsClearable === "ready" || input.disabled || input.readOnly) return;
      const container = input.closest(CONTAINER_SELECTOR);
      if (!container) return;
      const wrapper = document.createElement("span");
      wrapper.className = "ops-clearable";
      input.parentNode.insertBefore(wrapper, input);
      wrapper.appendChild(input);
      const button = document.createElement("button");
      button.type = "button";
      button.className = "ops-clear-input";
      button.setAttribute("aria-label", "清空" + (input.getAttribute("placeholder") || "输入"));
      button.textContent = "×";
      button.addEventListener("mousedown", (event) => event.preventDefault());
      button.addEventListener("click", () => clearInput(input, container));
      wrapper.appendChild(button);
      input.dataset.opsClearable = "ready";
      input.addEventListener("input", () => refresh(input, button));
      input.addEventListener("change", () => refresh(input, button));
      refresh(input, button);
    }

    function init() {
      document.querySelectorAll(CONTAINER_SELECTOR).forEach((container) => {
        container.querySelectorAll(INPUT_SELECTOR).forEach(enhance);
      });
    }

    if (document.readyState === "loading") {
      document.addEventListener("DOMContentLoaded", init);
    }
    init();
    return { init: init };
  })();
  window.OpsClearable = OpsClearable;

  // 承载页站点列表：view / ops-view 页顶栏 TAB 渲染时按 category 拉取。
  // active 约定：linked → "linked-sites[:<id>]"（承载页 /view）；ops → "ops-sites[:<id>]"（承载页 /ops-view）。
  async function fetchPortalSites(category) {
    try {
      const r = await fetch("/f/datasource/api/linked/sites?category=" + encodeURIComponent(category), {
        credentials: "same-origin",
      });
      if (!r.ok) return null;
      const data = await r.json();
      return (data && Array.isArray(data.sites)) ? data.sites : [];
    } catch (_) {
      return null;
    }
  }

  // ---- OpsPortalSites：承载页站点列表缓存 ----
  // 为防止同浏览器切换不同角色账号时串用上一账号缓存，拉取成功时即使为空数组也同步覆写缓存，
  // 并在退出登录时显式清理所有分类缓存。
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
      try {
        if (category) {
          localStorage.removeItem(keyOf(category));
        } else {
          localStorage.removeItem(keyOf("linked"));
          localStorage.removeItem(keyOf("ops"));
        }
      } catch (_) {}
    }

    // fetch 拉取并回写缓存。接口返回 200 时（含空数组）同步更新缓存；网络/非 2xx 失败返回 []。
    function fetchSites(category) {
      return fetchPortalSites(category).then(function (sites) {
        if (sites !== null) {
          writeCache(category, sites);
          return sites;
        }
        return [];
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

  // PORTALS：承载页配置表。prefix=OPS_ACTIVE 前缀标识；category=后端分类；path=承载页路由；label=侧栏/标题名；renderTabs=是否渲染顶栏横向 TAB。
  const PORTALS = [
    { prefix: "linked-sites", category: "linked", path: "/f/datasource/view", label: "关联系统", renderTabs: true },
    { prefix: "ops-sites", category: "ops", path: "/f/datasource/ops-view", label: "运维系统", renderTabs: false },
  ];
  // portalOf：从 OPS_ACTIVE 解析命中的承载页配置；非承载页返回 null。
  function portalOf(active) {
    return PORTALS.find((p) => active === p.prefix || active.startsWith(p.prefix + ":")) || null;
  }

  // ---- 移动端二级分段条 + 子视图局部替换 ----
  // 余额/报错/监控三个 tab 共用同一范式，不各自发明交互。
  // 切换只换内容区，不整页跳转、不 pushState——刷新回默认子视图，与 tab 语义一致。
  const OpsSubview = (function () {
    let state = null; // { views, host, bar, buttons, seq }

    // 不复用外壳的 fetchJSON：它把失败吞成 null，而子视图必须区分「空数据」与
    // 「加载失败」——前者渲染空态，后者必须显式报错并清掉陈旧数据。
    async function fetchStrict(url) {
      const r = await fetch(url, { credentials: "same-origin" });
      if (!r.ok) throw new Error("接口返回 " + r.status);
      return r.json();
    }

    function showError(host, msg, onRetry) {
      // 先清空再写：任何失败路径都不得留下上一个子视图的数据——运维按旧数据
      // 做处置是真实伤害（Review Focus #3）。
      host.innerHTML =
        `<div class="ops-subview-error">` +
          `<div class="t">加载失败</div>` +
          `<div class="s">${escapeHTML(msg)}</div>` +
          `<button type="button" class="ops-btn ops-subview-retry">重试</button>` +
        `</div>`;
      const btn = host.querySelector(".ops-subview-retry");
      if (btn) btn.addEventListener("click", onRetry);
    }

    // showNative 切换「页面原有内容」与「子视图挂载点」的显隐。
    // keep:true 的 view 代表承载页自身（如余额 tab 的渠道余额就是 monitor 页本体）：
    // 它不 fetch 也不重绘，切走时只隐藏、切回时原样恢复，页面状态（排序、展开行）不丢。
    //
    // 显隐只切 body 上的一个 class，实际规则在 shell.css 的 @media 块内。不写 inline
    // display 有两个理由：① 跨断点拖到桌面宽度时，媒体查询自动失效、原生内容自动回来，
    // 不会被残留状态永久藏住（这是 Review Focus #4 的失效模式）；② 不会清掉作者在
    // HTML 里写的 inline display（errmon 的分页条就带 style="display:flex"）。
    function showNative(on) {
      document.body.classList.toggle("ops-subview-alt", !on);
    }

    async function select(i) {
      if (!state) return;
      const { views, host, buttons } = state;
      const view = views[i];
      if (!view) return;
      buttons.forEach((b, j) => b.classList.toggle("on", j === i));
      // seq 防竞态：慢请求回来时若已切走，丢弃其结果，避免把 A 的数据画进 B。
      const mySeq = ++state.seq;
      if (view.keep) {
        host.innerHTML = "";
        showNative(true);
        return;
      }
      showNative(false);
      host.innerHTML = `<div class="ops-subview-loading">加载中…</div>`;
      try {
        const data = view.api ? await fetchStrict(view.api) : null;
        if (mySeq !== state.seq) return;
        host.innerHTML = "";
        view.render(data, host);
      } catch (e) {
        if (mySeq !== state.seq) return;
        showError(host, (e && e.message) || "网络错误", () => select(i));
      }
    }

    // init({ tabKey, views, mount }) —— views 为 [{label, api, badge, render}]，左项为默认。
    // 分段条插在顶栏之后、内容区之前；mount 省略时在内容区内自建挂载点。
    function init(opts) {
      const views = (opts && opts.views) || [];
      if (!views.length) return;
      // 分段条是移动端构件：宽屏一律不装（PC 零回归）。opts.force 仅供测试夹具用。
      if (!opts.force && !window.matchMedia("(max-width: 768px)").matches) return;
      if (state) return; // 幂等：重复 init 不叠加第二条分段条
      const main = document.querySelector(".ops-main");
      let host = null;
      if (opts.mount) {
        host = typeof opts.mount === "string" ? document.querySelector(opts.mount) : opts.mount;
      }
      if (!host) {
        host = el(`<div class="ops-subview-host"></div>`);
        if (main) main.appendChild(host);
      }

      // 标签包进 .t：段宽随段数等分缩小，长标签要能截断成省略号而不折行撑破按钮
      // （规则在 shell.css 的 @media 内）。角标留在 .t 外，不参与截断。
      const segHTML = views.map((v, i) =>
        `<button type="button" class="${i === 0 ? "on" : ""}" data-subview-index="${i}">` +
          `<span class="t">${escapeHTML(v.label)}</span>` +
          (v.badge ? `<span class="c">${escapeHTML(String(v.badge))}</span>` : "") +
        `</button>`
      ).join("");
      const bar = el(`<div class="ops-subbar"><div class="ops-subseg">${segHTML}</div></div>`);
      if (main && main.parentNode) main.parentNode.insertBefore(bar, main);
      else document.body.prepend(bar);
      // 有分段条时内容区顶部需多让出 --m-subbar-h（.ops-main 的 top 由 CSS 按该 class 算）。
      document.body.classList.add("ops-has-subbar");

      const buttons = [...bar.querySelectorAll("button")];
      state = { views, host, bar, buttons, seq: 0 };
      bar.addEventListener("click", (e) => {
        const b = e.target.closest("button[data-subview-index]");
        if (!b) return;
        select(Number(b.getAttribute("data-subview-index")));
      });
      select(0);
      return { select };
    }

    return { init, select: (i) => select(i) };
  })();
  window.OpsSubview = OpsSubview;

  // ---- 移动端底部 tab 栏 ----
  // 这是全站共用外壳构件（每个窄屏页面都要出现），故放外壳而非单个 feature——
  // 放 feature 里会导致 24 个页面各自引入一遍。
  // activeFor 列出该 tab 应高亮的 OPS_ACTIVE 值；空数组表示永不高亮（如未开发的大屏）。
  const MOBILE_TABS = [
    { key: "mhome", label: "首页", icon: "🏠", href: "/f/mhome/", activeFor: ["mhome"] },
    { key: "bigscreen", label: "大屏", icon: "🖥", href: null, soon: "数据大屏开发中", activeFor: [] },
    { key: "balance", label: "余额", icon: "💳", href: "/f/datasource/monitor", activeFor: ["datasource-monitor", "userbalance"] },
    { key: "errors", label: "报错", icon: "⚠️", href: "/f/errmon/", activeFor: ["errmon", "latmon"] },
    { key: "monitor", label: "监控", icon: "🧠", href: "/f/mhome/monitor", activeFor: ["mhome:monitor"] },
    { key: "linked", label: "系统", icon: "🗂", href: "/f/datasource/linked", activeFor: ["datasource:linked", "linked-sites"] },
  ];

  // renderTabbar 注入底部 tab 栏。显隐一律由 CSS 媒体查询负责，JS 只注入一次并设 .active——
  // 若靠 JS 按 matchMedia 增删 DOM，跨断点（旋屏 / 拖窗）会残留错位的 fixed 元素遮挡内容。
  function renderTabbar(active) {
    const links = MOBILE_TABS.map((t) => {
      const on = t.activeFor.indexOf(active) >= 0;
      // 未开发的 tab 不给 href：避免点出 404。点击走 OpsUI.toast（铁律 11）。
      const href = t.href ? ` href="${t.href}"` : "";
      return `<a${href} class="ops-tabbar-item${on ? " active" : ""}${t.soon ? " soon" : ""}` +
        `" data-tab-key="${escapeHTML(t.key)}">` +
        `<span class="ic">${t.icon}</span><span class="tx">${escapeHTML(t.label)}</span></a>`;
    }).join("");
    const bar = el(`<nav class="ops-tabbar" aria-label="移动端主导航">${links}</nav>`);
    document.body.appendChild(bar);

    // 事件委托：未开发项提示而不跳转。
    bar.addEventListener("click", (e) => {
      const a = e.target.closest(".ops-tabbar-item");
      if (!a) return;
      const tab = MOBILE_TABS.find((t) => t.key === a.getAttribute("data-tab-key"));
      if (tab && tab.soon) {
        e.preventDefault();
        OpsUI.toast(tab.soon);
      }
    });
    return bar;
  }

  // 与后端 linked_icon.go 的 iconRules 保持一致（顺序即优先级）。仅在站点 icon 为空时兜底。
  const LINKED_ICON_RULES = [
    { kw: ["北京", "中国", "cn"], icon: "🇨🇳" },
    { kw: ["国际", "美", "us", "弗吉尼亚"], icon: "🌎" },
    { kw: ["东京", "日本", "jp", "tokyo"], icon: "🇯🇵" },
    { kw: ["新加坡", "sg"], icon: "🇸🇬" },
    { kw: ["号池", "pool"], icon: "🏊" },
    { kw: ["预下线", "下线", "deprecated"], icon: "📦" },
    { kw: ["cch", "claude"], icon: "🤖" },
    { kw: ["主站", "main"], icon: "🏠" },
    { kw: ["业务站", "api"], icon: "🚀" },
  ];
  function guessIconJS(name, url) {
    const hay = ((name || "") + " " + (url || "")).toLowerCase();
    for (const r of LINKED_ICON_RULES) {
      if (r.kw.some((k) => hay.includes(k))) return r.icon;
    }
    const trimmed = (name || "").trim();
    return trimmed ? [...trimmed][0].toUpperCase() : "•";
  }

  // 侧栏子项图标：按 feature id 映射 emoji（含 datasource 关联入口的伪 id "linked-sites"）。
  // 未登记的 id 落默认圆点，保证不缺图标。
  const NAV_ICONS = {
    dashboard: "📊", channel: "🔌",
    logaggr: "📥", tokenaggr: "🎫", "datasource-monitor": "💰", userbalance: "👤",
    chquality: "⭐",
    datasource: "🗄️", logdegrade: "📉", sqltpl: "📝",
    modeltest: "🧪", alert: "🔔", benchmark: "⚡",
    admin: "🛡️", "linked-sites": "🔗", "ops-sites": "🛠️",
  };
  function navIcon(id) {
    return NAV_ICONS[id] || "•";
  }

  // 分组折叠状态：存 localStorage（真实浏览器普通页面，非 artifact，可用）。
  // 结构 { "<组名>": true }（true = 折叠）。读写失败静默降级为不折叠。
  const COLLAPSE_KEY = "ops-nav-collapsed";
  function readCollapsed() {
    try { return JSON.parse(localStorage.getItem(COLLAPSE_KEY) || "{}") || {}; }
    catch (_) { return {}; }
  }
  function writeCollapsed(state) {
    try { localStorage.setItem(COLLAPSE_KEY, JSON.stringify(state)); } catch (_) {}
  }

  // ---- OpsPerm：当前用户对各 feature 的权限级别（read/write），供页面禁用写按钮 ----
  // 数据源为 /api/nav + /api/me（合并所有细粒度权限与具体站点权限）；
  // 用一次性 Promise 缓存避免重复请求。级别缺失按空（无权限/只读）保守处理。
  const OpsPerm = (function () {
    const permMap = {};       // permId -> "read" | "write"
    let navGroups = null;     // 缓存 nav 分组，供 render 复用，省一次请求
    let meInfo = null;        // 缓存 /api/me 返回的当前用户信息与细粒度权限
    let loaded = null;        // 一次性 Promise

    // 从 OPS_ACTIVE 解析 feature id：兼容 "datasource:operate" -> "datasource"。
    function activeFeatureId() {
      const a = String(window.OPS_ACTIVE || "");
      const i = a.indexOf(":");
      return i >= 0 ? a.slice(0, i) : a;
    }

    function ingest(groups, me) {
      navGroups = groups || [];
      for (const g of navGroups) {
        for (const it of (g.items || [])) {
          if (it && it.id && it.level) permMap[it.id] = it.level;
        }
      }
      if (me && typeof me === "object") {
        meInfo = me;
        if (me.perms && typeof me.perms === "object") {
          for (const k of Object.keys(me.perms)) {
            if (me.perms[k]) permMap[k] = me.perms[k];
          }
        }
      }
    }

    function load() {
      if (!loaded) {
        loaded = Promise.all([fetchJSON("/api/nav"), fetchJSON("/api/me")]).then(([g, me]) => {
          ingest(g || [], me || null);
          return navGroups;
        });
      }
      return loaded;
    }

    function level(featureId) {
      const id = featureId || activeFeatureId();
      return permMap[id] || "";
    }
    // canWrite：仅 level==="write" 为真；未知（空串）按只读处理，保守禁用。
    function canWrite(featureId) { return level(featureId) === "write"; }
    function hasLinkedSites() {
      if (meInfo && typeof meInfo.has_linked_sites === "boolean") return meInfo.has_linked_sites;
      return !!level("datasource");
    }
    function hasOpsSites() {
      if (meInfo && typeof meInfo.has_ops_sites === "boolean") return meInfo.has_ops_sites;
      return !!level("ops-sites") || !!level("datasource");
    }

    // applyReadonly：等权限就绪后，若当前 feature 非写权限，
    // 对 root 内带 [data-ops-write] 的元素统一 disabled + 提示。可重复调用（重渲染后再调）。
    function applyReadonly(root, featureId) {
      return load().then(() => {
        if (canWrite(featureId)) return;
        // root 可为选择器字符串、DOM 元素或省略（全文档）。
        let scope = document;
        if (typeof root === "string") scope = document.querySelector(root) || document;
        else if (root && typeof root.querySelectorAll === "function") scope = root;
        const nodes = scope.querySelectorAll("[data-ops-write]");
        for (const n of nodes) {
          // 表单控件用原生 disabled（阻止点击且保留 title 悬浮）；
          // 非控件（如 span.toggle）无 disabled 语义，靠 .ops-readonly-disabled 的 pointer-events:none 阻断。
          if ("disabled" in n) n.disabled = true;
          n.classList.add("ops-readonly-disabled");
          if (!n.title) n.title = "只读权限，无法操作";
        }
      });
    }

    return {
      ready: load,
      level,
      canWrite,
      hasLinkedSites,
      hasOpsSites,
      me: () => meInfo,
      applyReadonly,
      _ingest: ingest,
      _groups: () => navGroups,
    };
  })();
  window.OpsPerm = OpsPerm;

  async function render() {
    const active = window.OPS_ACTIVE || "";
    // 承载页专用标识（linked-sites / ops-sites）；区别于数据源设置页 "datasource"（后者不显示站点 TAB）。
    const portal = portalOf(active);
    const isPortalPage = !!portal;
    const activeSiteId = portal && active.startsWith(portal.prefix + ":") ? active.slice(portal.prefix.length + 1) : "";

    // 承载页站点列表仅 view/ops-view 渲染顶栏 TAB 时需要，按其 category 拉取；其它页面不拉。
    const [groups, portalSites] = await Promise.all([
      OpsPerm.ready().then((g) => g || []), // 复用 OpsPerm 拉取的 nav，同时填充权限缓存
      isPortalPage ? OpsPortalSites.fetch(portal.category) : Promise.resolve([]),
    ]);
    // 暴露给 view.html：TAB 切换时按 id 取站点算 iframe src。
    window.OPS_PORTAL_SITES = portalSites;

    // 从分组里找当前页标题；关联系统承载页用选中站点名。
    let title = "运管平台";
    if (activeSiteId) {
      const st = portalSites.find((s) => String(s.id) === activeSiteId);
      if (st) title = st.name;
    }
    if (title === "运管平台") {
      for (const g of groups) {
        const hit = (g.items || []).find((n) => n.id === active);
        if (hit) { title = hit.title; break; }
      }
    }

    const collapsed = readCollapsed();
    // 关联系统入口是「运维」组的一个虚拟子项；承载页时该组需强制展开以显示高亮项。
    const activeGroup = isPortalPage ? "运维" : (groups.find((g) => (g.items || []).some((n) => n.id === active)) || {}).group;

    // 单个子项 <a>：图标 + 标题。
    const itemHTML = (id, path, titleText) =>
      `<a href="${path}" class="ops-nav-item${id === active ? " active" : ""}" data-nav-id="${escapeHTML(id)}">` +
        `<span class="ops-nav-ico">${navIcon(id)}</span>${escapeHTML(titleText)}</a>`;

    const groupHTML = (g, extraItemsHTML) => {
      // 当前页所在组强制展开，避免高亮项被折叠藏起。
      const isCollapsed = g.group !== activeGroup && !!collapsed[g.group];
      const links = (g.items || [])
        .map((n) => itemHTML(n.id, n.path, n.title))
        .join("") + (extraItemsHTML || "");
      return `<div class="ops-nav-group${isCollapsed ? " collapsed" : ""}" data-group="${escapeHTML(g.group)}">` +
          `<button type="button" class="ops-nav-group-hd">` +
            `<span class="ops-nav-group-name">${escapeHTML(g.group)}</span>` +
            `<span class="ops-nav-caret">▾</span>` +
          `</button>` +
          `<div class="ops-nav-items">${links}</div>` +
        `</div>`;
    };

    // 承载页入口：静态子项挂在「运维」组末尾，指向各承载页（不带 id，进入后默认选首站）。
    const portalEntriesHTML = PORTALS
      .map((p) => itemHTML(p.prefix, p.path, p.label))
      .join("");

    const navHTML = groups
      .map((g) => groupHTML(g, g.group === "运维" ? portalEntriesHTML : ""))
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

    // 顶栏 TAB 只展示上线站点；下线站点不出现在导航（但 OPS_PORTAL_SITES 保留全量，
    // 供旧链接按 id 精确访问时仍能解析 iframe src）。enabled 缺省视为上线，兼容旧数据。
    const visibleSites = OpsPortalSites.visible(portalSites);
    // tabButtonsHTML 生成一排站点按钮。curId 为空串时不高亮任何项（非承载页场景：当前
    // 不在任何站点上下文中）；defaultFirst 仅承载页用（URL 无 id 时高亮首个，与 view.html
    // 默认选首站一致）。选择器 .ops-topbar-tabs .ops-tab[data-id] 是与 view.html click
    // 委托的 DOM 契约，两处渲染必须一致。
    const tabButtonsHTML = (sites, curId, defaultFirst) =>
      `<div class="ops-topbar-tabs">` +
        sites.map((s, i) => {
          const isActive = curId ? String(s.id) === curId : (defaultFirst && i === 0);
          // icon 为空时前端兜底生成，与后端规则一致，保证 TAB 永不缺图标。
          const label = (s.icon ? s.icon : guessIconJS(s.name, s.url)) + " " + s.name;
          return `<button type="button" class="ops-tab${isActive ? " active" : ""}" data-id="${escapeHTML(String(s.id))}">${escapeHTML(label)}</button>`;
        }).join("") +
      `</div>`;

    // 顶栏左侧三态：
    //  1) 关联系统承载页 → 仅 TAB（该页 title 就是站点名，与 TAB 高亮冗余）
    //  2) 其它 feature 页且有 datasource 权限 → title + 分隔线 + TAB（异步补渲染，见下方
    //     「非承载页的全局关联系统 TAB」；title 必须保留，否则用户在日志聚合页只看到一排
    //     站点按钮、不知身处何页）
    //  3) 无权限 / 运维系统承载页 → 仅 title
    const shouldRenderTabs = isPortalPage && portal.renderTabs && visibleSites.length;
    const tabsHTML = shouldRenderTabs
      ? tabButtonsHTML(visibleSites, activeSiteId, true)
      : `<div class="ops-topbar-title">${escapeHTML(title)}</div>`;
    // 刷新按钮：关联系统承载页显示（iframe 池刷新），运维系统承载页（卡片网格）也显示（整页刷新）。
    const refreshBtnHTML = isPortalPage
      ? `<button class="ops-topbar-refresh" id="ops-refresh-btn" type="button" title="刷新当前站点"><span class="ops-refresh-icon">⟳</span>刷新</button>`
      : "";
    const topbar = el(
      `<header class="ops-topbar">` +
        `<button type="button" class="ops-hamburger" id="ops-hamburger" aria-label="打开导航">☰</button>` +
        tabsHTML +
        `<div class="ops-topbar-right">${refreshBtnHTML}<span id="ops-clock"></span>` +
        `<div class="ops-avatar">OP</div></div>` +
      `</header>`
    );

    document.body.prepend(topbar);
    document.body.prepend(sidebar);
    // 底部 tab 栏：DOM 始终注入，宽屏由 CSS 隐藏（见 renderTabbar 注释）。
    renderTabbar(active);
    // 真壳已注入：隐藏 CSS 骨架占位（shell.css 的 ::before/::after），真壳无缝盖上，消除 FOUC。
    document.body.classList.add("ops-shell-ready");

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

    // 分组标题点击：折叠/展开并记忆到 localStorage。当前页所在组也允许手动折叠。
    sidebar.querySelectorAll(".ops-nav-group-hd").forEach((hd) => {
      hd.addEventListener("click", () => {
        const grp = hd.closest(".ops-nav-group");
        if (!grp) return;
        const name = grp.getAttribute("data-group");
        const nowCollapsed = grp.classList.toggle("collapsed");
        const state = readCollapsed();
        if (nowCollapsed) state[name] = true; else delete state[name];
        writeCollapsed(state);
      });
    });

    const clock = document.getElementById("ops-clock");
    if (clock) {
      const tick = () => (clock.textContent = new Date().toLocaleString("zh-CN"));
      tick();
      setInterval(tick, 1000);
    }

    const logoutBtn = document.getElementById("ops-logout-btn");
    if (logoutBtn) {
      logoutBtn.addEventListener("click", () => {
        OpsPortalSites.clearCache();
        fetch("/logout", { method: "POST", credentials: "same-origin", redirect: "manual" })
          .finally(() => window.location.assign("/login"));
      });
    }

    const refreshBtn = document.getElementById("ops-refresh-btn");
    if (refreshBtn) {
      refreshBtn.addEventListener("click", () => {
        // 关联系统承载页有 iframe 池，暴露 OPS_REFRESH_ACTIVE 精确刷新当前站点；
        // 其它单 iframe 承载页回退到刷第一个 iframe。
        if (typeof window.OPS_REFRESH_ACTIVE === "function" && window.OPS_REFRESH_ACTIVE()) {
          // 已由承载页处理
        } else {
          const iframe = document.querySelector("iframe");
          if (iframe) {
            // 挂新 _r 时间戳强制回源、绕过 HTTP 缓存；src=src 只是普通导航仍会命中缓存。
            try {
              const u = new URL(iframe.src, window.location.origin);
              u.searchParams.set("_r", String(Date.now()));
              iframe.src = u.href;
            } catch (_) {
              const s = iframe.src;
              iframe.src = s + (s.indexOf("?") >= 0 ? "&" : "?") + "_r=" + Date.now();
            }
          }
        }
        // 旋转反馈：动画结束后移除 class，下次点击可重放。
        refreshBtn.classList.remove("is-spinning");
        void refreshBtn.offsetWidth;
        refreshBtn.classList.add("is-spinning");
      });
      refreshBtn.addEventListener("animationend", () => {
        refreshBtn.classList.remove("is-spinning");
      });
    }

    // ---- 非承载页的全局关联系统 TAB ----
    // 只要当前用户拥有任一关联系统站点权限（经 /api/me.has_linked_sites 返回）即渲染。
    if (!isPortalPage && OpsPerm.hasLinkedSites()) {
      const mountGlobalTabs = (sites) => {
        const vis = OpsPortalSites.visible(sites);
        const oldTabs = topbar.querySelector(".ops-topbar-tabs");
        if (oldTabs) oldTabs.remove();
        const oldSep = topbar.querySelector(".ops-topbar-sep");
        if (oldSep) oldSep.remove();
        if (!vis.length) return;
        const titleEl = topbar.querySelector(".ops-topbar-title");
        if (!titleEl || !titleEl.parentNode) return;
        // curId 空串 + defaultFirst=false：非承载页不高亮任何站点。
        const tabs = el(tabButtonsHTML(vis, "", false));
        const sepEl = el(`<div class="ops-topbar-sep"></div>`);
        titleEl.parentNode.insertBefore(sepEl, titleEl.nextSibling);
        sepEl.parentNode.insertBefore(tabs, sepEl.nextSibling);
      };

      // 直接拉取当前账号的授权关联站点，避免切换账号后读到上一账号遗留缓存。
      OpsPortalSites.fetch("linked").then((sites) => mountGlobalTabs(sites));

      // 非承载页点 TAB 整页跳承载页。承载页一律不绑此委托——那里由 view.html 的
      // click 委托接管做池内显隐，两条路径靠 isPortalPage 互斥，无双重绑定。
      topbar.addEventListener("click", (e) => {
        const tab = e.target && e.target.closest ? e.target.closest(".ops-topbar-tabs .ops-tab") : null;
        if (!tab) return;
        const tid = tab.getAttribute("data-id");
        if (tid) window.location.assign("/f/datasource/view?id=" + encodeURIComponent(tid));
      });
    }
  }

  // ---- 全站弹窗背景滚动锁（唯一真相源）----
  // 各页面弹窗开关方式不一（.show class 或 style.display），且随时可能新增，
  // 故不逐页改调用，而是全局观察所有覆盖层的可见性：任一可见即锁 body 滚动。
  // 覆盖层选择器涵盖：普通弹窗、二次确认弹窗、抽屉。
  function initScrollLock() {
    // display 切换型覆盖层：普通弹窗 / 二次确认弹窗 / 详情抽屉。
    const DISPLAY_SEL = ".ops-modal-overlay, .ops-confirm-overlay, .ops-drawer-overlay";
    // 位移切换型抽屉（sqltpl 的 .drawer 用 .open 位移进出，display 始终 block），
    // 只能靠开启 class 判断，不能看 display。
    const CLASS_SEL = ".drawer";
    function displayVisible(node) {
      const cs = getComputedStyle(node);
      return cs.display !== "none" && cs.visibility !== "hidden";
    }
    function classOpen(node) {
      return node.classList.contains("open") || node.classList.contains("show");
    }
    function sync() {
      const some = Array.prototype.some;
      const anyOpen =
        some.call(document.querySelectorAll(DISPLAY_SEL), displayVisible) ||
        some.call(document.querySelectorAll(CLASS_SEL), classOpen);
      document.body.classList.toggle("ops-modal-open", anyOpen);
    }
    // 监听整个文档：class / style 属性变化，以及覆盖层节点的增删（confirm 动态创建）。
    const mo = new MutationObserver(sync);
    mo.observe(document.documentElement, {
      subtree: true, childList: true,
      attributes: true, attributeFilter: ["class", "style"],
    });
    sync();
  }

  function init() {
    // SPA 外壳通过同源 iframe 兼容承载旧 Feature 页面。iframe 内自动跳过旧 chrome，
    // 同时保留 OpsUI、权限缓存和弹窗滚动锁。
    let inFrame = false;
    try { inFrame = window.top !== window.self; } catch (_) { inFrame = true; }
    if (inFrame) {
      window.OPS_EMBED_NO_CHROME = true;
      document.body.classList.add("ops-embed");
    }

    if (!window.OPS_EMBED_NO_CHROME) {
      initSessionKeepalive();
      initRouteLoading();
      render();
    } else {
      // embed 子页不渲染 chrome，但仍需加载权限缓存，供页面调用 OpsPerm.applyReadonly。
      OpsPerm.ready();
    }
    initScrollLock();
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
