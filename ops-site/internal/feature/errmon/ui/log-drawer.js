// errmon 报错日志详情抽屉。
//
// 整块复用「日志归集」功能页的详情滑窗：同一条上游日志在两处看到的字段、口径、
// 折叠方式必须一致，否则客服在两个页面对同一次调用得出不同结论。搬运而非引用是
// 因为两个 feature 各自 embed 自己的 UI 资源，没有共享 static 目录。
//
// 数据来源差异：日志归集直接持有主站日志行；errmon 持有的是本地归集的 error_log
// 副本，计费/性能字段自 poll job 采集起才有值，存量日志为零值，由各卡片的
// 「0/空即不展示」逻辑兜住，不会印出误导性的 0 元、0ms。

function dash(v) {
  return (v === undefined || v === null || v === '') ? '-' : v;
}

function fmtQuota(q) {
  q = Number(q) || 0;
  if (!q) return '-';
  return q.toLocaleString('zh-CN');
}

// fmtQuotaCNY：把额度 quota 换算成人民币展示。配置缺失/为 0 时返回 '-'（不猜汇率）。
function fmtQuotaCNY(q) {
  q = Number(q) || 0;
  const per = Number(curCurrency.quota_per_unit) || 0;
  const rate = Number(curCurrency.usd_exchange_rate) || 0;
  if (!q || per <= 0 || rate <= 0) return '-';
  const cny = (q / per) * rate;
  return '¥' + cny.toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 4 });
}

function fmtTimeFull(sec) {
  if (!sec) return '-';
  const d = new Date(sec * 1000);
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`;
}

// fmtCount：计数类字段（成功/失败/未知），0 是有意义的真实值，只在缺失时才兜底 '-'。
function fmtCount(n) {
  if (n === undefined || n === null) return '-';
  return Number(n).toLocaleString('zh-CN');
}

// 徽标版分级配色（复用卡片阈值：总耗时 <10/<30；首字 <5/<10，单位秒）。
function timeTagClass(sec) {
  const c = timeColorClass(sec);
  return c === 'is-good' ? 'ops-tag-green' : c === 'is-warn' ? 'ops-tag-amber' : 'ops-tag-red';
}

function frtTagClass(sec) {
  const c = frtColorClass(sec);
  return c === 'is-good' ? 'ops-tag-green' : c === 'is-warn' ? 'ops-tag-amber' : 'ops-tag-red';
}

// getCacheTokens：从 parsed_other 归集缓存用量。缓存创建（写）可能拆成 5m/1h，取和。
// 对齐主站 getPromptCacheSummary：cache_tokens=命中读取，cache_creation_tokens*=创建写入。
function getCacheTokens(po) {
  if (!po || typeof po !== 'object') return { read: 0, write: 0 };
  const read = Number(po.cache_tokens) || 0;
  const c = Number(po.cache_creation_tokens) || 0;
  const c5 = Number(po.cache_creation_tokens_5m) || 0;
  const c1 = Number(po.cache_creation_tokens_1h) || 0;
  const write = (c5 > 0 || c1 > 0) ? c5 + c1 : c;
  return { read, write };
}

async function fetchJSON(url) {
  const r = await fetch(url);
  const j = await r.json().catch(() => ({}));
  if (!r.ok || j.error) throw new Error(j.error || '请求失败');
  return j;
}

// ---- 格式化与分级小工具 ----
// 与「日志归集」同源，搬运时随卡片渲染代码一起带过来，保持两处口径一致。

function pad2(n) { return String(n).padStart(2, '0'); }

// 计费展示配置（来自业务站 /api/status，按 station 拉取）。
// quota_per_unit：多少 quota = 1 美元；usd_exchange_rate：1 美元兑人民币。
// 拉取失败或未加载时保持 0，fmtQuotaCNY 会返回 '-' 而不猜汇率。
let curCurrency = { quota_per_unit: 0, usd_exchange_rate: 0 };

// loadCurrency 按业务站拉计费配置。失败静默（人民币显示 '-'），不阻塞抽屉打开。
// 同一站只拉一次：抽屉可能连开多次，配置不会变。
let currencyLoadedFor = null;
async function loadCurrency(station) {
  if (!station || currencyLoadedFor === station) return;
  try {
    const r = await fetch('/f/errmon/api/currency?station=' + encodeURIComponent(station),
      { credentials: 'same-origin' });
    if (!r.ok) throw new Error('HTTP ' + r.status);
    const j = await r.json();
    curCurrency = {
      quota_per_unit: Number(j.quota_per_unit) || 0,
      usd_exchange_rate: Number(j.usd_exchange_rate) || 0,
    };
    currencyLoadedFor = station;
  } catch (e) {
    curCurrency = { quota_per_unit: 0, usd_exchange_rate: 0 };
  }
}

// 纯时长分级（秒）：<10s 绿 / <30s 黄 / 否则红。对齐主站 new-api 阈值。
function timeColorClass(sec) {
  sec = Number(sec) || 0;
  if (sec <= 0) return '';
  if (sec < 10) return 'is-good';
  if (sec < 30) return 'is-warn';
  return 'is-bad';
}

// 首字延迟分级（秒）：<5s 绿 / <10s 黄 / 否则红。frt 原始单位毫秒，调用前需除 1000。
function frtColorClass(sec) {
  sec = Number(sec) || 0;
  if (sec <= 0) return '';
  if (sec < 5) return 'is-good';
  if (sec < 10) return 'is-warn';
  return 'is-bad';
}

// ---- 详情滑窗 ----
// 设计原则：详情是最完整视图，展示全部字段（哪怕表格行已显示过）；
// 数值字段人性化（额度/耗时/tokens/时间），倍率与管理员信息结构化，
// 原始 content/other 折叠隐藏，需要时点开备查，不默认糊一大坨 JSON。

// detailRow：普通键值行。valHTML=true 时 v 已是安全 HTML，不再 esc。
function detailRow(k, v, valHTML) {
  const val = valHTML ? v : esc(dash(v));
  return `<div class="ops-detail-row"><span class="ops-detail-k">${esc(k)}</span><span class="ops-detail-v">${val}</span></div>`;
}
// detailRowCopy：值旁带复制按钮的键值行。用于 request_id 等需要快速拷贝的标识。
// 值为空时退化为普通行（无按钮）。原始值存 data-copy，避免 esc/截断影响复制内容。
function detailRowCopy(k, v) {
  const raw = (v === undefined || v === null) ? '' : String(v);
  if (!raw) return detailRow(k, v);
  return `<div class="ops-detail-row"><span class="ops-detail-k">${esc(k)}</span>` +
    `<span class="ops-detail-v has-copy"><span>${esc(raw)}</span>` +
    `<button type="button" class="ops-copy-btn" data-copy="${esc(raw)}" onclick="copyFromBtn(this)">复制</button>` +
    `</span></div>`;
}
// copyFromBtn：从按钮 data-copy 读原始文本写入剪贴板，短暂反馈“已复制”。
// navigator.clipboard 在非安全上下文/旧浏览器可能不可用，降级到 execCommand。
function copyFromBtn(btn) {
  const text = btn.getAttribute('data-copy') || '';
  const done = () => {
    const old = btn.textContent;
    btn.textContent = '已复制'; btn.classList.add('copied');
    setTimeout(() => { btn.textContent = old; btn.classList.remove('copied'); }, 1200);
  };
  if (navigator.clipboard && navigator.clipboard.writeText) {
    navigator.clipboard.writeText(text).then(done).catch(() => fallbackCopy(text, done));
  } else {
    fallbackCopy(text, done);
  }
}
function fallbackCopy(text, done) {
  try {
    const ta = document.createElement('textarea');
    ta.value = text; ta.style.position = 'fixed'; ta.style.opacity = '0';
    document.body.appendChild(ta); ta.select();
    document.execCommand('copy'); document.body.removeChild(ta); done();
  } catch (e) { /* 复制失败静默 */ }
}
// detailRowKey：重点键值行（值放大加重），用于额度/耗时/Token 等关键指标。valHTML 同 detailRow。
function detailRowKey(k, v, valHTML) {
  const val = valHTML ? v : esc(dash(v));
  return `<div class="ops-detail-row is-key"><span class="ops-detail-k">${esc(k)}</span><span class="ops-detail-v">${val}</span></div>`;
}
// 布尔/枚举徽标
function kvTag(text, cls) {
  return `<span class="ops-kv-tag ${cls || ''}">${esc(text)}</span>`;
}
// 倍率类数值：去掉浮点尾噪，缺失兜底 '-'
function fmtRatio(v) {
  if (v === undefined || v === null || v === '') return '-';
  const n = Number(v);
  if (Number.isNaN(n)) return String(v);
  return String(Math.round(n * 1e6) / 1e6);
}

function buildBaseCard(row) {
  const channel = row.channel_name
    ? `${row.channel_name}${row.channel_id ? ' (#' + row.channel_id + ')' : ''}`
    : (row.channel_id ? '#' + row.channel_id : '');
  const token = row.token_name
    ? `${row.token_name}${row.token_id ? ' (#' + row.token_id + ')' : ''}`
    : (row.token_id ? '#' + row.token_id : '');
  return `<div class="ops-card ops-detail-card">
    <div class="ops-detail-card-title">基础信息</div>
    ${detailRow('日志 ID', row.id)}
    ${detailRow('时间', fmtTimeFull(row.created_at))}
    ${detailRow('类型', row.type_name)}
    ${detailRow('用户', row.username)}
    ${detailRow('令牌', token)}
    ${detailRow('模型', row.model_name)}
    ${detailRow('渠道', channel)}
    ${detailRow('分组', row.group)}
    ${detailRow('IP', row.ip)}
  </div>`;
}

function buildBillingCard(row) {
  const q = Number(row.quota) || 0;
  const cny = fmtQuotaCNY(q);
  // 额度：主值高亮 + 同行附人民币，一眼看到花了多少
  const quotaHTML = q > 0
    ? `<span class="hl-quota">${esc(fmtQuota(q))}</span>` + (cny && cny !== '-' ? `<span class="hl-cny">${esc(cny)}</span>` : '')
    : `<span class="hl-muted">-</span>`;
  // 耗时：总 + 首字，各自着色徽标
  const sec = Number(row.use_time) || 0;
  const frtMs = Number(row.parsed_other && row.parsed_other.frt) || 0;
  let timeHTML = sec > 0
    ? `<span class="ops-tag ${timeTagClass(sec)}">${sec.toFixed(1)}s</span> <span class="hl-muted">总</span>`
    : `<span class="hl-muted">-</span>`;
  if (frtMs > 0) {
    const fs = frtMs / 1000;
    timeHTML += ` &nbsp; <span class="ops-tag ${frtTagClass(fs)}">${fs.toFixed(1)}s</span> <span class="hl-muted">首字</span>`;
  }
  return `<div class="ops-card ops-detail-card">
    <div class="ops-detail-card-title">计费与性能</div>
    ${detailRowKey('额度', quotaHTML, true)}
    ${detailRowKey('耗时', timeHTML, true)}
    ${detailRow('流式', kvTag(row.is_stream ? '流式' : '非流', row.is_stream ? 'on' : 'off'), true)}
  </div>`;
}

// Token 明细卡：入/出/总为重点行，缓存创建/读取按需出现，结构化独立分区。
function buildTokensCard(row) {
  const pin = Number(row.prompt_tokens) || 0;
  const cout = Number(row.completion_tokens) || 0;
  const total = pin + cout;
  const { read, write } = getCacheTokens(row.parsed_other);
  const ioHTML = `<span class="ops-tok-io"><i>入</i>${esc(fmtCount(pin))}</span>` +
    ` <span class="ops-tok-arrow">→</span> ` +
    `<span class="ops-tok-io"><i>出</i>${esc(fmtCount(cout))}</span>` +
    ` &nbsp;<span class="hl-muted">共 ${esc(fmtCount(total))}</span>`;
  let rows = detailRowKey('输入 / 输出', ioHTML, true);
  if (write > 0) rows += detailRow('缓存创建（写入）', `<span class="ops-tok-cache is-write">${esc(fmtCount(write))}</span>`, true);
  if (read > 0)  rows += detailRow('缓存读取（命中）', `<span class="ops-tok-cache is-read">${esc(fmtCount(read))}</span>`, true);
  return `<div class="ops-card ops-detail-card">
    <div class="ops-detail-card-title">Token 用量</div>
    ${rows}
  </div>`;
}

function buildIdsCard(row) {
  const has = row.request_id || row.upstream_request_id;
  if (!has) return '';
  return `<div class="ops-card ops-detail-card full">
    <div class="ops-detail-card-title">请求标识</div>
    ${detailRowCopy('request_id', row.request_id)}
    ${detailRowCopy('upstream_request_id', row.upstream_request_id)}
  </div>`;
}

// 倍率与价格：只展示 parsed_other 里实际存在的键，缺则省略该行。
function buildRatioCard(po) {
  if (!po) return '';
  const map = [
    ['model_ratio', '模型倍率', v => fmtRatio(v)],
    ['completion_ratio', '补全倍率', v => fmtRatio(v)],
    ['group_ratio', '分组倍率', v => fmtRatio(v)],
    ['user_group_ratio', '用户分组倍率', v => fmtRatio(v)],
    ['model_price', '模型价格', v => fmtRatio(v)],
    ['cache_ratio', '缓存倍率', v => fmtRatio(v)],
    ['reasoning_effort', '推理力度', v => v],
  ];
  let rows = '';
  for (const [k, label, fmt] of map) {
    if (po[k] !== undefined && po[k] !== null && po[k] !== '') {
      rows += detailRow(label, fmt(po[k]));
    }
  }
  if (po.is_model_mapped) {
    rows += detailRow('映射后模型', po.upstream_model_name);
  }
  if (po.billing_mode) {
    rows += detailRow('计费模式', po.billing_mode);
  }
  if (!rows) return '';
  return `<div class="ops-card ops-detail-card full">
    <div class="ops-detail-card-title">倍率与价格</div>
    ${rows}
  </div>`;
}

function buildAdminCard(po) {
  const ai = po && po.admin_info;
  if (!ai) return '';
  const useChannel = Array.isArray(ai.use_channel) ? ai.use_channel.filter(Boolean) : [];
  let rows = '';
  if (useChannel.length) {
    rows += detailRow('实际渠道链', useChannel.map(c => kvTag(String(c))).join(' '), true);
  }
  if (ai.is_multi_key) {
    rows += detailRow('多 Key', kvTag('是 · index ' + dash(ai.multi_key_index), 'on'), true);
  }
  if (ai.local_count_tokens) {
    rows += detailRow('本地计 token', kvTag('是', 'on'), true);
  }
  // 其余未识别的 admin_info 键，统一以 KV 罗列，保证"最完整"
  const known = { use_channel: 1, is_multi_key: 1, multi_key_index: 1, local_count_tokens: 1 };
  for (const k of Object.keys(ai)) {
    if (known[k]) continue;
    const v = ai[k];
    rows += detailRow(k, (typeof v === 'object') ? JSON.stringify(v) : v);
  }
  if (!rows) return '';
  return `<div class="ops-card ops-detail-card full">
    <div class="ops-detail-card-title">管理员信息</div>
    ${rows}
  </div>`;
}

// parsed_other 里未被上面卡片消费的剩余键，兜底成 KV，确保详情不漏任何字段。
function buildOtherRestCard(po) {
  if (!po) return '';
  const consumed = {
    model_ratio: 1, completion_ratio: 1, group_ratio: 1, user_group_ratio: 1,
    model_price: 1, cache_tokens: 1, cache_ratio: 1, frt: 1, reasoning_effort: 1,
    is_model_mapped: 1, upstream_model_name: 1, billing_mode: 1, admin_info: 1,
  };
  let rows = '';
  for (const k of Object.keys(po)) {
    if (consumed[k]) continue;
    const v = po[k];
    rows += detailRow(k, (typeof v === 'object') ? JSON.stringify(v) : v);
  }
  if (!rows) return '';
  return `<div class="ops-card ops-detail-card full">
    <div class="ops-detail-card-title">其他信息</div>
    ${rows}
  </div>`;
}

// 可折叠原文：JSON 尝试美化缩进，非 JSON 原样。默认收起。
function buildRawCard(title, text) {
  const raw = text == null ? '' : String(text);
  let pretty = raw;
  const trimmed = raw.trim();
  if (trimmed && (trimmed[0] === '{' || trimmed[0] === '[')) {
    try { pretty = JSON.stringify(JSON.parse(trimmed), null, 2); } catch (e) { pretty = raw; }
  }
  return `<details class="ops-card ops-detail-card full ops-collapse">
    <summary>${esc(title)}</summary>
    <div class="ops-collapse-body"><div class="ops-detail-pre">${esc(pretty || '（空）')}</div></div>
  </details>`;
}

async function openDetail(id) {
  const row = logsById[id];
  if (!row) return;
  // 计费卡片要把额度换算成人民币，须先拿到该站的汇率配置再渲染。
  // 已缓存则立即返回；失败也继续渲染，人民币位显示 '-'。
  await loadCurrency(row.station_id);
  const po = row.parsed_other || null;
  const cards = [
    `<div class="ops-detail-grid">${buildBaseCard(row)}${buildBillingCard(row)}${buildTokensCard(row)}</div>`,
    buildIdsCard(row),
    buildTraceCardShell(row),
    buildRatioCard(po),
    buildAdminCard(po),
    buildOtherRestCard(po),
    buildRawCard('原始 content', row.content),
    buildRawCard('原始 other', row.other),
  ].filter(Boolean);
  $('#detailBody').innerHTML = cards.join('');
  const overlay = $('#detailDrawer');
  overlay.style.display = 'flex';
  requestAnimationFrame(() => overlay.classList.add('show'));
  // 打开详情才拉链路，不影响列表加载。有任一 ID 才拉。
  if (row.request_id || row.upstream_request_id) drawerLoadTrace(row);
}

// buildTraceCardShell：请求链路卡片外壳（占位）。异步拉回后由 loadTrace 填充时间线。
// 无任何请求 ID 时不渲染。
function buildTraceCardShell(row) {
  if (!row.request_id && !row.upstream_request_id) return '';
  return `<div class="ops-card ops-detail-card full">
    <div class="ops-detail-card-title">请求链路</div>
    <div id="traceBody"><div class="ops-detail-empty">链路加载中…</div></div>
  </div>`;
}

// loadTrace：按当前行的 station + request_id + upstream_request_id 拉链路，渲染时间线。
async function drawerLoadTrace(row) {
  const box = document.getElementById('traceBody');
  if (!box) return;
  const p = new URLSearchParams();
  p.set('station', row.station_id || '');
  if (row.request_id) p.set('request_id', row.request_id);
  if (row.upstream_request_id) p.set('upstream_request_id', row.upstream_request_id);
  p.set('id', String(row.src_log_id || row.id));
  try {
    const j = await fetchJSON('/f/logaggr/api/trace?' + p.toString());
    // 异步返回时用户可能已切换详情：容器仍在才渲染。
    const cur = document.getElementById('traceBody');
    if (cur) cur.innerHTML = renderTrace(j, row);
  } catch (e) {
    const cur = document.getElementById('traceBody');
    if (cur) cur.innerHTML = `<div class="ops-err">链路加载失败：${esc(e.message || '请求失败')}</div>`;
  }
}

// renderTrace：把 trace 节点渲染成竖向时间线。每个节点显示时间/来源站/渠道/类型徽标/错误摘要。
// 错误节点(type=5 或含 error 标记)红色并展开错误码/状态码/content。当前那条高亮。
function renderTrace(res, curRow) {
  const nodes = (res && res.nodes) || [];
  const errs = (res && res.errors) || [];
  let warn = '';
  if (errs.length) {
    // 每条显示「站点名：失败原因」，站点名优先取 station_name，回退 station_id。
    const lines = errs.map(e => {
      const who = esc(e.station_name || e.station_id || '?');
      const why = e.message ? esc(e.message) : '未知原因';
      return `<div class="ops-trace-warn-item">· ${who}：${why}</div>`;
    }).join('');
    warn = `<div class="ops-trace-warn"><div class="ops-trace-warn-head">部分主站查询失败（不影响已命中节点）</div>${lines}</div>`;
  }
  if (!nodes.length) {
    return warn + `<div class="ops-detail-empty">未查到关联日志。可能日志已清理，或上游请求 ID 对应的主站未在站点管理中标记为「主站」。</div>`;
  }
  const items = nodes.map(n => renderTraceNode(n)).join('');
  return warn + `<div class="ops-trace">${items}</div>`;
}

// renderTraceNode：单个时间线节点。depth=1 的主站节点缩进挂在其发起节点下。
function renderTraceNode(n) {
  // 占位节点：上游日志未获取，友好提示,不当错误。
  if (n.kind === 'missing') {
    return `<div class="ops-trace-node is-sub is-missing">
      <div class="ops-trace-dot"></div>
      <div class="ops-trace-content">
        <div class="ops-trace-missing">↳ ${esc(n.note || '上游日志未获取')}</div>
      </div>
    </div>`;
  }
  const isMain = n.kind === 'main' || n.source === 'main';
  const isErr = n.type === 5 || isTraceNodeError(n);
  const cls = ['ops-trace-node'];
  if (isMain) cls.push('is-sub');       // 主站节点缩进为子级
  if (isErr) cls.push('is-err');
  if (n.is_current) cls.push('is-current');
  const po = n.parsed_other || {};
  // 来源标签：本站(发起) vs 主站(接收,跨站命中)。
  const srcTag = isMain
    ? `<span class="ops-badge ops-badge-blue" title="按上游请求 ID 在主站命中">主站 ${esc(n.station_name || n.station_id || '')}</span>`
    : `<span class="ops-badge ops-badge-gray">本站 发起</span>`;
  const typeTag = `<span class="ops-trace-type t${n.type}">${esc(n.type_name || '未知')}</span>`;
  const ch = n.channel_name || (n.channel_id ? ('#' + n.channel_id) : '');
  const chTag = ch ? `<span class="ops-trace-ch">渠道 ${esc(String(ch))}</span>` : '';
  const cur = n.is_current ? `<span class="ops-badge ops-badge-green">当前</span>` : '';
  // 错误明细：状态码 / 错误码 / content。
  let errDetail = '';
  if (isErr) {
    const bits = [];
    const sc = po.status_code, ec = po.error_code, et = po.error_type;
    if (sc != null && sc !== '') bits.push('HTTP ' + esc(String(sc)));
    if (ec != null && ec !== '') bits.push('code=' + esc(String(ec)));
    if (et != null && et !== '') bits.push(esc(String(et)));
    const meta = bits.length ? `<div class="ops-trace-errmeta">${bits.join(' · ')}</div>` : '';
    const content = n.content ? `<div class="ops-trace-errmsg">${esc(n.content)}</div>` : '';
    errDetail = meta + content;
  }
  // 降级路径：admin_info.use_channel（如 [101,102,103]）。仅错误节点常有。
  let flow = '';
  const ai = po.admin_info;
  if (ai && Array.isArray(ai.use_channel) && ai.use_channel.length > 1) {
    flow = `<div class="ops-trace-flow">降级路径：${esc(ai.use_channel.join(' → '))}</div>`;
  }
  return `<div class="${cls.join(' ')}">
    <div class="ops-trace-dot"></div>
    <div class="ops-trace-content">
      <div class="ops-trace-head">${typeTag}${chTag}${srcTag}${cur}
        <span class="ops-trace-time">${esc(fmtTimeFull(n.created_at))}</span></div>
      ${errDetail}${flow}
    </div>
  </div>`;
}

// isTraceNodeError：非 type=5 节点也可能是错误（消费日志带 error 标记时）。与列表成功判定口径一致。
function isTraceNodeError(n) {
  const o = n.parsed_other || {};
  return !!(o.error || o.is_error || o.frt_error);
}

function closeDetail() {
  const overlay = $('#detailDrawer');
  overlay.classList.remove('show');
  setTimeout(() => { overlay.style.display = 'none'; }, 250);
}

// logsById 是当前详情页已加载日志的 id → 行缓存，供抽屉按 id 取回完整行。
// 由 detail.js 在渲染各表格时填充。
window.logsById = window.logsById || {};
