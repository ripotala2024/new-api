// 报错监控（errmon）验收用的模拟数据。字段与 Go 侧 JSON 一致：
// internal/feature/errmon/model.go（Event、ErrorLog）、detail.go（EventUserStat、EventCall、EventChannelStat）、
// overview.go（Overview）、handler.go（分页包装 {items,total,page,page_size}）、upstream.CurrencyConfig，
// 以及 internal/feature/logaggr/types.go（TraceResult / TraceNode）。
export const now = Math.floor(Date.now() / 1000)

function event(fields) {
  return {
    id: 0,
    merge_key: '',
    station_id: 'biz1',
    status_code: 0,
    channel_id: 0,
    channel_name: '',
    model_name: '',
    username: '',
    token_name: '',
    first_content: '',
    first_seen: now - 600,
    last_seen: now - 60,
    log_count: 1,
    status: 'unhandled',
    resolution: '',
    handled_by: '',
    handled_at: 0,
    created_at: now - 600,
    first_request_id: '',
    first_upstream_request_id: '',
    user_count: 0,
    token_count: 0,
    ip_count: 0,
    call_count: 0,
    ...fields,
  }
}

const events = {
  101: event({
    id: 101,
    merge_key: 'biz1|12|claude-opus-4-8|502|upstream error: do request failed',
    status_code: 502,
    channel_id: 12,
    channel_name: 'claude-pool',
    model_name: 'claude-opus-4-8',
    username: 'alice',
    token_name: 'prod-key',
    first_content: 'upstream error: do request failed (request id: req-aaa-111)',
    first_seen: now - 3725,
    last_seen: now - 65,
    log_count: 37,
    created_at: now - 3725,
    first_request_id: 'req-aaa-111',
    first_upstream_request_id: 'up-bbb-222',
    user_count: 3,
    token_count: 4,
    ip_count: 2,
    call_count: 9,
  }),
  102: event({
    id: 102,
    merge_key: 'biz2|0||0|',
    station_id: 'biz2',
    first_seen: now - 90000,
    last_seen: now - 86400,
    log_count: 4,
    status: 'handled',
    resolution: '已切换备用渠道',
    handled_at: now - 80000,
    created_at: now - 90000,
    user_count: 1,
    token_count: 1,
    ip_count: 1,
    call_count: 1,
  }),
  103: event({
    id: 103,
    merge_key: 'biz1|15|gpt-5|400|field messages is required',
    status_code: 400,
    channel_id: 15,
    channel_name: 'gpt-pool',
    model_name: 'gpt-5',
    username: 'carol',
    first_content: 'field messages is required',
    first_seen: now - 7200,
    last_seen: now - 7000,
    log_count: 2,
    status: 'ignored',
    resolution: '调用方参数错误',
    handled_at: now - 5000,
    created_at: now - 7200,
    user_count: 1,
    token_count: 1,
    ip_count: 1,
    call_count: 2,
  }),
  121: event({ id: 121, channel_id: 21, channel_name: 'page2-pool', status_code: 503, model_name: 'gpt-5', call_count: 1, user_count: 1 }),
  141: event({ id: 141, channel_id: 41, channel_name: 'page3-pool', status_code: 504, model_name: 'gpt-5', call_count: 1, user_count: 1 }),
}

function errorLog(fields) {
  return {
    id: 0,
    station_id: 'biz1',
    src_log_id: 0,
    created_at: now - 3725,
    ingested_at: now - 3700,
    username: '',
    token_id: 0,
    token_name: '',
    ip: '',
    model_name: '',
    channel_id: 0,
    channel_name: '',
    request_id: '',
    upstream_request_id: '',
    status_code: 0,
    content: '',
    other: '',
    event_id: 101,
    type: 0,
    quota: 0,
    prompt_tokens: 0,
    completion_tokens: 0,
    use_time: 0,
    is_stream: false,
    group: '',
    ...fields,
  }
}

const log9001 = errorLog({
  id: 501,
  src_log_id: 9001,
  username: 'alice',
  token_id: 31,
  token_name: 'prod-key',
  ip: '10.0.0.8',
  model_name: 'claude-opus-4-8',
  channel_id: 12,
  channel_name: 'claude-pool',
  request_id: 'req-aaa-111',
  upstream_request_id: 'up-bbb-222',
  status_code: 502,
  content: '{"error":{"message":"upstream error: do request failed","type":"upstream_error"}}',
  other: JSON.stringify({
    status_code: 502,
    error_code: 'bad_gateway',
    frt: 1500,
    model_ratio: 2.5,
    completion_ratio: 5,
    group_ratio: 1,
    cache_tokens: 120,
    admin_info: { use_channel: [12, 15] },
  }),
  type: 5,
  quota: 12345,
  prompt_tokens: 100,
  completion_tokens: 20,
  use_time: 7,
  is_stream: true,
  group: 'vip',
})

const log9002 = errorLog({ id: 502, src_log_id: 9002, created_at: now - 3000, username: 'bob', request_id: 'req-aaa-112', status_code: 502, type: 5 })

// 只能按需拉取的存量日志：采集时没有计费与类型列，均为零值。
const log9050 = errorLog({
  id: 550,
  src_log_id: 9050,
  created_at: now - 1800,
  username: 'bob',
  ip: '',
  model_name: 'claude-opus-4-8',
  channel_id: 12,
  channel_name: 'claude-pool',
  request_id: 'req-ccc-333',
  status_code: 502,
  content: 'upstream error: do request failed',
})

function call(index, fields = {}) {
  return {
    request_id: `req-gen-${String(index).padStart(2, '0')}`,
    upstream_request_id: '',
    station_id: 'biz1',
    src_log_id: 9100 + index,
    username: 'dave',
    token_name: 'dev-key',
    ip: '10.0.0.9',
    model_name: 'claude-opus-4-8',
    channel_name: 'claude-pool',
    status_code: 502,
    content: 'upstream error: do request failed',
    attempts: 1,
    first_seen: now - 4000 - index * 10,
    last_seen: now - 4000 - index * 10,
    ...fields,
  }
}

const callsPage1 = [
  call(0, {
    request_id: 'req-aaa-111',
    upstream_request_id: 'up-bbb-222',
    src_log_id: 9001,
    username: 'alice',
    token_name: 'prod-key',
    ip: '10.0.0.8',
    attempts: 3,
    first_seen: now - 3725,
    last_seen: now - 3700,
  }),
  call(1, { request_id: 'req-ccc-333', src_log_id: 9050, username: 'bob', token_name: '', ip: '', first_seen: now - 1800 }),
  call(2, { request_id: '', src_log_id: 0, username: '', token_name: '', ip: '', status_code: 0, content: '' }),
  ...Array.from({ length: 17 }, (_, index) => call(index + 3)),
]
const callsPage2 = Array.from({ length: 5 }, (_, index) => call(index + 40, { request_id: `req-p2-${index}` }))

function traceNode(fields) {
  return {
    id: 0,
    type: 5,
    type_name: '错误',
    created_at: now - 3725,
    channel_id: 0,
    channel_name: '',
    username: 'alice',
    token_name: 'prod-key',
    token_id: 31,
    model_name: 'claude-opus-4-8',
    quota: 0,
    prompt_tokens: 0,
    completion_tokens: 0,
    use_time: 0,
    is_stream: false,
    group: 'vip',
    ip: '10.0.0.8',
    request_id: '',
    upstream_request_id: '',
    content: '',
    other: '',
    station_id: 'biz1',
    station_name: '业务站 A',
    source: 'local',
    kind: 'local',
    depth: 0,
    is_current: false,
    ...fields,
  }
}

const traces = {
  9001: {
    nodes: [
      traceNode({
        id: 9001,
        channel_id: 12,
        channel_name: 'claude-pool',
        use_time: 7,
        request_id: 'req-aaa-111',
        upstream_request_id: 'up-bbb-222',
        content: 'upstream error: do request failed',
        is_current: true,
      }),
      traceNode({
        id: 70001,
        created_at: now - 3724,
        channel_id: 201,
        channel_name: 'up-ch-1',
        use_time: 3,
        request_id: 'up-bbb-222',
        upstream_request_id: 'up-x-1',
        content: 'rate limited by provider',
        parsed_other: { status_code: 429, error_code: 'rate_limit', error_type: 'upstream_error', admin_info: { use_channel: [201, 202] } },
        station_id: 'main1',
        station_name: '中国主站',
        source: 'main',
        kind: 'main',
        depth: 1,
      }),
      traceNode({
        id: 70002,
        type: 2,
        type_name: '消费',
        created_at: now - 3723,
        channel_id: 202,
        channel_name: 'up-ch-2',
        use_time: 2,
        request_id: 'up-bbb-222',
        upstream_request_id: 'up-x-2',
        station_id: 'main1',
        station_name: '中国主站',
        source: 'main',
        kind: 'main',
        depth: 1,
      }),
    ],
    errors: [{ station_id: 'main2', station_name: '海外主站', source: 'main', message: 'timeout' }],
  },
  9050: {
    nodes: [
      traceNode({ id: 9050, created_at: now - 1800, channel_id: 12, channel_name: 'claude-pool', request_id: 'req-ccc-333', is_current: true, username: 'bob' }),
      traceNode({ id: 0, kind: 'missing', source: '', depth: 1, station_id: '', station_name: '', note: '上游日志未获取：主站未标记' }),
    ],
  },
}

function paged(items, total, page, pageSize) {
  return { items, total, page, page_size: pageSize }
}

export const errmon = {
  stations: { stations: [{ id: 'biz1', name: '业务站 A' }, { id: 'biz2', name: '' }] },
  overview(station) {
    if (station === 'biz1') return { unhandled: 3, today_new: 1, aff_calls: 9, aff_users: 3, aff_tokens: 4 }
    return { unhandled: 5, today_new: 2, aff_calls: 17, aff_users: 4, aff_tokens: 6 }
  },
  currency: { quota_per_unit: 500000, quota_display_type: 'CNY', usd_exchange_rate: 7, custom_currency_symbol: '', custom_currency_exchange_rate: 0 },
  // 列表：第 1 页三条（未处理 / 已处理 / 不需要处理），共 45 条三页；状态码 999 无结果；请求 ID 反查命中 101。
  events(params) {
    const page = Number(params.p || 1)
    const size = Number(params.page_size || 20)
    if (params.status_code === '999') return paged([], 0, page, size)
    if (params.request_id) return paged(params.request_id === 'req-aaa-111' ? [events[101]] : [], params.request_id === 'req-aaa-111' ? 1 : 0, page, size)
    if (page === 2) return paged([events[121]], 45, page, size)
    if (page === 3) return paged([events[141]], 45, page, size)
    return paged([events[101], events[102], events[103]], 45, page, size)
  },
  event(id) {
    return events[id]
  },
  log(eventId, srcLogID) {
    return [log9001, log9002, log9050].find((item) => item.src_log_id === srcLogID && eventId === 101)
  },
  // /events/{id}/logs|users|calls|channels
  sub(eventId, kind, params) {
    const page = Number(params.p || 1)
    const size = Number(params.page_size || 20)
    if (eventId !== 101) {
      if (kind === 'logs' || kind === 'calls') return paged([], 0, page, size)
      return { items: [] }
    }
    if (kind === 'logs') return paged([log9001, log9002], 37, page, size)
    if (kind === 'users') {
      return {
        items: [
          { username: 'alice', token_names: 'prod-key,backup-key', log_count: 20, call_count: 5, first_seen: now - 3725, last_seen: now - 65 },
          { username: 'bob', token_names: '', log_count: 10, call_count: 3, first_seen: now - 3000, last_seen: now - 300 },
          { username: '', token_names: 'anon-key', log_count: 7, call_count: 1, first_seen: now - 2000, last_seen: now - 1000 },
        ],
      }
    }
    if (kind === 'calls') {
      const term = params.request_id || ''
      if (term) {
        const hits = [...callsPage1, ...callsPage2].filter((item) => item.request_id.includes(term) || item.upstream_request_id.includes(term))
        return paged(hits.slice((page - 1) * size, page * size), hits.length, page, size)
      }
      return paged(page === 2 ? callsPage2 : callsPage1, 25, page, size)
    }
    return {
      items: [
        { channel_id: 12, channel_name: 'claude-pool', model_name: 'claude-opus-4-8', status_code: 502, log_count: 37, call_count: 9, user_count: 3, first_seen: now - 3725, last_seen: now - 65 },
      ],
    }
  },
  trace(params) {
    if (!params.request_id && !params.upstream_request_id) return { nodes: [] }
    return traces[Number(params.id)] ?? { nodes: [] }
  },
}
