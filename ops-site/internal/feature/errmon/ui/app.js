// errmon 报错监控页面脚本。
// 视觉与信息层级对齐 渠道质量-v3 原型「报错列表」：卡片流 + 左侧严重度色条。
window.OPS_ACTIVE = "errmon";

const esc = OpsTable.esc;
const $ = (s) => document.querySelector(s);

let page = 1;
const pageSize = 20;
// 列表默认只看未处理——打开页面先看到要干的活。重置也回到这个值，
// 故提为常量，避免初始值与重置目标各写一遍而漂移。
const DEFAULT_STATUS = 'unhandled';
let filterStatus = DEFAULT_STATUS;
let handleTargetID = 0;
// durTimer 驱动「持续中」事件的报错时长每秒走动；每次渲染重置，避免多个定时器叠加。
let durTimer = null;

const STATUS_TEXT = { unhandled: '未处理', handled: '已处理', ignored: '不需要处理' };
const STATUS_TAG = { unhandled: 'em-tag-red', handled: 'em-tag-green', ignored: 'em-tag-gray' };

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

/* 取业务站列表。用 errmon 自己的端点而非外壳的 /api/stations——后者含主站，
   而报错只从业务站采集，把主站列进筛选器会得到永远为空的结果。 */
async function loadStations() {
  try {
    const r = await fetch('/f/errmon/api/stations');
    const j = await r.json();
    const arr = j.stations || [];
    $('#f-station').innerHTML = '<option value="">全部</option>' +
      arr.map((s) => `<option value="${esc(s.id)}">${esc(s.name || s.id)}</option>`).join('');
  } catch (e) {
    /* 站点接口不可用时保留「全部」，不阻塞列表 */
  }
}

// dtToSec 把 datetime-local 的值（形如 2026-08-20T14:07，无时区）转成秒级时间戳。
// new Date(该字符串) 按**本地时区**解析，正是用户在输入框里看到的墙上时间，
// 与列表展示的时间同一口径；若拼上 'Z' 会当成 UTC，差出一个时区。
// 空值或非法输入返回 0，调用方据此跳过该端。
function dtToSec(v) {
  if (!v) return 0;
  const ms = new Date(v).getTime();
  return Number.isNaN(ms) ? 0 : Math.floor(ms / 1000);
}

function buildQuery(extra) {
  const q = new URLSearchParams(extra || {});
  const station = $('#f-station').value;
  const code = $('#f-code').value;
  const reqID = $('#f-request').value.trim();
  if (station) q.set('station', station);
  if (code) q.set('status_code', code);
  if (reqID) q.set('request_id', reqID);
  // 最近触发区间：两端都打在事件的 last_seen 上，任一端可留空表示不限。
  const from = dtToSec($('#f-start').value);
  const to = dtToSec($('#f-end').value);
  if (from) q.set('last_from', String(from));
  // 结束端补到该分钟的最后一秒：输入框精度到分钟，选 14:07 的人要的是
  // 「14:07 这整分钟都算」，直接用 14:07:00 会漏掉 14:07:01~59 的事件。
  if (to) q.set('last_to', String(to + 59));
  // 按请求 ID 反查是「这条请求落在哪个事件」的精确定位，命中的事件可能已处置。
  // 此时叠加状态过滤会让人以为查不到，故反查模式下不带 status。
  if (filterStatus && !reqID) q.set('status', filterStatus);
  return q;
}

// 开始晚于结束时列表必然为空，直接提示而不发请求——否则用户只看到
// 「暂无报错事件」，会以为是真没有数据而不是区间填反了。
function timeRangeInvalid() {
  const from = dtToSec($('#f-start').value);
  const to = dtToSec($('#f-end').value);
  return from > 0 && to > 0 && from > to;
}

async function load() {
  if (timeRangeInvalid()) {
    $('#msg').textContent = '';
    $('#listMount').innerHTML =
      `<div class="ops-card em-empty">开始时间晚于结束时间，请调整筛选区间。</div>`;
    stopDurTicker();
    return;
  }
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

// loadOverview 拉 KPI。走独立接口而非从列表推算：KPI 需要固定的「未处理」口径，
// 且去重用户/调用数必须跨事件去重，前端拿分页后的列表算不出正确值。
async function loadOverview() {
  try {
    const q = new URLSearchParams();
    const station = $('#f-station').value;
    if (station) q.set('station', station);
    const r = await fetch('/f/errmon/api/overview?' + q.toString());
    const ov = await r.json();
    if (!r.ok) return;

    $('#kpi-unhandled').textContent = ov.unhandled;
    $('#kpi-today').textContent = ov.today_new;
    $('#kpi-calls').textContent = ov.aff_calls;
    $('#kpi-users').textContent = `${ov.aff_users} / ${ov.aff_tokens}`;
  } catch (e) {
    /* 统计失败不影响列表 */
  }
}

function infoItem(label, value) {
  return `<div><div class="em-info-label">${esc(label)}</div>` +
         `<div class="em-info-value">${esc(value || '-')}</div></div>`;
}

/* requestIDRow 渲染首条日志的请求 ID。事件下有 N 条日志即 N 个请求 ID，
   这里只展示首条；要按其他请求 ID 定位事件用筛选栏的「请求 ID」反查。
   call_count > 1 时标注还有多少个请求，避免误读成事件只影响一次调用。 */
function requestIDRow(ev) {
  if (!ev.first_request_id && !ev.first_upstream_request_id) return '';
  const more = ev.call_count > 1 ? `<span class="em-rid-more">等 ${esc(ev.call_count)} 个请求</span>` : '';
  const up = ev.first_upstream_request_id
    ? `<span>上游 <b class="em-mono em-rid" title="${esc(ev.first_upstream_request_id)}">` +
      `${esc(ev.first_upstream_request_id)}</b></span>`
    : '';
  return `<div class="em-meta em-rid-row">
    <span>请求ID <b class="em-mono em-rid" title="${esc(ev.first_request_id)}">` +
      `${esc(ev.first_request_id || '—')}</b></span>
    ${up}${more}
  </div>`;
}

function eventCard(ev) {
  const statusTag =
    `<span class="em-tag ${STATUS_TAG[ev.status] || 'em-tag-gray'}">${esc(STATUS_TEXT[ev.status] || ev.status)}</span>`;

  // 合并键为 站点+渠道+模型+状态码，不含用户维度，故一个事件可能跨多个用户：
  // 触发用户是首条日志的归属者，影响面另给去重计数。
  const info =
    infoItem('触发用户', [ev.username, ev.token_name].filter(Boolean).join(' · ')) +
    infoItem('影响令牌', `${ev.token_count} 个`) +
    infoItem('请求模型', ev.model_name) +
    infoItem('影响用户', `${ev.user_count} 个`);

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
  <div class="ops-card em-card em-card-click" data-event="${esc(ev.id)}"
       role="link" tabindex="0" title="点击查看详情">
    <div class="em-sev-bar"></div>
    <div class="em-card-inner">
      <div class="em-card-top">
        <div class="em-card-main">
          <div class="em-title-row">
            <span class="em-title">${esc(ev.channel_name || '未记录渠道')}
              ${ev.channel_id ? `<span class="em-chid">(#${esc(ev.channel_id)})</span>` : ''}</span>
            <span class="em-tag em-tag-gray">${esc(ev.station_id)}</span>
            ${statusTag}
            ${ev.user_count > 1 ? `<span class="em-tag em-tag-blue">影响 ${esc(ev.user_count)} 个用户</span>` : ''}
          </div>
          <div class="em-meta">
            <span>事件ID <b class="em-mono">${esc(ev.id)}</b></span>
            <span>影响调用 <b>${esc(ev.call_count)}</b></span>
            <span>累计报错 <b class="danger">${esc(ev.log_count)}</b></span>
          </div>
          ${requestIDRow(ev)}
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
        <div class="em-foot-btns" onclick="event.stopPropagation()">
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
      暂无报错事件。业务站每分钟采集一次，新发生的报错将自动出现在这里。</div>`;
    stopDurTicker();
    return;
  }
  mount.innerHTML = items.map(eventCard).join('');
  startDurTicker();
}

// 卡片点击跳详情，用事件委托绑在容器上：列表每次刷新都重建 innerHTML，
// 逐卡绑定会随刷新反复解绑重绑，委托只需绑一次。
// 卡内按钮区已 stopPropagation，点「处理」不会连带跳转；
// 另外放过文本选中——想复制 request_id 的人不该被弹走。
function bindCardNav() {
  const mount = $('#listMount');
  mount.addEventListener('click', (e) => {
    const card = e.target.closest('.em-card-click');
    if (!card) return;
    // 有选区说明用户在划词复制，不当作点击。
    const sel = window.getSelection();
    if (sel && String(sel).length > 0) return;
    goDetail(card.dataset.event);
  });
  // 键盘可达：卡片有 tabindex，回车/空格等同点击。
  mount.addEventListener('keydown', (e) => {
    if (e.key !== 'Enter' && e.key !== ' ') return;
    const card = e.target.closest('.em-card-click');
    if (!card) return;
    e.preventDefault(); // 空格默认滚动页面
    goDetail(card.dataset.event);
  });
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

// ---- 通知设置（再次告警阈值） ----

async function openCfg() {
  try {
    const r = await fetch('/f/errmon/api/config');
    const j = await r.json();
    if (!r.ok) throw new Error(j.error || ('HTTP ' + r.status));
    $('#c-window').value = j.realert_window_min || 0;
    $('#c-minlogs').value = j.realert_min_logs || 0;
    $('#cfgMeta').textContent = j.updated_at
      ? `上次修改：${new Date(j.updated_at * 1000).toLocaleString('zh-CN')}${j.updated_by ? ' · ' + j.updated_by : ''}`
      : '尚未设置，当前为关闭（每个事件只告警一次）';
    $('#cfgModal').classList.add('show');
  } catch (e) {
    OpsUI.toast('读取通知设置失败：' + e.message, { type: 'err' });
  }
}

function closeCfg() {
  $('#cfgModal').classList.remove('show');
}

async function saveCfg() {
  const windowMin = Number($('#c-window').value || 0);
  const minLogs = Number($('#c-minlogs').value || 0);
  // 只填一项时规则不完整，前端先拦一道；越界等其余校验以后端为准。
  if ((windowMin === 0) !== (minLogs === 0)) {
    OpsUI.toast('两项需同时填写；都填 0 表示关闭', { type: 'err' });
    return;
  }
  try {
    const r = await fetch('/f/errmon/api/config', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ realert_window_min: windowMin, realert_min_logs: minLogs }),
    });
    const j = await r.json();
    if (!r.ok) throw new Error(j.error || ('HTTP ' + r.status));
    OpsUI.toast(windowMin ? '已保存，下一轮轮询生效' : '已关闭再次告警', { type: 'ok' });
    closeCfg();
  } catch (e) {
    OpsUI.toast('保存失败：' + e.message, { type: 'err' });
  }
}

// ---- 事件绑定 ----

// 状态胶囊：组内单选，点击即重置到第一页重查。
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

// 重置回页面初始态：清空各输入框，状态回到「未处理」（默认值，不是「全部」），
// 并把胶囊的 active 一起挪回去——只改变量不改样式会让高亮与实际筛选不一致。
$('#btn-reset').onclick = () => {
  $('#f-station').value = '';
  $('#f-code').value = '';
  $('#f-start').value = '';
  $('#f-end').value = '';
  $('#f-request').value = '';
  filterStatus = DEFAULT_STATUS;
  document.querySelectorAll('.em-pill[data-status]').forEach((x) =>
    x.classList.toggle('active', x.dataset.status === DEFAULT_STATUS));
  page = 1;
  load();
};
// 时间改了立即查，省一次点「查询」。
$('#f-start').onchange = () => { page = 1; load(); };
$('#f-end').onchange = () => { page = 1; load(); };
bindCardNav();
// 请求 ID 多为粘贴输入，回车即查，省一次点按钮。
$('#f-request').onkeydown = (e) => { if (e.key === 'Enter') { page = 1; load(); } };
$('#f-code').onkeydown = (e) => { if (e.key === 'Enter') { page = 1; load(); } };
$('#btn-prev').onclick = () => { if (page > 1) { page--; load(); } };
$('#btn-next').onclick = () => { page++; load(); };
$('#btn-h-cancel').onclick = closeHandle;
$('#btn-h-ok').onclick = submitHandle;
$('#btn-cfg').onclick = openCfg;
$('#btn-cfg-cancel').onclick = closeCfg;
$('#btn-cfg-ok').onclick = saveCfg;

(async () => { await loadStations(); load(); })();

// —— 移动端「报错」tab 的二级分段条（窄屏专属；OpsSubview.init 自带宽屏守卫）——
// 左项 keep:true 即本页自身（报错监控），切回不丢筛选与分页；
// 右项拉延迟预警事件，用 OpsTable 的窄屏卡片态渲染。
OpsSubview.init({
  tabKey: 'errors',
  views: [
    { label: '报错监控', keep: true },
    {
      label: '延迟预警',
      api: '/f/latmon/api/events?page_size=50',
      render: (d, host) => {
        const items = (d && d.items) || [];
        const ms = (v) => (v == null ? '—' : v + ' ms');
        const ts = (v) => (v ? new Date(v * 1000).toLocaleString('zh-CN') : '—');
        OpsTable.render(host, {
          title: '延迟预警事件',
          empty: '暂无延迟预警事件。采样未触发阈值时此处为空。',
          columns: [
            { key: 'model_name', title: '模型', mobile: 'primary' },
            { key: 'max_latency_ms', title: '峰值延迟', mobile: 'primary', render: ms },
            { key: 'channel_name', title: '渠道', mobile: 'secondary' },
            { key: 'station_id', title: '站点', mobile: 'secondary' },
            { key: 'status', title: '状态', mobile: 'secondary', render: (v) => {
                const cls = v === 'open' ? 'ops-badge-red' : 'ops-badge-gray';
                const txt = { open: '⚠ 未处理', handled: '已处理' }[v] || (v || '未知');
                return `<span class="ops-badge ${cls}">${OpsTable.esc(txt)}</span>`;
              } },
            { key: 'threshold_ms', title: '阈值', mobile: 'fold', render: ms },
            { key: 'hit_count', title: '命中次数', mobile: 'fold' },
            { key: 'sample_total', title: '采样总数', mobile: 'fold' },
            { key: 'last_seen', title: '最近发生', mobile: 'fold', render: ts },
          ],
          rows: items,
        });
      },
    },
  ],
});
