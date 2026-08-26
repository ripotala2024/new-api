// latmon 页面逻辑：判定规则配置 + 延迟事件列表 + 处置 + 命中样本抽屉。
// 依赖外壳 shell-nav.js（OpsUI/OpsPerm）与 shell-table.js（OpsTable）。

const esc = OpsTable.esc;

// ---- 状态 ----
const state = {
  status: 'unhandled',
  page: 1,
  pageSize: 20,
  total: 0,
  cfg: null,
  handlingID: 0,
};

// ---- 工具 ----

// api 统一请求入口：非 2xx 抛出带后端 error 文案的异常，调用方只管 catch。
async function api(path, opts) {
  const r = await fetch(path, Object.assign({ credentials: 'same-origin' }, opts || {}));
  const text = await r.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch (_) { /* 非 JSON 响应 */ }
  if (!r.ok) {
    throw new Error((data && data.error) || ('HTTP ' + r.status));
  }
  return data;
}

// fmtLatency 毫秒 → 可读文本。与后端 alert.formatLatency 同口径，
// 保证页面与钉钉告警里看到的是同一种写法。
function fmtLatency(ms) {
  const n = Number(ms) || 0;
  if (n <= 0) return '-';
  if (n < 1000) return n + 'ms';
  return (n / 1000).toFixed(1) + 's';
}

function fmtTime(sec) {
  const n = Number(sec) || 0;
  if (n <= 0) return '-';
  const d = new Date(n * 1000);
  const p = (x) => String(x).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ` +
         `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

// dtToSec 把 datetime-local 的值转 Unix 秒；空值返回 0（不过滤）。
function dtToSec(v) {
  if (!v) return 0;
  const t = new Date(v).getTime();
  return Number.isFinite(t) ? Math.floor(t / 1000) : 0;
}

function setMsg(text) {
  document.getElementById('msg').textContent = text || '';
}

// ---- 判定规则 ----

async function loadConfig() {
  try {
    state.cfg = await api('/f/latmon/api/config');
    renderConfigSummary();
  } catch (e) {
    document.getElementById('cfg-summary').textContent = '规则读取失败：' + e.message;
  }
}

// windowLabel 把秒数写成「5 分钟」这类人读的说法，整分钟才用分钟单位。
function windowLabel(sec) {
  const n = Number(sec) || 0;
  if (n <= 0) return '';
  return n % 60 === 0 ? (n / 60) + ' 分钟' : n + ' 秒';
}

function renderConfigSummary() {
  const c = state.cfg;
  if (!c) return;
  const win = windowLabel(c.window_sec);
  document.getElementById('cfg-summary').textContent =
    `近 ${win}内，同一渠道+模型的调用中延迟 ≥ ${fmtLatency(c.threshold_ms)} 的占比 ` +
    `超过 ${c.ratio_pct}% 即建事件（窗口内至少 ${c.min_samples} 次调用才判定，每 ${c.poll_sec} 秒检查一次）`;
}

function openConfigModal() {
  const c = state.cfg;
  if (!c) return;
  // 阈值与窗口按秒/分钟填，比毫秒好输入；保存时再换算回后端单位。
  document.getElementById('c-threshold').value = Math.round(c.threshold_ms / 1000);
  document.getElementById('c-ratio').value = c.ratio_pct;
  document.getElementById('c-window').value = Math.round(c.window_sec / 60);
  document.getElementById('c-poll').value = c.poll_sec;
  document.getElementById('c-minsample').value = c.min_samples;
  document.getElementById('cfgErr').textContent = '';
  document.getElementById('cfgModal').classList.add('show');
}

function closeConfigModal() {
  document.getElementById('cfgModal').classList.remove('show');
}

async function saveConfig() {
  const errEl = document.getElementById('cfgErr');
  const thresholdSec = Number(document.getElementById('c-threshold').value);
  const windowMin = Number(document.getElementById('c-window').value);
  const body = {
    threshold_ms: Math.round(thresholdSec * 1000),
    ratio_pct: Number(document.getElementById('c-ratio').value),
    window_sec: Math.round(windowMin * 60),
    poll_sec: Number(document.getElementById('c-poll').value),
    min_samples: Number(document.getElementById('c-minsample').value),
  };
  // 前端只做「填了没填」的兜底，取值范围交后端 ValidateConfig 判定，
  // 避免两处各写一套边界而漂移。
  if (!body.threshold_ms || !body.ratio_pct || !body.window_sec ||
      !body.poll_sec || !body.min_samples) {
    errEl.textContent = '所有字段均需填写正整数';
    return;
  }
  try {
    await api('/f/latmon/api/config', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
    closeConfigModal();
    OpsUI.toast('规则已保存，下一轮判定生效', { type: 'ok' });
    await loadConfig();
  } catch (e) {
    errEl.textContent = e.message;
  }
}

// ---- 站点下拉 ----

async function loadStations() {
  try {
    const data = await api('/f/latmon/api/stations');
    const sel = document.getElementById('f-station');
    for (const it of (data.items || [])) {
      const opt = document.createElement('option');
      opt.value = it.id;
      opt.textContent = it.name;
      sel.appendChild(opt);
    }
  } catch (_) { /* 站点列表失败不阻塞主流程，筛选退化为「全部」 */ }
}

// ---- KPI ----

async function loadOverview() {
  try {
    const ov = await api('/f/latmon/api/overview');
    document.getElementById('kpi-unhandled').textContent = ov.unhandled ?? 0;
    document.getElementById('kpi-today').textContent = ov.today_new ?? 0;
    document.getElementById('kpi-calls').textContent = ov.hit_calls ?? 0;
    document.getElementById('kpi-maxlat').textContent = fmtLatency(ov.max_lat_ms);
    document.getElementById('kpi-users').textContent = ov.users ?? 0;
  } catch (_) { /* KPI 失败不影响列表，保持占位符 */ }
}

// ---- 事件列表 ----

function currentFilter() {
  const q = new URLSearchParams();
  if (state.status) q.set('status', state.status);
  const station = document.getElementById('f-station').value;
  if (station) q.set('station', station);
  const channel = document.getElementById('f-channel').value;
  if (channel) q.set('channel_id', channel);
  const model = document.getElementById('f-model').value.trim();
  if (model) q.set('model', model);
  const minLatSec = Number(document.getElementById('f-minlat').value);
  if (minLatSec > 0) q.set('min_latency_ms', String(Math.round(minLatSec * 1000)));
  const start = dtToSec(document.getElementById('f-start').value);
  if (start) q.set('start', String(start));
  const end = dtToSec(document.getElementById('f-end').value);
  if (end) q.set('end', String(end));
  q.set('page', String(state.page));
  q.set('page_size', String(state.pageSize));
  return q;
}

const STATUS_LABEL = {
  unhandled: '<span class="ops-badge ops-badge-red">未处理</span>',
  handled: '<span class="ops-badge ops-badge-green">已处理</span>',
  ignored: '<span class="ops-badge ops-badge-gray">不需要处理</span>',
};

// ratioCell 渲染占比 + 分子分母。只给占比无从判断严重性：62% 可能是 100 次里
// 62 次，也可能是 8 次里 5 次，后者更可能是抽样偶然。
function ratioCell(_v, row) {
  const pct = Number(row.ratio_pct) || 0;
  const cls = pct >= 50 ? 'lm-ratio-high' : pct >= 30 ? 'lm-ratio-mid' : 'lm-ratio-low';
  return `<span class="lm-ratio ${cls}">${pct}%</span>` +
         `<span class="lm-ratio-sub">${row.sample_hit}/${row.sample_total}</span>`;
}

// compositionCell 分列流式/非流式命中数。两者口径不同——流式测首字，非流式测
// 总耗时——全是非流式命中时很可能只是长文本请求正常偏慢而非故障。
function compositionCell(_v, row) {
  const s = Number(row.stream_hits) || 0;
  const n = Number(row.nonstream_hits) || 0;
  const parts = [];
  if (s > 0) parts.push(`<span class="lm-tag lm-tag-stream">流式首字 ${s}</span>`);
  if (n > 0) parts.push(`<span class="lm-tag lm-tag-nonstream">非流式耗时 ${n}</span>`);
  return parts.length ? parts.join(' ') : '-';
}

function actionCell(_v, row) {
  const btns = [`<button class="ops-btn ops-btn-sm lm-act-samples" data-id="${row.id}">样本</button>`];
  if (row.status === 'unhandled') {
    btns.push(`<button class="ops-btn ops-btn-sm ops-btn-primary lm-act-handle" ` +
              `data-id="${row.id}" data-ops-write>处置</button>`);
  } else {
    btns.push(`<button class="ops-btn ops-btn-sm lm-act-reopen" ` +
              `data-id="${row.id}" data-ops-write>改回未处理</button>`);
  }
  return `<div class="lm-actions">${btns.join('')}</div>`;
}

const COLUMNS = [
  { key: 'id', title: 'ID', width: '64px' },
  { key: 'station_id', title: '主站', width: '110px' },
  {
    key: 'channel_name', title: '渠道', maxWidth: '180px', className: 'ops-cell-wrap',
    render: (v, row) => esc(v || '') + `<span class="lm-dim"> #${row.channel_id}</span>`,
  },
  { key: 'model_name', title: '模型', maxWidth: '200px', className: 'ops-cell-wrap' },
  // 标题在 loadEvents 里按当前判定窗口动态改写（见 windowLabel）：
  // 占比是「窗口内」的瞬时观测量，不写清窗口长度会被误读成累计占比。
  { key: 'ratio_pct', title: '超标占比', width: '130px', render: ratioCell },
  {
    key: 'max_latency_ms', title: '延迟(最大/平均)', width: '140px',
    render: (v, row) => `<span class="lm-lat-max">${fmtLatency(v)}</span>` +
                        `<span class="lm-dim"> / ${fmtLatency(row.avg_latency_ms)}</span>`,
  },
  { key: 'stream_hits', title: '命中构成', width: '190px', render: compositionCell },
  {
    key: 'hit_count', title: '累计/令牌', width: '110px',
    render: (v, row) => `${v} 次<span class="lm-dim"> / ${row.token_count} 个</span>`,
  },
  { key: 'last_seen', title: '最近触发', width: '150px', render: (v) => fmtTime(v) },
  { key: 'status', title: '状态', width: '96px', render: (v) => STATUS_LABEL[v] || esc(v) },
  { key: 'resolution', title: '处置说明', maxWidth: '200px', className: 'ops-cell-wrap' },
  { key: '_act', title: '操作', width: '170px', render: actionCell },
];

async function loadEvents() {
  setMsg('加载中…');
  try {
    const data = await api('/f/latmon/api/events?' + currentFilter().toString());
    state.total = data.total || 0;
    // 占比列标题带上当前窗口长度。配置改成 10 分钟后表头同步变成
    //「近 10 分钟超标占比」，避免看着旧标题按旧口径理解数字。
    const win = windowLabel(state.cfg && state.cfg.window_sec);
    const columns = COLUMNS.map((col) => (col.key === 'ratio_pct'
      ? Object.assign({}, col, { title: win ? `近${win}超标占比` : '超标占比' })
      : col));
    OpsTable.render('#listMount', {
      columns,
      rows: data.items || [],
      title: '延迟事件',
      empty: '暂无延迟事件',
    });
    const pages = Math.max(1, Math.ceil(state.total / state.pageSize));
    document.getElementById('pageInfo').textContent =
      `第 ${state.page} / ${pages} 页 · 共 ${state.total} 条`;
    setMsg('');
    // 表格是重渲染出来的，权限禁用必须每次重新施加。
    OpsPerm.applyReadonly('#listMount');
  } catch (e) {
    setMsg('');
    OpsUI.toast('加载失败：' + e.message, { type: 'err' });
  }
}

async function refreshAll() {
  await Promise.all([loadOverview(), loadEvents()]);
}

// ---- 处置 ----

function openHandleModal(id) {
  state.handlingID = id;
  document.getElementById('handleModalTitle').textContent = `处置事件 #${id}`;
  document.getElementById('h-resolution').value = '';
  const first = document.querySelector('input[name="hstatus"][value="handled"]');
  if (first) first.checked = true;
  document.getElementById('handleModal').classList.add('show');
}

function closeHandleModal() {
  document.getElementById('handleModal').classList.remove('show');
  state.handlingID = 0;
}

async function submitHandle() {
  const id = state.handlingID;
  if (!id) return;
  const resolution = document.getElementById('h-resolution').value.trim();
  if (!resolution) {
    OpsUI.toast('请填写处理方案或原因', { type: 'err' });
    return;
  }
  const picked = document.querySelector('input[name="hstatus"]:checked');
  try {
    await api(`/f/latmon/api/events/${id}/handle`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ status: picked ? picked.value : 'handled', resolution }),
    });
    closeHandleModal();
    OpsUI.toast('已处置', { type: 'ok' });
    await refreshAll();
  } catch (e) {
    OpsUI.toast('处置失败：' + e.message, { type: 'err' });
  }
}

async function reopenEvent(id) {
  const ok = await OpsUI.confirm({
    title: '改回未处理',
    message: `事件 #${id} 将重新开始接收新的超标样本，告警收敛也会重置。确认？`,
    danger: false,
  });
  if (!ok) return;
  try {
    await api(`/f/latmon/api/events/${id}/reopen`, { method: 'POST' });
    OpsUI.toast('已改回未处理', { type: 'ok' });
    await refreshAll();
  } catch (e) {
    OpsUI.toast('操作失败：' + e.message, { type: 'err' });
  }
}

// ---- 命中样本抽屉 ----

// 抽屉状态：长期未处置的事件样本会累积到几千条，一次全拉既耗内存也拖慢
// 渲染，因此按 SP_PAGE_SIZE 分页取，切 tab / 翻页都只请求当前这一页。
const SP_PAGE_SIZE = 20;
const spState = { eventID: 0, scope: 'window', page: 1, total: 0 };

function openSamples(id) {
  spState.eventID = id;
  spState.scope = 'window';
  spState.page = 1;
  document.getElementById('drawerTitle').textContent = `事件 #${id} 的命中样本`;
  syncTabs();
  document.getElementById('sampleDrawer').classList.add('show');
  return loadSamples();
}

// syncTabs 让 tab 的选中态与 spState.scope 一致，并把窗口长度写进标签文案。
function syncTabs() {
  const win = windowLabel(state.cfg && state.cfg.window_sec);
  document.getElementById('tab-window').textContent = win ? `近${win}` : '当前窗口';
  document.querySelectorAll('#drawerTabs .lm-tab').forEach((btn) => {
    btn.classList.toggle('is-active', btn.dataset.scope === spState.scope);
  });
}

async function loadSamples() {
  const body = document.getElementById('drawerBody');
  const foot = document.getElementById('drawerFoot');
  body.innerHTML = '<div class="ops-empty">加载中…</div>';
  foot.hidden = true;
  try {
    const qs = new URLSearchParams({
      scope: spState.scope,
      page: String(spState.page),
      page_size: String(SP_PAGE_SIZE),
    });
    const data = await api(`/f/latmon/api/events/${spState.eventID}/samples?${qs}`);
    const items = data.items || [];
    spState.total = data.total || 0;
    if (!items.length) {
      body.innerHTML = spState.scope === 'window'
        ? '<div class="ops-empty">当前窗口内没有超标调用（该事件可能已恢复，切「全部」看历史）</div>'
        : '<div class="ops-empty">暂无样本</div>';
      return;
    }
    // 抽屉里用轻量表格而非 OpsTable：OpsTable 自带 ops-card 外框，
    // 嵌在抽屉里会出现双层卡片边框。
    const rows = items.map((sp) => `
      <tr>
        <td>${fmtTime(sp.created_at)}</td>
        <td class="lm-lat-max">${fmtLatency(sp.latency_ms)}</td>
        <td>${sp.is_stream
              ? '<span class="lm-tag lm-tag-stream">流式首字</span>'
              : '<span class="lm-tag lm-tag-nonstream">非流式耗时</span>'}</td>
        <td>${esc(sp.username || '-')}</td>
        <td>${esc(sp.token_name || '-')}</td>
        <td class="lm-mono">${esc(sp.request_id || '-')}</td>
      </tr>`).join('');
    const scopeNote = spState.scope === 'window'
      ? `近${windowLabel(data.window_sec) || '一个窗口'}内`
      : '全部历史';
    const from = (spState.page - 1) * SP_PAGE_SIZE + 1;
    body.innerHTML =
      `<div class="lm-drawer-note">${scopeNote}共 ${spState.total} 条，` +
      `按时间倒序显示第 ${from}-${from + items.length - 1} 条</div>` +
      `<table class="ops-table lm-sample-table"><thead><tr>` +
      `<th>时间</th><th>延迟</th><th>类型</th><th>用户</th><th>令牌</th><th>请求 ID</th>` +
      `</tr></thead><tbody>${rows}</tbody></table>`;
    renderSamplePager();
  } catch (e) {
    body.innerHTML = `<div class="ops-empty">加载失败：${esc(e.message)}</div>`;
  }
}

// renderSamplePager 只在超过一页时露出页脚，单页事件不必多这一行。
function renderSamplePager() {
  const foot = document.getElementById('drawerFoot');
  const pages = Math.max(1, Math.ceil(spState.total / SP_PAGE_SIZE));
  foot.hidden = pages <= 1;
  document.getElementById('spPageInfo').textContent = `第 ${spState.page} / ${pages} 页`;
  document.getElementById('btn-sp-prev').disabled = spState.page <= 1;
  document.getElementById('btn-sp-next').disabled = spState.page >= pages;
}

function closeDrawer() {
  document.getElementById('sampleDrawer').classList.remove('show');
}

// ---- 事件绑定 ----

function bindEvents() {
  // 状态胶囊：切换即重置到第一页，否则会停在旧页码上看到空列表。
  for (const pill of document.querySelectorAll('.lm-pill')) {
    pill.addEventListener('click', () => {
      for (const p of document.querySelectorAll('.lm-pill')) p.classList.remove('active');
      pill.classList.add('active');
      state.status = pill.dataset.status || '';
      state.page = 1;
      loadEvents();
    });
  }

  document.getElementById('btn-query').addEventListener('click', () => {
    state.page = 1;
    loadEvents();
  });

  document.getElementById('btn-reset').addEventListener('click', () => {
    for (const id of ['f-channel', 'f-model', 'f-minlat', 'f-start', 'f-end']) {
      document.getElementById(id).value = '';
    }
    document.getElementById('f-station').value = '';
    state.page = 1;
    loadEvents();
  });

  document.getElementById('btn-prev').addEventListener('click', () => {
    if (state.page <= 1) return;
    state.page -= 1;
    loadEvents();
  });

  document.getElementById('btn-next').addEventListener('click', () => {
    if (state.page * state.pageSize >= state.total) return;
    state.page += 1;
    loadEvents();
  });

  document.getElementById('btn-cfg').addEventListener('click', openConfigModal);
  document.getElementById('btn-cfg-cancel').addEventListener('click', closeConfigModal);
  document.getElementById('btn-cfg-ok').addEventListener('click', saveConfig);

  document.getElementById('btn-h-cancel').addEventListener('click', closeHandleModal);
  document.getElementById('btn-h-ok').addEventListener('click', submitHandle);

  document.getElementById('btn-drawer-close').addEventListener('click', closeDrawer);

  // 切 tab 回到第 1 页：两个 scope 的总数不同，沿用旧页码可能直接越界成空页。
  document.querySelectorAll('#drawerTabs .lm-tab').forEach((btn) => {
    btn.addEventListener('click', () => {
      if (spState.scope === btn.dataset.scope) return;
      spState.scope = btn.dataset.scope;
      spState.page = 1;
      syncTabs();
      loadSamples();
    });
  });

  document.getElementById('btn-sp-prev').addEventListener('click', () => {
    if (spState.page <= 1) return;
    spState.page -= 1;
    loadSamples();
  });

  document.getElementById('btn-sp-next').addEventListener('click', () => {
    if (spState.page * SP_PAGE_SIZE >= spState.total) return;
    spState.page += 1;
    loadSamples();
  });
  // 抽屉遮罩点击关闭：只在点到遮罩本体时触发，点内容区不关。
  document.getElementById('sampleDrawer').addEventListener('click', (e) => {
    if (e.target.id === 'sampleDrawer') closeDrawer();
  });

  // 行内操作按钮走事件委托：表格每次查询都重渲染，直接绑会随 innerHTML 丢失。
  document.getElementById('listMount').addEventListener('click', (e) => {
    const samples = e.target.closest('.lm-act-samples');
    if (samples) { openSamples(Number(samples.dataset.id)); return; }
    const handle = e.target.closest('.lm-act-handle');
    if (handle) { openHandleModal(Number(handle.dataset.id)); return; }
    const reopen = e.target.closest('.lm-act-reopen');
    if (reopen) { reopenEvent(Number(reopen.dataset.id)); }
  });
}

// ---- 启动 ----

// 支持 ?event=<id> 深链：钉钉告警里的「查看详情」带这个参数进来，
// 直接把该事件的样本抽屉打开，省掉在列表里翻找的一步。
function openDeepLink() {
  const id = Number(new URLSearchParams(location.search).get('event'));
  if (id > 0) openSamples(id);
}

(async function init() {
  bindEvents();
  await Promise.all([loadConfig(), loadStations()]);
  await refreshAll();
  // 页面级只读禁用：表格外的「修改规则」按钮也要按权限禁用。
  OpsPerm.applyReadonly(document.body);
  openDeepLink();
})();
