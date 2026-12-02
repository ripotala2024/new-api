// 日志同步（/f/logsync/api/*）前后端共享类型定义。

export const LOGSYNC_NAV_ID = 'logsync'
export const READONLY_TITLE = '只读权限，无法操作'

// 同步位点滞后超过 10 分钟视为落后，UI 标红提示。
export const LAG_ALERT_SEC = 600

export const LOG_TYPE_OPTIONS = [
  ['0', '全部'],
  ['1', '充值'],
  ['2', '消费'],
  ['3', '管理'],
  ['4', '系统'],
  ['5', '错误'],
] as const

export type LogSyncStation = {
  id: string
  name: string
  is_main: boolean
}

export type LogSyncStationsResponse = {
  stations?: LogSyncStation[] | null
}

export type LogSyncRule = {
  id: number
  name: string
  src_station: string
  dst_station: string
  log_type: number
  enabled: boolean
  cursor_sec: number
  last_run_at: number
  last_status: string
  last_error: string
  synced_total: number
  created_at: number
  updated_at: number
  src_station_name: string
  dst_station_name: string
  log_type_name: string
}

export type LogSyncRulesResponse = {
  rules?: LogSyncRule[] | null
}

export type SyncStat = {
  fetched: number
  inserted: number
  skipped: number
  from_sec: number
  to_sec: number
}

export type RunRuleResponse = {
  ok?: boolean
  stat?: SyncStat
}

// 会话内手动触发同步的运行记录，供规则详情抽屉回看。
export type ManualRunRecord = {
  at: number
  ok: boolean
  stat?: SyncStat
  error?: string
}
