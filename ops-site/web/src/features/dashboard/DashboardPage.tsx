import { useMemo, useState, type ReactNode } from 'react'
import { Btn, Empty, ErrorBanner, Metric, PageHeader, Panel, Segmented, Select, Skeleton, cx } from '../../components/ui'
import { getJSON, withQuery } from '../../lib/api'
import { useNarrow } from '../../lib/useMediaQuery'
import { useRemote, type Remote } from '../../lib/useRemote'
import { AlertTotalBadge, BalanceAlertCards, loadBalanceAlerts, type BalanceAlertsData } from './BalanceAlerts'
import { failRate, fmtNum, fmtPct, fmtRate, fmtUSD } from './format'
import { METRIC_LABEL, RankCards, RankTable, sortRank } from './Ranking'
import { InlineError } from './InlineError'
import { TrendCharts } from './Trend'
import type { Dim, KPIResult, Metric as MetricKey, Range, RankDim, RankRow, SeriesPoint, Station, UserOption } from './types'

// 渠道健康。行为基线：docs/superpowers/specs/2026-11-29-ops-site-analytics-ui-parity/dashboard.md
// 页面没有写操作，也没有轮询；站点、时间、用户、维度变化与「刷新」时重新请求。

const API = '/f/dashboard/api'
// 站点接口失败或注册表为空时，旧页按 cn 发请求（对等清单第 4、7 节）。
const FALLBACK_STATION = 'cn'
const ALL_USERS = '0'

const RANGE_OPTIONS = [
  ['today', '今日'],
  ['7d', '近7天'],
  ['30d', '近30天'],
] as const

const DIM_OPTIONS = [
  ['channel', '渠道维度'],
  ['user', '用户维度'],
  ['token', '令牌维度'],
  ['model', '模型维度'],
  ['time', '时间趋势'],
] as const

const DIM_LABEL: Record<Dim, string> = { channel: '渠道维度', user: '用户维度', token: '令牌维度', model: '模型维度', time: '时间趋势' }

const METRIC_OPTIONS = (['quota', 'calls', 'tokens', 'errors'] as const).map((key) => [key, METRIC_LABEL[key]] as const)

const DESCRIPTION = (
  <>
    多维数据分析 · 按渠道/用户/令牌/模型/时间分析调用量、消耗金额、错误率 · 数据源{' '}
    <code className="rounded bg-slate-100 px-1 py-0.5 text-xs text-ink">主站 logs 表</code>
  </>
)

// 过滤栏字段：宽屏标签在上、字段横排；窄屏一行一个字段，标签在左、控件占满其余宽度（旧页移动端「标签 | 控件」两列）。
const FIELD_ROW = 'w-full max-md:flex-row max-md:items-center max-md:gap-3 max-md:[&>span]:shrink-0'

type View = 'ranking' | 'overview' | 'alerts'

type DimData = { dim: RankDim; rows: RankRow[] } | { dim: 'time'; points: SeriesPoint[] }

type RemoteState = { error: string; loading: boolean; refreshing: boolean }

function isPending(remote: RemoteState) {
  return remote.loading || remote.refreshing
}

// 只显示已结束请求的失败；重新请求期间先隐藏，与旧页重新加载时先清空错误一致。
function failure(remote: RemoteState, prefix: string) {
  if (!remote.error || isPending(remote)) return undefined
  return `${prefix}${remote.error}`
}

// 环比：绝对值 < 0.05 为持平；上升为绿、下降为红，invert（错误数）时反过来，箭头仍按实际方向。
function Delta({ pct, invert = false }: { pct: number | undefined; invert?: boolean }) {
  const value = Number(pct) || 0
  if (Math.abs(value) < 0.05) return <span>较上周期持平</span>
  const up = value > 0
  const good = invert ? !up : up
  return <span className={good ? 'text-emerald-600' : 'text-rose-600'}>{`${up ? '↑' : '↓'} ${fmtPct(Math.abs(value))} vs 上周期`}</span>
}

function KpiTiles({ kpi }: { kpi: KPIResult | undefined }) {
  const delta = kpi?.delta ?? {}
  const hasSamples = Boolean(kpi && kpi.calls + kpi.errors > 0)
  return (
    <div className="grid grid-cols-2 gap-3 md:grid-cols-5" data-testid="kpis">
      <Metric label="总调用次数" value={kpi ? fmtNum(kpi.calls) : '—'} small={kpi && <Delta pct={delta.calls} />} />
      <Metric label="总 Token" value={kpi ? fmtNum(kpi.tokens) : '—'} small={kpi && <Delta pct={delta.tokens} />} />
      <Metric label="总消耗" value={kpi ? fmtUSD(kpi.quota_usd) : '—'} small={kpi && <Delta pct={delta.quota} />} />
      {/* 成功率取服务端 success_rate；没有样本时与失败率一样显示「—」（旧页成功率显示 0.0%）。 */}
      <Metric
        label="成功率"
        tone="good"
        value={kpi && hasSamples ? fmtPct(kpi.success_rate * 100) : '—'}
        small={kpi && `失败率 ${fmtRate(failRate(kpi.calls, kpi.errors))}`}
      />
      <div className="col-span-2 md:col-span-1">
        <Metric label="错误数" tone="bad" value={kpi ? fmtNum(kpi.errors) : '—'} small={kpi && <Delta pct={delta.errors} invert />} />
      </div>
    </div>
  )
}

export function DashboardPage() {
  const narrow = useNarrow()
  const [stationChoice, setStationChoice] = useState('')
  const [range, setRange] = useState<Range>('today')
  const [user, setUser] = useState({ id: ALL_USERS, label: '全部用户' })
  const [dim, setDim] = useState<Dim>('channel')
  const [metric, setMetric] = useState<MetricKey>('quota')
  const [view, setView] = useState<View>('ranking')
  const [drill, setDrill] = useState<{ source: RankRow[]; key: string } | null>(null)

  // 站点下拉默认选列表首项（不读注册表默认站）。接口失败或列表为空时按 cn 查询，下拉显示 cn 而不是空白。
  const stations = useRemote('dashboard:stations', (signal) => getJSON<{ stations?: Station[] | null }>('/api/stations', { signal }))
  const stationReady = stations.data !== undefined || Boolean(stations.error)
  const stationList = stations.data?.stations ?? []
  const stationOptions: Array<readonly [string, string]> = stationList.length
    ? stationList.map((item) => [item.id, item.name] as const)
    : stationReady
      ? [[FALLBACK_STATION, FALLBACK_STATION]]
      : []
  const station = stationOptions.some(([id]) => id === stationChoice) ? stationChoice : (stationOptions[0]?.[0] ?? FALLBACK_STATION)

  const usersURL = withQuery(`${API}/users`, { station, range, n: 200 })
  const users = useRemote(usersURL, (signal) => getJSON<{ users?: UserOption[] | null }>(usersURL, { signal }), { enabled: stationReady, scope: station })

  const kpiURL = withQuery(`${API}/kpi`, { station, range, user_id: user.id })
  const kpi = useRemote(kpiURL, (signal) => getJSON<KPIResult>(kpiURL, { signal }), { enabled: stationReady, scope: station })

  // 余额告警不受时间与用户影响，但旧页切这两项时也会重新请求（第 10 节第 15 条，保持不变），所以 key 带上它们。
  const watchesURL = withQuery('/f/userbalance/api/watches', { station })
  // 加载函数读取上一次结果：某一侧刷新失败时沿用旧列表并提示，而不是整卡变成「暂不可用」。
  const balance: Remote<BalanceAlertsData> = useRemote(
    `${watchesURL}|${range}|${user.id}`,
    (signal) => loadBalanceAlerts(watchesURL, signal, balance.data),
    { enabled: stationReady, scope: station },
  )

  // 排行与趋势共用一个请求槽：切换维度后，上一个维度晚到的响应被丢弃。
  const dimURL =
    dim === 'time'
      ? withQuery(`${API}/series`, { station, range, user_id: user.id })
      : withQuery(`${API}/rank`, { station, dim, range, user_id: user.id, n: 50 })
  const dimData = useRemote(
    dimURL,
    async (signal): Promise<DimData> => {
      if (dim === 'time') {
        const data = await getJSON<{ points?: SeriesPoint[] | null }>(dimURL, { signal })
        return { dim, points: data?.points ?? [] }
      }
      const data = await getJSON<{ rows?: RankRow[] | null }>(dimURL, { signal })
      return { dim, rows: data?.rows ?? [] }
    },
    { enabled: stationReady, scope: station },
  )

  // 只展示当前维度的数据：切维度后旧维度的排行不会出现在新维度标题下（第 10 节第 6 条）。
  const current = dimData.data && dimData.data.dim === dim ? dimData.data : undefined
  const rankSource = current && 'rows' in current ? current : undefined
  const rankRows = useMemo(() => (rankSource ? sortRank(rankSource.rows, metric) : []), [rankSource, metric])
  // 下钻面板跟随数据：重新加载、切指标或维度后关闭。
  const drillKey = drill && rankSource && drill.source === rankSource.rows ? drill.key : null

  const userOptions: Array<readonly [string, string]> = [
    [ALL_USERS, '全部用户'],
    ...(users.data?.users ?? []).map((item) => [String(item.user_id), item.username || `#${item.user_id}`] as const),
  ]
  // 切时间或站点后原选中用户可能不在新列表里，过滤条件仍然生效：保留该选项，下拉不再显示空白（第 10 节第 7 条）。
  if (!userOptions.some(([id]) => id === user.id)) userOptions.push([user.id, `${user.label}（不在当前列表）`])

  const anyPending = [users, kpi, balance, dimData].some(isPending)

  function refreshAll() {
    void users.reload()
    void kpi.reload()
    void balance.reload()
    void dimData.reload()
  }

  // 点击已选中的时间也会重新加载（旧页行为）。
  function changeRange(next: Range) {
    if (next === range) {
      refreshAll()
      return
    }
    setRange(next)
  }

  function changeUser(id: string) {
    // 「不在当前列表」的选项只会是当前值，选中它不算变化，避免把带后缀的文字记成用户名。
    if (id === user.id) return
    const label = userOptions.find(([value]) => value === id)?.[1] ?? id
    setUser({ id, label })
  }

  // 点击已选中的维度也会重新加载（旧页行为）。
  function changeDim(next: Dim) {
    setDrill(null)
    if (next === dim) {
      void dimData.reload()
      return
    }
    setDim(next)
  }

  function changeMetric(next: MetricKey) {
    setDrill(null)
    setMetric(next)
  }

  function onDrill(key: string | null) {
    setDrill(key && rankSource ? { source: rankSource.rows, key } : null)
  }

  const dimError = failure(dimData, dim === 'time' ? '趋势加载失败：' : '排行加载失败：')
  const dimErrorBanner = dimError && <ErrorBanner message={dimError} onRetry={() => void dimData.reload()} />
  let dimBody: ReactNode
  if (!current) {
    dimBody = dimErrorBanner ? <div className="p-4">{dimErrorBanner}</div> : <Skeleton rows={4} />
  } else {
    let content: ReactNode
    if ('points' in current) content = <TrendCharts points={current.points} range={range} />
    else if (!rankRows.length) content = <Empty text="该范围暂无数据" />
    else if (narrow) content = <RankCards rows={rankRows} dim={current.dim} metric={metric} drillKey={drillKey} onDrill={onDrill} />
    else content = <RankTable rows={rankRows} dim={current.dim} metric={metric} drillKey={drillKey} onDrill={onDrill} />
    dimBody = (
      <>
        {dimErrorBanner && <div className="px-4 pt-4">{dimErrorBanner}</div>}
        {content}
      </>
    )
  }

  const ranking = (
    <div className="space-y-4">
      <Segmented
        ariaLabel="分析维度"
        className="max-md:flex-nowrap max-md:overflow-x-auto max-md:[scrollbar-width:none] [&>button]:shrink-0 max-md:[&>button]:min-h-10"
        value={dim}
        options={DIM_OPTIONS}
        onChange={changeDim}
      />
      <Panel
        title={`${DIM_LABEL[dim]} · ${dim === 'time' ? '按天' : '排行'}`}
        extra={
          dim !== 'time' && (
            <Segmented
              ariaLabel="排行指标"
              className={narrow ? 'w-full [&>button]:min-h-9 [&>button]:flex-1 [&>button]:px-2' : '[&>button]:py-1.5'}
              value={metric}
              options={METRIC_OPTIONS}
              onChange={changeMetric}
            />
          )
        }
      >
        {dimBody}
      </Panel>
    </div>
  )

  const viewOptions = [
    ['ranking', '排行榜'],
    ['overview', '概览'],
    [
      'alerts',
      <span className="inline-flex items-center gap-1.5">
        告警
        <AlertTotalBadge data={balance.data} />
      </span>,
    ],
  ] as const

  return (
    <>
      <PageHeader title="渠道健康" description={narrow ? undefined : DESCRIPTION} />

      {/* 窄屏分区（旧页 #dashViewTabs）：只切换显隐，不发请求、不改地址；「告警」上带告警总数。 */}
      {narrow && (
        <div className="sticky top-14 z-10">
          <Segmented
            ariaLabel="渠道健康视图"
            className="w-full flex-nowrap shadow-[0_2px_6px_#132a4609] [&>button]:min-h-10 [&>button]:flex-auto [&>button]:px-2"
            value={view}
            options={viewOptions}
            onChange={setView}
          />
        </div>
      )}

      <div className="rounded-xl border border-line bg-white p-4 shadow-[0_2px_7px_#132a4610]" data-testid="dash-filter">
        <div className="flex flex-wrap items-end gap-3">
          <Select label="站点" className={cx(FIELD_ROW, 'md:w-48')} value={station} options={stationOptions} onChange={setStationChoice} />
          <div className={cx(FIELD_ROW, 'flex flex-col gap-1.5 md:w-auto')}>
            <span className="text-xs font-medium text-muted">时间</span>
            <Segmented
              ariaLabel="时间"
              className={narrow ? 'w-full [&>button]:flex-1 [&>button]:py-1.5' : '[&>button]:py-1.5'}
              value={range}
              options={RANGE_OPTIONS}
              onChange={changeRange}
            />
          </div>
          <Select label="用户" className={cx(FIELD_ROW, 'md:w-56')} value={user.id} options={userOptions} onChange={changeUser} />
          {/* 窄屏与控件列对齐：标签两个汉字（2 × 0.75rem）加间距 0.75rem。 */}
          <div className="flex min-h-[42px] items-center gap-3 max-md:pl-9">
            <Btn icon="refresh" disabled={!stationReady} onClick={refreshAll}>
              刷新
            </Btn>
            {anyPending && (
              <span className="inline-flex items-center gap-1.5 text-xs text-muted">
                <span className="size-3 animate-spin rounded-full border-2 border-slate-300 border-t-accent" />
                加载中…
              </span>
            )}
          </div>
        </div>
        {/* 旧页这两项失败时静默（站点只剩 cn、用户下拉保留旧选项）；这里给出原因与重试，取值规则不变。 */}
        <InlineError
          className="mt-3"
          message={failure(stations, `站点列表加载失败，按 ${FALLBACK_STATION} 查询：`)}
          onRetry={() => void stations.reload()}
        />
        <InlineError className="mt-3" message={failure(users, '用户列表加载失败：')} onRetry={() => void users.reload()} />
      </div>

      {/* KPI 错误在过滤栏下方，窄屏三个分区都能看到（旧页显示在过滤栏）。 */}
      <ErrorBanner message={failure(kpi, 'KPI 加载失败：')} onRetry={() => void kpi.reload()} />

      {(!narrow || view === 'overview') && <KpiTiles kpi={kpi.data} />}
      {(!narrow || view === 'alerts') && (
        <BalanceAlertCards data={balance.data} pending={isPending(balance)} onRetry={() => void balance.reload()} />
      )}
      {(!narrow || view === 'ranking') && ranking}
    </>
  )
}
