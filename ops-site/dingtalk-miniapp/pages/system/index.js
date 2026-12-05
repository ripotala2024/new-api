const api = require('../../services/api');
const ui = require('../../services/workspace');

Page({
  data: { authReady: false, authState: 'checking', authTitle: '正在验证身份', authMessage: '正在自动完成钉钉免登及运管站授权检查…', authDetail: '', authButton: '', username: '', featureCount: 0, stationCount: 0, features: [], groups: [], loading: false, denied: false, error: '' },
  // Wait for the first native page to be ready before invoking DingTalk JSAPI.
  onReady() { this._nativeReady = true; return this.reload(); },
  onShow() { if (this._nativeReady) return this.reload(); },
  onPullDownRefresh() { return this.reload().then(ui.stopRefresh); },
  reload() {
    const seq = ui.begin(this, { features: [], groups: [], denied: false, username: '', featureCount: 0, stationCount: 0 });
    return ui.authorize(this, seq).then(boot => boot && ui.apply(this, seq, {
      username: boot.user && boot.user.username || '',
      featureCount: boot.features.length, stationCount: boot.stations.length,
      features: boot.features, groups: ui.groups(boot.features), loading: false
    })).catch(error => ui.fail(this, seq, error));
  },
  openMenu(e) {
    const item = this.data.features.find(row => row.id === e.currentTarget.dataset.id);
    if (item) ui.openMenu(item);
  },
  openWeb() { ui.openTarget(''); },
  reauthenticate() { return ui.retryAuth(this); }
});
