const api = require('../../services/api');

Page({
  data: { stations: [] },
  onShow() {
    api.bootstrap().then(data => this.setData({ stations: data.stations || [] }))
      .catch(error => dd.showToast({ content: error.message || '加载失败' }));
  },
  openWeb() {
    const config = getApp().globalData;
    if (dd.openLink) {
      dd.openLink({ url: (config.apiBaseUrl || '') + '/app/' });
    } else {
      dd.showToast({ content: '请在系统页复制 Web 地址' });
    }
  }
});
