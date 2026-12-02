import { useEffect, useState, type ReactNode } from 'react'
import { useFeedback } from '../../components/Feedback'
import { Icon } from '../../components/Icon'
import { Modal } from '../../components/Overlay'
import { Badge, Btn, Textarea, cx, type Tone } from '../../components/ui'
import { describeError, sendJSON } from '../../lib/api'
import { useSubmitting } from '../../lib/useRemote'
import { READONLY_TITLE, eventURL } from './api'
import { fmtDur } from './format'
import type { ErrEvent, EventStatus, TraceNode } from './types'

// 列表页、详情页与日志抽屉共用的展示件与写操作。

const statusText: Record<string, string> = { unhandled: '未处理', handled: '已处理', ignored: '不需要处理' }
const statusTone: Record<string, Tone> = { unhandled: 'bad', handled: 'good', ignored: 'neutral' }

// 事件状态标签；未知状态值原样显示为灰色。
export function StatusBadge({ status }: { status: string }) {
  return <Badge tone={statusTone[status] ?? 'neutral'}>{statusText[status] ?? status}</Badge>
}

// 处置进度：未处理为脉冲红点「未处置」，其他为「✓ 已收口」。
export function LiveBadge({ status }: { status: string }) {
  if (status !== 'unhandled') return <span className="text-xs font-semibold whitespace-nowrap text-emerald-600">✓ 已收口</span>
  return (
    <span className="inline-flex items-center gap-1.5 text-xs font-semibold whitespace-nowrap text-rose-600">
      <span className="relative flex size-2" aria-hidden="true">
        <span className="absolute inline-flex size-full animate-ping rounded-full bg-rose-400 opacity-75" />
        <span className="relative inline-flex size-2 rounded-full bg-rose-500" />
      </span>
      未处置
    </span>
  )
}

// 持续时长：未处理按「当前时间 − 首次」每秒走动，已处置按「最近 − 首次」定格。
export function Duration({ event }: { event: Pick<ErrEvent, 'status' | 'first_seen' | 'last_seen'> }) {
  const live = event.status === 'unhandled'
  const [now, setNow] = useState(() => Math.floor(Date.now() / 1000))
  useEffect(() => {
    if (!live) return
    const timer = window.setInterval(() => setNow(Math.floor(Date.now() / 1000)), 1000)
    return () => window.clearInterval(timer)
  }, [live])
  return <>{fmtDur(live ? now - event.first_seen : event.last_seen - event.first_seen)}</>
}

// 统计格：数值在上、标签在下（详情页「影响范围统计」与 Tab② 统计）。
export function Stat({ value, label, tone, small = false }: { value: ReactNode; label: string; tone?: 'bad'; small?: boolean }) {
  return (
    <div className="min-w-0 rounded-lg border border-line bg-slate-50/60 px-3 py-3">
      <div className={cx('num truncate font-semibold', small ? 'text-sm leading-7' : 'text-xl', tone === 'bad' ? 'text-rose-600' : 'text-ink')}>{value}</div>
      <div className="mt-1 text-xs text-muted">{label}</div>
    </div>
  )
}

export function ReadonlyNote() {
  return (
    <p className="flex items-center gap-1.5 text-xs text-muted">
      <Icon name="shield" size={14} /> 当前账号对本页只有查看权限，写操作已禁用
    </p>
  )
}

// 链路节点是否按报错展示。与日志归集抽屉同一口径：type=5，或 parsed_other 带错误标记。
export function isTraceError(node: TraceNode) {
  const other = node.parsed_other ?? {}
  return node.type === 5 || Boolean(other.error || other.is_error || other.frt_error)
}

const handleOptions: ReadonlyArray<readonly [Exclude<EventStatus, 'unhandled'>, string]> = [
  ['handled', '已处理'],
  ['ignored', '不需要处理'],
]

// 处置弹窗：承载输入，遮罩与 ESC 不关闭（铁律 12）；失败时保持打开，已填内容不丢。
export function HandleModal({
  eventId,
  canWrite,
  onClose,
  onDone,
}: {
  eventId: number
  canWrite: boolean
  onClose: () => void
  onDone: () => void
}) {
  const feedback = useFeedback()
  const submit = useSubmitting()
  const [status, setStatus] = useState<Exclude<EventStatus, 'unhandled'>>('handled')
  const [resolution, setResolution] = useState('')

  async function save() {
    const text = resolution.trim()
    if (!text) {
      feedback.toast('请填写处理方案或原因', { type: 'err' })
      return
    }
    await submit.run(async () => {
      try {
        await sendJSON('POST', eventURL(eventId, '/handle'), { status, resolution: text })
        feedback.toast('已处置', { type: 'ok' })
        onDone()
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
          <Btn variant="primary" disabled={!canWrite || submit.busy} title={canWrite ? undefined : READONLY_TITLE} onClick={() => void save()}>
            {submit.busy ? '提交中…' : '确认'}
          </Btn>
        </>
      }
    >
      <div className="space-y-4">
        <div role="radiogroup" aria-label="处置结果" className="flex flex-wrap gap-x-6 gap-y-2 text-sm">
          {handleOptions.map(([value, label]) => (
            <label key={value} className="inline-flex min-h-8 cursor-pointer items-center gap-2">
              <input type="radio" name="errmon-handle-status" className="accent-accent" checked={status === value} onChange={() => setStatus(value)} />
              {label}
            </label>
          ))}
        </div>
        <Textarea value={resolution} onChange={setResolution} rows={4} placeholder="填写处理方案，或不需要处理的原因（必填）" />
        <p className="text-xs leading-relaxed text-muted">处置后该事件不再接收新报错日志；同类问题再次发生会新建独立事件，不带入本次结论。</p>
      </div>
    </Modal>
  )
}

const REOPEN_MESSAGE = '改回后该事件将重新接收满足合并键的新报错日志。改回前已进入其他事件的日志不会迁回。'

// 改回未处理：确认框（默认危险样式）→ POST reopen（无请求体）。确认框打开期间也算提交中，
// 重复点击不会叠出第二个确认框或第二个请求。
export function useReopenEvent(onDone: () => void) {
  const feedback = useFeedback()
  const submit = useSubmitting()

  async function reopen(eventId: number) {
    await submit.run(async () => {
      const ok = await feedback.confirm({ title: '改回未处理', message: REOPEN_MESSAGE })
      if (!ok) return
      try {
        await sendJSON('POST', eventURL(eventId, '/reopen'))
        feedback.toast('已改回未处理', { type: 'ok' })
        onDone()
      } catch (error) {
        const message = describeError(error)
        if (message) feedback.toast(`操作失败：${message}`, { type: 'err' })
      }
    })
  }

  return { busy: submit.busy, reopen }
}
