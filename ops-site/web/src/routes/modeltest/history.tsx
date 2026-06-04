import { createFileRoute, useNavigate } from '@tanstack/react-router';
import { useEffect, useState } from 'react';
import { notify } from '@/lib/notify';
import { modeltestApi } from '@/features/modeltest/api';
import type { FinalResult, ProviderType, SessionRow } from '@/features/modeltest/types';

export const Route = createFileRoute('/modeltest/history')({
  component: HistoryPage,
});

// badge 颜色映射
const resultBadgeClass: Record<string, string> = {
  pass: 'bg-green-100 text-green-700',
  fail: 'bg-red-100 text-red-700',
  skip: 'bg-gray-100 text-gray-500',
  pending: 'bg-yellow-100 text-yellow-700',
};

function ResultBadge({ value }: { value: string }) {
  return (
    <span
      className={`inline-block rounded px-2 py-0.5 text-xs font-medium ${resultBadgeClass[value] ?? 'bg-gray-100 text-gray-500'}`}
    >
      {value}
    </span>
  );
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
  const [cloning, setCloning] = useState<number | null>(null);

  const reload = async (p = page) => {
    setLoading(true);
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
      // 注：新会话 ID 为 resp.data.session_id，可按需存储后在主页消费
      void resp;
    } catch (e: unknown) {
      notify.error((e as Error)?.message ?? '克隆失败');
    } finally {
      setCloning(null);
    }
  };

  const totalPages = Math.max(1, Math.ceil(total / size));

  return (
    <div className="mx-auto max-w-6xl space-y-4 p-6">
      <header className="flex items-center justify-between">
        <h1 className="text-xl font-semibold">测试历史</h1>
        <button
          type="button"
          className="text-sm text-blue-600 hover:underline"
          onClick={() => nav({ to: '/modeltest/' })}
        >
          返回测试
        </button>
      </header>

      {/* 过滤栏 */}
      <div className="flex flex-wrap items-end gap-3">
        <div className="flex flex-col gap-1">
          <label className="text-xs text-gray-500">关键词</label>
          <input
            type="text"
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            onKeyDown={(e) => e.key === 'Enter' && handleSearch()}
            placeholder="模型 / 标签 / BaseURL"
            className="w-52 rounded border px-2 py-1 text-sm"
          />
        </div>
        <div className="flex flex-col gap-1">
          <label className="text-xs text-gray-500">提供商</label>
          <select
            value={filterProvider}
            onChange={(e) => setFilterProvider(e.target.value as ProviderType | '')}
            className="rounded border px-2 py-1 text-sm"
          >
            <option value="">全部</option>
            <option value="openai">OpenAI</option>
            <option value="openai-compatible">OpenAI 兼容</option>
            <option value="claude">Claude</option>
            <option value="gemini">Gemini</option>
          </select>
        </div>
        <div className="flex flex-col gap-1">
          <label className="text-xs text-gray-500">最终结果</label>
          <select
            value={filterFinal}
            onChange={(e) => setFilterFinal(e.target.value as FinalResult | '')}
            className="rounded border px-2 py-1 text-sm"
          >
            <option value="">全部</option>
            <option value="pass">通过</option>
            <option value="fail">失败</option>
            <option value="skip">跳过</option>
            <option value="pending">进行中</option>
          </select>
        </div>
        <button
          type="button"
          onClick={handleSearch}
          disabled={loading}
          className="rounded bg-blue-600 px-3 py-1.5 text-sm text-white hover:bg-blue-700 disabled:opacity-50"
        >
          搜索
        </button>
      </div>

      {/* 表格 */}
      <div className="overflow-x-auto rounded border">
        <table className="w-full text-sm">
          <thead className="bg-gray-50 text-left text-xs text-gray-500">
            <tr>
              <th className="border-b px-3 py-2">ID</th>
              <th className="border-b px-3 py-2">提供商</th>
              <th className="border-b px-3 py-2">模型 / 标签</th>
              <th className="border-b px-3 py-2">最终结果</th>
              <th className="border-b px-3 py-2">创建时间</th>
              <th className="border-b px-3 py-2">完成时间</th>
              <th className="border-b px-3 py-2">操作</th>
            </tr>
          </thead>
          <tbody>
            {loading && rows.length === 0 ? (
              <tr>
                <td colSpan={7} className="px-3 py-6 text-center text-gray-400">
                  加载中…
                </td>
              </tr>
            ) : rows.length === 0 ? (
              <tr>
                <td colSpan={7} className="px-3 py-6 text-center text-gray-400">
                  暂无数据
                </td>
              </tr>
            ) : (
              rows.map((r) => (
                <tr key={r.id} className="border-b last:border-b-0 hover:bg-gray-50">
                  <td className="px-3 py-2 font-mono text-xs text-gray-500">{r.id}</td>
                  <td className="px-3 py-2">{r.provider_type}</td>
                  <td className="px-3 py-2">
                    <div className="font-medium">{r.model}</div>
                    {r.label && (
                      <div className="text-xs text-gray-400">{r.label}</div>
                    )}
                  </td>
                  <td className="px-3 py-2">
                    <ResultBadge value={r.final_result} />
                  </td>
                  <td className="px-3 py-2 text-xs text-gray-500">{r.created_at}</td>
                  <td className="px-3 py-2 text-xs text-gray-500">
                    {r.finalized_at ?? '—'}
                  </td>
                  <td className="px-3 py-2">
                    <div className="flex items-center gap-3">
                      <button
                        type="button"
                        className="text-xs text-blue-600 hover:underline"
                        onClick={() =>
                          nav({
                            to: '/modeltest/sessions/$sessionId' as never,
                            params: { sessionId: String(r.id) } as never,
                          })
                        }
                      >
                        详情
                      </button>
                      <button
                        type="button"
                        className="text-xs text-blue-600 hover:underline disabled:cursor-not-allowed disabled:opacity-50"
                        disabled={cloning === r.id}
                        onClick={() => handleClone(r.id)}
                      >
                        {cloning === r.id ? '克隆中…' : '克隆重测'}
                      </button>
                    </div>
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>

      {/* 分页 */}
      <div className="flex items-center justify-between text-sm text-gray-600">
        <span>共 {total} 条</span>
        <div className="flex items-center gap-2">
          <button
            type="button"
            disabled={page <= 1}
            onClick={() => reload(page - 1)}
            className="rounded border px-2 py-1 disabled:opacity-50"
          >
            上一页
          </button>
          <span>
            第 {page} / {totalPages} 页
          </span>
          <button
            type="button"
            disabled={page >= totalPages}
            onClick={() => reload(page + 1)}
            className="rounded border px-2 py-1 disabled:opacity-50"
          >
            下一页
          </button>
        </div>
      </div>
    </div>
  );
}
