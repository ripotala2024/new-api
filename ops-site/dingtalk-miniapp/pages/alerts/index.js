const api = require('../../services/api');

Page({
  data: { items: [], loading: false, error: '' },
  onShow() { this.reload(); },
  reload() {
    this.setData({ loading: true, error: '' });
    api.call('/f/errmon/api/events?p=1&page_size=20&status=unhandled')
      .then(data => this.setData({ items: data.items || [], loading: false }))
      .catch(error => this.setData({ loading: false, error: error.message || '加载失败' }));
  }
});
