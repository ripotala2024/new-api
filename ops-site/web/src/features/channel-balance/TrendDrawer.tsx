import { Drawer } from '../../components/Overlay'
import { Metric, cx } from '../../components/ui'
import { money } from './common'
import { TrendChart, TrendLegend } from './TrendChart'
import type { MonitorTarget, Trend } from './types'

// 趋势缓存项：data 为最近一次成功结果（重新拉取时保留显示），error 为最近一次失败原因。
export type TrendEntry = { data?: Trend; error?: string; loading?: boolean }

const runwayTones = {
  bad: { text: 'text-rose-600', fill: 'bg-rose-600' },
  warn: { text: 'text-orange-600', fill: 'bg-orange-600' },
  good: { text: 'text-emerald-600', fill: 'bg-emerald-600' },
  unknown: { text: 'text-slate-400', fill: 'bg-slate-400' },
}

// 风险跑道（旧页 sidePanel 原样口径）：余额与今日消耗优先取趋势接口，没有趋势时取列表行；
// 可用天数优先取后端 days_left，否则用 余额 / 今日消耗；30 天为满格，最少 4%；<7 天红、<15 天橙。
function Runway({ target, trend, today }: { target: MonitorTarget; trend?: Trend; today: number }) {
  const balance = trend && trend.current_balance != null ? trend.current_balance : (target.balance ?? 0)
  const owing = target.balance != null && balance <= 0
  const days = owing ? null : trend && trend.days_left != null ? trend.days_left : today > 0 ? balance / today : null
  const percent = owing ? 100 : days == null ? 0 : Math.max(4, Math.min(100, (days / 30) * 100))
  const tone = runwayTones[owing ? 'bad' : days == null ? 'unknown' : days < 7 ? 'bad' : days < 15 ? 'warn' : 'good']
  const average = trend && trend.avg_daily ? trend.avg_daily : today
  return (
    <div className="rounded-xl border border-line bg-white p-4 shadow-[0_2px_6px_#132a4609]">
      <div className="mb-2 flex items-baseline justify-between gap-3">
        <div className={cx('leading-none font-bold', tone.text, owing ? 'text-xl' : 'text-[26px]')}>
          {owing ? '已欠费' : days == null ? '—' : Math.floor(days).toString()}
          {!owing && days != null && <span className="ml-1 text-[13px] font-semibold">天</span>}
        </div>
        <div className="text-[11px] text-muted">{owing ? '请尽快充值' : '预计可用'}</div>
      </div>
      <div className="h-2 overflow-hidden rounded-md bg-slate-200">
        <div className={cx('h-full rounded-md transition-[width] duration-300', tone.fill)} style={{ width: `${percent}%` }} />
      </div>
      <div className="mt-2 text-[11px] text-muted">
        按近 7 日均耗 {money(average)}/日 · 当前余额 {money(balance)}
      </div>
    </div>
  )
}

function TrendBody({ entry }: { entry?: TrendEntry }) {
  if (entry?.data) {
    const history = (entry.data.history ?? []).filter((point) => point.balance != null)
    const daily = entry.data.daily ?? []
    if (!history.length && !daily.length) return <div className="flex h-[200px] items-center justify-center text-xs text-muted">暂无采集数据</div>
    return (
      <div className={cx('transition-opacity', entry.loading && 'opacity-60')}>
        <TrendChart daily={daily} history={history} />
      </div>
    )
  }
  if (entry?.error) return <div className="flex h-[200px] items-center justify-center text-xs text-rose-600">趋势加载失败：{entry.error}</div>
  return <div className="flex h-[200px] items-center justify-center text-xs text-muted">加载中…</div>
}

export function TrendDrawer({ target, entry, onClose }: { target: MonitorTarget; entry?: TrendEntry; onClose: () => void }) {
  const trend = entry?.data
  // 「今日消耗」沿用旧页：有趋势时取日表最后一行，否则取列表行（第 10 节第 8 条，保留）。
  const today = trend ? (trend.today_consumed ?? 0) : (target.today_consumed ?? 0)
  const nonNewAPI = Boolean(target.site_type) && target.site_type !== 'new-api'
  // 旧页对所有非 new-api 站点都显示该说明；RPA 抓到了消耗时说明与数据矛盾（第 10 节第 10 条），只在消耗确实为空时显示。
  const consumeEmpty = !target.today_consumed && !target.last7_consumed && !target.month_consumed && !target.total_consumed
  const hasContact = Boolean(target.contact || target.contact_type || target.invoice_type)
  return (
    <Drawer title={target.name} subtitle={target.base_url_masked} onClose={onClose}>
      <div className="space-y-5">
        <section className="rounded-xl border border-line bg-white p-4 shadow-[0_2px_6px_#132a4609]">
          <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
            <h4 className="text-[11px] font-semibold tracking-wider text-muted uppercase">近 7 日趋势</h4>
            <TrendLegend />
          </div>
          <TrendBody entry={entry} />
        </section>

        <Runway target={target} trend={trend} today={today} />
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
          <Metric label="今日消耗" value={money(today)} />
          <Metric label="近 7 日消耗" value={money(target.last7_consumed)} />
          <Metric label="本月消耗" value={money(target.month_consumed)} />
          <Metric label="累计消耗" value={money(target.total_consumed)} />
        </div>

        {nonNewAPI && consumeEmpty && (
          <div className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
            站点类型「{target.site_type}」暂不采集真实消耗，消耗数据为空属预期。
          </div>
        )}
        {hasContact && (
          <div className="flex flex-wrap gap-x-4 gap-y-1.5 text-xs text-slate-600">
            {target.contact_type && (
              <span>
                <span className="text-muted">联系方式</span> {target.contact_type}
              </span>
            )}
            {target.contact && (
              <span>
                <span className="text-muted">联系人</span> {target.contact}
              </span>
            )}
            {target.invoice_type && (
              <span>
                <span className="text-muted">开票</span> {target.invoice_type}
              </span>
            )}
          </div>
        )}
      </div>
    </Drawer>
  )
}
