// /f/datasource/api 中本页用到的响应结构（internal/feature/datasource/upstream_handler.go、
// monitor_handler.go；日表行来自 internal/shell/datasourcestore/upstream_store.go）。

// 活跃告警的收敛摘要；站点没有告警时 alerts 字段省略。
export type AlertSummary = {
  type: string
  sent_count: number
  acked: boolean
  last_at: number
}

// GET /upstream/targets?view=monitor 的一行（upstreamTargetView）。
// 本页不使用 sk_masked、user_id、rpa_currency、rpa_adapter。
export type MonitorTarget = {
  id: number
  name: string
  base_url_masked: string
  sk_masked: string
  threshold: number
  enabled: boolean
  balance: number | null
  state: 'ok' | 'below' | 'unknown' | string
  today_consumed: number
  last7_consumed: number
  month_consumed: number
  total_consumed: number
  last_checked: number
  user_id: number
  contact_type: string
  contact: string
  invoice_type: string
  star_marked: boolean
  site_type: string
  rpa_currency: string
  rpa_adapter: string
  alerts?: AlertSummary[]
}

export type TargetsResponse = { targets: MonitorTarget[] | null }

// 日表行：Go 结构体没有 json tag，字段名首字母大写。
export type DailyRow = {
  Date: string
  OpenBalance: number
  CloseBalance: number
  Consumed: number
  Recharged: number
  MinBalance: number
}

export type TrendPoint = { ts: number; balance: number }

// GET /upstream/targets/{id}/trend。daily 在没有日表数据时为 null。
export type Trend = {
  name: string
  current_balance: number
  today_consumed: number
  avg_daily: number
  days_left: number | null
  daily: DailyRow[] | null
  history: TrendPoint[] | null
}

// POST /upstream/test-connection：始终 HTTP 200，失败时 ok=false 并带 error。
export type TestConnResult = {
  ok: boolean
  balance?: number
  error?: string
}
