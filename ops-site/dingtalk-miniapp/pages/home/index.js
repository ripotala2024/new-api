const api = require('../../services/api');
const ui = require('../../services/workspace');

Page({
  data: { authReady: false, authState: 'checking', authTitle: '正在验证身份', authMessage: '正在自动完成钉钉免登及运管站授权检查…', authDetail: '', authButton: '', username: '', stationCount: '—', features: [], metrics: [], loading: false, denied: false, error: '' },
  // Wait for the first native page to be ready before invoking DingTalk JSAPI.
  onReady() { this._nativeReady = true; return this.reload(); },
  onShow() { if (this._nativeReady) return this.reload(); },
  reauthenticate() { return ui.retryAuth(this); },
  onPullDownRefresh() { return this.reload().then(ui.stopRefresh); },
  reload() {
    const seq = ui.begin(this, { denied: false, features: [], metrics: [], username: '', stationCount: '—' });
    return ui.authorize(this, seq).then(boot => {
      if (!boot) return;
      if (!ui.apply(this, seq, {
        username: boot.user && boot.user.username || '',
        stationCount: boot.stations.length,
        features: boot.features.slice(0, 8)
      })) return;
      const tasks = [];
      const metric = (id, label, path, getValue) => {
        if (!ui.can(boot, id)) return;
        tasks.push(api.call(path).then(data => ({
          id, label, value: getValue(data), note: ''
        })).catch(error => ({ id, label, value: '—', note: error.message || '暂不可用' })));
      };
      metric('errmon', '待处理报错', '/f/errmon/api/overview', data => typeof data.unhandled === 'number' ? data.unhandled : '—');
      metric('latmon', '延迟预警', '/f/latmon/api/overview', data => typeof data.unhandled === 'number' ? data.unhandled : '—');
      metric('userbalance', '名单余额不足', '/f/userbalance/api/watch-summary', data => {
        if (data.scope !== 'enabled_watches' || !Array.isArray(data.stations)) return '—';
        const pending = data.stations.some(s => s.unchecked_count > 0 || s.stale_count > 0);
        const count = data.stations.reduce((sum, s) => sum + Number(s.below_count || 0), 0);
        return pending ? count + '（待复核）' : count;
      });
      return Promise.all(tasks).then(metrics => ui.apply(this, seq, { metrics, loading: false }));
    }).catch(error => ui.fail(this, seq, error));
  },
  openMenu(e) {
    const item = this.data.features.find(row => row.id === e.currentTarget.dataset.id);
    if (item) ui.openMenu(item);
  },
  more() { dd.switchTab({ url: '/pages/system/index' }); }
});
