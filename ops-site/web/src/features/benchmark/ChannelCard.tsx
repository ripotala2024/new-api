import { useEffect, useRef, useState } from 'react'
import { useFeedback } from '../../components/Feedback'
import { Badge, Btn, cx } from '../../components/ui'
import { describeError, sendJSON } from '../../lib/api'
import { useSubmitting } from '../../lib/useRemote'
import { Sparkline } from './Sparkline'
import {
  API,
  ERROR_LABEL,
  LATENCY_TIPS,
  READONLY_TITLE,
  SOFT_Q,
  SOFT_W,
  computeTps,
  formatCompact,
  formatLatencySec,
  formatPercent,
  type BenchmarkModel,
  type GroupInfo,
  type ModelSnapshot,
  type TimeseriesPoint,
  type TuneModelResponse,
} from './types'

function LatencyCell({
  label,
  tip,
  value,
  alignRight = false,
}: {
  label: string
  tip: string
  value: string
  alignRight?: boolean
}) {
  return (
    <div className="flex flex-col rounded-lg border border-line bg-slate-50/50 px-2.5 py-2">
      <span className="flex items-center gap-1 text-[11px] text-muted">
        <span>{label}</span>
        <span className="group relative inline-flex">
          <button
            type="button"
            className="inline-flex size-4 items-center justify-center rounded-full border border-line bg-white text-[10px] leading-none text-muted hover:border-accent hover:text-accent"
            aria-label={`${label}说明`}
          >
            ?
          </button>
          <span
            role="tooltip"
            className={cx(
              'pointer-events-none absolute bottom-full z-20 mb-1.5 hidden w-56 rounded-lg border border-line bg-white p-2.5 text-left text-xs leading-relaxed whitespace-pre-line text-ink shadow-lg group-focus-within:block group-hover:block',
              alignRight ? 'right-0' : 'left-0',
            )}
          >
            {tip}
          </span>
        </span>
      </span>
      <span className="num mt-0.5 text-sm font-semibold text-ink">{value}</span>
    </div>
  )
}

export function ChannelCard({
  index,
  model,
  group,
  stats,
  points,
  ready,
  readonly,
  canWrite,
  onMutated,
  onInspectRecent,
}: {
  index: number
  model: BenchmarkModel
  group?: GroupInfo
  stats?: ModelSnapshot
  points: TimeseriesPoint[]
  ready: boolean
  readonly: boolean
  canWrite: boolean
  onMutated: () => Promise<void>
  onInspectRecent: (modelName: string) => void
}) {
  const feedback = useFeedback()
  const controlSubmit = useSubmitting()
  const tuneSubmit = useSubmitting()

  const [workersDraft, setWorkersDraft] = useState(String(model.workers))
  const [qpsDraft, setQpsDraft] = useState(String(model.qps))
  const [focused, setFocused] = useState(false)
  const [pendingAct, setPendingAct] = useState<'start' | 'stop' | null>(null)
  const prevCfgRef = useRef({ workers: model.workers, qps: model.qps })

  // 服务端配置刷新时，若用户未在编辑且草稿与上一版服务端值一致，则同步到最新值，避免轮询覆盖未保存编辑。
  useEffect(() => {
    const prev = prevCfgRef.current
    const unchangedFromPrev = Number(workersDraft) === prev.workers && Number(qpsDraft) === prev.qps
    if (!focused && unchangedFromPrev && (prev.workers !== model.workers || prev.qps !== model.qps)) {
      setWorkersDraft(String(model.workers))
      setQpsDraft(String(model.qps))
    }
    prevCfgRef.current = { workers: model.workers, qps: model.qps }
  }, [model.workers, model.qps, focused, workersDraft, qpsDraft])

  const running = Boolean(group)
  const inflight = group?.inflight ?? 0
  const tps = computeTps(points)
  const canOperate = canWrite && ready && !readonly && model.credential_source !== 'missing'
  const disabledReason = !canWrite ? READONLY_TITLE : readonly ? '当前为只读模式' : !ready ? '压测服务未就绪' : model.credential_source === 'missing' ? '该模型未配置可用 SK' : undefined

  const totalReq = stats?.total ?? 0
  const successReq = stats?.success ?? 0
  const failedReq = stats?.failed ?? 0
  const canceledReq = stats?.canceled ?? 0
  const streamReq = stats?.stream_reqs ?? 0
  const promptTokens = stats?.prompt_tokens ?? 0
  const completionTokens = stats?.completion_tokens ?? 0
  const hasLatency = totalReq > 0 && stats !== undefined

  const errorEntries = Object.entries(stats?.error_by_kind ?? {}).filter(([, count]) => count > 0)
  const categories = model.categories ?? []

  const parsedW = Number(workersDraft)
  const parsedQ = Number(qpsDraft)
  const tuneDirty = workersDraft.trim() !== '' && qpsDraft.trim() !== '' && (parsedW !== model.workers || parsedQ !== model.qps)

  async function handleControl(action: 'start' | 'stop') {
    if (!canOperate) return
    await controlSubmit.run(async () => {
      setPendingAct(action)
      try {
        await sendJSON('POST', `${API}/groups/${action}`, { model: model.name })
        feedback.toast(action === 'start' ? `已启动 ${model.name}` : `已停止 ${model.name}`, { type: 'ok' })
        await onMutated()
      } catch (err) {
        const msg = describeError(err)
        if (msg) feedback.toast(`${action === 'start' ? '启动' : '停止'} ${model.name} 失败：${msg}`, { type: 'err' })
      } finally {
        setPendingAct(null)
      }
    })
  }

  async function handleApplyTune() {
    if (!canOperate || !tuneDirty) return
    if (!Number.isInteger(parsedW) || parsedW < 1) {
      feedback.toast('Workers 必须为 ≥ 1 的整数', { type: 'err' })
      return
    }
    if (!Number.isFinite(parsedQ) || parsedQ < 0) {
      feedback.toast('QPS 必须为 ≥ 0 的数值', { type: 'err' })
      return
    }

    if (parsedW > SOFT_W || parsedQ > SOFT_Q) {
      const confirmed = await feedback.confirm({
        title: '高负载档位确认',
        message: `模型 ${model.name} 目标档位 Workers=${parsedW} / QPS=${parsedQ} 超过建议阈值（Workers > ${SOFT_W} 或 QPS > ${SOFT_Q}），确认应用？`,
        confirmText: '确认应用',
        danger: true,
      })
      if (!confirmed) return
    }

    await tuneSubmit.run(async () => {
      const fromW = model.workers
      const fromQ = model.qps
      try {
        const res = await sendJSON<TuneModelResponse>('PATCH', `${API}/models/${encodeURIComponent(model.name)}`, {
          workers: parsedW,
          qps: parsedQ,
        })
        feedback.toast(
          `已应用：Workers ${fromW}→${parsedW}，QPS ${fromQ}→${parsedQ}${res?.restarted ? '（已重启）' : ''}`,
          { type: 'ok' },
        )
        prevCfgRef.current = { workers: parsedW, qps: parsedQ }
        await onMutated()
      } catch (err) {
        const msg = describeError(err)
        if (msg) feedback.toast(`调档失败：${msg}`, { type: 'err' })
      }
    })
  }

  const busyAny = controlSubmit.busy || tuneSubmit.busy

  return (
    <section className="flex min-w-0 flex-col gap-3 rounded-xl border border-line bg-white p-4 shadow-[0_2px_7px_#132a4610]">
      <header className="flex items-center gap-2">
        <span className="num shrink-0 rounded bg-slate-100 px-1.5 py-0.5 font-mono text-[11px] font-medium text-muted">
          CH/{String(index + 1).padStart(2, '0')}
        </span>
        <h3 className="min-w-0 flex-1 truncate text-[15px] font-semibold text-ink" title={model.name}>
          {model.name}
        </h3>
        <Badge tone={running ? 'good' : 'neutral'}>
          <span className={cx('size-1.5 rounded-full', running ? 'bg-emerald-500' : 'bg-slate-400')} />
          {running ? '运行中' : '未运行'}
        </Badge>
      </header>

      <div className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-muted">
        <span>
          并发 <b className="num font-semibold text-ink">{model.workers}</b>
        </span>
        <span>
          QPS <b className="num font-semibold text-ink">{model.qps || '∞'}</b>
        </span>
        <span>{model.stream ? '流式' : '非流式'}</span>
        <span>
          最大 Token <b className="num font-semibold text-ink">{model.max_tokens ? formatCompact(model.max_tokens) : '–'}</b>
        </span>
        {model.prompt_target_tokens > 0 && (
          <span>
            Prompt 目标 <b className="num font-semibold text-ink">{formatCompact(model.prompt_target_tokens)}</b>
          </span>
        )}
        <span title={categories.length ? `题库类目：${categories.join(', ')}` : undefined}>
          题库类目 <b className="num font-semibold text-ink">{categories.length}</b>
        </span>
      </div>

      <div
        className={cx(
          'grid grid-cols-[minmax(0,1fr)_auto] items-center gap-3 rounded-lg border px-3 py-2.5 transition',
          running || tps > 0 ? 'border-teal-200/80 bg-teal-50/60' : 'border-line bg-slate-50/70',
        )}
      >
        <div className="min-w-0">
          <div className="text-[11px] font-medium text-muted">Token/秒 · 60s 平均</div>
          <div className={cx('num mt-0.5 text-2xl font-semibold tracking-tight', running || tps > 0 ? 'text-accent' : 'text-ink')}>
            {formatCompact(Math.round(tps))}
          </div>
          <div className="text-[11px] text-muted">∼ {model.stream ? '流式输出' : '一次性返回'}</div>
        </div>
        <div className="text-right">
          <div className="text-[11px] font-medium text-muted">在途</div>
          <div className={cx('num mt-0.5 text-xl font-semibold', inflight > 0 ? 'text-ink' : 'text-muted')}>{inflight}</div>
        </div>
      </div>

      <Sparkline points={points} />

      <div className="grid grid-cols-3 gap-2">
        <LatencyCell label="P50 延迟" tip={LATENCY_TIPS.p50} value={formatLatencySec(hasLatency ? stats.p50_latency_ms : undefined)} />
        <LatencyCell label="P95 延迟" tip={LATENCY_TIPS.p95} value={formatLatencySec(hasLatency ? stats.p95_latency_ms : undefined)} />
        <LatencyCell label="P99 延迟" tip={LATENCY_TIPS.p99} value={formatLatencySec(hasLatency ? stats.p99_latency_ms : undefined)} alignRight />
      </div>

      <div className="grid grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] items-center gap-2 rounded-lg border border-line/80 bg-slate-50/40 px-3 py-2">
        <div className="min-w-0">
          <div className="text-[11px] text-muted">输入 Token</div>
          <div className="num text-sm font-semibold text-ink">{formatCompact(promptTokens)}</div>
        </div>
        <span className="text-muted" aria-hidden="true">
          →
        </span>
        <div className="min-w-0 text-right">
          <div className="text-[11px] text-muted">输出 Token</div>
          <div className="num text-sm font-semibold text-ink">{formatCompact(completionTokens)}</div>
        </div>
      </div>

      <div className="grid grid-cols-3 gap-2">
        <div className="rounded-lg border border-line px-2.5 py-2">
          <div className="text-[11px] text-muted">请求数</div>
          <div className="num mt-0.5 text-sm font-semibold text-ink">{formatCompact(totalReq)}</div>
        </div>
        <div className="rounded-lg border border-line px-2.5 py-2">
          <div className="text-[11px] text-muted">成功率</div>
          <div className="num mt-0.5 text-sm font-semibold text-ink">{formatPercent(successReq, totalReq)}</div>
          {failedReq > 0 && <div className="num text-[11px] text-rose-600">−{failedReq} 失败</div>}
        </div>
        <div className="rounded-lg border border-line px-2.5 py-2">
          <div className="text-[11px] text-muted">流式数</div>
          <div className="num mt-0.5 text-sm font-semibold text-ink">{formatCompact(streamReq)}</div>
        </div>
      </div>

      <div className="flex flex-wrap gap-1.5">
        {errorEntries.map(([kind, count]) => (
          <Badge key={kind} tone="bad">
            {ERROR_LABEL[kind] ?? kind} {count}
          </Badge>
        ))}
        {canceledReq > 0 && <Badge tone="neutral">已取消 {canceledReq}</Badge>}
        {errorEntries.length === 0 && canceledReq === 0 && <Badge tone="neutral">无错误</Badge>}
      </div>

      <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] items-end gap-2 border-t border-line/80 pt-3">
        <label className="flex min-w-0 flex-col gap-1">
          <span className="text-[11px] font-medium text-muted">Workers</span>
          <input
            type="number"
            min={1}
            step={1}
            disabled={!canOperate || busyAny}
            title={disabledReason}
            value={workersDraft}
            onFocus={() => setFocused(true)}
            onBlur={() => setFocused(false)}
            onChange={(event) => setWorkersDraft(event.target.value)}
            className="num w-full rounded-lg border border-line bg-white px-2.5 py-1.5 text-sm disabled:bg-slate-50 disabled:text-muted"
          />
        </label>
        <label className="flex min-w-0 flex-col gap-1">
          <span className="text-[11px] font-medium text-muted">QPS</span>
          <input
            type="number"
            min={0}
            step={0.5}
            disabled={!canOperate || busyAny}
            title={disabledReason}
            value={qpsDraft}
            onFocus={() => setFocused(true)}
            onBlur={() => setFocused(false)}
            onChange={(event) => setQpsDraft(event.target.value)}
            className="num w-full rounded-lg border border-line bg-white px-2.5 py-1.5 text-sm disabled:bg-slate-50 disabled:text-muted"
          />
        </label>
        <Btn
          size="sm"
          variant={tuneDirty && canOperate ? 'primary' : 'default'}
          disabled={!canOperate || busyAny || !tuneDirty}
          title={disabledReason ?? (!tuneDirty ? '修改 Workers 或 QPS 后可应用' : undefined)}
          onClick={() => void handleApplyTune()}
          className="min-h-[34px]"
        >
          {tuneSubmit.busy ? '应用中…' : running ? '应用并重启' : '应用'}
        </Btn>
      </div>

      <footer className="mt-auto flex items-center gap-2 pt-1">
        <Btn
          variant="primary"
          size="sm"
          className="flex-1"
          disabled={!canOperate || running || busyAny}
          title={disabledReason}
          onClick={() => void handleControl('start')}
        >
          {pendingAct === 'start' ? '启动中…' : '启动'}
        </Btn>
        <Btn
          variant="danger"
          size="sm"
          className="flex-1"
          disabled={!canOperate || !running || busyAny}
          title={disabledReason}
          onClick={() => void handleControl('stop')}
        >
          {pendingAct === 'stop' ? '停止中…' : '停止'}
        </Btn>
        <Btn size="sm" variant="ghost" icon="logs" title="查看该模型最近请求明细" onClick={() => onInspectRecent(model.name)}>
          记录
        </Btn>
      </footer>
    </section>
  )
}
