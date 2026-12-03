import { useEffect, useMemo, useState } from 'react'
import { useApp, useCanWrite } from '../../app/context'
import { useFeedback } from '../../components/Feedback'
import { Icon } from '../../components/Icon'
import { Badge, Btn, Empty, ErrorBanner, Metric, PageHeader, Skeleton, cx } from '../../components/ui'
import { SessionExpiredError, describeError, getJSON, isAbort, sendJSON, withQuery } from '../../lib/api'
import { thousands } from '../../lib/format'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import { ChannelCard } from './ChannelCard'
import { BenchmarkSettingsModal } from './BenchmarkSettingsModal'
import { OverviewTable } from './OverviewTable'
import { RecentRequests } from './RecentRequests'
import {
  API,
  NAV_ID,
  POLL_MS,
  READONLY_TITLE,
  formatClock,
  formatCompact,
  triggerDownload,
  type BenchmarkConfigResponse,
  type BenchmarkSnapshot,
  type GroupInfo,
  type MetricsResponse,
  type OverviewTotals,
  type StartAllResponse,
  type StopAllResponse,
  type TimeseriesPoint,
  type TimeseriesResponse,
} from './types'

// 独立时钟子组件：每秒刷新一次且在卸载时清理定时器，避免触发整页重绘。
function LiveClock({ active }: { active: boolean }) {
  const [clock, setClock] = useState(() => formatClock(new Date()))
  useEffect(() => {
    const timer = window.setInterval(() => setClock(formatClock(new Date())), 1000)
    return () => window.clearInterval(timer)
  }, [])
  return (
    <span className="inline-flex items-center gap-1.5 text-xs text-muted">
      <span className={cx('size-2 rounded-full', active ? 'bg-emerald-500' : 'bg-slate-400')} />
      <span className="num font-mono text-ink">{clock}</span>
    </span>
  )
}

async function fetchSnapshot(signal: AbortSignal): Promise<BenchmarkSnapshot> {
  const [config, groups, metrics] = await Promise.all([
    getJSON<BenchmarkConfigResponse>(`${API}/config`, { signal }),
    getJSON<GroupInfo[]>(`${API}/groups`, { signal }),
    getJSON<MetricsResponse>(`${API}/metrics`, { signal }),
  ])

  const models = config.models ?? []
  const entries = await Promise.all(
    models.map(async (model): Promise<readonly [string, TimeseriesPoint[]]> => {
      try {
        const res = await getJSON<TimeseriesResponse>(withQuery(`${API}/timeseries`, { model: model.name }), { signal })
        return [model.name, res.points ?? []] as const
      } catch (err) {
        if (isAbort(err) || err instanceof SessionExpiredError) throw err
        return [model.name, []] as const
      }
    }),
  )

  return {
    config,
    groups: groups ?? [],
    metrics,
    timeseries: Object.fromEntries(entries),
    fetchedAt: Date.now(),
  }
}

export function BenchmarkPage() {
  const { route } = useApp()
  const canWrite = useCanWrite(NAV_ID)
  const feedback = useFeedback()
  const bulkSubmit = useSubmitting()

  const [autoPoll, setAutoPoll] = useState(true)
  const [bulkAction, setBulkAction] = useState<'start-all' | 'stop-all' | null>(null)
  const [recentModel, setRecentModel] = useState(() => route.query.get('model') ?? '')
  const [recentRefreshSeq, setRecentRefreshSeq] = useState(0)
  const [settingsOpen, setSettingsOpen] = useState(false)

  // 地址查询串带 ?model=... 时同步筛选最近请求。
  const modelParam = route.query.get('model')
  useEffect(() => {
    if (modelParam !== null) setRecentModel(modelParam)
  }, [modelParam])

  const snapshot = useRemote('benchmark:snapshot', fetchSnapshot, {
    pollMs: autoPoll ? POLL_MS : undefined,
  })

  const cfg = snapshot.data?.config
  const models = cfg?.models ?? []
  const groups = snapshot.data?.groups ?? []
  const metrics = snapshot.data?.metrics
  const statsByModel = metrics?.models ?? {}
  const timeseries = snapshot.data?.timeseries ?? {}

  const ready = Boolean(cfg?.ready)
  const backendReadonly = Boolean(cfg?.readonly)
  const canOperate = canWrite && ready && !backendReadonly
  const canConfigure = canWrite && Boolean(cfg?.config_editable) && !backendReadonly
  const writeDisabledTitle = !canWrite ? READONLY_TITLE : backendReadonly ? '当前为只读模式' : !ready ? '压测服务未就绪' : undefined

  const { runningSet, groupMap, totalInflight, totalWorkers, totals } = useMemo(() => {
    const running = new Set<string>()
    const byModel: Record<string, GroupInfo> = {}
    let inflight = 0
    for (const group of groups) {
      running.add(group.model)
      byModel[group.model] = group
      inflight += group.inflight || 0
    }
    let workers = 0
    for (const model of models) {
      workers += model.workers || 0
    }
    const agg: OverviewTotals = { pin: 0, pout: 0, tot: 0, req: 0, succ: 0, fail: 0, tokens: 0 }
    for (const stats of Object.values(statsByModel)) {
      agg.req += stats.total || 0
      agg.tokens += stats.total_tokens || 0
      agg.fail += stats.failed || 0
      agg.pin += stats.prompt_tokens || 0
      agg.pout += stats.completion_tokens || 0
      agg.succ += stats.success || 0
    }
    agg.tot = agg.pin + agg.pout
    return {
      runningSet: running,
      groupMap: byModel,
      totalInflight: inflight,
      totalWorkers: workers,
      totals: agg,
    }
  }, [groups, models, statsByModel])

  const runningCount = groups.length
  const totalModels = models.length
  const queueLen = metrics?.recorder_queue ?? 0
  const queueDrops = metrics?.recorder_drops ?? 0

  async function refreshAfterMutation() {
    await snapshot.reload()
    setRecentRefreshSeq((seq) => seq + 1)
  }

  async function runBulk(action: 'start-all' | 'stop-all') {
    if (!canOperate) return
    await bulkSubmit.run(async () => {
      setBulkAction(action)
      try {
        if (action === 'start-all') {
          const res = await sendJSON<StartAllResponse>('POST', `${API}/groups/start-all`)
          const startedCount = res?.started?.length ?? 0
          const skippedCount = res?.skipped?.length ?? 0
          feedback.toast(
            skippedCount > 0 ? `已启动 ${startedCount} 个模型（跳过 ${skippedCount} 个）` : `已启动全部 ${startedCount} 个模型`,
            { type: 'ok' },
          )
        } else {
          const res = await sendJSON<StopAllResponse>('POST', `${API}/groups/stop-all`)
          const stoppedCount = res?.stopped?.length ?? 0
          feedback.toast(`已停止 ${stoppedCount} 个模型`, { type: 'ok' })
        }
        await refreshAfterMutation()
      } catch (err) {
        const msg = describeError(err)
        if (msg) feedback.toast(`${action === 'start-all' ? '全部启动' : '全部停止'}失败：${msg}`, { type: 'err' })
      } finally {
        setBulkAction(null)
      }
    })
  }

  async function copyRunId() {
    if (!cfg?.run_id) return
    try {
      await navigator.clipboard.writeText(cfg.run_id)
      feedback.toast('已复制运行 ID', { type: 'ok' })
    } catch {
      feedback.toast('复制失败，请手动复制', { type: 'err' })
    }
  }

  function exportSnapshot() {
    if (!snapshot.data) {
      feedback.toast('暂无可导出的监控快照', { type: 'err' })
      return
    }
    const shortId = (cfg?.run_id || 'snapshot').slice(0, 8)
    const payload = {
      exported_at: new Date().toISOString(),
      ...snapshot.data,
    }
    triggerDownload(`benchmark-report-${shortId}.json`, JSON.stringify(payload, null, 2), 'application/json;charset=utf-8')
    feedback.toast('已导出压测监控快照（JSON）', { type: 'ok' })
  }

  function jumpToRecent(modelName: string) {
    setRecentModel(modelName)
    document.getElementById('bench-recent')?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  }

  const modeLabel = backendReadonly || !canWrite ? '只读' : '实时'
  const shortRunId = cfg?.run_id ? cfg.run_id.slice(0, 8) : '–'

  return (
    <>
      <PageHeader
        eyebrow="LM/BENCH · Token 压测控制台"
        title="性能压测"
        description="实时观测各模型 Token 吞吐、延迟分位（P50/P95/P99）与异常分类，支持按模型启停压测与持久化明细回查"
        extra={
          <>
            <Btn icon="settings" disabled={!canConfigure} title={!canWrite ? READONLY_TITLE : undefined} onClick={() => setSettingsOpen(true)}>
              压测设置
            </Btn>
            <Btn
              variant="primary"
              icon="zap"
              disabled={!canOperate || bulkSubmit.busy || totalModels === 0 || runningCount >= totalModels}
              title={writeDisabledTitle}
              onClick={() => void runBulk('start-all')}
            >
              {bulkAction === 'start-all' ? '全部启动…' : '全部启动'}
            </Btn>
            <Btn
              variant="danger"
              disabled={!canOperate || bulkSubmit.busy || runningCount === 0}
              title={writeDisabledTitle}
              onClick={() => void runBulk('stop-all')}
            >
              {bulkAction === 'stop-all' ? '全部停止…' : '全部停止'}
            </Btn>
            <Btn
              icon={autoPoll ? 'clock' : 'refresh'}
              onClick={() => setAutoPoll((current) => !current)}
              title={autoPoll ? '暂停 1.5s 自动轮询' : '恢复 1.5s 自动轮询'}
            >
              {autoPoll ? '暂停轮询' : '恢复轮询'}
            </Btn>
            <Btn icon="download" disabled={!snapshot.data} onClick={exportSnapshot}>
              导出报告
            </Btn>
          </>
        }
      />

      {!canWrite && (
        <p className="flex items-center gap-1.5 text-xs text-muted">
          <Icon name="shield" size={14} /> 当前账号对本页只有查看权限，写操作已禁用
        </p>
      )}

      {/* 运行态元信息条：对齐旧控制台顶栏 meta + 轮询指示 + 实时时钟 */}
      <section className="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-xl border border-line bg-white px-4 py-3 text-xs text-muted shadow-[0_2px_6px_#132a4609]">
        <span className="inline-flex items-center gap-1.5">
          <span>运行 ID</span>
          <b className="num font-mono font-semibold text-ink" title={cfg?.run_id || undefined}>
            {shortRunId}
          </b>
          {cfg?.run_id && (
            <button
              type="button"
              onClick={() => void copyRunId()}
              aria-label="复制完整运行 ID"
              title="复制完整运行 ID"
              className="inline-flex rounded p-0.5 text-muted hover:bg-slate-100 hover:text-ink"
            >
              <Icon name="copy" size={13} />
            </button>
          )}
        </span>
        <span className="text-line">|</span>
        <span>
          模型数 <b className="num font-semibold text-ink">{snapshot.data ? totalModels : '–'}</b>
        </span>
        <span className="text-line">|</span>
        <span>
          模式 <b className="font-semibold text-ink">{snapshot.data ? modeLabel : '–'}</b>
        </span>
        <span className="text-line">|</span>
        <span>
          队列 <b className="num font-semibold text-ink">{queueLen}</b>
        </span>
        <span>
          丢弃 <b className={cx('num font-semibold', queueDrops > 0 ? 'text-rose-600' : 'text-ink')}>{queueDrops}</b>
        </span>
        <span className="ml-auto inline-flex flex-wrap items-center gap-3">
          <Badge tone={autoPoll ? 'good' : 'neutral'}>{autoPoll ? '轮询 · 1.5s' : '轮询已暂停'}</Badge>
          <span className="hidden sm:inline">仅拉取 · 无指令队列</span>
          <LiveClock active={autoPoll && !snapshot.error} />
        </span>
      </section>

      {cfg && !cfg.ready && (
        <div
          role="alert"
          className="flex items-start gap-3 rounded-xl border border-amber-200 bg-amber-50 p-3.5 text-sm text-amber-900"
        >
          <Icon name="alert" className="mt-0.5 shrink-0 text-amber-600" />
          <div className="min-w-0 flex-1">
            <div className="font-semibold">压测服务当前未就绪</div>
            <p className="mt-0.5 break-words text-xs leading-relaxed text-amber-800">
              {cfg.init_err || '可通过压测设置配置 SK 和模型；历史请求记录仍可查看。'}
            </p>
          </div>
        </div>
      )}

      <ErrorBanner
        message={snapshot.error && `连接中断 · ${snapshot.error}`}
        onRetry={() => void snapshot.reload()}
      />

      {snapshot.loading ? (
        <div className="rounded-xl border border-line bg-white shadow-[0_2px_7px_#132a4610]">
          <Skeleton rows={4} />
        </div>
      ) : snapshot.data ? (
        <>
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-6">
            <Metric
              label="运行中模型"
              value={runningCount}
              unit={`/ ${totalModels}`}
              tone={runningCount > 0 ? 'good' : undefined}
              small={runningCount > 0 ? '压测进行中' : '全部空闲'}
            />
            <Metric
              label="In-flight（在途）"
              value={totalInflight}
              unit={`/ ${totalWorkers}`}
              tone={totalInflight > 0 ? 'accent' : undefined}
              small="当前并发 / 配置并发上限"
            />
            <Metric label="总请求" value={formatCompact(totals.req)} small={`精确 ${thousands(totals.req)} 次`} />
            <Metric label="总 Token" value={formatCompact(totals.tokens)} small={`输入 ${formatCompact(totals.pin)} · 输出 ${formatCompact(totals.pout)}`} />
            <Metric
              label="失败请求"
              value={formatCompact(totals.fail)}
              tone={totals.fail > 0 ? 'bad' : undefined}
              small={totals.req > 0 ? `成功 ${formatCompact(totals.succ)} 次` : '暂无请求'}
            />
            <Metric
              label="记录器队列"
              value={queueLen}
              tone={queueDrops > 0 ? 'warn' : undefined}
              small={`累计丢弃 ${thousands(queueDrops)} 条`}
            />
          </div>

          <OverviewTable
            models={models}
            statsByModel={statsByModel}
            runningSet={runningSet}
            totals={totals}
            onSelectModel={jumpToRecent}
          />

          <section className="space-y-3">
            <header className="flex flex-wrap items-baseline justify-between gap-2">
              <div className="flex flex-wrap items-baseline gap-2.5">
                <h2 className="text-[15px] font-semibold text-ink">通道面板</h2>
                <p className="text-xs text-muted">Token 吞吐 / 延迟 / 异常</p>
              </div>
              {snapshot.refreshing && (
                <span className="inline-flex items-center gap-1.5 text-xs text-muted">
                  <span className="size-3 animate-spin rounded-full border-2 border-slate-300 border-t-accent" />
                  同步中…
                </span>
              )}
            </header>

            {models.length === 0 ? (
              <div className="rounded-xl border border-line bg-white shadow-[0_2px_7px_#132a4610]">
                <Empty
                  icon="zap"
                  text={
                    cfg && !cfg.ready
                      ? '尚未配置压测模型或可用 SK，请在压测设置中完成配置，无需重启服务。'
                      : '暂无压测模型 · 配置模型后可查看吞吐、延迟和异常。'
                  }
                />
              </div>
            ) : (
              <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
                {models.map((model, index) => (
                  <ChannelCard
                    key={model.name}
                    index={index}
                    model={model}
                    group={groupMap[model.name]}
                    stats={statsByModel[model.name]}
                    points={timeseries[model.name] ?? []}
                    ready={ready}
                    readonly={backendReadonly}
                    canWrite={canWrite}
                    onMutated={refreshAfterMutation}
                    onInspectRecent={jumpToRecent}
                  />
                ))}
              </div>
            )}
          </section>

          <RecentRequests
            modelNames={models.map((model) => model.name)}
            selectedModel={recentModel}
            onSelectModel={setRecentModel}
            autoPoll={autoPoll}
            refreshSeq={recentRefreshSeq}
          />
        </>
      ) : null}
      {settingsOpen && cfg?.defaults && (
        <BenchmarkSettingsModal config={cfg} canWrite={canConfigure} onClose={() => setSettingsOpen(false)} onSaved={refreshAfterMutation} />
      )}
    </>
  )
}
