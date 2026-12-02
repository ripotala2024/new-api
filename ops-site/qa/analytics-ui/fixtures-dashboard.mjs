// 渠道健康页（T-05）的模拟数据，字段与 Go 处理函数的 JSON 结构一致：
// - /api/stations：internal/shell/server/server.go stationsHandler → {stations:[{id,name}]}
// - /f/dashboard/api/{users,kpi,rank,series}：internal/feature/dashboard/query.go
//   UserOption、KPIResult（KPIValues 内嵌展开 + success_rate/prev/delta）、RankRow、SeriesPoint
// - /f/datasource/api/upstream/targets：internal/feature/datasource/upstream_handler.go upstreamTargetView
// - /f/userbalance/api/watches：internal/feature/userbalance/types.go watchView（内嵌 Watch）
const now = Math.floor(Date.now() / 1000)
const QUOTA_PER_UNIT = 500000

export const stations = {
  stations: [
    { id: 'main1', name: '中国主站' },
    { id: 'biz1', name: '业务站 A' },
  ],
}

export function users({ station, range }) {
  if (station === 'biz1') return { users: [{ user_id: 21, username: 'erin', quota_usd: 1.5 }] }
  const list = [
    { user_id: 11, username: 'alice', quota_usd: 50.5 },
    { user_id: 12, username: '', quota_usd: 3 },
  ]
  if (range === '7d') list.push({ user_id: 13, username: 'dave', quota_usd: 0.5 })
  return { users: list }
}

function kpiValues(calls, tokens, quota, errors) {
  return { calls, quota, quota_usd: quota / QUOTA_PER_UNIT, tokens, errors }
}

function kpiResult(current, prev, delta) {
  const total = current.calls + current.errors
  return { ...current, success_rate: total > 0 ? current.calls / total : 0, prev, delta }
}

// 键为 station|range|user_id；biz1 一律没有样本（验证成功率与失败率都显示「—」）。
export function kpi({ station, range, user_id: userID }) {
  if (station === 'biz1') {
    const zero = kpiValues(0, 0, 0, 0)
    return kpiResult(zero, zero, { calls: 0, quota: 0, tokens: 0, errors: 0 })
  }
  if (range === '7d' && userID === '11') {
    return kpiResult(kpiValues(4321, 654321, 2500000, 7), kpiValues(4000, 600000, 2500000, 7), { calls: 8.03, quota: 0, tokens: 9.05, errors: 0 })
  }
  if (range === '7d') {
    return kpiResult(kpiValues(86420, 2000000000, 1000000000, 0), kpiValues(86420, 1000000000, 1000000000, 12), { calls: 0, quota: 0, tokens: 100, errors: -100 })
  }
  return kpiResult(kpiValues(12345, 9876543, 61728395, 55), kpiValues(11000, 10451899, 61722222, 46), { calls: 12.34, quota: 0.01, tokens: -5.5, errors: 20 })
}

function rankRow(dimID, dimName, calls, quota, tokens, errors) {
  return { dim_id: dimID, dim_name: dimName, calls, quota, quota_usd: quota / QUOTA_PER_UNIT, tokens, errors }
}

// 服务端按 calls 降序返回；前端按所选指标重排后取前 15。
const channelRows = [
  rankRow('3', 'openai-主线', 9000, 2000000, 5000000, 10),
  rankRow('7', 'claude-备线', 3000, 50000000, 2500000, 0),
  rankRow('12', '', 200, 500000, 1500, 40),
  rankRow('15', 'gemini-渠道-超长名称-用于验证名称过长时按省略号截断显示的效果', 100, 0, 999, 0),
  ...Array.from({ length: 14 }, (_, i) => rankRow(String(100 + i), `备用渠道-${i + 1}`, 90 - i, 1000 * (14 - i), 10 * (14 - i), 0)),
]

const rowsByDim = {
  channel: channelRows,
  user: [rankRow('11', 'alice', 500, 9000000, 120000, 2), rankRow('12', '', 80, 100000, 900, 0)],
  token: [rankRow('501', 'prod-key', 700, 3000000, 88000, 1)],
  model: [rankRow('gpt-4o', 'gpt-4o', 1200, 7000000, 420000, 3), rankRow('claude-sonnet', 'claude-sonnet', 300, 9000000, 210000, 0)],
}

export function rank({ station, dim }) {
  const known = Object.hasOwn(rowsByDim, dim) ? dim : 'channel'
  return { dim: known, rows: station === 'biz1' ? [] : rowsByDim[known] }
}

// ts = UTC 日序号 × 86400，只含有数据的天。近7天返回 8 个连续的点（首尾为不完整的 UTC 日），
// 今日只有 1 个点，近30天故意缺 11/24、11/25、11/26 三天（验证前端补 0）。
export const seriesBaseDay = Math.floor(Date.UTC(2026, 10, 22) / 86400000)

const seriesDays = { today: [7], '7d': [0, 1, 2, 3, 4, 5, 6, 7], '30d': [0, 1, 5, 6] }

export function series({ station, range }) {
  if (station === 'biz1') return { points: [] }
  const days = seriesDays[range] ?? seriesDays.today
  return {
    points: days.map((offset) => {
      const quota = 1000000 * (offset + 1)
      return { ts: (seriesBaseDay + offset) * 86400, calls: 1000 + offset * 250, quota, quota_usd: quota / QUOTA_PER_UNIT, errors: offset % 3 === 0 ? 0 : offset * 4 }
    }),
  }
}

function target(id, name, balance, threshold, state, enabled = true) {
  return {
    id,
    name,
    base_url_masked: 'https://***.com',
    sk_masked: 'sk-****',
    threshold,
    enabled,
    balance,
    state,
    today_consumed: 1.25,
    last7_consumed: 8.5,
    month_consumed: 30,
    total_consumed: 120,
    last_checked: balance === null ? 0 : now - 300,
    user_id: 0,
    contact_type: '',
    contact: '',
    invoice_type: '',
    star_marked: false,
    site_type: 'newapi',
    rpa_currency: '',
    rpa_adapter: '',
    alias: '',
  }
}

// 8 个低于阈值（列表只显示前 6 个）+ 1 个从未采集成功（部分不可用）+ 1 个正常。
export const targets = {
  targets: [
    target(1, 'OneBool', 156.29697139, 200, 'below'),
    target(2, '', 3.5, 10, 'below'),
    ...Array.from({ length: 6 }, (_, i) => target(10 + i, `备用站-${i + 1}`, i, 50, 'below', i !== 5)),
    target(30, 'Never', null, 50, 'unknown'),
    target(31, 'Healthy', 900, 100, 'ok'),
  ],
}

function watch(id, station, kind, name, fields) {
  return {
    id,
    station_id: station,
    kind,
    object_id: id * 10,
    object_name: name,
    owner: '',
    threshold: 0,
    expiry_days: 0,
    enabled: true,
    created_at: now - 86400,
    state: 'ok',
    expiry_state: '',
    balance: 0,
    balance_display: '',
    threshold_display: '',
    currency_symbol: '$',
    last_checked_at: now - 120,
    alert_sent_count: 0,
    alert_acked: false,
    ...fields,
  }
}

export function watches({ station }) {
  if (station === 'biz1') {
    return { watches: [watch(40, 'biz1', 'user', 'erin', { balance: 9000000, balance_display: '$18.00' })] }
  }
  return {
    watches: [
      watch(7, 'main1', 'user', 'alice', { state: 'below', balance: 1000000, balance_display: '$2.00', alert_sent_count: 1 }),
      watch(8, 'main1', 'token', 'prod-key', { state: 'below', balance: 500000, balance_display: '$1.00', threshold: 2500000, threshold_display: '$5.00' }),
      watch(9, 'main1', 'user', 'bob', { state: 'below', enabled: false, balance: 100, balance_display: '$0.00' }),
      watch(10, 'main1', 'user', 'carol', { state: 'ok', balance: 90000000, balance_display: '$180.00' }),
      watch(11, 'main1', 'token', 'new-key', { state: '', last_checked_at: 0 }),
    ],
  }
}
