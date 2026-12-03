import { useLayoutEffect, useRef, useState, type PointerEvent } from 'react'
import { formatDateTime } from '../../lib/format'
import { money } from './common'
import type { DailyRow, TrendPoint } from './types'

// 近 7 日趋势。旧页把余额折线与日消耗柱叠在一张图里、各自归一化，等于一张图两套纵轴；
// 这里拆成上下两块：上块余额（采集点 history，按时间铺满宽度、最小到最大归一），
// 下块日消耗（日表 daily，等分宽度、从 0 起），横向排布与旧页相同，X 轴只标首尾日期。
// 两色在白底上经 dataviz validate_palette 校验全部通过；文字一律用文字色，不用系列色。
const BALANCE_COLOR = '#0d9488'
const CONSUMED_COLOR = '#7c6bd6'
const GRID_COLOR = '#edf1f6'
const AXIS_COLOR = '#e2e8f0'
const TEXT_COLOR = '#68788c'
const HEIGHT = 200
const BALANCE_TOP = 14
const BALANCE_BOTTOM = 100
const BARS_TOP = 124
const BARS_BOTTOM = 172
const AXIS_Y = 190
const RIGHT_PAD = 8
const BAR_MAX_WIDTH = 24

type Hover = { kind: 'balance' | 'day'; index: number } | null

// 柱子顶部 4px 圆角、底部直角，从基线长出。
function columnPath(x: number, width: number, top: number, base: number) {
  const r = Math.min(4, width / 2, base - top)
  return `M${x},${base}V${top + r}Q${x},${top} ${x + r},${top}H${x + width - r}Q${x + width},${top} ${x + width},${top + r}V${base}Z`
}

export function TrendLegend() {
  return (
    <div className="flex flex-wrap items-center gap-4 text-[11px] text-muted">
      <span className="inline-flex items-center gap-1.5">
        <span className="h-0.5 w-3 rounded-full" style={{ background: BALANCE_COLOR }} />
        余额
      </span>
      <span className="inline-flex items-center gap-1.5">
        <span className="size-2.5 rounded-[3px]" style={{ background: CONSUMED_COLOR }} />
        日消耗
      </span>
    </div>
  )
}

export function TrendChart({ daily, history }: { daily: DailyRow[]; history: TrendPoint[] }) {
  const box = useRef<HTMLDivElement>(null)
  const svg = useRef<SVGSVGElement>(null)
  const [width, setWidth] = useState(0)
  const [hover, setHover] = useState<Hover>(null)

  // 按容器实际像素宽度绘制，圆点与文字不随宽度拉伸变形。
  useLayoutEffect(() => {
    const element = box.current
    if (!element) return
    setWidth(element.clientWidth)
    const observer = new ResizeObserver(() => setWidth(element.clientWidth))
    observer.observe(element)
    return () => observer.disconnect()
  }, [])

  const balances = history.map((point) => point.balance)
  const maxB = Math.max(...balances)
  const minB = Math.min(...balances)
  const maxC = Math.max(0, ...daily.map((row) => row.Consumed || 0))
  const tickLabels = [...(history.length ? [money(maxB), money(minB)] : []), ...(maxC > 0 ? [money(maxC)] : [])]
  // 刻度文字 10px，数字宽约 0.6em；左侧留出最长刻度的宽度。
  const left = Math.max(...tickLabels.map((label) => label.length), 4) * 6.2 + 10
  const right = Math.max(left + 1, width - RIGHT_PAD)
  const plotWidth = right - left

  const times = history.map((point) => point.ts)
  const minT = Math.min(...times)
  const spanT = Math.max(...times) - minT || 1
  const flat = maxB === minB
  const balanceX = (ts: number) => left + ((ts - minT) / spanT) * plotWidth
  const balanceY = (value: number) =>
    flat ? (BALANCE_TOP + BALANCE_BOTTOM) / 2 : BALANCE_BOTTOM - ((value - minB) / (maxB - minB)) * (BALANCE_BOTTOM - BALANCE_TOP)
  const linePoints = history.map((point) => `${balanceX(point.ts).toFixed(1)},${balanceY(point.balance).toFixed(1)}`)
  const lastPoint = history[history.length - 1]

  const slot = daily.length ? plotWidth / daily.length : 0
  const barWidth = Math.min(BAR_MAX_WIDTH, slot * 0.64)

  function onBalanceMove(event: PointerEvent<SVGRectElement>) {
    const bounds = svg.current?.getBoundingClientRect()
    if (!bounds || !history.length) return
    const x = event.clientX - bounds.left
    let nearest = 0
    for (let i = 1; i < history.length; i += 1) {
      if (Math.abs(balanceX(history[i].ts) - x) < Math.abs(balanceX(history[nearest].ts) - x)) nearest = i
    }
    setHover({ kind: 'balance', index: nearest })
  }

  // 触屏松手后保留读数，鼠标移出才清除。
  function onLeave(event: PointerEvent<SVGSVGElement>) {
    if (event.pointerType === 'mouse') setHover(null)
  }

  const hoveredPoint = hover?.kind === 'balance' ? history[hover.index] : undefined
  const hoveredDay = hover?.kind === 'day' ? daily[hover.index] : undefined

  return (
    <div>
      {/* 悬停读数；同样的数值在下方「查看每日数据」表格与右侧指标里都能读到，读数只是补充。 */}
      <div className="flex min-h-5 flex-wrap items-baseline gap-x-3 gap-y-0.5 text-xs">
        {hoveredPoint && (
          <>
            <span className="text-muted">{formatDateTime(hoveredPoint.ts)}</span>
            <span>
              <b className="num font-semibold">{money(hoveredPoint.balance)}</b> <span className="text-muted">余额</span>
            </span>
          </>
        )}
        {hoveredDay && (
          <>
            <span className="text-muted">{hoveredDay.Date}</span>
            <span>
              <b className="num font-semibold">{money(hoveredDay.Consumed || 0)}</b> <span className="text-muted">日消耗</span>
            </span>
            <span>
              <b className="num font-semibold">{money(hoveredDay.CloseBalance)}</b> <span className="text-muted">日末余额</span>
            </span>
            {hoveredDay.Recharged > 0 && (
              <span>
                <b className="num font-semibold">{money(hoveredDay.Recharged)}</b> <span className="text-muted">充值</span>
              </span>
            )}
          </>
        )}
      </div>
      <div ref={box} className="relative" style={{ height: HEIGHT }}>
        {width > 0 && (
          <svg
            ref={svg}
            width={width}
            height={HEIGHT}
            role="img"
            aria-label="余额与日消耗趋势"
            className="block touch-pan-y select-none"
            onPointerLeave={onLeave}
          >
            <defs>
              <linearGradient id="cb-balance-wash" x1="0" y1="0" x2="0" y2="1">
                <stop offset="0" stopColor={BALANCE_COLOR} stopOpacity="0.16" />
                <stop offset="1" stopColor={BALANCE_COLOR} stopOpacity="0.02" />
              </linearGradient>
            </defs>
            <g fontSize="10" fill={TEXT_COLOR} style={{ fontVariantNumeric: 'tabular-nums' }}>
              {history.length > 0 ? (
                <>
                  {(flat ? [maxB] : [maxB, minB]).map((value) => (
                    <g key={value}>
                      <line x1={left} x2={right} y1={balanceY(value)} y2={balanceY(value)} stroke={GRID_COLOR} />
                      <text x={left - 6} y={balanceY(value)} textAnchor="end" dominantBaseline="middle">
                        {money(value)}
                      </text>
                    </g>
                  ))}
                  <path
                    d={`M${balanceX(history[0].ts).toFixed(1)},${BALANCE_BOTTOM} L${linePoints.join(' L')} L${balanceX(lastPoint.ts).toFixed(1)},${BALANCE_BOTTOM} Z`}
                    fill="url(#cb-balance-wash)"
                  />
                  <path d={`M${linePoints.join(' L')}`} fill="none" stroke={BALANCE_COLOR} strokeWidth="2" strokeLinejoin="round" strokeLinecap="round" />
                  {hoveredPoint && (
                    <line
                      x1={balanceX(hoveredPoint.ts)}
                      x2={balanceX(hoveredPoint.ts)}
                      y1={BALANCE_TOP - 6}
                      y2={BALANCE_BOTTOM}
                      stroke="#94a3b8"
                    />
                  )}
                  {[hoveredPoint, lastPoint].map(
                    (point, index) =>
                      point && (
                        <circle
                          key={index}
                          cx={balanceX(point.ts)}
                          cy={balanceY(point.balance)}
                          r="4"
                          fill={BALANCE_COLOR}
                          stroke="#fff"
                          strokeWidth="2"
                        />
                      ),
                  )}
                  <rect
                    x={left}
                    y={BALANCE_TOP - 8}
                    width={plotWidth}
                    height={BALANCE_BOTTOM - BALANCE_TOP + 16}
                    fill="transparent"
                    onPointerMove={onBalanceMove}
                    onPointerDown={onBalanceMove}
                  />
                </>
              ) : (
                <text x={left + plotWidth / 2} y={(BALANCE_TOP + BALANCE_BOTTOM) / 2} textAnchor="middle" dominantBaseline="middle">
                  暂无余额采样
                </text>
              )}

              {daily.length > 0 ? (
                <>
                  {/* 全部为 0 时不画顶部刻度，只留基线，避免出现一条「$0.00」的空刻度。 */}
                  {maxC > 0 && (
                    <>
                      <line x1={left} x2={right} y1={BARS_TOP} y2={BARS_TOP} stroke={GRID_COLOR} />
                      <text x={left - 6} y={BARS_TOP} textAnchor="end" dominantBaseline="middle">
                        {money(maxC)}
                      </text>
                    </>
                  )}
                  {daily.map((row, index) => {
                    const value = Math.max(0, row.Consumed || 0)
                    const height = maxC > 0 ? (value / maxC) * (BARS_BOTTOM - BARS_TOP) : 0
                    const x = left + index * slot + (slot - barWidth) / 2
                    return (
                      <g key={`${row.Date}-${index}`}>
                        {hover?.kind === 'day' && hover.index === index && (
                          <rect x={left + index * slot + 1} y={BARS_TOP - 6} width={slot - 2} height={BARS_BOTTOM - BARS_TOP + 6} rx="4" fill="#f1f5f9" />
                        )}
                        {height > 0 && <path d={columnPath(x, barWidth, BARS_BOTTOM - Math.max(1, height), BARS_BOTTOM)} fill={CONSUMED_COLOR} />}
                      </g>
                    )
                  })}
                  {daily.map((row, index) => (
                    <rect
                      key={`hit-${row.Date}-${index}`}
                      x={left + index * slot}
                      y={BARS_TOP - 8}
                      width={slot}
                      height={BARS_BOTTOM - BARS_TOP + 8}
                      fill="transparent"
                      onPointerEnter={() => setHover({ kind: 'day', index })}
                      onPointerDown={() => setHover({ kind: 'day', index })}
                    />
                  ))}
                  <text x={left} y={AXIS_Y} textAnchor="start">
                    {daily[0].Date}
                  </text>
                  {daily.length > 1 && (
                    <text x={right} y={AXIS_Y} textAnchor="end">
                      {daily[daily.length - 1].Date}
                    </text>
                  )}
                </>
              ) : (
                <text x={left + plotWidth / 2} y={(BARS_TOP + BARS_BOTTOM) / 2} textAnchor="middle" dominantBaseline="middle">
                  暂无日表数据
                </text>
              )}
              <line x1={left} x2={right} y1={BARS_BOTTOM} y2={BARS_BOTTOM} stroke={AXIS_COLOR} />
            </g>
          </svg>
        )}
      </div>
      {daily.length > 0 && (
        <details className="mt-2 text-xs">
          <summary className="cursor-pointer text-muted hover:text-ink">查看每日数据</summary>
          <div className="scrollbar mt-2 overflow-x-auto rounded-lg border border-line">
            <table>
              <thead>
                <tr>
                  <th>日期</th>
                  <th className="text-right">日消耗</th>
                  <th className="text-right">日末余额</th>
                  <th className="text-right">充值</th>
                </tr>
              </thead>
              <tbody>
                {daily.map((row, index) => (
                  <tr key={`${row.Date}-${index}`}>
                    <td className="num">{row.Date}</td>
                    <td className="num text-right">{money(row.Consumed || 0)}</td>
                    <td className="num text-right">{money(row.CloseBalance)}</td>
                    <td className="num text-right">{money(row.Recharged || 0)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </details>
      )}
    </div>
  )
}
