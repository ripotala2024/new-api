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
