// errmon 报错事件详情页脚本（二级页面，非抽屉）。
// 视觉与信息层级对齐 渠道质量-v3 原型「报错详情-新版」：事件头 + 影响范围统计
// + 四视角 Tab + 处理记录时间线。
window.OPS_ACTIVE = "errmon";

const esc = OpsTable.esc;
const $ = (s) => document.querySelector(s);

const eventID = new URLSearchParams(location.search).get('event') || '';
let ev = null;
let triggerUser = '';
let durTimer = null;

const STATUS_TEXT = { unhandled: '未处理', handled: '已处理', ignored: '不需要处理' };
const STATUS_TAG = { unhandled: 'em-tag-red', handled: 'em-tag-green', ignored: 'em-tag-gray' };
const KIND_TEXT = { public: '公共故障（5xx）', user: '用户侧' };

function fmtTime(sec) {
  if (!sec) return '-';
  const d = new Date(sec * 1000);
  const p = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ` +
         `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

function fmtShort(sec) {
  if (!sec) return '-';
  const d = new Date(sec * 1000);
  const p = (n) => String(n).padStart(2, '0');
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

function fmtDur(sec) {
  if (!sec || sec < 0) sec = 0;
  const p = (n) => String(n).padStart(2, '0');
  return `${p(Math.floor(sec / 3600))}:${p(Math.floor((sec % 3600) / 60))}:${p(sec % 60)}`;
}

function api(path) {
  return fetch(`/f/errmon/api/events/${encodeURIComponent(eventID)}${path}`).then(async (r) => {
    const j = await r.json();
    if (!r.ok) throw new Error(j.error || ('HTTP ' + r.status));
    return j;
  });
}

// ---- 加载 ----

async function loadAll() {
  if (!eventID) {
    $('#hTitle').textContent = '缺少 event 参数';
    return;
  }
  try {
    ev = await api('');
  } catch (e) {
    $('#hTitle').textContent = '加载失败：' + e.message;
    return;
  }
  renderHead();
  renderStats();
  renderTimeline();

  // 四个视角并行拉取；任一失败只让对应面板显示错误，不影响其他视角。
  loadTab1();
  loadTab2();
  loadTab3();
  loadTab4();
}

function renderHead() {
  const kind = ev.merge_kind || 'user';
  $('#headCard').className = `ops-card em-head-card ${kind === 'user' ? 'user' : ''}`;
  $('#hTitle').innerHTML =
    `${esc(ev.status_code || '—')} ${esc(KIND_TEXT[kind] || kind)}` +
    `<span class="em-cid"> （${esc(ev.channel_name || '未记录渠道')}` +
    `${ev.channel_id ? ` #${esc(ev.channel_id)}` : ''}）</span>`;
  $('#hStatusTag').innerHTML =
    `<span class="em-tag ${STATUS_TAG[ev.status] || 'em-tag-gray'}">${esc(STATUS_TEXT[ev.status] || ev.status)}</span>`;
  $('#hLiveTag').innerHTML = ev.status === 'unhandled'
    ? `<span class="em-live" style="margin:0"><span class="em-live-dot"></span>未处置</span>`
    : `<span class="em-closed" style="margin:0">✓ 已收口</span>`;

  const durBase = ev.status === 'unhandled'
    ? Math.floor(Date.now() / 1000) - ev.first_seen
    : ev.last_seen - ev.first_seen;
  $('#hMeta').innerHTML =
    `<span>事件ID <b class="em-mono">${esc(ev.id)}</b></span>` +
    `<span>业务站 <b>${esc(ev.station_id)}</b></span>` +
    `<span>请求模型 <b>${esc(ev.model_name || '-')}</b></span>` +
    `<span>首次报错 <b>${esc(fmtTime(ev.first_seen))}</b></span>` +
    `<span>持续时长 <b id="hDur">${fmtDur(durBase)}</b></span>` +
    `<span>合并键 <b class="em-mono" style="font-size:11px">${esc(ev.merge_key)}</b></span>`;

  if (ev.status !== 'unhandled' && ev.resolution) {
    $('#hNote').style.display = '';
    $('#hNote').innerHTML =
      `<b>${ev.status === 'handled' ? '处理方案' : '不需要处理的原因'}：</b>${esc(ev.resolution)}` +
      `<span class="em-faint">　（${esc(ev.handled_by || '-')} · ${esc(fmtTime(ev.handled_at))}）</span>`;
  }

  $('#btnHandle').style.display = ev.status === 'unhandled' ? '' : 'none';
  $('#btnReopen').style.display = ev.status === 'unhandled' ? 'none' : '';

  startDurTicker();
}

function startDurTicker() {
  if (durTimer) clearInterval(durTimer);
  if (ev.status !== 'unhandled') return;
  durTimer = setInterval(() => {
    const el = $('#hDur');
    if (el) el.textContent = fmtDur(Math.floor(Date.now() / 1000) - ev.first_seen);
  }, 1000);
}

function sitem(num, lbl, cls) {
  return `<div class="em-sitem"><div class="em-num ${cls || ''}">${esc(num)}</div>` +
         `<div class="em-lbl">${esc(lbl)}</div></div>`;
}

function renderStats() {
  $('#statGrid').innerHTML =
    sitem(fmtShort(ev.last_seen), '最近发生时间', 'sm') +
    sitem(ev.log_count, '累计报错条数', 'danger') +
    sitem(ev.call_count, '影响调用次数') +
    sitem(ev.user_count, '影响用户数') +
    sitem(ev.token_count, '影响令牌数') +
    sitem(ev.ip_count, '影响 IP 数');
}

// ---- Tab① 本次调用链 ----

async function loadTab1() {
  try {
    const j = await api('/logs?page_size=100');
    const logs = j.items || [];
    if (!logs.length) {
      $('#t1Trace').innerHTML = '<div class="em-empty">暂无日志</div>';
      return;
    }
    // 首条日志即创建本事件的那次调用。
    const first = logs[0];
    renderHops(first);
    await loadTrace('#t1Trace', first);
  } catch (e) {
    $('#t1Trace').innerHTML = `<div class="em-empty">加载失败：${esc(e.message)}</div>`;
  }
}

// renderHops 画业务站 → 上游的节点表达（对齐原型 .hop-trace）。
// 上游节点是否存在由链路查询结果决定，此处先给业务站节点与占位。
function renderHops(lg) {
  $('#t1Hops').innerHTML = `<div class="em-hops">
    <div class="em-hop fault active">
      <div class="em-hrole">业务站 · ${esc(lg.station_id)}</div>
      <div class="em-hname">${esc(lg.channel_name || '未记录渠道')}</div>
      <div class="em-hsub">${esc(lg.status_code || '—')} · ${esc(fmtShort(lg.created_at))}</div>
    </div>
    <div class="em-harrow">→</div>
    <div class="em-hop" id="hopUpstream">
      <div class="em-hrole">上游</div>
      <div class="em-hname">实时查询中…</div>
      <div class="em-hsub">经日志归集按 upstream_request_id 追溯</div>
    </div>
  </div>`;
}

// loadTrace 调日志归集的 trace 接口拉某次调用的跨站链路。
// 主站数据实时查、不落本地表，故直接复用 logaggr 已实现的能力。
async function loadTrace(mountSel, lg) {
  const mount = $(mountSel);
  const shell = (inner, extra) => `<div class="em-dcard" style="padding:0">
    <div class="em-dcard-title">跨站调用链路 · request_id ${esc(lg.request_id || '（缺失）')}</div>
    ${inner}${extra || ''}</div>`;
  mount.innerHTML = shell('<div class="em-empty">加载中…</div>');

  const q = new URLSearchParams({
    station: lg.station_id,
    request_id: lg.request_id || '',
    upstream_request_id: lg.upstream_request_id || '',
    id: lg.src_log_id || '',
  });
  try {
    const r = await fetch('/f/logaggr/api/trace?' + q.toString());
    const j = await r.json();
    if (!r.ok) throw new Error(j.error || ('HTTP ' + r.status));
    const nodes = j.nodes || [];
    mount.innerHTML = shell(traceBody(nodes), traceErrBox(j.errors || []));
    updateUpstreamHop(nodes);
  } catch (e) {
    mount.innerHTML = shell(`<div class="em-empty">链路查询失败：${esc(e.message)}</div>`);
  }
}

// updateUpstreamHop 用链路结果回填上游节点卡（Tab① 专用，其他 Tab 无此节点）。
function updateUpstreamHop(nodes) {
  const hop = $('#hopUpstream');
  if (!hop) return;
  const up = nodes.filter((n) => n.depth === 1 && n.kind !== 'missing');
  if (!up.length) {
    hop.innerHTML = `<div class="em-hrole">上游</div>
      <div class="em-hname em-faint">无记录</div>
      <div class="em-hsub">日志已清理 / 主站未标记 / 查询超时</div>`;
    return;
  }
  const last = up[up.length - 1];
  const anyErr = up.some((n) => n.type === 5);
  hop.className = `em-hop ${anyErr ? 'fault' : ''}`;
  hop.innerHTML =
    `<div class="em-hrole">${esc(last.station_name || last.station_id || '主站')}</div>
     <div class="em-hname">${esc(last.channel_name || '-')}</div>
     <div class="em-hsub">${up.length} 次尝试 · ${anyErr ? '含报错' : '正常'}</div>`;
}

function traceBody(nodes) {
  if (!nodes.length) {
    return '<div class="em-empty">无链路记录（该日志缺 request_id，或上游日志已清理）</div>';
  }
  const items = nodes.map((n) => {
    if (n.kind === 'missing') {
      return `<div class="em-tnode d1 miss">
        <span class="em-trole">上游</span>
        <span class="em-tbody">${esc(n.note || '上游日志未获取')}</span></div>`;
    }
    const isErr = n.type === 5;
    const role = n.depth ? (n.station_name || n.station_id || '主站') : '业务站';
    return `<div class="em-tnode ${n.depth ? 'd1' : ''} ${isErr ? 'err' : ''}">
      <span class="em-trole">${esc(role)}</span>
      <span class="em-tbody">
        ${isErr ? '<span class="em-bad">报错</span>' : '<span class="em-ok">正常</span>'}
        · ${esc(fmtShort(n.created_at))} · ${esc(n.model_name || '-')}
        · 渠道 ${esc(n.channel_name || '-')}${n.channel_id ? ` (#${esc(n.channel_id)})` : ''}
        · 耗时 ${esc(n.use_time || 0)}s
        ${n.content ? `<div class="em-err-log">${esc(n.content)}</div>` : ''}
        <div class="em-faint em-mono" style="margin-top:4px">
          rid ${esc(n.request_id || '-')} → up ${esc(n.upstream_request_id || '-')}</div>
      </span></div>`;
  }).join('');
  return `<div class="em-trace">${items}</div>`;
}

function traceErrBox(errors) {
  if (!errors.length) return '';
  const txt = errors.map((e) => `${e.station_name || e.station_id}（${e.message}）`).join('；');
  return `<div class="em-notice" style="margin-top:10px">部分主站不可达：${esc(txt)}</div>`;
}

// ---- Tab② 当前用户合并 ----

async function loadTab2() {
  try {
    const j = await api('/calls?scope=same');
    triggerUser = j.trigger_user || '';
    $('#t2User').textContent = triggerUser || '（未记录）';
    const calls = j.items || [];

    const attempts = calls.reduce((s, c) => s + c.attempts, 0);
    const ips = new Set(calls.filter((c) => c.ip).map((c) => c.ip));
    const tokens = new Set(calls.filter((c) => c.token_name).map((c) => c.token_name));
    $('#t2Stats').innerHTML =
      sitem(calls.length, '独立调用数') +
      sitem(attempts, '报错条数', 'danger') +
      sitem(tokens.size, '涉及令牌数') +
      sitem(ips.size, '涉及 IP 数');

    if (!calls.length) {
      $('#t2Body').innerHTML = `<tr><td colspan="8"><div class="em-empty">暂无调用</div></td></tr>`;
      return;
    }
    $('#t2Body').innerHTML = calls.map((c, i) => callRow(c, i, 't2')).join('');
    selectCall('t2', 0, calls[0]);
    window.__t2calls = calls;
  } catch (e) {
    $('#t2Body').innerHTML = `<tr><td colspan="8"><div class="em-empty">加载失败：${esc(e.message)}</div></td></tr>`;
  }
}

function callRow(c, i, tab) {
  return `<tr class="em-clickable" id="${tab}-row-${i}" onclick="pickCall('${tab}',${i})">
    <td style="white-space:nowrap">${esc(fmtShort(c.first_seen))}</td>
    <td class="em-mono" style="font-size:11px">${esc(c.request_id || '（缺失）')}</td>
    <td class="em-mono">${esc(c.ip || '-')}</td>
    <td>${esc(c.channel_name || '-')}<br><span class="em-faint">${esc(c.model_name || '-')}</span></td>
    <td><span class="em-bad">${esc(c.status_code || '—')}</span></td>
    <td>${esc(c.attempts)} 次</td>
    <td><span class="em-clip" title="${esc(c.content)}">${esc(c.content || '-')}</span></td>
    <td><span class="em-faint" style="font-size:11px">查看链路 →</span></td>
  </tr>`;
}

// pickCall 点选某次调用 → 在该 Tab 下方渲染其跨站链路。
function pickCall(tab, i) {
  const calls = tab === 't2' ? window.__t2calls : window.__t3calls;
  if (!calls || !calls[i]) return;
  selectCall(tab, i, calls[i]);
}

function selectCall(tab, i, call) {
  document.querySelectorAll(`#panel-${tab} .em-rtable tr.active`)
    .forEach((el) => el.classList.remove('active'));
  const tr = $(`#${tab}-row-${i}`);
  if (tr) tr.classList.add('active');
  loadTrace(tab === 't2' ? '#t2Trace' : '#t3Calls', {
    station_id: call.station_id,
    request_id: call.request_id,
    upstream_request_id: call.upstream_request_id,
    src_log_id: call.src_log_id,
  });
}

// ---- Tab③ 同类问题范围 ----

async function loadTab3() {
  try {
    const [usersRes, callsRes] = await Promise.all([api('/users'), api('/calls?scope=other')]);
    const users = usersRes.items || [];
    const others = users.filter((u) => u.username !== triggerUser);
    const calls = callsRes.items || [];
    window.__t3calls = calls;

    const tokens = new Set();
    others.forEach((u) => (u.token_names || '').split(',').filter(Boolean).forEach((t) => tokens.add(t)));
    const ips = new Set(calls.filter((c) => c.ip).map((c) => c.ip));
    $('#t3Stats').innerHTML =
      sitem(others.length, '其他受影响用户数') +
      sitem(tokens.size, '涉及令牌数') +
      sitem(ips.size, '涉及 IP 数');

    if (ev.merge_kind === 'user') {
      $('#t3Sub').innerHTML =
        '本事件属<b>用户侧档</b>，合并键含用户与令牌，因此不会包含其他用户 —— ' +
        '这类问题（令牌失效、余额不足、被风控）天然只影响一个人。' +
        '若要判断是否为渠道级公共问题，看 <b>公共故障档</b>的事件。';
    }
    if (!others.length) {
      $('#t3Body').innerHTML =
        `<tr><td colspan="6"><div class="em-empty">无其他用户命中同一合并键</div></td></tr>`;
      $('#t3Calls').innerHTML = '';
      return;
    }
    $('#t3Body').innerHTML = others.map((u) => `<tr>
      <td>${esc(u.username || '-')}</td>
      <td>${esc(u.token_names || '-')}</td>
      <td>${esc(u.call_count)}</td>
      <td><span class="em-bad">${esc(u.log_count)}</span></td>
      <td style="white-space:nowrap">${esc(fmtShort(u.first_seen))}</td>
      <td style="white-space:nowrap">${esc(fmtShort(u.last_seen))}</td>
    </tr>`).join('');

    if (calls.length) {
      $('#t3Calls').innerHTML = `<div class="em-dcard-title">其他用户的独立调用（点击查看链路）</div>
        <div class="em-tablewrap"><table class="em-rtable">
          <thead><tr><th>时间</th><th>用户</th><th>request_id</th><th>IP</th>
            <th>状态码</th><th>尝试</th><th>报错内容</th></tr></thead>
          <tbody>${calls.map((c, i) => `<tr class="em-clickable" id="t3-row-${i}"
            onclick="pickCall('t3',${i})">
            <td style="white-space:nowrap">${esc(fmtShort(c.first_seen))}</td>
            <td>${esc(c.username || '-')}</td>
            <td class="em-mono" style="font-size:11px">${esc(c.request_id || '（缺失）')}</td>
            <td class="em-mono">${esc(c.ip || '-')}</td>
            <td><span class="em-bad">${esc(c.status_code || '—')}</span></td>
            <td>${esc(c.attempts)} 次</td>
            <td><span class="em-clip" title="${esc(c.content)}">${esc(c.content || '-')}</span></td>
          </tr>`).join('')}</tbody>
        </table></div><div id="t3Trace" style="margin-top:12px"></div>`;
    }
  } catch (e) {
    $('#t3Body').innerHTML = `<tr><td colspan="6"><div class="em-empty">加载失败：${esc(e.message)}</div></td></tr>`;
  }
}

// ---- Tab④ 渠道情况 ----

async function loadTab4() {
  try {
    const j = await api('/channels');
    const items = j.items || [];
    if (!items.length) {
      $('#t4Body').innerHTML = `<tr><td colspan="8"><div class="em-empty">暂无渠道记录</div></td></tr>`;
      return;
    }
    $('#t4Body').innerHTML = items.map((c) => `<tr>
      <td>${esc(c.channel_name || '未记录')}
        ${c.channel_id ? `<span class="em-faint em-mono"> #${esc(c.channel_id)}</span>` : ''}</td>
      <td>${esc(c.model_name || '-')}</td>
      <td><span class="em-bad">${esc(c.status_code || '—')}</span></td>
      <td><span class="em-bad">${esc(c.log_count)}</span></td>
      <td>${esc(c.call_count)}</td>
      <td>${esc(c.user_count)}</td>
      <td style="white-space:nowrap">${esc(fmtShort(c.first_seen))}</td>
      <td style="white-space:nowrap">${esc(fmtShort(c.last_seen))}</td>
    </tr>`).join('');
  } catch (e) {
    $('#t4Body').innerHTML = `<tr><td colspan="8"><div class="em-empty">加载失败：${esc(e.message)}</div></td></tr>`;
  }
}

// ---- 处理记录 ----

// renderTimeline 由事件自身字段推导，一期不存独立操作流水表。
// 展示的都是有确定时间戳的事实：事件创建、最近报错、处置动作。
function renderTimeline() {
  const items = [
    {
      dot: 'danger', title: '事件创建',
      time: ev.first_seen,
      desc: `首条业务站报错日志触发，合并键 ${ev.merge_key}`,
    },
    {
      dot: 'info', title: '最近一次报错',
      time: ev.last_seen,
      desc: `累计 ${ev.log_count} 条报错日志 · ${ev.call_count} 次调用 · ${ev.user_count} 个用户`,
    },
  ];
  if (ev.status !== 'unhandled' && ev.handled_at) {
    items.push({
      dot: 'ok',
      title: ev.status === 'handled' ? '标记为已处理' : '标记为不需要处理',
      time: ev.handled_at,
      desc: `${ev.resolution || '-'}　（操作人 ${ev.handled_by || '-'}）`,
    });
  }
  $('#timeline').innerHTML = items.map((it) => `<div class="em-tlitem">
    <div class="em-tldot ${it.dot}"></div>
    <div class="em-tlbody">
      <div class="em-tltitle">${esc(it.title)}</div>
      <div class="em-tltime">${esc(fmtTime(it.time))}</div>
      <div class="em-tldesc">${esc(it.desc)}</div>
    </div></div>`).join('');
}

// ---- 处置 ----

function openHandle() {
  $('#h-resolution').value = '';
  document.querySelector('input[name="hstatus"][value="handled"]').checked = true;
  $('#handleModalTitle').textContent = `处置事件 #${ev.id}`;
  $('#handleModal').classList.add('show');
}

function closeHandle() {
  $('#handleModal').classList.remove('show');
}

async function submitHandle() {
  const status = document.querySelector('input[name="hstatus"]:checked').value;
  const resolution = $('#h-resolution').value.trim();
  if (!resolution) {
    OpsUI.toast('请填写处理方案或原因', { type: 'err' });
    return;
  }
  try {
    const r = await fetch(`/f/errmon/api/events/${ev.id}/handle`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ status, resolution }),
    });
    const j = await r.json();
    if (!r.ok) throw new Error(j.error || ('HTTP ' + r.status));
    OpsUI.toast('已处置', { type: 'ok' });
    closeHandle();
    loadAll();
  } catch (e) {
    OpsUI.toast('处置失败：' + e.message, { type: 'err' });
  }
}

async function reopen() {
  const ok = await OpsUI.confirm({
    title: '改回未处理',
    body: '改回后该事件将重新接收满足合并键的新报错日志。' +
          '改回前已进入其他事件的日志不会迁回。',
  });
  if (!ok) return;
  try {
    const r = await fetch(`/f/errmon/api/events/${ev.id}/reopen`, { method: 'POST' });
    const j = await r.json();
    if (!r.ok) throw new Error(j.error || ('HTTP ' + r.status));
    OpsUI.toast('已改回未处理', { type: 'ok' });
    loadAll();
  } catch (e) {
    OpsUI.toast('操作失败：' + e.message, { type: 'err' });
  }
}

// ---- 事件绑定 ----

document.querySelectorAll('.em-tabbtn').forEach((el) => {
  el.onclick = () => {
    document.querySelectorAll('.em-tabbtn').forEach((x) => x.classList.remove('active'));
    document.querySelectorAll('.em-tabpanel').forEach((x) => x.classList.remove('active'));
    el.classList.add('active');
    $(`#panel-${el.dataset.tab}`).classList.add('active');
  };
});

$('#btnHandle').onclick = openHandle;
$('#btnReopen').onclick = reopen;
$('#btn-h-cancel').onclick = closeHandle;
$('#btn-h-ok').onclick = submitHandle;

loadAll();
