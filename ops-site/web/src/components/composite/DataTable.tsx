import { Fragment, type ReactNode } from 'react';
import {
  flexRender, getCoreRowModel, getSortedRowModel,
  useReactTable, type ColumnDef, type SortingState,
} from '@tanstack/react-table';
import { ArrowUpDown, ArrowUp, ArrowDown } from 'lucide-react';
import { Skeleton } from '@/components/ui/skeleton';
import { EmptyState } from './EmptyState';

interface DataTableProps<T> {
  columns: ColumnDef<T>[];
  data: T[];
  rowKey: (row: T) => string | number;
  sorting?: SortingState;
  onSortingChange?: (s: SortingState) => void;
  loading?: boolean;
  emptyMessage?: string;
  onRetry?: () => void;
  error?: boolean;
  // 受控展开行：调用方决定哪一行展开并提供子行内容。
  // 触发 UI 由调用方在列定义里自行放置（按钮/整行点击均可）。
  expandedKey?: string | number | null;
  renderSubRow?: (row: T) => ReactNode;
}

export function DataTable<T>({
  columns, data, rowKey, sorting, onSortingChange,
  loading, emptyMessage = '暂无数据', onRetry, error,
  expandedKey, renderSubRow,
}: DataTableProps<T>) {
  const table = useReactTable({
    data,
    columns,
    state: sorting ? { sorting } : undefined,
    onSortingChange: onSortingChange
      ? (updater) => {
          const next = typeof updater === 'function' ? updater(sorting ?? []) : updater;
          onSortingChange(next);
        }
      : undefined,
    getCoreRowModel: getCoreRowModel(),
    getSortedRowModel: getSortedRowModel(),
  });

  if (loading) {
    return (
      <div data-testid="datatable-skeleton" className="space-y-2 p-4">
        {Array.from({ length: 6 }).map((_, i) => <Skeleton key={i} className="h-10 w-full" />)}
      </div>
    );
  }
  if (error) return <EmptyState variant="error" message={emptyMessage} onRetry={onRetry} />;
  if (data.length === 0) return <EmptyState variant="empty" message={emptyMessage} />;

  return (
    <table className="w-full border-collapse">
      <thead>
        {table.getHeaderGroups().map((hg) => (
          <tr key={hg.id}>
            {hg.headers.map((h) => {
              const sortable = h.column.getCanSort();
              const dir = h.column.getIsSorted();
              return (
                <th
                  key={h.id}
                  onClick={sortable ? h.column.getToggleSortingHandler() : undefined}
                  className={`border-b border-slate-200 bg-slate-50 px-4 py-[11px] text-left text-xs font-medium text-slate-600 ${sortable ? 'cursor-pointer select-none' : ''}`}
                >
                  <span className="inline-flex items-center gap-1">
                    {flexRender(h.column.columnDef.header, h.getContext())}
                    {sortable && (dir === 'asc' ? <ArrowUp className="h-3 w-3" /> : dir === 'desc' ? <ArrowDown className="h-3 w-3" /> : <ArrowUpDown className="h-3 w-3 text-slate-400" />)}
                  </span>
                </th>
              );
            })}
          </tr>
        ))}
      </thead>
      <tbody>
        {table.getRowModel().rows.map((row) => {
          const key = rowKey(row.original);
          const sub = renderSubRow && expandedKey === key ? renderSubRow(row.original) : null;
          return (
            <Fragment key={key}>
              <tr className="hover:bg-slate-50">
                {row.getVisibleCells().map((cell) => (
                  <td key={cell.id} className="border-b border-slate-100 px-4 py-3 text-sm text-slate-900">
                    {flexRender(cell.column.columnDef.cell, cell.getContext())}
                  </td>
                ))}
              </tr>
              {sub && (
                <tr>
                  <td colSpan={row.getVisibleCells().length} className="border-b border-slate-100 bg-slate-50 p-0">
                    {sub}
                  </td>
                </tr>
              )}
            </Fragment>
          );
        })}
      </tbody>
    </table>
  );
}
