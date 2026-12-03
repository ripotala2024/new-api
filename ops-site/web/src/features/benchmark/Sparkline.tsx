import { formatClock, formatCompact, type TimeseriesPoint } from './types'

const SLOTS = 60
const VIEW_W = 600
const VIEW_H = 76
const PAD_TOP = 8
const PAD_BOTTOM = 2

// 最近 5 分钟（60 桶，右对齐）Token 吞吐柱状火花图，使用矢量 SVG 保持高分屏清晰并支持逐桶悬停提示。
export function Sparkline({ points }: { points: TimeseriesPoint[] }) {
  const tail = points.slice(-SLOTS)
  const maxTokens = Math.max(1, ...tail.map((point) => point.tokens || 0))
  const slotW = VIEW_W / SLOTS
  const offset = SLOTS - tail.length
  const chartH = VIEW_H - PAD_TOP - PAD_BOTTOM

  return (
    <div className="relative overflow-hidden rounded-lg border border-line/70 bg-slate-50/90">
      <div className="pointer-events-none absolute inset-x-2 top-1 flex justify-between text-[11px] text-muted">
        <span>−5 分钟</span>
        <span>当前</span>
      </div>
      <svg
        viewBox={`0 0 ${VIEW_W} ${VIEW_H}`}
        preserveAspectRatio="none"
        className="block h-[76px] w-full"
        role="img"
        aria-label="最近 5 分钟 Token 吞吐趋势"
      >
        <line x1={0} y1={VIEW_H - 0.5} x2={VIEW_W} y2={VIEW_H - 0.5} stroke="#cbd5e1" strokeWidth={1} />
        {tail.map((point, index) => {
          const tokens = point.tokens || 0
          const height = tokens > 0 ? Math.max(2, (tokens / maxTokens) * chartH) : 0
          const x = (offset + index) * slotW + 0.75
          const y = VIEW_H - PAD_BOTTOM - height
          const isLatest = index === tail.length - 1
          const timeText = point.ts > 0 ? formatClock(new Date(point.ts * 1000)) : '–'
          return (
            <rect
              key={`${point.ts}-${index}`}
              x={x}
              y={y}
              width={Math.max(2, slotW - 2)}
              height={height}
              rx={1}
              fill={isLatest ? '#09574f' : '#126f68'}
              fillOpacity={isLatest ? 1 : 0.78}
            >
              <title>{`${timeText} · ${formatCompact(tokens)} tokens · ${point.req || 0} 次请求`}</title>
            </rect>
          )
        })}
      </svg>
    </div>
  )
}
