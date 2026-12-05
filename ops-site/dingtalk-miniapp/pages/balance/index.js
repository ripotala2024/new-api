const api = require('../../services/api');
const ui = require('../../services/workspace');
const TABS = [
  { id: 'datasource-monitor', name: '渠道余额', path: '/f/datasource/monitor' },
  { id: 'userbalance', name: '用户余额', path: '/f/userbalance/' }
];

Page({
  data: { authReady: false, authState: 'checking', authTitle: '正在验证身份', authMessage: '正在自动完成钉钉免登及运管站授权检查…', authDetail: '', authButton: '', tabs: [], active: '', items: [], loading: false, denied: false, error: '', webPath: '', note: '' },
  // Wait for the first native page to be ready before invoking DingTalk JSAPI.
  onReady() { this._nativeReady = true; return this.reload(); },
  onShow() { if (this._nativeReady) return this.reload(); },
  reauthenticate() { return ui.retryAuth(this); },
  onPullDownRefresh() { return this.reload().then(ui.stopRefresh); },
  reload() {
    const seq = ui.begin(this, { tabs: [], items: [], denied: false, webPath: '', note: '' });
    return ui.authorize(this, seq).then(boot => {
      if (!boot) return;
      const tabs = TABS.filter(tab => ui.can(boot, tab.id));
      if (!tabs.length) {
        ui.apply(this, seq, { denied: true, loading: false, active: '' });
        return;
      }
      const tab = tabs.find(t => t.id === this.data.active) || tabs[0];
      if (!ui.apply(this, seq, { tabs, active: tab.id, webPath: tab.path })) return;
      if (tab.id === 'datasource-monitor') {
        return api.call('/f/datasource/api/upstream/targets?view=monitor').then(data => {
          const items = ui.rows(data.targets).map(row => ({
            id: row.id, title: row.name, balance: ui.money(row.balance),
            state: row.state === 'below' ? '余额不足' : row.state === 'ok' ? '最近采集正常' : '未知',
            danger: row.state === 'below', detail: '阈值 ' + ui.money(row.threshold) + ' · 今日消耗 ' + ui.money(row.today_consumed),
            time: ui.timestamp(row.last_checked)
          }));
          ui.apply(this, seq, { items, loading: false, note: '最近一次成功采集数据，金额口径与 Web 一致；不主动请求上游。' });
        });
      }
      return api.call('/f/userbalance/api/watch-summary').then(data => {
        if (data.scope !== 'enabled_watches') throw { message: '巡检摘要接口版本不匹配' };
        const items = ui.rows(data.stations).map(row => ({
          id: row.station_id, title: row.station_name,
          balance: '余额不足 ' + row.below_count + ' · 临期 ' + row.expiry_count,
          detail: '监控用户 ' + row.watched_users + ' · 令牌 ' + row.watched_tokens,
          danger: row.below_count > 0 || row.expiry_count > 0 || row.unchecked_count > 0 || row.stale_count > 0,
          state: '未采集 ' + row.unchecked_count + ' · 过期快照 ' + row.stale_count,
          time: ui.timestamp(row.latest_checked_at)
        }));
        ui.apply(this, seq, { items, loading: false, note: '仅统计启用的巡检名单及最近记录，非全量实时余额；过期与未采集数据需复核。' });
      });
    }).catch(error => ui.fail(this, seq, error));
  },
  selectTab(e) {
    const id = e.currentTarget.dataset.id;
    if (id !== this.data.active && this.data.tabs.some(tab => tab.id === id)) {
      this.setData({ active: id });
      this.reload();
    }
  },
  openWeb() { if (this.data.webPath) ui.openTarget(this.data.webPath); }
});
