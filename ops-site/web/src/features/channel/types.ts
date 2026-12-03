export type Station = {
  id: string
  name: string
}

export type ChannelStatus = 'enabled' | 'manually_disabled' | 'auto_disabled' | 'unknown' | (string & {})

export type ChannelView = {
  id: number
  name: string
  type: number
  type_name: string
  status: ChannelStatus
  status_raw: number
  base_url: string
  models: string
  group: string
  priority: number
  error_count: number
  success_count: number
  error_rate: number
}

export type StatsWindow = '1h' | '3h' | '12h' | '24h'

export type StatusFilter = 'all' | 'enabled' | 'disabled' | 'error'

export type DegradedKind = '' | 'success_count' | 'error_count'

export type ChannelListResult = {
  rows: ChannelView[]
  degraded: DegradedKind
}
