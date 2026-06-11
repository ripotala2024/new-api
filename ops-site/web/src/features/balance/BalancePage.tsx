import { useState, useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { RefreshCw } from 'lucide-react';
import { balanceApi, type UpstreamStation } from '../../api/balanceApi';
import { StationCard } from './StationCard';
import { ThresholdEditModal } from './ThresholdEditModal';
import { PageHeader } from '@/components/composite/PageHeader';
import { EmptyState } from '@/components/composite/EmptyState';
import { Skeleton } from '@/components/ui/skeleton';
import { Button } from '@/components/ui/button';

export function BalancePage() {
  const [editingStation, setEditingStation] = useState<UpstreamStation | null>(null);

  const { data, isLoading, isError, error, refetch } = useQuery({
    queryKey: ['balance-stations'],
    queryFn: balanceApi.fetchStations,
    refetchInterval: 60_000,       // 每分钟自动刷新
    staleTime: 55_000,             // 略小于轮询间隔，避免 refetchOnWindowFocus 叠加请求
    refetchOnWindowFocus: false,   // 轮询场景下不需要聚焦时额外请求
  });

  const sortedStations = useMemo(() => {
    if (!data) return [];

    const order = {
      insufficient: 0,
      warning: 1,
      sufficient: 2,
      unknown: 3,
    };

    return [...data].sort((a, b) => {
      const aStatus = a.latest_balance?.status || 'unknown';
      const bStatus = b.latest_balance?.status || 'unknown';
      return order[aStatus] - order[bStatus];
    });
  }, [data]);

  return (
    <div className="mx-auto max-w-5xl">
      <PageHeader
        title="余额监控"
        subtitle="上游站点余额与阈值状态（每分钟自动刷新，按紧急程度排序）"
        actions={
          <Button variant="secondary" onClick={() => refetch()}>
            <RefreshCw className="h-4 w-4" />刷新
          </Button>
        }
      />

      {isLoading ? (
        <div className="space-y-3">
          {Array.from({ length: 3 }).map((_, i) => (
            <Skeleton key={i} className="h-40 w-full rounded-xl" />
          ))}
        </div>
      ) : isError ? (
        <div className="rounded-xl border border-slate-200 bg-white">
          <EmptyState
            variant="error"
            message={`加载失败：${error instanceof Error ? error.message : '未知错误'}`}
            onRetry={() => refetch()}
          />
        </div>
      ) : sortedStations.length === 0 ? (
        <div className="rounded-xl border border-slate-200 bg-white">
          <EmptyState message="暂无站点数据。上游站点（upstream_station）及其访问凭据由运维在后端配置，参见 ops-site/docs/balance-monitoring.md。" />
        </div>
      ) : (
        <div className="space-y-3">
          {sortedStations.map((station) => (
            <StationCard
              key={station.id}
              station={station}
              onConfigureThreshold={setEditingStation}
            />
          ))}
        </div>
      )}

      {editingStation && (
        <ThresholdEditModal
          station={editingStation}
          onClose={() => setEditingStation(null)}
        />
      )}
    </div>
  );
}
