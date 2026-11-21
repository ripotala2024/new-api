const TOKEN_KEY = 'ops_dingtalk_token';

function appConfig() {
  const app = getApp();
  return app && app.globalData ? app.globalData : {};
}

function storageToken() {
  try {
    const result = dd.getStorageSync({ key: TOKEN_KEY });
    return result && result.data ? result.data : '';
  } catch (_) {
    return '';
  }
}

function saveToken(token) {
  dd.setStorageSync({ key: TOKEN_KEY, data: token });
}

function clearToken() {
  try {
    dd.removeStorageSync({ key: TOKEN_KEY });
  } catch (_) {}
}

function request(path, options) {
  const config = appConfig();
  const opts = options || {};
  const token = storageToken();
  const headers = Object.assign({ 'content-type': 'application/json' }, opts.headers || {});
  if (token) headers.Authorization = 'Bearer ' + token;

  return new Promise((resolve, reject) => {
    dd.httpRequest({
      url: (config.apiBaseUrl || '') + path,
      method: opts.method || 'GET',
      data: opts.data || {},
      headers,
      success(res) {
        let data = res.data;
        if (typeof data === 'string') {
          try { data = JSON.parse(data); } catch (_) {}
        }
        if (res.status === 401) {
          clearToken();
          reject({ code: 401, message: '登录已过期' });
          return;
        }
        if (res.status < 200 || res.status >= 300) {
          reject({ code: res.status, message: data && data.error ? data.error : '请求失败' });
          return;
        }
        resolve(data);
      },
      fail(error) {
        reject({ code: 0, message: error && error.errorMessage ? error.errorMessage : '网络异常' });
      }
    });
  });
}

function login() {
  const config = appConfig();
  return new Promise((resolve, reject) => {
    dd.getAuthCode({
      corpId: config.corpId || '',
      success(result) {
        request('/api/dingtalk/miniapp/login', {
          method: 'POST',
          data: { auth_code: result.authCode }
        }).then(data => {
          saveToken(data.token);
          const app = getApp();
          app.globalData.user = { username: data.username, dingtalkUserId: data.dingtalk_user_id };
          resolve(data);
        }).catch(reject);
      },
      fail(error) {
        reject({ code: 0, message: error && error.errorMessage ? error.errorMessage : '无法获取钉钉授权码' });
      }
    });
  });
}

function ensureSession() {
  return storageToken() ? Promise.resolve() : login();
}

function call(path, options) {
  return ensureSession().then(() => request(path, options));
}

function webSession() {
  return call('/api/dingtalk/miniapp/web-session');
}

function bootstrap() {
  return call('/api/dingtalk/miniapp/bootstrap').then(data => {
    const app = getApp();
    app.globalData.bootstrap = data;
    app.globalData.user = data.user || app.globalData.user;
    return data;
  });
}

module.exports = { request, login, ensureSession, call, bootstrap, webSession, clearToken };
