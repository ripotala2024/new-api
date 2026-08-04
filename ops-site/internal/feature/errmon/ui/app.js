// errmon 报错监控页面脚本。
// 视觉与信息层级对齐 渠道质量-v3 原型「报错列表」：卡片流 + 左侧严重度色条。
window.OPS_ACTIVE = "errmon";

const esc = OpsTable.esc;
const $ = (s) => document.querySelector(s);

let page = 1;
const pageSize = 20;
let filterKind = '';
let filterStatus = 'unhandled';
let handleTargetID = 0;
// durTimer 驱动「持续中」事件的报错时长每秒走动；每次渲染重置，避免多个定时器叠加。
let durTimer = null;

const STATUS_TEXT = { unhandled: '未处理', handled: '已处理', ignored: '不需要处理' };
const STATUS_TAG = { unhandled: 'em-tag-red', handled: 'em-tag-green', ignored: 'em-tag-gray' };
const KIND_TEXT = { public: '公共故障', user: '用户侧' };

function fmtTime(sec) {
  if (!sec) return '-';
  const d = new Date(sec * 1000);
  const p = (n) => String(n).padStart(2, '0');
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

// fmtDur 把秒差渲染成 HH:mm:ss。
function fmtDur(sec) {
  if (!sec || sec < 0) sec = 0;
  const p = (n) => String(n).padStart(2, '0');
  return `${p(Math.floor(sec / 3600))}:${p(Math.floor((sec % 3600) / 60))}:${p(sec % 60)}`;
}

async function loadStations() {
  try {
    const r = await fetch('/api/stations');
    const j = await r.json();
    const arr = j.stations || [];
    $('#f-station').innerHTML = '<option value="">全部</option>' +
      arr.map((s) => `<option value="${esc(s.id)}">${esc(s.name || s.id)}</option>`).join('');
  } catch (e) {
    /* 站点接口不可用时保留「全部」，不阻塞列表 */
  }
}

function buildQuery(extra) {
  const q = new URLSearchParams(extra || {});
  const station = $('#f-station').value;
  const code = $('#f-code').value;
  if (station) q.set('station', station);
  if (code) q.set('status_code', code);
  if (filterKind) q.set('kind', filterKind);
  if (filterStatus) q.set('status', filterStatus);
  return q;
}

async function load() {
  $('#msg').textContent = '加载中…';
  try {
    const q = buildQuery({ p: page, page_size: pageSize });
    const r = await fetch('/f/errmon/api/events?' + q.toString());
    const j = await r.json();
    if (!r.ok) throw new Error(j.error || ('HTTP ' + r.status));
    renderList(j.items || []);
    $('#pageInfo').textContent = `第 ${j.page} 页 · 共 ${j.total} 条`;
    $('#msg').textContent = '';
    loadOverview();
  } catch (e) {
    $('#msg').textContent = '';
    OpsUI.toast('加载失败：' + e.message, { type: 'err' });
  }
}

// loadOverview 拉 KPI + 趋势 + 状态码分布。
// 走独立接口而非从列表推算：KPI 需要固定的「未处理」口径，且去重用户数必须跨事件去重，
// 前端拿分页后的列表算不出正确值。
async function loadOverview() {
  try {
    const q = new URLSearchParams({ range: $('#f-range').value, bucket: '0' });
    const station = $('#f-station').value;
    if (station) q.set('station', station);
    const r = await fetch('/f/errmon/api/overview?' + q.toString());
    const ov = await r.json();
    if (!r.ok) return;

    $('#kpi-unhandled').textContent = ov.unhandled;
    $('#kpi-public').textContent = ov.public;
    $('#kpi-user').textContent = ov.user;
    $('#kpi-users').textContent = `${ov.aff_users} / ${ov.aff_tokens}`;
    $('#kpi-users-sub').textContent = `今日新增 ${ov.today_new} 个事件`;
    $('#cnt-all').textContent = ov.unhandled;
    $('#cnt-public').textContent = ov.public;
    $('#cnt-user').textContent = ov.user;

    renderTrend(ov.trend || []);
    renderDist(ov.code_dist || []);
  } catch (e) {
    /* 统计失败不影响列表 */
  }
}

// renderTrend 用纯 CSS 柱状图画趋势，避免为两张小图引入图表库。
// 公共故障与用户侧堆叠在同一根柱上，高度按全局峰值归一。
function renderTrend(points) {
  const mount = $('#trendChart');
  if (!points.length) {
    mount.innerHTML = '<div class="em-empty" style="padding:40px 0">暂无数据</div>';
    return;
  }
  const max = Math.max(1, ...points.map((p) => p.public + p.user));
  const bars = points.map((p) => {
    const total = p.public + p.user;
    const pubH = (p.public / max) * 100;
    const usrH = (p.user / max) * 100;
    const tip = `${fmtTime(p.ts)} · 公共 ${p.public} / 用户侧 ${p.user}`;
    return `<div class="em-bar-col" data-tip="${esc(tip)}">
      ${p.public ? `<div class="em-bar pub" style="height:${pubH}%"></div>` : ''}
      ${p.user ? `<div class="em-bar usr" style="height:${usrH}%"></div>` : ''}
      ${total === 0 ? '<div class="em-bar" style="height:1px;background:#E7E9EF"></div>' : ''}
    </div>`;
  }).join('');
  mount.innerHTML = `<div class="em-bars">${bars}</div>
    <div class="em-bar-axis">
      <span>${esc(fmtTime(points[0].ts))}</span>
      <span>峰值 ${max} 条/桶</span>
      <span>${esc(fmtTime(points[points.length - 1].ts))}</span>
    </div>
    <div class="em-legend">
      <span><i style="background:var(--em-danger)"></i>公共故障（5xx）</span>
      <span><i style="background:var(--em-warning)"></i>用户侧</span>
    </div>`;
}

// renderDist 画状态码分布横条，点击即按该状态码筛选列表。
function renderDist(items) {
  const mount = $('#distChart');
  if (!items.length) {
    mount.innerHTML = '<div class="em-empty" style="padding:40px 0">暂无数据</div>';
    return;
  }
  const max = Math.max(1, ...items.map((d) => d.events));
  mount.innerHTML = `<div class="em-dist">` + items.slice(0, 6).map((d) => `
    <div class="em-dist-row" onclick="filterByCode(${d.status_code})"
         title="点击按 ${esc(d.status_code)} 筛选">
      <div class="em-dist-top">
        <span class="em-dist-code">${esc(d.status_code || '—')}
          <span class="em-dist-n">${esc(KIND_TEXT[d.kind] || d.kind)}</span></span>
        <span class="em-dist-n">${esc(d.events)} 事件 · ${esc(d.logs)} 条</span>
      </div>
      <div class="em-dist-track">
        <div class="em-dist-fill ${esc(d.kind)}" style="width:${(d.events / max) * 100}%"></div>
      </div>
    </div>`).join('') + `</div>`;
}

// filterByCode 由分布图点击驱动：填入状态码并重查列表。
function filterByCode(code) {
  $('#f-code').value = code || '';
  page = 1;
  load();
}

function infoItem(label, value) {
  return `<div><div class="em-info-label">${esc(label)}</div>` +
         `<div class="em-info-value">${esc(value || '-')}</div></div>`;
}

function eventCard(ev) {
  const kind = ev.merge_kind || 'user';
  const isPublic = kind === 'public';
  const statusTag =
    `<span class="em-tag ${STATUS_TAG[ev.status] || 'em-tag-gray'}">${esc(STATUS_TEXT[ev.status] || ev.status)}</span>`;

  // 公共故障档展示影响面（键不含用户，可能多用户）；用户侧档展示具体令牌与 IP。
  const info = isPublic
    ? infoItem('触发用户', [ev.username, ev.token_name].filter(Boolean).join(' · ')) +
      infoItem('影响用户', `${ev.user_count} 个`) +
      infoItem('影响令牌', `${ev.token_count} 个`) +
      infoItem('请求模型', ev.model_name)
    : infoItem('用户', ev.username) +
      infoItem('令牌', ev.token_name) +
      infoItem('影响 IP', `${ev.ip_count} 个`) +
      infoItem('请求模型', ev.model_name);

  const liveHtml = ev.status === 'unhandled'
    ? `<div class="em-live"><span class="em-live-dot"></span>未处置</div>`
    : `<div class="em-closed">✓ 已收口</div>`;

  const noteHtml = ev.resolution
    ? `<span class="em-note" title="${esc(ev.resolution)}">` +
      `${ev.status === 'handled' ? '处理方案：' : '原因：'}${esc(ev.resolution)}</span>`
    : '';

  const btns = ev.status === 'unhandled'
    ? `<button class="ops-btn ops-btn-sm ops-btn-primary" onclick="openHandle(${ev.id})">处理</button>`
    : `<button class="ops-btn ops-btn-sm" onclick="reopen(${ev.id})">改回未处理</button>`;

  // 持续时长：未处置的按「当前时间 − 首次」实时走动，已处置的按「最近 − 首次」定格。
  const durBase = ev.status === 'unhandled'
    ? Math.floor(Date.now() / 1000) - ev.first_seen
    : ev.last_seen - ev.first_seen;

  return `
  <div class="ops-card em-card">
    <div class="em-sev-bar ${esc(kind)}"></div>
    <div class="em-card-inner">
      <div class="em-card-top">
        <div class="em-card-main">
          <div class="em-title-row">
            <span class="em-title">${esc(ev.channel_name || '未记录渠道')}
              ${ev.channel_id ? `<span class="em-chid">(#${esc(ev.channel_id)})</span>` : ''}</span>
            <span class="em-tag em-tag-gray">${esc(ev.station_id)}</span>
            <span class="em-tag ${isPublic ? 'em-tag-red' : 'em-tag-amber'}">${esc(KIND_TEXT[kind] || kind)}</span>
            ${statusTag}
            ${isPublic && ev.user_count > 1 ? `<span class="em-tag em-tag-blue">影响 ${esc(ev.user_count)} 个用户</span>` : ''}
          </div>
          <div class="em-meta">
            <span>事件ID <b class="em-mono">${esc(ev.id)}</b></span>
            <span>影响调用 <b>${esc(ev.call_count)}</b></span>
            <span>累计报错 <b class="danger">${esc(ev.log_count)}</b></span>
          </div>
          <div class="em-info-grid">${info}</div>
          <div class="em-err-block">
            <div class="em-err-head">
              <div class="em-err-status">${esc(ev.status_code || '—')}</div>
              <div style="min-width:0;flex:1">
                <div class="em-err-log">${esc(ev.first_content || '（无报错内容）')}</div>
              </div>
            </div>
          </div>
        </div>
        <div class="em-card-side">
          <div class="em-side-time">首次 ${esc(fmtTime(ev.first_seen))}</div>
          <div class="em-side-time" style="margin-top:2px">最近 ${esc(fmtTime(ev.last_seen))}</div>
          <div class="em-side-dur">持续
            <span class="em-dur" data-first="${esc(ev.first_seen)}"
                  data-last="${esc(ev.last_seen)}" data-status="${esc(ev.status)}">${fmtDur(durBase)}</span>
          </div>
          ${liveHtml}
        </div>
      </div>
      <div class="em-card-foot">
        <div style="min-width:0">${noteHtml}</div>
        <div class="em-foot-btns">
          ${btns}
          <button class="ops-btn ops-btn-sm" onclick="goDetail(${ev.id})">查看详情 →</button>
        </div>
      </div>
    </div>
  </div>`;
}

function renderList(items) {
  const mount = $('#listMount');
  if (!items.length) {
    mount.innerHTML = `<div class="ops-card em-empty">
      暂无报错事件。若刚配置数据源，可点「回溯 3 天」补拉历史报错日志。</div>`;
    stopDurTicker();
    return;
  }
  mount.innerHTML = items.map(eventCard).join('');
  startDurTicker();
}

// startDurTicker 每秒刷新未处置事件的持续时长，让「还在发生」有直观体感。
function startDurTicker() {
  stopDurTicker();
  durTimer = setInterval(() => {
    const now = Math.floor(Date.now() / 1000);
    document.querySelectorAll('.em-dur').forEach((el) => {
      if (el.dataset.status !== 'unhandled') return;
      el.textContent = fmtDur(now - Number(el.dataset.first));
    });
  }, 1000);
}

function stopDurTicker() {
  if (durTimer) {
    clearInterval(durTimer);
    durTimer = null;
  }
}

// ---- 手动回溯 ----

async function backfill() {
  const ok = await OpsUI.confirm({
    title: '回溯最近 3 天',
    body: '将拉取全部业务站最近 3 天的报错日志并归集为事件。' +
          '已入库的日志不会重复计数。数据量大时可能耗时较久。',
  });
  if (!ok) return;

  const btn = $('#btn-backfill');
  btn.disabled = true;
  btn.textContent = '回溯中…';
  try {
    const r = await fetch('/f/errmon/api/backfill?days=3', { method: 'POST' });
    const j = await r.json();
    if (!r.ok) throw new Error(j.error || ('HTTP ' + r.status));

    const failed = (j.results || []).filter((x) => x.error);
    if (failed.length) {
      const detail = failed.map((x) => `${x.station_name || x.station_id}：${x.error}`).join('；');
      OpsUI.toast(`部分站点失败 — ${detail}`, { type: 'err' });
    } else {
      OpsUI.toast(`回溯完成，新入库 ${j.inserted} 条报错日志`, { type: 'ok' });
    }
    page = 1;
    load();
  } catch (e) {
    OpsUI.toast('回溯失败：' + e.message, { type: 'err' });
  } finally {
    btn.disabled = false;
    btn.textContent = '回溯 3 天';
  }
}

// goDetail 跳二级详情页。用独立页而非抽屉：四视角 Tab 内容量大，
// 且 URL 带 event 参数可直接分享给同事定位同一事件。
function goDetail(id) {
  location.href = `/f/errmon/detail?event=${encodeURIComponent(id)}`;
}

// ---- 处置 ----

function openHandle(id) {
  handleTargetID = id;
  $('#h-resolution').value = '';
  document.querySelector('input[name="hstatus"][value="handled"]').checked = true;
  $('#handleModalTitle').textContent = `处置事件 #${id}`;
  $('#handleModal').classList.add('show');
}

function closeHandle() {
  $('#handleModal').classList.remove('show');
  handleTargetID = 0;
}

async function submitHandle() {
  const status = document.querySelector('input[name="hstatus"]:checked').value;
  const resolution = $('#h-resolution').value.trim();
  if (!resolution) {
    OpsUI.toast('请填写处理方案或原因', { type: 'err' });
    return;
  }
  try {
    const r = await fetch(`/f/errmon/api/events/${handleTargetID}/handle`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ status, resolution }),
    });
    const j = await r.json();
    if (!r.ok) throw new Error(j.error || ('HTTP ' + r.status));
    OpsUI.toast('已处置', { type: 'ok' });
    closeHandle();
    load();
  } catch (e) {
    OpsUI.toast('处置失败：' + e.message, { type: 'err' });
  }
}

async function reopen(id) {
  const ok = await OpsUI.confirm({
    title: '改回未处理',
    body: '改回后该事件将重新接收满足合并键的新报错日志。' +
          '改回前已进入其他事件的日志不会迁回。',
  });
  if (!ok) return;
  try {
    const r = await fetch(`/f/errmon/api/events/${id}/reopen`, { method: 'POST' });
    const j = await r.json();
    if (!r.ok) throw new Error(j.error || ('HTTP ' + r.status));
    OpsUI.toast('已改回未处理', { type: 'ok' });
    load();
  } catch (e) {
    OpsUI.toast('操作失败：' + e.message, { type: 'err' });
  }
}

// ---- 事件绑定 ----

// 档位与状态胶囊：同组内单选，点击即重置到第一页重查。
document.querySelectorAll('.em-pill[data-kind]').forEach((el) => {
  el.onclick = () => {
    document.querySelectorAll('.em-pill[data-kind]').forEach((x) => x.classList.remove('active'));
    el.classList.add('active');
    filterKind = el.dataset.kind;
    page = 1;
    load();
  };
});
document.querySelectorAll('.em-pill[data-status]').forEach((el) => {
  el.onclick = () => {
    document.querySelectorAll('.em-pill[data-status]').forEach((x) => x.classList.remove('active'));
    el.classList.add('active');
    filterStatus = el.dataset.status;
    page = 1;
    load();
  };
});

$('#btn-query').onclick = () => { page = 1; load(); };
$('#btn-backfill').onclick = backfill;
$('#btn-prev').onclick = () => { if (page > 1) { page--; load(); } };
$('#btn-next').onclick = () => { page++; load(); };
$('#btn-h-cancel').onclick = closeHandle;
$('#btn-h-ok').onclick = submitHandle;
// 趋势区间切换只影响统计区，不动列表分页。
$('#f-range').onchange = loadOverview;

(async () => { await loadStations(); load(); })();
