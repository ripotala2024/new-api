import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useCanWrite } from '../../app/context'
import { useFeedback } from '../../components/Feedback'
import { Icon } from '../../components/Icon'
import {
  Badge,
  Btn,
  Empty,
  ErrorBanner,
  Input,
  PageHeader,
  Panel,
  Segmented,
  Select,
  Skeleton,
  Textarea,
  cx,
} from '../../components/ui'
import { describeError, getJSON, sendJSON } from '../../lib/api'
import { formatDateTimeSeconds } from '../../lib/format'
import { useRemote, useSubmitting } from '../../lib/useRemote'
import type {
  AlertDestination,
  AlertKind,
  AlertPreviewPayload,
  AlertPreviewResponse,
  AlertSendPayload,
  AlertSendResponse,
  AlertStatusResponse,
  DegradeAction,
  SessionSendRecord,
  WebhookHintResponse,
} from './types'

const API = '/f/alert/api'
const NAV_ID = 'alert'
const READONLY_TITLE = '只读权限，无法操作'

const KIND_OPTIONS: ReadonlyArray<readonly [AlertKind, string]> = [
  ['balance', '余额不足告警'],
  ['degrade', '渠道降级命中'],
  ['custom', '自定义 Markdown'],
]

const KIND_LABELS: Record<AlertKind, string> = {
  balance: '余额不足告警',
  degrade: '渠道降级命中',
  custom: '自定义 Markdown',
}

const DEGRADE_ACTION_OPTIONS: ReadonlyArray<readonly [DegradeAction, string]> = [
  ['disable', '自动禁用 + 告警'],
  ['alert', '仅告警'],
  ['noop', '仅记录'],
]

const DEFAULT_CUSTOM_MARKDOWN = '### 测试消息\n\n这是一条来自 ops-site 的测试告警。'

type ChannelTabKey = 'shared' | 'errmon' | 'billing'

type ChannelTabItem = {
  key: ChannelTabKey
  tabLabel: string
  title: string
  roleTag: string
  webhookEnv: string
  secretEnv: string
  destination: AlertDestination
  sources: Array<{ id: string; title: string; detail: string }>
}

function maskWebhookForLog(raw: string) {
  const trimmed = raw.trim()
  if (!trimmed) return 'env 默认通道'
  try {
    const parsed = new URL(trimmed)
    const token = parsed.searchParams.get('access_token')
    if (token) {
      const masked = token.length > 4 ? `****${token.slice(-4)}` : '****'
      parsed.searchParams.set('access_token', masked)
    }
    return parsed.toString().replaceAll('%2A', '*')
  } catch {
    return '自定义 Webhook'
  }
}

function renderInlineBold(text: string): ReactNode {
  const parts: ReactNode[] = []
  const pattern = /\*\*(.+?)\*\*/g
  let lastIndex = 0
  let match: RegExpExecArray | null
  let key = 0
  while ((match = pattern.exec(text)) !== null) {
    if (match.index > lastIndex) {
      parts.push(text.slice(lastIndex, match.index))
    }
    parts.push(
      <strong key={key++} className="font-semibold text-ink">
        {match[1]}
      </strong>,
    )
    lastIndex = pattern.lastIndex
  }
  if (lastIndex < text.length) {
    parts.push(text.slice(lastIndex))
  }
  return parts.length ? parts : text
}

// 纯 React 渲染钉钉 Markdown 预览（支持三级标题、无序列表、引用块与加粗），不使用 dangerouslySetInnerHTML。
function MarkdownPreview({ markdown }: { markdown: string }) {
  const blocks = useMemo(() => {
    const lines = markdown.split('\n')
    const nodes: ReactNode[] = []
    let listItems: string[] = []
    let key = 0

    const flushList = () => {
      if (!listItems.length) return
      const items = listItems
      listItems = []
      nodes.push(
        <ul key={key++} className="my-2 list-disc space-y-1 pl-5 text-ink">
          {items.map((item, idx) => (
            <li key={idx}>{renderInlineBold(item)}</li>
          ))}
        </ul>,
      )
    }

    for (const line of lines) {
      if (/^###\s+/.test(line)) {
        flushList()
        nodes.push(
          <h3 key={key++} className="mb-2 text-[15px] font-semibold text-ink">
            {renderInlineBold(line.replace(/^###\s+/, ''))}
          </h3>,
        )
      } else if (/^-\s+/.test(line)) {
        listItems.push(line.replace(/^-\s+/, ''))
      } else if (/^>\s?/.test(line)) {
        flushList()
        nodes.push(
          <blockquote key={key++} className="my-2 border-l-[3px] border-slate-300 pl-3 text-muted">
            {renderInlineBold(line.replace(/^>\s?/, ''))}
          </blockquote>,
        )
      } else if (line.trim() === '') {
        flushList()
      } else {
        flushList()
        nodes.push(
          <div key={key++} className="text-ink">
            {renderInlineBold(line)}
          </div>,
        )
      }
    }
    flushList()
    return nodes
  }, [markdown])

  if (!markdown.trim()) {
    return <p className="text-xs text-muted">暂无预览内容</p>
  }
  return <div className="space-y-1 text-sm leading-7 break-words">{blocks}</div>
}

function DestinationCard({
  title,
  roleTag,
  webhookEnv,
  secretEnv,
  destination,
  sources,
}: {
  title: string
  roleTag: string
  webhookEnv: string
  secretEnv: string
  destination: AlertDestination
  sources: Array<{ id: string; title: string; detail: string }>
}) {
  const actualWebhookEnv = destination.webhook_env || webhookEnv
  const actualSecretEnv = destination.secret_env || secretEnv
  const isDeprecated = !destination.active

  return (
    <div
      className={
        isDeprecated
          ? 'flex flex-col gap-3 rounded-xl border border-dashed border-amber-300/80 bg-amber-50/35 p-4'
          : 'flex flex-col gap-3 rounded-xl border border-line bg-white p-4 shadow-[0_1px_2px_rgba(15,23,42,0.03)]'
      }
    >
      {/* 标题与状态 */}
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-sm font-semibold text-ink">{title}</span>
            <Badge tone={isDeprecated ? 'warn' : 'info'}>{roleTag}</Badge>
            {isDeprecated ? (
              <Badge tone="warn">历史变量 · 不生效</Badge>
            ) : destination.configured ? (
              <Badge tone="good">已生效</Badge>
            ) : (
              <Badge tone="neutral">未配置</Badge>
            )}
          </div>
          {destination.note && <p className="text-xs text-muted">{destination.note}</p>}
        </div>
      </div>

      {/* 成对环境变量对照表（Webhook + Secret） */}
      <div className="grid grid-cols-1 gap-2 rounded-lg border border-line/80 bg-slate-50/70 p-3 md:grid-cols-2">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center justify-between gap-1.5">
            <span className="text-[11px] font-medium text-muted">参数 1 · Webhook 地址</span>
            <Badge tone={destination.configured ? 'good' : 'neutral'}>
              {destination.configured ? '已配置' : '未配置'}
            </Badge>
          </div>
          <code className="block rounded border border-line bg-white px-2 py-1 font-mono text-xs font-medium break-all text-ink">
            {actualWebhookEnv}
          </code>
          {destination.hint ? (
            <div className="font-mono text-[11px] break-all text-muted" title={destination.hint}>
              当前值：{destination.hint}
            </div>
          ) : (
            <div className="text-[11px] text-muted">
              {isDeprecated ? '无需配置，建议从部署环境变量中清理' : '填入钉钉群机器人 Webhook（https://oapi.dingtalk.com/...）'}
            </div>
          )}
        </div>

        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center justify-between gap-1.5">
            <span className="text-[11px] font-medium text-muted">参数 2 · 加签密钥 Secret</span>
            <Badge tone={destination.secret_configured ? 'good' : 'neutral'}>
              {destination.secret_configured ? '已配置' : '未配置'}
            </Badge>
          </div>
          <code className="block rounded border border-line bg-white px-2 py-1 font-mono text-xs font-medium break-all text-ink">
            {actualSecretEnv}
          </code>
          <div className="text-[11px] text-muted">
            {isDeprecated
              ? '与上方 Webhook 成对的历史变量，当前不会生效'
              : '机器人安全设置选「加签」时必填（SEC 开头）；不加签可留空'}
          </div>
        </div>
      </div>

      {/* 用途与承接的告警来源 */}
      <div className="space-y-1.5">
        <div className="text-[11px] font-medium text-muted">
          {isDeprecated ? '生效说明' : '负责推送的告警'}
        </div>
        {sources.length > 0 ? (
          <div className="flex flex-wrap gap-1.5">
            {sources.map((src) => (
              <span
                key={src.id}
                title={src.detail}
                className="inline-flex items-center gap-1 rounded-md border border-line bg-slate-50 px-2 py-1 text-xs text-ink"
              >
                <span className="font-medium">{src.title}</span>
                <span className="text-[11px] text-muted">· {src.detail}</span>
              </span>
            ))}
          </div>
        ) : (
          <div className="flex flex-wrap gap-1.5">
            {(destination.purposes ?? []).map((item) => (
              <span
                key={item}
                className="inline-flex items-center rounded-md border border-line bg-slate-50 px-2 py-1 text-xs text-muted"
              >
                {item}
              </span>
            ))}
          </div>
        )}
        {destination.fallback && (
          <p className="text-[11px] text-muted">回退规则：{destination.fallback}</p>
        )}
      </div>
    </div>
  )
}

export function AlertPage() {
  const canWrite = useCanWrite(NAV_ID)
  const feedback = useFeedback()
  const sending = useSubmitting()

  const statusRemote = useRemote('alert-status', (signal) => getJSON<AlertStatusResponse>(`${API}/status`, { signal }))
  const hintRemote = useRemote('alert-webhook-hint', (signal) => getJSON<WebhookHintResponse>(`${API}/webhook-hint`, { signal }))

  const [activeChannel, setActiveChannel] = useState<ChannelTabKey>('shared')
  const [kind, setKind] = useState<AlertKind>('balance')
  const [balanceTarget, setBalanceTarget] = useState('国内站')
  const [balanceValue, setBalanceValue] = useState('3.50')
  const [balanceThreshold, setBalanceThreshold] = useState('10')

  const [degradeRule, setDegradeRule] = useState('渠道连续失败')
  const [degradeChannel, setDegradeChannel] = useState('42')
  const [degradeActual, setDegradeActual] = useState('5')
  const [degradeAction, setDegradeAction] = useState<DegradeAction>('disable')

  const [customMarkdown, setCustomMarkdown] = useState(DEFAULT_CUSTOM_MARKDOWN)
  const [webhook, setWebhook] = useState('')
  const [secret, setSecret] = useState('')

  const [previewMarkdown, setPreviewMarkdown] = useState('')
  const [previewLoading, setPreviewLoading] = useState(true)
  const [previewError, setPreviewError] = useState('')
  const [sessionLogs, setSessionLogs] = useState<SessionSendRecord[]>([])

  const previewSeqRef = useRef(0)
  const firstPreviewRef = useRef(true)
  const sendIdRef = useRef(0)

  const previewPayload = useMemo<AlertPreviewPayload>(() => {
    if (kind === 'balance') {
      return {
        kind: 'balance',
        target: balanceTarget,
        balance: Number.parseFloat(balanceValue) || 0,
        threshold: Number.parseFloat(balanceThreshold) || 0,
      }
    }
    if (kind === 'degrade') {
      return {
        kind: 'degrade',
        rule_name: degradeRule,
        channel_id: Number.parseInt(degradeChannel, 10) || 0,
        actual: Number.parseInt(degradeActual, 10) || 0,
        action: degradeAction,
      }
    }
    return {
      kind: 'custom',
      markdown: customMarkdown,
    }
  }, [kind, balanceTarget, balanceValue, balanceThreshold, degradeRule, degradeChannel, degradeActual, degradeAction, customMarkdown])

  const fetchPreview = useCallback(async (payload: AlertPreviewPayload) => {
    const seq = ++previewSeqRef.current
    setPreviewLoading(true)
    setPreviewError('')
    try {
      const data = await sendJSON<AlertPreviewResponse>('POST', `${API}/preview`, payload)
      if (seq !== previewSeqRef.current) return
      setPreviewMarkdown(data.markdown ?? '')
    } catch (err) {
      if (seq !== previewSeqRef.current) return
      const message = describeError(err)
      setPreviewError(message || '预览失败')
    } finally {
      if (seq === previewSeqRef.current) setPreviewLoading(false)
    }
  }, [])

  useEffect(() => {
    const delay = firstPreviewRef.current ? 0 : 200
    firstPreviewRef.current = false
    const timer = window.setTimeout(() => {
      void fetchPreview(previewPayload)
    }, delay)
    return () => window.clearTimeout(timer)
  }, [previewPayload, fetchPreview])

  useEffect(() => () => { previewSeqRef.current += 1 }, [])

  async function handleSend() {
    if (!canWrite) return
    await sending.run(async () => {
      const body: AlertSendPayload = { ...previewPayload }
      const trimmedWebhook = webhook.trim()
      if (trimmedWebhook) body.webhook = trimmedWebhook
      const trimmedSecret = secret.trim()
      if (trimmedSecret) body.secret = trimmedSecret
      const targetChannel = maskWebhookForLog(trimmedWebhook)

      try {
        const res = await sendJSON<AlertSendResponse>('POST', `${API}/send`, body)
        feedback.toast('已发送测试消息', { type: 'ok' })
        sendIdRef.current += 1
        setSessionLogs((current) => [
          {
            id: sendIdRef.current,
            sentAt: Math.floor(Date.now() / 1000),
            kind,
            targetChannel,
            ok: true,
            markdown: res.markdown ?? previewMarkdown,
          },
          ...current.slice(0, 19),
        ])
      } catch (err) {
        const message = describeError(err)
        if (!message) return
        feedback.toast(message, { type: 'err', duration: 3600 })
        sendIdRef.current += 1
        setSessionLogs((current) => [
          {
            id: sendIdRef.current,
            sentAt: Math.floor(Date.now() / 1000),
            kind,
            targetChannel,
            ok: false,
            error: message,
            markdown: previewMarkdown,
          },
          ...current.slice(0, 19),
        ])
      }
    })
  }

  async function copyRawMarkdown() {
    if (!previewMarkdown) return
    try {
      await navigator.clipboard.writeText(previewMarkdown)
      feedback.toast('已复制 Markdown', { type: 'ok' })
    } catch {
      feedback.toast('复制失败，请手动选中复制', { type: 'err' })
    }
  }

  const webhookPlaceholder = hintRemote.loading
    ? '加载中…'
    : hintRemote.error
      ? '钉钉 webhook（留空用默认）'
      : hintRemote.data?.hint
        ? `env 默认：${hintRemote.data.hint}`
        : '未配置 env webhook，请填写'

  const statusData = statusRemote.data
  const channelTabs = useMemo<ChannelTabItem[]>(() => {
    if (!statusData) return []
    const allSources = statusData.sources ?? []
    return [
      {
        key: 'shared',
        tabLabel: '统一通知通道',
        title: '统一通知通道',
        roleTag: '主通道',
        webhookEnv: 'OPS_DINGTALK_WEBHOOK',
        secretEnv: 'OPS_DINGTALK_SECRET',
        destination: statusData.shared,
        sources: allSources.filter((s) => (s.channel ?? 'shared') === 'shared'),
      },
      {
        key: 'errmon',
        tabLabel: '报错监控专用',
        title: '报错监控专用通道',
        roleTag: '可选分群',
        webhookEnv: 'OPS_ERRMON_DINGTALK_WEBHOOK',
        secretEnv: 'OPS_ERRMON_DINGTALK_SECRET',
        destination: statusData.errmon,
        sources: allSources.filter((s) => s.channel === 'errmon' || s.id === 'error'),
      },
      {
        key: 'billing',
        tabLabel: '扣费异常（历史）',
        title: '扣费异常历史通道',
        roleTag: '历史遗留',
        webhookEnv: 'OPS_BILLINGALERT_DINGTALK_WEBHOOK',
        secretEnv: 'OPS_BILLINGALERT_DINGTALK_SECRET',
        destination: statusData.billing,
        sources: [],
      },
    ]
  }, [statusData])
  const selectedChannel = channelTabs.find((item) => item.key === activeChannel) ?? channelTabs[0]

  return (
    <>
      <PageHeader
        title="通知中心"
        description="统一查看钉钉通知通道，预览并发送测试消息；各监控页继续负责阈值、收敛和处置。"
      />

      {!canWrite && (
        <p className="flex items-center gap-1.5 text-xs text-muted">
          <Icon name="shield" size={14} /> 当前账号对本页只有查看权限，测试消息发送已禁用
        </p>
      )}

      <Panel
        title="钉钉通知通道与环境变量对照"
        extra={
          <Btn
            size="sm"
            icon="refresh"
            disabled={statusRemote.loading || statusRemote.refreshing}
            onClick={() => {
              void Promise.all([statusRemote.reload(), hintRemote.reload()])
            }}
          >
            刷新状态
          </Btn>
        }
        bodyClassName="space-y-4 p-5"
      >
        <p className="text-xs leading-relaxed text-muted">
          钉钉通道通过部署环境变量（<code>.env</code> / K8s Env）成对配置，修改后重启生效。每个通道均由「Webhook 地址」与「加签密钥 Secret」两个参数组成；切换下方通道标签查看各自参数与负责推送的业务告警。
        </p>

        <ErrorBanner
          message={statusRemote.error && `通知状态读取失败：${statusRemote.error}`}
          onRetry={() => void statusRemote.reload()}
        />

        {statusRemote.loading && !statusData ? (
          <Skeleton rows={3} className="p-0" />
        ) : selectedChannel ? (
          <div className="space-y-3">
            <div
              role="tablist"
              aria-label="钉钉通知通道"
              className="flex flex-wrap gap-1.5 border-b border-line pb-3"
            >
              {channelTabs.map((item) => {
                const active = item.key === selectedChannel.key
                const deprecated = !item.destination.active
                const configured = item.destination.configured
                const dotClass = deprecated
                  ? 'bg-amber-400'
                  : configured
                    ? 'bg-emerald-500'
                    : 'bg-slate-300'
                const stateText = deprecated ? '停用' : configured ? '已生效' : '未配置'
                return (
                  <button
                    key={item.key}
                    type="button"
                    role="tab"
                    aria-selected={active}
                    onClick={() => setActiveChannel(item.key)}
                    className={cx(
                      'inline-flex items-center gap-2 rounded-lg border px-3 py-2 text-xs font-medium transition',
                      active
                        ? 'border-accent bg-accent/8 text-accent shadow-[0_1px_2px_rgba(15,23,42,0.04)]'
                        : 'border-line bg-white text-slate-600 hover:border-slate-300 hover:bg-slate-50 hover:text-ink',
                    )}
                  >
                    <span className={cx('size-2 shrink-0 rounded-full', dotClass)} aria-hidden="true" />
                    <span>{item.tabLabel}</span>
                    <span
                      className={cx(
                        'rounded px-1.5 py-0.5 text-[10px] font-medium',
                        deprecated
                          ? 'bg-amber-100 text-amber-800'
                          : configured
                            ? 'bg-emerald-100 text-emerald-800'
                            : 'bg-slate-100 text-slate-500',
                      )}
                    >
                      {stateText}
                    </span>
                  </button>
                )
              })}
            </div>

            <DestinationCard
              title={selectedChannel.title}
              roleTag={selectedChannel.roleTag}
              webhookEnv={selectedChannel.webhookEnv}
              secretEnv={selectedChannel.secretEnv}
              destination={selectedChannel.destination}
              sources={selectedChannel.sources}
            />
          </div>
        ) : null}
      </Panel>

      <Panel title="测试发送与 Markdown 预览" bodyClassName="p-5">
        <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
          <div className="space-y-4">
            <div className="flex flex-col gap-1.5">
              <span className="text-xs font-medium text-muted">告警类型</span>
              <Segmented<AlertKind>
                ariaLabel="告警类型"
                className="w-full [&>button]:flex-1 [&>button]:px-2 sm:[&>button]:px-4"
                value={kind}
                options={KIND_OPTIONS}
                onChange={setKind}
              />
            </div>

            {kind === 'balance' && (
              <div className="space-y-3">
                <Input label="站点名称" value={balanceTarget} onChange={setBalanceTarget} />
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Input
                    label="当前余额 (USD)"
                    type="number"
                    step="any"
                    inputMode="decimal"
                    value={balanceValue}
                    onChange={setBalanceValue}
                  />
                  <Input
                    label="告警阈值 (USD)"
                    type="number"
                    step="any"
                    inputMode="decimal"
                    value={balanceThreshold}
                    onChange={setBalanceThreshold}
                  />
                </div>
              </div>
            )}

            {kind === 'degrade' && (
              <div className="space-y-3">
                <Input label="规则名称" value={degradeRule} onChange={setDegradeRule} />
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Input
                    label="渠道 ID"
                    type="number"
                    step={1}
                    inputMode="numeric"
                    value={degradeChannel}
                    onChange={setDegradeChannel}
                  />
                  <Input
                    label="失败计数"
                    type="number"
                    step={1}
                    inputMode="numeric"
                    value={degradeActual}
                    onChange={setDegradeActual}
                  />
                </div>
                <Select
                  label="处置动作"
                  value={degradeAction}
                  options={DEGRADE_ACTION_OPTIONS}
                  onChange={(value) => setDegradeAction(value as DegradeAction)}
                />
              </div>
            )}

            {kind === 'custom' && (
              <Textarea
                label="Markdown 内容"
                rows={6}
                value={customMarkdown}
                onChange={setCustomMarkdown}
                placeholder="输入要测试发送的钉钉 Markdown 内容"
              />
            )}

            <div className="space-y-3 border-t border-line pt-4">
              <Input
                label="钉钉 Webhook（留空用 env 默认）"
                type="url"
                value={webhook}
                onChange={setWebhook}
                placeholder={webhookPlaceholder}
              />
              <Input
                label="加签密钥 Secret（BOT 启用「加签」时必填，SEC 开头）"
                type="text"
                value={secret}
                onChange={setSecret}
                placeholder="留空表示 BOT 未启用加签"
              />
            </div>

            <div className="flex flex-wrap items-center gap-2 pt-1">
              <Btn
                variant="primary"
                icon="bell"
                disabled={!canWrite || sending.busy}
                title={canWrite ? undefined : READONLY_TITLE}
                onClick={() => void handleSend()}
              >
                {sending.busy ? '发送中…' : '发送测试消息'}
              </Btn>
              <Btn
                icon="refresh"
                disabled={previewLoading}
                onClick={() => void fetchPreview(previewPayload)}
              >
                刷新预览
              </Btn>
            </div>

            <p className="rounded-lg bg-slate-50 p-3 text-xs leading-relaxed text-muted">
              留空 webhook 则用 env OPS_DINGTALK_WEBHOOK；仅允许 https://oapi.dingtalk.com 域。BOT
              安全设置为「加签」时必须填 Secret，否则钉钉返回 310000。临时填写的 Webhook 与 Secret 仅本次发送有效，不会持久化。
            </p>
          </div>

          <div className="flex min-w-0 flex-col gap-3">
            <div className="flex items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <span className="text-xs font-medium text-muted">预览</span>
                {previewLoading && (
                  <span className="inline-flex items-center gap-1.5 text-xs text-muted">
                    <span className="size-3 animate-spin rounded-full border-2 border-slate-300 border-t-accent" />
                    更新中…
                  </span>
                )}
              </div>
              <Btn size="sm" variant="ghost" icon="copy" disabled={!previewMarkdown} onClick={() => void copyRawMarkdown()}>
                复制 Markdown
              </Btn>
            </div>

            {previewError ? (
              <ErrorBanner
                message={`预览失败：${previewError}`}
                onRetry={() => void fetchPreview(previewPayload)}
              />
            ) : (
              <div className="min-h-44 rounded-xl border border-line bg-slate-50/70 p-4">
                <MarkdownPreview markdown={previewMarkdown} />
              </div>
            )}

            <div className="rounded-xl border border-dashed border-line bg-white p-3.5">
              <div className="mb-1.5 text-[11px] font-medium text-muted">原始 Markdown</div>
              <pre className="scrollbar max-h-56 overflow-auto whitespace-pre-wrap break-words font-mono text-xs leading-relaxed text-muted">
                {previewMarkdown || '—'}
              </pre>
            </div>
          </div>
        </div>
      </Panel>

      <Panel
        title="本次会话测试发送记录"
        extra={
          sessionLogs.length > 0 ? (
            <Btn size="sm" variant="ghost" onClick={() => setSessionLogs([])}>
              清空记录
            </Btn>
          ) : undefined
        }
        bodyClassName="p-5"
      >
        {!sessionLogs.length ? (
          <Empty
            icon="bell"
            text="暂未发送测试消息。发送结果仅保留在当前页面会话中，方便核对模板与通道连通性。"
          />
        ) : (
          <div className="divide-y divide-line">
            {sessionLogs.map((item) => (
              <div key={item.id} className="space-y-1.5 py-3 first:pt-0 last:pb-0">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge tone={item.ok ? 'good' : 'bad'}>{item.ok ? '发送成功' : '发送失败'}</Badge>
                    <span className="text-sm font-medium text-ink">{KIND_LABELS[item.kind]}</span>
                    <code className="rounded bg-slate-100 px-1.5 py-0.5 font-mono text-[11px] text-muted">
                      {item.targetChannel}
                    </code>
                  </div>
                  <span className="num text-xs text-muted">{formatDateTimeSeconds(item.sentAt)}</span>
                </div>
                {item.error && <p className="text-xs text-rose-600">{item.error}</p>}
                {item.markdown && (
                  <details className="text-xs text-muted">
                    <summary className="cursor-pointer select-none hover:text-ink">查看发送内容</summary>
                    <pre className="mt-1.5 whitespace-pre-wrap break-words rounded-lg bg-slate-50 p-2.5 font-mono text-[11px] text-ink">
                      {item.markdown}
                    </pre>
                  </details>
                )}
              </div>
            ))}
          </div>
        )}
      </Panel>
    </>
  )
}
