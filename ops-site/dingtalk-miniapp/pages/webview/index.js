Page({
  data: { url: '' },

  onLoad(options) {
    const config = getApp().globalData || {};
    const path = options && options.path ? decodeURIComponent(options.path) : '';
    if (!/^\/api\/dingtalk\/miniapp\/web-login\?code=/.test(path)) {
      this.setData({ url: '' });
      dd.showToast({ content: 'Web 会话链接无效' });
      return;
    }
    this.setData({ url: (config.apiBaseUrl || '') + path });
  }
});
