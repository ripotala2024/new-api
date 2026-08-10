/* 日志同步功能页。规则 CRUD + 启停 + 立即同步 + 重置位点。 */
(function () {
  'use strict';

  const API = '/f/logsync/api';
  let stations = [];
  let rules = [];
  let editingID = null;   // null 表示新增
  let resetTargetID = null;

  // ---- 工具 ----

  // HTML 转义表。用 charCodeAt 匹配而非正则字符类，
  // 避免正则字面量里出现引号——CI 的括号配平检查不解析正则字面量，
  // 引号会被误判为字符串起始，导致后续大括号计数错乱。
  const ESC_MAP = {
    38: '&amp;',  // &
    60: '&lt;',   // <
    62: '&gt;',   // >
    34: '&quot;', // "
    39: '&#39;',  // '
  };

  function esc(s) {
    const str = String(s == null ? '' : s);
    let out = '';
    for (let i = 0; i < str.length; i++) {
      const rep = ESC_MAP[str.charCodeAt(i)];
      out += rep === undefined ? str[i] : rep;
    }
    return out;
  }

  function fmtTime(sec) {
    if (!sec) return '—';
    const d = new Date(sec * 1000);
    const p = (n) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ` +
      `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
  }

  // fmtLag 把「距今多久」渲染成人类可读的滞后量。
  function fmtLag(sec) {
    if (!sec) return '';
    const diff = Math.max(0, Math.floor(Date.now() / 1000) - sec);
    if (diff < 90) return `滞后 ${diff} 秒`;
    if (diff < 5400) return `滞后 ${Math.round(diff / 60)} 分钟`;
    if (diff < 172800) return `滞后 ${Math.round(diff / 3600)} 小时`;
    return `滞后 ${Math.round(diff / 86400)} 天`;
  }

  // 同步位点滞后超过 10 分钟视为落后，UI 标红提示。
  const LAG_ALERT_SEC = 600;

  function isBehind(cursorSec) {
    if (!cursorSec) return false;
    return Math.floor(Date.now() / 1000) - cursorSec > LAG_ALERT_SEC;
  }

  // request 统一处理 JSON 响应与后端 {error} 错误体。
  async function request(path, opts) {
    const r = await fetch(API + path, opts);
    let body = null;
    try {
      body = await r.json();
    } catch (e) {
      // 非 JSON 响应（如网关错误页）按状态码报错
    }
    if (!r.ok) {
      throw new Error((body && body.error) || `HTTP ${r.status}`);
    }
    return body;
  }

  // ---- 加载与渲染 ----

  async function loadStations() {
    const body = await request('/stations');
    stations = (body && body.stations) || [];
  }

  async function loadRules() {
    const body = await request('/rules');
    rules = (body && body.rules) || [];
    renderRules();
  }

  function statusBadge(rule) {
    if (!rule.enabled) return '<span class="ops-badge ops-badge-off">已停用</span>';
    if (rule.last_status === 'failed') return '<span class="ops-badge ops-badge-red">失败</span>';
    if (rule.last_status === 'ok') return '<span class="ops-badge ops-badge-ok">运行中</span>';
    return '<span class="ops-badge ops-badge-gray">待运行</span>';
  }

  function stationCell(name) {
    const stale = name.indexOf('（已失效）') >= 0;
    return `<span class="ls-station${stale ? ' is-stale' : ''}">${esc(name)}</span>`;
  }

  function renderRules() {
    const tbody = document.getElementById('rule-rows');
    document.getElementById('rule-count').textContent =
      rules.length ? `共 ${rules.length} 条` : '';

    if (!rules.length) {
      tbody.innerHTML =
        '<tr><td colspan="8" class="ops-table-empty">' +
        '暂无同步规则，点右上「新增规则」创建</td></tr>';
      return;
    }

    tbody.innerHTML = rules.map((r) => {
      const lag = fmtLag(r.cursor_sec);
      const lagCls = isBehind(r.cursor_sec) ? ' is-behind' : '';
      return `<tr data-id="${r.id}">
        <td>${esc(r.name || '(未命名)')}</td>
        <td>
          <div class="ls-route">
            ${stationCell(r.src_station_name)}
            <span class="ls-arrow">→</span>
            ${stationCell(r.dst_station_name)}
          </div>
        </td>
        <td>${esc(r.log_type_name)}</td>
        <td>${statusBadge(r)}</td>
        <td>
          <div class="ls-cursor">
            <span class="ls-cursor-time">${fmtTime(r.cursor_sec)}</span>
            ${lag ? `<span class="ls-cursor-lag${lagCls}">${esc(lag)}</span>` : ''}
          </div>
        </td>
        <td class="ls-num">${Number(r.synced_total || 0).toLocaleString()}</td>
        <td>
          <div class="ls-run">
            <span>${fmtTime(r.last_run_at)}</span>
            ${r.last_error ? `<span class="ls-run-err" title="${esc(r.last_error)}">${esc(r.last_error)}</span>` : ''}
          </div>
        </td>
        <td class="ls-col-ops">
          <div class="ls-ops">
            <button class="ops-btn-sm" data-act="run">立即同步</button>
            <button class="ops-btn-sm" data-act="toggle">${r.enabled ? '停用' : '启用'}</button>
            <button class="ops-btn-sm" data-act="edit">编辑</button>
            <button class="ops-btn-sm" data-act="reset">重置位点</button>
            <button class="ops-btn-danger ops-btn-sm" data-act="del">删除</button>
          </div>
        </td>
      </tr>`;
    }).join('');
  }

  // ---- 规则弹窗 ----

  function fillStationSelect(el, selected) {
    el.innerHTML = ['<option value="">请选择站点</option>'].concat(
      stations.map((s) => {
        const tag = s.is_main ? '（主站）' : '';
        const sel = s.id === selected ? ' selected' : '';
        return `<option value="${esc(s.id)}"${sel}>${esc(s.name || s.id)}${tag}</option>`;
      })
    ).join('');
  }

  function openRuleModal(rule) {
    editingID = rule ? rule.id : null;
    document.getElementById('rule-modal-title').textContent =
      rule ? '编辑同步规则' : '新增同步规则';
    document.getElementById('f-name').value = rule ? (rule.name || '') : '';
    fillStationSelect(document.getElementById('f-src'), rule ? rule.src_station : '');
    fillStationSelect(document.getElementById('f-dst'), rule ? rule.dst_station : '');
    document.getElementById('f-type').value = String(rule ? rule.log_type : 2);
    document.getElementById('f-enabled').checked = rule ? !!rule.enabled : true;
    document.getElementById('rule-modal').classList.add('show');
  }

  function closeRuleModal() {
    document.getElementById('rule-modal').classList.remove('show');
    editingID = null;
  }

  async function saveRule() {
    const payload = {
      name: document.getElementById('f-name').value.trim(),
      src_station: document.getElementById('f-src').value,
      dst_station: document.getElementById('f-dst').value,
      log_type: parseInt(document.getElementById('f-type').value, 10),
      enabled: document.getElementById('f-enabled').checked,
    };
    if (!payload.src_station || !payload.dst_station) {
      OpsUI.toast('请选择源站与目标站', { type: 'err' });
      return;
    }
    if (payload.src_station === payload.dst_station) {
      OpsUI.toast('源站与目标站不能相同', { type: 'err' });
      return;
    }
    const btn = document.getElementById('btn-save');
    btn.disabled = true;
    try {
      if (editingID) {
        await request(`/rules/${editingID}`, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(payload),
        });
      } else {
        await request('/rules', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(payload),
        });
      }
      closeRuleModal();
      OpsUI.toast('已保存', { type: 'ok' });
      await loadRules();
    } catch (e) {
      OpsUI.toast('保存失败：' + e.message, { type: 'err' });
    } finally {
      btn.disabled = false;
    }
  }

  // ---- 重置位点弹窗 ----

  function openResetModal(id) {
    resetTargetID = id;
    document.getElementById('f-reset-at').value = '';
    document.getElementById('reset-modal').classList.add('show');
  }

  function closeResetModal() {
    document.getElementById('reset-modal').classList.remove('show');
    resetTargetID = null;
  }

  async function confirmReset() {
    const raw = document.getElementById('f-reset-at').value;
    // 留空 → cursor_sec=0，回到「首次运行」态。
    const cursorSec = raw ? Math.floor(new Date(raw).getTime() / 1000) : 0;
    const id = resetTargetID;
    try {
      await request(`/rules/${id}/reset`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ cursor_sec: cursorSec }),
      });
      closeResetModal();
      OpsUI.toast('位点已重置', { type: 'ok' });
      await loadRules();
    } catch (e) {
      OpsUI.toast('重置失败：' + e.message, { type: 'err' });
    }
  }

  // ---- 行内操作 ----

  async function runRule(id, btn) {
    btn.disabled = true;
    const original = btn.textContent;
    btn.textContent = '同步中…';
    try {
      const body = await request(`/rules/${id}/run`, { method: 'POST' });
      const s = (body && body.stat) || {};
      OpsUI.toast(
        `同步完成：拉取 ${s.fetched || 0} 条，写入 ${s.inserted || 0} 条，跳过 ${s.skipped || 0} 条`,
        { type: 'ok' }
      );
      await loadRules();
    } catch (e) {
      OpsUI.toast('同步失败：' + e.message, { type: 'err' });
      await loadRules();
    } finally {
      btn.disabled = false;
      btn.textContent = original;
    }
  }

  async function toggleRule(rule) {
    try {
      await request(`/rules/${rule.id}/toggle`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ enabled: !rule.enabled }),
      });
      OpsUI.toast(rule.enabled ? '已停用' : '已启用', { type: 'ok' });
      await loadRules();
    } catch (e) {
      OpsUI.toast('操作失败：' + e.message, { type: 'err' });
    }
  }

  async function deleteRule(rule) {
    const ok = await OpsUI.confirm({
      title: '删除同步规则',
      message: `确认删除规则「${rule.name || '(未命名)'}」？` +
        '已归档到目标站的日志不会被删除，仅停止后续同步。',
      confirmText: '删除',
      danger: true,
    });
    if (!ok) return;
    try {
      await request(`/rules/${rule.id}`, { method: 'DELETE' });
      OpsUI.toast('已删除', { type: 'ok' });
      await loadRules();
    } catch (e) {
      OpsUI.toast('删除失败：' + e.message, { type: 'err' });
    }
  }

  // ---- 事件绑定 ----

  function bind() {
    document.getElementById('btn-refresh').addEventListener('click', () => {
      loadRules().catch((e) => OpsUI.toast('加载失败：' + e.message, { type: 'err' }));
    });
    document.getElementById('btn-new').addEventListener('click', () => openRuleModal(null));
    document.getElementById('btn-cancel').addEventListener('click', closeRuleModal);
    document.getElementById('btn-save').addEventListener('click', saveRule);
    document.getElementById('btn-reset-cancel').addEventListener('click', closeResetModal);
    document.getElementById('btn-reset-confirm').addEventListener('click', confirmReset);

    // 点遮罩关闭弹窗
    ['rule-modal', 'reset-modal'].forEach((mid) => {
      document.getElementById(mid).addEventListener('click', (e) => {
        if (e.target.id === mid) {
          if (mid === 'rule-modal') closeRuleModal();
          else closeResetModal();
        }
      });
    });

    // 行内操作用事件委托，避免每次重渲染重复绑定。
    document.getElementById('rule-rows').addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-act]');
      if (!btn) return;
      const tr = btn.closest('tr[data-id]');
      if (!tr) return;
      const id = parseInt(tr.dataset.id, 10);
      const rule = rules.find((r) => r.id === id);
      if (!rule) return;

      switch (btn.dataset.act) {
        case 'run': runRule(id, btn); break;
        case 'toggle': toggleRule(rule); break;
        case 'edit': openRuleModal(rule); break;
        case 'reset': openResetModal(id); break;
        case 'del': deleteRule(rule); break;
      }
    });
  }

  async function init() {
    bind();
    try {
      await loadStations();
    } catch (e) {
      OpsUI.toast('站点列表加载失败：' + e.message, { type: 'err' });
    }
    try {
      await loadRules();
    } catch (e) {
      document.getElementById('rule-rows').innerHTML =
        `<tr><td colspan="8" class="ops-table-empty">加载失败：${esc(e.message)}</td></tr>`;
    }
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
