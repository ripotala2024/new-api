import { formatDateTimeSeconds } from '../../lib/format'

export const API = '/f/benchmark/api'
export const NAV_ID = 'benchmark'
export const POLL_MS = 1500
export const RECENT_POLL_MS = 5000
export const SOFT_W = 32
export const SOFT_Q = 100
export const READONLY_TITLE = '只读权限，无法操作'

export type BenchmarkParams = {
  base_url: string
  timeout_sec: number
  stream: boolean
  prompt_target_tokens: number
  max_tokens: number
  temperature: number
  categories: string[]
}

export type BenchmarkModel = BenchmarkParams & {
  name: string
  workers: number
  qps: number
  overrides: Partial<BenchmarkParams>
  sk_configured: boolean
  credential_source: 'model' | 'global' | 'env' | 'missing'
}

export type BenchmarkConfigResponse = {
  models: BenchmarkModel[] | null
  run_id: string
  ready: boolean
  init_err: string
  readonly?: boolean
  defaults?: BenchmarkParams
  retain_days?: number
  config_editable?: boolean
  global_sk_configured?: boolean
  env_sk_configured?: boolean
  sk_encryption_available?: boolean
  available_categories?: string[]
}

export type GroupInfo = {
  model: string
  workers: number
  qps: number
  inflight: number
}

export type ModelSnapshot = {
  total: number
  success: number
  failed: number
  canceled: number
  stream_reqs: number
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
  p50_latency_ms: number
  p95_latency_ms: number
  p99_latency_ms: number
  error_by_kind: Record<string, number> | null
}

export type MetricsResponse = {
  models: Record<string, ModelSnapshot> | null
  recorder_queue: number
  recorder_drops: number
}

export type TimeseriesPoint = {
  ts: number
  req: number
  tokens: number
}

export type TimeseriesResponse = {
  model: string
  points: TimeseriesPoint[] | null
}

// 与 internal/feature/benchmark/internal/store/store.go 中 store.Request 字段保持一致（无 json tag，序列化为 PascalCase）。
export type RecentRequest = {
  ID: number
  RunID: string
  Model: string
  Category: string
  TemplateID: string
  Stream: boolean
  StatusCode: number
  Success: boolean
  ErrorKind: string
  ErrorMsg: string
  LatencyMs: number
  PromptTokens: number
  CompletionTokens: number
  CacheReadTokens: number
  CacheCreationTokens: number
  ReasoningTokens: number
  TotalTokens: number
  UsageEstimated: boolean
  CreatedAt: number
}

export type RecentResponse = {
  requests: RecentRequest[] | null
}

export type StartAllResponse = {
  ok: boolean
  started: string[] | null
  skipped: Array<{ model: string; reason: string }> | null
}

export type StopAllResponse = {
  ok: boolean
  stopped: string[] | null
}

export type TuneModelResponse = {
  ok?: boolean
  restarted?: boolean
}

export type BenchmarkSnapshot = {
  config: BenchmarkConfigResponse
  groups: GroupInfo[]
  metrics: MetricsResponse
  timeseries: Record<string, TimeseriesPoint[]>
  fetchedAt: number
}

export type OverviewTotals = {
  pin: number
  pout: number
  tot: number
  req: number
  succ: number
  fail: number
  tokens: number
}

// 错误分类中文化（与 internal/feature/benchmark/internal/client/types.go 中的 ErrorKind 对应）。
export const ERROR_LABEL: Record<string, string> = {
  ok: '正常',
  timeout: '超时',
  rate_limit: '限流',
  auth: '鉴权失败',
  '4xx': '请求错误',
  '5xx': '上游错误',
  network: '网络异常',
  parse: '响应解析失败',
  prepare: 'Prompt 准备失败',
  canceled: '已取消',
  unknown: '其他',
}

export const LATENCY_TIPS = {
  p50: '从发送请求到收到完整响应的耗时。\nP50 = 中位数：一半请求快于此值，一半慢于此值。\n反映典型用户感受到的延迟。',
  p95: '95% 的请求耗时不超过此值。\n用来度量长尾：值越接近 P50，体验越稳定；\n显著大于 P50 说明少量请求很慢，需要关注。',
  p99: '99% 的请求耗时不超过此值。\n极端长尾，反映最慢 1% 的请求；\n用于发现偶发卡顿、超时风险。',
} as const

// 紧凑大数字格式化，与旧页 fmt() 一致。
export function formatCompact(n: number | null | undefined): string {
  if (n === null || n === undefined || !Number.isFinite(n)) return '–'
  const abs = Math.abs(n)
  if (abs >= 1e9) return `${(n / 1e9).toFixed(2)}B`
  if (abs >= 1e6) return `${(n / 1e6).toFixed(2)}M`
  if (abs >= 1e3) return `${(n / 1e3).toFixed(2)}k`
  return String(n)
}

export function formatPercent(n: number, d: number): string {
  return d > 0 ? `${((n / d) * 100).toFixed(1)}%` : '–'
}

export function formatLatencySec(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms) || ms < 0) return '–'
  return `${(ms / 1000).toFixed(2)}s`
}

export function formatLatencyAuto(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms) || ms <= 0) return '–'
  if (ms < 1000) return `${Math.round(ms)}ms`
  return `${(ms / 1000).toFixed(2)}s`
}

// 60 秒窗口平均 Token/秒，口径同旧页 updateCard()。
export function computeTps(points: TimeseriesPoint[] | undefined): number {
  if (!points || points.length === 0) return 0
  const recent = points.slice(-60)
  const totalTok = recent.reduce((acc, point) => acc + (point.tokens || 0), 0)
  const span = Math.max(1, recent[recent.length - 1].ts - recent[0].ts + 1)
  return totalTok / span
}

function pad2(v: number) {
  return String(v).padStart(2, '0')
}

export function formatClock(date: Date): string {
  return `${pad2(date.getHours())}:${pad2(date.getMinutes())}:${pad2(date.getSeconds())}`
}

export function formatTimestampMs(ms: number | null | undefined): string {
  if (!ms || !Number.isFinite(ms) || ms <= 0) return '–'
  return formatDateTimeSeconds(Math.floor(ms / 1000))
}

export function csvEscape(value: unknown): string {
  const text = value === null || value === undefined ? '' : String(value)
  if (/[",\r\n]/.test(text)) return `"${text.replace(/"/g, '""')}"`
  return text
}

export function triggerDownload(filename: string, content: string, mime: string) {
  const blob = new Blob([content], { type: mime })
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = filename
  document.body.appendChild(anchor)
  anchor.click()
  anchor.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
}
