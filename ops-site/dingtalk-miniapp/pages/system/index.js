const api = require('../../services/api');

Page({
  data: { username: '', featureCount: 0, stationCount: 0, apiBaseUrl: '', error: '' },
  onShow() {
    const config = getApp().globalData;
    this.setData({ apiBaseUrl: config.apiBaseUrl || '' });
    api.bootstrap().then(data => {
      this.setData({
        username: data.user && data.user.username ? data.user.username : '',
        featureCount: (data.features || []).length,
        stationCount: (data.stations || []).length
      });
    }).catch(error => this.setData({ error: error.message || '加载失败' }));
  },
  openWeb() {
    const config = getApp().globalData;
    if (dd.openLink) dd.openLink({ url: (config.apiBaseUrl || '') + '/app/' });
  }
});
