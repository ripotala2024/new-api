import { useEffect, useMemo, useRef, useState } from 'react'
import { useApp, useCanWrite } from '../../app/context'
import { DataTable, type Column, type SortState } from '../../components/DataTable'
import { useFeedback } from '../../components/Feedback'
import { Icon } from '../../components/Icon'
import { MobileSubnav, balanceSubnav } from '../../components/MobileSubnav'
import { Badge, Btn, ErrorBanner, PageHeader, Select, cx, type Tone } from '../../components/ui'
import { SessionExpiredError, describeError, getJSON, sendJSON, withQuery } from '../../lib/api'
import { ago, formatDateTimeSeconds } from '../../lib/format'
import { useNarrow } from '../../lib/useMediaQuery'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import { API, NAV_ID, READONLY_TITLE, failureReason, money } from './common'
import { ConfigModal } from './ConfigModal'
import { TrendDrawer, type TrendEntry } from './TrendDrawer'
import type { MonitorTarget, TargetsResponse, TestConnResult, Trend } from './types'

// 渠道余额监控。行为基线：docs/superpowers/specs/2026-11-29-ops-site-analytics-ui-parity/channel-balance.md
// view=monitor 为监控页视图：后端只返回启用站点，名称用渠道别名，地址打码。

const TARGETS_URL = withQuery(`${API}/upstream/targets`, { view: 'monitor' })
const TEST_URL = `${API}/upstream/test-connection`
const EMPTY_TEXT = '暂无被监控站点，先去「上游站点」添加'

const stateBadges: Record<string, { tone: Tone; text: string }> = {
  ok: { tone: 'good', text: '正常' },
  below: { tone: 'bad', text: '⚠ 低于阈值' },
  unknown: { tone: 'neutral', text: '未知' },
}

// 窄屏卡片没有表头，排序改用下拉；选项与可排序的表头一致。
const sortOptions = [
  ['name', '站点'],
  ['balance', '当前余额'],
  ['threshold', '阈值'],
  ['today', '今日消耗'],
  ['last7', '近7日'],
  ['month', '本月'],
  ['total', '累计'],
  ['checked', '最近检查'],
] as const

type RowNote = { text: string; tone: 'muted' | 'good' | 'bad' }

const noteTones: Record<RowNote['tone'], string> = {
  muted: 'text-slate-400',
  good: 'text-emerald-600',
  bad: 'text-rose-600',
}

// 排序取值沿用旧页 sortVal：余额为空取 -1，消耗类同样以 -1 兜底，最近检查为空取 0。
function sortValue(target: MonitorTarget, key: string): number | string {
  switch (key) {
    case 'name':
      return target.name
    case 'balance':
      return target.balance ?? -1
    case 'threshold':
      return target.threshold
    case 'today':
      return target.today_consumed ?? -1
    case 'last7':
      return target.last7_consumed ?? -1
    case 'month':
      return target.month_consumed ?? -1
    case 'total':
      return target.total_consumed ?? -1
    case 'checked':
      return target.last_checked ?? 0
    default:
      return 0
  }
}

// 重点渠道（star_marked）永远排在最前，组内再按排序键。
function compareTargets(a: MonitorTarget, b: MonitorTarget, sort: SortState) {
  if (Boolean(a.star_marked) !== Boolean(b.star_marked)) return a.star_marked ? -1 : 1
  const x = sortValue(a, sort.key)
  const y = sortValue(b, sort.key)
  if (typeof x === 'string' && typeof y === 'string') return sort.dir === 'asc' ? x.localeCompare(y) : y.localeCompare(x)
  return sort.dir === 'asc' ? Number(x) - Number(y) : Number(y) - Number(x)
}

// 「最近检查」相对时间：N秒前 / N分钟前 / N小时前 / N天前（旧页 relTime）。
function relativeTime(seconds: number, nowMs: number) {
  const diff = Math.max(0, Math.floor(nowMs / 1000) - seconds)
  if (diff < 60) return `${diff}秒前`
  if (diff < 3600) return `${Math.floor(diff / 60)}分钟前`
  if (diff < 86400) return `${Math.floor(diff / 3600)}小时前`
  return `${Math.floor(diff / 86400)}天前`
}

// 与后端 StateOf 一致：阈值 ≤0 视为未配置，恒为 ok。旧页前端在阈值为 0、余额为负时算成 below（第 10 节第 2 条，已修正）。
function stateOf(balance: number, threshold: number) {
  if (threshold <= 0) return 'ok'
  return balance < threshold ? 'below' : 'ok'
}

function omit<T>(record: Record<number, T>, id: number) {
  const next = { ...record }
  delete next[id]
  return next
}

// 行内「刷新」自带提交状态：只禁用自己，其他行与顶部刷新互不阻塞（旧页同样只置灰该按钮）。
function RowRefreshButton({ disabled, title, onRefresh }: { disabled: boolean; title: string; onRefresh: () => Promise<void> }) {
  const submit = useSubmitting()
  return (
    <Btn size="sm" disabled={disabled || submit.busy} title={title} onClick={() => void submit.run(onRefresh)}>
      刷新
    </Btn>
  )
}

export function ChannelBalancePage({ embedded = false, canWriteOverride }: { embedded?: boolean; canWriteOverride?: boolean }) {
  const canWriteFromContext = useCanWrite(NAV_ID)
  const canWrite = canWriteOverride ?? canWriteFromContext
  const { refreshToken } = useApp()
  const feedback = useFeedback()
  const narrow = useNarrow()
  const [sort, setSort] = useState<SortState>({ key: 'balance', dir: 'desc' })
  const [openId, setOpenId] = useState<number | null>(null)
  const [configTarget, setConfigTarget] = useState<MonitorTarget | null>(null)
  const [trends, setTrends] = useState<Record<number, TrendEntry>>({})
  const [notes, setNotes] = useState<Record<number, RowNote>>({})
  const [testing, setTesting] = useState<Record<number, boolean>>({})
  const [loadedAt, setLoadedAt] = useState<number | null>(null)
  const [now, setNow] = useState(() => Date.now())
  const refreshAll = useSubmitting()
  const ack = useSubmitting()

  const manualLoad = useRef(false)
  const lastTargets = useRef<MonitorTarget[]>([])
  const openRef = useRef(openId)
  openRef.current = openId
  const trendSeq = useRef(0)
  const trendTokens = useRef<Record<number, number>>({})
  const noteTimers = useRef<Record<number, number>>({})
  const initialRefreshToken = useRef(refreshToken)

  const list = useRemote('channel-balance:targets', async (signal) => {
    // 手动刷新绕过浏览器缓存（旧页 load(true) 的 cache:'no-store'），其余加载用默认缓存策略。
    const manual = manualLoad.current
    manualLoad.current = false
    const data = await getJSON<TargetsResponse>(TARGETS_URL, { signal, cache: manual ? 'no-store' : undefined })
    const targets = data?.targets ?? []
    lastTargets.current = targets
    setLoadedAt(Date.now())
    setNow(Date.now())
    return targets
  })

  // 「N分钟前」与「最近检查」每 15 秒一起重算（旧页表格里的相对时间只在重绘时更新，第 10 节第 12 条，已修正）。
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 15000)
    return () => window.clearInterval(timer)
  }, [])

  useEffect(() => {
    const timers = noteTimers.current
    return () => {
      for (const timer of Object.values(timers)) window.clearTimeout(timer)
    }
  }, [])

  // 顶栏「刷新」等同重新打开本页：趋势缓存一并作废，正在查看的站点立即重新拉取。
  useEffect(() => {
    if (refreshToken !== initialRefreshToken.current) clearTrends(openRef.current)
    // clearTrends 只读写 ref 与 setState，不依赖渲染期的值。
  }, [refreshToken])

  // 列表重新加载后站点不在了（被停用或删除），关闭它的趋势抽屉。
  useEffect(() => {
    if (openId !== null && list.data && !list.data.some((item) => item.id === openId)) setOpenId(null)
  }, [list.data, openId])

  async function loadTrend(id: number) {
    trendSeq.current += 1
    const token = trendSeq.current
    trendTokens.current[id] = token
    setTrends((current) => ({ ...current, [id]: { data: current[id]?.data, loading: true } }))
    try {
      const data = await getJSON<Trend>(`${API}/upstream/targets/${id}/trend`)
      if (trendTokens.current[id] !== token) return
      setTrends((current) => ({ ...current, [id]: { data } }))
    } catch (error) {
      if (trendTokens.current[id] !== token) return
      const message = describeError(error)
      setTrends((current) => (message ? { ...current, [id]: { error: message } } : omit(current, id)))
    }
  }

  // 清空趋势缓存（旧页 trendCache = {}）。正在查看的站点保留旧图并立即重新拉取，其余下次打开时再拉。
  function clearTrends(keepId: number | null) {
    trendTokens.current = {}
    setTrends((current) => (keepId !== null && current[keepId]?.data ? { [keepId]: { data: current[keepId].data } } : {}))
    if (keepId !== null) void loadTrend(keepId)
  }

  // 点行切换趋势：同一时间只看一个站点；成功结果缓存，再次打开不再请求，失败的下次打开重试。
  function toggleTrend(target: MonitorTarget) {
    if (openId === target.id) {
      setOpenId(null)
      return
    }
    setOpenId(target.id)
    const entry = trends[target.id]
    if (!entry || entry.error) void loadTrend(target.id)
  }

  async function loadManual() {
    manualLoad.current = true
    const result = await list.reload()
    if (result.ok) clearTrends(openRef.current)
    return result
  }

  function showNote(id: number, note: RowNote, clearAfterMs?: number) {
    window.clearTimeout(noteTimers.current[id])
    delete noteTimers.current[id]
    setNotes((current) => ({ ...current, [id]: note }))
    if (!clearAfterMs) return
    noteTimers.current[id] = window.setTimeout(() => {
      delete noteTimers.current[id]
      setNotes((current) => omit(current, id))
    }, clearAfterMs)
  }

  function markTesting(id: number, on: boolean) {
    setTesting((current) => (on ? { ...current, [id]: true } : omit(current, id)))
  }

  // 顶部「刷新」：先拉最新列表，再对启用的站点逐个顺序测余额（同一时刻只有一个请求），最后再拉一次列表。
  // 测余额结果不写库，最后一次加载显示的是库里最近一次定时采集的值（第 10 节第 1 条，保留）；
  // 行内结果按旧页的 5 秒 / 8 秒自行消失，不再被这次重新加载提前清掉。
  async function refreshAllStations() {
    await refreshAll.run(async () => {
      await loadManual()
      const stations = lastTargets.current.filter((item) => item.enabled)
      let failCount = 0
      for (let i = 0; i < stations.length; i += 1) {
        const id = stations[i].id
        markTesting(id, true)
        showNote(id, { text: `测试中 (${i + 1}/${stations.length})…`, tone: 'muted' })
        try {
          const result = await sendJSON<TestConnResult>('POST', TEST_URL, { id })
          if (result?.ok) {
            showNote(id, { text: `✓ 余额 ${money(result.balance || 0)}`, tone: 'good' }, 5000)
          } else {
            failCount += 1
            showNote(id, { text: `✗ ${result?.error || '未知错误'}`, tone: 'bad' }, 8000)
          }
        } catch (error) {
          const reason = failureReason(error)
          if (!reason) return
          failCount += 1
          showNote(id, { text: `✗ ${reason}`, tone: 'bad' }, 8000)
        } finally {
          markTesting(id, false)
        }
      }
      await loadManual()
      feedback.toast(failCount === 0 ? '已刷新，全部采集成功' : `刷新完成，${failCount} 个站点采集失败`)
    })
  }

  // 行内「刷新」：即时测该站余额。结果不写库，成功时只把余额写回本页内存里的这一行，
  // 下一次加载列表会回到库里的值（第 10 节第 2 条，保留）。
  async function refreshRow(target: MonitorTarget) {
    const id = target.id
    markTesting(id, true)
    showNote(id, { text: '刷新中…', tone: 'muted' })
    try {
      const result = await sendJSON<TestConnResult>('POST', TEST_URL, { id })
      if (!result?.ok) {
        showNote(id, { text: `✗ ${result?.error || '未知错误'}`, tone: 'bad' }, 5000)
        feedback.toast(result?.error || '刷新失败', { type: 'err' })
        return
      }
      const balance = Number(result.balance || 0)
      const checkedAt = Math.floor(Date.now() / 1000)
      list.setData((current) =>
        current?.map((item) => (item.id === id ? { ...item, balance, last_checked: checkedAt, state: stateOf(balance, item.threshold) } : item)),
      )
      setNow(Date.now())
      // 趋势缓存作废；正在查看该站点时立即重新拉取。
      delete trendTokens.current[id]
      if (openRef.current === id) void loadTrend(id)
      else setTrends((current) => omit(current, id))
      showNote(id, { text: `✓ 余额 ${money(balance)}`, tone: 'good' }, 5000)
      feedback.toast('已刷新')
    } catch (error) {
      const reason = failureReason(error)
      if (!reason) return
      showNote(id, { text: `✗ ${reason}`, tone: 'bad' }, 5000)
      feedback.toast(reason, { type: 'err' })
    } finally {
      markTesting(id, false)
    }
  }

  async function ackAlerts(target: MonitorTarget) {
    const confirmed = await feedback.confirm('确认静默该站点当前全部告警？条件恢复后自动重置，下次再触发会重新提醒。')
    if (!confirmed) return
    await ack.run(async () => {
      try {
        const result = await sendJSON<{ ok?: boolean; error?: string } | undefined>('POST', `${API}/monitor/ack/${target.id}`)
        if (!result?.ok) throw new Error(result?.error || '操作失败')
        feedback.toast('已确认静默')
        void list.reload()
      } catch (error) {
        if (error instanceof SessionExpiredError) return
        feedback.toast(describeError(error) || '操作失败', { type: 'err' })
      }
    })
  }

  function openConfig(target: MonitorTarget) {
    const current = list.data?.find((item) => item.id === target.id)
    if (!current) {
      feedback.toast('未找到该站点', { type: 'err' })
      return
    }
    setConfigTarget(current)
  }

  const rows = useMemo(() => [...(list.data ?? [])].sort((a, b) => compareTargets(a, b, sort)), [list.data, sort])
  const openTarget = openId === null ? undefined : list.data?.find((item) => item.id === openId)
  const writeTitle = canWrite ? undefined : READONLY_TITLE

  const columns: Column<MonitorTarget>[] = [
    {
      key: 'name',
      title: '站点',
      sortable: true,
      mobile: 'primary',
      wrap: true,
      className: 'min-w-44',
      render: (target) => {
        const note = notes[target.id]
        return (
          <div className="min-w-0">
            <div className="font-semibold break-words">
              {target.star_marked && (
                <span title="重点渠道" className="mr-1 text-amber-500">
                  ★
                </span>
              )}
              <button
                type="button"
                className="text-left font-semibold hover:text-accent"
                aria-haspopup="dialog"
                onClick={(event) => {
                  event.stopPropagation()
                  toggleTrend(target)
                }}
              >
                {target.name}
              </button>
            </div>
            <div className="text-[11px] font-normal text-muted">{target.base_url_masked}</div>
            {note && <div className={cx('mt-0.5 max-w-72 text-[11px] font-normal break-words', noteTones[note.tone])}>{note.text}</div>}
          </div>
        )
      },
    },
    {
      key: 'balance',
      title: '当前余额',
      sortable: true,
      mobile: 'primary',
      align: 'right',
      render: (target) => {
        if (target.balance == null) return '—'
        const warn = target.state === 'below' || target.balance < 0
        return <span data-balance-tone={warn ? 'bad' : 'good'} className={cx('text-[15px] font-semibold', warn ? 'text-rose-600' : 'text-emerald-600')}>{money(target.balance)}</span>
      },
    },
    { key: 'threshold', title: '阈值', sortable: true, align: 'right', render: (target) => money(target.threshold) },
    { key: 'today', title: '今日消耗', sortable: true, align: 'right', render: (target) => money(target.today_consumed) },
    { key: 'last7', title: '近7日', sortable: true, align: 'right', render: (target) => money(target.last7_consumed) },
    { key: 'month', title: '本月', sortable: true, align: 'right', render: (target) => money(target.month_consumed) },
    { key: 'total', title: '累计', sortable: true, align: 'right', render: (target) => money(target.total_consumed) },
    {
      key: 'checked',
      title: '最近检查',
      sortable: true,
      render: (target) =>
        target.last_checked ? (
          <span className="text-xs text-muted" title={formatDateTimeSeconds(target.last_checked)}>
            {relativeTime(target.last_checked, now)}
          </span>
        ) : (
          <span className="text-xs text-muted">—</span>
        ),
    },
    {
      key: 'state',
      title: '状态',
      mobile: 'secondary',
      render: (target) => {
        const badge = stateBadges[target.state] ?? { tone: 'neutral' as const, text: target.state }
        const alerts = target.alerts ?? []
        const hasActive = alerts.some((alert) => !alert.acked)
        return (
          <span className="inline-flex flex-wrap items-center gap-1.5">
            <Badge tone={badge.tone}>{badge.text}</Badge>
            {hasActive ? (
              // 静默按钮在可点击的行里，点击不能冒泡成「展开趋势」。
              <span onClick={(event) => event.stopPropagation()}>
                <Btn
                  size="sm"
                  disabled={!canWrite || ack.busy}
                  title={writeTitle ?? '静默该站点当前全部告警，恢复后自动重置'}
                  onClick={() => void ackAlerts(target)}
                >
                  🔕 静默
                </Btn>
              </span>
            ) : (
              alerts.length > 0 && (
                <Badge>
                  <span title="告警已人工确认，恢复后自动重置">已确认</span>
                </Badge>
              )
            )}
          </span>
        )
      },
    },
  ]

  return (
    <>
      {!embedded && <MobileSubnav items={balanceSubnav} current={NAV_ID} />}
      {!embedded && (
        <PageHeader
          title="渠道余额监控"
          description="5 分钟采集一次余额 · 低于阈值钉钉通知 · 点击行展开 7 日趋势 · 站点信息见「上游站点」页"
          extra={
            <Btn
              title={writeTitle ?? '立即重新拉取余额与消耗'}
              disabled={!canWrite || refreshAll.busy}
              onClick={() => void refreshAllStations()}
            >
              <Icon name="refresh" size={16} className={cx(refreshAll.busy && 'animate-spin')} />
              刷新
              {loadedAt !== null && <span className="text-xs font-normal text-muted">· {ago(loadedAt, now)}</span>}
            </Btn>
          }
        />
      )}

      {!canWrite && (
        <p className="flex items-center gap-1.5 text-xs text-muted">
          <Icon name="shield" size={14} /> 当前账号对本页只有查看权限，写操作已禁用
        </p>
      )}
      <ErrorBanner message={list.error} onRetry={() => void list.reload()} />

      <DataTable
        title="被监控站点"
        showCount={false}
        extra={
          <div className="flex flex-wrap items-center gap-3">
            {list.refreshing && (
              <span className="inline-flex items-center gap-1.5 text-xs text-muted">
                <span className="size-3 animate-spin rounded-full border-2 border-slate-300 border-t-accent" />
                加载中…
              </span>
            )}
            {narrow ? (
              <div className="flex items-center gap-2">
                <Select ariaLabel="排序" className="w-32" value={sort.key} options={sortOptions} onChange={(key) => setSort({ key, dir: 'asc' })} />
                <Btn size="sm" onClick={() => setSort((current) => ({ ...current, dir: current.dir === 'asc' ? 'desc' : 'asc' }))}>
                  {sort.dir === 'asc' ? '升序 ▲' : '降序 ▼'}
                </Btn>
              </div>
            ) : (
              <span className="text-xs text-muted">点击表头排序 · 点击行展开趋势</span>
            )}
          </div>
        }
        rows={rows}
        columns={columns}
        rowKey={(target) => String(target.id)}
        loading={list.loading}
        empty={list.data === undefined && list.error ? '加载失败' : EMPTY_TEXT}
        sort={sort}
        onSort={(key) => setSort((current) => (current.key === key ? { key, dir: current.dir === 'asc' ? 'desc' : 'asc' } : { key, dir: 'asc' }))}
        onRowClick={toggleTrend}
        rowClassName={(target) =>
          cx(
            !target.enabled && 'opacity-[.55]',
            testing[target.id] && '[&>td]:bg-amber-50 [&>td:first-child]:shadow-[inset_3px_0_0_#f59e0b]',
            openId === target.id && !testing[target.id] && '[&>td]:bg-teal-50',
          )
        }
        actions={(target) => (
          <>
            <RowRefreshButton disabled={!canWrite} title={writeTitle ?? '立即刷新该渠道余额'} onRefresh={() => refreshRow(target)} />
            <Btn size="sm" onClick={() => openConfig(target)}>
              配置
            </Btn>
          </>
        )}
      />

      {openTarget && <TrendDrawer target={openTarget} entry={trends[openTarget.id]} onClose={() => setOpenId(null)} />}
      {configTarget && (
        <ConfigModal
          target={configTarget}
          canWrite={canWrite}
          onClose={() => setConfigTarget(null)}
          onSaved={() => {
            setConfigTarget(null)
            void list.reload()
          }}
        />
      )}
    </>
  )
}
