import { createFileRoute, useNavigate } from '@tanstack/react-router';
import { useEffect, useMemo, useState } from 'react';
import { type ColumnDef } from '@tanstack/react-table';
import { notify } from '@/lib/notify';
import { modeltestApi } from '@/features/modeltest/api';
import type { FinalResult, ProviderType, SessionRow } from '@/features/modeltest/types';
import { DataTable } from '@/components/composite/DataTable';
import { FilterBar } from '@/components/composite/FilterBar';
import { Pagination } from '@/components/composite/Pagination';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';

export const Route = createFileRoute('/_app/modeltest/history')({
  component: HistoryPage,
});

const resultBadgeVariant: Record<string, 'success' | 'destructive' | 'secondary' | 'warning'> = {
  pass: 'success',
  fail: 'destructive',
  skip: 'secondary',
  pending: 'warning',
};

function ResultBadge({ value }: { value: string }) {
  return <Badge variant={resultBadgeVariant[value] ?? 'secondary'}>{value}</Badge>;
}

// 导出供测试直接引用
export function HistoryPage() {
  const nav = useNavigate();

  const [rows, setRows] = useState<SessionRow[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const size = 20;

  const [filterProvider, setFilterProvider] = useState<ProviderType | ''>('');
  const [filterFinal, setFilterFinal] = useState<FinalResult | ''>('');
  const [keyword, setKeyword] = useState('');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(false);
  const [cloning, setCloning] = useState<number | null>(null);

  const reload = async (p = page) => {
    setLoading(true);
    setError(false);
    try {
      const resp = await modeltestApi.listSessions({
        page: p,
        size,
        provider_type: filterProvider || undefined,
        final_result: filterFinal || undefined,
        search: keyword || undefined,
      });
      const data = resp.data;
      setRows(data.items ?? []);
      setTotal(data.total ?? 0);
      setPage(p);
    } catch (e: unknown) {
      setError(true);
      notify.error((e as Error)?.message ?? '获取历史列表失败');
    } finally {
      setLoading(false);
    }
  };

  // 初始加载
  useEffect(() => {
    reload(1);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const handleSearch = () => reload(1);

  const handleClone = async (id: number) => {
    setCloning(id);
    try {
      const resp = await modeltestApi.cloneSession(id);
      notify.success('克隆成功，跳转到新会话');
      nav({ to: '/modeltest/' });
      void resp;
    } catch (e: unknown) {
      notify.error((e as Error)?.message ?? '克隆失败');
    } finally {
      setCloning(null);
    }
  };

  const columns = useMemo<ColumnDef<SessionRow>[]>(
    () => [
      {
        accessorKey: 'id',
        header: 'ID',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="font-mono text-xs text-slate-500">{row.original.id}</span>
        ),
      },
      {
        accessorKey: 'provider_type',
        header: '提供商',
        enableSorting: false,
      },
      {
        id: 'model',
        header: '模型 / 标签',
        enableSorting: false,
        cell: ({ row }) => (
          <>
            <div className="font-medium">{row.original.model}</div>
            {row.original.label && (
              <div className="text-xs text-slate-400">{row.original.label}</div>
            )}
          </>
        ),
      },
      {
        accessorKey: 'final_result',
        header: '最终结果',
        enableSorting: false,
        cell: ({ row }) => <ResultBadge value={row.original.final_result} />,
      },
      {
        accessorKey: 'created_at',
        header: '创建时间',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="text-xs text-slate-500">{row.original.created_at}</span>
        ),
      },
      {
        accessorKey: 'finalized_at',
        header: '完成时间',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="text-xs text-slate-500">{row.original.finalized_at ?? '—'}</span>
        ),
      },
      {
        id: 'actions',
        header: '操作',
        enableSorting: false,
        cell: ({ row }) => (
          <div className="flex items-center gap-3">
            <Button
              variant="link"
              size="sm"
              onClick={() =>
                nav({
                  to: '/modeltest/sessions/$sessionId',
                  params: { sessionId: String(row.original.id) },
                })
              }
            >
              详情
            </Button>
            <Button
              variant="link"
              size="sm"
              disabled={cloning === row.original.id}
              onClick={() => handleClone(row.original.id)}
            >
              {cloning === row.original.id ? '克隆中…' : '克隆重测'}
            </Button>
          </div>
        ),
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [cloning],
  );

  return (
    <div className="mx-auto max-w-6xl space-y-4 p-6">
      <header className="flex items-center justify-between">
        <h1 className="text-xl font-semibold">测试历史</h1>
        <Button variant="link" size="sm" onClick={() => nav({ to: '/modeltest/' })}>
          返回测试
        </Button>
      </header>

      <FilterBar
        search={{
          value: keyword,
          onChange: setKeyword,
          placeholder: '模型 / 标签 / BaseURL',
        }}
        selects={[
          {
            value: filterProvider,
            onChange: (v) => setFilterProvider(v as ProviderType | ''),
            placeholder: '全部提供商',
            options: [
              { label: 'OpenAI', value: 'openai' },
              { label: 'OpenAI 兼容', value: 'openai-compatible' },
              { label: 'Claude', value: 'claude' },
              { label: 'Gemini', value: 'gemini' },
            ],
          },
          {
            value: filterFinal,
            onChange: (v) => setFilterFinal(v as FinalResult | ''),
            placeholder: '全部结果',
            options: [
              { label: '通过', value: 'pass' },
              { label: '失败', value: 'fail' },
              { label: '跳过', value: 'skip' },
              { label: '进行中', value: 'pending' },
            ],
          },
        ]}
      >
        <Button onClick={handleSearch} disabled={loading}>
          搜索
        </Button>
      </FilterBar>

      <div className="overflow-x-auto rounded-xl border border-slate-200 bg-white">
        <DataTable
          columns={columns}
          data={rows}
          rowKey={(r) => r.id}
          loading={loading && rows.length === 0}
          error={error}
          emptyMessage={error ? '加载失败' : '暂无数据'}
          onRetry={() => reload(1)}
        />
      </div>

      <div className="flex items-center justify-between text-sm text-slate-600">
        <span>共 {total} 条</span>
        <Pagination page={page} pageSize={size} total={total} onChange={(p) => reload(p)} />
      </div>
    </div>
  );
}
