const api = require('../../services/api');
const ui = require('../../services/workspace');

const TABS = [
  { id: 'errmon', name: '报错监控', path: '/f/errmon/' },
  { id: 'latmon', name: '延迟预警', path: '/f/latmon/' },
  { id: 'billingalert', name: '扣费异常', path: '/f/billingalert/' }
];

function displayRow(id, item, stationName) {
  const base = { id: item.id, station: item.station_id || stationName, time: ui.timestamp(item.last_seen || item.created_at) };
  if (id === 'errmon') return Object.assign(base, {
    title: item.channel_name || '未记录渠道',
    detail: item.first_content || '无报错内容',
    meta: '错误码 ' + (item.status_code || '—') + ' · 影响调用 ' + (item.call_count || 0),
    target: '/f/errmon/detail?event=' + item.id
  });
  if (id === 'latmon') return Object.assign(base, {
    title: item.channel_name || '未记录渠道',
    detail: item.model_name || '未记录模型',
    meta: '最大延迟 ' + (Number(item.max_latency_ms || 0) / 1000).toFixed(1) + 's · 命中 ' + (item.hit_count || 0),
    target: '/f/latmon/?event=' + item.id
  });
  return Object.assign(base, {
    title: item.model || '扣费异常',
    detail: item.reason || item.end_reason || item.state || '待核对',
    meta: '请求 ' + (item.request_id || '—'),
    target: '/f/billingalert/'
  });
}

Page({
  data: { authReady: false, authState: 'checking', authTitle: '正在验证身份', authMessage: '正在自动完成钉钉免登及运管站授权检查…', authDetail: '', authButton: '', tabs: [], active: '', stations: [], stationNames: [], stationIndex: 0, stationId: '', stationName: '', items: [], total: 0, hasMore: false, page: 1, cursor: 0, loading: false, denied: false, error: '', webPath: '' },
  // Wait for the first native page to be ready before invoking DingTalk JSAPI.
  onReady() { this._nativeReady = true; return this.reload(); },
  onShow() { if (this._nativeReady) return this.reload(); },
  reauthenticate() { return ui.retryAuth(this); },
  onPullDownRefresh() { return this.reload().then(ui.stopRefresh); },
  reload() {
    const seq = ui.begin(this, { items: [], hasMore: false, total: 0, denied: false, tabs: [], stations: [], stationNames: [], webPath: '' });
    return ui.authorize(this, seq).then(boot => {
      if (!boot) return;
      const tabs = TABS.filter(tab => ui.can(boot, tab.id));
      if (!tabs.length) {
        ui.apply(this, seq, { loading: false, denied: true, active: '' });
        return;
      }
      const tab = tabs.find(t => t.id === this.data.active) || tabs[0];
      if (!ui.apply(this, seq, { tabs, active: tab.id, webPath: tab.path })) return;
      return api.call(tab.path + 'api/stations').then(data => {
        let stations = ui.rows(tab.id === 'billingalert' ? data : tab.id === 'latmon' ? data.items : data.stations);
        if (tab.id !== 'billingalert') stations = [{ id: '', name: '全部站点' }].concat(stations);
        const selected = stations.find(s => s.id === this.data.stationId) || stations[0];
        if (!selected) {
          ui.apply(this, seq, { loading: false, error: '没有可用业务站点' });
          return;
        }
        if (!ui.apply(this, seq, {
          stations, stationNames: stations.map(s => s.name), stationIndex: stations.indexOf(selected),
          stationId: selected.id, stationName: selected.name, page: 1, cursor: 0
        })) return;
        return this.fetchPage(seq, 1, 0, false);
      });
    }).catch(error => ui.fail(this, seq, error));
  },
  fetchPage(seq, page, cursor, append) {
    const id = this.data.active;
    const station = encodeURIComponent(this.data.stationId);
    const url = id === 'billingalert' ? '/f/billingalert/api/records?tab=pending&station=' + station + (cursor ? '&before=' + cursor : '') :
      '/f/' + id + '/api/events?status=unhandled&page_size=20&' + (id === 'latmon' ? 'page=' : 'p=') + page + '&station=' + station;
    return api.call(url).then(body => {
      const items = ui.rows(body.items).map(item => displayRow(id, item, this.data.stationName));
      const combined = append ? this.data.items.concat(items) : items;
      const total = id === 'billingalert' ? combined.length : Number(body.total || 0);
      ui.apply(this, seq, { items: combined, total, page, cursor: Number(body.next || 0),
        hasMore: id === 'billingalert' ? Number(body.next || 0) > 0 : combined.length < total, loading: false });
    }).catch(error => ui.fail(this, seq, error));
  },
  selectTab(e) {
    const id = e.currentTarget.dataset.id;
    if (id !== this.data.active && this.data.tabs.some(tab => tab.id === id)) {
      this.setData({ active: id, stationId: '' });
      this.reload();
    }
  },
  selectStation(e) {
    const selected = this.data.stations[Number(e.detail.value)];
    if (!selected) return;
    this.setData({ stationId: selected.id });
    this.reload();
  },
  more() {
    if (this.data.loading || !this.data.hasMore) return;
    const seq = ui.begin(this);
    this.fetchPage(seq, this.data.page + 1, this.data.cursor, true);
  },
  openDetail(e) { ui.openTarget(e.currentTarget.dataset.target); },
  openWeb() { if (this.data.webPath) ui.openTarget(this.data.webPath); }
});
