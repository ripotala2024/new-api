// LM/BENCH console — token stress UI
// Lean state, no framework. Polls 4 endpoints, redraws sparkline each tick.

const $  = (s, r=document) => r.querySelector(s);
const $$ = (s, r=document) => Array.from(r.querySelectorAll(s));

const POLL_MS = 1500;
const SOFT_W = 32;
const SOFT_Q = 100;

// ---------- formatters ----------
const fmt = (n) => {
  if (n == null || isNaN(n)) return '–';
  const a = Math.abs(n);
  if (a >= 1e9) return (n / 1e9).toFixed(2) + 'B';
  if (a >= 1e6) return (n / 1e6).toFixed(2) + 'M';
  if (a >= 1e3) return (n / 1e3).toFixed(2) + 'k';
  return String(n);
};
const pct = (n, d) => d ? ((n / d) * 100).toFixed(1) + '%' : '–';
const ms  = (v) => (v == null ? '–' : v + 'ms');
const sec = (v) => (v == null ? '–' : (v / 1000).toFixed(2) + 's');

const slug = (s) => s.replace(/[^a-z0-9]/gi, '_');

// 错误分类中文化（与 internal/client/types.go 中的 ErrorKind 对应）
const ERROR_LABEL = {
  ok:         '正常',
  timeout:    '超时',
  rate_limit: '限流',
  auth:       '鉴权失败',
  '4xx':      '请求错误',
  '5xx':      '上游错误',
  network:    '网络异常',
  parse:      '响应解析失败',
  prepare:    'Prompt 准备失败',
  canceled:   '已取消',
  unknown:    '其他',
};

const PREFIX = (window.BENCH_PREFIX || '');
const api = async (path, opts) => {
  const r = await fetch(PREFIX + path, opts);
  if (!r.ok) {
    let detail = '';
    try { const j = await r.json(); if (j && j.error) detail = ' ' + j.error; } catch (_) {}
    throw new Error(`HTTP ${r.status}${detail}`);
  }
  return r.json();
};

// ---------- hero clock ----------
function tickClock() {
  const d = new Date();
  const pad = (x) => String(x).padStart(2, '0');
  $('#clock-time').textContent =
    pad(d.getHours()) + ':' + pad(d.getMinutes()) + ':' + pad(d.getSeconds());
}
setInterval(tickClock, 1000); tickClock();

// ---------- tokens-per-second sparkline (60 buckets, ~5min) ----------
function drawSpark(canvas, points) {
  if (!canvas) return;
  const dpr = window.devicePixelRatio || 1;
  const cssW = canvas.clientWidth;
  const cssH = 76;
  canvas.width  = Math.max(1, cssW * dpr);
  canvas.height = cssH * dpr;
  const ctx = canvas.getContext('2d');
  ctx.scale(dpr, dpr);
  ctx.clearRect(0, 0, cssW, cssH);

  // baseline
  ctx.strokeStyle = 'rgba(74,70,60,0.5)';
  ctx.lineWidth = 1;
  ctx.beginPath();
  ctx.moveTo(0, cssH - 0.5); ctx.lineTo(cssW, cssH - 0.5); ctx.stroke();

  if (!points || points.length === 0) return;

  // points: [{ts, req, tokens}] — 取 tokens
  const max = Math.max(1, ...points.map(p => p.tokens || 0));
  const slots = 60;
  const slotW = cssW / slots;
  const padBottom = 1;
  const padTop = 6;

  // recent first → align right
  const tail = points.slice(-slots);
  const offset = slots - tail.length;

  // bars
  for (let i = 0; i < tail.length; i++) {
    const v = tail[i].tokens || 0;
    const h = (v / max) * (cssH - padTop - padBottom);
    const x = (offset + i) * slotW;
    ctx.fillStyle = i === tail.length - 1 ? '#d6ff5b' : 'rgba(214,255,91,0.55)';
    ctx.fillRect(x + 0.5, cssH - padBottom - h, Math.max(1, slotW - 1.5), h);
  }

  // glow on latest bar
  if (tail.length) {
    const last = tail[tail.length - 1];
    const v = last.tokens || 0;
    const h = (v / max) * (cssH - padTop - padBottom);
    const x = (slots - 1) * slotW;
    ctx.shadowColor = 'rgba(214,255,91,0.45)';
    ctx.shadowBlur = 10;
    ctx.fillStyle = '#d6ff5b';
    ctx.fillRect(x + 0.5, cssH - padBottom - h, Math.max(1, slotW - 1.5), h);
    ctx.shadowBlur = 0;
  }
}

// ---------- main render ----------
const cache = { models: null, root: null, started: false };

function buildSkeleton(cfg) {
  const root = $('#root');
  root.innerHTML = '';
  cfg.models.forEach((m, i) => {
    const safe = slug(m.name);
    const card = document.createElement('section');
    card.className = 'ch';
    card.dataset.model = m.name;
    card.innerHTML = `
      <div class="head">
        <span class="id">CH/${String(i + 1).padStart(2, '0')}</span>
        <span class="name">${m.name}</span>
        <span class="state idle" data-state>未运行</span>
      </div>
      <div class="conf">
        <span>并发 <b>${m.workers}</b></span>
        <span>QPS <b>${m.qps || '∞'}</b></span>
        <span>${m.stream ? '流式' : '非流式'}</span>
        <span>最大 Token <b>${m.max_tokens || '–'}</b></span>
        <span>题库类目 <b>${(m.categories || []).length}</b></span>
      </div>
      <div class="hero" data-hero>
        <div class="tps">
          <span class="lbl">Token/秒 · 60s 平均</span>
          <span class="val" data-tps>0</span>
          <span class="unit">∼ ${m.stream ? '流式输出' : '一次性返回'}</span>
        </div>
        <div class="inflight zero" data-inflight-wrap>
          <span class="lbl">在途</span>
          <span class="val" data-inflight>0</span>
        </div>
      </div>
      <div class="spark-wrap">
        <canvas id="spark-${safe}"></canvas>
        <div class="spark-axis"><span>−5 分钟</span><span>当前</span></div>
      </div>
      <div class="ladder">
        <div class="cell"><span class="k">P50 延迟<span class="q-tip" tabindex="0" data-tip="从发送请求到收到完整响应的耗时。\nP50 = 中位数：一半请求快于此值，一半慢于此值。\n反映典型用户感受到的延迟。">?</span></span><span class="v" data-p50>–</span></div>
        <div class="cell"><span class="k">P95 延迟<span class="q-tip" tabindex="0" data-tip="95% 的请求耗时不超过此值。\n用来度量长尾：值越接近 P50，体验越稳定；\n显著大于 P50 说明少量请求很慢，需要关注。">?</span></span><span class="v" data-p95>–</span></div>
        <div class="cell"><span class="k">P99 延迟<span class="q-tip" tabindex="0" data-tip="99% 的请求耗时不超过此值。\n极端长尾，反映最慢 1% 的请求；\n用于发现偶发卡顿、超时风险。">?</span></span><span class="v" data-p99>–</span></div>
      </div>
      <div class="tokens-row">
        <div class="seg"><span class="k">输入 Token</span><span class="v" data-pin>0</span></div>
        <div class="arrow">→</div>
        <div class="seg right"><span class="k">输出 Token</span><span class="v" data-pout>0</span></div>
      </div>
      <div class="ladder">
        <div class="cell"><span class="k">请求数</span><span class="v" data-req>0</span></div>
        <div class="cell"><span class="k">成功率</span><span class="v" data-succ>–</span></div>
        <div class="cell"><span class="k">流式数</span><span class="v" data-streamn>0</span></div>
      </div>
      <div class="errs" data-errs><span class="pill empty">无错误</span></div>
      <div class="tune">
        <label>Workers <input type="number" min="1" step="1" data-tune-w></label>
        <label>QPS <input type="number" min="0" step="0.5" data-tune-q></label>
        <button class="btn apply" data-act="apply" data-model="${m.name}" disabled>应用</button>
      </div>
      <div class="tune-warn" data-tune-warn hidden></div>
      <div class="tune-toast" data-tune-toast hidden></div>
      <div class="ctrl">
        <button class="btn go" data-act="start" data-model="${m.name}"><span class="label">启动</span></button>
        <button class="btn stop" data-act="stop" data-model="${m.name}" disabled><span class="label">停止</span></button>
      </div>
    `;
    root.appendChild(card);
  });

  $$('button[data-act]', root).forEach(btn => {
    btn.addEventListener('click', async () => {
      const act = btn.dataset.act;
      const model = btn.dataset.model;
      if (act === 'apply') return; // apply 走 onTuneApply，下面统一委托
      btn.disabled = true;
      try {
        await api('/api/groups/' + act, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ model })
        });
        await refresh();
      } catch (e) {
        showError(`${act} ${model}: ${e.message}`);
        btn.disabled = false;
      }
    });
  });

  // 调档输入框：实时根据 diff 控制按钮 enable + 关闭警告条
  $$('[data-tune-w], [data-tune-q]', root).forEach(el => {
    el.addEventListener('input', () => {
      const card = el.closest('.ch');
      const apply = card.querySelector('[data-act="apply"]');
      const w = +card.querySelector('[data-tune-w]').value;
      const q = +card.querySelector('[data-tune-q]').value;
      const w0 = +(card.dataset.cfgW || 0);
      const q0 = +(card.dataset.cfgQ || 0);
      apply.disabled = (w === w0 && q === q0);
      const warn = card.querySelector('[data-tune-warn]');
      warn.hidden = true;
      warn.dataset.armed = '0';
    });
  });

  // 应用 / 警告条按钮：用事件委托
  root.addEventListener('click', (ev) => {
    const t = ev.target.closest('[data-act="apply"], [data-warn-cancel], [data-warn-confirm]');
    if (!t) return;
    const card = t.closest('.ch');
    if (t.matches('[data-warn-cancel]')) {
      const warn = card.querySelector('[data-tune-warn]');
      warn.hidden = true; warn.dataset.armed = '0';
      return;
    }
    if (t.matches('[data-warn-confirm]')) {
      const warn = card.querySelector('[data-tune-warn]');
      warn.hidden = true; warn.dataset.armed = '0';
      onTuneApply(card, /*confirmed=*/true);
      return;
    }
    onTuneApply(card, /*confirmed=*/false);
  });
}

function onTuneApply(card, confirmed) {
  const apply = card.querySelector('[data-act="apply"]');
  const model = apply.dataset.model;
  const w = +card.querySelector('[data-tune-w]').value;
  const q = +card.querySelector('[data-tune-q]').value;
  if (!Number.isFinite(w) || w < 1) return;
  if (!Number.isFinite(q) || q < 0) return;

  const warn = card.querySelector('[data-tune-warn]');
  if (!confirmed && (w > SOFT_W || q > SOFT_Q)) {
    warn.hidden = false;
    warn.innerHTML =
      `<span class="msg">⚠ Workers=${w} / QPS=${q} 是高负载档位</span>` +
      `<button class="btn cancel" data-warn-cancel>取消</button>` +
      `<button class="btn confirm" data-warn-confirm>确认应用</button>`;
    warn.dataset.armed = '1';
    return;
  }
  applyTune(card, model, w, q);
}

async function applyTune(card, model, workers, qps) {
  const apply = card.querySelector('[data-act="apply"]');
  const start = card.querySelector('[data-act="start"]');
  const stop  = card.querySelector('[data-act="stop"]');
  const toast = card.querySelector('[data-tune-toast]');
  const tw = card.querySelector('[data-tune-w]');
  const tq = card.querySelector('[data-tune-q]');

  apply.disabled = true; start.disabled = true; stop.disabled = true;
  tw.disabled = true; tq.disabled = true;
  const oldLabel = apply.textContent;
  apply.textContent = '应用中…';

  const fromW = +card.dataset.cfgW;
  const fromQ = +card.dataset.cfgQ;

  let ok = false;
  try {
    const res = await api('/api/models/' + encodeURIComponent(model), {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ workers, qps }),
    });
    toast.hidden = false;
    toast.classList.remove('fade');
    toast.textContent =
      `✓ 已应用：Workers ${fromW}→${workers}，QPS ${fromQ}→${qps}` +
      (res.restarted ? '（已重启）' : '');
    setTimeout(() => toast.classList.add('fade'), 1500);
    setTimeout(() => { toast.hidden = true; toast.classList.remove('fade'); }, 2200);
    card.dataset.cfgW = workers;
    card.dataset.cfgQ = qps;
    ok = true;
  } catch (e) {
    showError(`调档失败 · ${e.message}`);
  } finally {
    apply.textContent = oldLabel;
    apply.disabled = ok; // 成功 → disable（输入与新 cfg 相同），失败 → 允许重试
    start.disabled = false; stop.disabled = false;
    tw.disabled = false; tq.disabled = false;
  }
}

function updateCard(card, group, mstats, points) {
  const running = !!group;
  const state = card.querySelector('[data-state]');
  state.textContent = running ? '运行中' : '未运行';
  state.className = 'state ' + (running ? 'live' : 'idle');

  const inflight = group?.inflight ?? 0;
  card.querySelector('[data-inflight]').textContent = inflight;
  card.querySelector('[data-inflight-wrap]').classList.toggle('zero', inflight === 0);

  // tokens/s — sum tokens of last 60 buckets / window
  let tps = 0;
  if (points && points.length) {
    const window = Math.min(60, points.length);
    const recent = points.slice(-window);
    const totalTok = recent.reduce((a, p) => a + (p.tokens || 0), 0);
    const span = Math.max(1, recent[recent.length - 1].ts - recent[0].ts + 1);
    tps = totalTok / span;
  }
  card.querySelector('[data-tps]').textContent = fmt(Math.round(tps));
  card.querySelector('[data-hero]').classList.toggle('live', running || tps > 0);

  const s = mstats || {};
  card.querySelector('[data-p50]').textContent = sec(s.p50_latency_ms);
  card.querySelector('[data-p95]').textContent = sec(s.p95_latency_ms);
  card.querySelector('[data-p99]').textContent = sec(s.p99_latency_ms);
  card.querySelector('[data-pin]').textContent  = fmt(s.prompt_tokens || 0);
  card.querySelector('[data-pout]').textContent = fmt(s.completion_tokens || 0);
  card.querySelector('[data-req]').textContent  = fmt(s.total || 0);
  card.querySelector('[data-succ]').innerHTML   = pct(s.success || 0, s.total || 0)
      + (s.failed ? `<small class="fail-line">−${s.failed} 失败</small>` : '');
  card.querySelector('[data-streamn]').textContent = fmt(s.stream_reqs || 0);

  const errs = Object.entries(s.error_by_kind || {});
  const canceled = s.canceled || 0;
  const errBox = card.querySelector('[data-errs]');
  const parts = [];
  for (const [k, v] of errs) {
    parts.push(`<span class="pill">${ERROR_LABEL[k] || k} ${v}</span>`);
  }
  if (canceled > 0) {
    parts.push(`<span class="pill muted">已取消 ${canceled}</span>`);
  }
  errBox.innerHTML = parts.length === 0
    ? '<span class="pill empty">无错误</span>'
    : parts.join('');

  // buttons
  const goBtn = card.querySelector('button[data-act="start"]');
  const stopBtn = card.querySelector('button[data-act="stop"]');
  goBtn.disabled = running;
  stopBtn.disabled = !running;

  drawSpark(card.querySelector('canvas'), points || []);
}

// ---------- overview (§ 00) ----------
function renderOverview(cfg, modelStats, runningSet, totals) {
  const body = $('#ov-body');
  if (!body) return;
  const escape = (s) => String(s).replace(/[&<>"']/g, c => ({
    '&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'
  }[c]));
  const rows = cfg.models.map(m => {
    const s = modelStats[m.name] || {};
    const live = runningSet.has(m.name);
    const pin  = s.prompt_tokens || 0;
    const pout = s.completion_tokens || 0;
    const tot  = (s.total_tokens != null) ? s.total_tokens : pin + pout;
    const req  = s.total || 0;
    const succPct = req ? ((s.success || 0) / req * 100).toFixed(1) + '%' : '–';
    const failPart = s.failed ? ` <small>−${s.failed} 失败</small>` : '';
    return `
      <div class="ov-row${live ? ' live' : ''}">
        <span>${escape(m.name)}</span>
        <span>${fmt(pin)}</span>
        <span>${fmt(pout)}</span>
        <span>${fmt(tot)}</span>
        <span>${fmt(req)}</span>
        <span>${succPct}${failPart}</span>
      </div>
    `;
  }).join('');
  body.innerHTML = rows;

  $('[data-ov-pin]').textContent  = fmt(totals.pin);
  $('[data-ov-pout]').textContent = fmt(totals.pout);
  $('[data-ov-ptot]').textContent = fmt(totals.tot);
  $('[data-ov-req]').textContent  = fmt(totals.req);
  $('[data-ov-succ]').textContent = totals.req
    ? (totals.succ / totals.req * 100).toFixed(1) + '%'
    : '–';
}

let banner = null;
function showError(msg) {
  if (!banner) {
    banner = document.createElement('div');
    banner.id = 'err-banner';
    document.body.appendChild(banner);
  }
  banner.textContent = '! ' + msg;
  banner.style.display = 'block';
  clearTimeout(showError._t);
  showError._t = setTimeout(() => banner.style.display = 'none', 4500);
}
function clearError() { if (banner) banner.style.display = 'none'; }

async function refresh() {
  let cfg, groups, metrics;
  try {
    [cfg, groups, metrics] = await Promise.all([
      api('/api/config'),
      api('/api/groups'),
      api('/api/metrics'),
    ]);
    clearError();
  } catch (e) {
    showError('连接中断 · ' + e.message);
    return;
  }

  // header
  $('#run-id').textContent = (cfg.run_id || '–').slice(0, 8);
  $('#model-count').textContent = cfg.models.length;
  $('#mode').textContent = cfg.readonly ? '只读' : '实时';
  $('#queue-len').textContent = metrics.recorder_queue ?? 0;
  $('#queue-drops').textContent = metrics.recorder_drops ?? 0;

  // running tally
  const running = groups.length;
  const runningSet = new Set(groups.map(g => g.model));
  const totalInflight = groups.reduce((s, g) => s + (g.inflight || 0), 0);
  const totalWorkers = (cfg.models || []).reduce((s, m) => s + (m.workers || 0), 0);
  let totalReq = 0, totalTok = 0, totalFail = 0;
  let totalPin = 0, totalPout = 0, totalSucc = 0;
  Object.values(metrics.models || {}).forEach(s => {
    totalReq += s.total || 0;
    totalTok += s.total_tokens || 0;
    totalFail += s.failed || 0;
    totalPin  += s.prompt_tokens || 0;
    totalPout += s.completion_tokens || 0;
    totalSucc += s.success || 0;
  });
  $('#tick-running').textContent = running;
  $('#tick-inflight').textContent = totalInflight;
  syncBulkButtons(running, cfg.models?.length || 0);
  $('#tick-workers').textContent = totalWorkers;
  $('#tick-req').textContent = fmt(totalReq);
  $('#tick-tok').textContent = fmt(totalTok);
  $('#tick-fail').textContent = fmt(totalFail);

  // overview (§ 00)
  renderOverview(cfg, metrics.models || {}, runningSet, {
    pin: totalPin, pout: totalPout,
    tot: totalPin + totalPout,
    req: totalReq, succ: totalSucc,
  });

  // (re)build skeleton if model list changed
  const sig = cfg.models.map(m => m.name).join('|');
  if (sig !== cache.sig) {
    buildSkeleton(cfg);
    cache.sig = sig;
  }

  const groupMap = Object.fromEntries(groups.map(g => [g.model, g]));

  // fetch timeseries in parallel; each card has its own
  await Promise.all(cfg.models.map(async (m) => {
    let pts = [];
    try {
      const ts = await api('/api/timeseries?model=' + encodeURIComponent(m.name));
      pts = ts.points || [];
    } catch {}
    const card = $(`.ch[data-model="${CSS.escape(m.name)}"]`);
    if (card) {
      updateCard(card, groupMap[m.name], (metrics.models || {})[m.name], pts);
      syncTune(card, m, !!groupMap[m.name]);
    }
  }));
}

// 把最新 cfg 同步到调档行。仅在用户未在编辑相应输入框时覆写值。
function syncTune(card, m, running) {
  const tw = card.querySelector('[data-tune-w]');
  const tq = card.querySelector('[data-tune-q]');
  const apply = card.querySelector('[data-act="apply"]');
  if (!tw || !tq || !apply) return;

  const editing = document.activeElement === tw || document.activeElement === tq;
  if (!editing) {
    tw.value = m.workers;
    tq.value = m.qps;
  }
  card.dataset.cfgW = m.workers;
  card.dataset.cfgQ = m.qps;

  const dirty = (+tw.value !== m.workers) || (+tq.value !== m.qps);
  apply.disabled = !dirty;
  apply.textContent = running ? '应用并重启' : '应用';
}

// 顶部"全部启动 / 全部停止"按钮：根据 running 数量切换 disabled 态
function syncBulkButtons(running, total) {
  const startBtn = document.getElementById('bulk-start');
  const stopBtn = document.getElementById('bulk-stop');
  if (!startBtn || !stopBtn) return;
  if (startBtn.dataset.busy === '1' || stopBtn.dataset.busy === '1') return;
  startBtn.disabled = total === 0 || running >= total;
  stopBtn.disabled = running === 0;
}

function bindBulkButtons() {
  const startBtn = document.getElementById('bulk-start');
  const stopBtn = document.getElementById('bulk-stop');
  if (!startBtn || !stopBtn) return;

  const run = async (btn, path, label) => {
    btn.dataset.busy = '1';
    btn.disabled = true;
    const original = btn.textContent;
    btn.textContent = label + '…';
    try {
      await api(path, { method: 'POST', headers: { 'Content-Type': 'application/json' } });
      await refresh();
    } catch (e) {
      showError(`${label}: ${e.message}`);
    } finally {
      btn.textContent = original;
      btn.dataset.busy = '0';
    }
  };

  startBtn.addEventListener('click', () => run(startBtn, '/api/groups/start-all', '全部启动'));
  stopBtn.addEventListener('click', () => run(stopBtn, '/api/groups/stop-all', '全部停止'));
}

// kick off
bindBulkButtons();
refresh();
setInterval(refresh, POLL_MS);

// resize redraws sparklines on next tick (debounced)
let rt = 0;
window.addEventListener('resize', () => {
  clearTimeout(rt);
  rt = setTimeout(refresh, 200);
});
