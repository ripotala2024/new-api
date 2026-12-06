import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { useCanWrite } from '../../app/context'
import { DataTable, type Column, type SortState } from '../../components/DataTable'
import { useFeedback } from '../../components/Feedback'
import { Icon } from '../../components/Icon'
import { MobileSubnav, balanceSubnav } from '../../components/MobileSubnav'
import { Modal } from '../../components/Overlay'
import { Badge, Btn, ErrorBanner, Input, PageHeader, Pager, Select, Skeleton, cx } from '../../components/ui'
import { describeError, getJSON, sendJSON, withQuery } from '../../lib/api'
import { ago, formatDateTime, thousands } from '../../lib/format'
import { useNarrow } from '../../lib/useMediaQuery'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import type { BalanceItem, Overview, StationConfig, StationError, StationSummary } from './types'

// 用户余额监控。行为基线：docs/superpowers/specs/2026-11-29-ops-site-analytics-ui-parity/userbalance.md

const API = '/f/userbalance/api'
const NAV_ID = 'userbalance'
const PAGE_SIZE = 50
const READONLY_TITLE = '只读权限，无法操作'

type Filters = {
  station: string
  kind: string
  keyword: string
  group: string
  status: string
  onlyWatched: boolean
  onlyBelow: boolean
}

const defaultFilters: Filters = { station: '', kind: 'user', keyword: '', group: '', status: '1', onlyWatched: false, onlyBelow: false }

const kindOptions = [
  ['user', '仅用户'],
  ['token', '仅令牌'],
  ['', '用户 + 令牌'],
] as const

const statusOptions = [
  ['1', '启用'],
  ['2', '禁用'],
  ['3', '已过期'],
  ['4', '已耗尽'],
  ['', '全部'],
] as const

// 优先用后端按站点口径算好的展示文本，缺省时退回 quota 千分位（旧页 money()）。
function money(display: string | undefined, quota: number | null | undefined) {
  if (display) return display
  return thousands(quota)
}

// 汇总卡阈值行：0 或缺失为「未设」；有货币符号时两位小数，TOKENS 模式为整数。
function thresholdText(value: number | undefined, symbol: string | undefined) {
  if (!value) return '未设'
  return symbol ? `${symbol}${thousands(value, 2)}` : thousands(Math.round(value))
}

function sortValue(item: BalanceItem, key: string): number | string {
  switch (key) {
    case 'name':
      return item.name || ''
    case 'station':
      return item.station_name || ''
    case 'used':
      return item.used_quota
    case 'threshold':
      return item.effective_threshold
    case 'expire':
      return item.expired_time > 0 ? item.expired_time : Number.POSITIVE_INFINITY
    default:
      return item.unlimited ? Number.MAX_SAFE_INTEGER : item.quota
  }
}

function compareItems(a: BalanceItem, b: BalanceItem, sort: SortState) {
  const left = sortValue(a, sort.key)
  const right = sortValue(b, sort.key)
  const result = typeof left === 'string' && typeof right === 'string' ? left.localeCompare(right) : Number(left) - Number(right)
  return sort.dir === 'asc' ? result : -result
}

function itemKey(item: BalanceItem) {
  return `${item.station_id}|${item.kind}|${item.object_id}`
}

function ExpiryCell({ item }: { item: BalanceItem }) {
  if (item.kind !== 'token') return <span className="text-muted">—</span>
  if (item.expired_time === -1 || item.expired_time === 0) return <span className="text-muted">永不过期</span>
  const now = Date.now() / 1000
  const date = <span className="ml-1 text-xs text-muted">{formatDateTime(item.expired_time)}</span>
  if (item.expiry_state === 'expired' || item.expired_time < now) {
    return (
      <span>
        <span className="text-rose-600">已过期</span>
        {date}
      </span>
    )
  }
  const days = Math.floor((item.expired_time - now) / 86400)
  return (
    <span>
      <span className={cx(item.expiry_state === 'soon' && 'font-semibold text-orange-600')}>剩 {days} 天</span>
      {date}
    </span>
  )
}

function StateBadges({ item }: { item: BalanceItem }) {
  const badges: ReactNode[] = []
  if (item.state === 'below') badges.push(<Badge key="below" tone="bad">⚠ 额度不足</Badge>)
  if (item.expiry_state === 'expired') badges.push(<Badge key="expired" tone="bad">已过期</Badge>)
  else if (item.expiry_state === 'soon') badges.push(<Badge key="soon" tone="warn">临期</Badge>)
  if (!badges.length) {
    badges.push(
      item.status === 1 ? (
        <Badge key="ok" tone="good">正常</Badge>
      ) : (
        <Badge key="status">{item.status_name}</Badge>
      ),
    )
  }
  return <span className="inline-flex flex-wrap gap-1">{badges}</span>
}

function StationCard({
  summary,
  config,
  canWrite,
  onConfigure,
}: {
  summary: StationSummary
  config?: StationConfig
  canWrite: boolean
  onConfigure: () => void
}) {
  return (
    <div className="rounded-xl border border-line bg-white p-4 shadow-[0_2px_6px_#132a4609]">
      <div className="flex items-center justify-between gap-2">
        <div className="truncate font-semibold" title={summary.station_name}>
          {summary.station_name}
        </div>
        <ConfigureButton canWrite={canWrite} onClick={onConfigure} />
      </div>
      <div className="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted">
        <span>
          <b className="num text-sm text-ink">{summary.user_count}</b> 用户
        </span>
        <span>
          <b className="num text-sm text-ink">{summary.token_count}</b> 令牌
        </span>
        <span>
          <b className="num text-sm text-rose-600">{summary.below_count}</b> 额度告警
        </span>
        <span>
          <b className="num text-sm text-orange-600">{summary.expiring_count}</b> 临期
        </span>
      </div>
      <div className="mt-2 text-xs text-muted">
        用户 {thresholdText(config?.user_threshold_disp, config?.currency_symbol)} · 令牌{' '}
        {thresholdText(config?.token_threshold_disp, config?.currency_symbol)} · 临期 {config?.expiry_days || 0} 天
      </div>
      {summary.truncated && <div className="mt-2 text-xs text-amber-700">⚠ 对象数超过单轮上限，列表可能不完整</div>}
    </div>
  )
}

function StationErrorCard({ error, canWrite, onConfigure }: { error: StationError; canWrite: boolean; onConfigure: () => void }) {
  const name = error.station_name || error.station_id
  return (
    <div className="rounded-xl border border-rose-200 bg-rose-50 p-4">
      <div className="flex items-center justify-between gap-2">
        <div className="truncate font-semibold" title={name}>
          {name}
        </div>
        <ConfigureButton canWrite={canWrite} onClick={onConfigure} />
      </div>
      <div className="mt-2 text-xs break-words text-rose-700">采集失败：{error.error}</div>
    </div>
  )
}

function ConfigureButton({ canWrite, onClick }: { canWrite: boolean; onClick: () => void }) {
  return (
    <button
      type="button"
      className="shrink-0 text-xs font-medium text-accent hover:underline disabled:no-underline"
      disabled={!canWrite}
      title={canWrite ? undefined : READONLY_TITLE}
      onClick={onClick}
    >
      配置阈值
    </button>
  )
}

type ConfigTarget = { stationId: string; stationName: string }

function StationConfigModal({
  target,
  config,
  canWrite,
  onClose,
  onSaved,
}: {
  target: ConfigTarget
  config?: StationConfig
  canWrite: boolean
  onClose: () => void
  onSaved: () => void
}) {
  const feedback = useFeedback()
  const submit = useSubmitting()
  const [userThreshold, setUserThreshold] = useState(String(config?.user_threshold_disp || 0))
  const [tokenThreshold, setTokenThreshold] = useState(String(config?.token_threshold_disp || 0))
  const [expiryDays, setExpiryDays] = useState(String(config?.expiry_days || 0))
  const symbol = config?.currency_symbol

  async function save() {
    await submit.run(async () => {
      try {
        await sendJSON('PUT', `${API}/config`, {
          station_id: target.stationId,
          user_threshold: Number.parseFloat(userThreshold) || 0,
          token_threshold: Number.parseFloat(tokenThreshold) || 0,
          expiry_days: Number.parseInt(expiryDays, 10) || 0,
        })
        feedback.toast('已保存')
        onSaved()
      } catch (error) {
        const message = describeError(error)
        if (message) feedback.toast(`保存失败：${message}`, { type: 'err' })
      }
    })
  }

  return (
    <Modal
      title={`阈值配置：${target.stationName || target.stationId}`}
      onClose={onClose}
      size="sm"
      footer={
        <>
          <Btn onClick={onClose}>取消</Btn>
          <Btn variant="primary" disabled={!canWrite || submit.busy} title={canWrite ? undefined : READONLY_TITLE} onClick={() => void save()}>
            {submit.busy ? '保存中…' : '保存'}
          </Btn>
        </>
      }
    >
      <div className="space-y-4">
        <p className="text-xs text-muted">{symbol ? `阈值单位：${symbol}（显示货币）` : '阈值单位：tokens'}</p>
        <Input
          label="用户额度阈值"
          type="number"
          min={0}
          step={0.01}
          value={userThreshold}
          onChange={setUserThreshold}
          hint="用户剩余额度低于此值告警；0=不告警。按该站显示货币填（与业务站一致）"
        />
        <Input
          label="令牌额度阈值"
          type="number"
          min={0}
          step={0.01}
          value={tokenThreshold}
          onChange={setTokenThreshold}
          hint="令牌剩余额度低于此值告警；0=不告警"
        />
        <Input
          label="令牌临期提前告警（天）"
          type="number"
          min={0}
          step={1}
          value={expiryDays}
          onChange={setExpiryDays}
          hint="令牌剩余天数少于此值时告警；0=不做临期告警。永不过期的令牌不参与"
        />
      </div>
    </Modal>
  )
}

function WatchModal({
  item,
  canWrite,
  onClose,
  onChanged,
}: {
  item: BalanceItem
  canWrite: boolean
  onClose: () => void
  onChanged: () => void
}) {
  const feedback = useFeedback()
  const submit = useSubmitting()
  const [threshold, setThreshold] = useState(String(item.override_threshold_input || 0))
  const [expiryDays, setExpiryDays] = useState(String(item.override_expiry_days || 0))
  const symbol = item.currency_symbol

  async function save() {
    await submit.run(async () => {
      try {
        await sendJSON('PUT', `${API}/watches/${item.watch_id}`, {
          threshold: Number.parseFloat(threshold) || 0,
          expiry_days: Number.parseInt(expiryDays, 10) || 0,
          enabled: true,
        })
        feedback.toast('已保存')
        onChanged()
      } catch (error) {
        const message = describeError(error)
        if (message) feedback.toast(`保存失败：${message}`, { type: 'err' })
      }
    })
  }

  async function remove() {
    const ok = await feedback.confirm(`确定把「${item.name}」移出监控名单？移出后不再对它告警。`)
    if (!ok) return
    await submit.run(async () => {
      try {
        await sendJSON('DELETE', `${API}/watches/${item.watch_id}`)
        feedback.toast('已移出监控')
        onChanged()
      } catch (error) {
        const message = describeError(error)
        if (message) feedback.toast(`移出失败：${message}`, { type: 'err' })
      }
    })
  }

  const writeTitle = canWrite ? undefined : READONLY_TITLE
  return (
    <Modal
      title={`监控设置：${item.name}`}
      onClose={onClose}
      size="sm"
      footer={
        <>
          <Btn variant="danger" className="mr-auto" disabled={!canWrite || submit.busy} title={writeTitle} onClick={() => void remove()}>
            移出监控
          </Btn>
          <Btn onClick={onClose}>取消</Btn>
          <Btn variant="primary" disabled={!canWrite || submit.busy} title={writeTitle} onClick={() => void save()}>
            {submit.busy ? '保存中…' : '保存'}
          </Btn>
        </>
      }
    >
      <div className="space-y-4">
        <p className="text-xs text-muted">{symbol ? `阈值单位：${symbol}（显示货币），0=用站点默认` : '阈值单位：tokens，0=用站点默认'}</p>
        <Input
          label="覆盖额度阈值"
          type="number"
          min={0}
          step={0.01}
          value={threshold}
          onChange={setThreshold}
          hint="留空或 0 表示沿用所属站点的默认阈值。按该站显示货币填"
        />
        {item.kind === 'token' && (
          <Input
            label="覆盖临期天数"
            type="number"
            min={0}
            step={1}
            value={expiryDays}
            onChange={setExpiryDays}
            hint="留空或 0 表示沿用站点默认；仅令牌有效"
          />
        )}
      </div>
    </Modal>
  )
}

export function UserBalancePage({ embedded = false, canWriteOverride }: { embedded?: boolean; canWriteOverride?: boolean }) {
  const canWriteFromContext = useCanWrite(NAV_ID)
  const canWrite = canWriteOverride ?? canWriteFromContext
  const feedback = useFeedback()
  const narrow = useNarrow()
  const [filters, setFilters] = useState<Filters>(defaultFilters)
  const [draft, setDraft] = useState({ keyword: '', group: '' })
  const [sort, setSort] = useState<SortState>({ key: 'balance', dir: 'asc' })
  const [page, setPage] = useState(1)
  const [filtersOpen, setFiltersOpen] = useState(false)
  const [configTarget, setConfigTarget] = useState<ConfigTarget | null>(null)
  const [watchTarget, setWatchTarget] = useState<BalanceItem | null>(null)
  const [loadedAt, setLoadedAt] = useState<number | null>(null)
  const [now, setNow] = useState(() => Date.now())
  const [refreshing, setRefreshing] = useState(false)
  const actions = useSubmitting()

  const stations = useRemote('stations', (signal) => getJSON<{ stations: StationConfig[] | null }>(`${API}/stations`, { signal }))
  const overviewURL = withQuery(`${API}/overview`, {
    station: filters.station,
    kind: filters.kind,
    keyword: filters.keyword,
    group: filters.group,
    status: filters.status,
    only_watched: filters.onlyWatched ? 1 : undefined,
    only_below: filters.onlyBelow ? 1 : undefined,
  })
  const overview = useRemote(
    overviewURL,
    async (signal) => {
      const data = await getJSON<Overview>(overviewURL, { signal, cache: 'no-store' })
      setLoadedAt(Date.now())
      return data
    },
    { scope: filters.station },
  )

  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 15000)
    return () => window.clearInterval(timer)
  }, [])

  const stationConfigs = useMemo(() => {
    const map: Record<string, StationConfig> = {}
    for (const config of stations.data?.stations ?? []) map[config.station_id] = config
    return map
  }, [stations.data])

  const items = useMemo(() => overview.data?.items ?? [], [overview.data])
  const sorted = useMemo(() => [...items].sort((a, b) => compareItems(a, b, sort)), [items, sort])
  const pages = Math.max(1, Math.ceil(sorted.length / PAGE_SIZE))
  const currentPage = Math.min(page, pages)
  const pageRows = sorted.slice((currentPage - 1) * PAGE_SIZE, currentPage * PAGE_SIZE)
  const groups = useMemo(() => [...new Set(items.map((item) => item.group).filter((group): group is string => Boolean(group)))].sort(), [items])

  function applyFilters(next: Partial<Filters>) {
    setFilters((current) => ({ ...current, ...next }))
    setPage(1)
  }

  function query() {
    applyFilters({ keyword: draft.keyword.trim(), group: draft.group.trim() })
    setFiltersOpen(false)
  }

  function clearText() {
    setDraft({ keyword: '', group: '' })
    applyFilters({ keyword: '', group: '' })
  }

  async function refreshAll() {
    if (refreshing) return
    setRefreshing(true)
    try {
      await stations.reload()
      const result = await overview.reload()
      if (result.ok) feedback.toast('已刷新')
      else if (result.error) feedback.toast(`刷新失败：${result.error}`, { type: 'err' })
    } finally {
      setRefreshing(false)
    }
  }

  function afterWrite(reloadStations = false) {
    if (reloadStations) void stations.reload()
    void overview.reload()
  }

  function findItem(item: BalanceItem) {
    return items.find((candidate) => itemKey(candidate) === itemKey(item))
  }

  async function addWatch(item: BalanceItem) {
    const current = findItem(item)
    if (!current) {
      feedback.toast('对象已失效，请刷新', { type: 'err' })
      return
    }
    await actions.run(async () => {
      try {
        await sendJSON('POST', `${API}/watches`, {
          station_id: current.station_id,
          kind: current.kind,
          object_id: current.object_id,
          object_name: current.name,
          owner: current.owner || '',
        })
        feedback.toast('已加入监控')
        afterWrite()
      } catch (error) {
        const message = describeError(error)
        if (message) feedback.toast(`加入失败：${message}`, { type: 'err' })
      }
    })
  }

  async function ackWatch(item: BalanceItem) {
    const ok = await feedback.confirm('确认静默该对象当前全部告警？条件恢复后自动重置，下次再触发会重新提醒。')
    if (!ok) return
    await actions.run(async () => {
      try {
        const result = await sendJSON<{ ok?: boolean } | undefined>('POST', `${API}/ack/${item.watch_id}`)
        if (result && result.ok === false) throw new Error('操作失败')
        feedback.toast('已确认静默')
        afterWrite()
      } catch (error) {
        feedback.toast(describeError(error) || '操作失败', { type: 'err' })
      }
    })
  }

  function openWatch(item: BalanceItem) {
    const current = findItem(item)
    if (!current) {
      feedback.toast('对象已失效，请刷新', { type: 'err' })
      return
    }
    setWatchTarget(current)
  }

  const writeTitle = canWrite ? undefined : READONLY_TITLE
  const columns: Column<BalanceItem>[] = [
    {
      key: 'name',
      title: '对象',
      sortable: true,
      mobile: 'primary',
      render: (item) => (
        <div>
          <div className="font-medium">{item.name}</div>
          {item.owner && <div className="text-xs text-muted">所属 {item.owner}</div>}
        </div>
      ),
    },
    {
      key: 'kind',
      title: '类型',
      mobile: 'secondary',
      render: (item) =>
        item.kind === 'user' ? (
          <Badge className="bg-indigo-50 text-indigo-700">用户</Badge>
        ) : (
          <Badge className="bg-emerald-50 text-emerald-700">令牌</Badge>
        ),
    },
    {
      key: 'station',
      title: '站点',
      sortable: true,
      mobile: 'secondary',
      render: (item) => (
        <div>
          <div>{item.station_name}</div>
          {item.group && <div className="text-xs text-muted">{item.group}</div>}
        </div>
      ),
    },
    {
      key: 'balance',
      title: <span title="按各站显示口径换算，与用户在业务站看到的金额一致">剩余额度</span>,
      sortable: true,
      mobile: 'primary',
      align: 'right',
      render: (item) =>
        item.unlimited ? (
          <span className="text-muted">无限额度</span>
        ) : (
          <span data-balance-tone={item.state === 'below' || item.quota < 0 ? 'bad' : 'good'} className={cx('font-medium', item.state === 'below' || item.quota < 0 ? 'text-rose-600' : 'text-emerald-600')}>{money(item.balance_display, item.quota)}</span>
        ),
    },
    {
      key: 'used',
      title: '已用',
      sortable: true,
      align: 'right',
      render: (item) => money(item.used_display, item.used_quota),
    },
    {
      key: 'threshold',
      title: '生效阈值',
      sortable: true,
      render: (item) =>
        item.effective_threshold > 0 ? (
          <span>
            {money(item.threshold_display, item.effective_threshold)}
            {(item.override_threshold ?? 0) > 0 && <span className="text-muted"> (覆盖)</span>}
          </span>
        ) : (
          <span className="text-muted">未设</span>
        ),
    },
    { key: 'expire', title: '过期时间', sortable: true, render: (item) => <ExpiryCell item={item} /> },
    { key: 'state', title: '状态', mobile: 'secondary', render: (item) => <StateBadges item={item} /> },
    {
      key: 'watched',
      title: '监控',
      mobile: 'secondary',
      render: (item) => (
        <span className="inline-flex flex-wrap items-center gap-1.5">
          {item.watched ? (
            <>
              <Badge tone="warn">
                <span title="已加入告警名单">★ 已监控</span>
              </Badge>
              <Btn size="sm" disabled={!canWrite} title={writeTitle ?? '设置该对象的独立阈值，或移出监控'} onClick={() => openWatch(item)}>
                阈值…
              </Btn>
            </>
          ) : (
            <Btn size="sm" disabled={!canWrite || actions.busy} title={writeTitle} onClick={() => void addWatch(item)}>
              加入监控
            </Btn>
          )}
          {item.watched && (item.alert_sent_count ?? 0) > 0 &&
            (item.alert_acked ? (
              <Badge>
                <span title="告警已人工确认，条件恢复后自动重置">已确认</span>
              </Badge>
            ) : (
              <>
                <Badge tone="warn">
                  <span title="已发送提醒，恢复或人工确认前不再重发">已提醒</span>
                </Badge>
                <Btn
                  size="sm"
                  disabled={!canWrite || actions.busy}
                  title={writeTitle ?? '静默该对象当前全部告警，恢复后自动重置'}
                  ariaLabel="静默告警"
                  onClick={() => void ackWatch(item)}
                >
                  🔕
                </Btn>
              </>
            ))}
        </span>
      ),
    },
  ]

  const summaries = overview.data?.stations ?? []
  const stationErrors = overview.data?.errors ?? []
  const stationOptions = [['', '全部站点'] as const, ...(stations.data?.stations ?? []).map((config) => [config.station_id, config.station_name] as const)]
  const showFilters = !narrow || filtersOpen

  return (
    <>
      {!embedded && <MobileSubnav items={balanceSubnav} current={NAV_ID} />}
      {!embedded && (
        <PageHeader
          title="用户余额监控"
          description="跨全部运营站点采集用户额度与令牌额度/过期时间 · 名单内对象低于阈值或临近过期时钉钉通知 · 数据全部经官方 REST 实时拉取，不落本地表"
          extra={
            <Btn icon="refresh" title="重新拉取全部站点" disabled={refreshing} onClick={() => void refreshAll()}>
              刷新{loadedAt && <span className="text-xs font-normal text-muted">· {ago(loadedAt, now)}</span>}
            </Btn>
          }
        />
      )}

      {!canWrite && (
        <p className="flex items-center gap-1.5 text-xs text-muted">
          <Icon name="shield" size={14} /> 当前账号对本页只有查看权限，写操作已禁用
        </p>
      )}
      <ErrorBanner message={overview.error} onRetry={() => void overview.reload()} />

      {overview.loading ? (
        <div className="rounded-xl border border-line bg-white">
          <Skeleton rows={2} />
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-[repeat(auto-fill,minmax(230px,1fr))]">
          {summaries.map((summary) => (
            <StationCard
              key={summary.station_id}
              summary={summary}
              config={stationConfigs[summary.station_id]}
              canWrite={canWrite}
              onConfigure={() => setConfigTarget({ stationId: summary.station_id, stationName: summary.station_name })}
            />
          ))}
          {stationErrors.map((error) => (
            <StationErrorCard
              key={`error-${error.station_id}`}
              error={error}
              canWrite={canWrite}
              onConfigure={() => setConfigTarget({ stationId: error.station_id, stationName: error.station_name })}
            />
          ))}
          {overview.data && !summaries.length && !stationErrors.length && (
            <div className="rounded-xl border border-line bg-white p-4 text-sm text-muted">暂无站点，请先在「数据源设置」添加运营站点</div>
          )}
        </div>
      )}

      {narrow && (
        <Btn icon="settings" className="w-full" onClick={() => setFiltersOpen((open) => !open)}>
          筛选条件
        </Btn>
      )}
      {showFilters && (
        <div className="rounded-xl border border-line bg-white p-4 shadow-[0_2px_7px_#132a4610]">
          <div className="grid grid-cols-1 items-end gap-3 sm:grid-cols-2 lg:grid-cols-4 2xl:grid-cols-8">
            <Select label="站点" value={filters.station} options={stationOptions} onChange={(station) => applyFilters({ station })} />
            <Select label="类型" value={filters.kind} options={kindOptions} onChange={(kind) => applyFilters({ kind })} />
            <Input label="名称" placeholder="用户名 / 令牌名" value={draft.keyword} onChange={(keyword) => setDraft((d) => ({ ...d, keyword }))} onEnter={query} />
            <Input label="分组" placeholder="分组" list="ub-groups" value={draft.group} onChange={(group) => setDraft((d) => ({ ...d, group }))} onEnter={query} />
            <Select label="状态" value={filters.status} options={statusOptions} onChange={(status) => applyFilters({ status })} />
            <div className="flex min-h-[42px] flex-wrap items-center gap-x-4 gap-y-2 text-sm">
              <label className="inline-flex items-center gap-2">
                <input type="checkbox" checked={filters.onlyWatched} onChange={(event) => applyFilters({ onlyWatched: event.target.checked })} />
                仅已监控
              </label>
              <label className="inline-flex items-center gap-2">
                <input type="checkbox" checked={filters.onlyBelow} onChange={(event) => applyFilters({ onlyBelow: event.target.checked })} />
                仅告警
              </label>
            </div>
            <div className="flex flex-wrap items-center gap-2 2xl:col-span-2">
              <Btn variant="primary" icon="search" onClick={query}>
                查询
              </Btn>
              <Btn onClick={clearText}>清空</Btn>
              {narrow && <Btn onClick={() => setFiltersOpen(false)}>取消</Btn>}
              {overview.refreshing && (
                <span className="inline-flex items-center gap-1.5 text-xs text-muted">
                  <span className="size-3 animate-spin rounded-full border-2 border-slate-300 border-t-accent" />
                  加载中…
                </span>
              )}
            </div>
          </div>
          <datalist id="ub-groups">
            {groups.map((group) => (
              <option key={group} value={group} />
            ))}
          </datalist>
        </div>
      )}

      <DataTable
        title="监控对象"
        rows={pageRows}
        columns={columns}
        rowKey={itemKey}
        loading={overview.loading}
        empty="没有匹配的对象"
        sort={sort}
        onSort={(key) => {
          setSort((current) => (current.key === key ? { key, dir: current.dir === 'asc' ? 'desc' : 'asc' } : { key, dir: 'asc' }))
          setPage(1)
        }}
        footer={
          sorted.length > 0 && (
            <div className="border-t border-line">
              <Pager page={currentPage} pageSize={PAGE_SIZE} total={sorted.length} unit="个对象" onChange={setPage} />
            </div>
          )
        }
      />

      {configTarget && (
        <StationConfigModal
          target={configTarget}
          config={stationConfigs[configTarget.stationId]}
          canWrite={canWrite}
          onClose={() => setConfigTarget(null)}
          onSaved={() => {
            setConfigTarget(null)
            afterWrite(true)
          }}
        />
      )}
      {watchTarget && (
        <WatchModal
          item={watchTarget}
          canWrite={canWrite}
          onClose={() => setWatchTarget(null)}
          onChanged={() => {
            setWatchTarget(null)
            afterWrite()
          }}
        />
      )}
    </>
  )
}
