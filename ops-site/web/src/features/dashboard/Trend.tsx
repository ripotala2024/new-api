import { Empty, cx } from '../../components/ui'
import { useNarrow } from '../../lib/useMediaQuery'
import { fmtNum } from './format'
import type { Range, SeriesPoint } from './types'

// 时间趋势（对等清单 3.7）：调用次数与错误数各一张柱状图，各自按本序列最大值归一化。
// 天按 UTC 分桶（ts = UTC 日序号 × 86400），标签也按 UTC 日期显示。

const DAY = 86400

function dayLabel(ts: number) {
  const date = new Date(ts * 1000)
  return `${date.getUTCMonth() + 1}/${date.getUTCDate()}`
}

// 接口只返回有日志的天。首尾之间缺的天补 0（当天没有消费与错误日志，调用与错误都是 0），
// X 轴不再把空白天压缩掉（对等清单第 10 节第 17 条）；首尾之外不知道服务端窗口边界，不补。
function fillMissingDays(points: SeriesPoint[]) {
  const filled: SeriesPoint[] = []
  for (const point of points) {
    const previous = filled[filled.length - 1]
    for (let ts = previous ? previous.ts + DAY : point.ts; ts < point.ts; ts += DAY) {
      filled.push({ ts, calls: 0, quota: 0, quota_usd: 0, errors: 0 })
    }
    filled.push(point)
  }
  return filled
}

function Bars({ title, points, values, color }: { title: string; points: SeriesPoint[]; values: number[]; color: string }) {
  const narrow = useNarrow()
  const peak = Math.max(0, ...values)
  const max = Math.max(1, peak)
  // 点多时柱顶数值与日期标签会挤在一起：数值只在点少时显示（悬停与峰值仍可看），日期按间隔抽样。
  const showValues = points.length <= (narrow ? 8 : 16)
  const labelEvery = Math.max(1, Math.ceil(points.length / (narrow ? 6 : 12)))
  const gap = points.length > 16 ? 'gap-px' : 'gap-1'
  return (
    <figure className="min-w-0" aria-label={`${title} · 按天`}>
      <figcaption className="flex items-center justify-between gap-3 text-xs font-medium text-muted">
        <span className="flex items-center gap-2">
          <span className={cx('inline-block h-2 w-3 rounded-sm', color)} />
          {title}
        </span>
        <span className="num font-normal">峰值 {fmtNum(peak)}</span>
      </figcaption>
      <div className={cx('mt-2 flex h-40 items-end border-b border-line pt-4', gap)}>
        {points.map((point, index) => (
          <div
            key={point.ts}
            className="flex h-full min-w-0 flex-1 flex-col items-center justify-end gap-1"
            title={`${dayLabel(point.ts)} ${title} ${fmtNum(values[index])}`}
            data-testid="trend-bar"
          >
            {showValues && <span className="num text-[10px] whitespace-nowrap text-muted">{fmtNum(values[index])}</span>}
            <div className={cx('w-full max-w-10 rounded-t', color)} style={{ height: `${Math.max(2, Math.round((100 * values[index]) / max))}px` }} />
          </div>
        ))}
      </div>
      <div className={cx('mt-1 flex', gap)} aria-hidden="true">
        {points.map((point, index) => (
          <span key={point.ts} className="min-w-0 flex-1 text-center text-[10px] whitespace-nowrap text-muted">
            {index % labelEvery === 0 ? dayLabel(point.ts) : ''}
          </span>
        ))}
      </div>
    </figure>
  )
}

export function TrendCharts({ points, range }: { points: SeriesPoint[]; range: Range }) {
  if (!points.length) return <Empty text="该范围暂无数据" />
  if (points.length === 1) {
    // 旧页对 0 或 1 个点都提示切换到近7天 / 近30天；已在这两个范围时不再给出这条建议。
    return <Empty text={range === 'today' ? '当前范围数据点不足（建议切换到近7天 / 近30天查看趋势）' : '当前范围数据点不足'} />
  }
  const days = fillMissingDays(points)
  return (
    <div className="grid gap-6 p-5 xl:grid-cols-2" data-testid="trend">
      <Bars title="调用次数" points={days} values={days.map((point) => point.calls)} color="bg-teal-600/75" />
      <Bars title="错误数" points={days} values={days.map((point) => point.errors)} color="bg-rose-500/75" />
    </div>
  )
}
