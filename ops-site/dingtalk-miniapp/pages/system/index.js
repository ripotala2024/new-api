const api = require('../../services/api');

Page({
  data: { username: '', featureCount: 0, stationCount: 0, apiBaseUrl: '', error: '' },

  onShow() {
    const config = getApp().globalData;
    this.setData({ apiBaseUrl: config.apiBaseUrl || '', error: '' });
    api.bootstrap().then(data => {
      this.setData({
        username: data.user && data.user.username ? data.user.username : '',
        featureCount: (data.features || []).length,
        stationCount: (data.stations || []).length
      });
    }).catch(error => this.setData({ error: error.message || '加载失败' }));
  },

  openWeb() {
    api.webSession()
      .then(data => {
        dd.navigateTo({
          url: '/pages/webview/index?path=' + encodeURIComponent(data.path)
        });
      })
      .catch(error => dd.showToast({ content: error.message || '无法打开 Web 管理台' }));
  }
});
