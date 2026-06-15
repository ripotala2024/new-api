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
    const nav = (await fetchJSON("/api/nav")) || [];
    const active = window.OPS_ACTIVE || "";
    const title = (nav.find((n) => n.id === active) || {}).title || "运管平台";

    const links = nav
      .map(
        (n) =>
          `<a href="${n.path}" class="${n.id === active ? "active" : ""}">${escapeHTML(
            n.title
          )}</a>`
      )
      .join("");

    const sidebar = el(
      `<aside class="ops-sidebar">` +
        `<div class="ops-logo">` +
          `<div class="ops-logo-icon">运</div>` +
          `<div><div class="ops-logo-text">运管平台</div>` +
          `<div class="ops-logo-sub">ops-site</div></div>` +
        `</div>` +
        `<nav class="ops-nav">${links}</nav>` +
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
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", render);
  } else {
    render();
  }
})();
