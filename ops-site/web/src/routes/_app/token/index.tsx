import { createFileRoute, useNavigate } from '@tanstack/react-router';
import { useState } from 'react';
import { useTokenList, useDisableToken, useEnableToken } from '@/features/token/api';
import { TokenFilterBar } from '@/features/token/components/TokenFilterBar';
import { TokenTable } from '@/features/token/components/TokenTable';
import { Pagination } from '@/components/composite/Pagination';
import { TokenDrawer } from '@/features/token/components/TokenDrawer';
import { Skeleton } from '@/components/ui/skeleton';
import { confirm } from '@/lib/confirm';
import { notify } from '@/lib/notify';
import type { TokenDTO, TokenQueryParams } from '@/features/token/types';

type SearchSchema = Partial<TokenQueryParams>;

export const Route = createFileRoute('/_app/token/')({
  validateSearch: (s: Record<string, unknown>): SearchSchema => ({
    user_id: s.user_id ? Number(s.user_id) : undefined,
    username: typeof s.username === 'string' ? s.username : undefined,
    status: s.status ? Number(s.status) : undefined,
    quota_min: s.quota_min ? Number(s.quota_min) : undefined,
    quota_max: s.quota_max ? Number(s.quota_max) : undefined,
    created_after: s.created_after ? Number(s.created_after) : undefined,
    created_before: s.created_before ? Number(s.created_before) : undefined,
    page: s.page ? Number(s.page) : 1,
    page_size: s.page_size ? Number(s.page_size) : 50,
  }),
  component: TokenPage,
});

function TokenPage() {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: Route.fullPath });
  const params: TokenQueryParams = {
    page: search.page ?? 1,
    page_size: search.page_size ?? 50,
    user_id: search.user_id,
    username: search.username,
    status: search.status,
    quota_min: search.quota_min,
    quota_max: search.quota_max,
    created_after: search.created_after,
    created_before: search.created_before,
  };
  const { data, isLoading, error } = useTokenList(params);
  const [selected, setSelected] = useState<TokenDTO | null>(null);
  const disable = useDisableToken();
  const enable = useEnableToken();

  const updateSearch = (next: Partial<TokenQueryParams>) => {
    navigate({ search: { ...search, ...next } as SearchSchema });
  };

  const handleInlineDisable = async (t: TokenDTO) => {
    const ok = await confirm({
      title: '禁用令牌',
      message: `确定禁用 ${t.key}？`,
      confirmText: '禁用',
    });
    if (!ok) return;
    try {
      await disable.mutateAsync(t.id);
      notify.success('已禁用');
    } catch (e) {
      notify.error(`禁用失败：${(e as Error).message}`);
    }
  };

  const handleInlineEnable = async (t: TokenDTO) => {
    const ok = await confirm({ title: '启用令牌', message: `确定启用 ${t.key}？`, confirmText: '启用' });
    if (!ok) return;
    try {
      await enable.mutateAsync(t.id);
      notify.success('已启用');
    } catch (e) {
      notify.error(`启用失败：${(e as Error).message}`);
    }
  };

  return (
    <div className="flex flex-col gap-3 p-4">
      <h1 className="text-xl font-semibold">令牌稽核</h1>
      <TokenFilterBar
        initial={params}
        totalCount={data?.total ?? 0}
        onSubmit={(next) => updateSearch(next)}
      />
      {error && <div className="rounded bg-red-50 p-2 text-sm text-red-700">加载失败：{(error as Error).message}</div>}
      {isLoading ? (
        <div className="space-y-2 rounded-xl border border-slate-200 bg-white p-4">
          {Array.from({ length: 8 }).map((_, i) => <Skeleton key={i} className="h-10 w-full" />)}
        </div>
      ) : data && data.total > 5000 ? (
        <div className="rounded bg-yellow-50 p-2 text-sm text-yellow-800">结果过多（{data.total} 条），请缩小查询范围</div>
      ) : (
        <>
          <TokenTable
            rows={data?.data ?? []}
            onDisable={handleInlineDisable}
            onEnable={handleInlineEnable}
            onOpenDetail={(t) => setSelected(t)}
          />
          <Pagination
            page={params.page}
            pageSize={params.page_size}
            total={data?.total ?? 0}
            onChange={(p) => updateSearch({ page: p })}
          />
        </>
      )}
      <TokenDrawer
        token={selected}
        onClose={() => setSelected(null)}
        onActionDone={() => { setSelected(null); }}
      />
    </div>
  );
}
