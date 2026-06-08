import { cn } from '@/lib/utils';

interface PaginationProps {
  page: number;
  pageSize: number;
  total: number;
  onChange: (page: number) => void;
}

export function Pagination({ page, pageSize, total, onChange }: PaginationProps) {
  const lastPage = Math.max(1, Math.ceil(total / pageSize));
  const start = total === 0 ? 0 : (page - 1) * pageSize + 1;
  const end = Math.min(page * pageSize, total);

  return (
    <div className="flex items-center justify-between px-4 py-2.5">
      <span className="text-xs text-slate-600">显示 {start}-{end} / {total}</span>
      <div className="flex items-center gap-1">
        <button
          onClick={() => onChange(page - 1)}
          disabled={page <= 1}
          className="rounded-md border border-slate-200 px-2.5 py-1 text-xs text-slate-600 disabled:opacity-40 hover:enabled:border-blue-500"
        >
          上一页
        </button>
        <span className="px-2 text-xs text-slate-600">第 {page} / {lastPage} 页</span>
        <button
          onClick={() => onChange(page + 1)}
          disabled={page >= lastPage}
          className={cn(
            'rounded-md border border-slate-200 px-2.5 py-1 text-xs text-slate-600',
            'disabled:opacity-40 hover:enabled:border-blue-500',
          )}
        >
          下一页
        </button>
      </div>
    </div>
  );
}
