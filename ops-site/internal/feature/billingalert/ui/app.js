(() => {
  'use strict';
  const $ = id => document.getElementById(id);
  const base = '/f/billingalert/api';
  const names = { failed: '回查失败', skipped: '未能回查', warning: '上游流异常' };
  const reasons = {
    http_404: '上游暂未找到用量',
    scanner_error: '读取上游流时中断',
    client_gone: '客户端断开连接',
    missing_lookup_parameters: '缺少回查所需参数',
    usage_not_available: '上游未返回可用用量',
    transport_error: '上游连接异常',
    timeout: '流式响应超时',
    eof: '流提前结束',
  };
  const outcomes = { done: '已处理', dismissed: '无需回填', failed: '未确认', log_pending: '已调账，日志待更新', processing: '未返回结果' };
  const methods = { manual: '手动调整', upstream: '同步上游', dismiss: '不需要处理' };
  const sortLabels = { time: '发生时间', amount: '原扣费' };
  let tab = 'pending', next = 0, generation = 0, selected = null, busy = false;
  let sort = 'time', order = 'desc';
  const table = $('records');
  const day = new Intl.DateTimeFormat('zh-CN', { year: 'numeric', month: '2-digit', day: '2-digit' });
  const clock = new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false });
  const number = new Intl.NumberFormat('zh-CN');
  const quota = q => `${number.format(q)} quota`;
  const dollars = (q, unit) => `$${(q / unit).toFixed(6)}`;
  const charge = (q, unit) => (unit > 0 ? dollars(q, unit) : quota(q));
  const tokens = ({ input_tokens, cache_tokens, cache_creation_tokens, output_tokens }) =>
    [['输入', input_tokens], ['缓存读取', cache_tokens], ['缓存创建', cache_creation_tokens], ['输出', output_tokens]]
      .filter(([, count]) => count != null)
      .map(([label, count]) => `${label} ${number.format(count)}`)
      .join(' · ');
  const stationQuery = () => new URLSearchParams({ station: $('station').value });

  async function request(path, body, method = 'POST') {
    const init = body ? { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) } : {};
    const response = await fetch(base + path, init);
    const json = await response.json().catch(() => null);
    if (!response.ok || !json) throw new Error(json?.error || `请求失败（${response.status}），请检查权限或登录状态。`);
    return json;
  }

  async function loadNotificationConfig() {
    const input = $('notification-min-amount');
    const save = $('notification-save');
    const feedback = $('notification-feedback');
    try {
      const cfg = await request('/notification-config');
      const canWrite = window.OpsPerm?.canWrite('billingalert');
      input.value = cfg.min_amount_usd;
      input.readOnly = !canWrite;
      input.disabled = false;
      save.hidden = !canWrite;
      save.disabled = !canWrite;
      feedback.textContent = '';
    } catch (e) {
      feedback.textContent = e.message;
    }
  }

  $('notification-form').onsubmit = async event => {
    event.preventDefault();
    const input = $('notification-min-amount');
    const save = $('notification-save');
    const feedback = $('notification-feedback');
    if (save.disabled) return;
    input.disabled = save.disabled = true;
    feedback.textContent = '正在保存…';
    try {
      const cfg = await request('/notification-config', { min_amount_usd: input.value }, 'PUT');
      input.value = cfg.min_amount_usd;
      feedback.textContent = '门槛已保存，下次通知检查时生效。';
    } catch (e) {
      feedback.textContent = e.message;
    } finally {
      input.disabled = save.disabled = false;
    }
  };

  function cell(row, label, className) {
    const td = row.insertCell();
    td.dataset.label = label;
    td.className = className;
    return td;
  }

  function line(host, text, className = 'ba-secondary', tag = 'span') {
    const element = document.createElement(tag);
    element.className = className;
    element.textContent = text;
    host.appendChild(element);
    return element;
  }

  function timestamp(row, label, ts) {
    const date = new Date(ts * 1000);
    const host = cell(row, label, 'ba-time');
    line(host, clock.format(date), 'ba-value');
    line(host, day.format(date));
  }

  function identity(row, a) {
    const host = cell(row, '请求 / 模型', 'ba-identity');
    line(host, a.model || '未知模型', 'ba-value');
    const details = document.createElement('details');
    details.className = 'ba-request';
    const summary = line(details, a.request_id, 'ba-request-summary', 'summary');
    summary.title = '展开查看请求 ID 和上游 ID';
    const ids = document.createElement('dl');
    line(ids, '请求 ID', 'ba-secondary', 'dt');
    line(ids, a.request_id, 'ba-id', 'dd');
    if (a.upstream_request_id) {
      line(ids, '上游 ID', 'ba-secondary', 'dt');
      line(ids, a.upstream_request_id, 'ba-id', 'dd');
    }
    details.appendChild(ids);
    host.appendChild(details);
  }

  function badge(host, text, tone) {
    line(host, text, 'ba-badge ba-' + tone);
  }

  function button(host, name, fn, className = '') {
    const b = document.createElement('button');
    b.className = className;
    b.type = 'button'; b.textContent = name; b.addEventListener('click', fn);
    host.appendChild(b);
  }

  function renderChargeChange(host, receipt, unit) {
    const delta = receipt.new_quota - receipt.old_quota;
    line(host, delta === 0 ? '扣费不变' : `${delta < 0 ? '退回' : '补扣'} ${charge(Math.abs(delta), unit)}`, 'ba-value');
    const range = unit > 0
      ? `${dollars(receipt.old_quota, unit)} → ${dollars(receipt.new_quota, unit)}`
      : `${number.format(receipt.old_quota)} → ${quota(receipt.new_quota)}`;
    line(host, range);
  }

  function renderUsageChange(host, a, response) {
    const original = response?.original_tokens ?? { input_tokens: a.input, cache_tokens: a.cache, cache_creation_tokens: a.cache_creation ?? 0, output_tokens: a.output };
    const corrected = response?.corrected_tokens;
    const comparison = document.createElement('dl');
    comparison.className = 'ba-usage-compare';
    for (const [label, key] of [['输入', 'input_tokens'], ['缓存读取', 'cache_tokens'], ['缓存创建', 'cache_creation_tokens'], ['输出', 'output_tokens']]) {
      line(comparison, label, 'ba-secondary', 'dt');
      const after = corrected?.[key];
      const before = original[key] == null ? '—' : number.format(original[key]);
      const value = line(comparison, corrected ? `${before} → ${after == null ? '—' : number.format(after)}` : before, 'ba-number', 'dd');
      if (corrected && after == null) value.title = '该凭证未记录修正值';
    }
    host.appendChild(comparison);
  }

  function showResult(a, data) {
    const panel = $('latest-result');
    $('result-request').textContent = a.request_id;
    const dismissed = data.outcome === 'dismissed';
    $('result-comparison').hidden = dismissed;
    panel.hidden = false;
    if (dismissed) {
      $('result-title').textContent = '已标记为不需要处理';
      return;
    }
    const amount = $('result-amount'), usage = $('result-usage');
    amount.replaceChildren();
    usage.replaceChildren();
    renderChargeChange(amount, data.result.receipt, a.quota_per_unit);
    renderUsageChange(usage, a, data.result);
    $('result-title').textContent = data.outcome === 'log_pending' ? '已调账，日志待更新'
      : data.result.already_applied ? '已找到既有调账凭证' : '调账完成';
  }

  function renderPending(row, a) {
    timestamp(row, '发生时间', a.created_at);
    identity(row, a);
    const status = cell(row, '异常原因', 'ba-status');
    const reason = a.end_reason || a.reason;
    badge(status, names[a.status] || a.status, a.status === 'warning' ? 'amber' : 'red');
    if (reason) line(status, reasons[reason] || reason).title = reason;
    if (a.state === 'log_pending') badge(status, '已调账 · 日志待更新', 'blue');
    const amount = cell(row, '原扣费', 'ba-amount');
    line(amount, a.quota_per_unit > 0 ? dollars(a.quota, a.quota_per_unit) : quota(a.quota), 'ba-money');
    if (a.quota_per_unit > 0) line(amount, quota(a.quota));
    const usage = cell(row, '原用量', 'ba-usage');
    const counts = document.createElement('dl');
    for (const [label, count] of [['输入', a.input], ['缓存读取', a.cache], ['缓存创建', a.cache_creation ?? 0], ['输出', a.output]]) {
      line(counts, label, 'ba-secondary', 'dt');
      line(counts, number.format(count), 'ba-number', 'dd');
    }
    usage.appendChild(counts);
    const actions = cell(row, '处理', 'ba-actions');
    if (!window.OpsPerm?.canWrite('billingalert')) { line(actions, '只读'); return; }
    if (a.state === 'log_pending') {
      button(actions, '重试更新日志', () => execute(a, { method: 'upstream' }, stationQuery()));
      return;
    }
    const sync = async () => {
      const query = stationQuery();
      if (await OpsUI.confirm({ title: '同步上游并重算', message: '重新取上游用量并按本站原定价结算，可能退款或补扣。若上游仍为流异常，请核对后手动调整。请确认请求：' + a.request_id, danger: true })) {
        await execute(a, { method: 'upstream' }, query);
      }
    };
    const manual = () => {
      selected = { alert: a, query: stationQuery() };
      $('adjust-context').textContent = [a.model, a.request_id].filter(Boolean).join(' · ');
      $('adjust-quota').textContent = a.quota_per_unit > 0
        ? `${dollars(a.quota, a.quota_per_unit)} · ${quota(a.quota)}`
        : quota(a.quota);
      $('adjust-error').textContent = '';
      $('amount').value = '';
      $('input').value = a.input;
      $('cache').value = a.cache;
      $('cache-creation').value = a.cache_creation ?? 0;
      $('output').value = a.output;
      $('adjust').showModal();
    };
    button(actions, '同步上游', sync, a.upstream_abnormal ? '' : 'ba-primary');
    button(actions, '手动调整', manual);
    button(actions, '不需要处理', async () => {
      const query = stationQuery();
      if (await OpsUI.confirm({ title: '确认不需要处理', message: '将这条请求标记为无需回填并移入处理历史。请求 ID ' + a.request_id, confirmText: '确认无需回填' })) {
        await execute(a, { method: 'dismiss' }, query);
      }
    });
  }

  function renderHistory(row, h) {
    const a = h.alert, response = h.result.response, receipt = response?.receipt;
    timestamp(row, '操作时间', h.started_at);
    identity(row, a);
    const operator = cell(row, '处理方式', 'ba-operator');
    line(operator, methods[h.method] || h.method, 'ba-value');
    line(operator, h.actor);
    const amount = cell(row, '扣费变化', 'ba-amount');
    if (receipt) {
      renderChargeChange(amount, receipt, a.quota_per_unit);
    } else {
      line(amount, `原扣费 ${charge(a.quota, a.quota_per_unit)}`);
    }
    const usage = cell(row, '用量变化', 'ba-usage');
    renderUsageChange(usage, a, response);
    if (h.method === 'manual') line(usage, `提交 $${h.request.amount_usd} · ${tokens(h.request)}`);
    const note = response?.already_applied ? '既有凭证，本次未重复调账' : h.result.message;
    const result = cell(row, '结果', 'ba-status');
    badge(result, outcomes[h.outcome] || h.outcome, ['done', 'dismissed'].includes(h.outcome) ? 'green' : 'amber');
    if (note) line(result, note);
    if (h.result.code) line(result, h.result.code);
  }

  async function load(append = false) {
    const current = ++generation;
    const query = stationQuery(); query.set('tab', tab);
    const history = tab === 'history';
    if (!history) {
      query.set('sort', sort);
      query.set('order', order);
    }
    for (const [key, label] of Object.entries(sortLabels)) {
      const control = $('sort-' + key);
      const active = sort === key;
      control.hidden = history;
      control.classList.toggle('ba-primary', active);
      control.textContent = `${label} ${active ? (order === 'asc' ? '↑' : '↓') : '↕'}`;
      control.setAttribute('aria-pressed', String(active));
      control.title = `${label}：点击${active && order === 'desc' ? '升序' : '降序'}`;
    }
    if ($('since').value) query.set('since', Math.floor(new Date($('since').value + 'T00:00:00').getTime() / 1000));
    if (append && next) query.set('before', next);
    $('more').hidden = true;
    $('feedback').dataset.state = '';
    if (!append) {
      table.hidden = true;
      $('list-meta').hidden = true;
      table.tBodies[0].replaceChildren();
    }
    if (!query.get('station')) { $('feedback').textContent = '暂无非主站数据源，请在数据源设置中登记业务站。'; return; }
    $('feedback').textContent = '正在加载…';
    try {
      const data = await request('/records?' + query);
      if (current !== generation) return;
      const heads = history ? ['操作时间', '请求 / 模型', '处理方式', '扣费变化', '用量变化', '结果'] : ['发生时间', '请求 / 模型', '异常原因', '原扣费', '原用量', '处理'];
      table.dataset.view = tab;
      const header = document.createElement('tr');
      heads.forEach(name => {
        const th = document.createElement('th');
        th.scope = 'col';
        th.textContent = name;
        if (!history && name === sortLabels[sort]) th.setAttribute('aria-sort', order === 'asc' ? 'ascending' : 'descending');
        header.appendChild(th);
      });
      table.tHead.replaceChildren(header);
      data.items.forEach(item => (history ? renderHistory : renderPending)(table.tBodies[0].insertRow(), item));
      table.hidden = !table.tBodies[0].rows.length;
      $('list-meta').hidden = table.hidden;
      $('record-count').textContent = `已加载 ${number.format(table.tBodies[0].rows.length)} 条${history ? '处理记录' : '待处理记录'}`;
      $('list-hint').hidden = history;
      $('feedback').textContent = table.hidden ? (history ? '暂无处理历史。' : '当前没有待处理的扣费异常。') : '';
      $('feedback').dataset.state = 'empty';
      next = data.next; $('more').hidden = !next;
    } catch (e) {
      if (current !== generation) return;
      $('feedback').dataset.state = 'error';
      $('feedback').textContent = e.message;
      if (append) $('more').hidden = false;
    }
  }

  async function execute(a, body, query) {
    if (busy) return false;
    busy = true; $('submit').disabled = true;
    $('feedback').dataset.state = '';
    $('feedback').textContent = { upstream: '正在查询上游用量…', manual: '正在等待业务站处理…', dismiss: '正在保存核查结果…' }[body.method];
    $('adjust-error').textContent = '';
    try {
      const data = await request(`/records/${a.id}/resolve?${query}`, body);
      if (query.get('station') === $('station').value) showResult(a, data);
      await load(); return true;
    } catch (e) {
      const refresh = load();
      const current = generation;
      await refresh;
      if ($('adjust').open) $('adjust-error').textContent = e.message;
      else if (current === generation) {
        $('feedback').dataset.state = 'error';
        $('feedback').textContent = e.message;
      }
      return false;
    }
    finally { busy = false; $('submit').disabled = false; }
  }

  $('adjust').addEventListener('cancel', event => { if (busy) event.preventDefault(); });
  $('cancel').onclick = () => { if (!busy) $('adjust').close(); };
  $('adjust-form').onsubmit = async event => {
    event.preventDefault();
    if (!selected || busy) return;
    const body = {
      method: 'manual',
      amount_usd: $('amount').value,
      input_tokens: $('input').valueAsNumber,
      cache_tokens: $('cache').valueAsNumber,
      cache_creation_tokens: $('cache-creation').valueAsNumber,
      output_tokens: $('output').valueAsNumber,
    };
    if (await execute(selected.alert, body, selected.query)) $('adjust').close();
  };
  for (const id of ['pending', 'history']) $(id).onclick = () => {
    tab = id;
    $('date-label').textContent = tab === 'history' ? '处理日期起' : '发生日期起';
    for (const key of ['pending', 'history']) $(key).setAttribute('aria-pressed', String(tab === key));
    load();
  };
  $('more').onclick = () => load(true);
  for (const key of Object.keys(sortLabels)) $('sort-' + key).onclick = () => {
    order = sort === key && order === 'desc' ? 'asc' : 'desc';
    sort = key;
    load();
  };
  $('result-dismiss').onclick = () => { $('latest-result').hidden = true; };
  $('result-history').onclick = () => {
    $('latest-result').hidden = true;
    $('history').click();
  };
  $('refresh').onclick = $('since').onchange = () => load();
  $('station').onchange = () => {
    $('latest-result').hidden = true;
    load();
  };
  (async () => {
    await window.OpsPerm?.ready();
    void loadNotificationConfig();
    const list = await request('/stations');
    list.forEach(s => $('station').add(new Option(s.name || s.id, s.id)));
    const preferred = new URL(location.href).searchParams.get('station');
    if (list.some(s => s.id === preferred)) $('station').value = preferred;
    else if (list.length) $('station').value = list[0].id;
    await load();
  })().catch(e => { $('feedback').textContent = e.message; });
})();
