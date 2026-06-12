import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { listErrors } from '../api';
import type { TimeRange, SourceFilter } from '../types';
import { ErrorTrendChart } from './ErrorTrendChart';
import { ErrorListTable } from './ErrorListTable';
import { FilterBar } from '@/components/composite/FilterBar';
import { EmptyState } from '@/components/composite/EmptyState';
import { Skeleton } from '@/components/ui/skeleton';

interface Props {
  channelId: number;
}

const TIME_RANGES: Record<TimeRange, number> = {
  '1h': 1 * 3600,
  '6h': 6 * 3600,
  '24h': 24 * 3600,
  '7d': 7 * 24 * 3600,
};

const TIME_OPTIONS = (['1h', '6h', '24h', '7d'] as TimeRange[]).map((v) => ({ label: v, value: v }));

const SOURCE_OPTIONS: { value: SourceFilter; label: string }[] = [
  { value: '', label: '全部' },
  { value: 'mainstation', label: '用户请求' },
  { value: 'probe', label: '探活' },
];

export function ErrorPanel({ channelId }: Props) {
  const [timeRange, setTimeRange] = useState<TimeRange>('24h');
  const [source, setSource] = useState<SourceFilter>('');

  const { data, isLoading, error, refetch } = useQuery({
    queryKey: ['channel-errors', channelId, timeRange, source],
    queryFn: () => {
      const now = Math.floor(Date.now() / 1000);
      return listErrors({
        channel_id: channelId,
        source: source || undefined,
        start_time: now - TIME_RANGES[timeRange],
        end_time: now,
        page_size: 100,
      });
    },
  });

  const items = data?.items ?? [];

  return (
    <div className="space-y-4">
      <FilterBar
        tabs={[
          {
            value: timeRange,
            onChange: (v) => setTimeRange(v as TimeRange),
            options: TIME_OPTIONS,
          },
          {
            value: source,
            onChange: (v) => setSource(v as SourceFilter),
            options: SOURCE_OPTIONS.map(({ label, value }) => ({ label, value })),
          },
        ]}
      />

      {isLoading ? (
        <div className="space-y-3">
          <Skeleton className="h-56 w-full rounded-xl" />
          <Skeleton className="h-40 w-full rounded-xl" />
        </div>
      ) : error ? (
        <div className="rounded-xl border border-slate-200 bg-white">
          <EmptyState
            variant="error"
            message={`错误数据加载失败：${(error as Error).message}`}
            onRetry={() => refetch()}
          />
        </div>
      ) : (
        <>
          <div className="rounded-xl border border-slate-200 bg-white p-4">
            <h3 className="mb-2 text-sm font-semibold text-slate-900">错误趋势</h3>
            <ErrorTrendChart data={items} />
          </div>
          <div className="overflow-x-auto rounded-xl border border-slate-200 bg-white">
            <ErrorListTable data={items} />
          </div>
        </>
      )}
    </div>
  );
}
