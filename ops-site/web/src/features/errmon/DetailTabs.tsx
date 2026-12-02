import { useState, type ReactNode } from 'react'
import { DataTable, type Column } from '../../components/DataTable'
import { Icon } from '../../components/Icon'
import { Badge, Btn, ErrorBanner, Input, Pager, Skeleton, cx } from '../../components/ui'
import { getJSON, withQuery } from '../../lib/api'
import { useRemote, type Remote } from '../../lib/useRemote'
import { PAGE_SIZE, eventURL, traceURL } from './api'
import { fmtShort } from './format'
import { Stat, isTraceError } from './shared'
import type { ErrEvent, ErrorLog, EventCall, EventChannelStat, EventUserStat, Paged, TraceNode, TraceResult } from './types'

// 事件详情的三个视角 Tab。三个 Tab 在事件加载成功后同时请求，各自独立成败；
// version 在处置/改回成功后递增，各 Tab 随之重新拉取。

function Intro({ children }: { children: ReactNode }) {
  return <p className="text-sm leading-relaxed text-muted">{children}</p>
}

function Placeholder({ children }: { children: ReactNode }) {
  return <div className="rounded-lg border border-dashed border-line px-4 py-6 text-center text-sm text-muted">{children}</div>
}

// 请求失败：显示原因与「重试」，已有数据保留在下方。
function LoadError({ remote, prefix = '加载失败' }: { remote: Pick<Remote<unknown>, 'error' | 'reload'>; prefix?: string }) {
  return <ErrorBanner message={remote.error ? `${prefix}：${remote.error}` : undefined} onRetry={() => void remote.reload()} />
}

type Hop = { role: string; name: string; sub: string; fault?: boolean; active?: boolean; muted?: boolean }

function HopNode({ hop }: { hop: Hop }) {
  return (
    <div
      className={cx(
        'min-w-0 flex-1 rounded-lg border px-4 py-3 sm:max-w-xs',
        hop.fault ? 'border-rose-200 bg-rose-50/70' : 'border-line bg-white',
        hop.active && 'ring-2 ring-rose-100',
      )}
    >
      <div className="text-[11px] font-medium text-muted">{hop.role}</div>
      <div className={cx('mt-0.5 truncate font-semibold', hop.muted && 'font-normal text-muted')} title={hop.name}>
        {hop.name}
      </div>
      <div className="mt-0.5 text-xs text-muted">{hop.sub}</div>
    </div>
  )
}

function TraceLine({ node }: { node: TraceNode }) {
  if (node.kind === 'missing') {
    return (
      <div className="ml-5 rounded-lg border border-dashed border-slate-300 px-3 py-2 text-xs text-muted italic">
        <span className="mr-2 font-semibold not-italic">上游</span>
        {node.note || '上游日志未获取'}
      </div>
    )
  }
  const error = isTraceError(node)
  const role = node.depth ? node.station_name || node.station_id || '主站' : '业务站'
  return (
    <div
      className={cx(
        'rounded-lg border px-3 py-2 text-xs',
        node.depth ? 'ml-5 border-l-4 border-l-accent/40' : '',
        error ? 'border-rose-200 bg-rose-50/50' : 'border-line bg-white',
        node.is_current && 'ring-2 ring-emerald-200',
      )}
    >
      <div className="flex flex-wrap items-center gap-x-1.5 gap-y-1">
        <span className="font-semibold text-ink">{role}</span>
        {error ? <span className="font-semibold text-rose-600">报错</span> : <span className="font-semibold text-emerald-600">正常</span>}
        {node.is_current && <Badge tone="good">当前</Badge>}
        <span className="text-slate-600">
          · {fmtShort(node.created_at)} · {node.model_name || '-'} · 渠道 {node.channel_name || '-'}
          {node.channel_id ? ` (#${node.channel_id})` : ''} · 耗时 {node.use_time || 0}s
        </span>
      </div>
      {node.content && (
        <pre className="mt-1.5 max-h-40 overflow-auto rounded-md bg-white/80 p-2 font-mono text-[11px] leading-5 break-all whitespace-pre-wrap text-rose-800">
          {node.content}
        </pre>
      )}
      <div className="mt-1 font-mono text-[11px] break-all text-muted">
        rid {node.request_id || '-'} → up {node.upstream_request_id || '-'}
      </div>
    </div>
  )
}

// Tab①：创建本事件的首次调用（logs 的第一条）及其跨站链路。
export function TraceTab({ logs, version }: { logs: Remote<Paged<ErrorLog>>; version: number }) {
  const first = logs.data?.items?.[0]
  // 四个键始终带上（空值也带），与旧页一致。
  const traceParams: Array<[string, string]> = first
    ? [
        ['station', first.station_id],
        ['request_id', first.request_id || ''],
        ['upstream_request_id', first.upstream_request_id || ''],
        ['id', first.src_log_id ? String(first.src_log_id) : ''],
      ]
    : []
  if (first && first.created_at > 0) traceParams.push(['created_at', String(first.created_at)])
  const url = first ? traceURL(traceParams) : ''
  const trace = useRemote(`${url}#${version}`, (signal) => getJSON<TraceResult>(url, { signal }), { enabled: Boolean(first) })

  const intro = (
    <Intro>
      创建本事件的首次业务站调用及其跨站链路。上方为命中的站点节点，点击节点筛选下方日志；主站数据由 <b className="text-ink">日志归集</b>{' '}
      实时查询，不落本地表，查不到即显示占位而非报错。
    </Intro>
  )

  if (!logs.data) {
    return (
      <div className="space-y-4">
        {intro}
        {logs.error ? <LoadError remote={logs} /> : <Skeleton rows={3} className="px-0" />}
      </div>
    )
  }
  if (!first) {
    return (
      <div className="space-y-4">
        {intro}
        <LoadError remote={logs} />
        <Placeholder>暂无日志</Placeholder>
      </div>
    )
  }

  const nodes = trace.data?.nodes ?? []
  const errors = trace.data?.errors ?? []
  let upstream: Hop
  if (!trace.data) {
    // 链路失败时不再停在「实时查询中…」。
    upstream = trace.error
      ? { role: '上游', name: '查询失败', sub: '日志归集链路查询失败，见下方原因', muted: true }
      : { role: '上游', name: '实时查询中…', sub: '经日志归集按 upstream_request_id 追溯' }
  } else {
    const hits = nodes.filter((node) => node.depth === 1 && node.kind !== 'missing')
    const last = hits[hits.length - 1]
    const anyError = hits.some(isTraceError)
    upstream = last
      ? { role: last.station_name || last.station_id || '主站', name: last.channel_name || '-', sub: `${hits.length} 次尝试 · ${anyError ? '含报错' : '正常'}`, fault: anyError }
      : { role: '上游', name: '无记录', sub: '日志已清理 / 主站未标记 / 查询超时', muted: true }
  }

  let traceBody: ReactNode
  if (!trace.data) {
    traceBody = trace.error ? null : <Placeholder>加载中…</Placeholder>
  } else if (!nodes.length) {
    traceBody = <Placeholder>无链路记录（该日志缺 request_id，或上游日志已清理）</Placeholder>
  } else {
    traceBody = (
      <div className="space-y-2">
        {nodes.map((node, index) => (
          <TraceLine key={`${node.kind}-${node.id}-${index}`} node={node} />
        ))}
      </div>
    )
  }

  return (
    <div className="space-y-4">
      {intro}
      <LoadError remote={logs} />
      <div className="flex flex-col items-stretch gap-2 sm:flex-row sm:items-center">
        <HopNode
          hop={{
            role: `业务站 · ${first.station_id}`,
            name: first.channel_name || '未记录渠道',
            sub: `${first.status_code || '—'} · ${fmtShort(first.created_at)}`,
            fault: true,
            active: true,
          }}
        />
        <Icon name="arrow" className="shrink-0 rotate-90 self-center text-muted sm:rotate-0" />
        <HopNode hop={upstream} />
      </div>
      <section className="rounded-xl border border-line">
        <h4 className="border-b border-line px-4 py-3 text-sm font-semibold break-all">跨站调用链路 · request_id {first.request_id || '（缺失）'}</h4>
        <div className="space-y-3 p-4">
          <LoadError remote={trace} prefix="链路查询失败" />
          {traceBody}
          {errors.length > 0 && (
            <div className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
              部分主站不可达：{errors.map((error) => `${error.station_name || error.station_id}（${error.message}）`).join('；')}
            </div>
          )}
        </div>
      </section>
    </div>
  )
}

// 一个用户常持多个令牌，按逗号拆成标签逐个显示。
function TokenTags({ names }: { names: string }) {
  const list = String(names || '')
    .split(',')
    .map((name) => name.trim())
    .filter(Boolean)
  if (!list.length) return <span className="text-muted">-</span>
  return (
    <span className="inline-flex max-w-[320px] flex-wrap gap-1">
      {list.map((name, index) => (
        <span key={`${name}-${index}`} className="max-w-[160px] truncate rounded bg-slate-100 px-1.5 py-0.5 text-[11px] text-slate-700" title={name}>
          {name}
        </span>
      ))}
    </span>
  )
}

function Clip({ text, width = 'max-w-[260px]', className }: { text: string; width?: string; className?: string }) {
  return (
    <span className={cx('block truncate', width, className)} title={text}>
      {text}
    </span>
  )
}

const userColumns: Column<EventUserStat>[] = [
  { key: 'username', title: '用户', mobile: 'primary', render: (user) => <Clip text={user.username || '-'} /> },
  { key: 'tokens', title: '令牌', mobile: 'secondary', render: (user) => <TokenTags names={user.token_names} /> },
  { key: 'calls', title: '调用次数', render: (user) => user.call_count },
  { key: 'logs', title: '报错条数', mobile: 'primary', render: (user) => <span className="text-rose-600">{user.log_count}</span> },
  { key: 'first', title: '首次', render: (user) => fmtShort(user.first_seen) },
  { key: 'last', title: '最近', render: (user) => fmtShort(user.last_seen) },
]

const callColumns: Column<EventCall>[] = [
  { key: 'time', title: '时间', render: (call) => fmtShort(call.first_seen) },
  { key: 'user', title: '用户', mobile: 'primary', render: (call) => <Clip text={call.username || '-'} /> },
  {
    key: 'token',
    title: '令牌',
    mobile: 'secondary',
    render: (call) =>
      call.token_name ? (
        <span className="inline-block max-w-[160px] truncate rounded bg-slate-100 px-1.5 py-0.5 align-middle text-[11px] text-slate-700" title={call.token_name}>
          {call.token_name}
        </span>
      ) : (
        <span className="text-muted">-</span>
      ),
  },
  { key: 'rid', title: 'request_id', render: (call) => <Clip text={call.request_id || '（缺失）'} className="font-mono text-[11px]" /> },
  { key: 'ip', title: 'IP', render: (call) => <span className="font-mono">{call.ip || '-'}</span> },
  {
    key: 'channel',
    title: '渠道 / 模型',
    render: (call) => (
      <span className="block max-w-[260px] truncate" title={`${call.channel_name || '-'} / ${call.model_name || '-'}`}>
        {call.channel_name || '-'}
        <span className="text-muted"> / {call.model_name || '-'}</span>
      </span>
    ),
  },
  { key: 'code', title: '状态码', mobile: 'primary', render: (call) => <span className="text-rose-600">{call.status_code || '—'}</span> },
  { key: 'attempts', title: '尝试', mobile: 'secondary', render: (call) => `${call.attempts} 次` },
  { key: 'content', title: '报错内容', render: (call) => <span className="block max-w-[420px] truncate" title={call.content}>{call.content || '-'}</span> },
]

// Tab②：事件影响到的全部用户与全部报错调用。用户表与调用表分开请求、分开报错。
export function ImpactTab({
  eventId,
  event,
  version,
  onOpenLog,
}: {
  eventId: string
  event: ErrEvent
  version: number
  onOpenLog: (srcLogID: number) => void
}) {
  const users = useRemote(`users:${eventId}:${version}`, (signal) => getJSON<{ items: EventUserStat[] | null }>(eventURL(eventId, '/users'), { signal }))
  // draft 是输入框即时值；term 是生效的筛选词，只在「筛选」/回车时更新，翻页沿用。
  // 处置或改回后（version 变化）回到第 1 页，保留生效的筛选词。
  const [calls, setCalls] = useState({ draft: '', term: '', page: 1, seq: 0, version })
  const page = calls.version === version ? calls.page : 1
  const callsURL = eventURL(eventId, withQuery('/calls', { p: page, page_size: PAGE_SIZE, request_id: calls.term }))
  const callList = useRemote(`${callsURL}#${calls.seq}#${version}`, (signal) => getJSON<Paged<EventCall>>(callsURL, { signal }))

  function goCalls(nextPage: number, term: string) {
    setCalls((current) => ({ ...current, term, page: nextPage, seq: current.seq + 1, version }))
  }

  const userItems = users.data?.items ?? []
  const callItems = callList.data?.items ?? []
  const total = callList.data?.total ?? 0
  const shownPage = callList.data?.page ?? page
  const pages = Math.max(1, Math.ceil(total / PAGE_SIZE))

  return (
    <div className="space-y-4">
      <Intro>本事件影响到的全部用户与全部报错调用。合并键不含用户维度，故同一处故障的所有受影响用户都归在这里；点击任意一行看该次调用的完整日志详情。</Intro>
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Stat value={users.data ? userItems.length : '-'} label="受影响用户数" />
        <Stat value={event.call_count} label="报错调用数" />
        <Stat value={event.token_count} label="涉及令牌数" />
        <Stat value={event.ip_count} label="涉及 IP 数" />
      </div>

      <LoadError remote={users} />
      <DataTable
        title="受影响用户"
        showCount={false}
        rows={userItems}
        columns={userColumns}
        rowKey={(user, index) => `${user.username}-${index}`}
        loading={users.loading}
        empty={users.error && !users.data ? '加载失败' : '暂无用户记录'}
      />

      <LoadError remote={callList} />
      <DataTable
        title="全部报错调用（点击查看详情）"
        showCount={false}
        extra={
          <div className="flex w-full flex-wrap items-center gap-2 sm:w-auto">
            <Input
              className="min-w-0 flex-1 sm:w-72 sm:flex-none"
              placeholder="按 request_id / 上游请求 ID 筛选，支持片段"
              value={calls.draft}
              onChange={(draft) => setCalls((current) => ({ ...current, draft }))}
              onEnter={() => goCalls(1, calls.draft.trim())}
            />
            <Btn size="sm" variant="primary" onClick={() => goCalls(1, calls.draft.trim())}>
              筛选
            </Btn>
            <Btn
              size="sm"
              onClick={() => {
                setCalls((current) => ({ ...current, draft: '' }))
                goCalls(1, '')
              }}
            >
              清空
            </Btn>
          </div>
        }
        rows={callItems}
        columns={callColumns}
        rowKey={(call, index) => `${call.request_id}-${call.src_log_id}-${index}`}
        loading={callList.loading}
        empty={callList.error && !callList.data ? '加载失败' : calls.term ? `没有匹配「${calls.term}」的调用，试试更短的片段` : '暂无报错调用'}
        onRowClick={(call) => onOpenLog(call.src_log_id)}
        actionsTitle=""
        actions={(call) => (
          <Btn size="sm" variant="ghost" onClick={() => onOpenLog(call.src_log_id)}>
            查看详情
            <Icon name="arrow" size={14} />
          </Btn>
        )}
        footer={
          pages > 1 && (
            <div className="border-t border-line">
              <Pager page={shownPage} pageSize={PAGE_SIZE} total={total} unit="次调用" onChange={(next) => goCalls(next, calls.term)} />
            </div>
          )
        }
      />
    </div>
  )
}

const channelColumns: Column<EventChannelStat>[] = [
  {
    key: 'channel',
    title: '渠道',
    mobile: 'primary',
    render: (channel) => (
      <span className="block max-w-[260px] truncate" title={channel.channel_name || '未记录'}>
        {channel.channel_name || '未记录'}
        {channel.channel_id ? <span className="font-mono text-muted"> #{channel.channel_id}</span> : null}
      </span>
    ),
  },
  { key: 'model', title: '模型', mobile: 'secondary', render: (channel) => <Clip text={channel.model_name || '-'} /> },
  { key: 'code', title: '状态码', mobile: 'secondary', render: (channel) => <span className="text-rose-600">{channel.status_code || '—'}</span> },
  { key: 'logs', title: '报错条数', mobile: 'primary', render: (channel) => <span className="text-rose-600">{channel.log_count}</span> },
  { key: 'calls', title: '影响调用', render: (channel) => channel.call_count },
  { key: 'users', title: '影响用户', render: (channel) => channel.user_count },
  { key: 'first', title: '首次', render: (channel) => fmtShort(channel.first_seen) },
  { key: 'last', title: '最近', render: (channel) => fmtShort(channel.last_seen) },
]

// Tab③：本事件涉及的业务站路由渠道及其报错事实。
export function ChannelsTab({ eventId, version }: { eventId: string; version: number }) {
  const channels = useRemote(`channels:${eventId}:${version}`, (signal) =>
    getJSON<{ items: EventChannelStat[] | null }>(eventURL(eventId, '/channels'), { signal }),
  )
  return (
    <div className="space-y-4">
      <Intro>本事件涉及的业务站路由渠道及其报错事实。</Intro>
      <div className="rounded-lg border border-amber-200 bg-amber-50 px-4 py-3 text-sm leading-relaxed text-amber-900">
        一期仅展示<b>业务站侧路由渠道</b>：上游实际承接渠道需跨站追溯获得（见「本次调用链」），未落本地表；渠道在各分组中的优先级 / 权重需要「渠道配置快照」表，一期未采集，故不展示。本页只回显报错事实，不推断未报错渠道是否正常。
      </div>
      <LoadError remote={channels} />
      <DataTable
        rows={channels.data?.items ?? []}
        columns={channelColumns}
        rowKey={(channel, index) => `${channel.channel_id}-${channel.model_name}-${channel.status_code}-${index}`}
        loading={channels.loading}
        empty={channels.error && !channels.data ? '加载失败' : '暂无渠道记录'}
      />
    </div>
  )
}
