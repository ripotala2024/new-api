const api = require('../../services/api');

Page({
  data: { stations: [], loading: false, error: '' },
  onShow() { this.reload(); },
  reload() {
    this.setData({ loading: true, error: '' });
    api.call('/f/userbalance/api/overview')
      .then(data => this.setData({ stations: data.stations || [], loading: false }))
      .catch(error => this.setData({ loading: false, error: error.message || '加载失败' }));
  }
});
