// 数据源设置（/f/datasource/api/*）前后端共享类型定义。

export const DATASOURCE_NAV_ID = 'datasource'
export const READONLY_TITLE = '只读账号不可执行写操作'

export type OperateStation = {
  id: string
  name: string
  base_url: string
  uid: number
  sk_masked: string
  is_default: boolean
  is_main: boolean
  latmon_enabled: boolean
  errmon_enabled: boolean
  analytics_url: string
  analytics_sk_masked: string
  has_analytics_sk: boolean
  sort: number
}

export type OperateStationsResponse = {
  stations?: OperateStation[]
}

export type OperateTestResult = {
  ok: boolean
  latency_ms?: number
  message?: string
}

export type WhitelistEntry = {
  ip: string
  note: string
}

export type SqlExecState = {
  loading?: boolean
  available?: boolean
  enabled?: boolean
  whitelist_empty?: boolean
  whitelist?: string
  entries?: WhitelistEntry[]
  message?: string
}

export type SqlExecActionResp = {
  ok?: boolean
  enabled?: boolean
  whitelist_empty?: boolean
  whitelist?: string
  entries?: WhitelistEntry[]
  message?: string
}

export type UpstreamTarget = {
  id: number
  name: string
  alias?: string
  base_url_masked: string
  sk_masked: string
  enabled: boolean
  user_id: number
  star_marked: boolean
  site_type: string
  rpa_currency?: string
  rpa_adapter?: string
  login_url_pattern?: string
}

export type UpstreamTargetsResponse = {
  targets?: UpstreamTarget[]
}

export type UpstreamTestResult = {
  ok: boolean
  balance?: number
  error?: string
  base_url?: string
  used_saved_url?: boolean
}

export type UpstreamImportRow = {
  name: string
  base_url: string
  user_id: number
  threshold: number
  enabled: boolean
  action: 'insert' | 'update' | string
  alias?: string | null
}

export type UpstreamImportPreview = {
  preview?: {
    insert?: number
    update?: number
    errors?: string[]
  }
  rows?: UpstreamImportRow[]
}

export type UpstreamImportCommit = {
  inserted?: number
  updated?: number
  errors?: string[]
}

export type LinkedSiteItem = {
  id: number
  name: string
  url: string
  icon: string
  region: string
  sort: number
  enabled: boolean
  category?: 'linked' | 'ops'
}

export type LinkedAuthState = {
  proxyable?: boolean
  has_session?: boolean
  storage_session?: boolean
  cookie_count?: number
  error?: boolean
}

export type MonitorSiteItem = {
  id: number
  name: string
  url: string
  note: string
  sort: number
  enabled: boolean
}
