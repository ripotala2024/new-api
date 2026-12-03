import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from 'react'
import { useApp, useCanWrite } from '../../app/context'
import { DataTable, type Column } from '../../components/DataTable'
import { useFeedback } from '../../components/Feedback'
import { Icon } from '../../components/Icon'
import { Drawer, Modal } from '../../components/Overlay'
import {
  Badge,
  Btn,
  ErrorBanner,
  Field,
  Input,
  Metric,
  PageHeader,
  Segmented,
  Select,
  Switch,
  cx,
  type Tone,
} from '../../components/ui'
import { describeError, getJSON, sendJSON, withQuery } from '../../lib/api'
import { ago, formatDateTimeSeconds } from '../../lib/format'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import type {
  BillingAlertRecord,
  BillingHistoryRecord,
  BillingReceipt,
  BillingResult,
  NotificationConfig,
  RecordsPage,
  ResolveRequestPayload,
  ResolveResponse,
  StationItem,
  ViewTab,
} from './types'

const API = '/f/billingalert/api'
const NAV_ID = 'billingalert'
const READONLY_TITLE = '只读权限，无法操作'
const AUTO_REFRESH_MS = 60_000
const AMOUNT_PATTERN = /^[0-9]{1,18}(\.[0-9]{1,6})?$/
const NON_NEG_INT_PATTERN = /^[0-9]+$/

const STATUS_NAMES: Record<string, string> = {
  failed: '回查失败',
  skipped: '未能回查',
  warning: '上游流异常',
}

const REASON_LABELS: Record<string, string> = {
  http_404: '上游暂未找到用量',
  scanner_error: '读取上游流时中断',
  client_gone: '客户端断开连接',
  missing_lookup_parameters: '缺少回查所需参数',
  usage_not_available: '上游未返回可用用量',
  transport_error: '上游连接异常',
  timeout: '流式响应超时',
  eof: '流提前结束',
}

const OUTCOME_BADGES: Record<string, readonly [Tone, string]> = {
  done: ['good', '已处理'],
  dismissed: ['good', '无需回填'],
  failed: ['warn', '未确认'],
  log_pending: ['info', '已调账，日志待更新'],
  processing: ['warn', '未返回结果'],
}

const METHOD_LABELS: Record<string, string> = {
  manual: '手动调整',
  upstream: '同步上游',
  dismiss: '不需要处理',
}

type SortField = 'time' | 'amount'
type SortOrder = 'asc' | 'desc'

const TOKEN_FIELDS: ReadonlyArray<readonly [string, 'input_tokens' | 'cache_tokens' | 'cache_creation_tokens' | 'output_tokens']> = [
  ['输入', 'input_tokens'],
  ['缓存读取', 'cache_tokens'],
  ['缓存创建', 'cache_creation_tokens'],
  ['输出', 'output_tokens'],
]

const dayFormatter = new Intl.DateTimeFormat('zh-CN', { year: 'numeric', month: '2-digit', day: '2-digit' })
const clockFormatter = new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
const numberFormatter = new Intl.NumberFormat('zh-CN')

function formatNum(value: number | null | undefined) {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—'
  return numberFormatter.format(value)
}

function formatQuota(value: number) {
  return `${formatNum(value)} quota`
}

function formatDollars(quota: number, unit: number) {
  return `$${(quota / unit).toFixed(6)}`
}

function formatCharge(quota: number, unit?: number) {
  return unit && unit > 0 ? formatDollars(quota, unit) : formatQuota(quota)
}

function formatManualTokens(input?: number, cache?: number, cacheCreation?: number, output?: number) {
  const parts = [
    ['输入', input],
    ['缓存读取', cache],
    ['缓存创建', cacheCreation],
    ['输出', output],
  ] as const
  return parts
    .filter(([, count]) => count !== undefined && count !== null)
    .map(([label, count]) => `${label} ${formatNum(count)}`)
    .join(' · ')
}

function dateToSinceSeconds(value: string) {
  if (!value) return undefined
  const ms = new Date(`${value}T00:00:00`).getTime()
  return Number.isFinite(ms) && ms >= 0 ? Math.floor(ms / 1000) : undefined
}

function parseNonNegativeInt(raw: string): number | null {
  const trimmed = raw.trim()
  if (!NON_NEG_INT_PATTERN.test(trimmed)) return null
  const parsed = Number(trimmed)
  if (!Number.isSafeInteger(parsed) || parsed < 0) return null
  return parsed
}

function resultHeadline(outcome: string, result?: BillingResult) {
  if (outcome === 'dismissed') return '已标记为不需要处理'
  if (outcome === 'log_pending') return '已调账，日志待更新'
  if (result?.already_applied) return '已找到既有调账凭证'
  return '调账完成'
}

type LatestResult = {
  alert: BillingAlertRecord
  outcome: string
  result?: BillingResult
}

type DetailTarget =
  | { kind: 'pending'; record: BillingAlertRecord }
  | { kind: 'history'; record: BillingHistoryRecord }

type ResolveOutcome = { ok: true } | { ok: false; error: string }

function TimestampCell({ seconds }: { seconds: number }) {
  if (!seconds || seconds <= 0) return <span className="text-muted">—</span>
  const date = new Date(seconds * 1000)
  return (
    <div className="leading-snug">
      <div className="num font-semibold text-ink">{clockFormatter.format(date)}</div>
      <div className="num text-xs text-muted">{dayFormatter.format(date)}</div>
    </div>
  )
}

function IdentityCell({ record }: { record: BillingAlertRecord }) {
  return (
    <div className="min-w-[11rem] max-w-[20rem] whitespace-normal break-all">
      <div className="font-semibold text-ink">{record.model || '未知模型'}</div>
      <details className="mt-1 text-xs text-muted">
        <summary
          className="cursor-pointer select-none truncate font-mono text-[11px] hover:text-ink"
          title="展开查看请求 ID 和上游 ID"
        >
          {record.request_id}
        </summary>
        <dl className="mt-1.5 space-y-1 rounded-md border border-line bg-slate-50 p-2 text-[11px]">
          <div>
            <dt className="text-muted">请求 ID</dt>
            <dd className="font-mono text-ink select-all">{record.request_id}</dd>
          </div>
          {record.upstream_request_id && (
            <div>
              <dt className="text-muted">上游 ID</dt>
              <dd className="font-mono text-ink select-all">{record.upstream_request_id}</dd>
            </div>
          )}
        </dl>
      </details>
    </div>
  )
}

function ChargeChangeBlock({ receipt, quotaPerUnit }: { receipt: BillingReceipt; quotaPerUnit?: number }) {
  const delta = receipt.new_quota - receipt.old_quota
  const summary = delta === 0 ? '扣费不变' : `${delta < 0 ? '退回' : '补扣'} ${formatCharge(Math.abs(delta), quotaPerUnit)}`
  const summaryTone = delta < 0 ? 'text-emerald-700' : delta > 0 ? 'text-rose-600' : 'text-ink'
  const range =
    quotaPerUnit && quotaPerUnit > 0
      ? `${formatDollars(receipt.old_quota, quotaPerUnit)} → ${formatDollars(receipt.new_quota, quotaPerUnit)}`
      : `${formatNum(receipt.old_quota)} → ${formatQuota(receipt.new_quota)}`
  return (
    <div className="leading-snug">
      <div className={cx('num font-semibold', summaryTone)}>{summary}</div>
      <div className="num mt-0.5 text-xs text-muted">{range}</div>
    </div>
  )
}

function UsageChangeBlock({ alert, response }: { alert: BillingAlertRecord; response?: BillingResult }) {
  const original = response?.original_tokens ?? {
    input_tokens: alert.input,
    cache_tokens: alert.cache,
    cache_creation_tokens: alert.cache_creation ?? 0,
    output_tokens: alert.output,
  }
  const corrected = response?.corrected_tokens
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-2.5 gap-y-0.5 text-xs">
      {TOKEN_FIELDS.map(([label, key]) => {
        const beforeValue = original[key]
        const beforeText = beforeValue === undefined || beforeValue === null ? '—' : formatNum(beforeValue)
        const afterValue = corrected?.[key]
        const afterMissing = Boolean(corrected) && (afterValue === undefined || afterValue === null)
        const display = corrected ? `${beforeText} → ${afterMissing ? '—' : formatNum(afterValue)}` : beforeText
        return (
          <div key={key} className="contents">
            <dt className="text-muted">{label}</dt>
            <dd className="num text-right font-medium text-ink" title={afterMissing ? '该凭证未记录修正值' : undefined}>
              {display}
            </dd>
          </div>
        )
      })}
    </dl>
  )
}

function OriginalUsageBlock({ record }: { record: BillingAlertRecord }) {
  const rows: ReadonlyArray<readonly [string, number]> = [
    ['输入', record.input],
    ['缓存读取', record.cache],
    ['缓存创建', record.cache_creation ?? 0],
    ['输出', record.output],
  ]
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-2.5 gap-y-0.5 text-xs">
      {rows.map(([label, count]) => (
        <div key={label} className="contents">
          <dt className="text-muted">{label}</dt>
          <dd className="num text-right font-medium text-ink">{formatNum(count)}</dd>
        </div>
      ))}
    </dl>
  )
}

function LatestReceiptCard({
  latest,
  onViewHistory,
  onDismiss,
}: {
  latest: LatestResult
  onViewHistory: () => void
  onDismiss: () => void
}) {
  const headline = resultHeadline(latest.outcome, latest.result)
  const isDismissed = latest.outcome === 'dismissed'
  const isPendingLog = latest.outcome === 'log_pending'
  return (
    <section
      aria-labelledby="ba-latest-result-title"
      className={cx(
        'rounded-xl border p-4 shadow-[0_2px_7px_#132a4610]',
        isPendingLog ? 'border-sky-200 bg-sky-50/70' : 'border-emerald-200 bg-emerald-50/70',
      )}
    >
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2">
            <h2
              id="ba-latest-result-title"
              role="status"
              className={cx('text-[15px] font-semibold', isPendingLog ? 'text-sky-800' : 'text-emerald-800')}
            >
              {headline}
            </h2>
            {!isDismissed && latest.result && latest.result.receipt.id > 0 && (
              <Badge tone={isPendingLog ? 'info' : 'good'}>凭证 #{latest.result.receipt.id}</Badge>
            )}
          </div>
          <p className="mt-1 break-all font-mono text-xs text-muted">{latest.alert.request_id}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Btn size="sm" onClick={onViewHistory}>
            查看处理历史
          </Btn>
          <Btn size="sm" variant="ghost" onClick={onDismiss}>
            关闭
          </Btn>
        </div>
      </div>
      {!isDismissed && latest.result && (
        <div className="mt-4 grid grid-cols-1 gap-4 border-t border-black/5 pt-3 sm:grid-cols-2">
          <div>
            <h3 className="mb-1 text-xs font-semibold text-muted">扣费变化</h3>
            <ChargeChangeBlock receipt={latest.result.receipt} quotaPerUnit={latest.alert.quota_per_unit} />
          </div>
          <div>
            <h3 className="mb-1 text-xs font-semibold text-muted">用量变化（token）</h3>
            <div className="max-w-xs">
              <UsageChangeBlock alert={latest.alert} response={latest.result} />
            </div>
          </div>
        </div>
      )}
    </section>
  )
}

function ManualAdjustModal({
  record,
  station,
  canWrite,
  busy,
  onClose,
  onSubmit,
}: {
  record: BillingAlertRecord
  station: string
  canWrite: boolean
  busy: boolean
  onClose: () => void
  onSubmit: (record: BillingAlertRecord, body: ResolveRequestPayload, station: string) => Promise<ResolveOutcome>
}) {
  const [amount, setAmount] = useState('')
  const [inputTokens, setInputTokens] = useState(String(record.input))
  const [cacheTokens, setCacheTokens] = useState(String(record.cache))
  const [cacheCreationTokens, setCacheCreationTokens] = useState(String(record.cache_creation ?? 0))
  const [outputTokens, setOutputTokens] = useState(String(record.output))
  const [error, setError] = useState('')

  const originalCharge =
    record.quota_per_unit && record.quota_per_unit > 0
      ? `${formatDollars(record.quota, record.quota_per_unit)} · ${formatQuota(record.quota)}`
      : formatQuota(record.quota)

  async function submitForm() {
    if (!canWrite || busy) return
    const trimmedAmount = amount.trim()
    const parsedInput = parseNonNegativeInt(inputTokens)
    const parsedCache = parseNonNegativeInt(cacheTokens)
    const parsedCacheCreation = parseNonNegativeInt(cacheCreationTokens)
    const parsedOutput = parseNonNegativeInt(outputTokens)
    if (
      !AMOUNT_PATTERN.test(trimmedAmount) ||
      parsedInput === null ||
      parsedCache === null ||
      parsedCacheCreation === null ||
      parsedOutput === null
    ) {
      setError('请填写有效的最终美元金额（最多 6 位小数）和非负整数 token')
      return
    }
    setError('')
    const result = await onSubmit(
      record,
      {
        method: 'manual',
        amount_usd: trimmedAmount,
        input_tokens: parsedInput,
        cache_tokens: parsedCache,
        cache_creation_tokens: parsedCacheCreation,
        output_tokens: parsedOutput,
      },
      station,
    )
    if (result.ok) {
      onClose()
    } else if (result.error) {
      setError(result.error)
    }
  }

  function handleSubmit(event: FormEvent) {
    event.preventDefault()
    void submitForm()
  }

  return (
    <Modal
      title="手动调整扣费"
      mode="form"
      size="sm"
      onClose={() => {
        if (!busy) onClose()
      }}
      footer={
        <>
          <Btn disabled={busy} onClick={onClose}>
            取消
          </Btn>
          <Btn
            variant="primary"
            disabled={!canWrite || busy}
            title={canWrite ? undefined : READONLY_TITLE}
            onClick={() => void submitForm()}
          >
            {busy ? '正在等待业务站处理…' : '确认调账'}
          </Btn>
        </>
      }
    >
      <form className="space-y-4" onSubmit={handleSubmit}>
        <p className="break-all text-xs text-muted">{[record.model, record.request_id].filter(Boolean).join(' · ')}</p>
        <dl className="rounded-lg border border-line bg-slate-50 px-3.5 py-2.5 text-sm">
          <div className="flex items-center justify-between gap-3">
            <dt className="text-xs font-medium text-muted">原扣费</dt>
            <dd className="num font-semibold text-ink">{originalCharge}</dd>
          </div>
        </dl>
        <Input
          label="最终应收（美元）"
          type="text"
          inputMode="decimal"
          value={amount}
          onChange={setAmount}
          disabled={busy}
          placeholder="例如 0 或 0.125000"
          hint="填写这条请求应收的总额。填 0 将全额退回原扣费。"
        />
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Input
            label="输入 token"
            type="number"
            inputMode="numeric"
            min={0}
            max={9007199254740991}
            step={1}
            value={inputTokens}
            onChange={setInputTokens}
            disabled={busy}
          />
          <Input
            label="缓存读取 token"
            type="number"
            inputMode="numeric"
            min={0}
            max={9007199254740991}
            step={1}
            value={cacheTokens}
            onChange={setCacheTokens}
            disabled={busy}
          />
          <Input
            label="缓存创建 token"
            type="number"
            inputMode="numeric"
            min={0}
            max={9007199254740991}
            step={1}
            value={cacheCreationTokens}
            onChange={setCacheCreationTokens}
            disabled={busy}
          />
          <Input
            label="输出 token"
            type="number"
            inputMode="numeric"
            min={0}
            max={9007199254740991}
            step={1}
            value={outputTokens}
            onChange={setOutputTokens}
            disabled={busy}
          />
        </div>
        {error && (
          <p role="alert" className="rounded-lg border border-rose-200 bg-rose-50 px-3 py-2 text-xs break-words text-rose-700">
            {error}
          </p>
        )}
        <button type="submit" className="hidden" aria-hidden="true" tabIndex={-1} />
      </form>
    </Modal>
  )
}

function CopyableId({ label, value }: { label: string; value: string }) {
  const feedback = useFeedback()
  async function copy() {
    try {
      await navigator.clipboard.writeText(value)
      feedback.toast(`已复制${label}`, { type: 'ok' })
    } catch {
      feedback.toast('复制失败，请手动选中复制', { type: 'err' })
    }
  }
  return (
    <div className="flex items-start justify-between gap-2 rounded-lg border border-line bg-slate-50 px-3 py-2">
      <div className="min-w-0">
        <div className="text-[11px] font-medium text-muted">{label}</div>
        <div className="mt-0.5 break-all font-mono text-xs text-ink select-all">{value}</div>
      </div>
      <Btn size="sm" variant="ghost" icon="copy" ariaLabel={`复制${label}`} onClick={() => void copy()} />
    </div>
  )
}

function BillingDetailDrawer({
  target,
  canWrite,
  busy,
  onClose,
  onSync,
  onRetryLog,
  onOpenManual,
  onDismiss,
}: {
  target: DetailTarget
  canWrite: boolean
  busy: boolean
  onClose: () => void
  onSync: (record: BillingAlertRecord) => void
  onRetryLog: (record: BillingAlertRecord) => void
  onOpenManual: (record: BillingAlertRecord) => void
  onDismiss: (record: BillingAlertRecord) => void
}) {
  const alert = target.kind === 'pending' ? target.record : target.record.alert
  const history = target.kind === 'history' ? target.record : null
  const reasonCode = alert.end_reason || alert.reason
  const reasonText = reasonCode ? REASON_LABELS[reasonCode] || reasonCode : '—'
  const statusLabel = STATUS_NAMES[alert.status] || alert.status || '—'
  const response = history?.result?.response
  const receipt = response?.receipt
  const outcomeEntry = history ? OUTCOME_BADGES[history.outcome] : undefined

  return (
    <Drawer
      title={history ? `处理记录 #${history.id}` : `异常记录 #${alert.id}`}
      subtitle={alert.model || '未知模型'}
      onClose={onClose}
      width="max-w-xl"
    >
      <div className="space-y-5">
        <div className="space-y-2">
          <CopyableId label="请求 ID" value={alert.request_id} />
          {alert.upstream_request_id && <CopyableId label="上游请求 ID" value={alert.upstream_request_id} />}
        </div>

        <section className="rounded-xl border border-line p-4">
          <h4 className="mb-3 text-xs font-semibold tracking-wide text-muted uppercase">异常快照</h4>
          <dl className="grid grid-cols-2 gap-x-4 gap-y-3 text-sm">
            <div>
              <dt className="text-xs text-muted">发生时间</dt>
              <dd className="num mt-0.5 font-medium">{formatDateTimeSeconds(alert.created_at)}</dd>
            </div>
            <div>
              <dt className="text-xs text-muted">异常状态</dt>
              <dd className="mt-1 flex flex-wrap gap-1">
                <Badge tone={alert.status === 'warning' ? 'warn' : 'bad'}>{statusLabel}</Badge>
                {alert.state === 'log_pending' && <Badge tone="info">已调账 · 日志待更新</Badge>}
              </dd>
            </div>
            <div className="col-span-2">
              <dt className="text-xs text-muted">异常原因</dt>
              <dd className="mt-0.5 text-sm text-ink">
                {reasonText}
                {reasonCode && reasonText !== reasonCode && (
                  <code className="ml-2 rounded bg-slate-100 px-1.5 py-0.5 font-mono text-xs text-muted">{reasonCode}</code>
                )}
              </dd>
            </div>
            <div>
              <dt className="text-xs text-muted">原扣费</dt>
              <dd className="num mt-0.5 font-semibold text-ink">
                {alert.quota_per_unit && alert.quota_per_unit > 0 ? (
                  <>
                    <div>{formatDollars(alert.quota, alert.quota_per_unit)}</div>
                    <div className="text-xs font-normal text-muted">{formatQuota(alert.quota)}</div>
                  </>
                ) : (
                  formatQuota(alert.quota)
                )}
              </dd>
            </div>
            <div>
              <dt className="text-xs text-muted">原用量（token）</dt>
              <dd className="mt-1">
                <OriginalUsageBlock record={alert} />
              </dd>
            </div>
          </dl>
        </section>

        {history && (
          <section className="rounded-xl border border-line p-4">
            <h4 className="mb-3 text-xs font-semibold tracking-wide text-muted uppercase">本次处理记录</h4>
            <dl className="grid grid-cols-2 gap-x-4 gap-y-3 text-sm">
              <div>
                <dt className="text-xs text-muted">处理方式</dt>
                <dd className="mt-0.5 font-medium">{METHOD_LABELS[history.method] || history.method}</dd>
              </div>
              <div>
                <dt className="text-xs text-muted">操作人</dt>
                <dd className="mt-0.5 font-medium">{history.actor || '—'}</dd>
              </div>
              <div>
                <dt className="text-xs text-muted">开始时间</dt>
                <dd className="num mt-0.5">{formatDateTimeSeconds(history.started_at)}</dd>
              </div>
              <div>
                <dt className="text-xs text-muted">完成时间</dt>
                <dd className="num mt-0.5">{formatDateTimeSeconds(history.finished_at)}</dd>
              </div>
              <div>
                <dt className="text-xs text-muted">结果</dt>
                <dd className="mt-1">
                  <Badge tone={outcomeEntry?.[0] ?? 'warn'}>{outcomeEntry?.[1] ?? history.outcome}</Badge>
                </dd>
              </div>
              <div>
                <dt className="text-xs text-muted">扣费变化</dt>
                <dd className="mt-0.5">
                  {receipt ? (
                    <ChargeChangeBlock receipt={receipt} quotaPerUnit={alert.quota_per_unit} />
                  ) : (
                    <span className="num text-xs text-muted">
                      原扣费 {formatCharge(alert.quota, alert.quota_per_unit)}
                    </span>
                  )}
                </dd>
              </div>
              <div className="col-span-2">
                <dt className="text-xs text-muted">用量变化</dt>
                <dd className="mt-1 max-w-xs">
                  <UsageChangeBlock alert={alert} response={response} />
                </dd>
              </div>
              {history.method === 'manual' && (
                <div className="col-span-2">
                  <dt className="text-xs text-muted">提交参数</dt>
                  <dd className="mt-0.5 rounded-lg bg-slate-50 px-3 py-2 text-xs text-ink">
                    提交 ${history.request.amount_usd} ·{' '}
                    {formatManualTokens(
                      history.request.input_tokens,
                      history.request.cache_tokens,
                      history.request.cache_creation_tokens,
                      history.request.output_tokens,
                    )}
                  </dd>
                </div>
              )}
              {(response?.already_applied || history.result?.message || history.result?.code) && (
                <div className="col-span-2">
                  <dt className="text-xs text-muted">附加说明</dt>
                  <dd className="mt-0.5 space-y-1 text-xs text-muted">
                    {response?.already_applied && <div>既有凭证，本次未重复调账</div>}
                    {!response?.already_applied && history.result?.message && <div className="text-ink">{history.result.message}</div>}
                    {history.result?.code && (
                      <div>
                        错误码：<code className="rounded bg-slate-100 px-1.5 py-0.5 font-mono">{history.result.code}</code>
                      </div>
                    )}
                  </dd>
                </div>
              )}
            </dl>
          </section>
        )}

        {target.kind === 'pending' && (
          <div className="flex flex-wrap items-center justify-end gap-2 border-t border-line pt-4">
            {target.record.state === 'log_pending' ? (
              <Btn
                variant="primary"
                disabled={!canWrite || busy}
                title={canWrite ? undefined : READONLY_TITLE}
                onClick={() => onRetryLog(target.record)}
              >
                重试更新日志
              </Btn>
            ) : (
              <>
                <Btn
                  variant={target.record.upstream_abnormal ? 'default' : 'primary'}
                  disabled={!canWrite || busy}
                  title={canWrite ? undefined : READONLY_TITLE}
                  onClick={() => onSync(target.record)}
                >
                  同步上游
                </Btn>
                <Btn
                  disabled={!canWrite || busy}
                  title={canWrite ? undefined : READONLY_TITLE}
                  onClick={() => onOpenManual(target.record)}
                >
                  手动调整
                </Btn>
                <Btn
                  disabled={!canWrite || busy}
                  title={canWrite ? undefined : READONLY_TITLE}
                  onClick={() => onDismiss(target.record)}
                >
                  不需要处理
                </Btn>
              </>
            )}
          </div>
        )}
      </div>
    </Drawer>
  )
}

function NotificationThresholdCard({ canWrite, refreshToken }: { canWrite: boolean; refreshToken: number }) {
  const feedback = useFeedback()
  const [value, setValue] = useState('')
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [statusText, setStatusText] = useState('正在读取通知门槛…')
  const [error, setError] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    setError('')
    setStatusText('正在读取通知门槛…')
    getJSON<NotificationConfig>(`${API}/notification-config`, { signal: controller.signal, cache: 'no-store' })
      .then((cfg) => {
        if (controller.signal.aborted) return
        setValue(cfg.min_amount_usd ?? '0')
        setStatusText('')
      })
      .catch((err) => {
        if (controller.signal.aborted) return
        const message = describeError(err)
        if (message) {
          setError(message)
          setStatusText('')
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })
    return () => controller.abort()
  }, [refreshToken])

  async function handleSubmit(event: FormEvent) {
    event.preventDefault()
    if (!canWrite || loading || saving) return
    const trimmed = value.trim()
    if (!AMOUNT_PATTERN.test(trimmed)) {
      setError('请输入非负美元金额，最多 6 位小数')
      setStatusText('')
      return
    }
    setSaving(true)
    setError('')
    setStatusText('正在保存…')
    try {
      const cfg = await sendJSON<NotificationConfig>('PUT', `${API}/notification-config`, {
        min_amount_usd: trimmed,
      })
      setValue(cfg.min_amount_usd)
      setStatusText('门槛已保存，下次通知检查时生效。')
      feedback.toast('钉钉通知门槛已保存', { type: 'ok' })
    } catch (err) {
      setError(describeError(err) || '保存失败')
      setStatusText('')
    } finally {
      setSaving(false)
    }
  }

  return (
    <section
      aria-labelledby="ba-notification-title"
      className="rounded-xl border border-line bg-white p-4 shadow-[0_2px_7px_#132a4610]"
    >
      <form className="flex flex-wrap items-end justify-between gap-4" onSubmit={(e) => void handleSubmit(e)}>
        <div className="min-w-0 flex-1 basis-72 space-y-1">
          <h2 id="ba-notification-title" className="text-sm font-semibold text-ink">
            钉钉通知门槛
          </h2>
          <p id="ba-notification-help" className="text-xs text-muted">
            适用于所有业务站。填 0 时，所有原扣费非零的异常均可通知。设置正数后，只有可换算为美元且原扣费严格高于门槛的待处理记录会通知。
          </p>
          {error ? (
            <p role="alert" className="text-xs text-rose-600">
              {error}
            </p>
          ) : (
            statusText && (
              <p role="status" className="text-xs text-muted">
                {statusText}
              </p>
            )
          )}
        </div>
        <div className="flex flex-wrap items-end gap-3">
          <Field label="原扣费门槛（美元）" className="w-48">
            <input
              type="text"
              inputMode="decimal"
              maxLength={25}
              autoComplete="off"
              aria-describedby="ba-notification-help"
              value={value}
              readOnly={!canWrite}
              disabled={loading || saving}
              onChange={(event) => setValue(event.target.value)}
              className="w-full rounded-lg border border-line bg-white px-3 py-2 text-sm disabled:bg-slate-50 disabled:text-muted"
            />
          </Field>
          {canWrite && (
            <Btn type="submit" variant="primary" disabled={loading || saving}>
              {saving ? '保存中…' : '保存门槛'}
            </Btn>
          )}
        </div>
      </form>
    </section>
  )
}

export function BillingAlertPage({
  embedded = false,
  canWriteOverride,
}: {
  embedded?: boolean
  canWriteOverride?: boolean
} = {}) {
  const { route, refreshToken } = useApp()
  const canWriteFromContext = useCanWrite(NAV_ID)
  const canWrite = canWriteOverride ?? canWriteFromContext
  const feedback = useFeedback()
  const resolveAction = useSubmitting()

  const [tab, setTab] = useState<ViewTab>('pending')
  const [station, setStation] = useState('')
  const [since, setSince] = useState('')
  const [sortField, setSortField] = useState<SortField>('time')
  const [sortOrder, setSortOrder] = useState<SortOrder>('desc')
  const [autoRefresh, setAutoRefresh] = useState(false)

  const [pendingItems, setPendingItems] = useState<BillingAlertRecord[]>([])
  const [historyItems, setHistoryItems] = useState<BillingHistoryRecord[]>([])
  const [nextCursor, setNextCursor] = useState(0)
  const [loading, setLoading] = useState(false)
  const [loadingMore, setLoadingMore] = useState(false)
  const [listError, setListError] = useState('')
  const [actionError, setActionError] = useState('')
  const [resolvingLabel, setResolvingLabel] = useState('')
  const [loadedAt, setLoadedAt] = useState<number | null>(null)
  const [now, setNow] = useState(() => Date.now())

  const [latestResult, setLatestResult] = useState<LatestResult | null>(null)
  const [adjustTarget, setAdjustTarget] = useState<{ alert: BillingAlertRecord; station: string } | null>(null)
  const [detailTarget, setDetailTarget] = useState<DetailTarget | null>(null)

  const stationsRemote = useRemote('billingalert-stations', (signal) => getJSON<StationItem[]>(`${API}/stations`, { signal }))
  const stationList = stationsRemote.data ?? []

  const generationRef = useRef(0)
  const abortRef = useRef<AbortController | null>(null)
  const stationRef = useRef(station)
  stationRef.current = station
  const nextCursorRef = useRef(nextCursor)
  nextCursorRef.current = nextCursor
  const adjustOpenRef = useRef(false)
  adjustOpenRef.current = adjustTarget !== null

  const preferredStation = route.query.get('station') || new URLSearchParams(window.location.search).get('station') || ''
  const lastPreferredRef = useRef('')

  useEffect(() => {
    if (!stationList.length) {
      if (station !== '') setStation('')
      return
    }
    if (preferredStation && preferredStation !== lastPreferredRef.current && stationList.some((item) => item.id === preferredStation)) {
      lastPreferredRef.current = preferredStation
      setStation(preferredStation)
      setLatestResult(null)
      return
    }
    if (!station || !stationList.some((item) => item.id === station)) {
      const initial =
        preferredStation && stationList.some((item) => item.id === preferredStation)
          ? preferredStation
          : stationList[0].id
      if (preferredStation && initial === preferredStation) lastPreferredRef.current = preferredStation
      setStation(initial)
    }
  }, [stationList, preferredStation, station])

  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 15_000)
    return () => window.clearInterval(timer)
  }, [])

  const loadRecords = useCallback(
    async (append = false) => {
      const targetStation = stationRef.current
      if (!targetStation) {
        abortRef.current?.abort()
        setPendingItems([])
        setHistoryItems([])
        setNextCursor(0)
        setListError('')
        setLoading(false)
        setLoadingMore(false)
        return
      }
      if (append && !nextCursorRef.current) return

      abortRef.current?.abort()
      const controller = new AbortController()
      abortRef.current = controller
      const currentGen = ++generationRef.current

      setListError('')
      if (append) {
        setLoadingMore(true)
      } else {
        setLoading(true)
      }

      const url = withQuery(`${API}/records`, {
        station: targetStation,
        tab,
        sort: tab === 'pending' ? sortField : undefined,
        order: tab === 'pending' ? sortOrder : undefined,
        since: dateToSinceSeconds(since),
        before: append ? nextCursorRef.current : undefined,
      })

      try {
        if (tab === 'history') {
          const data = await getJSON<RecordsPage<BillingHistoryRecord>>(url, { signal: controller.signal, cache: 'no-store' })
          if (currentGen !== generationRef.current) return
          const items = data.items ?? []
          setHistoryItems((current) => (append ? [...current, ...items] : items))
          setNextCursor(data.next ?? 0)
        } else {
          const data = await getJSON<RecordsPage<BillingAlertRecord>>(url, { signal: controller.signal, cache: 'no-store' })
          if (currentGen !== generationRef.current) return
          const items = data.items ?? []
          setPendingItems((current) => (append ? [...current, ...items] : items))
          setNextCursor(data.next ?? 0)
        }
        setLoadedAt(Date.now())
      } catch (err) {
        if (currentGen !== generationRef.current) return
        const message = describeError(err)
        if (message) setListError(message)
      } finally {
        if (currentGen === generationRef.current) {
          setLoading(false)
          setLoadingMore(false)
        }
      }
    },
    [tab, since, sortField, sortOrder],
  )

  const prevScopeRef = useRef('')

  useEffect(() => {
    const scopeKey = `${station}|${tab}|${since}|${sortField}|${sortOrder}`
    if (prevScopeRef.current !== scopeKey) {
      prevScopeRef.current = scopeKey
      setPendingItems([])
      setHistoryItems([])
      setNextCursor(0)
      setActionError('')
    }
    void loadRecords(false)
  }, [station, tab, since, sortField, sortOrder, refreshToken, loadRecords])

  useEffect(() => () => abortRef.current?.abort(), [])

  useEffect(() => {
    if (!autoRefresh || !station) return
    let missed = false
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'hidden') {
        missed = true
        return
      }
      if (!adjustOpenRef.current && !resolveAction.busy) {
        void loadRecords(false)
      }
    }, AUTO_REFRESH_MS)
    const onVisible = () => {
      if (document.visibilityState === 'visible' && missed && !adjustOpenRef.current && !resolveAction.busy) {
        missed = false
        void loadRecords(false)
      }
    }
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [autoRefresh, station, loadRecords, resolveAction.busy])

  const executeResolve = useCallback(
    async (record: BillingAlertRecord, body: ResolveRequestPayload, targetStation: string): Promise<ResolveOutcome> => {
      const outcome = await resolveAction.run(async (): Promise<ResolveOutcome> => {
        setActionError('')
        setResolvingLabel(
          body.method === 'upstream'
            ? '正在查询上游用量…'
            : body.method === 'dismiss'
              ? '正在保存核查结果…'
              : '正在等待业务站处理…',
        )
        try {
          const data = await sendJSON<ResolveResponse>(
            'POST',
            withQuery(`${API}/records/${record.id}/resolve`, { station: targetStation }),
            body,
          )
          if (targetStation === stationRef.current) {
            setLatestResult({ alert: record, outcome: data.outcome, result: data.result })
          }
          feedback.toast(resultHeadline(data.outcome, data.result), { type: 'ok' })
          setDetailTarget(null)
          await loadRecords(false)
          return { ok: true }
        } catch (err) {
          const message = describeError(err)
          await loadRecords(false)
          return { ok: false, error: message }
        } finally {
          setResolvingLabel('')
        }
      })
      return outcome ?? { ok: false, error: '' }
    },
    [resolveAction, feedback, loadRecords],
  )

  const handleSyncUpstream = useCallback(
    async (record: BillingAlertRecord) => {
      const targetStation = stationRef.current
      if (!targetStation) return
      const ok = await feedback.confirm({
        title: '同步上游并重算',
        message: `重新取上游用量并按本站原定价结算，可能退款或补扣。若上游仍为流异常，请核对后手动调整。请确认请求：${record.request_id}`,
        danger: true,
      })
      if (!ok) return
      const result = await executeResolve(record, { method: 'upstream' }, targetStation)
      if (!result.ok && result.error) {
        setActionError(result.error)
        feedback.toast(result.error, { type: 'err', duration: 4000 })
      }
    },
    [feedback, executeResolve],
  )

  const handleRetryLogUpdate = useCallback(
    async (record: BillingAlertRecord) => {
      const targetStation = stationRef.current
      if (!targetStation) return
      const result = await executeResolve(record, { method: 'upstream' }, targetStation)
      if (!result.ok && result.error) {
        setActionError(result.error)
        feedback.toast(result.error, { type: 'err', duration: 4000 })
      }
    },
    [feedback, executeResolve],
  )

  const openManualModal = useCallback((record: BillingAlertRecord) => {
    const targetStation = stationRef.current
    if (!targetStation) return
    setAdjustTarget({ alert: record, station: targetStation })
  }, [])

  const handleDismiss = useCallback(
    async (record: BillingAlertRecord) => {
      const targetStation = stationRef.current
      if (!targetStation) return
      const ok = await feedback.confirm({
        title: '确认不需要处理',
        message: `将这条请求标记为无需回填并移入处理历史。请求 ID ${record.request_id}`,
        confirmText: '确认无需回填',
        danger: false,
      })
      if (!ok) return
      const result = await executeResolve(record, { method: 'dismiss' }, targetStation)
      if (!result.ok && result.error) {
        setActionError(result.error)
        feedback.toast(result.error, { type: 'err', duration: 4000 })
      }
    },
    [feedback, executeResolve],
  )

  const toggleSort = useCallback(
    (field: SortField) => {
      const nextOrder: SortOrder = sortField === field && sortOrder === 'desc' ? 'asc' : 'desc'
      setSortField(field)
      setSortOrder(nextOrder)
    },
    [sortField, sortOrder],
  )

  const stats = useMemo(() => {
    if (tab === 'history') {
      let done = 0
      let logPending = 0
      let failed = 0
      for (const item of historyItems) {
        if (item.outcome === 'done' || item.outcome === 'dismissed') done += 1
        else if (item.outcome === 'log_pending') logPending += 1
        else failed += 1
      }
      return { total: historyItems.length, done, logPending, failed }
    }
    let streamAbnormal = 0
    let lookupFailed = 0
    let logPending = 0
    for (const item of pendingItems) {
      if (item.upstream_abnormal || item.status === 'warning') streamAbnormal += 1
      else lookupFailed += 1
      if (item.state === 'log_pending') logPending += 1
    }
    return { total: pendingItems.length, streamAbnormal, lookupFailed, logPending }
  }, [tab, pendingItems, historyItems])

  const writeTitle = canWrite ? undefined : READONLY_TITLE

  const pendingColumns = useMemo<Column<BillingAlertRecord>[]>(
    () => [
      {
        key: 'created_at',
        title: '发生时间',
        mobile: 'fold',
        render: (record) => <TimestampCell seconds={record.created_at} />,
      },
      {
        key: 'identity',
        title: '请求 / 模型',
        mobile: 'primary',
        wrap: true,
        render: (record) => <IdentityCell record={record} />,
      },
      {
        key: 'status',
        title: '异常原因',
        mobile: 'secondary',
        wrap: true,
        render: (record) => {
          const reasonCode = record.end_reason || record.reason
          const reasonLabel = reasonCode ? REASON_LABELS[reasonCode] || reasonCode : ''
          return (
            <div className="space-y-1 whitespace-normal">
              <div className="flex flex-wrap gap-1">
                <Badge tone={record.status === 'warning' ? 'warn' : 'bad'}>
                  {STATUS_NAMES[record.status] || record.status}
                </Badge>
                {record.state === 'log_pending' && <Badge tone="info">已调账 · 日志待更新</Badge>}
              </div>
              {reasonLabel && (
                <div className="text-xs text-muted" title={reasonCode}>
                  {reasonLabel}
                </div>
              )}
            </div>
          )
        },
      },
      {
        key: 'quota',
        title: '原扣费',
        align: 'right',
        mobile: 'primary',
        render: (record) => (
          <div className="leading-snug">
            <div className="num font-semibold text-ink">
              {record.quota_per_unit && record.quota_per_unit > 0
                ? formatDollars(record.quota, record.quota_per_unit)
                : formatQuota(record.quota)}
            </div>
            {record.quota_per_unit && record.quota_per_unit > 0 ? (
              <div className="num text-xs text-muted">{formatQuota(record.quota)}</div>
            ) : null}
          </div>
        ),
      },
      {
        key: 'usage',
        title: '原用量',
        mobile: 'fold',
        render: (record) => <OriginalUsageBlock record={record} />,
      },
    ],
    [],
  )

  const historyColumns = useMemo<Column<BillingHistoryRecord>[]>(
    () => [
      {
        key: 'started_at',
        title: '操作时间',
        mobile: 'fold',
        render: (record) => <TimestampCell seconds={record.started_at} />,
      },
      {
        key: 'identity',
        title: '请求 / 模型',
        mobile: 'primary',
        wrap: true,
        render: (record) => <IdentityCell record={record.alert} />,
      },
      {
        key: 'operator',
        title: '处理方式',
        mobile: 'fold',
        render: (record) => (
          <div className="leading-snug">
            <div className="font-semibold text-ink">{METHOD_LABELS[record.method] || record.method}</div>
            <div className="text-xs text-muted">{record.actor || '—'}</div>
          </div>
        ),
      },
      {
        key: 'amount',
        title: '扣费变化',
        align: 'right',
        mobile: 'primary',
        render: (record) => {
          const receipt = record.result?.response?.receipt
          if (receipt) return <ChargeChangeBlock receipt={receipt} quotaPerUnit={record.alert.quota_per_unit} />
          return (
            <span className="num text-xs text-muted">
              原扣费 {formatCharge(record.alert.quota, record.alert.quota_per_unit)}
            </span>
          )
        },
      },
      {
        key: 'usage',
        title: '用量变化',
        mobile: 'fold',
        wrap: true,
        render: (record) => (
          <div className="min-w-[11rem] space-y-1 whitespace-normal">
            <UsageChangeBlock alert={record.alert} response={record.result?.response} />
            {record.method === 'manual' && (
              <div className="text-[11px] text-muted">
                提交 ${record.request.amount_usd} ·{' '}
                {formatManualTokens(
                  record.request.input_tokens,
                  record.request.cache_tokens,
                  record.request.cache_creation_tokens,
                  record.request.output_tokens,
                )}
              </div>
            )}
          </div>
        ),
      },
      {
        key: 'outcome',
        title: '结果',
        mobile: 'secondary',
        wrap: true,
        render: (record) => {
          const response = record.result?.response
          const note = response?.already_applied ? '既有凭证，本次未重复调账' : record.result?.message
          const badge = OUTCOME_BADGES[record.outcome]
          return (
            <div className="max-w-[14rem] space-y-1 whitespace-normal">
              <Badge tone={badge?.[0] ?? 'warn'}>{badge?.[1] ?? record.outcome}</Badge>
              {note && <div className="text-xs text-muted">{note}</div>}
              {record.result?.code && <div className="font-mono text-[11px] text-muted">{record.result.code}</div>}
            </div>
          )
        },
      },
    ],
    [],
  )

  const stationOptions = stationList.length
    ? stationList.map((item) => [item.id, item.name || item.id] as const)
    : ([['', '暂无业务站']] as const)

  const noStations = !stationsRemote.loading && !stationsRemote.error && stationList.length === 0
  const combinedError = stationsRemote.error || listError
  const loadedCount = tab === 'history' ? historyItems.length : pendingItems.length

  const loadMoreFooter =
    nextCursor > 0 ? (
      <div className="flex items-center justify-center border-t border-line px-5 py-3">
        <Btn size="sm" disabled={loadingMore} onClick={() => void loadRecords(true)}>
          {loadingMore ? '正在加载更多…' : '加载更多'}
        </Btn>
      </div>
    ) : undefined

  return (
    <>
      {!embedded && (
        <PageHeader
          title="扣费异常预警"
          description="核对异常请求的用量与扣费，确认后再调账 · 仅监测业务站（非主站），每 60 秒采集"
        />
      )}

      {!canWrite && (
        <p className="flex items-center gap-1.5 text-xs text-muted">
          <Icon name="shield" size={14} /> 当前账号对本页只有查看权限，调账操作已禁用
        </p>
      )}

      <ErrorBanner
        message={combinedError && `加载失败：${combinedError}`}
        onRetry={() => {
          if (stationsRemote.error) void stationsRemote.reload()
          else void loadRecords(false)
        }}
      />
      <ErrorBanner message={actionError} onClose={() => setActionError('')} />

      <NotificationThresholdCard canWrite={canWrite} refreshToken={refreshToken} />

      {station && (
        <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
          {tab === 'pending' ? (
            <>
              <Metric
                label="已加载待处理"
                value={formatNum(stats.total)}
                small={nextCursor > 0 ? '还有更多记录可加载' : '当前条件已全部加载'}
              />
              <Metric
                label="上游流异常"
                value={formatNum(stats.streamAbnormal)}
                small="建议人工核对后手动调整"
                tone="warn"
              />
              <Metric
                label="回查失败 / 未回查"
                value={formatNum(stats.lookupFailed)}
                small="可尝试同步上游重算"
                tone="bad"
              />
              <Metric
                label="日志待更新"
                value={formatNum(stats.logPending)}
                small="已动账，等待日志回写确认"
                tone="accent"
              />
            </>
          ) : (
            <>
              <Metric
                label="已加载处理记录"
                value={formatNum(stats.total)}
                small={nextCursor > 0 ? '还有更多历史可加载' : '当前条件已全部加载'}
              />
              <Metric label="已完成" value={formatNum(stats.done)} small="含调账确认与无需回填" tone="good" />
              <Metric label="日志待更新" value={formatNum(stats.logPending)} small="账务已生效，日志待同步" tone="accent" />
              <Metric label="未确认 / 失败" value={formatNum(stats.failed)} small="未动账或结果未返回" tone="warn" />
            </>
          )}
        </div>
      )}

      <section className="rounded-xl border border-line bg-white p-4 shadow-[0_2px_7px_#132a4610]">
        <div className="flex flex-wrap items-end justify-between gap-4">
          <div className="flex flex-col gap-1.5">
            <span className="text-xs font-medium text-muted">记录视图</span>
            <Segmented<ViewTab>
              ariaLabel="记录视图"
              value={tab}
              options={[
                ['pending', '待处理'],
                ['history', '处理历史'],
              ]}
              onChange={(next) => {
                if (next !== tab) setTab(next)
              }}
            />
          </div>

          <div className="flex flex-wrap items-end gap-3">
            <Select
              label="业务站"
              className="w-44"
              value={station}
              options={stationOptions}
              disabled={!stationList.length}
              onChange={(next) => {
                setStation(next)
                setLatestResult(null)
              }}
            />
            <Field label={tab === 'history' ? '处理日期起' : '发生日期起'} className="w-44">
              <div className="relative">
                <input
                  type="date"
                  value={since}
                  onChange={(event) => setSince(event.target.value)}
                  className={cx(
                    'w-full rounded-lg border border-line bg-white px-3 py-2.5 text-sm disabled:bg-slate-50 disabled:text-muted',
                    since && 'pr-8',
                  )}
                />
                {since && (
                  <button
                    type="button"
                    aria-label="清空起始日期"
                    className="absolute top-1/2 right-1.5 flex size-6 -translate-y-1/2 items-center justify-center rounded text-muted hover:bg-slate-100 hover:text-ink"
                    onClick={() => setSince('')}
                  >
                    <Icon name="close" size={14} />
                  </button>
                )}
              </div>
            </Field>
            <Btn
              icon="refresh"
              disabled={!station || loading}
              onClick={() => {
                void loadRecords(false)
              }}
            >
              刷新列表
            </Btn>
            {tab === 'pending' && (
              <>
                <Btn
                  variant={sortField === 'time' ? 'primary' : 'default'}
                  disabled={!station || loading}
                  title={`发生时间：点击${sortField === 'time' && sortOrder === 'desc' ? '升序' : '降序'}`}
                  onClick={() => toggleSort('time')}
                >
                  发生时间 {sortField === 'time' ? (sortOrder === 'asc' ? '↑' : '↓') : '↕'}
                </Btn>
                <Btn
                  variant={sortField === 'amount' ? 'primary' : 'default'}
                  disabled={!station || loading}
                  title={`原扣费：点击${sortField === 'amount' && sortOrder === 'desc' ? '升序' : '降序'}`}
                  onClick={() => toggleSort('amount')}
                >
                  原扣费 {sortField === 'amount' ? (sortOrder === 'asc' ? '↑' : '↓') : '↕'}
                </Btn>
              </>
            )}
            <Switch checked={autoRefresh} onChange={setAutoRefresh} disabled={!station} label="60s 自动刷新" />
          </div>
        </div>

        {(resolvingLabel || loadedAt !== null || tab === 'pending') && (
          <div className="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-line pt-3 text-xs text-muted">
            <div className="flex flex-wrap items-center gap-3">
              {resolvingLabel ? (
                <span role="status" className="inline-flex items-center gap-1.5 font-medium text-accent">
                  <span className="size-3 animate-spin rounded-full border-2 border-teal-200 border-t-accent" />
                  {resolvingLabel}
                </span>
              ) : (
                <span>
                  {tab === 'pending'
                    ? '异常记录需要人工核对，可能涉及退款或补扣。'
                    : '展示该业务站的调账操作审计记录，按操作时间倒序排列。'}
                </span>
              )}
            </div>
            {loadedAt !== null && <span className="num">上次刷新：{ago(loadedAt, now)}</span>}
          </div>
        )}
      </section>

      {latestResult && (
        <LatestReceiptCard
          latest={latestResult}
          onViewHistory={() => {
            setLatestResult(null)
            setTab('history')
          }}
          onDismiss={() => setLatestResult(null)}
        />
      )}

      {tab === 'pending' ? (
        <DataTable<BillingAlertRecord>
          title="待处理异常"
          showCount={false}
          extra={
            loadedCount > 0 ? (
              <span className="text-xs text-muted">已加载 {formatNum(loadedCount)} 条待处理记录</span>
            ) : undefined
          }
          rows={pendingItems}
          columns={pendingColumns}
          rowKey={(record) => String(record.id)}
          loading={stationsRemote.loading || loading}
          empty={noStations ? '暂无非主站数据源，请在数据源设置中登记业务站。' : '当前没有待处理的扣费异常。'}
          actionsTitle="处理"
          actions={(record) => (
            <>
              <Btn size="sm" variant="ghost" onClick={() => setDetailTarget({ kind: 'pending', record })}>
                详情
              </Btn>
              {record.state === 'log_pending' ? (
                <Btn
                  size="sm"
                  variant="primary"
                  disabled={!canWrite || resolveAction.busy}
                  title={writeTitle}
                  onClick={() => void handleRetryLogUpdate(record)}
                >
                  重试更新日志
                </Btn>
              ) : (
                <>
                  <Btn
                    size="sm"
                    variant={record.upstream_abnormal ? 'default' : 'primary'}
                    disabled={!canWrite || resolveAction.busy}
                    title={writeTitle}
                    onClick={() => void handleSyncUpstream(record)}
                  >
                    同步上游
                  </Btn>
                  <Btn
                    size="sm"
                    disabled={!canWrite || resolveAction.busy}
                    title={writeTitle}
                    onClick={() => openManualModal(record)}
                  >
                    手动调整
                  </Btn>
                  <Btn
                    size="sm"
                    disabled={!canWrite || resolveAction.busy}
                    title={writeTitle}
                    onClick={() => void handleDismiss(record)}
                  >
                    不需要处理
                  </Btn>
                </>
              )}
            </>
          )}
          footer={loadMoreFooter}
        />
      ) : (
        <DataTable<BillingHistoryRecord>
          title="处理历史"
          showCount={false}
          extra={
            loadedCount > 0 ? (
              <span className="text-xs text-muted">已加载 {formatNum(loadedCount)} 条处理记录</span>
            ) : undefined
          }
          rows={historyItems}
          columns={historyColumns}
          rowKey={(record) => String(record.id)}
          loading={stationsRemote.loading || loading}
          empty={noStations ? '暂无非主站数据源，请在数据源设置中登记业务站。' : '暂无处理历史。'}
          actionsTitle="操作"
          actions={(record) => (
            <Btn size="sm" variant="ghost" onClick={() => setDetailTarget({ kind: 'history', record })}>
              详情
            </Btn>
          )}
          footer={loadMoreFooter}
        />
      )}

      {adjustTarget && (
        <ManualAdjustModal
          record={adjustTarget.alert}
          station={adjustTarget.station}
          canWrite={canWrite}
          busy={resolveAction.busy}
          onClose={() => setAdjustTarget(null)}
          onSubmit={executeResolve}
        />
      )}

      {detailTarget && (
        <BillingDetailDrawer
          target={detailTarget}
          canWrite={canWrite}
          busy={resolveAction.busy}
          onClose={() => setDetailTarget(null)}
          onSync={(record) => void handleSyncUpstream(record)}
          onRetryLog={(record) => void handleRetryLogUpdate(record)}
          onOpenManual={(record) => {
            setDetailTarget(null)
            openManualModal(record)
          }}
          onDismiss={(record) => void handleDismiss(record)}
        />
      )}
    </>
  )
}
