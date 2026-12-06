import { useEffect, useRef, useState, type Dispatch, type KeyboardEvent, type MouseEvent, type SetStateAction } from 'react'
import { useApp, useCanWrite } from '../../app/context'
import { useFeedback } from '../../components/Feedback'
import { Modal } from '../../components/Overlay'
import { Icon } from '../../components/Icon'
import { MobileSubnav, errorSubnav } from '../../components/MobileSubnav'
import { Badge, Btn, Empty, ErrorBanner, Field, Metric, PageHeader, Pager, Panel, Segmented, Select, Skeleton } from '../../components/ui'
import { describeError, getJSON, sendJSON, withQuery } from '../../lib/api'
import { useNarrow } from '../../lib/useMediaQuery'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import { API, NAV_ID, PAGE_SIZE, READONLY_TITLE, detailRoute } from './api'
import { dtToSec, fmtShort } from './format'
import { Duration, HandleModal, LiveBadge, ReadonlyNote, StatusBadge, useReopenEvent } from './shared'
import type { ErrEvent, Overview, Paged, Station } from './types'

// 报错监控列表页。行为基线：docs/superpowers/specs/2026-11-29-ops-site-analytics-ui-parity/errmon.md 第一部分。

// 筛选输入框的当前值。与旧页一样，每次查询（胶囊、查询、回车、翻页、处置后刷新）都读取全部输入框的当前值。
export type ListForm = { station: string; code: string; start: string; end: string; request: string }

// 最近一次发起查询时的条件快照；seq 让「查询」在条件不变时也重新请求。
export type ListQuery = ListForm & { status: string; page: number; seq: number }

// 由 ErrmonPage 持有：进入事件详情再返回时筛选与页码不丢。
export type ListState = { form: ListForm; query: ListQuery }

// 默认只看未处理；「重置」也回到这个值。
const DEFAULT_STATUS = 'unhandled'
const emptyForm: ListForm = { station: '', code: '', start: '', end: '', request: '' }

export const initialListState: ListState = { form: emptyForm, query: { ...emptyForm, status: DEFAULT_STATUS, page: 1, seq: 0 } }

const statusOptions = [
  ['unhandled', '未处理'],
  ['', '全部'],
  ['handled', '已处理'],
  ['ignored', '不需要处理'],
] as const

const inputClass = 'w-full rounded-lg border border-line bg-white py-2.5 pr-9 pl-3 text-sm'

// 带「×」清空键的输入框（旧外壳 OpsClearable）：有值才显示，点击清空并立即查询一次。
function ClearableInput({
  label,
  value,
  onChange,
  onClear,
  onEnter,
  type = 'text',
  placeholder,
  title,
  inputMode,
  className,
}: {
  label: string
  value: string
  onChange: (value: string) => void
  onClear: () => void
  onEnter?: () => void
  type?: string
  placeholder?: string
  title?: string
  inputMode?: 'numeric'
  className?: string
}) {
  const input = useRef<HTMLInputElement>(null)
  return (
    <Field label={label} className={className}>
      <span className="relative block">
        <input
          ref={input}
          className={inputClass}
          type={type}
          value={value}
          placeholder={placeholder}
          title={title}
          inputMode={inputMode}
          onChange={(event) => onChange(event.target.value)}
          onKeyDown={onEnter ? (event) => { if (event.key === 'Enter') onEnter() } : undefined}
        />
        {value && (
          <button
            type="button"
            aria-label={`清空${placeholder || '输入'}`}
            className="absolute top-1/2 right-1.5 flex size-6 -translate-y-1/2 items-center justify-center rounded-full text-slate-400 hover:bg-slate-100 hover:text-ink"
            onMouseDown={(event) => event.preventDefault()}
            onClick={() => {
              onClear()
              input.current?.focus()
            }}
          >
            <Icon name="close" size={14} />
          </button>
        )}
      </span>
    </Field>
  )
}

function EventCard({
  ev,
  canWrite,
  reopenBusy,
  onOpen,
  onHandle,
  onReopen,
}: {
  ev: ErrEvent
  canWrite: boolean
  reopenBusy: boolean
  onOpen: () => void
  onHandle: () => void
  onReopen: () => void
}) {
  // 有文本选区说明在划词复制（例如 request_id），不当作点击。
  function openUnlessSelecting() {
    if (String(window.getSelection() ?? '').length > 0) return
    onOpen()
  }

  // 只响应卡片自身获得焦点时的回车/空格，卡内按钮的键盘操作不跳转。
  function onKeyDown(event: KeyboardEvent<HTMLElement>) {
    if (event.target !== event.currentTarget || (event.key !== 'Enter' && event.key !== ' ')) return
    event.preventDefault()
    onOpen()
  }

  const writeTitle = canWrite ? undefined : READONLY_TITLE
  const unhandled = ev.status === 'unhandled'
  const triggerUser = [ev.username, ev.token_name].filter(Boolean).join(' · ')
  const info = [
    ['触发用户', triggerUser],
    ['影响令牌', `${ev.token_count} 个`],
    ['请求模型', ev.model_name],
    ['影响用户', `${ev.user_count} 个`],
  ] as const

  return (
    <article
      role="link"
      tabIndex={0}
      title="点击查看详情"
      data-event={ev.id}
      onClick={openUnlessSelecting}
      onKeyDown={onKeyDown}
      className="flex cursor-pointer overflow-hidden rounded-xl border border-line bg-white shadow-[0_2px_7px_#132a4610] transition hover:border-rose-200 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-teal-600"
    >
      <div className="w-1 shrink-0 bg-rose-500" aria-hidden="true" />
      <div className="min-w-0 flex-1 p-4">
        <div className="flex flex-col gap-3 md:flex-row md:gap-5">
          <div className="min-w-0 flex-1 space-y-2.5">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-semibold break-all">
                {ev.channel_name || '未记录渠道'}
                {ev.channel_id ? <span className="ml-1 text-xs font-normal text-muted">(#{ev.channel_id})</span> : null}
              </span>
              <Badge>{ev.station_id}</Badge>
              <StatusBadge status={ev.status} />
              {ev.user_count > 1 && <Badge tone="info">影响 {ev.user_count} 个用户</Badge>}
            </div>
            <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted">
              <span>
                事件ID <b className="font-mono font-semibold text-ink">{ev.id}</b>
              </span>
              <span>
                影响调用 <b className="num font-semibold text-ink">{ev.call_count}</b>
              </span>
              <span>
                累计报错 <b className="num font-semibold text-rose-600">{ev.log_count}</b>
              </span>
            </div>
            {(ev.first_request_id || ev.first_upstream_request_id) && (
              <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted">
                <span className="inline-flex min-w-0 items-center gap-1">
                  请求ID
                  <b className="max-w-[260px] truncate font-mono font-medium text-ink" title={ev.first_request_id}>
                    {ev.first_request_id || '—'}
                  </b>
                </span>
                {ev.first_upstream_request_id && (
                  <span className="inline-flex min-w-0 items-center gap-1">
                    上游
                    <b className="max-w-[260px] truncate font-mono font-medium text-ink" title={ev.first_upstream_request_id}>
                      {ev.first_upstream_request_id}
                    </b>
                  </span>
                )}
                {ev.call_count > 1 && <span>等 {ev.call_count} 个请求</span>}
              </div>
            )}
            <dl className="grid grid-cols-2 gap-x-4 gap-y-2 md:grid-cols-4">
              {info.map(([label, value]) => (
                <div key={label} className="min-w-0">
                  <dt className="text-[11px] text-muted">{label}</dt>
                  <dd className="truncate text-sm" title={value || '-'}>
                    {value || '-'}
                  </dd>
                </div>
              ))}
            </dl>
            <div className="flex gap-3 rounded-lg border border-rose-100 bg-rose-50/60 p-3">
              <div className="num shrink-0 text-xl leading-none font-bold text-rose-600">{ev.status_code || '—'}</div>
              <div className="max-h-[60px] min-w-0 flex-1 overflow-hidden font-mono text-xs leading-5 break-all text-slate-700">
                {ev.first_content || '（无报错内容）'}
              </div>
            </div>
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted md:w-44 md:flex-col md:items-end md:gap-y-1.5 md:text-right">
            <div className="num">首次 {fmtShort(ev.first_seen)}</div>
            <div className="num">最近 {fmtShort(ev.last_seen)}</div>
            <div>
              持续{' '}
              <span className="num font-semibold text-ink">
                <Duration event={ev} />
              </span>
            </div>
            <LiveBadge status={ev.status} />
          </div>
        </div>
        <div className="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-line pt-3">
          <div className="min-w-0 flex-1">
            {ev.resolution && (
              <span className="block truncate text-xs text-muted" title={ev.resolution}>
                {ev.status === 'handled' ? '处理方案：' : '原因：'}
                {ev.resolution}
              </span>
            )}
          </div>
          <div className="flex shrink-0 flex-wrap gap-2" onClick={(event: MouseEvent) => event.stopPropagation()}>
            {unhandled ? (
              <Btn size="sm" variant="primary" disabled={!canWrite} title={writeTitle} onClick={onHandle}>
                处理
              </Btn>
            ) : (
              <Btn size="sm" disabled={!canWrite || reopenBusy} title={writeTitle} onClick={onReopen}>
                改回未处理
              </Btn>
            )}
            <Btn size="sm" onClick={onOpen}>
              查看详情
              <Icon name="arrow" size={14} />
            </Btn>
          </div>
        </div>
      </div>
    </article>
  )
}

type ErrmonConfig = {
  retention_days: number
  realert_window_min: number
  realert_min_logs: number
  updated_at: number
  updated_by: string
}

function RetentionModal({ days, canWrite, onClose, onSaved }: { days: number; canWrite: boolean; onClose: () => void; onSaved: () => void }) {
  const [draft, setDraft] = useState(String(days))
  const [error, setError] = useState('')
  const submit = useSubmitting()
  const feedback = useFeedback()

  async function save() {
    const value = Number(draft)
    if (!Number.isInteger(value) || value < 1 || value > 365) {
      setError('保留天数需在 1–365 之间')
      return
    }
    if (value < days && !(await feedback.confirm({
      title: '缩短数据保留期',
      message: '下一次自动清理将永久删除超出新保留期的本地历史报错日志和已过期事件，确认保存？',
      confirmText: '确认保存',
      danger: true,
    }))) return
    await submit.run(async () => {
      setError('')
      try {
        await sendJSON('PUT', `${API}/config`, { retention_days: value })
        feedback.toast('保留期已保存，下次清理生效', { type: 'ok' })
        onSaved()
      } catch (err) {
        setError(describeError(err))
      }
    })
  }

  return (
    <Modal title="报错监控 · 数据保留" size="sm" onClose={onClose} footer={<>
      <Btn onClick={onClose}>取消</Btn>
      <Btn variant="primary" disabled={!canWrite || submit.busy} onClick={() => void save()}>{submit.busy ? '保存中…' : '保存'}</Btn>
    </>}>
      <div className="space-y-3">
        <Field label="本地日志保留天数（1–365）">
          <input className={inputClass} type="number" min={1} max={365} step={1} value={draft} onChange={(event) => setDraft(event.target.value)} />
        </Field>
        <p className="text-xs leading-relaxed text-muted">默认 7 天。服务启动及每小时自动清理，仍有有效日志的事件保留。不影响源站或扣费异常的数据。</p>
        {error && <p role="alert" className="text-sm text-rose-600">{error}</p>}
      </div>
    </Modal>
  )
}

function RealertModal({
  config,
  operator,
  canWrite,
  onClose,
  onSaved,
}: {
  config: ErrmonConfig
  operator: string
  canWrite: boolean
  onClose: () => void
  onSaved: () => void
}) {
  const [windowMin, setWindowMin] = useState(String(config.realert_window_min || 0))
  const [minLogs, setMinLogs] = useState(String(config.realert_min_logs || 0))
  const [error, setError] = useState('')
  const submit = useSubmitting()
  const feedback = useFeedback()

  async function save() {
    const win = Number(windowMin || 0)
    const cnt = Number(minLogs || 0)
    if (!Number.isInteger(win) || !Number.isInteger(cnt)) {
      setError('请输入整数')
      return
    }
    if ((win === 0) !== (cnt === 0)) {
      setError('两项需同时填写；都填 0 表示关闭')
      return
    }
    if (win !== 0 && (win < 1 || win > 1440)) {
      setError('统计窗口需在 1–1440 分钟之间（两项均填 0 表示关闭）')
      return
    }
    if (cnt !== 0 && (cnt < 1 || cnt > 100000)) {
      setError('新增报错条数需在 1–100000 之间（两项均填 0 表示关闭）')
      return
    }
    await submit.run(async () => {
      setError('')
      try {
        await sendJSON('PUT', `${API}/config`, {
          realert_window_min: win,
          realert_min_logs: cnt,
          operator,
        })
        feedback.toast(win > 0 ? '已保存，下一轮轮询生效' : '已关闭再次告警', { type: 'ok' })
        onSaved()
      } catch (err) {
        setError(describeError(err))
      }
    })
  }

  return (
    <Modal title="通知设置 · 再次告警" size="sm" onClose={onClose} footer={<>
      <Btn onClick={onClose}>取消</Btn>
      <Btn variant="primary" disabled={!canWrite || submit.busy} onClick={() => void save()}>{submit.busy ? '保存中…' : '保存'}</Btn>
    </>}>
      <div className="space-y-3">
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Field label="统计窗口（分钟，0–1440）">
            <input className={inputClass} type="number" min={0} max={1440} step={1} value={windowMin} onChange={(event) => setWindowMin(event.target.value)} />
          </Field>
          <Field label="新增报错达到（条，0–100000）">
            <input className={inputClass} type="number" min={0} max={100000} step={1} value={minLogs} onChange={(event) => setMinLogs(event.target.value)} />
          </Field>
        </div>
        <p className="text-xs leading-relaxed text-muted">
          事件首次告警后若一直未处置，新报错会持续合并进该事件。上次提醒之后，在最近「统计窗口」分钟内新合并的报错达到设定条数，即再次发送钉钉告警。两项都填 0 表示关闭（每个事件只告警一次）。保存后下一轮轮询立即生效。
        </p>
        <p className="text-xs text-muted">
          {config.updated_at
            ? `上次修改：${new Date(config.updated_at * 1000).toLocaleString('zh-CN')}${config.updated_by ? ` · ${config.updated_by}` : ''}`
            : '尚未设置，当前为关闭（每个事件只告警一次）'}
        </p>
        {error && <p role="alert" className="text-sm text-rose-600">{error}</p>}
      </div>
    </Modal>
  )
}

export function ErrmonList({
  state,
  onChange,
  embedded = false,
  canWriteOverride,
}: {
  state: ListState
  onChange: Dispatch<SetStateAction<ListState>>
  embedded?: boolean
  canWriteOverride?: boolean
}) {
  const { navigate, me } = useApp()
  const canWriteFromContext = useCanWrite(NAV_ID)
  const canWrite = canWriteOverride ?? canWriteFromContext
  const narrow = useNarrow()
  const [filtersOpen, setFiltersOpen] = useState(false)
  const [handleId, setHandleId] = useState<number | null>(null)
  const { form, query } = state
  const [retentionOpen, setRetentionOpen] = useState(false)
  const [realertOpen, setRealertOpen] = useState(false)
  const retention = useRemote('errmon-retention', (signal) => getJSON<ErrmonConfig>(`${API}/config`, { signal }))

  // 业务站列表用 errmon 自己的接口（不含主站）；失败时静默，只保留「全部」。
  const stations = useRemote('errmon-stations', (signal) => getJSON<{ stations: Station[] | null }>(`${API}/stations`, { signal }))
  const stationsSettled = stations.data !== undefined || Boolean(stations.error)

  const from = dtToSec(query.start)
  const to = dtToSec(query.end)
  // 开始晚于结束时不发请求，直接提示区间填反了。
  const rangeInvalid = from > 0 && to > 0 && from > to
  const eventsURL = withQuery(`${API}/events`, {
    p: query.page,
    page_size: PAGE_SIZE,
    station: query.station,
    status_code: query.code,
    request_id: query.request,
    last_from: from || undefined,
    // 输入框精度到分钟，结束端补到该分钟最后一秒。
    last_to: to ? to + 59 : undefined,
    // 按请求 ID 反查是精确定位，命中的事件可能已处置，故不叠加状态过滤。
    status: query.request ? undefined : query.status,
  })
  // 初次进入先等站点列表返回再查列表（旧页加载顺序 stations → events → overview）。
  const events = useRemote(`${eventsURL}#${query.seq}`, (signal) => getJSON<Paged<ErrEvent>>(eventsURL, { signal }), {
    enabled: stationsSettled && !rangeInvalid,
    scope: query.station,
  })

  // KPI 只受站点影响，在每次列表请求成功后刷新；失败静默，保留旧值。
  const overviewURL = withQuery(`${API}/overview`, { station: query.station })
  const overview = useRemote(overviewURL, (signal) => getJSON<Overview>(overviewURL, { signal }), { enabled: false })
  const reloadOverview = overview.reload
  useEffect(() => {
    if (events.data) void reloadOverview()
  }, [events.data, reloadOverview])

  function setDraft(fields: Partial<ListForm>) {
    onChange((current) => ({ ...current, form: { ...current.form, ...fields } }))
  }

  function apply(next: Partial<ListForm> & { status?: string; page?: number } = {}) {
    const { status, page, ...fields } = next
    onChange((current) => {
      const nextForm = { ...current.form, ...fields }
      return {
        form: nextForm,
        query: {
          ...nextForm,
          request: nextForm.request.trim(),
          status: status ?? current.query.status,
          page: page ?? 1,
          seq: current.query.seq + 1,
        },
      }
    })
  }

  function reset() {
    onChange((current) => ({ form: emptyForm, query: { ...emptyForm, status: DEFAULT_STATUS, page: 1, seq: current.query.seq + 1 } }))
  }

  // 「查询」按钮与回车：第 1 页，读取全部输入框；窄屏顺手收起筛选区。
  function runQuery() {
    apply()
    setFiltersOpen(false)
  }

  // 处置或改回成功后按当前显示的页重新加载列表（翻页失败时显示的仍是上一次成功的页）。
  const afterWrite = () => apply({ page: events.data?.page ?? query.page })
  const reopen = useReopenEvent(afterWrite)

  const ov = overview.data
  const items = events.data?.items ?? []
  const stationOptions = [['', '全部'] as const, ...(stations.data?.stations ?? []).map((station) => [station.id, station.name || station.id] as const)]
  const activeFilters = [query.station, query.code, query.start, query.end, query.request].filter(Boolean).length
  const showFields = !narrow || filtersOpen

  let list
  if (rangeInvalid) {
    list = (
      <Panel>
        <Empty icon="clock" text="开始时间晚于结束时间，请调整筛选区间。" />
      </Panel>
    )
  } else if (!events.data) {
    list = events.error ? null : (
      <div className="space-y-3">
        {[0, 1].map((index) => (
          <Panel key={index}>
            <Skeleton rows={4} />
          </Panel>
        ))}
      </div>
    )
  } else if (!items.length) {
    list = (
      <Panel>
        <Empty icon="inbox" text="暂无报错事件。业务站每分钟采集一次，新发生的报错将自动出现在这里。" />
      </Panel>
    )
  } else {
    list = (
      <div className="space-y-2.5">
        {items.map((ev) => (
          <EventCard
            key={ev.id}
            ev={ev}
            canWrite={canWrite}
            reopenBusy={reopen.busy}
            onOpen={() => navigate(detailRoute(ev.id))}
            onHandle={() => setHandleId(ev.id)}
            onReopen={() => void reopen.reopen(ev.id)}
          />
        ))}
      </div>
    )
  }

  return (
    <>
      {!embedded && <MobileSubnav items={errorSubnav} current={NAV_ID} />}
      {!embedded && (
        <PageHeader
          title="报错监控"
          description={
            <>
              业务站报错日志本地归集 · 每分钟拉各业务站 <code className="rounded bg-slate-100 px-1 text-xs">type=5</code> 错误日志，按{' '}
              <code className="rounded bg-slate-100 px-1 text-xs">站点 + 渠道 + 模型 + 状态码</code> 合并为报错事件；跨站链路实时查主站，不落本地表
            </>
          }
        />
      )}
      {!canWrite && <ReadonlyNote />}
      <section className="ops-monitor-settings flex flex-wrap items-center gap-3 rounded-xl border border-line bg-white px-4 py-3">
        <span className="ops-monitor-settings-title text-sm font-semibold">监控设置</span>
        <span className="ops-monitor-settings-description flex-1 text-sm text-muted">
          {retention.data
            ? `保留最近 ${retention.data.retention_days} 天 · ${retention.data.realert_window_min > 0 && retention.data.realert_min_logs > 0 ? `再次告警：近 ${retention.data.realert_window_min} 分钟新增 ≥ ${retention.data.realert_min_logs} 条` : '再次告警：关闭（每事件只告警一次）'}`
            : retention.error ? '配置读取失败' : '加载中…'}
        </span>
        {retention.error && <Btn size="sm" onClick={() => void retention.reload()}>重试</Btn>}
        <Btn size="sm" icon="settings" disabled={!canWrite || !retention.data} title={!canWrite ? READONLY_TITLE : '设置未处理事件的再次钉钉告警阈值'} onClick={() => setRealertOpen(true)}>通知设置</Btn>
        <Btn size="sm" icon="settings" disabled={!canWrite || !retention.data} title={!canWrite ? READONLY_TITLE : undefined} onClick={() => setRetentionOpen(true)}>保留期设置</Btn>
      </section>
      {retentionOpen && retention.data && <RetentionModal days={retention.data.retention_days} canWrite={canWrite} onClose={() => setRetentionOpen(false)} onSaved={() => {
        setRetentionOpen(false)
        void retention.reload()
      }} />}
      {realertOpen && retention.data && <RealertModal config={retention.data} operator={me?.username || ''} canWrite={canWrite} onClose={() => setRealertOpen(false)} onSaved={() => {
        setRealertOpen(false)
        void retention.reload()
      }} />}

      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Metric label="未处理事件" value={ov ? ov.unhandled : '-'} tone="bad" small="仍在接收新报错日志" />
        <Metric label="今日新增事件" value={ov ? ov.today_new : '-'} small="今日零点起新建" />
        <Metric label="影响调用次数" value={ov ? ov.aff_calls : '-'} small="未处理事件去重请求数" />
        <Metric label="受影响用户 / 令牌" value={ov ? `${ov.aff_users} / ${ov.aff_tokens}` : '-'} small="未处理事件跨事件去重" />
      </div>

      <Panel bodyClassName="space-y-4 p-4">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <span className="text-xs font-medium text-muted">状态</span>
          <Segmented
            ariaLabel="事件状态"
            className="max-w-full"
            value={query.status}
            options={statusOptions}
            onChange={(status) => apply({ status })}
          />
          {query.request && <span className="text-xs text-amber-700">按请求 ID 反查，不限状态</span>}
          {narrow && (
            <Btn icon="settings" className="w-full" onClick={() => setFiltersOpen((open) => !open)}>
              筛选条件{activeFilters > 0 ? ` · ${activeFilters}` : ''}
            </Btn>
          )}
        </div>
        {showFields && (
          <div className="flex flex-wrap items-end gap-3">
            <Select label="业务站" className="w-full sm:w-44" value={form.station} options={stationOptions} onChange={(station) => apply({ station })} />
            <ClearableInput
              label="状态码"
              type="number"
              inputMode="numeric"
              placeholder="如 502"
              className="w-full sm:w-32"
              value={form.code}
              onChange={(code) => setDraft({ code })}
              onEnter={runQuery}
              onClear={() => apply({ code: '' })}
            />
            <ClearableInput
              label="最近触发"
              type="datetime-local"
              title="最近一次触发的起始时间"
              className="w-full sm:w-60"
              value={form.start}
              onChange={(start) => apply({ start })}
              onClear={() => apply({ start: '' })}
            />
            <ClearableInput
              label="至"
              type="datetime-local"
              title="最近一次触发的结束时间"
              className="w-full sm:w-60"
              value={form.end}
              onChange={(end) => apply({ end })}
              onClear={() => apply({ end: '' })}
            />
            <ClearableInput
              label="请求 ID"
              placeholder="请求 ID / 上游请求 ID，定位所属事件"
              className="w-full sm:min-w-[300px] sm:flex-1"
              value={form.request}
              onChange={(request) => setDraft({ request })}
              onEnter={runQuery}
              onClear={() => apply({ request: '' })}
            />
            <div className="flex flex-wrap items-center gap-2">
              <Btn variant="primary" icon="search" onClick={runQuery}>
                查询
              </Btn>
              <Btn onClick={reset}>重置</Btn>
              {(events.loading || events.refreshing) && (
                <span className="inline-flex items-center gap-1.5 text-xs text-muted">
                  <span className="size-3 animate-spin rounded-full border-2 border-slate-300 border-t-accent" />
                  加载中…
                </span>
              )}
            </div>
          </div>
        )}
      </Panel>

      <ErrorBanner message={!rangeInvalid && events.error ? `加载失败：${events.error}` : undefined} onRetry={() => void events.reload()} />
      {list}

      <Panel>
        <Pager page={events.data?.page ?? 1} pageSize={PAGE_SIZE} total={events.data?.total} onChange={(page) => apply({ page })} />
      </Panel>

      {handleId !== null && (
        <HandleModal
          eventId={handleId}
          canWrite={canWrite}
          onClose={() => setHandleId(null)}
          onDone={() => {
            setHandleId(null)
            afterWrite()
          }}
        />
      )}
    </>
  )
}
