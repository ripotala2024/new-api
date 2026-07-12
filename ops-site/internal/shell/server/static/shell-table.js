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

    // colStyle：把列的可选 width / maxWidth 汇成内联 style（用于列宽约束 + 换行）。
    // width 固定列宽；maxWidth 上限（超出触发单元格内换行，配合 CSS white-space)。
    const colStyle = (c) => {
      const s = [];
      if (c.width) s.push(`width:${c.width}`);
      if (c.maxWidth) s.push(`max-width:${c.maxWidth}`);
      return s.length ? ` style="${s.join(";")}"` : "";
    };
    // colClass：列可选 className，附加到 th/td（如 ops-cell-wrap 允许换行）。
    const colClass = (c) => (c.className ? ` class="${esc(c.className)}"` : "");

    const thead =
      `<thead><tr>` +
      cols.map((c) => `<th${colClass(c)}${colStyle(c)}>${esc(c.title)}</th>`).join("") +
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
              .map((c) => {
                // render 返回的是已构造好的 HTML 片段，调用方负责转义；
                // 无 render 时默认按文本转义 row[c.key]。
                const cell = c.render ? c.render(row[c.key], row) : esc(row[c.key]);
                return `<td${colClass(c)}${colStyle(c)}>${cell}</td>`;
              })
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
