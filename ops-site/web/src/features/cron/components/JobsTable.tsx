import { useMemo, useState } from 'react';
import { type ColumnDef } from '@tanstack/react-table';
import type { JobSummary } from '../types';
import { RunsRow } from './RunsRow';
import { DataTable } from '@/components/composite/DataTable';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';

interface Props {
  jobs: JobSummary[];
}

const statusVariant: Record<string, 'success' | 'destructive' | 'default' | 'secondary'> = {
  success: 'success',
  fail: 'destructive',
  running: 'default',
};

function StatusBadge({ status }: { status: string }) {
  return <Badge variant={statusVariant[status] ?? 'secondary'}>{status || '-'}</Badge>;
}

function formatRelativeTime(isoDate: string): string {
  const diff = Date.now() - new Date(isoDate).getTime();
  const mins = Math.floor(diff / 60000);
  if (mins < 1) return '刚刚';
  if (mins < 60) return `${mins} 分钟前`;
  const hours = Math.floor(mins / 60);
  if (hours < 24) return `${hours} 小时前`;
  return `${Math.floor(hours / 24)} 天前`;
}

export function JobsTable({ jobs }: Props) {
  const [expanded, setExpanded] = useState<string | null>(null);

  const columns = useMemo<ColumnDef<JobSummary>[]>(
    () => [
      {
        accessorKey: 'name',
        header: 'Job 名',
        enableSorting: false,
        cell: ({ row }) => <span className="font-mono">{row.original.name}</span>,
      },
      {
        accessorKey: 'schedule',
        header: 'Schedule',
        enableSorting: false,
        cell: ({ row }) => <span className="font-mono text-sm">{row.original.schedule}</span>,
      },
      {
        accessorKey: 'last_run_at',
        header: '上次运行',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="text-sm">
            {row.original.last_run_at ? formatRelativeTime(row.original.last_run_at) : '-'}
          </span>
        ),
      },
      {
        accessorKey: 'last_status',
        header: '状态',
        enableSorting: false,
        cell: ({ row }) => <StatusBadge status={row.original.last_status} />,
      },
      {
        accessorKey: 'consecutive_failures',
        header: '连续失败',
        enableSorting: false,
        cell: ({ row }) => (
          <span className={row.original.consecutive_failures > 0 ? 'font-bold text-red-600' : ''}>
            {row.original.consecutive_failures}
          </span>
        ),
      },
      {
        id: 'actions',
        header: '操作',
        enableSorting: false,
        cell: ({ row }) => (
          <Button
            variant="link"
            size="sm"
            onClick={() => setExpanded((cur) => (cur === row.original.name ? null : row.original.name))}
          >
            {expanded === row.original.name ? '收起' : '展开'}
          </Button>
        ),
      },
    ],
    [expanded],
  );

  return (
    <DataTable
      columns={columns}
      data={jobs}
      rowKey={(j) => j.name}
      expandedKey={expanded}
      renderSubRow={(j) => <RunsRow jobName={j.name} />}
    />
  );
}
