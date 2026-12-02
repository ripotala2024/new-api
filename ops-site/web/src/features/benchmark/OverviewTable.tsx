import { Empty, Panel } from '../../components/ui'
import { formatCompact, formatPercent, type BenchmarkModel, type ModelSnapshot, type OverviewTotals } from './types'

export function OverviewTable({
  models,
  statsByModel,
  runningSet,
  totals,
  onSelectModel,
}: {
  models: BenchmarkModel[]
  statsByModel: Record<string, ModelSnapshot>
  runningSet: Set<string>
  totals: OverviewTotals
  onSelectModel?: (modelName: string) => void
}) {
  return (
    <Panel
      title="累计总览"
      extra={<span className="text-xs text-muted">各模型 Token 消耗及全局合计</span>}
    >
      {models.length === 0 ? (
        <Empty icon="zap" text="暂无模型数据" />
      ) : (
        <div className="scrollbar overflow-x-auto">
          <table className="min-w-[640px]">
            <thead>
              <tr>
                <th>模型</th>
                <th className="text-right">输入 Token</th>
                <th className="text-right">输出 Token</th>
                <th className="text-right">合计 Token</th>
                <th className="text-right">请求数</th>
                <th className="text-right">成功率</th>
              </tr>
            </thead>
            <tbody>
              {models.map((model) => {
                const stats = statsByModel[model.name]
                const live = runningSet.has(model.name)
                const pin = stats?.prompt_tokens ?? 0
                const pout = stats?.completion_tokens ?? 0
                const tot = stats?.total_tokens !== undefined ? stats.total_tokens : pin + pout
                const req = stats?.total ?? 0
                const succ = stats?.success ?? 0
                const failed = stats?.failed ?? 0

                return (
                  <tr
                    key={model.name}
                    className={onSelectModel ? 'cursor-pointer' : undefined}
                    onClick={onSelectModel ? () => onSelectModel(model.name) : undefined}
                  >
                    <td className="font-semibold text-ink">
                      <span className="inline-flex items-center gap-2">
                        <span
                          className={
                            live
                              ? 'size-2 shrink-0 rounded-full bg-emerald-500 shadow-[0_0_0_3px_rgba(16,185,129,0.18)]'
                              : 'size-2 shrink-0 rounded-full bg-slate-300'
                          }
                          aria-label={live ? '运行中' : '未运行'}
                        />
                        <span className="break-all whitespace-normal">{model.name}</span>
                      </span>
                    </td>
                    <td className="num text-right">{formatCompact(pin)}</td>
                    <td className="num text-right">{formatCompact(pout)}</td>
                    <td className="num text-right font-medium text-ink">{formatCompact(tot)}</td>
                    <td className="num text-right">{formatCompact(req)}</td>
                    <td className="num text-right">
                      <span>{formatPercent(succ, req)}</span>
                      {failed > 0 && <span className="ml-1.5 text-xs text-rose-600">−{failed} 失败</span>}
                    </td>
                  </tr>
                )
              })}
            </tbody>
            <tfoot>
              <tr className="bg-teal-50/60 font-semibold text-ink">
                <td>全部模型合计</td>
                <td className="num text-right">{formatCompact(totals.pin)}</td>
                <td className="num text-right">{formatCompact(totals.pout)}</td>
                <td className="num text-right">{formatCompact(totals.tot)}</td>
                <td className="num text-right">{formatCompact(totals.req)}</td>
                <td className="num text-right">{formatPercent(totals.succ, totals.req)}</td>
              </tr>
            </tfoot>
          </table>
        </div>
      )}
    </Panel>
  )
}
