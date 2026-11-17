// 用户余额监控页：跨站看板 + 站点阈值配置 + 监控名单维护。
// 铁律 11/12：提示走 OpsUI.toast，确认走 OpsUI.confirm，模态禁点遮罩关闭。
// 注：window.OPS_ACTIVE 在 index.html 里、shell-nav.js 之前赋值，此处不重复设置。

const P = '/f/userbalance/api';
const $ = s => document.querySelector(s);
const $$ = s => Array.from(document.querySelectorAll(s));
const esc = s => String(s == null ? '' : s).replace(/[&<>"']/g,
  c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

const PAGE_SIZE = 50;
let items = [], stations = [], stationCfg = {}, errors = [];
let sortKey = 'balance', sortDir = 'asc', page = 1, lastLoaded = 0;

// —— 工具 ——
// 额度一律显示主站返回的 quota 原始整数，只加千分位。
// 不换算货币：主站 API 的 quota 没有货币属性，运管端换算就是替业务站猜口径。
// 金额一律用后端算好的显示文本（带符号，口径与业务站一致）；后端换算，前端不碰货币。
// disp 为空时退回 quota 整数（TOKENS 模式或旧数据），保证不出现空白。
const money = (disp, rawQuota) => {
  if (disp) return disp;
  return rawQuota == null ? '—' : Number(rawQuota).toLocaleString('en-US');
};

function relTime(sec) {
  if (!sec) return '—';
  const diff = Math.max(0, Math.floor(Date.now() / 1000) - sec);
  if (diff < 60) return diff + '秒前';
  if (diff < 3600) return Math.floor(diff / 60) + '分钟前';
  if (diff < 86400) return Math.floor(diff / 3600) + '小时前';
  return Math.floor(diff / 86400) + '天前';
}

function fmtDate(sec) {
  const d = new Date(sec * 1000);
  const p = n => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

// 过期列：用户无过期概念显示 —；-1 为永不过期；否则日期 + 剩余天数着色。
function expireCell(it) {
  if (it.kind !== 'token') return '<span class="obj-sub">—</span>';
  if (it.expired_time === -1 || !it.expired_time) return '<span class="obj-sub">永不过期</span>';
  const now = Math.floor(Date.now() / 1000);
  const days = Math.floor((it.expired_time - now) / 86400);
  const when = esc(fmtDate(it.expired_time));
  if (it.expiry_state === 'expired' || it.expired_time <= now) {
    return `<div class="exp-gone">已过期</div><div class="obj-sub">${when}</div>`;
  }
  const cls = it.expiry_state === 'soon' ? 'exp-soon' : '';
  return `<div class="${cls}">剩 ${days} 天</div><div class="obj-sub">${when}</div>`;
}

// —— 站点汇总卡 ——
function renderCards() {
  let h = '';
  stations.forEach(s => {
    const cfg = stationCfg[s.station_id] || {};
    const sym = cfg.currency_symbol || '';
    const fmtTh = v => (v ? sym + Number(v).toLocaleString('en-US', { minimumFractionDigits: sym ? 2 : 0, maximumFractionDigits: sym ? 2 : 0 }) : '未设');
    const thTxt = `用户 ${fmtTh(cfg.user_threshold_disp)} · 令牌 ${fmtTh(cfg.token_threshold_disp)} · 临期 ${cfg.expiry_days || 0} 天`;
    h += `<div class="ub-card">
      <div class="ub-card-hd">
        <span class="ub-card-name" title="${esc(s.station_name)}">${esc(s.station_name)}</span>
        <button class="ub-card-cfg" data-ops-write onclick="openCfg('${esc(s.station_id)}')">配置阈值</button>
      </div>
      <div class="ub-card-row">
        <span><b>${s.user_count}</b>用户</span>
        <span><b>${s.token_count}</b>令牌</span>
        <span class="warn"><b>${s.below_count}</b>额度告警</span>
        <span class="soon"><b>${s.expiring_count}</b>临期</span>
      </div>
      <div class="ub-card-th">${esc(thTxt)}</div>
      ${s.truncated ? `<div class="ub-card-trunc">⚠ 对象数超过单轮上限，列表可能不完整</div>` : ''}
    </div>`;
  });
  // 采集失败的站仍保留「配置阈值」入口：改阈值不依赖站点可达，
  // 否则站点一坏就再也调不了它的阈值。
  errors.forEach(e => {
    h += `<div class="ub-card is-err">
      <div class="ub-card-hd">
        <span class="ub-card-name">${esc(e.station_name || e.station_id)}</span>
        <button class="ub-card-cfg" data-ops-write onclick="openCfg('${esc(e.station_id)}')">配置阈值</button>
      </div>
      <div class="ub-card-err">采集失败：${esc(e.error)}</div>
    </div>`;
  });
  $('#cards').innerHTML = h || '<div class="ops-empty">暂无站点，请先在「数据源设置」添加运营站点</div>';
}

// —— 排序 ——
function sortVal(it, k) {
  switch (k) {
    case 'name': return it.name || '';
    case 'station': return it.station_name || '';
    case 'balance': return it.unlimited ? Number.MAX_SAFE_INTEGER : (it.quota ?? 0);
    case 'used': return it.used_quota ?? 0;
    case 'threshold': return it.effective_threshold ?? 0;
    // 永不过期(-1)与用户(0)排到最后，避免把「无过期」当成最紧急。
    case 'expire': return (it.expired_time > 0) ? it.expired_time : Number.MAX_SAFE_INTEGER;
  }
  return 0;
}

// 表头排序：委托绑在挂载点上而非 thead——OpsTable.render 每次重建 thead，
// 直绑会在第一次重渲染后失效。箭头与升降序 class 由组件按 opts.sort 渲染。
$('#tableMount').addEventListener('click', e => {
  const th = e.target.closest('th[data-k]');
  if (!th) return;
  const k = th.dataset.k;
  sortDir = sortKey === k ? (sortDir === 'asc' ? 'desc' : 'asc') : 'asc';
  sortKey = k;
  page = 1;
  renderTable();
});

// —— 表格 ——
function renderTable() {
  const sorted = items.slice().sort((a, b) => {
    const x = sortVal(a, sortKey), y = sortVal(b, sortKey);
    if (typeof x === 'string') return sortDir === 'asc' ? x.localeCompare(y) : y.localeCompare(x);
    return sortDir === 'asc' ? x - y : y - x;
  });
  const totalPages = Math.max(1, Math.ceil(sorted.length / PAGE_SIZE));
  if (page > totalPages) page = totalPages;
  const slice = sorted.slice((page - 1) * PAGE_SIZE, page * PAGE_SIZE);

  // 单元格构造函数：原 <tr> 拼接里的逻辑逐个提出来，供 columns[].render 复用。
  // 窄屏卡片态与宽屏表格态共用同一套，两态内容不会分叉。
  const balCell = (it) => {
    if (it.unlimited) return '<span class="bal bal-inf">无限额度</span>';
    const cls = it.state === 'below' ? 'bal-warn' : 'bal-ok';
    return `<span class="bal ${cls}">${money(it.balance_display, it.quota)}</span>`;
  };
  const badgeCell = (it) => {
    const badges = [];
    if (it.state === 'below') badges.push('<span class="ops-badge ops-badge-red">⚠ 额度不足</span>');
    if (it.expiry_state === 'expired') badges.push('<span class="ops-badge ops-badge-red">已过期</span>');
    else if (it.expiry_state === 'soon') badges.push('<span class="ops-badge ops-badge-amber">临期</span>');
    if (!badges.length) {
      badges.push(it.status === 1
        ? '<span class="ops-badge ops-badge-green">正常</span>'
        : `<span class="ops-badge ops-badge-gray">${esc(it.status_name)}</span>`);
    }
    return badges.join(' ');
  };
  const thresholdCell = (it) => it.effective_threshold > 0
    ? money(it.threshold_display, it.effective_threshold) + (it.override_threshold > 0 ? ' <span class="obj-sub">(覆盖)</span>' : '')
    : '<span class="obj-sub">未设</span>';
  // 监控列：已监控时把「状态」与「可点的动作」拆开——原先只有一个「已监控」按钮，
  // 看着像状态标识，没人知道点它能改阈值。
  // 告警收敛摘要：已发过报且未静默 → 静默按钮；已静默 → 灰标。与 datasource 监控页一致。
  const watchCell = (it) => {
    const key = `${it.station_id}|${it.kind}|${it.object_id}`;
    const btn = it.watched
      ? `<span class="watched-tag" title="已加入告警名单"><span class="star">★</span> 已监控</span>` +
        ` <button class="ops-btn ops-btn-sm" data-ops-write title="设置该对象的独立阈值，或移出监控" onclick="openWatch('${key}')">阈值…</button>`
      : `<button class="ops-btn ops-btn-sm" data-ops-write onclick="addWatch('${key}')">加入监控</button>`;
    let ackHtml = '';
    if (it.watched && it.alert_sent_count > 0) {
      ackHtml = it.alert_acked
        ? ` <span class="ops-badge ops-badge-gray" title="告警已人工确认，条件恢复后自动重置">已确认</span>`
        : ` <span class="seq-tag" title="已发送提醒，恢复或人工确认前不再重发">已提醒</span>` +
          ` <button class="ops-btn ops-btn-sm" data-ops-write title="静默该对象当前全部告警，恢复后自动重置" onclick="ackAlerts(${it.watch_id})">🔕</button>`;
    }
    return btn + ackHtml;
  };

  OpsTable.render('#tableMount', {
    title: '监控对象',
    empty: '没有匹配的对象',
    sort: { key: sortKey, dir: sortDir },
    // 列顺序严格保持改造前的 PC 表头顺序（零回归）；移动端的三层归属由
    // mobile 字段表达，与列顺序无关——卡片态按 primary/secondary/fold 分层取用。
    columns: [
      { key: 'name', title: '对象', sortKey: 'name', mobile: 'primary',
        render: (v, it) => `<div class="obj-name">${esc(it.name)}</div>`
          + (it.owner ? `<div class="obj-sub">所属 ${esc(it.owner)}</div>` : '') },
      { key: 'kind', title: '类型', mobile: 'secondary',
        render: (v, it) => `<span class="kind-tag kind-${it.kind}">${it.kind === 'user' ? '用户' : '令牌'}</span>` },
      { key: 'station_name', title: '站点', sortKey: 'station', mobile: 'secondary',
        render: (v, it) => esc(it.station_name) + `<div class="obj-sub">${esc(it.group || '')}</div>` },
      { key: 'quota', title: '剩余额度', sortKey: 'balance', mobile: 'primary',
        titleAttr: '按各站显示口径换算，与用户在业务站看到的金额一致',
        render: (v, it) => balCell(it) },
      { key: 'used_quota', title: '已用', sortKey: 'used', mobile: 'fold',
        render: (v, it) => money(it.used_display, it.used_quota) },
      { key: 'effective_threshold', title: '生效阈值', sortKey: 'threshold', mobile: 'fold',
        render: (v, it) => thresholdCell(it) },
      { key: 'expired_time', title: '过期时间', sortKey: 'expire', mobile: 'fold',
        render: (v, it) => expireCell(it) },
      { key: 'state', title: '状态', mobile: 'secondary', render: (v, it) => badgeCell(it) },
      { key: 'watched', title: '监控', mobile: 'secondary', className: 'ub-col-act',
        render: (v, it) => watchCell(it) },
    ],
    rows: slice,
  });
  $('#cnt').textContent = `共 ${sorted.length} 个对象`;
  $('#pageInfo').textContent = `第 ${page} / ${totalPages} 页`;
  $('#btn-prev').disabled = page <= 1;
  $('#btn-next').disabled = page >= totalPages;
  if (window.OpsPerm) OpsPerm.applyReadonly();
}

$('#btn-prev').onclick = () => { if (page > 1) { page--; renderTable(); } };
$('#btn-next').onclick = () => { page++; renderTable(); };

// —— 数据加载 ——
async function loadStations() {
  const r = await fetch(P + '/stations');
  const d = await r.json();
  if (!r.ok) throw new Error(d.error || '站点加载失败');
  const list = d.stations || [];
  stationCfg = {};
  list.forEach(s => { stationCfg[s.station_id] = s; });
  const sel = $('#f-station');
  const cur = sel.value;
  sel.innerHTML = '<option value="">全部站点</option>' +
    list.map(s => `<option value="${esc(s.station_id)}">${esc(s.station_name)}</option>`).join('');
  sel.value = cur;
}

async function load() {
  const q = new URLSearchParams();
  const st = $('#f-station').value;
  if (st) q.set('station', st);
  if ($('#f-kind').value) q.set('kind', $('#f-kind').value);
  if ($('#f-keyword').value.trim()) q.set('keyword', $('#f-keyword').value.trim());
  if ($('#f-group').value.trim()) q.set('group', $('#f-group').value.trim());
  const status = $('#f-status').value;
  if (status) q.set('status', status);
  if ($('#f-watched').checked) q.set('only_watched', '1');
  if ($('#f-below').checked) q.set('only_below', '1');

  $('#msg').textContent = '加载中…';
  try {
    const r = await fetch(`${P}/overview?${q}`, { cache: 'no-store' });
    const d = await r.json();
    if (!r.ok) throw new Error(d.error || '加载失败');
    items = d.items || [];
    stations = d.stations || [];
    errors = d.errors || [];
    lastLoaded = Date.now();
    $('#msg').textContent = '';
    renderCards();
    renderTable();
    updateAgo();
    fillGroups();
  } catch (e) {
    $('#msg').innerHTML = `<span class="ops-err">${esc(e.message)}</span>`;
    $('#tbody').innerHTML = `<tr><td colspan="9"><div class="ops-empty ops-err">${esc(e.message)}</div></td></tr>`;
  }
}

// 分组 datalist 从当前结果里归集，省一次接口。
function fillGroups() {
  const set = new Set();
  items.forEach(it => { if (it.group) set.add(it.group); });
  $('#dl-group').innerHTML = Array.from(set).sort()
    .map(g => `<option value="${esc(g)}">`).join('');
}

$('#btn-query').onclick = () => { page = 1; closeFilter(); load(); };
$('#btn-clear').onclick = () => {
  for (const id of ['#f-keyword', '#f-group']) {
    const input = $(id);
    input.value = '';
    input.dispatchEvent(new Event('input', { bubbles: true }));
  }
  $('#btn-query').click();
};

// —— 窄屏筛选抽屉 ——
// 它承载用户输入（名称、分组等），故点遮罩一律不关闭（铁律 12），
// 只能点「取消」或「查询」收起——否则手指划到屏边就丢掉已填条件。
function openFilter() { document.body.classList.add('ub-filter-open'); }
function closeFilter() { document.body.classList.remove('ub-filter-open'); }
$('#btn-filter-open').onclick = openFilter;
$('#btn-filter-cancel').onclick = closeFilter;
// 遮罩只吞事件，不关闭。
$('#filterOverlay').addEventListener('click', (e) => { e.stopPropagation(); });
$('#f-station').onchange = () => { page = 1; load(); };
$('#f-kind').onchange = () => { page = 1; load(); };
$('#f-status').onchange = () => { page = 1; load(); };
$('#f-watched').onchange = () => { page = 1; load(); };
$('#f-below').onchange = () => { page = 1; load(); };
$('#f-keyword').onkeydown = e => { if (e.key === 'Enter') { page = 1; load(); } };
$('#f-group').onkeydown = e => { if (e.key === 'Enter') { page = 1; load(); } };

const refreshBtn = $('#refreshBtn');
refreshBtn.onclick = async () => {
  refreshBtn.disabled = true;
  refreshBtn.classList.add('is-spinning');
  try {
    await loadStations();
    await load();
    OpsUI.toast('已刷新');
  } catch (e) {
    OpsUI.toast('刷新失败：' + e.message, { type: 'err' });
  } finally {
    refreshBtn.disabled = false;
    refreshBtn.classList.remove('is-spinning');
  }
};

function updateAgo() {
  const ago = $('#refreshAgo');
  if (!ago || !lastLoaded) return;
  const s = Math.floor((Date.now() - lastLoaded) / 1000);
  ago.textContent = s < 5 ? '刚刚' : s < 60 ? s + '秒前' : Math.floor(s / 60) + '分钟前';
}
setInterval(updateAgo, 15000);

// —— 站点阈值配置模态 ——
function openCfg(stationID) {
  const cfg = stationCfg[stationID] || {};
  $('#cfg-title').textContent = '阈值配置：' + (cfg.station_name || stationID);
  $('#c_station').value = stationID;
  // 阈值按该站显示货币回显/填写（与业务站看到的口径一致）；后端负责与 quota 互转。
  $('#c_user_th').value = cfg.user_threshold_disp || 0;
  $('#c_token_th').value = cfg.token_threshold_disp || 0;
  $('#c_expiry').value = cfg.expiry_days || 0;
  const unit = cfg.currency_symbol ? cfg.currency_symbol + '（显示货币）' : 'tokens';
  $('#c_unit_hint').textContent = '阈值单位：' + unit;
  $('#cfgModal').classList.add('show');
}
$('#cfgCancel').onclick = () => $('#cfgModal').classList.remove('show');
// 铁律 12：配置模态不给 overlay 绑关闭事件，只能显式点取消。

$('#cfgSave').onclick = async () => {
  const body = {
    station_id: $('#c_station').value,
    user_threshold: parseFloat($('#c_user_th').value) || 0,
    token_threshold: parseFloat($('#c_token_th').value) || 0,
    expiry_days: parseInt($('#c_expiry').value, 10) || 0,
  };
  try {
    const r = await fetch(P + '/config', {
      method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
    });
    const d = await r.json();
    if (!r.ok) throw new Error(d.error || '保存失败');
    $('#cfgModal').classList.remove('show');
    OpsUI.toast('已保存');
    await loadStations();
    await load();
  } catch (e) {
    OpsUI.toast('保存失败：' + e.message, { type: 'err' });
  }
};

// —— 监控名单 ——
function findItem(key) {
  const [station_id, kind, oid] = key.split('|');
  return items.find(it => it.station_id === station_id && it.kind === kind && String(it.object_id) === oid);
}

async function addWatch(key) {
  const it = findItem(key);
  if (!it) { OpsUI.toast('对象已失效，请刷新', { type: 'err' }); return; }
  try {
    const r = await fetch(P + '/watches', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        station_id: it.station_id, kind: it.kind, object_id: it.object_id,
        object_name: it.name, owner: it.owner || '',
      }),
    });
    const d = await r.json();
    if (!r.ok) throw new Error(d.error || '加入失败');
    OpsUI.toast('已加入监控');
    await load();
  } catch (e) {
    OpsUI.toast('加入失败：' + e.message, { type: 'err' });
  }
}

// 人工静默：提前停止提醒；条件恢复后由 job 自动重置，下次再触发重新首报。
async function ackAlerts(watchID) {
  const yes = await OpsUI.confirm('确认静默该对象当前全部告警？条件恢复后自动重置，下次再触发会重新提醒。');
  if (!yes) return;
  try {
    const r = await fetch(`${P}/ack/${watchID}`, { method: 'POST' });
    const d = await r.json().catch(() => ({}));
    if (!r.ok || !d.ok) throw new Error(d.error || '操作失败');
    OpsUI.toast('已确认静默');
    await load();
  } catch (e) {
    OpsUI.toast(e.message, { type: 'err' });
  }
}

function openWatch(key) {
  const it = findItem(key);
  if (!it) { OpsUI.toast('对象已失效，请刷新', { type: 'err' }); return; }
  $('#w-title').textContent = '监控设置：' + it.name;
  $('#w_key').value = key;
  // 覆盖阈值按显示货币回填（后端算好的纯数值）；未覆盖为 0。
  $('#w_th').value = it.override_threshold_input || 0;
  $('#w_expiry').value = it.override_expiry_days || 0;
  $('#w_expiry_wrap').style.display = it.kind === 'token' ? '' : 'none';
  const unit = it.currency_symbol ? it.currency_symbol + '（显示货币）' : 'tokens';
  $('#w_unit_hint').textContent = '阈值单位：' + unit + '，0=用站点默认';
  $('#watchModal').classList.add('show');
}
$('#wCancel').onclick = () => $('#watchModal').classList.remove('show');

$('#wSave').onclick = async () => {
  const it = findItem($('#w_key').value);
  if (!it) { OpsUI.toast('对象已失效，请刷新', { type: 'err' }); return; }
  try {
    const r = await fetch(`${P}/watches/${it.watch_id}`, {
      method: 'PUT', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        threshold: parseFloat($('#w_th').value) || 0,
        expiry_days: parseInt($('#w_expiry').value, 10) || 0,
        enabled: true,
      }),
    });
    const d = await r.json();
    if (!r.ok) throw new Error(d.error || '保存失败');
    $('#watchModal').classList.remove('show');
    OpsUI.toast('已保存');
    await load();
  } catch (e) {
    OpsUI.toast('保存失败：' + e.message, { type: 'err' });
  }
};

$('#wRemove').onclick = async () => {
  const it = findItem($('#w_key').value);
  if (!it) { OpsUI.toast('对象已失效，请刷新', { type: 'err' }); return; }
  const ok = await OpsUI.confirm(`确定把「${it.name}」移出监控名单？移出后不再对它告警。`, { danger: true });
  if (!ok) return;
  try {
    const r = await fetch(`${P}/watches/${it.watch_id}`, { method: 'DELETE' });
    const d = await r.json();
    if (!r.ok) throw new Error(d.error || '移出失败');
    $('#watchModal').classList.remove('show');
    OpsUI.toast('已移出监控');
    await load();
  } catch (e) {
    OpsUI.toast('移出失败：' + e.message, { type: 'err' });
  }
};

// 表格与汇总卡用内联 onclick 调这几个函数，须挂到 window 才能被 HTML 属性解析到。
window.openCfg = openCfg;
window.openWatch = openWatch;
window.addWatch = addWatch;
window.ackAlerts = ackAlerts;

// —— 初始化 ——
(async () => {
  try { await loadStations(); } catch (e) { /* 站点接口失败时 load 会再报一次，避免重复弹 toast */ }
  await load();
})();
