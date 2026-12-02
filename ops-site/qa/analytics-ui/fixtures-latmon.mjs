// 延迟预警（latmon）模拟数据。字段取自 internal/feature/latmon 的 JSON 结构：
// Config / Event / Sample（model.go）、Overview（overview.go）、各接口的外层包装（handler.go）。
// 列表与样本按接口的查询参数在内存里筛选、排序、分页，口径同 query.go。
const now = Math.floor(Date.now() / 1000)

function makeEvent(fields) {
  const event = {
    id: 0,
    merge_key: '',
    station_id: 'main1',
    channel_id: 0,
    channel_name: '',
    model_name: '',
    threshold_ms: 30000,
    ratio_pct: 0,
    sample_total: 0,
    sample_hit: 0,
    max_latency_ms: 0,
    hit_count: 0,
    stream_hits: 0,
    nonstream_hits: 0,
    first_seen: now - 3600,
    last_seen: now - 600,
    status: 'unhandled',
    resolution: '',
    handled_by: '',
    handled_at: 0,
    created_at: now - 3600,
    token_count: 0,
    avg_latency_ms: 0,
    ...fields,
  }
  event.merge_key = `${event.station_id}|${event.channel_id}|${event.model_name}`
  return event
}

const pool = [
  makeEvent({ id: 12, channel_id: 7, channel_name: 'ch-openai-7', model_name: 'gpt-4o', ratio_pct: 62, sample_total: 100, sample_hit: 62, max_latency_ms: 125000, avg_latency_ms: 48000, hit_count: 40, stream_hits: 30, nonstream_hits: 10, token_count: 5, last_seen: now - 120 }),
  makeEvent({ id: 11, channel_id: 9, channel_name: 'claude-relay', model_name: 'claude-sonnet-4', ratio_pct: 35, sample_total: 20, sample_hit: 7, max_latency_ms: 45000, avg_latency_ms: 38000, hit_count: 17, stream_hits: 17, nonstream_hits: 0, token_count: 3, last_seen: now - 300 }),
  makeEvent({ id: 8, station_id: 'main2', channel_id: 3, channel_name: '', model_name: 'deepseek-chat', ratio_pct: 25, sample_total: 20, sample_hit: 5, max_latency_ms: 950, avg_latency_ms: 0, hit_count: 5, stream_hits: 0, nonstream_hits: 5, token_count: 1, last_seen: now - 7200, status: 'handled', resolution: '已切换备用渠道', handled_at: now - 3600 }),
  makeEvent({ id: 5, channel_id: 4, channel_name: 'bench', model_name: 'gpt-4o-mini', ratio_pct: 21, sample_total: 10, sample_hit: 3, max_latency_ms: 31000, avg_latency_ms: 30500, hit_count: 0, stream_hits: 0, nonstream_hits: 0, token_count: 0, last_seen: now - 86400, status: 'ignored', resolution: '压测流量，不需要处理', handled_at: now - 80000 }),
]
// 再补 41 条已处置的历史事件，「全部」共 45 条 = 3 页，用于翻页。
for (let i = 0; i < 41; i += 1) {
  pool.push(
    makeEvent({ id: 100 + i, channel_id: 20 + i, channel_name: `ch-${20 + i}`, model_name: 'gpt-3.5-turbo', ratio_pct: 22, sample_total: 10, sample_hit: 3, max_latency_ms: 32000, avg_latency_ms: 31000, hit_count: 3, stream_hits: 3, token_count: 1, last_seen: now - 90000 - i * 60, status: i % 2 ? 'ignored' : 'handled', resolution: '历史事件' }),
  )
}
// 服务端固定 last_seen DESC, id DESC。
pool.sort((a, b) => b.last_seen - a.last_seen || b.id - a.id)

function makeSample(eventId, index) {
  const blank = index % 3 === 2
  return {
    id: eventId * 1000 + index,
    station_id: 'main1',
    src_log_id: 90000 + index,
    created_at: now - 30 - index * 45,
    ingested_at: now - 20 - index * 45,
    username: blank ? '' : index % 2 ? 'bob' : 'alice',
    token_id: 500 + (index % 4),
    token_name: blank ? '' : `key-${index % 4}`,
    model_name: 'gpt-4o',
    channel_id: 7,
    channel_name: 'ch-openai-7',
    request_id: blank ? '' : `req-${eventId}-${String(index).padStart(4, '0')}`,
    latency_ms: 125000 - index * 2000,
    is_stream: index % 4 !== 3,
    group: 'default',
    event_id: eventId,
  }
}

// 每个事件在两个范围内的样本总数；未列出的事件（含不存在的 id）没有样本。
const sampleTotals = { 12: { window: 3, all: 37 } }

function pageOf(params) {
  const page = Math.max(1, Number(params.get('page') || 1))
  const size = Number(params.get('page_size') || 20)
  return { page, size: size >= 1 && size <= 100 ? size : 20 }
}

export const latmon = {
  stations: { items: [{ id: 'main1', name: '中国主站' }, { id: 'main2', name: '海外主站' }] },
  config: { threshold_ms: 30000, ratio_pct: 20, window_sec: 300, poll_sec: 60, min_samples: 5, updated_at: now - 86400, updated_by: '' },
  overview: { unhandled: 2, today_new: 3, hit_calls: 57, max_lat_ms: 125000, users: 9 },
  eventById: (id) => pool.find((event) => event.id === id),
  events(params) {
    const status = params.get('status') || ''
    const station = params.get('station') || ''
    const channel = Number(params.get('channel_id') || 0)
    const model = params.get('model') || ''
    const minLatency = Number(params.get('min_latency_ms') || 0)
    const start = Number(params.get('start') || 0)
    const end = Number(params.get('end') || 0)
    const matched = pool.filter(
      (event) =>
        (!status || event.status === status) &&
        (!station || event.station_id === station) &&
        (channel <= 0 || event.channel_id === channel) &&
        (!model || event.model_name.includes(model)) &&
        (minLatency <= 0 || event.max_latency_ms >= minLatency) &&
        (start <= 0 || event.last_seen >= start) &&
        (end <= 0 || event.last_seen <= end),
    )
    const { page, size } = pageOf(params)
    return { items: matched.slice((page - 1) * size, page * size), total: matched.length, page, page_size: size }
  },
  samples(eventId, params, windowSec) {
    const scope = params.get('scope') === 'window' ? 'window' : 'all'
    const total = sampleTotals[eventId]?.[scope] ?? 0
    const { page, size } = pageOf(params)
    const items = []
    for (let index = (page - 1) * size; index < Math.min(total, page * size); index += 1) items.push(makeSample(eventId, index))
    return { items, total, page, page_size: size, window_sec: scope === 'window' ? windowSec : 0 }
  },
}
