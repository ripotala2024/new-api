// /f/latmon/api 的响应结构（internal/feature/latmon/model.go、overview.go、handler.go）。

export type StationOption = { id: string; name: string }

export type StationsResponse = { items: StationOption[] | null }

export type Config = {
  threshold_ms: number
  ratio_pct: number
  window_sec: number
  poll_sec: number
  min_samples: number
  retention_days: number
  updated_at: number
  updated_by: string
}

export type Overview = {
  unhandled: number
  today_new: number
  hit_calls: number
  max_lat_ms: number
  users: number
}

export type EventStatus = 'unhandled' | 'handled' | 'ignored'

export type LatEvent = {
  id: number
  merge_key: string
  station_id: string
  channel_id: number
  channel_name: string
  model_name: string
  threshold_ms: number
  // ratio_pct、sample_hit、sample_total 是最近一次越线判定时的窗口快照。
  ratio_pct: number
  sample_total: number
  sample_hit: number
  max_latency_ms: number
  hit_count: number
  stream_hits: number
  nonstream_hits: number
  first_seen: number
  last_seen: number
  status: EventStatus | string
  resolution: string
  handled_by: string
  handled_at: number
  created_at: number
  token_count: number
  avg_latency_ms: number
}

export type EventsResponse = {
  items: LatEvent[] | null
  total: number
  page: number
  page_size: number
}

export type Sample = {
  id: number
  station_id: string
  src_log_id: number
  created_at: number
  ingested_at: number
  username: string
  token_id: number
  token_name: string
  model_name: string
  channel_id: number
  channel_name: string
  request_id: string
  latency_ms: number
  is_stream: boolean
  group: string
  event_id: number
}

export type SamplesResponse = {
  items: Sample[] | null
  total: number
  page: number
  page_size: number
  // scope=window 时为当前判定窗口秒数，其余范围为 0。
  window_sec: number
}
