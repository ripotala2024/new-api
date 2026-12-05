const api = require('../../services/api');
const ui = require('../../services/workspace');

const HOME = '/pages/home/index';
const RECOVERY_INTERVAL = 30000;
const READY_TIMEOUT = 20000;
// Module state survives a native page replacement. Never put credentials in
// navigation parameters. Only an explicit user action may reset a failed loop.
let lastRecoveryAt = 0;
let bridgeSeen = false;

function recoveryError() {
  return { stage: 'authorization_check', reason: 'webview_recovery_required',
    message: '网页暂未恢复。点击下方按钮重新加载工作台，无需退出钉钉。' };
}

function isTransient(error) {
  return error && (error.stage === 'network' || error.reason === 'http_status_unknown' ||
    error.code >= 500) && error.code !== 401 && error.code !== 403;
}

Page({
  data: {
    url: '', authReady: false, authState: 'checking', authTitle: '正在验证身份',
    authMessage: '正在自动完成钉钉免登及运管站授权检查…', authDetail: '', authButton: '',
    loading: true
  },
  onLoad(options) {
    this._manualRecovery = options && options.recovery === 'manual';
  },
  onReady() {
    this._nativeReady = true;
    this._visible = true;
    if (this._manualRecovery) {
      this.showFailure(recoveryError());
      return;
    }
    return this.reload();
  },
  onShow() {
    this._visible = true;
    if (this._nativeReady && !this._manualRecovery && !this._redirecting) return this.reload();
  },
  onHide() {
    this._visible = false;
    this.cancelReadyTimer();
  },
  onUnload() {
    this._seq = (this._seq || 0) + 1;
    this._nativeReady = false;
    this._visible = false;
    this._queuedRecovery = null;
    this.cancelReadyTimer();
  },
  cancelReadyTimer() {
    if (this._readyTimer) clearTimeout(this._readyTimer);
    this._readyTimer = null;
  },
  armReadyTimer() {
    this.cancelReadyTimer();
    // A client that never supported the bridge must not be sent into a
    // timeout/reload loop. Once we have seen a message we can detect a dead view.
    if (!bridgeSeen || !this._awaitingReady || !this._visible || !this.data.url || this._redirecting) return;
    const url = this.data.url;
    this._readyTimer = setTimeout(() => {
      if (!this._nativeReady || !this._visible || !this._awaitingReady || this.data.url !== url) return;
      this.queueRecovery(false);
    }, READY_TIMEOUT);
  },
  showFailure(error) {
    this.cancelReadyTimer();
    this._awaitingReady = false;
    this._webToken = '';
    this._queuedRecovery = null;
    const state = ui.authView(error);
    if (error && error.reason === 'webview_recovery_required') {
      state.authTitle = '网页暂未恢复';
      state.authButton = '重新加载工作台';
    }
    this.setData(Object.assign({ url: '' }, state));
  },
  reload() {
    if (this._flight) return this._flight;
    if (this._redirecting || this._manualRecovery) return Promise.resolve();
    const seq = this._seq = (this._seq || 0) + 1;
    if (!this.data.url) {
      this.setData({ authReady: false, authState: 'checking', authTitle: '正在验证身份',
        authMessage: '正在自动完成钉钉免登及运管站授权检查…', authDetail: '', authButton: '', loading: true });
    }
    const attempt = api.bootstrap().then(() => api.ensureSession()).then(token => {
      if (this._seq !== seq || !this._nativeReady) return;
      if (this.data.url && this._webToken === token) {
        // Healthy hot resume: preserve native credentials, current route and
        // embedded analysis browsing contexts. The H5 checks its own cookie.
        if (this._awaitingReady) this.armReadyTimer();
        return;
      }
      // A genuinely renewed native token requires a fresh WebView page, not a
      // remove/add in the same setData batch on the old native component.
      if (this.data.url) return this.recoverWorkspace(false);
      return api.webSession('/miniapp/workspace').then(data => {
        const base = String((getApp().globalData || {}).apiBaseUrl || '').trim().replace(/\/+$/, '');
        if (!/^https:\/\//.test(base) || !data || !/^\/api\/dingtalk\/miniapp\/web-login\?code=[A-Za-z0-9_-]+$/.test(data.path || '')) {
          throw { stage: 'authorization_check', reason: 'invalid_web_handoff', message: '无法建立运管站网页会话，请重试。' };
        }
        if (this._seq !== seq || !this._nativeReady) return;
        this._webToken = token;
        this._awaitingReady = true;
        this.setData({ url: base + data.path + '&client=dingtalk', authReady: true,
          authState: 'ready', authDetail: '', loading: false }, () => this.armReadyTimer());
      });
    }).catch(error => {
      if (this._seq !== seq || !this._nativeReady) return;
      // Network interruptions during app resume are not authorization failures.
      // Keep the existing document; all new business requests remain server-gated.
      if (this.data.url && isTransient(error)) return;
      this.showFailure(error);
    });
    const finish = () => {
      this._flight = null;
      if (!this._nativeReady || this._redirecting || !this._visible) return;
      const queued = this._queuedRecovery;
      this._queuedRecovery = null;
      if (queued && queued.url === this.data.url && this.data.url) return this.recoverWorkspace(queued.manual);
    };
    this._flight = attempt.then(finish, finish);
    return this._flight;
  },
  reauthenticate() {
    if (this._flight || this._redirecting) return this._flight;
    // Retry/refresh does not invalidate a healthy native credential.
    // bootstrap renews only when actually expired or rejected by the server.
    this._manualRecovery = false;
    lastRecoveryAt = 0;
    this._queuedRecovery = null;
    if (this.data.url) return this.recoverWorkspace(true);
    return this.reload();
  },
  queueRecovery(manual) {
    if (!this._nativeReady || !this.data.url || this._redirecting) return;
    if (this._flight || !this._visible) {
      this._queuedRecovery = { url: this.data.url, manual: manual || !!(this._queuedRecovery && this._queuedRecovery.manual) };
      return;
    }
    return this.recoverWorkspace(manual);
  },
  recoverWorkspace(manual) {
    if (this._redirecting || !this._nativeReady) return Promise.resolve();
    const now = Date.now();
    const stopLoop = !manual && lastRecoveryAt !== 0 && now - lastRecoveryAt < RECOVERY_INTERVAL;
    lastRecoveryAt = now;
    this._redirecting = true;
    this._queuedRecovery = null;
    this.cancelReadyTimer();
    // redirectTo closes the old native page and its web-view. The new page
    // validates the cached native token and asks for a fresh one-time handoff.
    // No app-wide restart, password prompt or token in the page URL is needed.
    return new Promise(resolve => {
      let settled = false;
      const finish = success => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        if (!success && this._nativeReady) {
          this._redirecting = false;
          this._manualRecovery = true;
          this.showFailure(recoveryError());
        }
        resolve();
      };
      const timer = setTimeout(() => finish(false), 8000);
      try {
        if (typeof dd.redirectTo !== 'function') { finish(false); return; }
        dd.redirectTo({ url: HOME + (stopLoop ? '?recovery=manual' : '?recovery=auto'),
          success() { finish(true); },
          fail() { finish(false); }
        });
      } catch (_) { finish(false); }
    });
  },
  onWebMessage(event) {
    const detail = event && event.detail;
    const messages = detail && detail.data !== undefined ? detail.data : detail;
    const list = Array.isArray(messages) ? messages : [messages];
    if (!this.data.url || !this._nativeReady || this._redirecting) return;
    // Fixed signals only; never accept an arbitrary URL, credential or identity.
    if (list.some(message => message && message.type === 'ops-web-ready-v1')) {
      bridgeSeen = true;
      this._awaitingReady = false;
      this.cancelReadyTimer();
    }
    const recovery = list.filter(message => message && message.type === 'ops-reauth-v1');
    if (!recovery.length) return;
    bridgeSeen = true;
    return this.queueRecovery(recovery.some(message => message.manual === true));
  }
});
