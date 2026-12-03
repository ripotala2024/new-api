import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useCanWrite } from '../../app/context'
import type { Route } from '../../app/route'
import { DataTable, type Column } from '../../components/DataTable'
import { useFeedback } from '../../components/Feedback'
import { Icon } from '../../components/Icon'
import { MobileSubnav, errorSubnav } from '../../components/MobileSubnav'
import { Drawer, Modal } from '../../components/Overlay'
import {
  Badge,
  Btn,
  Empty,
  ErrorBanner,
  Field,
  Loading,
  Metric,
  PageHeader,
  Pager,
  Segmented,
  Select,
  Textarea,
  cx,
  type Tone,
} from '../../components/ui'
import { describeError, getJSON, sendJSON, withQuery } from '../../lib/api'
import { formatDateTimeSeconds } from '../../lib/format'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import type { Config, EventStatus, EventsResponse, LatEvent, Overview, SamplesResponse, StationsResponse } from './types'

// 延迟预警。行为基线：docs/superpowers/specs/2026-11-29-ops-site-analytics-ui-parity/latmon.md

const API = '/f/latmon/api'
const NAV_ID = 'latmon'
const PAGE_SIZE = 20
const SAMPLE_PAGE_SIZE = 20
const READONLY_TITLE = '只读权限，无法操作'

// 与 components/ui.tsx 的输入框同款。筛选框要带「×」和 title、规则表单要带单位，公共 Input 不支持，故本页自绘。
// 宽度不放进基础类：同一元素上 w-full 与 w-28 谁生效取决于样式表顺序，而不是类名顺序。
const inputBase = 'rounded-lg border border-line bg-white px-3 py-2.5 text-sm disabled:bg-slate-50 disabled:text-muted'
const codeClass = 'rounded bg-slate-100 px-1 py-0.5 font-mono text-[12px] whitespace-nowrap text-ink'

// 毫秒 → 可读文本，口径同旧页 fmtLatency：≤0 或非数字为「-」，不足 1 秒写毫秒，否则保留一位小数的秒。
function formatLatency(ms: unknown) {
  const value = Number(ms) || 0
  if (value <= 0) return '-'
  if (value < 1000) return `${value}ms`
  return `${(value / 1000).toFixed(1)}s`
}

// Unix 秒 → YYYY-MM-DD HH:mm:ss（浏览器本地时区）；≤0 为「-」（旧页 fmtTime）。
function formatTime(seconds: unknown) {
  const value = Number(seconds) || 0
  return value > 0 ? formatDateTimeSeconds(value) : '-'
}

// 判定窗口的人读写法：整分钟写「N 分钟」，否则「N 秒」；≤0 为空串（旧页 windowLabel）。
function windowLabel(seconds: unknown) {
  const value = Number(seconds) || 0
  if (value <= 0) return ''
  return value % 60 === 0 ? `${value / 60} 分钟` : `${value} 秒`
}

// datetime-local 的值按浏览器本地时区换算 Unix 秒；空值或非法为 0（不过滤）。
function datetimeToSeconds(value: string) {
  if (!value) return 0
  const time = new Date(value).getTime()
  return Number.isFinite(time) ? Math.floor(time / 1000) : 0
}

type StatusFilter = '' | EventStatus

type Filters = {
  station: string
  channel: string
  model: string
  minLatency: string
  start: string
  end: string
}

const emptyFilters: Filters = { station: '', channel: '', model: '', minLatency: '', start: '', end: '' }

const statusOptions: ReadonlyArray<readonly [StatusFilter, string]> = [
  ['unhandled', '未处理'],
  ['', '全部'],
  ['handled', '已处理'],
  ['ignored', '不需要处理'],
]

// 一次列表请求的条件。seq 让条件不变时点「查询」也重新请求（旧页每次点击都发请求）。
type ListQuery = { filters: Filters; status: StatusFilter; page: number; seq: number }

const statusBadges: Record<string, readonly [Tone, string]> = {
  unhandled: ['bad', '未处理'],
  handled: ['good', '已处理'],
  ignored: ['neutral', '不需要处理'],
}

function StatusBadge({ status }: { status: string }) {
  const badge = statusBadges[status]
  return badge ? <Badge tone={badge[0]}>{badge[1]}</Badge> : <>{status}</>
}

// 占比带分子分母：62% 可能是 100 次里 62 次，也可能是 8 次里 5 次，后者更可能是抽样偶然。
function RatioCell({ event }: { event: LatEvent }) {
  const pct = Number(event.ratio_pct) || 0
  const tone = pct >= 50 ? 'text-rose-600' : pct >= 30 ? 'text-amber-600' : 'text-slate-500'
  return (
    <span className="block">
      <span className={cx('text-sm font-semibold', tone)}>{pct}%</span>
      <span className="block text-[11px] text-muted">
        {event.sample_hit}/{event.sample_total}
      </span>
    </span>
  )
}

// 流式测首字、非流式测总耗时，口径不同分开计数：全是非流式命中时多半只是长文本正常偏慢。
function CompositionCell({ event }: { event: LatEvent }) {
  const stream = Number(event.stream_hits) || 0
  const nonstream = Number(event.nonstream_hits) || 0
  if (!stream && !nonstream) return <>-</>
  return (
    <span className="inline-flex flex-wrap gap-1">
      {stream > 0 && <Badge tone="info">流式首字 {stream}</Badge>}
      {nonstream > 0 && <Badge tone="warn">非流式耗时 {nonstream}</Badge>}
    </span>
  )
}

// 宽表里的长文本列：限制最大宽度并换行（旧页 maxWidth + ops-cell-wrap）。
// 渠道、模型另给最小宽度，常见的短名称不会被表格挤到按连字符拆成多行。
function WrapText({ children, max, min }: { children: ReactNode; max: string; min?: string }) {
  return (
    <span className="block whitespace-normal break-words" style={{ maxWidth: max, minWidth: min }}>
      {children}
    </span>
  )
}

// 日期与时刻各自不拆行；列宽不够时只在两者之间换行。
function TimeCell({ seconds }: { seconds: number }) {
  const [day, clock] = formatTime(seconds).split(' ')
  return (
    <span className="whitespace-normal">
      <span className="whitespace-nowrap">{day}</span> {clock && <span className="whitespace-nowrap">{clock}</span>}
    </span>
  )
}

// 筛选输入框：有值时右侧显示「×」，点击后清空并按当前条件回到第 1 页重新查询（旧外壳 OpsClearable）。
function FilterInput({
  label,
  value,
  onChange,
  onClear,
  type = 'text',
  placeholder,
  title,
  className,
}: {
  label: string
  value: string
  onChange: (value: string) => void
  onClear: () => void
  type?: string
  placeholder?: string
  title?: string
  className?: string
}) {
  const inputRef = useRef<HTMLInputElement>(null)
  const hasValue = value.trim() !== ''
  return (
    <Field label={label} className={className}>
      <span className="relative block">
        <input
          ref={inputRef}
          className={cx(inputBase, 'w-full', hasValue && 'pr-9')}
          type={type}
          value={value}
          placeholder={placeholder}
          title={title}
          onChange={(event) => onChange(event.target.value)}
        />
        {hasValue && (
          <button
            type="button"
            aria-label={`清空${placeholder || '输入'}`}
            className="absolute top-1/2 right-1.5 flex size-7 -translate-y-1/2 items-center justify-center rounded-md text-muted hover:bg-slate-100 hover:text-ink"
            onMouseDown={(event) => event.preventDefault()}
            onClick={() => {
              onClear()
              inputRef.current?.focus()
            }}
          >
            <Icon name="close" size={14} />
          </button>
        )}
      </span>
    </Field>
  )
}

type ConfigForm = { threshold: string; ratio: string; window: string; poll: string; minSamples: string; retention: string }

const configFields: ReadonlyArray<{ key: keyof ConfigForm; label: string; unit: string; min: number; max?: number }> = [
  { key: 'threshold', label: '延迟阈值', unit: '秒', min: 1 },
  { key: 'ratio', label: '超标占比门槛', unit: '%（严格大于才建事件）', min: 1, max: 100 },
  { key: 'window', label: '判定窗口', unit: '分钟', min: 1 },
  { key: 'poll', label: '轮询周期', unit: '秒', min: 10, max: 3600 },
  { key: 'minSamples', label: '最小样本数', unit: '次（窗口内调用不足此数不判定）', min: 1, max: 10000 },
  { key: 'retention', label: '本地数据保留期', unit: '天（每小时自动清理）', min: 1, max: 365 },
]

// 秒/分钟回填保留到千分之一，原样保存能还原成同一个毫秒/秒值（旧页取整回填会把 1500ms 存成 2000ms）。
function unitValue(value: number, divisor: number) {
  return String(Number((value / divisor).toFixed(3)))
}

function ConfigModal({ config, canWrite, onClose, onSaved }: { config: Config; canWrite: boolean; onClose: () => void; onSaved: () => void }) {
  const feedback = useFeedback()
  const submit = useSubmitting()
  const [form, setForm] = useState<ConfigForm>(() => ({
    threshold: unitValue(config.threshold_ms, 1000),
    ratio: String(config.ratio_pct),
    window: unitValue(config.window_sec, 60),
    poll: String(config.poll_sec),
    minSamples: String(config.min_samples),
    retention: String(config.retention_days ?? 7),
  }))
  const [error, setError] = useState('')

  async function save() {
    // 阈值、窗口按秒/分钟填，保存时换算回后端单位。取值范围交后端 ValidateConfig 判定，
    // 前端只拦没填、非正数与小数：占比、周期、样本数带小数时后端按 int 解析失败，只会回「请求体解析失败」。
    const body = {
      threshold_ms: Math.round(Number(form.threshold) * 1000),
      ratio_pct: Number(form.ratio),
      window_sec: Math.round(Number(form.window) * 60),
      poll_sec: Number(form.poll),
      min_samples: Number(form.minSamples),
      retention_days: Number(form.retention),
    }
    if (!Object.values(body).every((value) => Number.isInteger(value) && value > 0)) {
      setError('所有字段均需填写正整数')
      return
    }
    if (body.retention_days > 365) {
      setError('保留天数需在 1–365 之间')
      return
    }
    if (body.retention_days < (config.retention_days ?? 7) && !(await feedback.confirm({
      title: '缩短数据保留期',
      message: '下一次自动清理将永久删除超出保留期的本地延迟样本及过期事件，确认保存？',
      confirmText: '确认保存',
      danger: true,
    }))) return
    await submit.run(async () => {
      setError('')
      try {
        await sendJSON('PUT', `${API}/config`, body)
        feedback.toast('规则已保存，下一轮判定生效', { type: 'ok' })
        onSaved()
      } catch (err) {
        setError(describeError(err))
      }
    })
  }

  return (
    <Modal
      title="判定规则与数据保留"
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
        {configFields.map((field) => (
          <Field key={field.key} label={field.label}>
            <span className="flex items-center gap-2">
              <input
                className={cx(inputBase, 'w-28 shrink-0')}
                type="number"
                min={field.min}
                max={field.max}
                step={1}
                value={form[field.key]}
                onChange={(event) => {
                  const value = event.target.value
                  setForm((current) => ({ ...current, [field.key]: value }))
                }}
              />
              <span className="min-w-0 text-xs text-muted">{field.unit}</span>
            </span>
          </Field>
        ))}
        <p className="rounded-lg bg-slate-50 p-3 text-xs leading-relaxed text-muted">
          最小样本数是防误报的关键：窗口里只有 1 次调用且刚好超阈值，占比就是 100%，据此报警是纯噪声。改动立即对下一轮判定生效，无需重启。
        </p>
        {error && (
          <p role="alert" className="text-sm break-words text-rose-600">
            {error}
          </p>
        )}
      </div>
    </Modal>
  )
}

function HandleModal({ eventId, canWrite, onClose, onHandled }: { eventId: number; canWrite: boolean; onClose: () => void; onHandled: () => void }) {
  const feedback = useFeedback()
  const submit = useSubmitting()
  const [status, setStatus] = useState<'handled' | 'ignored'>('handled')
  const [resolution, setResolution] = useState('')

  async function submitHandle() {
    const text = resolution.trim()
    if (!text) {
      feedback.toast('请填写处理方案或原因', { type: 'err' })
      return
    }
    await submit.run(async () => {
      try {
        await sendJSON('POST', `${API}/events/${eventId}/handle`, { status, resolution: text })
        feedback.toast('已处置', { type: 'ok' })
        onHandled()
      } catch (error) {
        const message = describeError(error)
        if (message) feedback.toast(`处置失败：${message}`, { type: 'err' })
      }
    })
  }

  return (
    <Modal
      title={`处置事件 #${eventId}`}
      onClose={onClose}
      size="sm"
      footer={
        <>
          <Btn onClick={onClose}>取消</Btn>
          <Btn variant="primary" disabled={!canWrite || submit.busy} title={canWrite ? undefined : READONLY_TITLE} onClick={() => void submitHandle()}>
            {submit.busy ? '提交中…' : '确认'}
          </Btn>
        </>
      }
    >
      <div className="space-y-4">
        <div role="radiogroup" aria-label="处置结论" className="flex flex-wrap gap-x-6 gap-y-2 text-sm">
          <label className="inline-flex items-center gap-2">
            <input type="radio" name="latmon-handle-status" className="accent-accent" checked={status === 'handled'} onChange={() => setStatus('handled')} />
            已处理
          </label>
          <label className="inline-flex items-center gap-2">
            <input type="radio" name="latmon-handle-status" className="accent-accent" checked={status === 'ignored'} onChange={() => setStatus('ignored')} />
            不需要处理
          </label>
        </div>
        <Textarea value={resolution} onChange={setResolution} rows={4} placeholder="填写处理方案，或不需要处理的原因（必填）" />
        <p className="text-xs leading-relaxed text-muted">处置后该事件不再累加新样本；同一渠道模型再次超标会新建独立事件，不带入本次结论。</p>
      </div>
    </Modal>
  )
}

type SampleScope = 'window' | 'all'

// 命中样本抽屉：按页取（长期未处置的事件样本会累积到几千条），每次打开都从「当前窗口」第 1 页开始。
function SamplesDrawer({ eventId, windowSec, onClose }: { eventId: number; windowSec?: number; onClose: () => void }) {
  const [scope, setScope] = useState<SampleScope>('window')
  const [page, setPage] = useState(1)
  const key = `${eventId}|${scope}|${page}`
  const url = withQuery(`${API}/events/${eventId}/samples`, { scope, page, page_size: SAMPLE_PAGE_SIZE })
  const samples = useRemote(key, async (signal) => ({ key, ...(await getJSON<SamplesResponse>(url, { signal })) }))
  // 切范围或翻页时，旧结果属于另一组条件，不拿来顶替，与旧页一样先显示「加载中…」。
  const current = samples.data?.key === key ? samples.data : undefined
  const pending = samples.loading || samples.refreshing
  const items = current?.items ?? []
  const total = current?.total ?? 0
  const pages = Math.max(1, Math.ceil(total / SAMPLE_PAGE_SIZE))
  const win = windowLabel(windowSec)

  let body: ReactNode
  if (current && !items.length) {
    body = <Empty text={scope === 'window' ? '当前窗口内没有超标调用（该事件可能已恢复，切「全部」看历史）' : '暂无样本'} />
  } else if (current) {
    const from = (page - 1) * SAMPLE_PAGE_SIZE + 1
    const scopeNote = scope === 'window' ? `近${windowLabel(current.window_sec) || '一个窗口'}内` : '全部历史'
    body = (
      <>
        <p className="mb-3 text-xs text-muted">
          {scopeNote}共 {total} 条，按时间倒序显示第 {from}-{from + items.length - 1} 条
        </p>
        <div className="scrollbar overflow-x-auto rounded-lg border border-line [&_tbody_tr:last-child_td]:border-b-0">
          <table>
            <thead>
              <tr>
                <th>时间</th>
                <th>延迟</th>
                <th>类型</th>
                <th>用户</th>
                <th>令牌</th>
                <th>请求 ID</th>
              </tr>
            </thead>
            <tbody>
              {items.map((sample) => (
                <tr key={sample.id}>
                  <td className="num">{formatTime(sample.created_at)}</td>
                  <td className="num font-semibold text-rose-600">{formatLatency(sample.latency_ms)}</td>
                  <td>{sample.is_stream ? <Badge tone="info">流式首字</Badge> : <Badge tone="warn">非流式耗时</Badge>}</td>
                  <td>{sample.username || '-'}</td>
                  <td>{sample.token_name || '-'}</td>
                  <td className="font-mono text-[11px]">{sample.request_id || '-'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {pages > 1 && (
          <div className="mt-3 flex items-center justify-between gap-3 text-xs text-muted">
            <Btn size="sm" icon="back" disabled={page <= 1} onClick={() => setPage(page - 1)}>
              上一页
            </Btn>
            <span>
              第 {page} / {pages} 页
            </span>
            <Btn size="sm" disabled={page >= pages} onClick={() => setPage(page + 1)}>
              下一页
              <Icon name="arrow" size={14} />
            </Btn>
          </div>
        )}
      </>
    )
  } else if (!pending && samples.error) {
    body = <ErrorBanner message={`加载失败：${samples.error}`} onRetry={() => void samples.reload()} />
  } else {
    body = <Loading text="加载中…" />
  }

  return (
    <Drawer title={`事件 #${eventId} 的命中样本`} onClose={onClose} width="max-w-[860px]">
      <Segmented
        ariaLabel="样本范围"
        className="mb-4 w-fit"
        value={scope}
        options={[
          ['window', win ? `近${win}` : '当前窗口'],
          ['all', '全部'],
        ]}
        onChange={(next) => {
          // 切范围回到第 1 页：两个范围的总数不同，沿用旧页码可能直接越界成空页。
          if (next === scope) return
          setScope(next)
          setPage(1)
        }}
      />
      {body}
    </Drawer>
  )
}

export function LatmonPage({ route, embedded = false, canWriteOverride }: { route: Route; embedded?: boolean; canWriteOverride?: boolean }) {
  const canWriteFromContext = useCanWrite(NAV_ID)
  const canWrite = canWriteOverride ?? canWriteFromContext
  const feedback = useFeedback()
  const actions = useSubmitting()
  const [draft, setDraft] = useState<Filters>(emptyFilters)
  const [list, setList] = useState<ListQuery>({ filters: emptyFilters, status: 'unhandled', page: 1, seq: 0 })
  const [configOpen, setConfigOpen] = useState(false)
  const [handleTarget, setHandleTarget] = useState<number | null>(null)
  const [sampleEvent, setSampleEvent] = useState<number | null>(null)

  const config = useRemote('config', (signal) => getJSON<Config>(`${API}/config`, { signal }))
  const stations = useRemote('stations', (signal) => getJSON<StationsResponse>(`${API}/stations`, { signal }))
  const overview = useRemote('overview', (signal) => getJSON<Overview>(`${API}/overview`, { signal }))

  const minLatencySec = Number(list.filters.minLatency)
  const eventsURL = withQuery(`${API}/events`, {
    status: list.status,
    station: list.filters.station,
    channel_id: list.filters.channel,
    model: list.filters.model.trim(),
    min_latency_ms: minLatencySec > 0 ? Math.round(minLatencySec * 1000) : undefined,
    start: datetimeToSeconds(list.filters.start) || undefined,
    end: datetimeToSeconds(list.filters.end) || undefined,
    page: list.page,
    page_size: PAGE_SIZE,
  })
  const events = useRemote(`${eventsURL}#${list.seq}`, (signal) => getJSON<EventsResponse>(eventsURL, { signal }), {
    scope: list.filters.station,
  })

  // 钉钉延迟告警「查看详情」带 ?event=<id>：打开该事件的样本抽屉，列表筛选不变，也不从地址里移除参数。
  const eventParam = route.query.get('event')
  useEffect(() => {
    const id = Number(eventParam)
    if (Number.isInteger(id) && id > 0) setSampleEvent(id)
  }, [eventParam])

  // 与旧页一致：每次列表请求都取输入框的当前值（切状态、翻页也一样），只是改输入框本身不发请求。
  function load(next: Partial<Omit<ListQuery, 'seq'>>) {
    setList((current) => ({ filters: draft, status: current.status, page: current.page, ...next, seq: current.seq + 1 }))
  }

  function updateDraft(field: keyof Filters, value: string) {
    setDraft((current) => ({ ...current, [field]: value }))
  }

  function clearField(field: keyof Filters) {
    const next = { ...draft, [field]: '' }
    setDraft(next)
    load({ filters: next, page: 1 })
  }

  // 重置清空输入框与主站，不动状态分段（旧页同样不重置状态胶囊）。
  function reset() {
    setDraft(emptyFilters)
    load({ filters: emptyFilters, page: 1 })
  }

  async function reopen(id: number) {
    const ok = await feedback.confirm({
      title: '改回未处理',
      message: `事件 #${id} 将重新开始接收新的超标样本，告警收敛也会重置。确认？`,
      danger: false,
    })
    if (!ok) return
    await actions.run(async () => {
      try {
        await sendJSON('POST', `${API}/events/${id}/reopen`)
        feedback.toast('已改回未处理', { type: 'ok' })
        // 等列表刷新完再放开按钮，避免对还显示旧状态的同一行重复提交。
        await Promise.all([overview.reload(), events.reload()])
      } catch (error) {
        const message = describeError(error)
        if (message) feedback.toast(`操作失败：${message}`, { type: 'err' })
      }
    })
  }

  const cfg = config.data
  const win = windowLabel(cfg?.window_sec)
  const writeTitle = canWrite ? undefined : READONLY_TITLE
  const configTitle = !canWrite ? READONLY_TITLE : cfg ? undefined : config.error ? '规则读取失败，请先重试' : '规则加载中…'
  const kpi = overview.data
  const listError = events.error || overview.error
  const listPending = events.loading || events.refreshing
  const stationOptions = [['', '全部'] as const, ...(stations.data?.items ?? []).map((item) => [item.id, item.name] as const)]

  let summary: ReactNode = '加载中…'
  if (config.error) {
    summary = (
      <span className="text-rose-600">
        规则读取失败：{config.error}
        <button type="button" className="ml-2 font-medium text-accent hover:underline" onClick={() => void config.reload()}>
          重试
        </button>
      </span>
    )
  } else if (cfg) {
    summary =
      `近 ${windowLabel(cfg.window_sec)}内，同一渠道+模型的调用中延迟 ≥ ${formatLatency(cfg.threshold_ms)} 的占比 ` +
      `超过 ${cfg.ratio_pct}% 即建事件（窗口内至少 ${cfg.min_samples} 次调用才判定，每 ${cfg.poll_sec} 秒检查一次） · 保留 ${cfg.retention_days ?? 7} 天`
  }

  const columns: Column<LatEvent>[] = [
    { key: 'id', title: 'ID' },
    { key: 'station_id', title: '主站' },
    {
      key: 'channel_name',
      title: '渠道',
      render: (event) => (
        <WrapText max="180px" min="6rem">
          {event.channel_name}
          <span className="text-xs text-muted"> #{event.channel_id}</span>
        </WrapText>
      ),
    },
    { key: 'model_name', title: '模型', render: (event) => <WrapText max="200px" min="6rem">{event.model_name}</WrapText> },
    // 占比是判定窗口内的观测量，表头写清窗口长度，避免误读成累计占比。
    { key: 'ratio_pct', title: win ? `近${win}超标占比` : '超标占比', render: (event) => <RatioCell event={event} /> },
    {
      key: 'max_latency_ms',
      title: '延迟(最大/平均)',
      render: (event) => (
        <>
          <span className="font-semibold text-rose-600">{formatLatency(event.max_latency_ms)}</span>
          <span className="text-xs text-muted"> / {formatLatency(event.avg_latency_ms)}</span>
        </>
      ),
    },
    { key: 'stream_hits', title: '命中构成', render: (event) => <CompositionCell event={event} /> },
    {
      key: 'hit_count',
      title: '累计/令牌',
      render: (event) => (
        <>
          {event.hit_count} 次<span className="text-xs text-muted"> / {event.token_count} 个</span>
        </>
      ),
    },
    // 表格放不下时日期与时刻分两行，把宽度让给渠道、模型名（旧页在 1440 宽下同样分两行）。
    { key: 'last_seen', title: '最近触发', render: (event) => <TimeCell seconds={event.last_seen} /> },
    { key: 'status', title: '状态', render: (event) => <StatusBadge status={event.status} /> },
    { key: 'resolution', title: '处置说明', render: (event) => <WrapText max="200px">{event.resolution}</WrapText> },
  ]

  return (
    <>
      {!embedded && <MobileSubnav items={errorSubnav} current={NAV_ID} />}
      {!embedded && (
        <PageHeader
          title="延迟预警"
          description={
            <>
              主站调用延迟监测 · 定时拉主站 <code className={codeClass}>type=2</code> 消费日志，按 <code className={codeClass}>渠道 + 模型</code>{' '}
              统计窗口内延迟超标占比，越线则合并为延迟事件。流式取<strong className="font-semibold text-ink">首字延迟</strong>（
              <code className={codeClass}>frt</code>），非流式取<strong className="font-semibold text-ink">请求耗时</strong>（
              <code className={codeClass}>use_time</code>）
            </>
          }
        />
      )}

      {!canWrite && (
        <p className="flex items-center gap-1.5 text-xs text-muted">
          <Icon name="shield" size={14} /> 当前账号对本页只有查看权限，写操作已禁用
        </p>
      )}
      <ErrorBanner
        message={listError && `加载失败：${listError}`}
        onRetry={() => {
          if (events.error) void events.reload()
          if (overview.error) void overview.reload()
        }}
      />

      {/* 五张卡：延迟场景下「最大延迟」是判断紧急度的核心指标，不为凑四列挤掉它。KPI 为全局值，不随筛选刷新。 */}
      <div className="grid grid-cols-[repeat(auto-fit,minmax(160px,1fr))] gap-3">
        <Metric label="未处理事件" value={kpi ? (kpi.unhandled ?? 0) : '-'} small="仍在累加新超标样本" tone="bad" />
        <Metric label="今日新增事件" value={kpi ? (kpi.today_new ?? 0) : '-'} small="今日零点起新建" />
        <Metric label="累计超标调用" value={kpi ? (kpi.hit_calls ?? 0) : '-'} small="未处理事件命中样本数" />
        <Metric label="最大延迟" value={kpi ? formatLatency(kpi.max_lat_ms) : '-'} small="未处理事件峰值" tone="bad" />
        <Metric label="受影响用户" value={kpi ? (kpi.users ?? 0) : '-'} small="未处理事件跨事件去重" />
      </div>

      <section className="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-xl border border-line bg-white px-5 py-3.5 shadow-[0_2px_7px_#132a4610]">
        <span className="shrink-0 text-sm font-semibold">判定规则</span>
        {/* 规则是一整句话，窄屏单独占一行，宽屏居中段自适应换行，不截断。 */}
        <span className="order-last basis-full text-sm leading-relaxed text-muted sm:order-none sm:min-w-[12rem] sm:flex-1 sm:basis-auto">{summary}</span>
        <Btn size="sm" variant="primary" className="ml-auto" disabled={!canWrite || !cfg} title={configTitle} onClick={() => setConfigOpen(true)}>
          规则与保留期
        </Btn>
      </section>

      <section className="rounded-xl border border-line bg-white p-4 shadow-[0_2px_7px_#132a4610]">
        <div className="grid grid-cols-2 items-end gap-3 md:flex md:flex-wrap">
          <div className="col-span-2 flex min-w-0 flex-col gap-1.5">
            <span className="text-xs font-medium text-muted">状态</span>
            <Segmented
              ariaLabel="事件状态"
              className="[&>button]:flex-1 [&>button]:px-2 md:[&>button]:flex-none md:[&>button]:px-4"
              value={list.status}
              options={statusOptions}
              onChange={(status) => load({ status, page: 1 })}
            />
          </div>
          <Select label="主站" className="md:w-40" value={draft.station} options={stationOptions} onChange={(station) => updateDraft('station', station)} />
          <FilterInput
            label="渠道 ID"
            type="number"
            placeholder="如 12"
            className="md:w-28"
            value={draft.channel}
            onChange={(value) => updateDraft('channel', value)}
            onClear={() => clearField('channel')}
          />
          <FilterInput
            label="模型"
            placeholder="模型名（模糊匹配）"
            className="md:w-48"
            value={draft.model}
            onChange={(value) => updateDraft('model', value)}
            onClear={() => clearField('model')}
          />
          <FilterInput
            label="最慢超过"
            type="number"
            placeholder="秒"
            className="md:w-28"
            value={draft.minLatency}
            onChange={(value) => updateDraft('minLatency', value)}
            onClear={() => clearField('minLatency')}
          />
          {/* 起止时间成组换行，不把一个区间拆到两行。 */}
          <div className="col-span-2 grid gap-3 md:flex md:items-end">
            <FilterInput
              label="最近触发"
              type="datetime-local"
              title="最近一次触发的起始时间"
              className="md:w-52"
              value={draft.start}
              onChange={(value) => updateDraft('start', value)}
              onClear={() => clearField('start')}
            />
            <FilterInput
              label="至"
              type="datetime-local"
              title="最近一次触发的结束时间"
              className="md:w-52"
              value={draft.end}
              onChange={(value) => updateDraft('end', value)}
              onClear={() => clearField('end')}
            />
          </div>
          <div className="col-span-2 flex flex-wrap items-center gap-2">
            <Btn variant="primary" icon="search" onClick={() => load({ page: 1 })}>
              查询
            </Btn>
            <Btn onClick={reset}>重置</Btn>
            {listPending && (
              <span className="inline-flex items-center gap-1.5 text-xs text-muted">
                <span className="size-3 animate-spin rounded-full border-2 border-slate-300 border-t-accent" />
                加载中…
              </span>
            )}
          </div>
        </div>
      </section>

      <DataTable
        title="延迟事件"
        showCount={false}
        rows={events.data?.items ?? []}
        columns={columns}
        rowKey={(event) => String(event.id)}
        loading={events.loading}
        empty="暂无延迟事件"
        actions={(event) => (
          <>
            <Btn size="sm" onClick={() => setSampleEvent(event.id)}>
              样本
            </Btn>
            {event.status === 'unhandled' ? (
              <Btn size="sm" variant="primary" disabled={!canWrite} title={writeTitle} onClick={() => setHandleTarget(event.id)}>
                处置
              </Btn>
            ) : (
              <Btn size="sm" disabled={!canWrite || actions.busy} title={writeTitle} onClick={() => void reopen(event.id)}>
                改回未处理
              </Btn>
            )}
          </>
        )}
        footer={
          <div className="border-t border-line">
            <Pager page={events.data?.page ?? list.page} pageSize={PAGE_SIZE} total={events.data?.total} onChange={(page) => load({ page })} />
          </div>
        }
      />

      {configOpen && cfg && (
        <ConfigModal
          config={cfg}
          canWrite={canWrite}
          onClose={() => setConfigOpen(false)}
          onSaved={() => {
            setConfigOpen(false)
            void config.reload()
          }}
        />
      )}
      {handleTarget !== null && (
        <HandleModal
          eventId={handleTarget}
          canWrite={canWrite}
          onClose={() => setHandleTarget(null)}
          onHandled={() => {
            setHandleTarget(null)
            void overview.reload()
            void events.reload()
          }}
        />
      )}
      {sampleEvent !== null && <SamplesDrawer key={sampleEvent} eventId={sampleEvent} windowSec={cfg?.window_sec} onClose={() => setSampleEvent(null)} />}
    </>
  )
}
