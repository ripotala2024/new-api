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

  // 关联系统（datasource「关联站点」Tab）站点：动态展开为「运维」分组下 datasource 主项的子菜单。
  // active 约定：view 页设 window.OPS_ACTIVE = "datasource:<siteId>"。
  async function fetchPortalSites() {
    const data = await fetchJSON("/f/datasource/api/linked/sites");
    return (data && Array.isArray(data.sites)) ? data.sites : [];
  }

  async function render() {
    const [groups, portalSites] = await Promise.all([
      fetchJSON("/api/nav").then((g) => g || []),
      fetchPortalSites(),
    ]);
    const active = window.OPS_ACTIVE || "";
    // active 形如 "datasource:<id>" 时，取出选中的站点 id。
    const activeSiteId = active.startsWith("datasource:") ? active.slice("datasource:".length) : "";

    // 从分组里找当前页标题；关联站点子项优先命中。
    let title = "运管平台";
    // 当前若为关联站点承载页，记住其外链，供顶栏渲染「在新窗口打开」按钮。
    let activeSiteURL = "";
    if (activeSiteId) {
      const st = portalSites.find((s) => String(s.id) === activeSiteId);
      if (st) { title = st.name; activeSiteURL = st.url || ""; }
    }
    if (title === "运管平台") {
      for (const g of groups) {
        const hit = (g.items || []).find((n) => n.id === active);
        if (hit) { title = hit.title; break; }
      }
    }

    const groupHTML = (g) => {
      const links = (g.items || [])
        .map((n) => {
          const isActive = n.id === active;
          return `<a href="${n.path}" class="${isActive ? "active" : ""}">${escapeHTML(n.title)}</a>`;
        })
        .join("");
      return `<div class="ops-nav-group">${escapeHTML(g.group)}</div>${links}`;
    };

    // 关联系统站点自成一组平铺（不再缩在「数据源设置」主项下），排在 datasource 所在
    // 「运维」组(order 5)之后、「测试」组(order 6)之前。站点来自 DB 动态拉取，非静态 feature。
    const linkedGroupHTML = portalSites.length
      ? groupHTML({
          group: "关联系统",
          order: 5.5,
          items: portalSites.map((s) => ({
            id: "datasource:" + s.id,
            title: (s.icon ? s.icon + " " : "") + s.name,
            path: "/f/datasource/view?id=" + encodeURIComponent(s.id),
          })),
        })
      : "";

    const navHTML = groups
      .map((g) => {
        const chunk = groupHTML(g);
        // 「运维」组渲染完立即接上「关联系统」组，形成相邻分组。
        return g.group === "运维" ? chunk + linkedGroupHTML : chunk;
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

    const openBtnHTML = activeSiteURL
      ? `<a class="ops-topbar-open" href="${escapeHTML(activeSiteURL)}" target="_blank" rel="noopener">在新窗口打开</a>`
      : "";
    const refreshBtnHTML = activeSiteURL
      ? `<button class="ops-topbar-refresh" id="ops-refresh-btn" type="button" title="刷新当前站点">⟳</button>`
      : "";
    const topbar = el(
      `<header class="ops-topbar">` +
        `<div class="ops-topbar-title">${escapeHTML(title)}</div>` +
        `<div class="ops-topbar-right">${refreshBtnHTML}${openBtnHTML}<span id="ops-clock"></span>` +
        `<div class="ops-avatar">OP</div></div>` +
      `</header>`
    );

    document.body.prepend(topbar);
    document.body.prepend(sidebar);

    const clock = document.getElementById("ops-clock");
    if (clock) {
      const tick = () => (clock.textContent = new Date().toLocaleString("zh-CN"));
      tick();
      setInterval(tick, 1000);
    }

    const logoutBtn = document.getElementById("ops-logout-btn");
    if (logoutBtn) {
      logoutBtn.addEventListener("click", () => {
        fetch("/logout", { method: "POST", credentials: "same-origin", redirect: "manual" })
          .finally(() => window.location.assign("/login"));
      });
    }

    const refreshBtn = document.getElementById("ops-refresh-btn");
    if (refreshBtn && activeSiteURL) {
      refreshBtn.addEventListener("click", () => {
        const iframe = document.querySelector("iframe");
        if (iframe) {
          iframe.src = iframe.src; // 重新加载 iframe
        }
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
    // window.OPS_EMBED_NO_CHROME=true：页面作为其它 ops-site 页面内嵌 iframe 的子文档（如
    // datasource 三 Tab 子页），跳过侧栏/顶栏渲染避免双重 chrome；OpsUI 与弹窗滚动锁仍需保留。
    if (!window.OPS_EMBED_NO_CHROME) render();
    initScrollLock();
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
