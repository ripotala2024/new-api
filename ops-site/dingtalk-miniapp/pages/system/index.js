const api = require('../../services/api');
const ui = require('../../services/workspace');

Page({
  data: { username: '', featureCount: 0, stationCount: 0, features: [], groups: [], loading: false, denied: false, error: '' },
  onShow() { return this.reload(); },
  onPullDownRefresh() { return this.reload().then(ui.stopRefresh); },
  reload() {
    const seq = ui.begin(this, { features: [], groups: [], denied: false, username: '', featureCount: 0, stationCount: 0 });
    return api.bootstrap().then(boot => ui.apply(this, seq, {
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
  reauthenticate() { api.clearToken(); this.reload(); }
});
