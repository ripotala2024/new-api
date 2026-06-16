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

    const topbar = el(
      `<header class="ops-topbar">` +
        `<div class="ops-topbar-title">${escapeHTML(title)}</div>` +
        `<div class="ops-topbar-right"><span id="ops-clock"></span>` +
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
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", render);
  } else {
    render();
  }
})();
