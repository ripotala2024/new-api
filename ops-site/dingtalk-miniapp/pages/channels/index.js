const api = require('../../services/api');

Page({
  data: { stations: [], error: '' },

  onShow() {
    this.setData({ error: '' });
    api.bootstrap()
      .then(data => this.setData({ stations: data.stations || [] }))
      .catch(error => this.setData({ error: error.message || '加载失败' }));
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
