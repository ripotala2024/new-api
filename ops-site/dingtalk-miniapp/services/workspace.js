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

const AUTH_LABELS = {
  auth_code: '获取钉钉免登授权码',
  network: '连接运管站',
  server_login: '运管站身份验证',
  app_token: '服务端获取应用凭证',
  user_identity: '服务端换取钉钉用户身份',
  approval_store: '保存绑定申请',
  binding: '账号绑定审批',
  authorization_check: '检查当前账号权限'
};

function authView(error) {
  const state = error && error.reason === 'binding_pending' ? 'pending' :
    error && error.reason === 'binding_blocked' ? 'blocked' : 'error';
  const title = state === 'pending' ? '等待管理员审批' : state === 'blocked' ? '访问权限已停用' : '身份验证未完成';
  const message = state === 'pending' ? '你的绑定申请已自动提交。管理员审批通过后，点击下方按钮即可进入工作台。' :
    state === 'blocked' ? '请联系运管站管理员重新开放绑定申请或启用账号。' :
    error && error.message || '免登失败，请重新验证身份。';
  const stage = AUTH_LABELS[error && error.stage] || '身份与权限检查';
  const parts = [stage];
  if (error && error.sdkCode !== null && error.sdkCode !== undefined) parts.push('钉钉错误码 ' + error.sdkCode);
  if (error && error.platformCode) parts.push('平台错误码 ' + error.platformCode);
  if (error && error.upstreamHTTPStatus) parts.push('上游 HTTP ' + error.upstreamHTTPStatus);
  if (error && error.code >= 400) parts.push('HTTP ' + error.code);
  if (error && error.reason) parts.push(error.reason);
  if (error && error.detail) parts.push(error.detail);
  return {
    authReady: false, authState: state, authTitle: title, authMessage: message,
    authDetail: state === 'pending' || state === 'blocked' ? '' : parts.join(' · '),
    authButton: state === 'pending' || state === 'blocked' ? '刷新审批状态' : '重新免登',
    loading: false, denied: true
  };
}

// Every tab gates the workspace on a live bootstrap. Shared single-flight login prevents
// duplicate one-time-code exchanges if multiple native pages initialize together.
function authorize(page, seq) {
  if (!apply(page, seq, { authReady: false, authState: 'checking', authTitle: '正在验证身份',
    authMessage: '正在自动完成钉钉免登及运管站授权检查…', authDetail: '', authButton: '' })) return Promise.resolve(null);
  return api.bootstrap().then(boot => {
    if (!apply(page, seq, { authReady: true, authState: 'ready', authDetail: '' })) return null;
    return boot;
  }, error => {
    apply(page, seq, authView(error));
    return null;
  });
}

function retryAuth(page) {
  if (page.data.authState === 'checking' || page.data.loading) return Promise.resolve();
  api.clearToken();
  return page.reload();
}

function fail(page, seq, error) {
  if (error && (error.code === 401 || error.reason === 'binding_pending' ||
      error.reason === 'binding_blocked' || error.reason === 'account_disabled' ||
      error.stage === 'auth_code' || error.stage === 'server_login' ||
      error.stage === 'app_token' || error.stage === 'user_identity' || error.stage === 'approval_store')) {
    apply(page, seq, authView(error));
    return;
  }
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

module.exports = { can, rows, timestamp, money, begin, apply, authorize, retryAuth, authView, fail, stopRefresh, openTarget, openMenu, groups };
