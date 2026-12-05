const api = require('./api');

function can(boot, id) {
  const level = boot && boot.perms && boot.perms[id];
  return level === 'read' || level === 'write';
}

function rows(value) { return Array.isArray(value) ? value : []; }

function timestamp(value) {
  if (!value || !Number.isFinite(Number(value))) return '未采集';
  const d = new Date(Number(value) * 1000);
  const pad = n => ('0' + n).slice(-2);
  return d.getFullYear() + '-' + pad(d.getMonth() + 1) + '-' + pad(d.getDate()) +
    ' ' + pad(d.getHours()) + ':' + pad(d.getMinutes());
}

function money(value) {
  return value === null || value === undefined || !Number.isFinite(Number(value)) ? '—' : '$' + Number(value).toFixed(2);
}

function begin(page, patch) {
  page._seq = (page._seq || 0) + 1;
  page.setData(Object.assign({ loading: true, error: '', bindingState: '' }, patch || {}));
  return page._seq;
}

function apply(page, seq, patch) {
  if (page._seq !== seq) return false;
  page.setData(patch);
  return true;
}

function fail(page, seq, error) {
  const patch = { loading: false, error: error && error.message || '加载失败，请重试', bindingState: error && error.reason === 'binding_pending' ? 'pending' : error && error.reason === 'binding_blocked' ? 'blocked' : '' };
  if (error && (error.code === 401 || error.code === 403)) {
    patch.denied = true;
    if (Array.isArray(page.data.items)) patch.items = [];
    if (Array.isArray(page.data.stations)) patch.stations = [];
    if (Array.isArray(page.data.features)) patch.features = [];
    if (Array.isArray(page.data.metrics)) patch.metrics = [];
    if (Array.isArray(page.data.groups)) patch.groups = [];
    if (typeof page.data.username === 'string') patch.username = '';
    if (Array.isArray(page.data.tabs)) patch.tabs = [];
    if (Array.isArray(page.data.stationNames)) patch.stationNames = [];
  }
  apply(page, seq, patch);
}

function stopRefresh() {
  if (typeof dd.stopPullDownRefresh === 'function') dd.stopPullDownRefresh();
}

function openTarget(target) {
  return api.openWeb(target || '').catch(error => dd.showToast({ content: error.message || '无法打开 Web 页面' }));
}

function openMenu(item) {
  const native = {
    'error-monitor': '/pages/alerts/index',
    'balance-monitor': '/pages/balance/index',
    channel: '/pages/channels/index'
  };
  if (native[item.id]) {
    dd.switchTab({ url: native[item.id] });
    return;
  }
  return openTarget(item.path);
}

function groupOf(id) {
  if (id.indexOf('linked-site:') === 0) return '关联系统';
  if (['analytics-overview', 'analytics-rank', 'channel', 'analytics-bills'].indexOf(id) >= 0) return '渠道与运营';
  if (['analytics-logs', 'error-monitor', 'balance-monitor'].indexOf(id) >= 0) return '日志与监控';
  if (['probe-intelligence', 'probe-availability', 'modeltest', 'benchmark'].indexOf(id) >= 0) return '测试与监测';
  return '系统与运维';
}

function groups(items) {
  const names = ['渠道与运营', '日志与监控', '测试与监测', '系统与运维', '关联系统'];
  return names.map(name => ({ name, items: rows(items).filter(item => groupOf(item.id) === name) }))
    .filter(group => group.items.length > 0);
}

module.exports = { can, rows, timestamp, money, begin, apply, fail, stopRefresh, openTarget, openMenu, groups };
