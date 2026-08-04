// 用 jsdom 真实渲染 userbalance 页面并驱动交互，捕获 Go 侧单测覆盖不到的前端错误：
// 未定义变量、DOM 选择器写错、渲染函数崩溃、字段名与后端 JSON 不一致等。
import { JSDOM, VirtualConsole } from 'jsdom';
import { readFileSync } from 'fs';
import { fileURLToPath } from 'url';
import { join } from 'path';

// UI 目录相对本脚本定位，便于在任意工作目录下运行；可用 UB_UI 覆盖。
const UI = process.env.UB_UI ||
  fileURLToPath(new URL('../../internal/feature/userbalance/ui/', import.meta.url));
const html = readFileSync(join(UI, 'index.html'), 'utf8');
const appJS = readFileSync(join(UI, 'app.js'), 'utf8');

const errors = [];
const vc = new VirtualConsole();
vc.on('jsdomError', e => errors.push('jsdomError: ' + (e.stack || e.message)));
vc.on('error', (...a) => errors.push('console.error: ' + a.join(' ')));

// 后端响应桩：字段名严格照 handler 的 JSON tag 写，任何不一致都会在渲染时暴露。
// 中国站配 CNY 显示（后端已算好 *_disp 与 currency_symbol）；美国站 USD。
// 前端只渲染后端算好的显示文本，不自己乘汇率。
const STATIONS = {
  stations: [
    { station_id: 'cn', station_name: '中国站', user_threshold: 5000000, token_threshold: 1500000, user_threshold_disp: 70, token_threshold_disp: 21, currency_symbol: '¥', display_type: 'CNY', expiry_days: 7, updated_at: 1700000000 },
    { station_id: 'us', station_name: '美国站', user_threshold: 0, token_threshold: 0, user_threshold_disp: 0, token_threshold_disp: 0, currency_symbol: '$', display_type: 'USD', expiry_days: 0, updated_at: 0 },
  ],
};
const now = Math.floor(Date.now() / 1000);
const OVERVIEW = {
  total: 4,
  stations: [
    { station_id: 'cn', station_name: '中国站', user_count: 2, token_count: 1, below_count: 1, expiring_count: 1, currency_symbol: '¥', display_type: 'CNY', truncated: false },
    { station_id: 'us', station_name: '美国站', user_count: 1, token_count: 0, below_count: 0, expiring_count: 0, currency_symbol: '$', display_type: 'USD', truncated: true },
  ],
  errors: [{ station_id: 'bad', station_name: '坏站', error: 'upstream bad: network: timeout' }],
  items: [
    { station_id: 'cn', station_name: '中国站', kind: 'user', object_id: 1, name: 'alice（Alice）', owner: '', group: 'vip', status: 1, status_name: '启用', quota: 3500000, used_quota: 500000, balance_display: '¥49.00', used_display: '¥7.00', threshold_display: '¥70.00', currency_symbol: '¥', unlimited: false, expired_time: 0, created_at: now - 8640000, last_used_at: now - 3600, remark: '', watched: true, watch_id: 5, watch_enabled: true, alert_sent_count: 2, alert_acked: false, override_threshold: 0, override_expiry_days: 0, effective_threshold: 5000000, effective_expiry_days: 7, state: 'below', expiry_state: 'ok', last_checked_at: now - 120 },
    { station_id: 'cn', station_name: '中国站', kind: 'user', object_id: 2, name: 'bob', owner: '', group: '', status: 2, status_name: '禁用', quota: 50000000, used_quota: 0, balance_display: '¥700.00', used_display: '¥0.00', threshold_display: '¥70.00', currency_symbol: '¥', unlimited: false, expired_time: 0, created_at: now, last_used_at: 0, remark: '', watched: false, watch_id: 0, watch_enabled: false, override_threshold: 0, override_expiry_days: 0, effective_threshold: 5000000, effective_expiry_days: 7, state: 'ok', expiry_state: 'ok', last_checked_at: 0 },
    { station_id: 'cn', station_name: '中国站', kind: 'token', object_id: 11, name: 'tk-prod', owner: 'alice', group: 'vip', status: 1, status_name: '启用', quota: 0, used_quota: 0, balance_display: '¥0.00', used_display: '¥0.00', threshold_display: '¥1,386.00', override_threshold_input: 1386, currency_symbol: '¥', unlimited: true, expired_time: now + 3 * 86400, created_at: now, last_used_at: now, remark: '', watched: true, watch_id: 6, watch_enabled: true, alert_sent_count: 3, alert_acked: true, override_threshold: 99000000, override_expiry_days: 14, effective_threshold: 99000000, effective_expiry_days: 14, state: 'ok', expiry_state: 'soon', last_checked_at: now - 60 },
    { station_id: 'us', station_name: '美国站', kind: 'token', object_id: 12, name: 'tk-old', owner: 'carol', group: '', status: 3, status_name: '已过期', quota: 0, used_quota: 0, balance_display: '$0.00', used_display: '$0.00', threshold_display: '', currency_symbol: '$', unlimited: false, expired_time: now - 86400, created_at: now, last_used_at: 0, remark: '', watched: false, watch_id: 0, watch_enabled: false, override_threshold: 0, override_expiry_days: 0, effective_threshold: 0, effective_expiry_days: 0, state: 'ok', expiry_state: 'expired', last_checked_at: 0 },
  ],
};

const calls = [];
const dom = new JSDOM(html, {
  runScripts: 'outside-only',
  url: 'http://localhost:3001/f/userbalance/',
  virtualConsole: vc,
  pretendToBeVisual: true,
});
const w = dom.window;

w.fetch = async (url, opts) => {
  calls.push({ url: String(url), method: (opts && opts.method) || 'GET', body: opts && opts.body });
  const u = String(url);
  let data = { ok: true };
  if (u.includes('/api/stations')) data = STATIONS;
  else if (u.includes('/api/overview')) data = OVERVIEW;
  else if (u.includes('/api/nav')) data = [];
  return { ok: true, status: 200, json: async () => data, text: async () => JSON.stringify(data) };
};
// shell-nav.js 未加载，桩掉页面用到的两个外壳 API。
w.OpsUI = {
  toast: (t, o) => calls.push({ toast: t, type: o && o.type }),
  confirm: async () => true,
  alert: async () => {},
};
w.OpsPerm = { applyReadonly: () => {} };

w.eval(appJS);
await new Promise(r => setTimeout(r, 300));

const $ = s => w.document.querySelector(s);
const fail = [];
const check = (cond, msg) => { if (!cond) fail.push(msg); };

// —— 断言：初始化必须打两个接口 ——
check(calls.some(c => c.url.includes('/api/stations')), '未调用 /api/stations');
check(calls.some(c => c.url.includes('/api/overview')), '未调用 /api/overview');

// —— 断言：类型筛选默认「仅用户」，首屏请求就带 kind=user ——
// 令牌数量远多于用户，默认混在一起看不清谁欠费。
check($('#f-kind').value === 'user', '类型筛选默认值应为 user，实际=' + $('#f-kind').value);
const firstOverview = calls.find(c => c.url.includes('/api/overview'));
check(firstOverview && firstOverview.url.includes('kind=user'),
  '首屏 overview 未带 kind=user，实际=' + (firstOverview && firstOverview.url));

// —— 断言：状态筛选默认「启用」，首屏就带 status=1 ——
// 禁用/已过期/已耗尽的对象无需处置，默认不该占据列表。
check($('#f-status').value === '1', '状态筛选默认值应为 1，实际=' + $('#f-status').value);
check(firstOverview && firstOverview.url.includes('status=1'),
  '首屏 overview 未带 status=1，实际=' + (firstOverview && firstOverview.url));

// —— 断言：汇总卡渲染 ——
const cards = $('#cards').innerHTML;
check(cards.includes('中国站'), '汇总卡缺中国站');
check(cards.includes('美国站'), '汇总卡缺美国站');
check(cards.includes('坏站'), '失败站点卡未渲染');
check(cards.includes('timeout'), '失败原因未展示');
check(cards.includes('数据可能不完整') || cards.includes('不完整'), 'truncated 站点未提示数据不完整');
check((cards.match(/配置阈值/g) || []).length >= 3, '失败站点也应有「配置阈值」入口');

// —— 断言：表格渲染 ——
const tb = $('#tbody').innerHTML;
check(!tb.includes('没有匹配的对象'), '表格渲染为空态，说明 items 未被消费');
check(tb.includes('alice'), '缺 alice 行');
check(tb.includes('tk-prod'), '缺 tk-prod 行');
check(tb.includes('所属 alice'), '令牌行未显示所属用户');
check(tb.includes('无限额度'), 'unlimited 令牌未显示「无限额度」');
check(tb.includes('¥49.00'), 'alice 余额未按站点显示口径（CNY）渲染');
check(tb.includes('¥700.00'), 'bob 余额未按显示口径渲染');
check(tb.includes('额度不足'), 'below 行缺告警徽标');
check(tb.includes('临期'), 'soon 行缺临期徽标');
check(tb.includes('已过期'), 'expired 行缺已过期徽标');
check(tb.includes('剩 3 天'), '临期剩余天数未渲染');
// 用户行过期列必须是 —（主站 User 无过期字段）；永不过期令牌单独在 probe 中验证。
const aliceRow = tb.split('<tr>').find(r => r.includes('alice（Alice）')) || '';
const aliceTds = aliceRow.match(/<td[^>]*>[\s\S]*?<\/td>/g) || [];
check(aliceTds.length === 9, '用户行列数应为 9, 实际=' + aliceTds.length);
check((aliceTds[6] || '').includes('—'), '用户行过期列应为 —, 实际=' + (aliceTds[6]||''));
check(tb.includes('已监控'), 'watched 对象未显示已监控');
check(tb.includes('阈值…'), 'watched 对象缺独立的阈值配置按钮');
check(tb.includes('加入监控'), '未监控对象缺加入按钮');
check(tb.includes('(覆盖)'), '覆盖阈值未标注');
check(tb.includes('2/3'), '未渲染收敛次序徽标');
check(tb.includes('🔕'), '未渲染静默按钮');
check(tb.includes('已确认'), 'alert_acked 对象未显示已确认灰标');
check(!/undefined/.test(tb), '表格含 undefined，字段名与后端不一致：' + (tb.match(/.{0,60}undefined.{0,30}/) || [''])[0]);
check(!/NaN/.test(tb), '表格含 NaN：' + (tb.match(/.{0,60}NaN.{0,30}/) || [''])[0]);
check($('#cnt').textContent.includes('4'), '计数未显示总数, 实际=' + $('#cnt').textContent);

// —— 断言：金额直接用后端算好的显示文本，前端不 toFixed/不乘汇率 ——
// 美国站行显示 $，中国站行显示 ¥，两种符号都应出现（口径来自后端 *_display）。
check(tb.includes('$0.00'), '美国站行未按 USD 显示口径渲染');
check(!/balance_usd|used_usd|exchange_rate|exchangeRate/.test(appJS),
  'app.js 仍引用已废弃的 *_usd/exchange_rate 字段');

// —— 断言：站点下拉已填充 ——
check($('#f-station').innerHTML.includes('中国站'), '站点下拉未填充');

// —— 交互：打开站点阈值配置模态并保存 ——
w.openCfg('cn');
check($('#cfgModal').classList.contains('show'), '配置模态未打开');
// 阈值按显示货币回填（user_threshold_disp=70），不是 quota。
check($('#c_user_th').value === '70', '阈值未按显示货币回填, 实际=' + $('#c_user_th').value);
check($('#c_expiry').value === '7', '临期天数未回填');
check($('#cfg-title').textContent.includes('中国站'), '模态标题未带站点名');
check($('#c_unit_hint').textContent.includes('¥'), '阈值单位提示未显示货币符号');
calls.length = 0;
$('#cfgSave').dispatchEvent(new w.Event('click'));
await new Promise(r => setTimeout(r, 200));
const cfgPut = calls.find(c => c.method === 'PUT' && c.url.includes('/api/config'));
check(!!cfgPut, '保存未发 PUT /api/config');
if (cfgPut) {
  const b = JSON.parse(cfgPut.body);
  check(b.station_id === 'cn', 'PUT body station_id 错: ' + cfgPut.body);
  // 提交显示货币值（70），后端负责转 quota。
  check(b.user_threshold === 70 && b.expiry_days === 7, 'PUT body 阈值错: ' + cfgPut.body);
}

// —— 交互：加入监控 ——
calls.length = 0;
w.addWatch('cn|user|2');
await new Promise(r => setTimeout(r, 200));
const post = calls.find(c => c.method === 'POST' && c.url.includes('/api/watches'));
check(!!post, '加入监控未发 POST /api/watches');
if (post) {
  const b = JSON.parse(post.body);
  check(b.station_id === 'cn' && b.kind === 'user' && b.object_id === 2, 'POST body 错: ' + post.body);
  check(b.object_name === 'bob', 'POST 未带对象名快照: ' + post.body);
}

// —— 交互：已监控对象改覆盖阈值 ——
w.openWatch('cn|token|11');
check($('#watchModal').classList.contains('show'), '监控设置模态未打开');
// 覆盖阈值按显示货币回填（override_threshold_input=1386），不是 quota。
check($('#w_th').value === '1386', '覆盖阈值未按显示货币回填, 实际=' + $('#w_th').value);
check($('#w_expiry').value === '14', '覆盖临期天数未回填');
calls.length = 0;
$('#wSave').dispatchEvent(new w.Event('click'));
await new Promise(r => setTimeout(r, 200));
const put = calls.find(c => c.method === 'PUT' && c.url.includes('/api/watches/6'));
check(!!put, '保存未发 PUT /api/watches/{watch_id}，实际: ' + JSON.stringify(calls.map(c => c.method + ' ' + c.url)));
if (put) {
  const b = JSON.parse(put.body);
  check(b.threshold === 1386, 'PUT body 阈值应为显示货币值 1386: ' + put.body);
}

// —— 交互：移出监控（走 OpsUI.confirm）——
w.openWatch('cn|token|11');
calls.length = 0;
$('#wRemove').dispatchEvent(new w.Event('click'));
await new Promise(r => setTimeout(r, 200));
const del = calls.find(c => c.method === 'DELETE' && c.url.includes('/api/watches/6'));
check(!!del, '移出监控未发 DELETE');

// —— 交互：人工静默 ——
calls.length = 0;
await w.ackAlerts(5);
await new Promise(r => setTimeout(r, 200));
const ack = calls.find(c => c.method === 'POST' && c.url.includes('/api/ack/5'));
check(!!ack, '静默未发 POST /api/ack/{watch_id}');

// —— 交互：筛选触发重新查询并带上参数 ——
calls.length = 0;
$('#f-below').checked = true;
$('#f-below').dispatchEvent(new w.Event('change'));
await new Promise(r => setTimeout(r, 200));
check(calls.some(c => c.url.includes('only_below=1')), '仅告警筛选未带 only_below 参数');

calls.length = 0;
$('#f-kind').value = 'token';
$('#f-kind').dispatchEvent(new w.Event('change'));
await new Promise(r => setTimeout(r, 200));
check(calls.some(c => c.url.includes('kind=token')), '类型筛选未带 kind 参数');

// 状态筛选（禁用令牌已在采集层排除，但用户仍可能被禁用，需要能按状态过滤）
calls.length = 0;
$('#f-status').value = '2';
$('#f-status').dispatchEvent(new w.Event('change'));
await new Promise(r => setTimeout(r, 200));
check(calls.some(c => c.url.includes('status=2')), '状态筛选未带 status 参数');

// 切回「全部」时不能发 status=（后端 Atoi 会得 0，虽不过滤但参数是噪音）
calls.length = 0;
$('#f-status').value = '';
$('#f-status').dispatchEvent(new w.Event('change'));
await new Promise(r => setTimeout(r, 200));
const allReq = calls.find(c => c.url.includes('/api/overview'));
check(allReq && !allReq.url.includes('status='), '状态选“全部”时不应带 status 参数，实际=' + (allReq && allReq.url));

// —— 交互：表头排序不得崩 ——
calls.length = 0;
const th = w.document.querySelector('th[data-k="balance"]');
th.dispatchEvent(new w.Event('click', { bubbles: true }));
await new Promise(r => setTimeout(r, 100));
check(!$('#tbody').innerHTML.includes('undefined'), '排序后出现 undefined');

// —— 交互：刷新按钮 ——
calls.length = 0;
$('#refreshBtn').dispatchEvent(new w.Event('click'));
await new Promise(r => setTimeout(r, 300));
check(calls.some(c => c.url.includes('/api/overview')), '刷新未重新拉取');

// —— 铁律 11/12 静态检查 ——
check(!/(?<!\.)\balert\s*\(/.test(appJS.replace(/OpsUI\.alert/g, '')), 'app.js 使用了原生 alert()');
check(!/window\.confirm|(?<![.\w])confirm\s*\(/.test(appJS.replace(/OpsUI\.confirm/g, '')), 'app.js 使用了原生 confirm()');
check(!/overlay\.onclick|cfgModal'\)\.onclick/.test(appJS), '模态绑定了遮罩关闭（违反铁律 12）');

console.log('=== 运行期 JS 错误 ===');
console.log(errors.length ? errors.join('\n') : '(无)');
console.log('=== 断言失败 ===');
console.log(fail.length ? fail.map(f => '✗ ' + f).join('\n') : '(全部通过)');
console.log(`\n结果: ${fail.length === 0 && errors.length === 0 ? '✓ PASS' : '✗ FAIL'} (${fail.length} 断言失败, ${errors.length} JS 错误)`);
process.exit(fail.length === 0 && errors.length === 0 ? 0 : 1);
