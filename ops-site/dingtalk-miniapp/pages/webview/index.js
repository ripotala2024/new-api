Page({
  data: { url: '', error: '' },
  onLoad(options) {
    const config = getApp().globalData || {};
    let path = '';
    try { path = options && options.path ? decodeURIComponent(options.path) : ''; } catch (_) {}
    const base = (config.apiBaseUrl || '').replace(/\/+$/, '');
    if (!/^https:\/\//.test(base) || !/^\/api\/dingtalk\/miniapp\/web-login\?code=[A-Za-z0-9_-]+$/.test(path)) {
      this.setData({ url: '', error: 'Web 会话链接无效，请返回后重新打开' });
      return;
    }
    this.setData({ url: base + path, error: '' });
  }
});
