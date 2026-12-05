const TOKEN_KEY = 'ops_dingtalk_session_v2';
let memorySession = null;
let loginFlight = null;
let bootstrapFlight = null;

function config() {
  const app = getApp();
  return app && app.globalData ? app.globalData : {};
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
    } catch (_) {}
  }
  return session && session.scope === scope() && typeof session.token === 'string' ? session : null;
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
  const base = (config().apiBaseUrl || '').replace(/\/+$/, '');
  if (!/^https:\/\//.test(base) || typeof path !== 'string' || path[0] !== '/' || path[1] === '/') {
    return Promise.reject({ code: 0, message: '服务地址配置无效' });
  }
  const headers = Object.assign({
    'content-type': 'application/json', Accept: 'application/json', 'X-Ops-Miniapp': '1'
  }, opts.headers || {});
  if (token) headers.Authorization = 'Bearer ' + token;
  return new Promise((resolve, reject) => {
    dd.httpRequest({
      url: base + path, method: opts.method || 'GET', data: opts.data || {}, headers, timeout: 15000, dataType: 'text',
      success(res) {
        const status = Number(res.status || res.statusCode || 0);
        if (status < 200 || status >= 300) {
          reject(httpError(status, res.data));
          return;
        }
        const data = parseBody(res.data);
        if (!data || typeof data !== 'object') {
          reject({ code: 0, message: '服务返回非 JSON 数据，请检查运管站版本和网络代理' });
          return;
        }
        resolve(data);
      },
      fail(error) {
        const response = error && error.response || {};
        const status = Number(error && (error.status || error.statusCode) || response.status || response.statusCode || 0);
        if (status >= 400) {
          reject(httpError(status, error.data || response.data));
          return;
        }
        if (Number(error && error.error) === 19) {
          reject({ code: 0, reason: 'http_status_unknown', message: '请求失败，请重试' });
          return;
        }
        reject({ code: 0, message: error && error.errorMessage || '网络异常，请重试' });
      }
    });
  });
}

function login() {
  if (loginFlight) return loginFlight;
  const attempt = new Promise((resolve, reject) => {
    dd.getAuthCode({
      corpId: config().corpId || '',
      success(result) {
        if (!result || !result.authCode) {
          reject({ code: 0, message: '钉钉未返回授权码' });
          return;
        }
        request('/api/dingtalk/miniapp/login', {
          method: 'POST', data: { auth_code: result.authCode }
        }).then(data => {
          if (data && (data.state === 'pending' || data.state === 'blocked')) {
            clearToken();
            throw { code: 403, reason: data.state === 'pending' ? 'binding_pending' : 'binding_blocked',
              message: data.message || (data.state === 'pending' ? '绑定申请已提交，请等待审批' : '绑定已被撤销或拒绝') };
          }
          const token = saveSession(data);
          config().user = { username: data.username, dingtalkUserId: data.dingtalk_user_id };
          resolve(token);
        }).catch(reject);
      },
      fail(error) {
        reject({ code: 0, message: error && error.errorMessage || '无法获取钉钉授权码' });
      }
    });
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
    throw error;
  });
  return bootstrapFlight;
}

function webSession(target) {
  return call('/api/dingtalk/miniapp/web-session' + (target ? '?target=' + encodeURIComponent(target) : ''));
}

function openWeb(target) {
  return webSession(target).then(data => {
    if (!data || !/^\/api\/dingtalk\/miniapp\/web-login\?code=[A-Za-z0-9_-]+$/.test(data.path || '')) {
      throw { code: 0, message: 'Web 会话链接无效' };
    }
    return new Promise((resolve, reject) => {
      dd.navigateTo({
        url: '/pages/webview/index?path=' + encodeURIComponent(data.path),
        success: resolve, fail: () => reject({ code: 0, message: '无法打开 Web 页面' })
      });
    });
  });
}

module.exports = { request, login, ensureSession, call, bootstrap, webSession, openWeb, clearToken };
