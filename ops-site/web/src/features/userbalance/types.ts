// /f/userbalance/api 的响应结构（internal/feature/userbalance/types.go、collect.go）。

export type StationConfig = {
  station_id: string
  station_name: string
  user_threshold: number
  token_threshold: number
  user_threshold_disp: number
  token_threshold_disp: number
  currency_symbol: string
  display_type: string
  expiry_days: number
  updated_at: number
}

export type StationSummary = {
  station_id: string
  station_name: string
  user_count: number
  token_count: number
  below_count: number
  expiring_count: number
  currency_symbol: string
  display_type: string
  truncated: boolean
}

export type StationError = {
  station_id: string
  station_name: string
  error: string
}

export type BalanceItem = {
  station_id: string
  station_name: string
  kind: 'user' | 'token'
  object_id: number
  name: string
  owner?: string
  group?: string
  status: number
  status_name: string
  quota: number
  used_quota: number
  unlimited: boolean
  expired_time: number
  watched: boolean
  watch_id?: number
  override_threshold?: number
  override_expiry_days?: number
  effective_threshold: number
  state: 'ok' | 'below' | string
  expiry_state: 'ok' | 'soon' | 'expired' | string
  balance_display?: string
  used_display?: string
  threshold_display?: string
  currency_symbol?: string
  override_threshold_input?: number
  alert_sent_count?: number
  alert_acked?: boolean
}

export type Overview = {
  items: BalanceItem[] | null
  stations: StationSummary[] | null
  errors: StationError[] | null
  total: number
}
