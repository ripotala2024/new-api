import type { Metric, RankRow } from './types'

// 数值口径沿用旧页（对等清单 3.2）：金额一律按 quota / 500000 的美元显示，不读站点货币配置。

export function fmtNum(value: unknown) {
  const n = Number(value) || 0
  if (n >= 1e9) return `${(n / 1e9).toFixed(2)}B`
  if (n >= 1e6) return `${(n / 1e6).toFixed(2)}M`
  if (n >= 1e3) return `${(n / 1e3).toFixed(1)}K`
  return String(n)
}

export function fmtUSD(value: unknown) {
  const n = Number(value) || 0
  if (n >= 1e6) return `$${(n / 1e6).toFixed(2)}M`
  if (n >= 1e3) return `$${(n / 1e3).toFixed(1)}K`
  return `$${n.toFixed(2)}`
}

export function fmtPct(value: unknown) {
  return `${(Number(value) || 0).toFixed(1)}%`
}

// 成功率 = calls / (calls + errors)，calls 只含成功调用；没有样本时返回 null，显示「—」。
export function successRate(calls: number, errors: number) {
  const total = (Number(calls) || 0) + (Number(errors) || 0)
  if (total <= 0) return null
  return (Number(calls) || 0) / total
}

export function failRate(calls: number, errors: number) {
  const rate = successRate(calls, errors)
  return rate === null ? null : 1 - rate
}

export function fmtRate(rate: number | null) {
  return rate === null ? '—' : fmtPct(rate * 100)
}

// 排行指标取值：消耗金额用 quota_usd，其余取同名字段。
export function metricValue(row: RankRow, metric: Metric) {
  return metric === 'quota' ? row.quota_usd : row[metric]
}

export function fmtMetric(value: number, metric: Metric) {
  return metric === 'quota' ? fmtUSD(value) : fmtNum(value)
}

// 行名称与下钻标题共用同一回退（旧页两处不一致，见对等清单第 10 节第 19 条）。
export function rowName(row: RankRow) {
  return row.dim_name || row.dim_id || '—'
}
