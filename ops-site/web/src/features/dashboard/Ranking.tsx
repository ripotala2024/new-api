import { Fragment } from 'react'
import { Icon } from '../../components/Icon'
import { cx } from '../../components/ui'
import { failRate, fmtMetric, fmtNum, fmtRate, fmtUSD, metricValue, rowName, successRate } from './format'
import type { Metric, RankDim, RankRow } from './types'

// 维度排行（对等清单 3.6）：前端按当前指标降序重排后取前 15；点击行在其后展开下钻明细。

const RANK_LIMIT = 15

export const METRIC_LABEL: Record<Metric, string> = { quota: '消耗金额', calls: '调用次数', tokens: 'Token', errors: '错误数' }

const OBJECT_LABEL: Record<RankDim, string> = { channel: '渠道', user: '用户', token: '令牌', model: '模型' }

// 前三名配色取分析站排行表（rank-table.css rt-top-1..3），按名次计算，下钻展开不会让配色错位。
const TOP_TONES = ['bg-[#fbefd5] text-[#936315]', 'bg-[#e9eef6] text-[#4b617d]', 'bg-[#f7e7de] text-[#9b5b38]']

export function rankRowKey(row: RankRow) {
  return `${row.dim_id}\u0000${row.dim_name}`
}

export function sortRank(rows: RankRow[], metric: Metric) {
  return [...rows].sort((a, b) => metricValue(b, metric) - metricValue(a, metric)).slice(0, RANK_LIMIT)
}

function RankNo({ index }: { index: number }) {
  return (
    <span
      className={cx(
        'inline-flex size-6 shrink-0 items-center justify-center rounded-md text-xs font-semibold',
        TOP_TONES[index] ?? 'bg-slate-100 text-slate-500',
      )}
    >
      {index + 1}
    </span>
  )
}

// 名称后的 id 徽标；与名称相同（模型维度、渠道名补齐失败）时不再重复显示。
function RowName({ row }: { row: RankRow }) {
  const name = rowName(row)
  return (
    <span className="flex min-w-0 items-center gap-1.5">
      <span className="truncate font-medium" title={name}>
        {name}
      </span>
      {row.dim_id && row.dim_id !== name && (
        <span className="shrink-0 rounded bg-slate-100 px-1.5 py-0.5 text-[10px] font-normal text-muted">{row.dim_id}</span>
      )}
    </span>
  )
}

function Bar({ pct, className }: { pct: number; className?: string }) {
  return (
    <span className={cx('block overflow-hidden rounded-full bg-slate-100', className)}>
      <span className="block h-full rounded-full bg-teal-600/75" style={{ width: `${pct}%` }} />
    </span>
  )
}

function DrillPanel({ row, onClose }: { row: RankRow; onClose: () => void }) {
  const name = rowName(row)
  const cells: Array<[string, string]> = [
    ['调用次数', fmtNum(row.calls)],
    ['消耗金额', fmtUSD(row.quota_usd)],
    ['Token', fmtNum(row.tokens)],
    ['错误数', fmtNum(row.errors)],
    ['成功率', fmtRate(successRate(row.calls, row.errors))],
    ['失败率', fmtRate(failRate(row.calls, row.errors))],
  ]
  return (
    <div role="region" aria-label={`${name} · 指标明细`} className="rounded-lg border border-line bg-slate-50 p-3 whitespace-normal md:p-4" data-testid="drill">
      <div className="mb-3 flex items-center justify-between gap-3">
        <span className="min-w-0 truncate text-sm font-semibold">{name} · 指标明细</span>
        <button type="button" aria-label="关闭指标明细" className="shrink-0 rounded p-1 text-muted hover:bg-slate-200 hover:text-ink" onClick={onClose}>
          <Icon name="close" size={16} />
        </button>
      </div>
      <dl className="grid grid-cols-2 gap-2 md:grid-cols-3 md:gap-2.5">
        {cells.map(([label, value]) => (
          <div key={label} className="min-w-0 rounded-lg border border-line bg-white px-3 py-2.5">
            <dt className="text-[11px] text-muted">{label}</dt>
            <dd className="num mt-1 text-[17px] font-semibold">{value}</dd>
          </div>
        ))}
      </dl>
    </div>
  )
}

type RankViewProps = {
  rows: RankRow[]
  dim: RankDim
  metric: Metric
  drillKey: string | null
  onDrill: (key: string | null) => void
}

// 进度条宽度 = 当前值 / 首行值，最小 2%；首行值为 0 时按 1 计。
function barPct(row: RankRow, metric: Metric, max: number) {
  return Math.max(2, (metricValue(row, metric) / max) * 100)
}

export function RankTable({ rows, dim, metric, drillKey, onDrill }: RankViewProps) {
  const max = metricValue(rows[0], metric) || 1
  // 当前指标是「错误数」时旧页不显示「错误 · 成功率」整段。
  const showErrors = metric !== 'errors'
  return (
    <div className="scrollbar overflow-x-auto">
      <table data-testid="rank-table">
        <thead>
          <tr>
            <th className="w-16">名次</th>
            <th>{OBJECT_LABEL[dim]}</th>
            <th>{METRIC_LABEL[metric]}</th>
            {showErrors && <th className="text-right">错误</th>}
            {showErrors && <th className="text-right">成功率</th>}
          </tr>
        </thead>
        <tbody>
          {rows.map((row, index) => {
            const key = rankRowKey(row)
            const open = drillKey === key
            return (
              <Fragment key={key}>
                <tr className="cursor-pointer" onClick={() => onDrill(key)}>
                  <td>
                    <RankNo index={index} />
                  </td>
                  <td className="max-w-[320px]">
                    {/* 行本身可点击；按钮让键盘也能展开明细，点击冒泡到行。 */}
                    <button type="button" aria-expanded={open} className="block w-full max-w-[300px] text-left">
                      <RowName row={row} />
                    </button>
                  </td>
                  <td className="w-full min-w-[240px]">
                    <span className="flex items-center gap-3">
                      <Bar pct={barPct(row, metric, max)} className="h-2 flex-1" />
                      <span className="num w-20 shrink-0 text-right font-semibold">{fmtMetric(metricValue(row, metric), metric)}</span>
                    </span>
                  </td>
                  {showErrors && <td className="num text-right">{fmtNum(row.errors)}</td>}
                  {showErrors && <td className="num text-right">{fmtRate(successRate(row.calls, row.errors))}</td>}
                </tr>
                {open && (
                  <tr>
                    <td colSpan={showErrors ? 5 : 3} className="bg-white px-4 py-3">
                      <DrillPanel row={row} onClose={() => onDrill(null)} />
                    </td>
                  </tr>
                )}
              </Fragment>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

// 窄屏两层卡片（对等清单 2.2）：第一层名次、名称与当前值；第二层进度条与「错误 · 成功率」。
export function RankCards({ rows, metric, drillKey, onDrill }: RankViewProps) {
  const max = metricValue(rows[0], metric) || 1
  const showErrors = metric !== 'errors'
  return (
    <div className="divide-y divide-line" data-testid="rank-cards">
      {rows.map((row, index) => {
        const key = rankRowKey(row)
        const open = drillKey === key
        return (
          <div key={key}>
            <button type="button" aria-expanded={open} className="block w-full px-4 py-3 text-left hover:bg-slate-50" onClick={() => onDrill(key)}>
              <span className="flex min-w-0 items-center gap-2">
                <RankNo index={index} />
                <span className="min-w-0 flex-1">
                  <RowName row={row} />
                </span>
                <span className="num shrink-0 text-sm font-semibold">{fmtMetric(metricValue(row, metric), metric)}</span>
              </span>
              <span className="mt-2 flex items-center gap-2 pl-8 text-[11px] text-muted">
                <Bar pct={barPct(row, metric, max)} className="h-1.5 min-w-0 flex-1" />
                {showErrors && (
                  <span className="num shrink-0 whitespace-nowrap">
                    错误 {fmtNum(row.errors)} · 成功率 {fmtRate(successRate(row.calls, row.errors))}
                  </span>
                )}
              </span>
            </button>
            {open && (
              <div className="px-4 pb-3">
                <DrillPanel row={row} onClose={() => onDrill(null)} />
              </div>
            )}
          </div>
        )
      })}
    </div>
  )
}
