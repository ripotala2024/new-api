// 渠道健康页用到的接口响应结构。
// - /api/stations：internal/shell/server/server.go stationsHandler
// - /f/dashboard/api/*：internal/feature/dashboard/query.go（KPIResult、RankRow、SeriesPoint、UserOption）
// - 余额告警卡：datasource/upstream_handler.go upstreamTargetView、userbalance/types.go watchView，只列页面用到的字段

export type Range = 'today' | '7d' | '30d'
export type Dim = 'channel' | 'user' | 'token' | 'model' | 'time'
export type RankDim = Exclude<Dim, 'time'>
export type Metric = 'quota' | 'calls' | 'tokens' | 'errors'

export type Station = { id: string; name: string }

export type UserOption = { user_id: number; username: string; quota_usd: number }

export type KPIValues = {
  calls: number
  quota: number
  quota_usd: number
  tokens: number
  errors: number
}

export type KPIResult = KPIValues & {
  success_rate: number
  prev: KPIValues
  delta?: Partial<Record<'calls' | 'quota' | 'tokens' | 'errors', number>>
}

export type RankRow = {
  dim_id: string
  dim_name: string
  calls: number
  quota: number
  quota_usd: number
  tokens: number
  errors: number
}

// ts 为 UTC 日序号 × 86400（按 created_at/86400 分桶），升序，只含有数据的天。
export type SeriesPoint = {
  ts: number
  calls: number
  quota: number
  quota_usd: number
  errors: number
}

// GET /f/datasource/api/upstream/targets。balance 为 null 表示没有成功余额记录。
export type BalanceTarget = {
  name: string
  balance: number | null
  threshold: number
  state: 'ok' | 'below' | 'unknown' | string
}

// GET /f/userbalance/api/watches。balance / threshold 为 quota；threshold 为 0 表示沿用站点默认。
export type BalanceWatch = {
  enabled?: boolean
  state: 'ok' | 'below' | '' | string
  kind: 'user' | 'token' | string
  object_name: string
  balance: number
  balance_display: string
  threshold: number
  threshold_display: string
}
