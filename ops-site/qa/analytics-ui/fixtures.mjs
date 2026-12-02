// 模拟数据与请求拦截工具：页面接口用 page.route 返回固定数据，写请求只记录不落库。
export function json(route, body, status = 200) {
  return route.fulfill({ status, contentType: 'application/json; charset=utf-8', body: JSON.stringify(body) })
}

export function text(route, body, status) {
  return route.fulfill({ status, contentType: 'text/plain; charset=utf-8', body })
}

// 把 /api/nav 中指定功能的权限级别改成 level（用于只读账号场景）。
export async function overrideNavLevel(page, ids, level) {
  await page.route('**/api/nav', async (route) => {
    const response = await route.fetch()
    const groups = await response.json()
    for (const group of groups) {
      for (const item of group.items) if (ids.includes(item.id)) item.level = level
    }
    await json(route, groups)
  })
}

export function delay(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

const now = Math.floor(Date.now() / 1000)

export const userbalance = {
  stations: {
    stations: [
      { station_id: 'main1', station_name: '中国主站', user_threshold: 5000000, token_threshold: 2500000, user_threshold_disp: 10, token_threshold_disp: 5, currency_symbol: '$', display_type: 'USD', expiry_days: 3, updated_at: now },
      { station_id: 'biz1', station_name: '业务站 A', user_threshold: 0, token_threshold: 0, user_threshold_disp: 0, token_threshold_disp: 0, currency_symbol: '', display_type: 'TOKENS', expiry_days: 0, updated_at: now },
    ],
  },
  overview(kind = 'user') {
    const users = [
      { station_id: 'main1', station_name: '中国主站', kind: 'user', object_id: 11, name: 'alice（Alice Chen）', group: 'vip', status: 1, status_name: '启用', quota: 1000000, used_quota: 9000000, unlimited: false, expired_time: 0, watched: true, watch_id: 7, override_threshold: 0, effective_threshold: 5000000, state: 'below', expiry_state: 'ok', balance_display: '$2.00', used_display: '$18.00', threshold_display: '$10.00', currency_symbol: '$', override_threshold_input: 0, alert_sent_count: 2, alert_acked: false },
      { station_id: 'main1', station_name: '中国主站', kind: 'user', object_id: 12, name: 'bob', group: 'default', status: 1, status_name: '启用', quota: 90000000, used_quota: 100, unlimited: false, expired_time: 0, watched: false, effective_threshold: 5000000, state: 'ok', expiry_state: 'ok', balance_display: '$180.00', used_display: '$0.00', threshold_display: '$10.00', currency_symbol: '$' },
      { station_id: 'biz1', station_name: '业务站 A', kind: 'user', object_id: 3, name: 'carol', group: '', status: 2, status_name: '禁用', quota: 300, used_quota: 0, unlimited: false, expired_time: 0, watched: false, effective_threshold: 0, state: 'ok', expiry_state: 'ok', balance_display: '300', used_display: '0', threshold_display: '', currency_symbol: '' },
    ]
    const tokens = [
      { station_id: 'main1', station_name: '中国主站', kind: 'token', object_id: 501, name: 'prod-key', owner: 'alice', group: 'vip', status: 1, status_name: '启用', quota: 4000000, used_quota: 1000000, unlimited: false, expired_time: now + 86400 * 2 + 3600, watched: true, watch_id: 8, override_threshold: 1000000, override_expiry_days: 5, effective_threshold: 1000000, state: 'ok', expiry_state: 'soon', balance_display: '$8.00', used_display: '$2.00', threshold_display: '$2.00', currency_symbol: '$', override_threshold_input: 2, alert_sent_count: 1, alert_acked: true },
      { station_id: 'main1', station_name: '中国主站', kind: 'token', object_id: 502, name: 'old-key', owner: 'bob', group: 'default', status: 1, status_name: '启用', quota: 0, used_quota: 0, unlimited: true, expired_time: now - 3600, watched: false, effective_threshold: 2500000, state: 'ok', expiry_state: 'expired', balance_display: '$0.00', used_display: '$0.00', threshold_display: '$5.00', currency_symbol: '$' },
    ]
    const items = kind === 'token' ? tokens : kind === 'user' ? users : [...users, ...tokens]
    return {
      items,
      total: items.length,
      stations: [
        { station_id: 'main1', station_name: '中国主站', user_count: 2, token_count: 2, below_count: 1, expiring_count: 2, currency_symbol: '$', display_type: 'USD', truncated: false },
      ],
      errors: [{ station_id: 'biz1', station_name: '业务站 A', error: '拉取用户失败: timeout' }],
    }
  },
}
