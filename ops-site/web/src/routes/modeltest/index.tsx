import { createFileRoute, useNavigate } from '@tanstack/react-router';
import { useEffect, useRef, useState } from 'react';
import { notify } from '@/lib/notify';
import { ParamForm } from '@/features/modeltest/components/ParamForm';
import { StepLLMTab } from '@/features/modeltest/components/StepLLMTab';
import { StepCcTestTab } from '@/features/modeltest/components/StepCcTestTab';
import { FinalForm } from '@/features/modeltest/components/FinalForm';
import { modeltestApi } from '@/features/modeltest/api';
import type {
  CreateSessionPayload,
  FinalResult,
  QuestionBank,
  SessionDetail,
} from '@/features/modeltest/types';

export const Route = createFileRoute('/modeltest/')({
  component: ModelTestPage,
});

// ---------- 简易 Tabs（无外部 UI 库依赖）----------

type TabId = 'step1' | 'step2' | 'step3';

const TAB_LABELS: Record<TabId, string> = {
  step1: '身份认知',
  step2: '智能测试',
  step3: '输出控制',
};

interface SimpleTabsProps {
  active: TabId;
  onChange: (id: TabId) => void;
  children: React.ReactNode;
}

function SimpleTabs({ active, onChange, children }: SimpleTabsProps) {
  return (
    <div>
      <div className="flex gap-1 border-b" role="tablist">
        {(Object.keys(TAB_LABELS) as TabId[]).map((id) => (
          <button
            key={id}
            type="button"
            role="tab"
            aria-selected={active === id}
            aria-controls={`tabpanel-${id}`}
            id={`tab-${id}`}
            className={[
              'px-4 py-2 text-sm font-medium transition-colors',
              active === id
                ? 'border-b-2 border-blue-500 text-blue-600'
                : 'text-gray-500 hover:text-gray-700',
            ].join(' ')}
            onClick={() => onChange(id)}
          >
            {TAB_LABELS[id]}
          </button>
        ))}
      </div>
      <div className="pt-4">{children}</div>
    </div>
  );
}

// ---------- 主页面 ----------

// 导出供测试直接引用（TanStack Router 的 createFileRoute 包装在测试中难以穿透）
export function ModelTestPage() {
  const nav = useNavigate();
  const mountedRef = useRef(true);

  const [creating, setCreating] = useState(false);
  const [detail, setDetail] = useState<SessionDetail | null>(null);
  const [bank, setBank] = useState<QuestionBank | null>(null);
  const [activeTab, setActiveTab] = useState<TabId>('step1');

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  // 进入页面后预加载默认题库（供 Tab1/Tab2 使用）
  useEffect(() => {
    modeltestApi
      .getQuestions()
      .then((r) => {
        if (mountedRef.current) setBank(r.data);
      })
      .catch(() => {
        // 题库加载失败不阻塞主流程，静默忽略
      });
  }, []);

  /** 从后端重新拉取 SessionDetail，刷新步骤结果 */
  const refresh = async () => {
    if (!detail) return;
    try {
      const resp = await modeltestApi.getSession(detail.session.id);
      if (mountedRef.current) setDetail(resp.data);
    } catch (e: unknown) {
      notify.error((e as Error)?.message ?? '刷新失败');
    }
  };

  /** 提交 ParamForm 后创建会话并切到 Tab 视图 */
  const handleCreate = async (p: CreateSessionPayload) => {
    setCreating(true);
    try {
      const createResp = await modeltestApi.createSession(p);
      const detResp = await modeltestApi.getSession(createResp.data.session_id);
      if (mountedRef.current) {
        setDetail(detResp.data);
        setActiveTab('step1');
      }
    } catch (e: unknown) {
      notify.error((e as Error)?.message ?? '创建会话失败');
    } finally {
      if (mountedRef.current) setCreating(false);
    }
  };

  /** FinalForm 完成后跳到历史列表 */
  const handleFinalized = (_result: FinalResult) => {
    // TODO(E7): 等 /modeltest/history 路由建立后移除 as never
    nav({ to: '/modeltest/history' as never });
  };

  /** 重置到 ParamForm 状态，重新开始 */
  const handleReset = () => {
    setDetail(null);
    setActiveTab('step1');
  };

  return (
    <div className="mx-auto max-w-5xl space-y-6 p-6">
      <header className="flex items-center justify-between">
        <h1 className="text-xl font-semibold">渠道模型测试</h1>
        <button
          type="button"
          className="text-sm text-blue-600 hover:underline"
          // TODO(E7): 等 /modeltest/history 路由建立后移除 as never
          onClick={() => nav({ to: '/modeltest/history' as never })}
        >
          查看历史
        </button>
      </header>

      {!detail ? (
        /* 阶段 0：填写测试参数，提交后创建会话 */
        <ParamForm onSubmit={handleCreate} loading={creating} />
      ) : (
        <>
          {/* 当前会话摘要信息条 */}
          <div className="flex items-center justify-between rounded border bg-gray-50 p-3 text-sm text-gray-600">
            <span>
              <span className="font-medium">
                {detail.session.label || detail.session.model}
              </span>
              &nbsp;·&nbsp;{detail.session.provider_type}&nbsp;·&nbsp;
              {detail.session.base_url}
            </span>
            <button
              type="button"
              className="text-xs text-gray-400 hover:text-gray-600"
              onClick={handleReset}
            >
              重新开始
            </button>
          </div>

          {/* 三步 Tab 视图 */}
          <SimpleTabs active={activeTab} onChange={setActiveTab}>
            {activeTab === 'step1' && (
              <div
                role="tabpanel"
                id="tabpanel-step1"
                aria-labelledby="tab-step1"
              >
                <StepLLMTab
                  sessionId={detail.session.id}
                  stepNo={1}
                  questions={bank?.step1_identity ?? []}
                  allowCustom={true}
                  initialResult={detail.session.step1_result}
                  existingSteps={detail.steps.filter((s) => s.step_no === 1)}
                  onResultUpdate={refresh}
                />
              </div>
            )}
            {activeTab === 'step2' && (
              <div
                role="tabpanel"
                id="tabpanel-step2"
                aria-labelledby="tab-step2"
              >
                <StepLLMTab
                  sessionId={detail.session.id}
                  stepNo={2}
                  questions={bank?.step2_intelligence ?? []}
                  allowCustom={false}
                  initialResult={detail.session.step2_result}
                  existingSteps={detail.steps.filter((s) => s.step_no === 2)}
                  onResultUpdate={refresh}
                />
              </div>
            )}
            {activeTab === 'step3' && (
              <div
                role="tabpanel"
                id="tabpanel-step3"
                aria-labelledby="tab-step3"
              >
                <StepCcTestTab
                  sessionId={detail.session.id}
                  baseUrl={detail.session.base_url}
                  apiKeyMasked={detail.session.api_key_masked}
                  model={detail.session.model}
                  initialResult={detail.session.step3_result}
                  initialNote={detail.session.step3_note}
                  onResultUpdate={refresh}
                />
              </div>
            )}
          </SimpleTabs>

          {/* 综合结论（位于 Tabs 下方，三步完成后可用）*/}
          <FinalForm session={detail.session} onFinalized={handleFinalized} />
        </>
      )}
    </div>
  );
}
