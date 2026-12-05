const api = require('../../services/api');
const ui = require('../../services/workspace');

Page({
  data: { authReady: false, authState: 'checking', authTitle: '正在验证身份', authMessage: '正在自动完成钉钉免登及运管站授权检查…', authDetail: '', authButton: '', stations: [], stationNames: [], stationIndex: 0, stationId: '', stationName: '', items: [], total: 0, limit: 20, keyword: '', loading: false, denied: false, error: '' },
  // Wait for the first native page to be ready before invoking DingTalk JSAPI.
  onReady() { this._nativeReady = true; return this.reload(); },
  onShow() { if (this._nativeReady) return this.reload(); },
  reauthenticate() { return ui.retryAuth(this); },
  onPullDownRefresh() { return this.reload().then(ui.stopRefresh); },
  reload() {
    const seq = ui.begin(this, { stations: [], stationNames: [], items: [], total: 0, denied: false });
    this._all = [];
    return ui.authorize(this, seq).then(boot => {
      if (!boot) return;
      if (!ui.can(boot, 'channel')) {
        ui.apply(this, seq, { loading: false, denied: true });
        return;
      }
      const stations = boot.stations;
      const selected = stations.find(s => s.id === this.data.stationId) || stations[0];
      if (!selected) {
        ui.apply(this, seq, { loading: false, error: '没有可用运营站点' });
        return;
      }
      if (!ui.apply(this, seq, { stations, stationNames: stations.map(s => s.name), stationIndex: stations.indexOf(selected),
        stationId: selected.id, stationName: selected.name })) return;
      return api.call('/f/channel/api/list?station=' + encodeURIComponent(selected.id) + '&window=1h').then(data => {
        if (!Array.isArray(data)) throw { message: '渠道列表响应无效' };
        if (this._seq !== seq) return;
        this._all = data.map(row => ({
          id: row.id, title: row.name || ('渠道 #' + row.id), type: row.type_name || '未知类型',
          detail: row.group || '—', errors: row.error_count >= 0 ? row.error_count : '—',
          rate: row.error_rate >= 0 ? row.error_rate + '%' : '—',
          state: row.status === 'enabled' ? '启用' : row.status === 'manually_disabled' ? '人工禁用' : row.status === 'auto_disabled' ? '自动禁用' : '未知',
          danger: row.status !== 'enabled'
        }));
        this.setData({ loading: false, limit: 20 });
        this.filter();
      });
    }).catch(error => ui.fail(this, seq, error));
  },
  filter() {
    const keyword = this.data.keyword.trim().toLowerCase();
    const items = ui.rows(this._all).filter(row => !keyword || (row.title + ' ' + row.id + ' ' + row.type).toLowerCase().indexOf(keyword) >= 0);
    this.setData({ total: items.length, items: items.slice(0, this.data.limit) });
  },
  search(e) { this.setData({ keyword: e.detail.value || '', limit: 20 }); this.filter(); },
  more() { this.setData({ limit: this.data.limit + 20 }); this.filter(); },
  selectStation(e) {
    const selected = this.data.stations[Number(e.detail.value)];
    if (selected) { this.setData({ stationId: selected.id }); this.reload(); }
  },
  openWeb() { if (!this.data.denied) ui.openTarget('/f/channel/'); }
});
