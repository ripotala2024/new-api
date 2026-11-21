const api = require('../../services/api');

Page({
  data: {
    username: '',
    featureCount: 0,
    stationCount: 0,
    alertCount: 0,
    balanceCount: 0,
    quickItems: [
      { id: 'alerts', title: '查看告警', description: '处理未收口的业务站报错事件', path: '/pages/alerts/index' },
      { id: 'balance', title: '查看余额', description: '查看各运营站点余额监控摘要', path: '/pages/balance/index' },
      { id: 'channels', title: '查看渠道', description: '进入渠道和站点运维入口', path: '/pages/channels/index' }
    ],
    error: ''
  },

  onShow() {
    this.reload();
  },

  reload() {
    this.setData({ error: '' });
    api.bootstrap().then(data => {
      this.setData({
        username: data.user && data.user.username ? data.user.username : '',
        featureCount: (data.features || []).length,
        stationCount: (data.stations || []).length
      });
      return Promise.all([
        api.call('/f/errmon/api/overview').catch(() => ({})),
        api.call('/f/userbalance/api/overview').catch(() => ({}))
      ]);
    }).then(results => {
      const overview = results[0] || {};
      const balance = results[1] || {};
      this.setData({
        alertCount: Number(overview.unhandled || 0),
        balanceCount: Array.isArray(balance.stations) ? balance.stations.length : 0
      });
    }).catch(error => {
      this.setData({ error: error.message || '加载失败' });
    });
  },

  openPage(e) {
    dd.navigateTo({ url: e.currentTarget.dataset.path });
  }
});
