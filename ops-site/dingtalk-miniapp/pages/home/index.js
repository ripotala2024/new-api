const api = require('../../services/api');
const ui = require('../../services/workspace');

// One native entry, one WebView. Native code owns only authentication and
// the handoff; all business navigation is rendered by the existing H5 SPA.
Page({
  data: {
    url: '', authReady: false, authState: 'checking', authTitle: '正在验证身份',
    authMessage: '正在自动完成钉钉免登及运管站授权检查…', authDetail: '', authButton: '',
    loading: true
  },
  onReady() { this._nativeReady = true; return this.reload(); },
  onShow() { if (this._nativeReady) return this.reload(); },
  onUnload() { this._seq = (this._seq || 0) + 1; this._nativeReady = false; },
  reload() {
    if (this._flight) return this._flight;
    const seq = this._seq = (this._seq || 0) + 1;
    if (!this.data.url) {
      this.setData({ authReady: false, authState: 'checking', authTitle: '正在验证身份',
        authMessage: '正在自动完成钉钉免登及运管站授权检查…', authDetail: '', authButton: '', loading: true });
    }
    const attempt = api.bootstrap().then(() => api.ensureSession()).then(token => {
      if (this._seq !== seq) return;
      // Preserve the current H5 route and iframe pool on normal foreground resume.
      if (this.data.url && this._webToken === token) return;
      return api.webSession('/miniapp/workspace').then(data => {
        const base = String((getApp().globalData || {}).apiBaseUrl || '').trim().replace(/\/+$/, '');
        if (!/^https:\/\//.test(base) || !data || !/^\/api\/dingtalk\/miniapp\/web-login\?code=[A-Za-z0-9_-]+$/.test(data.path || '')) {
          throw { stage: 'authorization_check', reason: 'invalid_web_handoff', message: '无法建立运管站网页会话，请重试。' };
        }
        if (this._seq !== seq) return;
        this._webToken = token;
        this.setData({ url: base + data.path + '&client=dingtalk', authReady: true,
          authState: 'ready', authDetail: '', loading: false });
      });
    }).catch(error => {
      if (this._seq !== seq) return;
      this._webToken = '';
      this.setData(Object.assign({ url: '' }, ui.authView(error)));
    });
    this._flight = attempt.then(() => { this._flight = null; }, () => { this._flight = null; });
    return this._flight;
  },
  reauthenticate() {
    if (this._flight) return this._flight;
    api.clearToken();
    this._webToken = '';
    this.setData({ url: '', authReady: false });
    return this.reload();
  },
  onWebMessage(event) {
    // Accept only this fixed recovery signal, not a URL, code, account or arbitrary JSAPI name.
    const detail = event && event.detail;
    const messages = detail && detail.data !== undefined ? detail.data : detail;
    const list = Array.isArray(messages) ? messages : [messages];
    if (!this.data.url || this._flight ||
        !list.some(message => message && message.type === 'ops-reauth-v1')) return;
    const now = Date.now();
    if (this._lastRecovery && now - this._lastRecovery < 15000) return;
    this._lastRecovery = now;
    return this.reauthenticate();
  }
});
