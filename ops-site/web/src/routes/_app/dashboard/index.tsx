import { createFileRoute, useNavigate, useSearch } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { RefreshCw } from 'lucide-react'
import { fetchErrorSummary } from '@/features/channel-errors/api'
import type { SourceFilter, TimeRange } from '@/features/channel-errors/types'
import { ErrorTrendChart } from '@/features/channel-errors/components/ErrorTrendChart'
import { useChannelList } from '@/api/channel'
import { PageHeader } from '@/components/composite/PageHeader'
import { StatCard } from '@/components/composite/StatCard'
import { FilterBar } from '@/components/composite/FilterBar'
import { EmptyState } from '@/components/composite/EmptyState'
import { Skeleton } from '@/components/ui/skeleton'
import { Button } from '@/components/ui/button'

// 报错大屏（FR-8）：全局错误聚合视图——统计卡 + 趋势 + Top-N 渠道/错误码 + 钻取。
// 数据源为 ops-site 自有 error_aggregation（错误聚合 cron 每 5 分钟落库），不打主站。

const RANGE_SECONDS: Record<TimeRange, number> = {
  '1h': 3600,
  '6h': 6 * 3600,
  '24h': 24 * 3600,
  '7d': 7 * 24 * 3600,
}

// 趋势图分桶粒度随时间窗自适应
const BUCKET_BY_RANGE: Record<TimeRange, number> = {
  '1h': 300,
  '6h': 1800,
  '24h': 3600,
  '7d': 6 * 3600,
}

type DashboardSearch = {
  range?: TimeRange
  source?: 'mainstation' | 'probe'
}

export const Route = createFileRoute('/_app/dashboard/')({
  validateSearch: (s: Record<string, unknown>): DashboardSearch => ({
    range: s.range === '1h' || s.range === '6h' || s.range === '7d' ? s.range : undefined,
    source: s.source === 'mainstation' || s.source === 'probe' ? s.source : undefined,
  }),
  component: ErrorDashboardPage,
})

// 导出供测试直接引用（strict:false 的 useSearch 便于 router mock）
export function ErrorDashboardPage() {
  const navigate = useNavigate()
  const search = (useSearch({ strict: false }) ?? {}) as DashboardSearch
  const range: TimeRange = search.range ?? '24h'
  const source: SourceFilter = search.source ?? ''

  const setFilters = (next: { range?: TimeRange; source?: SourceFilter }) => {
    navigate({
      to: '/dashboard',
      search: {
        range: (next.range ?? range) === '24h' ? undefined : (next.range ?? range),
        source: (next.source ?? source) || undefined,
      },
      replace: true,
    })
  }

  const { data, isLoading, error, refetch, isFetching } = useQuery({
    queryKey: ['error-summary', range, source],
    queryFn: () => {
      const now = Math.floor(Date.now() / 1000)
      return fetchErrorSummary({
        source: source || undefined,
        start_time: now - RANGE_SECONDS[range],
        end_time: now,
        bucket_sec: BUCKET_BY_RANGE[range],
        top_n: 10,
      })
    },
    refetchInterval: 60_000,
  })

  // 渠道名映射（Top-N 列表只有 channel_id，名称从渠道列表查询补全）
  const { data: channels } = useChannelList()
  const channelName = (id: number) => channels?.find((c) => c.id === id)?.name

  const trendData = (data?.trend ?? []).map((t) => ({
    window_start: t.bucket_start,
    error_code: t.error_code,
    count: t.count,
  }))

  return (
    <div>
      <PageHeader
        title="报错大屏"
        subtitle="全站错误聚合（用户请求 + 探活），每 60 秒自动刷新"
        actions={
          <Button variant="secondary" onClick={() => refetch()} disabled={isFetching}>
            <RefreshCw className="h-4 w-4" />{isFetching ? '刷新中…' : '刷新'}
          </Button>
        }
      />

      <div className="space-y-4">
        <FilterBar
          tabs={[
            {
              value: range,
              onChange: (v) => setFilters({ range: v as TimeRange }),
              options: (['1h', '6h', '24h', '7d'] as TimeRange[]).map((v) => ({ label: v, value: v })),
            },
            {
              value: source,
              onChange: (v) => setFilters({ source: v as SourceFilter }),
              options: [
                { label: '全部来源', value: '' },
                { label: '用户请求', value: 'mainstation' },
                { label: '探活', value: 'probe' },
              ],
            },
          ]}
        />

        {isLoading ? (
          <div className="space-y-4">
            <div className="grid grid-cols-2 gap-4 md:grid-cols-4">
              {Array.from({ length: 4 }).map((_, i) => (
                <Skeleton key={i} className="h-24 w-full rounded-xl" />
              ))}
            </div>
            <Skeleton className="h-72 w-full rounded-xl" />
          </div>
        ) : error ? (
          <div className="rounded-xl border border-slate-200 bg-white">
            <EmptyState
              variant="error"
              message={`加载失败：${(error as Error).message}`}
              onRetry={() => refetch()}
            />
          </div>
        ) : (
          <>
            {/* 统计卡 */}
            <div className="grid grid-cols-2 gap-4 md:grid-cols-4">
              <StatCard
                label={`错误总次数（${range}）`}
                value={data!.total}
                tone={data!.total > 0 ? 'danger' : 'success'}
                sub={data!.total === 0 ? '时间窗内无错误' : undefined}
              />
              <StatCard label="涉及渠道" value={data!.distinct_channels} />
              <StatCard label="错误码种类" value={data!.distinct_codes} />
              <StatCard
                label="Top 错误码"
                value={data!.codes[0]?.error_code ?? '—'}
                sub={data!.codes[0] ? `${data!.codes[0].count} 次` : undefined}
              />
            </div>

            {/* 错误趋势 */}
            <div className="rounded-xl border border-slate-200 bg-white p-4">
              <h3 className="mb-2 text-sm font-semibold text-slate-900">错误趋势</h3>
              <ErrorTrendChart data={trendData} />
            </div>

            {/* Top-N 渠道 / 错误码 */}
            <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
              <div className="rounded-xl border border-slate-200 bg-white">
                <h3 className="border-b border-slate-100 px-4 py-3 text-sm font-semibold text-slate-900">
                  Top 渠道（按错误次数）
                </h3>
                {data!.channels.length === 0 ? (
                  <EmptyState message="时间窗内无渠道错误" />
                ) : (
                  <RankTable
                    rows={data!.channels.map((c) => ({
                      key: c.channel_id,
                      label: channelName(c.channel_id)
                        ? `${channelName(c.channel_id)} (#${c.channel_id})`
                        : `渠道 #${c.channel_id}`,
                      count: c.count,
                      onOpen: () =>
                        navigate({ to: '/channel/$id', params: { id: String(c.channel_id) } }),
                    }))}
                    total={data!.total}
                  />
                )}
              </div>
              <div className="rounded-xl border border-slate-200 bg-white">
                <h3 className="border-b border-slate-100 px-4 py-3 text-sm font-semibold text-slate-900">
                  Top 错误码
                </h3>
                {data!.codes.length === 0 ? (
                  <EmptyState message="时间窗内无错误" />
                ) : (
                  <RankTable
                    rows={data!.codes.map((c) => ({
                      key: c.error_code,
                      label: c.error_code,
                      count: c.count,
                    }))}
                    total={data!.total}
                  />
                )}
              </div>
            </div>
          </>
        )}
      </div>
    </div>
  )
}

interface RankRow {
  key: string | number
  label: string
  count: number
  onOpen?: () => void
}

// 排行列表：名次 + 名称（可点击钻取）+ 次数 + 占比条
function RankTable({ rows, total }: { rows: RankRow[]; total: number }) {
  const max = rows[0]?.count ?? 1
  return (
    <ul className="divide-y divide-slate-100">
      {rows.map((r, i) => (
        <li key={r.key} className="flex items-center gap-3 px-4 py-2.5 text-sm">
          <span className="w-6 text-center font-mono text-xs text-slate-400">{i + 1}</span>
          {r.onOpen ? (
            <button
              type="button"
              onClick={r.onOpen}
              className="flex-1 truncate text-left font-medium text-blue-600 hover:underline"
            >
              {r.label}
            </button>
          ) : (
            <span className="flex-1 truncate font-mono">{r.label}</span>
          )}
          <div className="h-1.5 w-24 overflow-hidden rounded-full bg-slate-100">
            <div
              className="h-full rounded-full bg-red-400"
              style={{ width: `${Math.max(4, Math.round((r.count / max) * 100))}%` }}
            />
          </div>
          <span className="w-16 text-right font-mono text-xs text-slate-700">{r.count}</span>
          <span className="w-12 text-right text-xs text-slate-400">
            {total > 0 ? `${((r.count / total) * 100).toFixed(1)}%` : '—'}
          </span>
        </li>
      ))}
    </ul>
  )
}
