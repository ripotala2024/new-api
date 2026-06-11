import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { type ColumnDef } from '@tanstack/react-table';
import { Plus, RefreshCw } from 'lucide-react';
import { balanceApi, type UpstreamStation } from '../../api/balanceApi';
import { ThresholdEditModal } from './ThresholdEditModal';
import { StationEditDialog } from './StationEditDialog';
import { notify } from '@/lib/notify';
import { confirm } from '@/lib/confirm';
import { PageHeader } from '@/components/composite/PageHeader';
import { StatCard } from '@/components/composite/StatCard';
import { DataTable } from '@/components/composite/DataTable';
import { EmptyState } from '@/components/composite/EmptyState';
import { Skeleton } from '@/components/ui/skeleton';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

type StationStatus = 'insufficient' | 'warning' | 'sufficient' | 'unknown';

const STATUS_CONFIG: Record<StationStatus, { label: string; dot: string; badge: string }> = {
  insufficient: { label: '不足', dot: 'bg-red-500', badge: 'bg-red-100 text-red-700' },
  warning: { label: '预警', dot: 'bg-amber-500', badge: 'bg-amber-100 text-amber-700' },
  sufficient: { label: '充足', dot: 'bg-green-500', badge: 'bg-green-100 text-green-700' },
  unknown: { label: '未知', dot: 'bg-slate-400', badge: 'bg-slate-100 text-slate-600' },
};

const STATUS_ORDER: Record<StationStatus, number> = {
  insufficient: 0,
  warning: 1,
  sufficient: 2,
  unknown: 3,
};

function stationStatus(s: UpstreamStation): StationStatus {
  return (s.latest_balance?.status as StationStatus) || 'unknown';
}

function formatRelativeTime(ts: string) {
  const diffMins = Math.floor((Date.now() - new Date(ts).getTime()) / 60000);
  if (diffMins < 1) return '刚刚';
  if (diffMins < 60) return `${diffMins} 分钟前`;
  const diffHours = Math.floor(diffMins / 60);
  if (diffHours < 24) return `${diffHours} 小时前`;
  return `${Math.floor(diffHours / 24)} 天前`;
}

const fmtUSD = (v: number | null | undefined) => (v != null ? `$${v.toFixed(2)}` : '—');

export function BalancePage() {
  const qc = useQueryClient();
  const [editingThreshold, setEditingThreshold] = useState<UpstreamStation | null>(null);
  // undefined = 关闭；null = 新建；其余 = 编辑
  const [editingStation, setEditingStation] = useState<UpstreamStation | null | undefined>(undefined);

  const { data, isLoading, isError, error, refetch, isFetching } = useQuery({
    queryKey: ['balance-stations'],
    queryFn: balanceApi.fetchStations,
    refetchInterval: 60_000,       // 每分钟自动刷新
    staleTime: 55_000,             // 略小于轮询间隔，避免 refetchOnWindowFocus 叠加请求
    refetchOnWindowFocus: false,   // 轮询场景下不需要聚焦时额外请求
  });

  const pollMut = useMutation({
    mutationFn: (id: number) => balanceApi.pollStation(id),
    onSuccess: (snap, id) => {
      qc.invalidateQueries({ queryKey: ['balance-stations'] });
      if (snap.error_msg) {
        notify.error(`站点 ${id} 查询失败：${snap.error_msg}`);
      } else {
        notify.success(`已更新：余额 ${fmtUSD(snap.balance)}（${STATUS_CONFIG[(snap.status as StationStatus) || 'unknown'].label}）`);
      }
    },
    onError: (e: Error) => notify.error(`查询失败：${e.message}`),
  });

  const deleteMut = useMutation({
    mutationFn: (id: number) => balanceApi.deleteStation(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['balance-stations'] });
      notify.success('站点已删除');
    },
    onError: (e: Error) => notify.error(`删除失败：${e.message}`),
  });

  const handleDelete = async (station: UpstreamStation) => {
    const ok = await confirm({
      title: '删除站点',
      message: `确定删除「${station.name}」？阈值配置与访问凭据将一并清除（历史余额记录保留至自然过期）。`,
      confirmText: '删除',
      variant: 'danger',
    });
    if (ok) deleteMut.mutate(station.id);
  };

  const sortedStations = useMemo(() => {
    if (!data) return [];
    return [...data].sort(
      (a, b) => STATUS_ORDER[stationStatus(a)] - STATUS_ORDER[stationStatus(b)],
    );
  }, [data]);

  const stats = useMemo(() => {
    const by = (s: StationStatus) => sortedStations.filter((x) => stationStatus(x) === s).length;
    return {
      total: sortedStations.length,
      insufficient: by('insufficient'),
      warning: by('warning'),
      sufficient: by('sufficient'),
      unknown: by('unknown'),
    };
  }, [sortedStations]);

  const columns = useMemo<ColumnDef<UpstreamStation>[]>(
    () => [
      {
        id: 'status',
        header: '状态',
        enableSorting: false,
        cell: ({ row }) => {
          const st = stationStatus(row.original);
          const cfg = STATUS_CONFIG[st];
          return (
            <span className="flex items-center gap-2">
              <span className={cn('h-2 w-2 rounded-full', cfg.dot)} />
              <span className={cn('rounded-full px-2 py-0.5 text-xs font-medium', cfg.badge)}>{cfg.label}</span>
            </span>
          );
        },
      },
      {
        id: 'name',
        header: '站点',
        enableSorting: false,
        cell: ({ row }) => (
          <div>
            <div className="font-medium text-slate-900">
              {row.original.name}
              {!row.original.enabled && (
                <span className="ml-2 rounded bg-slate-100 px-1.5 py-0.5 text-xs text-slate-500">已停用</span>
              )}
            </div>
            <div className="text-xs text-slate-400">{row.original.type} · {row.original.base_url}</div>
          </div>
        ),
      },
      {
        id: 'balance',
        header: '余额',
        enableSorting: false,
        cell: ({ row }) => {
          const lb = row.original.latest_balance;
          if (lb?.error_msg) {
            return <span className="text-xs text-red-600" title={lb.error_msg}>查询失败</span>;
          }
          return <span className="font-mono font-medium">{fmtUSD(lb?.balance)}</span>;
        },
      },
      {
        id: 'quota',
        header: '配额 / 已用',
        enableSorting: false,
        cell: ({ row }) => {
          const lb = row.original.latest_balance;
          return (
            <span className="font-mono text-xs text-slate-600">
              {fmtUSD(lb?.quota)} / {fmtUSD(lb?.used_quota)}
            </span>
          );
        },
      },
      {
        id: 'threshold',
        header: '阈值（预警/充足）',
        enableSorting: false,
        cell: ({ row }) =>
          row.original.threshold ? (
            <span className="font-mono text-xs text-slate-600">
              ${row.original.threshold.warning_min} / ${row.original.threshold.sufficient_min}
            </span>
          ) : (
            <span className="text-xs text-slate-400">未配置</span>
          ),
      },
      {
        id: 'updated',
        header: '更新时间',
        enableSorting: false,
        cell: ({ row }) =>
          row.original.latest_balance ? (
            <span className="text-xs text-slate-500">{formatRelativeTime(row.original.latest_balance.ts)}</span>
          ) : (
            <span className="text-xs text-slate-400">从未</span>
          ),
      },
      {
        id: 'actions',
        header: () => <span className="block text-right">操作</span>,
        enableSorting: false,
        cell: ({ row }) => {
          const s = row.original;
          const polling = pollMut.isPending && pollMut.variables === s.id;
          return (
            <div className="flex justify-end gap-1">
              <Button variant="link" size="sm" disabled={polling} onClick={() => pollMut.mutate(s.id)}>
                {polling ? '查询中…' : '查询'}
              </Button>
              <Button variant="link" size="sm" onClick={() => setEditingThreshold(s)}>阈值</Button>
              <Button variant="link" size="sm" onClick={() => setEditingStation(s)}>编辑</Button>
              <Button variant="link" size="sm" className="text-red-500" onClick={() => handleDelete(s)}>删除</Button>
            </div>
          );
        },
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [pollMut.isPending, pollMut.variables],
  );

  return (
    <div className="mx-auto max-w-6xl">
      <PageHeader
        title="余额监控"
        subtitle="上游站点余额与阈值状态（每分钟自动刷新，按紧急程度排序；cron 每小时轮询）"
        actions={
          <>
            <Button variant="secondary" onClick={() => refetch()} disabled={isFetching}>
              <RefreshCw className="h-4 w-4" />{isFetching ? '刷新中…' : '刷新'}
            </Button>
            <Button onClick={() => setEditingStation(null)}>
              <Plus className="h-4 w-4" />新增站点
            </Button>
          </>
        }
      />

      {isLoading ? (
        <div className="space-y-4">
          <div className="grid grid-cols-2 gap-4 md:grid-cols-4">
            {Array.from({ length: 4 }).map((_, i) => (
              <Skeleton key={i} className="h-24 w-full rounded-xl" />
            ))}
          </div>
          <Skeleton className="h-64 w-full rounded-xl" />
        </div>
      ) : isError ? (
        <div className="rounded-xl border border-slate-200 bg-white">
          <EmptyState
            variant="error"
            message={`加载失败：${error instanceof Error ? error.message : '未知错误'}`}
            onRetry={() => refetch()}
          />
        </div>
      ) : (
        <div className="space-y-4">
          {/* 统计卡 */}
          <div className="grid grid-cols-2 gap-4 md:grid-cols-4">
            <StatCard label="站点总数" value={stats.total} sub={stats.unknown > 0 ? `${stats.unknown} 个未知状态` : undefined} />
            <StatCard label="余额不足" value={stats.insufficient} tone={stats.insufficient > 0 ? 'danger' : 'neutral'} />
            <StatCard label="预警" value={stats.warning} tone={stats.warning > 0 ? 'warning' : 'neutral'} />
            <StatCard label="充足" value={stats.sufficient} tone={stats.sufficient > 0 ? 'success' : 'neutral'} />
          </div>

          {/* 站点表格 */}
          <div className="overflow-x-auto rounded-xl border border-slate-200 bg-white">
            {sortedStations.length === 0 ? (
              <EmptyState
                message="暂无上游站点"
                action={{ label: '新增站点', onClick: () => setEditingStation(null) }}
              />
            ) : (
              <DataTable columns={columns} data={sortedStations} rowKey={(s) => s.id} />
            )}
          </div>
        </div>
      )}

      {editingThreshold && (
        <ThresholdEditModal
          station={editingThreshold}
          onClose={() => setEditingThreshold(null)}
        />
      )}
      {editingStation !== undefined && (
        <StationEditDialog
          key={editingStation === null ? 'new' : editingStation.id}
          station={editingStation}
          onClose={() => setEditingStation(undefined)}
        />
      )}
    </div>
  );
}
