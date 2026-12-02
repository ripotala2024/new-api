import { useMemo, useRef, useState } from 'react'
import { useCanWrite } from '../../app/context'
import { DataTable, type Column, type SortState } from '../../components/DataTable'
import { useFeedback } from '../../components/Feedback'
import { Icon } from '../../components/Icon'
import { Drawer } from '../../components/Overlay'
import { Badge, Btn, ErrorBanner, Field, Metric, PageHeader, Pager, Segmented, Select, cx, type Tone } from '../../components/ui'
import { ApiError, SessionExpiredError, describeError, getJSON, redirectToLogin, sendJSON, withQuery } from '../../lib/api'
import { thousands } from '../../lib/format'
import { useNarrow } from '../../lib/useMediaQuery'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import type { ChannelListResult, ChannelView, DegradedKind, Station, StatsWindow, StatusFilter } from './types'

const API = '/f/channel/api'
const NAV_ID = 'channel'
const FALLBACK_STATION = 'cn'
const PAGE_SIZE = 50
const READONLY_TITLE = '只读权限，无法操作'

const CODE_CLASS = 'rounded bg-slate-100 px-1 py-0.5 font-mono text-xs text-ink'
const INPUT_CLASS = 'w-full rounded-lg border border-line bg-white px-3 py-2.5 text-sm disabled:bg-slate-50 disabled:text-muted'

const WIN_OPTIONS: ReadonlyArray<readonly [StatsWindow, string]> = [
  ['1h', '近1h'],
  ['3h', '近3h'],
  ['12h', '近12h'],
  ['24h', '近24h'],
]

const WIN_LABEL: Record<StatsWindow, string> = {
  '1h': '近1h',
  '3h': '近3h',
  '12h': '近12h',
  '24h': '近24h',
}

const STATUS_FILTER_OPTIONS: ReadonlyArray<readonly [StatusFilter, string]> = [
  ['all', '全部'],
  ['enabled', '启用'],
  ['disabled', '已禁用'],
  ['error', '有错误'],
]

const STATUS_META: Record<string, { label: string; tone: Tone; dot: string }> = {
  enabled: { label: '已启用', tone: 'good', dot: 'bg-emerald-600' },
  manually_disabled: { label: '手动禁用', tone: 'bad', dot: 'bg-rose-600' },
  auto_disabled: { label: '自动禁用', tone: 'warn', dot: 'bg-amber-500' },
}

const TYPE_STYLES: Record<string, string> = {
  OpenAI: 'bg-emerald-50 text-emerald-700',
  OpenAIMax: 'bg-emerald-50 text-emerald-700',
  Codex: 'bg-emerald-50 text-emerald-700',
  Anthropic: 'bg-fuchsia-50 text-purple-700',
  Azure: 'bg-blue-50 text-blue-600',
  Gemini: 'bg-orange-50 text-orange-600',
  AWS: 'bg-amber-50 text-amber-700',
}

const DEGRADED_MESSAGES: Record<Exclude<DegradedKind, ''>, string> = {
  success_count: '成功数/错误率暂不可用（SQL 聚合失败，错误数已降级为 REST 统计）',
  error_count: '统计数据暂不可用（SQL 聚合和错误日志均拉取失败）',
}

const DESC_DEFAULT_SORT_KEYS = new Set(['success_count', 'error_count', 'error_rate', 'priority'])

function splitCommaValues(raw: string | null | undefined): string[] {
  return String(raw || '')
    .split(',')
    .map((item) => item.trim())
    .filter(Boolean)
}

function landedOnLogin(response: Response) {
  if (!response.redirected) return false
  try {
    return new URL(response.url).pathname === '/login'
  } catch {
    return false
  }
}

async function parseErrorMessage(response: Response) {
  const text = await response.text().catch(() => '')
  let message = ''
  if (text) {
    try {
      const data = JSON.parse(text) as { error?: unknown; message?: unknown; msg?: unknown }
      const value = data.error ?? data.message ?? data.msg
      if (typeof value === 'string') message = value
      else if (value && typeof value === 'object' && 'message' in value && typeof value.message === 'string') message = value.message
    } catch {
      message = text.trim().slice(0, 300)
    }
  }
  if (response.status === 403 && (!message || message.toLowerCase() === 'forbidden')) {
    return '当前账号没有执行该操作的权限（403）'
  }
  return message || `请求失败（HTTP ${response.status}）`
}

// 渠道列表需要同时读取 X-Ops-Degraded 响应头以区分 SQL 降级与双降级，不能只读 JSON 体。
async function fetchChannelList(url: string, signal: AbortSignal): Promise<ChannelListResult> {
  const response = await fetch(url, { credentials: 'same-origin', cache: 'no-store', signal })
  if (response.status === 401 || landedOnLogin(response)) {
    redirectToLogin()
    throw new SessionExpiredError()
  }
  if (!response.ok) {
    throw new ApiError(response.status, await parseErrorMessage(response))
  }
  const text = await response.text()
  let rows: ChannelView[] = []
  if (text) {
    try {
      const parsed = JSON.parse(text) as unknown
      rows = Array.isArray(parsed) ? (parsed as ChannelView[]) : []
    } catch {
      throw new ApiError(response.status, '响应不是有效的 JSON')
    }
  }
  const header = response.headers.get('X-Ops-Degraded')
  const degraded: DegradedKind = header === 'success_count' || header === 'error_count' ? header : ''
  return { rows, degraded }
}

function errorCountClass(n: number) {
  if (n <= 0) return 'bg-slate-100 text-slate-400 font-medium'
  if (n < 10) return 'bg-yellow-100 text-yellow-700 font-semibold'
  if (n < 50) return 'bg-orange-100 text-orange-600 font-semibold'
  return 'bg-rose-100 text-rose-600 font-semibold'
}

function errorRateClass(p: number) {
  if (p <= 0) return 'bg-slate-100 text-slate-400 font-medium'
  if (p < 1) return 'bg-yellow-100 text-yellow-700 font-semibold'
  if (p < 5) return 'bg-orange-100 text-orange-600 font-semibold'
  return 'bg-rose-100 text-rose-600 font-semibold'
}

function TypeTag({ name }: { name: string }) {
  const label = name || 'Unknown'
  const color = TYPE_STYLES[label] || 'bg-slate-100 text-slate-600'
  return <span className={cx('inline-flex rounded-md px-2 py-0.5 text-xs font-semibold whitespace-nowrap', color)}>{label}</span>
}

function StatusCell({ status }: { status: string }) {
  const meta = STATUS_META[status] ?? { label: status || '未知', tone: 'neutral' as Tone, dot: 'bg-slate-400' }
  return (
    <Badge tone={meta.tone}>
      <span aria-hidden="true" className={cx('size-1.5 rounded-full', meta.dot)} />
      {meta.label}
    </Badge>
  )
}

function ErrorCountPill({ value }: { value: number }) {
  const n = value || 0
  return (
    <span className={cx('num inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-xs whitespace-nowrap', errorCountClass(n))}>
      {n > 0 ? `⚠ ${thousands(n)}` : '0'}
    </span>
  )
}

function ErrorRatePill({ value }: { value: number }) {
  if (value < 0) return <span className="text-muted">—</span>
  return (
    <span className={cx('num inline-flex items-center rounded-full px-2.5 py-0.5 text-xs whitespace-nowrap', errorRateClass(value))}>
      {value}%
    </span>
  )
}

function sortValue(row: ChannelView, key: string): number | string {
  switch (key) {
    case 'id':
      return row.id
    case 'name':
      return row.name || ''
    case 'type_name':
      return row.type_name || 'Unknown'
    case 'status':
      return row.status_raw
    case 'success_count':
      return row.success_count
    case 'error_count':
      return row.error_count || 0
    case 'error_rate':
      return row.error_rate
    case 'priority':
      return row.priority || 0
    default:
      return row.id
  }
}

function compareRows(a: ChannelView, b: ChannelView, sort: SortState) {
  const left = sortValue(a, sort.key)
  const right = sortValue(b, sort.key)
  const diff = typeof left === 'string' && typeof right === 'string' ? left.localeCompare(right) : Number(left) - Number(right)
  if (diff !== 0) return sort.dir === 'asc' ? diff : -diff
  return a.id - b.id
}

function ChannelDetailDrawer({
  channel,
  stationName,
  winLabel,
  canWrite,
  busy,
  onToggle,
  onClose,
}: {
  channel: ChannelView
  stationName: string
  winLabel: string
  canWrite: boolean
  busy: boolean
  onToggle: (ch: ChannelView, kind: 'enable' | 'disable') => void
  onClose: () => void
}) {
  const feedback = useFeedback()
  const [modelSearch, setModelSearch] = useState('')
  const groups = splitCommaValues(channel.group)
  const models = useMemo(() => splitCommaValues(channel.models), [channel.models])
  const visibleModels = useMemo(() => {
    const kw = modelSearch.trim().toLowerCase()
    return kw ? models.filter((m) => m.toLowerCase().includes(kw)) : models
  }, [models, modelSearch])

  async function copyText(text: string, label: string) {
    try {
      await navigator.clipboard.writeText(text)
      feedback.toast(`已复制${label}`, { type: 'ok' })
    } catch {
      feedback.toast('复制失败，请手动选择文本', { type: 'err' })
    }
  }

  const writeTitle = canWrite ? undefined : READONLY_TITLE
  const isEnabled = channel.status_raw === 1

  return (
    <Drawer title={channel.name || `渠道 #${channel.id}`} subtitle={`#${channel.id} · ${stationName}`} onClose={onClose} width="max-w-xl">
      <div className="space-y-5">
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-line bg-slate-50/70 p-4">
          <div className="flex flex-wrap items-center gap-2">
            <StatusCell status={channel.status} />
            <TypeTag name={channel.type_name} />
            {channel.status_raw === 3 && (
              <span className="inline-flex rounded bg-orange-50 px-2 py-0.5 text-xs font-medium text-orange-600">自动降级</span>
            )}
          </div>
          {isEnabled ? (
            <Btn size="sm" variant="danger" disabled={!canWrite || busy} title={writeTitle} onClick={() => onToggle(channel, 'disable')}>
              禁用渠道
            </Btn>
          ) : (
            <Btn size="sm" variant="primary" disabled={!canWrite || busy} title={writeTitle} onClick={() => onToggle(channel, 'enable')}>
              恢复渠道
            </Btn>
          )}
        </div>

        <div className="grid grid-cols-3 gap-3">
          <div className="rounded-xl border border-line bg-white p-3">
            <div className="text-xs text-muted">成功数（{winLabel}）</div>
            <div className="num mt-1.5 text-lg font-semibold text-ink">
              {channel.success_count < 0 ? '—' : thousands(channel.success_count)}
            </div>
          </div>
          <div className="rounded-xl border border-line bg-white p-3">
            <div className="text-xs text-muted">错误数（{winLabel}）</div>
            <div className="mt-1.5">
              <ErrorCountPill value={channel.error_count} />
            </div>
          </div>
          <div className="rounded-xl border border-line bg-white p-3">
            <div className="text-xs text-muted">错误率（{winLabel}）</div>
            <div className="mt-1.5">
              <ErrorRatePill value={channel.error_rate} />
            </div>
          </div>
        </div>

        <dl className="grid grid-cols-1 gap-3 rounded-xl border border-line bg-white p-4 text-sm sm:grid-cols-2">
          <div>
            <dt className="text-xs text-muted">渠道 ID</dt>
            <dd className="num mt-1 font-medium text-ink">#{channel.id}</dd>
          </div>
          <div>
            <dt className="text-xs text-muted">优先级</dt>
            <dd className="num mt-1 font-medium text-ink">{channel.priority ?? 0}</dd>
          </div>
          <div className="sm:col-span-2">
            <dt className="text-xs text-muted">Base URL</dt>
            <dd className="mt-1 flex items-center gap-2">
              <span className="min-w-0 flex-1 font-mono text-xs break-all text-ink">{channel.base_url || '—'}</span>
              {channel.base_url && (
                <Btn size="sm" variant="ghost" icon="copy" onClick={() => void copyText(channel.base_url, ' Base URL')}>
                  复制
                </Btn>
              )}
            </dd>
          </div>
          <div className="sm:col-span-2">
            <dt className="text-xs text-muted">所属分组</dt>
            <dd className="mt-1.5 flex flex-wrap gap-1.5">
              {groups.length ? groups.map((g) => <Badge key={g}>{g}</Badge>) : <span className="text-muted">—</span>}
            </dd>
          </div>
        </dl>

        <section className="rounded-xl border border-line bg-white p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h4 className="text-sm font-semibold text-ink">支持模型（{models.length}）</h4>
            {models.length > 0 && (
              <Btn size="sm" variant="ghost" icon="copy" onClick={() => void copyText(models.join(','), '模型列表')}>
                复制全部
              </Btn>
            )}
          </div>
          {models.length > 8 && (
            <div className="mt-3">
              <input
                type="text"
                className={INPUT_CLASS}
                value={modelSearch}
                onChange={(event) => setModelSearch(event.target.value)}
                placeholder="筛选当前渠道模型…"
                aria-label="筛选当前渠道模型"
              />
            </div>
          )}
          <div className="mt-3 flex flex-wrap gap-1.5">
            {visibleModels.length ? (
              visibleModels.map((model) => (
                <span key={model} className="rounded-md border border-line bg-slate-50 px-2 py-0.5 font-mono text-xs break-all text-ink">
                  {model}
                </span>
              ))
            ) : (
              <span className="text-xs text-muted">{models.length ? '无匹配模型' : '未配置模型'}</span>
            )}
          </div>
        </section>
      </div>
    </Drawer>
  )
}

export function ChannelPage() {
  const canWrite = useCanWrite(NAV_ID)
  const feedback = useFeedback()
  const narrow = useNarrow()
  const actions = useSubmitting()
  const searchRef = useRef<HTMLInputElement>(null)

  const [stationChoice, setStationChoice] = useState('')
  const [win, setWin] = useState<StatsWindow>('3h')
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('enabled')
  const [typeFilter, setTypeFilter] = useState('all')
  const [groupFilter, setGroupFilter] = useState('all')
  const [search, setSearch] = useState('')
  const [sort, setSort] = useState<SortState | undefined>(undefined)
  const [page, setPage] = useState(1)
  const [detailId, setDetailId] = useState<number | null>(null)

  const stations = useRemote('channel:stations', (signal) => getJSON<{ stations?: Station[] | null }>('/api/stations', { signal }))
  const stationReady = stations.data !== undefined || Boolean(stations.error)
  const stationList = stations.data?.stations ?? []
  const stationOptions: Array<readonly [string, string]> = stationList.length
    ? stationList.map((item) => [item.id, item.name] as const)
    : stationReady
      ? [[FALLBACK_STATION, FALLBACK_STATION]]
      : []
  const station = stationOptions.some(([id]) => id === stationChoice) ? stationChoice : (stationOptions[0]?.[0] ?? FALLBACK_STATION)
  const stationName = stationOptions.find(([id]) => id === station)?.[1] ?? (stationReady ? station : '—')

  const listURL = withQuery(`${API}/list`, { station, window: win })
  const list = useRemote(listURL, (signal) => fetchChannelList(listURL, signal), {
    enabled: stationReady,
    scope: station,
  })

  const allRows = useMemo(() => list.data?.rows ?? [], [list.data])
  const degraded = list.data?.degraded ?? ''

  const typeNames = useMemo(() => [...new Set(allRows.map((c) => c.type_name || 'Unknown'))].sort(), [allRows])
  const activeType = typeFilter !== 'all' && typeNames.includes(typeFilter) ? typeFilter : 'all'

  const groupNames = useMemo(() => {
    const set = new Set<string>()
    for (const ch of allRows) {
      for (const g of splitCommaValues(ch.group)) set.add(g)
    }
    return [...set].sort()
  }, [allRows])
  const activeGroup = groupFilter !== 'all' && groupNames.includes(groupFilter) ? groupFilter : 'all'

  const stats = useMemo(() => {
    if (list.data === undefined) return null
    const total = allRows.length
    const on = allRows.filter((c) => c.status_raw === 1).length
    const off = total - on
    const errSum = allRows.reduce((sum, c) => sum + (c.error_count || 0), 0)
    const okKnown = allRows.some((c) => c.success_count >= 0)
    const okSum = allRows.reduce((sum, c) => sum + (c.success_count > 0 ? c.success_count : 0), 0)
    const denom = okSum + errSum
    const rate = okKnown ? (denom > 0 ? Math.round((errSum / denom) * 1000) / 10 : 0) : null
    return { total, on, off, errSum, rate }
  }, [allRows, list.data])

  const filteredRows = useMemo(() => {
    const kw = search.trim().toLowerCase()
    return allRows.filter((ch) => {
      if (statusFilter === 'enabled' && ch.status_raw !== 1) return false
      if (statusFilter === 'disabled' && ch.status_raw === 1) return false
      if (statusFilter === 'error' && !(ch.error_count > 0)) return false
      if (activeType !== 'all' && (ch.type_name || 'Unknown') !== activeType) return false
      if (activeGroup !== 'all' && !splitCommaValues(ch.group).includes(activeGroup)) return false
      if (kw) {
        const hay = `${ch.id} ${ch.name || ''} ${ch.models || ''}`.toLowerCase()
        if (!hay.includes(kw)) return false
      }
      return true
    })
  }, [allRows, statusFilter, activeType, activeGroup, search])

  const sortedRows = useMemo(
    () => (sort ? [...filteredRows].sort((a, b) => compareRows(a, b, sort)) : filteredRows),
    [filteredRows, sort],
  )

  const pages = Math.max(1, Math.ceil(sortedRows.length / PAGE_SIZE))
  const currentPage = Math.min(page, pages)
  const pageRows = sortedRows.slice((currentPage - 1) * PAGE_SIZE, currentPage * PAGE_SIZE)

  const detailChannel = detailId !== null ? (allRows.find((c) => c.id === detailId) ?? null) : null
  const winLbl = WIN_LABEL[win]
  const writeTitle = canWrite ? undefined : READONLY_TITLE
  const pending = list.loading || list.refreshing

  function changeStation(next: string) {
    setStationChoice(next)
    setDetailId(null)
    setPage(1)
  }

  function changeWindow(next: StatsWindow) {
    setPage(1)
    if (next === win) {
      void list.reload()
      return
    }
    setWin(next)
  }

  function refreshAll() {
    if (stations.error) void stations.reload()
    void list.reload()
  }

  function handleSort(key: string) {
    setSort((current) => {
      if (current?.key === key) {
        return { key, dir: current.dir === 'asc' ? 'desc' : 'asc' }
      }
      return { key, dir: DESC_DEFAULT_SORT_KEYS.has(key) ? 'desc' : 'asc' }
    })
    setPage(1)
  }

  async function confirmToggle(ch: ChannelView, kind: 'enable' | 'disable') {
    if (!canWrite) return
    const ok = await feedback.confirm(
      kind === 'disable'
        ? {
            title: '禁用渠道',
            danger: true,
            confirmText: '确认禁用',
            message: (
              <div className="space-y-2.5">
                <p>
                  确认禁用渠道 <strong className="font-semibold text-ink">{ch.name}</strong>（#{ch.id}）？禁用后该渠道立即停止接收流量。
                </p>
                <div className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
                  操作将写入主站审计日志（actor = ops 服务账号）
                </div>
              </div>
            ),
          }
        : {
            title: '恢复渠道',
            danger: false,
            confirmText: '确认恢复',
            message: (
              <div className="space-y-2.5">
                <p>
                  确认恢复渠道 <strong className="font-semibold text-ink">{ch.name}</strong>（#{ch.id}）？恢复后该渠道重新接收流量。
                </p>
                <div className="rounded-lg border border-sky-200 bg-sky-50 px-3 py-2 text-xs text-sky-800">
                  日志驱动降级的人工恢复入口（系统只自动禁用、不自动恢复）
                </div>
              </div>
            ),
          },
    )
    if (!ok) return

    await actions.run(async () => {
      try {
        await sendJSON<{ ok?: boolean; id?: number }>('POST', withQuery(`${API}/${kind}`, { station }), { id: ch.id })
        feedback.toast(`${kind === 'disable' ? '已禁用' : '已恢复'}渠道：${ch.name}`, { type: 'ok' })
        await list.reload()
      } catch (error) {
        const message = describeError(error)
        if (message) feedback.toast(`操作失败：${message}`, { type: 'err' })
      }
    })
  }

  const groupOptions: Array<readonly [string, string]> = [
    ['all', '全部分组'],
    ...groupNames.map((g) => [g, g] as const),
  ]

  const typeOptions: Array<readonly [string, string]> = [
    ['all', '全部'],
    ...typeNames.map((t) => [t, t] as const),
  ]

  const columns: Column<ChannelView>[] = [
    { key: 'id', title: 'ID', width: '72px', sortable: true },
    {
      key: 'name',
      title: '渠道名',
      mobile: 'primary',
      sortable: true,
      wrap: true,
      render: (ch) => (
        <span className="inline-flex max-w-[240px] flex-wrap items-center gap-1.5 break-words">
          <strong className="font-semibold text-ink">{ch.name}</strong>
          {ch.status_raw === 3 && (
            <span className="inline-flex rounded bg-orange-50 px-1.5 py-0.5 text-[11px] font-medium text-orange-600">自动降级</span>
          )}
        </span>
      ),
    },
    {
      key: 'type_name',
      title: '类型',
      mobile: 'secondary',
      width: '112px',
      sortable: true,
      render: (ch) => <TypeTag name={ch.type_name} />,
    },
    {
      key: 'group',
      title: '所属分组',
      wrap: true,
      render: (ch) => {
        const groups = splitCommaValues(ch.group)
        if (!groups.length) return <Badge>—</Badge>
        return (
          <span className="flex max-w-[180px] flex-col items-start gap-1">
            {groups.map((g) => (
              <Badge key={g}>{g}</Badge>
            ))}
          </span>
        )
      },
    },
    {
      key: 'status',
      title: '状态',
      mobile: 'secondary',
      width: '124px',
      sortable: true,
      render: (ch) => <StatusCell status={ch.status} />,
    },
    {
      key: 'success_count',
      title: `成功数 (${winLbl})`,
      align: 'right',
      width: '108px',
      sortable: true,
      render: (ch) =>
        ch.success_count < 0 ? <span className="text-muted">—</span> : <span className="num">{thousands(ch.success_count)}</span>,
    },
    {
      key: 'error_count',
      title: `错误数 (${winLbl})`,
      mobile: 'primary',
      align: 'right',
      width: '108px',
      sortable: true,
      render: (ch) => <ErrorCountPill value={ch.error_count} />,
    },
    {
      key: 'error_rate',
      title: `错误率 (${winLbl})`,
      mobile: 'primary',
      align: 'right',
      width: '108px',
      sortable: true,
      render: (ch) => <ErrorRatePill value={ch.error_rate} />,
    },
    {
      key: 'priority',
      title: '优先级',
      align: 'right',
      width: '76px',
      sortable: true,
      render: (ch) => <span className="num">{ch.priority ?? 0}</span>,
    },
  ]

  const rateTone = stats?.rate === null || stats?.rate === undefined ? undefined : stats.rate < 1 ? 'good' : stats.rate < 5 ? 'warn' : 'bad'
  const listError = !pending && list.error ? `加载失败：${list.error}` : undefined
  const emptyText = !list.data && listError ? '加载失败，请重试' : allRows.length > 0 ? '无匹配渠道' : '该站点暂无渠道数据'
  const countLabel =
    sortedRows.length === allRows.length ? `共 ${sortedRows.length} 个渠道` : `筛选出 ${sortedRows.length} / ${allRows.length} 个渠道`

  return (
    <>
      <PageHeader
        title="渠道管理"
        description={
          <>
            当前主站：<strong className="font-semibold text-accent">{stationName}</strong> · 请求统计来自{' '}
            <code className={CODE_CLASS}>logs</code> 按渠道聚合（成功 type=2 / 错误 type=5）
          </>
        }
      />

      {!canWrite && (
        <p className="flex items-center gap-1.5 text-xs text-muted">
          <Icon name="shield" size={14} /> 当前账号对本页只有查看权限，写操作已禁用
        </p>
      )}

      <ErrorBanner message={listError} onRetry={() => void list.reload()} />

      {!listError && degraded && (
        <div role="status" className="flex items-start gap-2.5 rounded-lg border border-amber-200 bg-amber-50 px-3.5 py-2.5 text-sm text-amber-800">
          <Icon name="alert" size={16} className="mt-0.5 shrink-0" />
          <span className="min-w-0 flex-1 break-words">{DEGRADED_MESSAGES[degraded]}</span>
        </div>
      )}

      <div className="grid grid-cols-2 gap-3 md:grid-cols-5">
        <Metric label="渠道总数" value={stats ? thousands(stats.total) : '—'} />
        <Metric label="启用中" value={stats ? thousands(stats.on) : '—'} tone="good" />
        <Metric label="已禁用" value={stats ? thousands(stats.off) : '—'} tone="bad" />
        <Metric label={`错误总数（${winLbl}）`} value={stats ? thousands(stats.errSum) : '—'} tone="warn" />
        <div className="col-span-2 md:col-span-1">
          <Metric
            label={`整体错误率（${winLbl}）`}
            value={stats && stats.rate !== null ? `${stats.rate}%` : '—'}
            tone={rateTone}
          />
        </div>
      </div>

      <section className="space-y-3 rounded-xl border border-line bg-white p-4 shadow-[0_2px_7px_#132a4610]">
        <div className="flex flex-wrap items-end gap-3">
          <Select label="站点" className="w-full sm:w-44" value={station} options={stationOptions} onChange={changeStation} />

          <Field label="搜索" className="w-full sm:min-w-[220px] sm:flex-1 md:max-w-xs">
            <span className="relative block">
              <input
                ref={searchRef}
                type="text"
                className={cx(INPUT_CLASS, search && 'pr-9')}
                value={search}
                placeholder="搜索渠道名 / ID / 模型…"
                onChange={(event) => {
                  setSearch(event.target.value)
                  setPage(1)
                }}
              />
              {search && (
                <button
                  type="button"
                  aria-label="清空搜索"
                  className="absolute top-1/2 right-1.5 flex size-7 -translate-y-1/2 items-center justify-center rounded-md text-muted hover:bg-slate-100 hover:text-ink"
                  onMouseDown={(event) => event.preventDefault()}
                  onClick={() => {
                    setSearch('')
                    setPage(1)
                    searchRef.current?.focus()
                  }}
                >
                  <Icon name="close" size={14} />
                </button>
              )}
            </span>
          </Field>

          <Select
            label="分组"
            className="w-full sm:w-40"
            value={activeGroup}
            options={groupOptions}
            onChange={(next) => {
              setGroupFilter(next)
              setPage(1)
            }}
          />

          <div className="flex w-full flex-col gap-1.5 sm:w-auto">
            <span className="text-xs font-medium text-muted">状态</span>
            <Segmented
              ariaLabel="渠道状态筛选"
              className={narrow ? 'w-full [&>button]:flex-1 [&>button]:px-2 [&>button]:py-1.5' : '[&>button]:px-3 [&>button]:py-1.5'}
              value={statusFilter}
              options={STATUS_FILTER_OPTIONS}
              onChange={(next) => {
                setStatusFilter(next)
                setPage(1)
              }}
            />
          </div>

          <div className="flex w-full flex-col gap-1.5 sm:w-auto xl:ml-auto">
            <span className="text-xs font-medium text-muted">统计窗口</span>
            <div className="flex flex-wrap items-center gap-2">
              <Segmented
                ariaLabel="统计窗口"
                className={narrow ? 'w-full [&>button]:flex-1 [&>button]:px-2 [&>button]:py-1.5' : '[&>button]:px-3 [&>button]:py-1.5'}
                value={win}
                options={WIN_OPTIONS}
                onChange={changeWindow}
              />
              <Btn icon="refresh" disabled={!stationReady || pending} onClick={refreshAll}>
                刷新
              </Btn>
              {list.refreshing && (
                <span className="inline-flex items-center gap-1.5 text-xs text-muted">
                  <span className="size-3 animate-spin rounded-full border-2 border-slate-300 border-t-accent" />
                  加载中…
                </span>
              )}
            </div>
          </div>
        </div>

        {typeNames.length > 0 && (
          <div className="flex flex-wrap items-center gap-2 border-t border-line pt-3">
            <span className="shrink-0 text-xs font-medium text-muted">类型</span>
            <Segmented
              ariaLabel="渠道类型筛选"
              className="[&>button]:px-3 [&>button]:py-1 [&>button]:text-xs"
              value={activeType}
              options={typeOptions}
              onChange={(next) => {
                setTypeFilter(next)
                setPage(1)
              }}
            />
          </div>
        )}

        {stations.error && !stations.loading && !stations.refreshing && (
          <p role="alert" className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-rose-600">
            <span className="min-w-0 break-words">
              站点列表加载失败，按 {FALLBACK_STATION} 查询：{stations.error}
            </span>
            <button type="button" className="shrink-0 font-medium text-accent hover:underline" onClick={() => void stations.reload()}>
              重试
            </button>
          </p>
        )}
      </section>

      <DataTable
        title="渠道列表"
        showCount={false}
        extra={list.data !== undefined && <span className="text-xs text-muted">{countLabel}</span>}
        rows={pageRows}
        columns={columns}
        rowKey={(ch) => String(ch.id)}
        loading={list.loading}
        empty={emptyText}
        sort={sort}
        onSort={handleSort}
        onRowClick={(ch) => setDetailId(ch.id)}
        actions={(ch) => (
          <>
            <Btn size="sm" variant="ghost" title="查看渠道 Base URL 与模型列表" onClick={() => setDetailId(ch.id)}>
              查看
            </Btn>
            {ch.status_raw === 1 ? (
              <Btn
                size="sm"
                variant="danger"
                disabled={!canWrite || actions.busy}
                title={writeTitle}
                onClick={() => void confirmToggle(ch, 'disable')}
              >
                禁用
              </Btn>
            ) : (
              <Btn
                size="sm"
                variant="primary"
                disabled={!canWrite || actions.busy}
                title={writeTitle}
                onClick={() => void confirmToggle(ch, 'enable')}
              >
                恢复
              </Btn>
            )}
          </>
        )}
        footer={
          sortedRows.length > 0 && (
            <div className="border-t border-line">
              <Pager page={currentPage} pageSize={PAGE_SIZE} total={sortedRows.length} unit="个渠道" onChange={setPage} />
            </div>
          )
        }
      />

      {detailChannel && (
        <ChannelDetailDrawer
          key={detailChannel.id}
          channel={detailChannel}
          stationName={stationName}
          winLabel={winLbl}
          canWrite={canWrite}
          busy={actions.busy}
          onToggle={(ch, kind) => void confirmToggle(ch, kind)}
          onClose={() => setDetailId(null)}
        />
      )}
    </>
  )
}
