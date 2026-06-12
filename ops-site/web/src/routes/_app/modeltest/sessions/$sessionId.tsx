// Story 5.1 — 会话历史详情页（只读）
// 路由: /modeltest/sessions/$sessionId
import { createFileRoute, useNavigate } from '@tanstack/react-router';
import { useEffect, useState } from 'react';
import { confirm } from '@/lib/confirm';
import { notify } from '@/lib/notify';
import { modeltestApi } from '@/features/modeltest/api';
import { RevealKeyDialog } from '@/features/modeltest/components/RevealKeyDialog';
import type { SessionDetail } from '@/features/modeltest/types';

export const Route = createFileRoute('/_app/modeltest/sessions/$sessionId')({
  component: SessionDetailPage,
});

// 步骤结果中文映射
const STEP_RESULT_LABELS: Record<string, string> = {
  pending: '待测',
  pass: '通过',
  fail: '失败',
  skip: '跳过',
};

// 综合结论中文映射
const FINAL_RESULT_LABELS: Record<string, string> = {
  pending: '待定',
  pass: '通过',
  fail: '失败',
};

// 判断结论中文映射
const JUDGEMENT_LABELS: Record<string, string> = {
  pending: '待判',
  pass: '通过',
  fail: '失败',
};

function SessionDetailPage() {
  const { sessionId } = Route.useParams();
  const nav = useNavigate();
  const [det, setDet] = useState<SessionDetail | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [keyDialogOpen, setKeyDialogOpen] = useState(false);

  useEffect(() => {
    setLoadError(null);
    modeltestApi
      .getSession(Number(sessionId))
      .then((r) => setDet(r.data))
      .catch((e: unknown) => setLoadError((e as Error)?.message ?? '加载失败'));
  }, [sessionId]);

  // 克隆会话并导航到新会话详情
  const handleClone = async () => {
    if (!det) return;
    const ok = await confirm({
      title: '克隆该会话并重新测试？',
      message: '将用相同参数创建一个新会话。',
    });
    if (!ok) return;
    try {
      const r = await modeltestApi.cloneSession(det.session.id);
      notify.success(`已克隆，新会话 #${r.data.session_id}`);
      nav({
        to: '/modeltest/sessions/$sessionId',
        params: { sessionId: String(r.data.session_id) },
      });
    } catch (e: unknown) {
      notify.error((e as Error)?.message ?? '克隆失败');
    }
  };

  // 明文 API Key 在安全弹窗内展示（默认打码 + 复制），不走 toast 防止泄露
  const handleRevealKey = () => {
    if (!det) return;
    setKeyDialogOpen(true);
  };

  if (loadError) {
    return <div className="p-6 text-sm text-red-600">加载失败：{loadError}</div>;
  }

  if (!det) {
    return <p className="p-6 text-sm text-gray-500">加载中…</p>;
  }

  const s = det.session;

  return (
    <div className="mx-auto max-w-5xl space-y-4 p-6">
      <RevealKeyDialog
        sessionId={s.id}
        open={keyDialogOpen}
        onClose={() => setKeyDialogOpen(false)}
      />
      {/* 顶部：标题 + 操作按钮 */}
      <header className="flex items-center justify-between">
        <h1 className="text-xl font-semibold">会话 #{s.id}（只读）</h1>
        <div className="flex gap-2">
          <button
            type="button"
            className="rounded border border-gray-300 px-3 py-1 text-sm hover:bg-gray-50"
            onClick={handleRevealKey}
          >
            查看明文 API Key
          </button>
          <button
            type="button"
            className="rounded bg-blue-600 px-3 py-1 text-sm text-white hover:bg-blue-700"
            onClick={handleClone}
          >
            克隆参数重测
          </button>
        </div>
      </header>

      {/* 基础参数 */}
      <section className="rounded border p-4 text-sm space-y-1">
        <h2 className="font-medium mb-2">基础参数</h2>
        <p>
          <span className="inline-block w-24 text-gray-500">Provider：</span>
          {s.provider_type}
        </p>
        <p>
          <span className="inline-block w-24 text-gray-500">Base URL：</span>
          {s.base_url}
        </p>
        <p>
          <span className="inline-block w-24 text-gray-500">API Key：</span>
          {s.api_key_masked}
        </p>
        <p>
          <span className="inline-block w-24 text-gray-500">模型：</span>
          {s.model}
        </p>
        <p>
          <span className="inline-block w-24 text-gray-500">备注：</span>
          {s.label || '—'}
        </p>
        <p>
          <span className="inline-block w-24 text-gray-500">创建者：</span>
          {s.created_by_name}
        </p>
        <p>
          <span className="inline-block w-24 text-gray-500">创建时间：</span>
          {s.created_at}
        </p>
        {s.finalized_at && (
          <p>
            <span className="inline-block w-24 text-gray-500">结案时间：</span>
            {s.finalized_at}
          </p>
        )}
      </section>

      {/* 综合结论 */}
      <section className="rounded border p-4 text-sm space-y-1">
        <h2 className="font-medium mb-2">综合结论</h2>
        <p>
          <span className="inline-block w-24 text-gray-500">结果：</span>
          <strong>{FINAL_RESULT_LABELS[s.final_result] ?? s.final_result}</strong>
          {s.final_mode && (
            <span className="ml-2 text-gray-400">
              （{s.final_mode === 'auto' ? '自动' : '手动'}）
            </span>
          )}
        </p>
        {s.final_note && (
          <p>
            <span className="inline-block w-24 text-gray-500">备注：</span>
            {s.final_note}
          </p>
        )}
      </section>

      {/* 三步详情 */}
      {([1, 2, 3] as const).map((stepNo) => {
        const stepResultKey = `step${stepNo}_result` as
          | 'step1_result'
          | 'step2_result'
          | 'step3_result';
        const stepResult = s[stepResultKey];
        const stepsForThis = det.steps.filter((x) => x.step_no === stepNo);
        const stepTitle =
          stepNo === 1
            ? 'Step 1 — 身份认知'
            : stepNo === 2
              ? 'Step 2 — 智能评估'
              : 'Step 3 — CC 接入测试';

        return (
          <section key={stepNo} className="rounded border p-4">
            <h2 className="mb-2 text-sm font-medium">
              {stepTitle}
              <span className="ml-2 font-normal text-gray-500">
                结果：{STEP_RESULT_LABELS[stepResult] ?? stepResult}
              </span>
            </h2>
            {stepNo === 3 && s.step3_note && (
              <p className="mb-2 text-sm text-gray-600">备注：{s.step3_note}</p>
            )}
            {stepsForThis.length === 0 ? (
              <p className="text-sm text-gray-400">暂无记录</p>
            ) : (
              <ul className="space-y-2 text-sm">
                {stepsForThis.map((x) => (
                  <li key={x.id} className="rounded border p-3">
                    <p className="mb-1 text-xs text-gray-500">
                      #{x.id} · seq {x.seq} · HTTP {x.status_code} · {x.latency_ms}ms ·{' '}
                      {JUDGEMENT_LABELS[x.judgement] ?? x.judgement}
                    </p>
                    <p className="mb-1">
                      <strong>Prompt：</strong>
                      {x.prompt}
                    </p>
                    {x.response && (
                      <p className="mb-1">
                        <strong>Response：</strong>
                        {x.response}
                      </p>
                    )}
                    {x.error_message && (
                      <p className="text-red-600">
                        <strong>错误：</strong>
                        {x.error_message}
                      </p>
                    )}
                    {x.judge_note && (
                      <p className="text-gray-600">判读备注：{x.judge_note}</p>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </section>
        );
      })}
    </div>
  );
}
