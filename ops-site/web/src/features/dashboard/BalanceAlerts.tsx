import type { MouseEvent, ReactNode } from 'react'
import { useApp } from '../../app/context'
import { routeHash } from '../../app/route'
import { Icon, type IconName } from '../../components/Icon'
import { Badge, Panel, cx, type Tone } from '../../components/ui'
import { describeError, getJSON } from '../../lib/api'
import { InlineError } from './InlineError'
import type { BalanceTarget, BalanceWatch } from './types'

// 余额告警摘要（对等清单 3.5）：渠道余额与用户余额两个请求各自失败，等两个都结束后一起渲染。

const TARGETS_URL = '/f/datasource/api/upstream/targets'
const MAX_ITEMS = 6

// error：最近一次刷新失败，列表是上一次成功的结果（S-2：失败时保留已有数据）。
type SideState<T> =
  | { status: 'ok'; count: number; items: T[]; partial: boolean; error?: string }
  | { status: 'unavailable'; reason: string }

export type BalanceAlertsData = {
  // 用户余额随站点变化：只在同一个站点刷新失败时沿用上一次的结果。
  watchesURL: string
  channel: SideState<BalanceTarget>
  user: SideState<BalanceWatch>
}

// reason 为空表示会话失效或请求被取消（请求层已处理），不显示错误。
function settle<T>(result: PromiseSettledResult<SideState<T>>, previous: SideState<T> | undefined): SideState<T> {
  if (result.status === 'fulfilled') return result.value
  const reason = describeError(result.reason)
  if (previous?.status === 'ok') return reason ? { ...previous, error: reason } : previous
  return { status: 'unavailable', reason }
}

// 渠道余额是全局数据，旧页不带 station，也不带 view=monitor（第 10 节第 11 条，保持不变）。
export async function loadBalanceAlerts(watchesURL: string, signal: AbortSignal, previous?: BalanceAlertsData): Promise<BalanceAlertsData> {
  const channel = getJSON<{ targets?: unknown }>(TARGETS_URL, { signal }).then((data): SideState<BalanceTarget> => {
    if (!Array.isArray(data?.targets)) throw new Error('渠道余额数据格式错误')
    const targets = data.targets as BalanceTarget[]
    const below = targets.filter((target) => target.state === 'below')
    return { status: 'ok', count: below.length, items: below.slice(0, MAX_ITEMS), partial: targets.some((target) => target.state === 'unknown') }
  })
  const user = getJSON<{ watches?: unknown }>(watchesURL, { signal }).then((data): SideState<BalanceWatch> => {
    if (!Array.isArray(data?.watches)) throw new Error('用户余额数据格式错误')
    const active = (data.watches as BalanceWatch[]).filter((watch) => watch.enabled !== false)
    const below = active.filter((watch) => watch.state === 'below')
    return { status: 'ok', count: below.length, items: below.slice(0, MAX_ITEMS), partial: active.some((watch) => !watch.state) }
  })
  const [channelResult, userResult] = await Promise.allSettled([channel, user])
  return {
    watchesURL,
    channel: settle(channelResult, previous?.channel),
    user: settle(userResult, previous?.watchesURL === watchesURL ? previous.user : undefined),
  }
}

type TotalTone = 'idle' | 'partial' | 'alert' | 'clear'

const totalTones: Record<TotalTone, string> = {
  idle: 'bg-slate-400',
  partial: 'bg-orange-600',
  alert: 'bg-rose-600',
  clear: 'bg-emerald-600',
}

// 移动端「告警」分段上的总数徽章（对等清单 3.5 表格）：两侧都不可用为「不可用」；任一侧失败、
// 状态不全或刷新失败为「N · 部分不可用」；其余为两侧数量之和。数量为 0 时改为绿色（旧页仍是红色）。
export function AlertTotalBadge({ data }: { data: BalanceAlertsData | undefined }) {
  let text = '—'
  let tone: TotalTone = 'idle'
  if (data) {
    const sides = [data.channel, data.user]
    const unavailable = sides.filter((side) => side.status === 'unavailable').length
    const count = sides.reduce((sum, side) => sum + (side.status === 'ok' ? side.count : 0), 0)
    const partial = unavailable > 0 || sides.some((side) => side.status === 'ok' && (side.partial || Boolean(side.error)))
    if (unavailable === sides.length) text = '不可用'
    else if (partial) [text, tone] = [`${count} · 部分不可用`, 'partial']
    else [text, tone] = [String(count), count > 0 ? 'alert' : 'clear']
  }
  return (
    <span
      data-testid="alert-total"
      data-tone={tone}
      className={cx(
        'inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-full px-1.5 text-[10px] font-bold whitespace-nowrap text-white',
        totalTones[tone],
      )}
    >
      {text}
    </span>
  )
}

// 余额卡跳转：外壳内导航（旧页在 iframe 中只跳 iframe 内部）；保留 href，修饰键点击交给浏览器。
function ShellLink({ path, children }: { path: string; children: ReactNode }) {
  const { navigate } = useApp()
  function onClick(event: MouseEvent<HTMLAnchorElement>) {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    navigate(path)
  }
  return (
    <a href={routeHash(path)} onClick={onClick} className="inline-flex min-h-8 items-center gap-1 text-xs font-medium text-accent hover:underline max-md:min-h-10">
      {children}
      <Icon name="arrow" size={14} />
    </a>
  )
}

function AlertCard<T>({
  icon,
  title,
  accent,
  link,
  state,
  pending,
  onRetry,
  renderItem,
}: {
  icon: IconName
  title: string
  accent: string
  link: { path: string; text: string }
  state: SideState<T> | undefined
  pending: boolean
  onRetry: () => void
  renderItem: (item: T, index: number) => ReactNode
}) {
  const ok = state?.status === 'ok' ? state : undefined
  const countTone: Tone = !ok ? 'neutral' : ok.count > 0 ? 'bad' : 'good'
  let body: ReactNode
  if (!state) {
    body = <div className="text-xs text-muted">加载中…</div>
  } else if (state.status === 'unavailable') {
    body = (
      <>
        <div className="text-xs text-muted">暂不可用</div>
        <InlineError message={state.reason || '请求失败'} disabled={pending} onRetry={onRetry} />
      </>
    )
  } else {
    const hidden = state.count - state.items.length
    body = (
      <>
        {!pending && <InlineError message={state.error && `刷新失败：${state.error}`} onRetry={onRetry} />}
        {state.items.map(renderItem)}
        {hidden > 0 && <div className="text-xs text-muted">另有 {hidden} 条未显示</div>}
        {state.partial && <div className="text-xs text-muted">部分对象状态暂不可用</div>}
        {!state.items.length && !state.partial && <div className="text-xs text-emerald-600">全部余额正常 ✓</div>}
      </>
    )
  }
  return (
    <Panel
      className={cx('min-w-0 border-l-[3px]', accent)}
      title={
        <span className="inline-flex items-center gap-2">
          <Icon name={icon} size={16} className="text-muted" />
          {title}
          <Badge tone={countTone}>{ok ? ok.count : '—'}</Badge>
        </span>
      }
      extra={<ShellLink path={link.path}>{link.text}</ShellLink>}
    >
      {/* 列表最多 6 条，不再像旧页那样限高 120px 区内滚动：限高会把第 7 行切成半行，
          并把「另有 N 条」「部分对象状态暂不可用」挤到可视区外。 */}
      <div className="flex flex-col gap-1.5 px-5 py-3" data-testid="alert-list">
        {body}
      </div>
    </Panel>
  )
}

function ItemRow({ name, tag, reason }: { name: string; tag?: string; reason: string }) {
  return (
    <div className="flex items-center justify-between gap-3 text-xs" data-testid="alert-item">
      <span className="flex min-w-0 items-center gap-1.5">
        <span className="truncate" title={name}>
          {name}
        </span>
        {tag && <span className="shrink-0 text-[10px] text-muted">{tag}</span>}
      </span>
      <span className="num shrink-0 whitespace-nowrap text-rose-600">{reason}</span>
    </div>
  )
}

// 渠道余额与阈值不带货币符号（各渠道币种不同），只把浮点原值收敛到两位小数（第 10 节第 12 条）。
function channelAmount(value: number | null | undefined) {
  if (value === null || value === undefined || !Number.isFinite(Number(value))) return '—'
  return Number(value).toFixed(2)
}

export function BalanceAlertCards({ data, pending, onRetry }: { data: BalanceAlertsData | undefined; pending: boolean; onRetry: () => void }) {
  return (
    <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
      <AlertCard
        icon="card"
        title="渠道余额"
        accent="border-l-orange-500"
        link={{ path: '/f/datasource/monitor', text: '余额监控' }}
        state={data?.channel}
        pending={pending}
        onRetry={onRetry}
        renderItem={(target, index) => (
          <ItemRow key={index} name={target.name || '未命名渠道'} reason={`余额 ${channelAmount(target.balance)} / 阈值 ${channelAmount(target.threshold)}`} />
        )}
      />
      <AlertCard
        icon="wallet"
        title="用户余额"
        accent="border-l-rose-500"
        link={{ path: '/f/userbalance/', text: '用户余额' }}
        state={data?.user}
        pending={pending}
        onRetry={onRetry}
        renderItem={(watch, index) => {
          const balance = watch.balance_display || (watch.balance === null || watch.balance === undefined ? '—' : watch.balance)
          // 未设单条覆盖阈值（threshold=0）时生效的是站点默认阈值，不再显示「阈值 0」（第 10 节第 13 条）。
          const threshold = watch.threshold_display || (watch.threshold ? watch.threshold : '站点默认')
          return (
            <ItemRow
              key={index}
              name={watch.object_name || '未命名对象'}
              tag={watch.kind === 'token' ? '令牌' : '用户'}
              reason={`余额 ${balance} / 阈值 ${threshold}`}
            />
          )
        }}
      />
    </div>
  )
}
