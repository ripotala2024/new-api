interface Props {
  page: number;
  pageSize: number;
  total: number;
  onChange: (page: number) => void;
}

export function Pagination({ page, pageSize, total, onChange }: Props) {
  const lastPage = Math.max(1, Math.ceil(total / pageSize));
  return (
    <div className="flex items-center justify-end gap-2 py-2 text-sm">
      <button className="rounded border px-2 py-1 disabled:opacity-50" disabled={page <= 1} onClick={() => onChange(page - 1)}>上一页</button>
      <span>第 {page} / {lastPage} 页</span>
      <button className="rounded border px-2 py-1 disabled:opacity-50" disabled={page >= lastPage} onClick={() => onChange(page + 1)}>下一页</button>
    </div>
  );
}
