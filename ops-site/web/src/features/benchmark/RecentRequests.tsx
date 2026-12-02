import { useMemo, useState } from 'react'
import { DataTable, type Column } from '../../components/DataTable'
import { useFeedback } from '../../components/Feedback'
import { Drawer } from '../../components/Overlay'
import { Badge, Btn, ErrorBanner, Select, type Tone } from '../../components/ui'
import { getJSON, withQuery } from '../../lib/api'
import { thousands } from '../../lib/format'
import { useRemote } from '../../lib/useRemote'
import {
  API,
  ERROR_LABEL,
  RECENT_POLL_MS,
  csvEscape,
  formatCompact,
  formatLatencyAuto,
  formatTimestampMs,
  triggerDownload,
  type RecentRequest,
  type RecentResponse,
} from './types'

function statusBadgeFor(req: RecentRequest): { tone: Tone; label: string } {
  if (req.Success) return { tone: 'good', label: req.StatusCode ? `正常 (${req.StatusCode})` : '正常' }
  if (req.ErrorKind === 'canceled') return { tone: 'neutral', label: '已取消' }
  const kindLabel = ERROR_LABEL[req.ErrorKind] || req.ErrorKind || '失败'
  return { tone: 'bad', label: req.StatusCode ? `${kindLabel} (${req.StatusCode})` : kindLabel }
}

function RequestDetailDrawer({ request, onClose }: { request: RecentRequest; onClose: () => void }) {
  const feedback = useFeedback()
  const status = statusBadgeFor(request)

  async function copyError() {
    if (!request.ErrorMsg) return
    try {
      await navigator.clipboard.writeText(request.ErrorMsg)
      feedback.toast('已复制错误信息', { type: 'ok' })
    } catch {
      feedback.toast('复制失败，请手动选中复制', { type: 'err' })
    }
  }

  return (
    <Drawer
      title={`请求明细 #${request.ID}`}
      subtitle={`${request.Model} · ${formatTimestampMs(request.CreatedAt)}`}
      onClose={onClose}
      width="max-w-2xl"
    >
      <div className="space-y-5">
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone={status.tone}>{status.label}</Badge>
          <Badge tone="info">{request.Stream ? '流式' : '非流式'}</Badge>
          {request.UsageEstimated && <Badge tone="warn">Token 估算</Badge>}
          {request.Category && <Badge tone="neutral">类目 · {request.Category}</Badge>}
        </div>

        <dl className="grid grid-cols-2 gap-3 rounded-xl border border-line bg-slate-50/70 p-4 text-sm sm:grid-cols-3">
          <div>
            <dt className="text-xs text-muted">模型</dt>
            <dd className="mt-1 font-medium break-all text-ink">{request.Model || '–'}</dd>
          </div>
          <div>
            <dt className="text-xs text-muted">耗时</dt>
            <dd className="num mt-1 font-semibold text-ink">{formatLatencyAuto(request.LatencyMs)}</dd>
          </div>
          <div>
            <dt className="text-xs text-muted">HTTP 状态码</dt>
            <dd className="num mt-1 font-medium text-ink">{request.StatusCode || '–'}</dd>
          </div>
          <div>
            <dt className="text-xs text-muted">运行 ID</dt>
            <dd className="mt-1 font-mono text-xs break-all text-ink">{request.RunID || '–'}</dd>
          </div>
          <div>
            <dt className="text-xs text-muted">题库模板 ID</dt>
            <dd className="mt-1 font-mono text-xs break-all text-ink">{request.TemplateID || '–'}</dd>
          </div>
          <div>
            <dt className="text-xs text-muted">创建时间</dt>
            <dd className="num mt-1 text-xs text-ink">{formatTimestampMs(request.CreatedAt)}</dd>
          </div>
        </dl>

        <section className="rounded-xl border border-line p-4">
          <h4 className="text-xs font-semibold tracking-wide text-muted uppercase">Token 明细</h4>
          <dl className="mt-3 grid grid-cols-2 gap-3 text-sm sm:grid-cols-3">
            <div>
              <dt className="text-xs text-muted">输入 Token</dt>
              <dd className="num mt-0.5 font-semibold text-ink">{thousands(request.PromptTokens)}</dd>
            </div>
            <div>
              <dt className="text-xs text-muted">输出 Token</dt>
              <dd className="num mt-0.5 font-semibold text-ink">{thousands(request.CompletionTokens)}</dd>
            </div>
            <div>
              <dt className="text-xs text-muted">合计 Token</dt>
              <dd className="num mt-0.5 font-semibold text-accent">{thousands(request.TotalTokens)}</dd>
            </div>
            <div>
              <dt className="text-xs text-muted">缓存读取</dt>
              <dd className="num mt-0.5 text-ink">{thousands(request.CacheReadTokens)}</dd>
            </div>
            <div>
              <dt className="text-xs text-muted">缓存写入</dt>
              <dd className="num mt-0.5 text-ink">{thousands(request.CacheCreationTokens)}</dd>
            </div>
            <div>
              <dt className="text-xs text-muted">思考 Token</dt>
              <dd className="num mt-0.5 text-ink">{thousands(request.ReasoningTokens)}</dd>
            </div>
          </dl>
        </section>

        {request.ErrorMsg && (
          <section className="rounded-xl border border-rose-200 bg-rose-50/70 p-4">
            <div className="flex items-center justify-between gap-2">
              <h4 className="text-xs font-semibold text-rose-800">
                错误详情（{ERROR_LABEL[request.ErrorKind] || request.ErrorKind || 'unknown'}）
              </h4>
              <Btn size="sm" variant="ghost" icon="copy" onClick={() => void copyError()}>
                复制
              </Btn>
            </div>
            <pre className="mt-2 max-h-60 overflow-auto rounded-lg bg-white/90 p-3 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap text-rose-900">
              {request.ErrorMsg}
            </pre>
          </section>
        )}
      </div>
    </Drawer>
  )
}

export function RecentRequests({
  modelNames,
  selectedModel,
  onSelectModel,
  autoPoll,
  refreshSeq,
}: {
  modelNames: string[]
  selectedModel: string
  onSelectModel: (model: string) => void
  autoPoll: boolean
  refreshSeq: number
}) {
  const feedback = useFeedback()
  const [inspecting, setInspecting] = useState<RecentRequest | null>(null)

  const url = withQuery(`${API}/recent`, { model: selectedModel || undefined })
  const recent = useRemote(
    `benchmark:recent:${url}#${refreshSeq}`,
    (signal) => getJSON<RecentResponse>(url, { signal }),
    { pollMs: autoPoll ? RECENT_POLL_MS : undefined },
  )

  const rows = recent.data?.requests ?? []

  const modelOptions = useMemo(() => {
    const names = new Set<string>(modelNames)
    for (const row of rows) {
      if (row.Model) names.add(row.Model)
    }
    if (selectedModel) names.add(selectedModel)
    return [['', '全部模型'] as const, ...Array.from(names).map((name) => [name, name] as const)]
  }, [modelNames, rows, selectedModel])

  function exportCsv() {
    if (!rows.length) {
      feedback.toast('当前没有可导出的请求记录', { type: 'err' })
      return
    }
    const headers = [
      'ID',
      'RunID',
      '时间',
      '模型',
      '类目',
      '模板ID',
      '流式',
      '状态码',
      '是否成功',
      '错误分类',
      '错误信息',
      '耗时(ms)',
      '输入Token',
      '输出Token',
      '缓存读取',
      '缓存写入',
      '思考Token',
      '合计Token',
      'Token估算',
    ]
    const lines = [
      headers.map(csvEscape).join(','),
      ...rows.map((row) =>
        [
          row.ID,
          row.RunID,
          formatTimestampMs(row.CreatedAt),
          row.Model,
          row.Category,
          row.TemplateID,
          row.Stream ? 'true' : 'false',
          row.StatusCode,
          row.Success ? 'true' : 'false',
          row.ErrorKind,
          row.ErrorMsg,
          row.LatencyMs,
          row.PromptTokens,
          row.CompletionTokens,
          row.CacheReadTokens,
          row.CacheCreationTokens,
          row.ReasoningTokens,
          row.TotalTokens,
          row.UsageEstimated ? 'true' : 'false',
        ]
          .map(csvEscape)
          .join(','),
      ),
    ]
    const suffix = selectedModel ? `-${selectedModel.replace(/[^a-z0-9_-]/gi, '_')}` : ''
    const bom = String.fromCharCode(0xfeff)
    triggerDownload(`benchmark-recent${suffix}.csv`, `${bom}${lines.join('\r\n')}`, 'text/csv;charset=utf-8')
    feedback.toast(`已导出 ${rows.length} 条请求记录`, { type: 'ok' })
  }

  const columns: Column<RecentRequest>[] = [
    {
      key: 'CreatedAt',
      title: '时间',
      mobile: 'fold',
      render: (row) => <span className="num text-xs text-muted">{formatTimestampMs(row.CreatedAt)}</span>,
    },
    {
      key: 'Model',
      title: '模型',
      mobile: 'primary',
      render: (row) => <span className="font-medium text-ink">{row.Model || '–'}</span>,
    },
    {
      key: 'Status',
      title: '结果',
      mobile: 'secondary',
      render: (row) => {
        const badge = statusBadgeFor(row)
        return <Badge tone={badge.tone}>{badge.label}</Badge>
      },
    },
    {
      key: 'LatencyMs',
      title: '耗时',
      align: 'right',
      mobile: 'primary',
      render: (row) => formatLatencyAuto(row.LatencyMs),
    },
    {
      key: 'Tokens',
      title: '输入 / 输出 Token',
      align: 'right',
      render: (row) => (
        <span className="inline-flex items-center justify-end gap-1">
          <span>
            {formatCompact(row.PromptTokens)} / {formatCompact(row.CompletionTokens)}
          </span>
          {row.UsageEstimated && (
            <Badge tone="warn" className="px-1.5 py-0 text-[10px]">
              估
            </Badge>
          )}
        </span>
      ),
    },
    {
      key: 'Meta',
      title: '方式 / 类目',
      mobile: 'secondary',
      render: (row) => (
        <span className="inline-flex flex-wrap items-center gap-1">
          <Badge tone="info">{row.Stream ? '流式' : '非流式'}</Badge>
          {row.Category && <Badge tone="neutral">{row.Category}</Badge>}
        </span>
      ),
    },
    {
      key: 'ErrorMsg',
      title: '错误信息',
      wrap: true,
      render: (row) =>
        row.ErrorMsg ? (
          <span className="block max-w-[260px] truncate text-xs text-rose-700" title={row.ErrorMsg}>
            {row.ErrorMsg}
          </span>
        ) : (
          <span className="text-muted">—</span>
        ),
    },
  ]

  return (
    <div id="bench-recent" className="space-y-3">
      <ErrorBanner
        message={recent.error && `最近请求记录加载失败：${recent.error}`}
        onRetry={() => void recent.reload()}
      />
      <DataTable
        title="最近请求记录（持久化 · 最多 50 条）"
        rows={rows}
        columns={columns}
        rowKey={(row) => String(row.ID)}
        loading={recent.loading}
        empty={selectedModel ? `模型 ${selectedModel} 暂无持久化请求记录` : '暂无持久化请求记录（启动压测后将自动落库）'}
        onRowClick={setInspecting}
        actions={(row) => (
          <Btn size="sm" variant="ghost" onClick={() => setInspecting(row)}>
            详情
          </Btn>
        )}
        extra={
          <div className="flex flex-wrap items-center gap-2">
            <Select
              ariaLabel="按模型筛选最近请求"
              className="w-48"
              value={selectedModel}
              options={modelOptions}
              onChange={onSelectModel}
            />
            <Btn size="sm" icon="refresh" disabled={recent.loading || recent.refreshing} onClick={() => void recent.reload()}>
              刷新
            </Btn>
            <Btn size="sm" icon="download" disabled={rows.length === 0} onClick={exportCsv}>
              导出 CSV
            </Btn>
          </div>
        }
      />
      {inspecting && <RequestDetailDrawer request={inspecting} onClose={() => setInspecting(null)} />}
    </div>
  )
}
