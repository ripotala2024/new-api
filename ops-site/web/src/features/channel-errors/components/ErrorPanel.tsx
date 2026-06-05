import { useState, useEffect } from 'react';
import { listErrors } from '../api';
import type { ErrorAggregation, TimeRange, SourceFilter } from '../types';
import { ErrorTrendChart } from './ErrorTrendChart';
import { ErrorListTable } from './ErrorListTable';

interface Props {
  channelId: number;
}

const TIME_RANGES: Record<TimeRange, number> = {
  '1h': 1 * 3600,
  '6h': 6 * 3600,
  '24h': 24 * 3600,
  '7d': 7 * 24 * 3600,
};

const SOURCE_OPTIONS: { v: SourceFilter; label: string }[] = [
  { v: '', label: '全部' },
  { v: 'mainstation', label: '用户请求' },
  { v: 'probe', label: '探活' },
];

export function ErrorPanel({ channelId }: Props) {
  const [timeRange, setTimeRange] = useState<TimeRange>('24h');
  const [source, setSource] = useState<SourceFilter>('');
  const [data, setData] = useState<ErrorAggregation[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const now = Math.floor(Date.now() / 1000);
    const start = now - TIME_RANGES[timeRange];
    let cancelled = false;

    setLoading(true);
    setError(null);

    listErrors({
      channel_id: channelId,
      source: source || undefined,
      start_time: start,
      end_time: now,
      page_size: 100,
    })
      .then((res) => {
        if (!cancelled) setData(res.items ?? []);
      })
      .catch((err: Error) => {
        if (!cancelled) setError(err.message);
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [channelId, timeRange, source]);

  return (
    <div className="space-y-4">
      {/* 过滤控件 */}
      <div className="flex items-center gap-4 flex-wrap">
        {/* 时间范围 */}
        <div className="flex gap-1">
          {(['1h', '6h', '24h', '7d'] as TimeRange[]).map((r) => (
            <button
              key={r}
              onClick={() => setTimeRange(r)}
              className={`px-3 py-1 text-sm rounded ${
                timeRange === r
                  ? 'bg-blue-500 text-white'
                  : 'bg-gray-100 hover:bg-gray-200'
              }`}
            >
              {r}
            </button>
          ))}
        </div>

        {/* 来源过滤 */}
        <div className="flex gap-1">
          {SOURCE_OPTIONS.map((s) => (
            <button
              key={s.v}
              onClick={() => setSource(s.v)}
              className={`px-3 py-1 text-sm rounded ${
                source === s.v
                  ? 'bg-blue-500 text-white'
                  : 'bg-gray-100 hover:bg-gray-200'
              }`}
            >
              {s.label}
            </button>
          ))}
        </div>
      </div>

      {loading && <div className="text-center py-4 text-gray-500">加载中...</div>}
      {error && <div className="text-center py-4 text-red-500">{error}</div>}

      {!loading && !error && (
        <>
          <div className="border rounded p-4 bg-white">
            <h3 className="text-sm font-semibold mb-2">错误趋势</h3>
            <ErrorTrendChart data={data} />
          </div>
          <div className="border rounded bg-white overflow-x-auto">
            <ErrorListTable data={data} />
          </div>
        </>
      )}
    </div>
  );
}
