export type ViewTab = 'pending' | 'history'

export type StationItem = {
  id: string
  name: string
}

export type BillingAlertRecord = {
  id: number
  request_id: string
  upstream_request_id?: string
  model: string
  created_at: number
  quota: number
  quota_per_unit?: number
  input: number
  output: number
  cache: number
  cache_creation: number
  status: string
  reason: string
  upstream_abnormal: boolean
  end_reason: string
  state: string
}

export type BillingTokens = {
  input_tokens: number
  cache_tokens: number
  cache_creation_tokens?: number
  output_tokens?: number | null
}

export type BillingReceipt = {
  id: number
  request_id: string
  old_quota: number
  new_quota: number
  log_updated: boolean
}

export type BillingResult = {
  status?: string
  financial_applied: boolean
  already_applied: boolean
  original_tokens?: BillingTokens
  corrected_tokens?: BillingTokens
  receipt: BillingReceipt
}

export type ResolveRequestPayload = {
  method: 'upstream' | 'manual' | 'dismiss'
  request_id?: string
  amount_usd?: string
  input_tokens?: number
  cache_tokens?: number
  cache_creation_tokens?: number
  output_tokens?: number
}

export type NotificationConfig = {
  min_amount_usd: string
}

export type ActionResultData = {
  response?: BillingResult
  message?: string
  code?: string
}

export type BillingHistoryRecord = {
  id: number
  actor: string
  method: string
  started_at: number
  finished_at: number | null
  outcome: string
  alert: BillingAlertRecord
  request: ResolveRequestPayload
  result: ActionResultData
}

export type RecordsPage<T> = {
  items: T[]
  next: number
}

export type ResolveResponse = {
  outcome: string
  result?: BillingResult
}
