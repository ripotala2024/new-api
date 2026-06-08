import { useMemo, useState } from 'react';
import { type ColumnDef } from '@tanstack/react-table';
import type { ErrorAggregation } from '../types';
import { DataTable } from '@/components/composite/DataTable';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';

interface Props {
  data: ErrorAggregation[];
}

const SOURCE_META: Record<string, { text: string; variant: 'default' | 'secondary' | 'success' | 'warning' }> = {
  mainstation: { text: '用户请求', variant: 'default' },
  probe: { text: '探活', variant: 'warning' },
};

export function ErrorListTable({ data }: Props) {
  const [expandedId, setExpandedId] = useState<number | null>(null);

  const columns = useMemo<ColumnDef<ErrorAggregation>[]>(
    () => [
      {
        accessorKey: 'error_code',
        header: '错误码',
        enableSorting: false,
        cell: ({ row }) => <span className="font-mono">{row.original.error_code}</span>,
      },
      {
        accessorKey: 'source',
        header: '来源',
        enableSorting: false,
        cell: ({ row }) => {
          const meta = SOURCE_META[row.original.source] ?? { text: row.original.source, variant: 'secondary' as const };
          return <Badge variant={meta.variant}>{meta.text}</Badge>;
        },
      },
      {
        accessorKey: 'count',
        header: '次数',
        enableSorting: false,
        cell: ({ row }) => <span className="font-semibold">{row.original.count}</span>,
      },
      {
        accessorKey: 'window_start',
        header: '时间窗',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="text-xs text-slate-600">
            {new Date(row.original.window_start).toLocaleString('zh-CN')}
          </span>
        ),
      },
      {
        accessorKey: 'sample',
        header: '样例',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="block max-w-md truncate">{row.original.sample}</span>
        ),
      },
      {
        id: 'expand',
        header: '',
        enableSorting: false,
        cell: ({ row }) => (
          <Button
            variant="link"
            size="sm"
            onClick={() => setExpandedId((cur) => (cur === row.original.id ? null : row.original.id))}
          >
            {expandedId === row.original.id ? '收起' : '展开'}
          </Button>
        ),
      },
    ],
    [expandedId],
  );

  return (
    <DataTable
      columns={columns}
      data={data}
      rowKey={(r) => r.id}
      emptyMessage="暂无错误记录"
      expandedKey={expandedId}
      renderSubRow={(r) => (
        <pre className="whitespace-pre-wrap break-all px-3 py-3 text-xs">{r.sample}</pre>
      )}
    />
  );
}
