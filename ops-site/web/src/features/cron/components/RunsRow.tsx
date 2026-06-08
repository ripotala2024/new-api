import { useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { type ColumnDef } from '@tanstack/react-table';
import { fetchCronRuns } from '../api';
import type { CronRun } from '../types';
import { DataTable } from '@/components/composite/DataTable';
import { Badge } from '@/components/ui/badge';

interface Props {
  jobName: string;
}

const statusVariant: Record<string, 'success' | 'destructive' | 'default' | 'secondary'> = {
  success: 'success',
  fail: 'destructive',
  running: 'default',
};

function StatusBadge({ status }: { status: string }) {
  return <Badge variant={statusVariant[status] ?? 'secondary'}>{status}</Badge>;
}

export function RunsRow({ jobName }: Props) {
  const { data, isLoading, error } = useQuery({
    queryKey: ['cron-runs', jobName],
    queryFn: () => fetchCronRuns(jobName, 20, 0),
  });

  const columns = useMemo<ColumnDef<CronRun>[]>(
    () => [
      {
        accessorKey: 'started_at',
        header: '开始时间',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="font-mono text-xs">{new Date(row.original.started_at).toLocaleString()}</span>
        ),
      },
      {
        accessorKey: 'finished_at',
        header: '结束时间',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="font-mono text-xs">
            {row.original.finished_at ? new Date(row.original.finished_at).toLocaleString() : '-'}
          </span>
        ),
      },
      {
        id: 'duration',
        header: '耗时',
        enableSorting: false,
        cell: ({ row }) =>
          row.original.finished_at
            ? `${new Date(row.original.finished_at).getTime() - new Date(row.original.started_at).getTime()} ms`
            : '-',
      },
      {
        accessorKey: 'status',
        header: '状态',
        enableSorting: false,
        cell: ({ row }) => <StatusBadge status={row.original.status} />,
      },
      {
        accessorKey: 'err_msg',
        header: '错误信息',
        enableSorting: false,
        cell: ({ row }) =>
          row.original.err_msg ? (
            <details className="max-w-xs cursor-pointer">
              <summary className="truncate text-red-600">{row.original.err_msg.slice(0, 50)}</summary>
              <pre className="mt-2 whitespace-pre-wrap rounded bg-slate-100 p-2 text-xs">
                {row.original.err_msg}
              </pre>
            </details>
          ) : (
            '-'
          ),
      },
    ],
    [],
  );

  const runs = data?.data.items ?? [];

  return (
    <div className="p-4">
      <DataTable
        columns={columns}
        data={runs}
        rowKey={(r) => r.id}
        loading={isLoading}
        error={!!error}
        emptyMessage={error ? '加载失败' : '暂无运行记录'}
      />
    </div>
  );
}
