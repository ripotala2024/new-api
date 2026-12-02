// 渠道余额监控（T-06）的模拟数据。字段与 internal/feature/datasource/upstream_handler.go 一致：
// - 列表行 upstreamTargetView：无告警时省略 alerts（omitempty）；
// - 趋势 buildTrendResp：日表行沿用 Go 结构体的大写字段名，没有日表时 daily 为 null，history 为 []；
// - 测余额 TestConn：始终 HTTP 200，失败为 ok=false + error。
// 金额全部是美元数（new-api 站点为 quota/500000）。
const DAY = 86400

function nowSec() {
  return Math.floor(Date.now() / 1000)
}

function pad(value) {
  return String(value).padStart(2, '0')
}

function dateOf(seconds) {
  const date = new Date(seconds * 1000)
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`
}

function target(fields) {
  return {
    id: 0,
    name: '',
    base_url_masked: 'https://***.com',
    sk_masked: 'sk-a****wxyz',
    threshold: 0,
    enabled: true,
    balance: null,
    state: 'unknown',
    today_consumed: 0,
    last7_consumed: 0,
    month_consumed: 0,
    total_consumed: 0,
    last_checked: 0,
    user_id: 1,
    contact_type: '',
    contact: '',
    invoice_type: '',
    star_marked: false,
    site_type: 'new-api',
    rpa_currency: '',
    rpa_adapter: '',
    ...fields,
  }
}

// GET /upstream/targets?view=monitor：后端按 id 升序返回启用站点。
// 「最近检查」从响应时刻 at（Unix 秒）倒推，页面上的相对时间因此稳定。
export function targets(at = nowSec()) {
  return [
    target({
      id: 101,
      name: '重点渠道 A',
      star_marked: true,
      threshold: 50,
      balance: 12.5,
      state: 'below',
      today_consumed: 2.4,
      last7_consumed: 26.3,
      month_consumed: 88.8,
      total_consumed: 1520.75,
      last_checked: at - 125,
      contact_type: '微信',
      contact: 'wx_ops',
      invoice_type: '在线',
      alerts: [{ type: 'balance', sent_count: 2, acked: false, last_at: at - 600 }],
    }),
    target({
      id: 102,
      name: '渠道 B',
      base_url_masked: 'https://***.ai:8443',
      threshold: 100,
      balance: 820.4,
      state: 'ok',
      today_consumed: 15.25,
      last7_consumed: 96.5,
      month_consumed: 301,
      total_consumed: 4210.6,
      last_checked: at - 3 * 3600 - 5,
      alerts: [{ type: 'balance', sent_count: 1, acked: true, last_at: at - 7200 }],
    }),
    // 阈值 0（未配置）且余额为负：后端 StateOf 恒为 ok，余额红显。
    target({
      id: 103,
      name: '渠道 C',
      base_url_masked: 'https://***.net',
      site_type: 'sub2api',
      threshold: 0,
      balance: -12.34,
      state: 'ok',
      last_checked: at - 2 * DAY - 10,
    }),
    // 从未采集成功的 RPA 站点（RPA 站点的 sk_masked 是适配器名）。
    target({
      id: 104,
      name: 'RPA 渠道 D',
      site_type: 'rpa',
      sk_masked: 'kimi-console',
      rpa_adapter: 'kimi-console',
      rpa_currency: 'CNY',
      threshold: 200,
      alerts: [{ type: 'query_failed', sent_count: 1, acked: false, last_at: at - 300 }],
    }),
    // RPA 页面抓到了消耗：展开面板不应再说「消耗数据为空」。
    target({
      id: 105,
      name: 'RPA 渠道 E',
      site_type: 'rpa',
      sk_masked: 'tinsura',
      rpa_adapter: 'tinsura',
      rpa_currency: 'USD',
      threshold: 100,
      balance: 300,
      state: 'ok',
      today_consumed: 5.5,
      last7_consumed: 30,
      month_consumed: 80,
      total_consumed: 400,
      last_checked: at - 20,
    }),
  ]
}

// 默认排序（重点渠道置顶，其余按当前余额降序；无余额按 -1）。
export const defaultOrder = ['重点渠道 A', '渠道 B', 'RPA 渠道 E', 'RPA 渠道 D', '渠道 C']

// 渠道 A：8 个自然日的日表（后端从当前日期往前 7 天取，第 10 节第 9 条）+ 每 6 小时一个余额采样。
function trendA(at) {
  const consumed = [3, 4, 0, 5.5, 2.5, 6.5, 4.5, 2]
  let balance = 41
  const daily = consumed.map((value, index) => {
    const recharged = index === 3 ? 10 : 0
    const open = balance
    balance = open - value + recharged
    return {
      Date: dateOf(at - (7 - index) * DAY),
      OpenBalance: open,
      CloseBalance: balance,
      Consumed: value,
      Recharged: recharged,
      MinBalance: Math.min(open, balance),
    }
  })
  const history = Array.from({ length: 28 }, (_, index) => ({
    ts: at - 125 - (27 - index) * 6 * 3600,
    balance: Number((41 - (28.5 * index) / 27 + (index % 4 === 1 ? 1.2 : 0)).toFixed(2)),
  }))
  history[history.length - 1].balance = 12.5
  const avg = consumed.reduce((sum, value) => sum + value, 0) / consumed.length
  return { name: '重点渠道 A', current_balance: 12.5, today_consumed: 2, avg_daily: avg, days_left: 12.5 / avg, daily, history }
}

// 均耗 28/8=3.5，可用天数 12.5/3.5=3.57 → 3 天（<7 天红色）。
export const trendAExpect = { avgText: '$3.50', days: '3' }

const emptyTrend = (name, balance) => ({ name, current_balance: balance, today_consumed: 0, avg_daily: 0, days_left: null, daily: null, history: [] })

// GET /upstream/targets/{id}/trend
export function trend(id, at = nowSec()) {
  switch (id) {
    case 101:
      return trendA(at)
    case 103:
      return {
        name: '渠道 C',
        current_balance: -12.34,
        today_consumed: 0,
        avg_daily: 0,
        days_left: null,
        daily: [{ Date: dateOf(at), OpenBalance: -12.34, CloseBalance: -12.34, Consumed: 0, Recharged: 0, MinBalance: -12.34 }],
        history: [
          { ts: at - 3 * DAY, balance: 3.2 },
          { ts: at - 2 * DAY, balance: -12.34 },
        ],
      }
    case 104:
      return emptyTrend('RPA 渠道 D', 0)
    case 105:
      return {
        ...emptyTrend('RPA 渠道 E', 300),
        history: Array.from({ length: 10 }, (_, index) => ({ ts: at - 20 - (9 - index) * 12 * 3600, balance: 350 - index * 5.5 })),
      }
    default:
      return emptyTrend('渠道 B', 820.4)
  }
}

// POST /upstream/test-connection（测余额，不写库）。
export function testConnection(id) {
  const base = { base_url: 'https://upstream.example', used_saved_url: true }
  switch (id) {
    case 101:
      return { ...base, ok: true, balance: 11.8 }
    case 102:
      return { ...base, ok: true, balance: 815 }
    case 103:
      return { ...base, ok: false, error: 'upstream status 401: invalid token' }
    case 104:
      return { ...base, ok: false, error: 'rpa: cdp endpoint unreachable' }
    default:
      return { ...base, ok: true, balance: 299.5 }
  }
}
