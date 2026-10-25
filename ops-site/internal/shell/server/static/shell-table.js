// shell-table.js — 共享表格组件，视觉基线 = channel 页。
// 用法：
//   OpsTable.render("#mount", {
//     columns: [{key:"id", title:"ID"}, {key:"name", title:"名称", render:(v,row)=>...}],
//     rows: [...],
//     title: "渠道列表",
//     empty: "暂无数据",
//   });
//
// 窄屏（<=768px）自动渲染三层卡片而非表格，列的归属由可选字段 columns[].mobile 决定：
//   "primary"   → 卡片主行（首个作标题，其余靠右作数值）
//   "secondary" → 徽章行
//   "fold"（缺省）→ 「详情」折叠区
// 缺省是 fold 而非丢弃：既有页面的 columns 全不带 mobile，一列不丢是硬契约。
(function () {
  function esc(s) {
    return String(s == null ? "" : s).replace(/[&<>"']/g, (c) => ({
      "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
    }[c]));
  }

  function isNarrow() {
    return window.matchMedia("(max-width: 768px)").matches;
  }

  // cellHTML：取单元格 HTML。render 返回的是已构造好的片段（调用方负责转义），
  // 无 render 时按文本转义 row[key]。表格态与卡片态共用，保证两态内容一致。
  function cellHTML(c, row) {
    return c.render ? c.render(row[c.key], row) : esc(row[c.key]);
  }

  // layer：把列按 mobile 字段分三层。无 primary 时（既有页面都没标注）把首列升为标题，
  // 其余留在折叠区——卡片必须有可识别的标题，但一列都不能丢。
  function layer(cols) {
    const primary = cols.filter((c) => c.mobile === "primary");
    const secondary = cols.filter((c) => c.mobile === "secondary");
    const fold = cols.filter((c) => c.mobile !== "primary" && c.mobile !== "secondary");
    if (primary.length) return { primary, secondary, fold, titleFromFold: false };
    return { primary: fold.slice(0, 1), secondary, fold: fold.slice(1), titleFromFold: true };
  }

  function cardsHTML(cols, rows, empty) {
    if (!rows.length) return `<div class="ops-empty">${esc(empty)}</div>`;
    const L = layer(cols);
    const titleCol = L.primary[0];
    const valueCols = L.primary.slice(1);

    return rows
      .map((row) => {
        // 主行：标题列在左（无标注时额外显示列名，避免「1024」这种裸值无从理解），
        // 其余 primary 列靠右作数值，每个带列名做单位行。
        const titleCell = titleCol
          ? `<div class="ops-card-id">` +
            `<div class="ops-card-name">${cellHTML(titleCol, row)}</div>` +
            (L.titleFromFold ? `<div class="ops-card-sub">${esc(titleCol.title)}</div>` : "") +
            `</div>`
          : "";
        const valueCells = valueCols
          .map(
            (c) =>
              `<div class="ops-card-val">` +
              `<div class="n">${cellHTML(c, row)}</div>` +
              `<div class="u">${esc(c.title)}</div>` +
              `</div>`
          )
          .join("");
        const top = `<div class="ops-card-top">${titleCell}${valueCells}</div>`;

        const meta = L.secondary.length
          ? `<div class="ops-card-meta">` +
            L.secondary.map((c) => `<span class="ops-card-tag">${cellHTML(c, row)}</span>`).join("") +
            `</div>`
          : "";

        const acts = L.fold.length
          ? `<div class="ops-card-acts"><button type="button" class="ops-card-more">详情</button></div>`
          : "";
        const detail = L.fold.length
          ? `<div class="ops-card-detail">` +
            L.fold
              .map(
                (c) =>
                  `<div><div class="l">${esc(c.title)}</div><div class="v">${cellHTML(c, row)}</div></div>`
              )
              .join("") +
            `</div>`
          : "";

        return `<div class="ops-card-item">${top}${meta}${acts}${detail}</div>`;
      })
      .join("");
  }

  // 折叠交互用事件委托绑在 host 上（每个 host 只绑一次），重渲染后不泄漏监听。
  const delegated = new WeakSet();
  function bindFold(host) {
    if (delegated.has(host)) return;
    delegated.add(host);
    host.addEventListener("click", (e) => {
      const btn = e.target.closest(".ops-card-more");
      if (!btn || !host.contains(btn)) return;
      const item = btn.closest(".ops-card-item");
      const detail = item && item.querySelector(".ops-card-detail");
      if (!detail) return;
      const open = detail.classList.toggle("open");
      btn.textContent = open ? "收起" : "详情";
    });
  }

  // lastRender 记住每个挂载点最近一次的入参，供跨断点自动重渲染。
  // 不这样做的话，拖窗/旋屏跨过 768px 后形态会卡在旧的一侧：窄屏渲染的卡片留在
  // 桌面上，而 .ops-card-detail 的 display:none 在媒体查询内，折叠区会全部摊开。
  const lastRender = new WeakMap();
  let breakpointBound = false;
  function bindBreakpoint() {
    if (breakpointBound) return;
    breakpointBound = true;
    window.matchMedia("(max-width: 768px)").addEventListener("change", () => {
      document.querySelectorAll("[data-ops-table]").forEach((h) => {
        const last = lastRender.get(h);
        if (last) render(h, last);
      });
    });
  }

  function render(mount, opts) {
    const host = typeof mount === "string" ? document.querySelector(mount) : mount;
    if (!host) return;
    host.setAttribute("data-ops-table", "");
    lastRender.set(host, opts);
    bindBreakpoint();
    const cols = opts.columns || [];
    const rows = opts.rows || [];
    const title = opts.title || "";
    const empty = opts.empty || "暂无数据";

    const head =
      `<div class="ops-table-head">` +
      `<span class="ops-table-title">${esc(title)}</span>` +
      `<span class="ops-table-count">${rows.length ? "共 " + rows.length + " 条" : ""}</span>` +
      `</div>`;

    if (isNarrow()) {
      host.innerHTML =
        `<div class="ops-card ops-card-list">${head}${cardsHTML(cols, rows, empty)}</div>`;
      bindFold(host);
      return;
    }

    // colStyle：把列的可选 width / maxWidth 汇成内联 style（用于列宽约束 + 换行）。
    // width 固定列宽；maxWidth 上限（超出触发单元格内换行，配合 CSS white-space)。
    const colStyle = (c) => {
      const s = [];
      if (c.width) s.push(`width:${c.width}`);
      if (c.maxWidth) s.push(`max-width:${c.maxWidth}`);
      return s.length ? ` style="${s.join(";")}"` : "";
    };
    // colClass：列可选 className，附加到 th/td（如 ops-cell-wrap 允许换行）。
    // sortKey 列额外带 .sortable + data-k，与各页既有表头排序 DOM 契约一致。
    const colClass = (c) => {
      const cs = [];
      if (c.className) cs.push(c.className);
      if (c.sortKey) cs.push("sortable");
      return cs.length ? ` class="${esc(cs.join(" "))}"` : "";
    };

    // sortKey/sort：可选的表头排序支持。组件只渲染 DOM（.sortable + data-k + 箭头
    // 与升降序 class），交互逻辑留在页内——排序口径（字段取值、空值归位）是业务知识。
    const sort = opts.sort || {};
    const thSort = (c) => {
      if (!c.sortKey) return { attr: "", cls: "", arr: "" };
      const on = sort.key === c.sortKey;
      const asc = sort.dir === "asc";
      return {
        attr: ` data-k="${esc(c.sortKey)}"`,
        cls: on ? (asc ? " sort-asc" : " sort-desc") : "",
        arr: ` <span class="arr">${on ? (asc ? "▲" : "▼") : "▲▼"}</span>`,
      };
    };

    const thead =
      `<thead><tr>` +
      cols.map((c) => {
        const s = thSort(c);
        // th 的 class 由 colClass 产出，升降序 class 需合并进同一属性，故此处重拼。
        const base = colClass(c).replace(/^ class="|"$/g, "");
        const clsAttr = base || s.cls ? ` class="${esc((base + s.cls).trim())}"` : "";
        const titleAttr = c.titleAttr ? ` title="${esc(c.titleAttr)}"` : "";
        return `<th${clsAttr}${colStyle(c)}${s.attr}${titleAttr}>${esc(c.title)}${s.arr}</th>`;
      }).join("") +
      `</tr></thead>`;

    // rowKey：可选，指定行主键字段名。启用后 <tr> 带 data-row-key + 可点击样式，
    // 供调用方用事件委托实现整行点击（不在组件内绑事件，避免影响未启用的页面）。
    const rowKey = opts.rowKey || "";

    let tbody;
    if (!rows.length) {
      tbody = `<tbody><tr><td colspan="${cols.length}"><div class="ops-empty">${esc(empty)}</div></td></tr></tbody>`;
    } else {
      tbody =
        `<tbody>` +
        rows
          .map((row) => {
            const tds = cols
              .map((c) => `<td${colClass(c)}${colStyle(c)}>${cellHTML(c, row)}</td>`)
              .join("");
            const trAttr = rowKey
              ? ` class="ops-row-click" data-row-key="${esc(row[rowKey])}"`
              : "";
            return `<tr${trAttr}>${tds}</tr>`;
          })
          .join("") +
        `</tbody>`;
    }

    host.innerHTML = `<div class="ops-card">${head}<table>${thead}${tbody}</table></div>`;
  }

  window.OpsTable = { render: render, esc: esc };
})();
