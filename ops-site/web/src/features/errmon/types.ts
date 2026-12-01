// /f/errmon/api 与页面引用的 /f/logaggr/api/trace 的响应结构
// （internal/feature/errmon/model.go、detail.go、overview.go、handler.go；logaggr/types.go）。

export type EventStatus = 'unhandled' | 'handled' | 'ignored'

export type Station = { id: string; name: string }

export type Overview = {
  unhandled: number
  today_new: number
  aff_calls: number
  aff_users: number
  aff_tokens: number
}

export type Paged<T> = {
  items: T[] | null
  total: number
  page: number
  page_size: number
}

export type ErrEvent = {
  id: number
  merge_key: string
  station_id: string
  status_code: number
  channel_id: number
  channel_name: string
  model_name: string
  username: string
  token_name: string
  first_content: string
  first_seen: number
  last_seen: number
  log_count: number
  status: EventStatus | string
  resolution: string
  handled_by: string
  handled_at: number
  created_at: number
  first_request_id: string
  first_upstream_request_id: string
  user_count: number
  token_count: number
  ip_count: number
  call_count: number
}

// 本地归集的业务站报错日志。errmon 接口不返回 parsed_other / type_name，抽屉按日志归集的口径
// 从 other / type 推导（见 LogDrawer.tsx）。
export type ErrorLog = {
  id: number
  station_id: string
  src_log_id: number
  created_at: number
  ingested_at: number
  username: string
  token_id: number
  token_name: string
  ip: string
  model_name: string
  channel_id: number
  channel_name: string
  request_id: string
  upstream_request_id: string
  status_code: number
  content: string
  other: string
  event_id: number
  type: number
  quota: number
  prompt_tokens: number
  completion_tokens: number
  use_time: number
  is_stream: boolean
  group: string
  parsed_other?: Record<string, unknown> | null
  type_name?: string
}

export type EventUserStat = {
  username: string
  token_names: string
  log_count: number
  call_count: number
  first_seen: number
  last_seen: number
}

export type EventCall = {
  request_id: string
  upstream_request_id: string
  station_id: string
  src_log_id: number
  username: string
  token_name: string
  ip: string
  model_name: string
  channel_name: string
  status_code: number
  content: string
  attempts: number
  first_seen: number
  last_seen: number
}

export type EventChannelStat = {
  channel_id: number
  channel_name: string
  model_name: string
  status_code: number
  log_count: number
  call_count: number
  user_count: number
  first_seen: number
  last_seen: number
}

export type CurrencyConfig = {
  quota_per_unit: number
  quota_display_type?: string
  usd_exchange_rate: number
  custom_currency_symbol?: string
  custom_currency_exchange_rate?: number
}

export type TraceNode = {
  id: number
  type: number
  type_name?: string
  created_at: number
  channel_id: number
  channel_name: string
  username?: string
  token_name?: string
  model_name: string
  use_time: number
  request_id: string
  upstream_request_id: string
  content: string
  parsed_other?: Record<string, unknown> | null
  station_id: string
  station_name: string
  source: string
  kind: 'local' | 'main' | 'missing' | string
  depth: number
  is_current: boolean
  note?: string
}

export type TraceError = {
  station_id: string
  station_name: string
  source: string
  message: string
}

export type TraceResult = {
  nodes: TraceNode[] | null
  errors?: TraceError[] | null
}
