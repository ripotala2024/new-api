const TOKEN_KEY = 'ops_dingtalk_session_v2';
let memorySession = null;
let loginFlight = null;
let bootstrapFlight = null;

function config() {
  const app = getApp();
  return app && app.globalData ? app.globalData : {};
}

function authError(stage, reason, message, extra) {
  return Object.assign({ code: 0, stage, reason, message }, extra || {});
}

function nativeError(error, stage) {
  const raw = error && (error.error !== undefined ? error.error : error.errorCode !== undefined ? error.errorCode : error.code);
  const number = Number(raw);
  const sdkCode = raw !== undefined && raw !== null && Number.isFinite(number) ? number : null;
  const detail = String(error && (error.errorMessage || error.errorMsg || error.message) || '').slice(0, 160);
  const denied = /无权|没有权限|未授权|forbidden|permission|denied/i.test(detail);
  let message;
  if (stage === 'auth_code') {
    message = denied
      ? '钉钉拒绝获取免登授权码。请检查当前企业、应用可见范围及预览成员权限。'
      : '未能获取钉钉免登授权码，请确认在企业钉钉内打开应用。';
  } else {
    message = sdkCode === 4 || sdkCode === 11 || denied
      ? '钉钉拒绝网络请求，请检查 HTTP 可信域名与应用版本是否生效。'
      : sdkCode === 13 ? '请求运管站超时，请检查网络。'
      : '无法连接运管站，请检查网络及 HTTPS 服务。';
  }
  return authError(stage, denied ? 'sdk_permission_denied' : 'sdk_failure', message,
    { sdkCode, detail: detail.replace(/https?:\/\/\S+/gi, '[URL]') });
}

function corporateContext() {
  const expected = String(config().corpId || '').trim();
  // Official miniapp JSAPI exposes the active organization as a string property.
  const actual = typeof dd.corpId === 'string' ? dd.corpId.trim() : '';
  if (!expected || expected === '***') throw authError('auth_code', 'corp_config_missing', '小程序企业配置无效，请联系管理员重新构建。');
  if (actual && actual !== expected) {
    throw authError('auth_code', 'corp_mismatch', '当前钉钉组织与运管站所属企业不一致，请切换到正确企业后重新打开。');
  }
  return actual || expected;
}

function scope() {
  const c = config();
  return (c.apiBaseUrl || '').replace(/\/+$/, '') + '|' + (c.corpId || '');
}

function storedSession() {
  let session = memorySession;
  if (!session) {
    try {
      const result = dd.getStorageSync({ key: TOKEN_KEY });
      session = result && result.data;
      if (typeof session === 'string') {
        try { session = JSON.parse(session); } catch (_) { session = null; }
      }
    } catch (_) {}
  }
  if (!session || session.scope !== scope() || typeof session.token !== 'string' ||
      !session.token || !Number.isFinite(session.expiresAt)) return null;
  // Restore once into native memory: subsequent resume checks must not depend
  // on a temporarily unavailable storage bridge.
  memorySession = session;
  return session;
}

function saveSession(data) {
  if (!data || typeof data.token !== 'string' || !data.token || !(Number(data.expires_in) > 0)) {
    throw { code: 0, message: '登录响应无效，请检查服务端版本' };
  }
  memorySession = {
    token: data.token, expiresAt: Date.now() + Number(data.expires_in) * 1000, scope: scope()
  };
  try { dd.setStorageSync({ key: TOKEN_KEY, data: memorySession }); } catch (_) {}
  return memorySession.token;
}

function clearToken(expectedToken) {
  const session = storedSession();
  if (expectedToken && session && session.token !== expectedToken) return;
  memorySession = null;
  const c = config();
  c.user = null;
  c.bootstrap = null;
  try { dd.removeStorageSync({ key: TOKEN_KEY }); } catch (_) {}
}

function parseBody(body) {
  if (typeof body !== 'string') return body;
  try { return JSON.parse(body); } catch (_) { return body; }
}

function httpError(status, body) {
  const error = parseBody(body);
  const message = error && typeof error === 'object' && (error.error || error.message);
  return {
    code: status,
    reason: error && typeof error === 'object' ? error.code : '',
    message: message || (status === 401 ? '登录已过期' : status === 403 ? '当前账号无权限' : '请求失败（' + status + '）')
  };
}

function request(path, options, token) {
  const opts = options || {};
  const base = (config().apiBaseUrl || '').trim().replace(/\/+$/, '');
  if (!/^https:\/\//.test(base) || typeof path !== 'string' || path[0] !== '/' || path[1] === '/') {
    return Promise.reject(authError('network', 'invalid_base_url', '服务地址配置无效，请联系管理员。'));
  }
  const method = (opts.method || 'GET').toUpperCase();
  const headers = { 'Content-Type': 'application/json', Accept: 'application/json', 'X-Ops-Miniapp': '1' };
  for (const key of Object.keys(opts.headers || {})) {
    // Header names are case insensitive; avoid duplicate Content-Type keys at the native bridge.
    const existing = Object.keys(headers).find(name => name.toLowerCase() === key.toLowerCase());
    headers[existing || key] = opts.headers[key];
  }
  if (token) headers.Authorization = 'Bearer ' + token;
  let data = opts.data || {};
  if (method === 'POST' && /^application\/json(?:\s*;|$)/i.test(headers['Content-Type']) &&
      typeof data !== 'string') {
    // DingTalk's native HTTP bridge does not consistently serialize JSON objects.
    data = JSON.stringify(data);
  }
  return new Promise((resolve, reject) => {
    if (typeof dd.httpRequest !== 'function') {
      reject(authError('network', 'api_unavailable', '当前钉钉客户端不支持小程序网络请求，请使用手机钉钉。'));
      return;
    }
    let settled = false;
    const finish = (callback, value) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      callback(value);
    };
    const timer = setTimeout(() => finish(reject, authError('network', 'network_timeout', '连接运管站超时，请重试。')), 17000);
    try { dd.httpRequest({
      url: base + path, method, data, headers, timeout: 15000, dataType: 'text',
      ...(opts.transport === 'dt' ? { impl: 'dt' } : {}),
      success(res) {
        const status = Number(res.status || res.statusCode || 0);
        if (status < 200 || status >= 300) {
          finish(reject, httpError(status, res.data));
          return;
        }
        const data = parseBody(res.data);
        if (!data || typeof data !== 'object') {
          finish(reject, { code: 0, message: '服务返回非 JSON 数据，请检查运管站版本和网络代理' });
          return;
        }
        finish(resolve, data);
      },
      fail(error) {
        const response = error && error.response || {};
        const status = Number(error && (error.status || error.statusCode) || response.status || response.statusCode || 0);
        if (status >= 400) {
          finish(reject, httpError(status, error.data || response.data));
          return;
        }
        if (Number(error && (error.error !== undefined ? error.error : error.errorCode)) === 19) {
          finish(reject, authError('network', 'http_status_unknown', '运管站返回异常 HTTP 状态，请检查登录诊断。', { sdkCode: 19 }));
          return;
        }
        const native = nativeError(error, 'network');
        // DingTalk documents impl=dt for error 12 (socket is closed).
        // Retry only reads and only once; never replay an auth code or write.
        if ((method === 'GET' || method === 'HEAD') && native.sdkCode === 12 && opts.transport !== 'dt') {
          finish(resolve, request(path, Object.assign({}, opts, { transport: 'dt' }), token));
          return;
        }
        finish(reject, native);
      }
    }); } catch (_) {
      finish(reject, authError('network', 'sdk_exception', '钉钉网络接口调用异常，请检查客户端和可信域名。'));
    }
  });
}

function login() {
  if (loginFlight) return loginFlight;
  const attempt = new Promise((resolve, reject) => {
    let corpId;
    try { corpId = corporateContext(); } catch (error) { reject(error); return; }
    if (typeof dd.getAuthCode !== 'function') {
      reject(authError('auth_code', 'api_unavailable', '当前钉钉客户端不支持小程序免登，请升级客户端。'));
      return;
    }
    let settled = false;
    let timer;
    const finishCode = (error, result) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (error) { reject(error); return; }
      if (!result || typeof result.authCode !== 'string' || !result.authCode.trim()) {
        reject(authError('auth_code', 'empty_auth_code', '钉钉未返回有效授权码，请重新免登。'));
        return;
      }
      // One-time code is consumed exactly once. Re-login always requests a fresh code.
      request('/api/dingtalk/miniapp/login', {
        // The official native API documents object data with form-url-encoded transport.
        // Do not put the one-time authorization code in a URL or in logs.
        method: 'POST', data: { auth_code: result.authCode.trim() },
        headers: { 'Content-Type': 'application/x-www-form-urlencoded', 'X-Ops-Auth-Protocol': '3' }
      }).then(data => {
        if (data && (data.state === 'pending' || data.state === 'blocked')) {
          clearToken();
          throw authError('binding', data.state === 'pending' ? 'binding_pending' : 'binding_blocked',
            data.message || (data.state === 'pending' ? '绑定申请已提交，请等待审批' : '绑定已被撤销或拒绝'), { code: 403 });
        }
        if (data && data.state === 'error') {
          throw authError(data.stage || 'server_login', data.code || 'login_failed',
            data.message || '运管站身份验证失败', { platformCode: data.platform_code, upstreamHTTPStatus: data.upstream_http_status });
        }
        const token = saveSession(data);
        config().user = { username: data.username, dingtalkUserId: data.dingtalk_user_id };
        resolve(token);
      }).catch(error => reject(Object.assign({ stage: 'server_login' }, error)));
    };
    timer = setTimeout(() => finishCode(authError('auth_code', 'auth_timeout', '钉钉授权码获取超时，请重试。')), 15000);
    try {
      dd.getAuthCode({ corpId,
        success(result) { finishCode(null, result); },
        fail(error) { finishCode(nativeError(error, 'auth_code')); }
      });
    } catch (_) {
      finishCode(authError('auth_code', 'sdk_exception', '钉钉免登接口调用异常，请检查客户端及应用配置。'));
    }
  });
  loginFlight = attempt.then(token => {
    loginFlight = null;
    return token;
  }, error => {
    loginFlight = null;
    throw error;
  });
  return loginFlight;
}

function ensureSession() {
  try { corporateContext(); } catch (error) { clearToken(); return Promise.reject(error); }
  const session = storedSession();
  return session && session.expiresAt > Date.now() + 30000 ? Promise.resolve(session.token) : login();
}

function classifyError(error, token) {
  if (error.reason !== 'http_status_unknown') return Promise.resolve(error);
  return request('/api/dingtalk/miniapp/session', {}, token).then(result => {
    if (result.state === 'expired') return httpError(401, {});
    if (result.state === 'forbidden') return httpError(403, {});
    return error;
  }, () => error);
}

function call(path, options) {
  const method = (options && options.method || 'GET').toUpperCase();
  return ensureSession().then(token => request(path, options, token).catch(error => classifyError(error, token).then(error => {
    if (error.code !== 401) throw error;
    clearToken(token);
    // Never automatically repeat a potentially non-idempotent business operation.
    if (method !== 'GET' && method !== 'HEAD') throw error;
    return ensureSession().then(next => request(path, options, next).catch(lastError => classifyError(lastError, next).then(lastError => {
      if (lastError.code === 401) clearToken(next);
      throw lastError;
    })));
  })));
}

function bootstrap() {
  if (bootstrapFlight) return bootstrapFlight;
  bootstrapFlight = call('/api/dingtalk/miniapp/bootstrap').then(data => {
    if (!Array.isArray(data.features) || !Array.isArray(data.stations) || !data.perms || typeof data.perms !== 'object') {
      throw { code: 0, message: '服务端尚未升级至小程序 V0.2 接口' };
    }
    config().bootstrap = data;
    config().user = data.user;
    return data;
  }).then(data => {
    bootstrapFlight = null;
    return data;
  }, error => {
    bootstrapFlight = null;
    config().bootstrap = null;
    throw Object.assign({ stage: 'authorization_check' }, error);
  });
  return bootstrapFlight;
}

function webSession(target) {
  return call('/api/dingtalk/miniapp/web-session' + (target ? '?target=' + encodeURIComponent(target) : ''));
}

module.exports = { request, login, ensureSession, call, bootstrap, webSession, clearToken };
