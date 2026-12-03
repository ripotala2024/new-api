import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useFeedback } from '../../components/Feedback'
import { Drawer } from '../../components/Overlay'
import { Badge, cx, type Tone } from '../../components/ui'
import { describeError, getJSON, withQuery } from '../../lib/api'
import { useRemote } from '../../lib/useRemote'
import { API, eventURL, traceURL } from './api'
import { fmtTime } from './format'
import { isTraceError } from './shared'
import type { CurrencyConfig, ErrorLog, Paged, TraceNode, TraceResult } from './types'

// 报错调用的日志详情抽屉。卡片、字段与口径沿用日志归集页的详情滑窗（旧页 log-drawer.js），
// 同一次调用在两处看到的内容一致。行为基线见对等清单第三部分。

type Currency = Pick<CurrencyConfig, 'quota_per_unit' | 'usd_exchange_rate'>
type Other = Record<string, unknown>

const noCurrency: Currency = { quota_per_unit: 0, usd_exchange_rate: 0 }

// 日志归集 logTypeName 的映射；errmon 存量日志 type 为 0（采集时没有该列），按空值显示。
const logTypeNames: Record<number, string> = { 1: '充值', 2: '消费', 3: '管理', 4: '系统', 5: '错误' }

function dash(value: unknown) {
  return value === undefined || value === null || value === '' ? '-' : String(value)
}

function present(value: unknown) {
  return value !== undefined && value !== null && value !== ''
}

// 计数：0 是真实值，只在缺失时显示 '-'。
function fmtCount(value: unknown) {
  if (value === undefined || value === null) return '-'
  return Number(value).toLocaleString('zh-CN')
}

// 倍率类数值：去掉浮点尾噪。
function fmtRatio(value: unknown) {
  if (!present(value)) return '-'
  const number = Number(value)
  if (Number.isNaN(number)) return String(value)
  return String(Math.round(number * 1e6) / 1e6)
}

function stringify(value: unknown) {
  return typeof value === 'object' ? JSON.stringify(value) : dash(value)
}

// 与日志归集服务端 parseOther 同一口径：other 是 JSON 对象才解析，否则视为没有。
function parseOther(text: string): Other | null {
  if (!text) return null
  try {
    const value: unknown = JSON.parse(text)
    return value && typeof value === 'object' && !Array.isArray(value) ? (value as Other) : null
  } catch {
    return null
  }
}

// 耗时分级（秒）：总耗时 <10 绿 / <30 黄，首字 <5 绿 / <10 黄，其余红。
function latencyTone(seconds: number, good: number, warn: number): Tone {
  if (seconds < good) return 'good'
  if (seconds < warn) return 'warn'
  return 'bad'
}

function asOther(value: unknown): Other | null {
  return value && typeof value === 'object' && !Array.isArray(value) ? (value as Other) : null
}

// 打开抽屉：调用缺 src_log_id 时提示；先查详情页已加载的日志（Tab① 前 100 条与此前按需拉过的），
// 未命中再按需拉单条；每个站点首次打开时拉汇率，失败不缓存、下次重试。数据齐了才打开，
// 连续点击时只打开最后一次。
export function useLogDrawer(eventId: string, logs: Paged<ErrorLog> | undefined) {
  const feedback = useFeedback()
  const [opened, setOpened] = useState<{ row: ErrorLog; currency: Currency } | null>(null)
  const fetched = useRef(new Map<number, ErrorLog>())
  const currencies = useRef(new Map<string, Currency>())
  const seq = useRef(0)

  async function loadCurrency(station: string): Promise<Currency> {
    const cached = currencies.current.get(station)
    if (cached) return cached
    if (!station) return noCurrency
    try {
      const data = await getJSON<CurrencyConfig>(withQuery(`${API}/currency`, { station }))
      const currency = { quota_per_unit: Number(data?.quota_per_unit) || 0, usd_exchange_rate: Number(data?.usd_exchange_rate) || 0 }
      currencies.current.set(station, currency)
      return currency
    } catch {
      return noCurrency
    }
  }

  async function open(srcLogID: number) {
    if (!srcLogID) {
      feedback.toast('该调用缺少上游日志 ID，无法查看详情')
      return
    }
    seq.current += 1
    const current = seq.current
    let row = (logs?.items ?? []).find((item) => item.src_log_id === srcLogID) ?? fetched.current.get(srcLogID)
    if (!row) {
      try {
        row = await getJSON<ErrorLog>(eventURL(eventId, `/logs/${encodeURIComponent(srcLogID)}`))
        fetched.current.set(srcLogID, row)
      } catch (error) {
        const message = describeError(error)
        if (message && current === seq.current) feedback.toast(`日志明细加载失败：${message}`, { type: 'err' })
        return
      }
    }
    const currency = await loadCurrency(row.station_id)
    if (current !== seq.current) return
    setOpened({ row, currency })
  }

  function close() {
    seq.current += 1
    setOpened(null)
  }

  return { opened, open, close }
}

function Card({ title, children, className }: { title: string; children: ReactNode; className?: string }) {
  return (
    <section className={cx('min-w-0 rounded-xl border border-line bg-white p-4', className)}>
      <h4 className="mb-2 text-sm font-semibold">{title}</h4>
      <div className="divide-y divide-slate-100">{children}</div>
    </section>
  )
}

function Row({ label, children, emphasis = false }: { label: ReactNode; children: ReactNode; emphasis?: boolean }) {
  return (
    <div className="flex items-start justify-between gap-4 py-1.5 text-sm">
      <span className="shrink-0 text-muted">{label}</span>
      <span className={cx('min-w-0 text-right break-all', emphasis && 'text-[15px] font-semibold')}>{children}</span>
    </div>
  )
}

function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false)
  const timer = useRef<number | undefined>(undefined)
  useEffect(() => () => window.clearTimeout(timer.current), [])

  function done() {
    setCopied(true)
    window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => setCopied(false), 1200)
  }

  // clipboard API 在非安全上下文或旧浏览器不可用时退回 execCommand；都失败时静默。
  async function copy() {
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text)
        done()
        return
      }
    } catch {
      // 继续尝试 execCommand。
    }
    try {
      const area = document.createElement('textarea')
      area.value = text
      area.style.position = 'fixed'
      area.style.opacity = '0'
      document.body.appendChild(area)
      area.select()
      document.execCommand('copy')
      document.body.removeChild(area)
      done()
    } catch {
      // 复制失败静默。
    }
  }

  return (
    <button
      type="button"
      className={cx(
        'ml-2 shrink-0 rounded-md border px-2 py-0.5 text-xs font-medium',
        copied ? 'border-emerald-200 bg-emerald-50 text-emerald-700' : 'border-line bg-white text-muted hover:text-ink',
      )}
      onClick={() => void copy()}
    >
      {copied ? '已复制' : '复制'}
    </button>
  )
}

function CopyRow({ label, value }: { label: string; value: string }) {
  return (
    <Row label={label}>
      {value ? (
        <span className="inline-flex items-start justify-end">
          <span className="font-mono text-xs leading-6 break-all">{value}</span>
          <CopyButton text={value} />
        </span>
      ) : (
        '-'
      )}
    </Row>
  )
}

// 原文折叠块：以 { 或 [ 开头时尝试格式化为缩进 JSON，默认收起。
function RawBlock({ title, text }: { title: string; text: string | null | undefined }) {
  const raw = text == null ? '' : String(text)
  let pretty = raw
  const trimmed = raw.trim()
  if (trimmed && (trimmed[0] === '{' || trimmed[0] === '[')) {
    try {
      pretty = JSON.stringify(JSON.parse(trimmed), null, 2)
    } catch {
      pretty = raw
    }
  }
  return (
    <details className="rounded-xl border border-line bg-white">
      <summary className="cursor-pointer px-4 py-3 text-sm font-semibold">{title}</summary>
      <pre className="max-h-96 overflow-auto border-t border-line bg-slate-50 p-4 font-mono text-xs leading-5 break-all whitespace-pre-wrap">
        {pretty || '（空）'}
      </pre>
    </details>
  )
}

function TraceItem({ node }: { node: TraceNode }) {
  if (node.kind === 'missing') {
    return <li className="ml-5 rounded-lg border border-dashed border-slate-300 px-3 py-2 text-xs text-muted">↳ {node.note || '上游日志未获取'}</li>
  }
  const isMain = node.kind === 'main' || node.source === 'main'
  const isError = isTraceError(node)
  const other = node.parsed_other ?? {}
  const channel = node.channel_name || (node.channel_id ? `#${node.channel_id}` : '')
  const errorMeta = [
    present(other.status_code) ? `HTTP ${String(other.status_code)}` : '',
    present(other.error_code) ? `code=${String(other.error_code)}` : '',
    present(other.error_type) ? String(other.error_type) : '',
  ].filter(Boolean)
  const useChannel = asOther(other.admin_info)?.use_channel
  return (
    <li
      className={cx(
        'rounded-lg border px-3 py-2 text-xs',
        isMain && 'ml-5',
        isError ? 'border-rose-200 bg-rose-50/60' : 'border-line bg-white',
        node.is_current && 'ring-2 ring-emerald-200',
      )}
    >
      <div className="flex flex-wrap items-center gap-1.5">
        <Badge tone={node.type === 5 ? 'bad' : node.type === 2 ? 'good' : 'neutral'}>{node.type_name || '未知'}</Badge>
        {channel && <span className="text-slate-600">渠道 {channel}</span>}
        {isMain ? (
          <Badge tone="info">
            <span title="按上游请求 ID 在主站命中">主站 {node.station_name || node.station_id || ''}</span>
          </Badge>
        ) : (
          <Badge>本站 发起</Badge>
        )}
        {node.is_current && <Badge tone="good">当前</Badge>}
        <span className="num ml-auto text-muted">{fmtTime(node.created_at)}</span>
      </div>
      {isError && errorMeta.length > 0 && <div className="mt-1.5 font-mono text-rose-700">{errorMeta.join(' · ')}</div>}
      {isError && node.content && <div className="mt-1 break-all whitespace-pre-wrap text-rose-800">{node.content}</div>}
      {Array.isArray(useChannel) && useChannel.length > 1 && <div className="mt-1 text-muted">降级路径：{useChannel.join(' → ')}</div>}
    </li>
  )
}

// 请求链路：每次打开抽屉单独请求；抽屉关闭或换行后旧请求被取消，结果不会写进别的日志。
function DrawerTrace({ row }: { row: ErrorLog }) {
  const params: Array<[string, string]> = [['station', row.station_id || '']]
  if (row.request_id) params.push(['request_id', row.request_id])
  if (row.upstream_request_id) params.push(['upstream_request_id', row.upstream_request_id])
  params.push(['id', String(row.src_log_id || row.id)])
  if (row.created_at > 0) params.push(['created_at', String(row.created_at)])
  const url = traceURL(params)
  const trace = useRemote(url, (signal) => getJSON<TraceResult>(url, { signal }))

  let body: ReactNode
  if (!trace.data) {
    body = trace.error ? (
      <div className="text-sm text-rose-700">链路加载失败：{trace.error || '请求失败'}</div>
    ) : (
      <div className="text-sm text-muted">链路加载中…</div>
    )
  } else {
    const nodes = trace.data.nodes ?? []
    const errors = trace.data.errors ?? []
    body = (
      <div className="space-y-2">
        {errors.length > 0 && (
          <div className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
            <div className="font-semibold">部分主站查询失败（不影响已命中节点）</div>
            {errors.map((error, index) => (
              <div key={index}>
                · {error.station_name || error.station_id || '?'}：{error.message || '未知原因'}
              </div>
            ))}
          </div>
        )}
        {nodes.length ? (
          <ol className="space-y-2">
            {nodes.map((node, index) => (
              <TraceItem key={`${node.kind}-${node.id}-${index}`} node={node} />
            ))}
          </ol>
        ) : (
          <div className="text-sm text-muted">未查到关联日志。可能日志已清理，或上游请求 ID 对应的主站未在站点管理中标记为「主站」。</div>
        )}
      </div>
    )
  }
  return (
    <section className="rounded-xl border border-line bg-white p-4">
      <h4 className="mb-3 text-sm font-semibold">请求链路</h4>
      {body}
    </section>
  )
}

export function LogDrawer({ row, currency, onClose }: { row: ErrorLog; currency: Currency; onClose: () => void }) {
  // errmon 接口不返回 parsed_other / type_name：按日志归集的口径从 other / type 推导，
  // 首字耗时、缓存 token 与倍率、管理员信息才能与日志归集页一致地显示。
  const other = row.parsed_other ?? parseOther(row.other)
  const typeName = row.type_name ?? logTypeNames[row.type] ?? (row.type ? '未知' : '')
  const hasIds = Boolean(row.request_id || row.upstream_request_id)

  const channel = row.channel_name ? `${row.channel_name}${row.channel_id ? ` (#${row.channel_id})` : ''}` : row.channel_id ? `#${row.channel_id}` : ''
  const token = row.token_name ? `${row.token_name}${row.token_id ? ` (#${row.token_id})` : ''}` : row.token_id ? `#${row.token_id}` : ''

  const quota = Number(row.quota) || 0
  const cny =
    quota > 0 && currency.quota_per_unit > 0 && currency.usd_exchange_rate > 0
      ? `¥${((quota / currency.quota_per_unit) * currency.usd_exchange_rate).toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 4 })}`
      : ''
  const seconds = Number(row.use_time) || 0
  const frtSeconds = (Number(other?.frt) || 0) / 1000

  const prompt = Number(row.prompt_tokens) || 0
  const completion = Number(row.completion_tokens) || 0
  const cacheRead = Number(other?.cache_tokens) || 0
  const cache5m = Number(other?.cache_creation_tokens_5m) || 0
  const cache1h = Number(other?.cache_creation_tokens_1h) || 0
  const cacheWrite = cache5m > 0 || cache1h > 0 ? cache5m + cache1h : Number(other?.cache_creation_tokens) || 0

  const ratioRows: Array<[string, string]> = []
  if (other) {
    const ratioKeys: Array<[string, string]> = [
      ['model_ratio', '模型倍率'],
      ['completion_ratio', '补全倍率'],
      ['group_ratio', '分组倍率'],
      ['user_group_ratio', '用户分组倍率'],
      ['model_price', '模型价格'],
      ['cache_ratio', '缓存倍率'],
    ]
    for (const [key, label] of ratioKeys) if (present(other[key])) ratioRows.push([label, fmtRatio(other[key])])
    if (present(other.reasoning_effort)) ratioRows.push(['推理力度', stringify(other.reasoning_effort)])
    if (other.is_model_mapped) ratioRows.push(['映射后模型', dash(other.upstream_model_name)])
    if (other.billing_mode) ratioRows.push(['计费模式', stringify(other.billing_mode)])
  }

  const admin = asOther(other?.admin_info)
  const rawUseChannel = admin?.use_channel
  const useChannel = Array.isArray(rawUseChannel) ? rawUseChannel.filter(Boolean) : []
  const adminKnown = new Set(['use_channel', 'is_multi_key', 'multi_key_index', 'local_count_tokens'])
  const adminRest = admin ? Object.entries(admin).filter(([key]) => !adminKnown.has(key)) : []
  const hasAdmin = Boolean(admin && (useChannel.length || admin.is_multi_key || admin.local_count_tokens || adminRest.length))

  const consumed = new Set([
    'model_ratio',
    'completion_ratio',
    'group_ratio',
    'user_group_ratio',
    'model_price',
    'cache_tokens',
    'cache_ratio',
    'frt',
    'reasoning_effort',
    'is_model_mapped',
    'upstream_model_name',
    'billing_mode',
    'admin_info',
  ])
  const otherRest = other ? Object.entries(other).filter(([key]) => !consumed.has(key)) : []

  return (
    <Drawer title="日志详情" onClose={onClose} width="max-w-[920px]">
      <div className="space-y-4">
        <div className="grid gap-4 sm:grid-cols-2">
          <Card title="基础信息">
            <Row label="日志 ID">{dash(row.src_log_id || row.id)}</Row>
            <Row label="时间">{fmtTime(row.created_at)}</Row>
            <Row label="类型">{dash(typeName)}</Row>
            <Row label="用户">{dash(row.username)}</Row>
            <Row label="令牌">{dash(token)}</Row>
            <Row label="模型">{dash(row.model_name)}</Row>
            <Row label="渠道">{dash(channel)}</Row>
            <Row label="分组">{dash(row.group)}</Row>
            <Row label="IP">{dash(row.ip)}</Row>
          </Card>
          <div className="space-y-4">
            <Card title="计费与性能">
              <Row label="额度" emphasis>
                {quota > 0 ? (
                  <span>
                    <span className="num text-amber-600">{quota.toLocaleString('zh-CN')}</span>
                    {cny && <span className="num ml-2 text-sm font-medium text-slate-600">{cny}</span>}
                  </span>
                ) : (
                  <span className="text-muted">-</span>
                )}
              </Row>
              <Row label="耗时" emphasis>
                {seconds > 0 || frtSeconds > 0 ? (
                  <span className="inline-flex flex-wrap items-center justify-end gap-x-2 gap-y-1 text-xs font-normal">
                    {seconds > 0 && (
                      <span className="inline-flex items-center gap-1">
                        <Badge tone={latencyTone(seconds, 10, 30)}>{seconds.toFixed(1)}s</Badge>
                        <span className="text-muted">总</span>
                      </span>
                    )}
                    {frtSeconds > 0 && (
                      <span className="inline-flex items-center gap-1">
                        <Badge tone={latencyTone(frtSeconds, 5, 10)}>{frtSeconds.toFixed(1)}s</Badge>
                        <span className="text-muted">首字</span>
                      </span>
                    )}
                  </span>
                ) : (
                  <span className="text-muted">-</span>
                )}
              </Row>
              <Row label="流式">{row.is_stream ? <Badge tone="good">流式</Badge> : <Badge>非流</Badge>}</Row>
            </Card>
            <Card title="Token 用量">
              <Row label="输入 / 输出" emphasis>
                <span className="num">
                  <span className="text-xs font-normal text-muted">入</span> {fmtCount(prompt)} <span className="text-muted">→</span>{' '}
                  <span className="text-xs font-normal text-muted">出</span> {fmtCount(completion)}
                  <span className="ml-2 text-xs font-normal text-muted">共 {fmtCount(prompt + completion)}</span>
                </span>
              </Row>
              {cacheWrite > 0 && (
                <Row label="缓存创建（写入）">
                  <span className="num text-amber-700">{fmtCount(cacheWrite)}</span>
                </Row>
              )}
              {cacheRead > 0 && (
                <Row label="缓存读取（命中）">
                  <span className="num text-emerald-700">{fmtCount(cacheRead)}</span>
                </Row>
              )}
            </Card>
          </div>
        </div>

        {hasIds && (
          <Card title="请求标识">
            <CopyRow label="request_id" value={row.request_id} />
            <CopyRow label="upstream_request_id" value={row.upstream_request_id} />
          </Card>
        )}
        {hasIds && <DrawerTrace row={row} />}

        {ratioRows.length > 0 && (
          <Card title="倍率与价格">
            {ratioRows.map(([label, value]) => (
              <Row key={label} label={label}>
                {value}
              </Row>
            ))}
          </Card>
        )}
        {hasAdmin && admin && (
          <Card title="管理员信息">
            {useChannel.length > 0 && (
              <Row label="实际渠道链">
                <span className="inline-flex flex-wrap justify-end gap-1">
                  {useChannel.map((item, index) => (
                    <Badge key={index}>{String(item)}</Badge>
                  ))}
                </span>
              </Row>
            )}
            {Boolean(admin.is_multi_key) && (
              <Row label="多 Key">
                <Badge tone="good">是 · index {dash(admin.multi_key_index)}</Badge>
              </Row>
            )}
            {Boolean(admin.local_count_tokens) && (
              <Row label="本地计 token">
                <Badge tone="good">是</Badge>
              </Row>
            )}
            {adminRest.map(([key, value]) => (
              <Row key={key} label={key}>
                {stringify(value)}
              </Row>
            ))}
          </Card>
        )}
        {otherRest.length > 0 && (
          <Card title="其他信息">
            {otherRest.map(([key, value]) => (
              <Row key={key} label={key}>
                {stringify(value)}
              </Row>
            ))}
          </Card>
        )}

        <RawBlock title="原始 content" text={row.content} />
        <RawBlock title="原始 other" text={row.other} />
      </div>
    </Drawer>
  )
}
