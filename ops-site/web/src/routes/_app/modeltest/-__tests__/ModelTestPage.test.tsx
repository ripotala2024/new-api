import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, it, expect, vi, beforeEach } from 'vitest';

// ---------- Mock 路由（useNavigate + createFileRoute）----------

const mockNav = vi.fn();

vi.mock('@tanstack/react-router', () => ({
  // createFileRoute 必须 mock，否则路由模块初始化失败
  createFileRoute: () => (opts: { component: unknown }) => opts,
  useNavigate: () => mockNav,
}));

// ---------- Mock API ----------

vi.mock('@/features/modeltest/api', () => ({
  modeltestApi: {
    getQuestions: vi.fn(),
    createSession: vi.fn(),
    getSession: vi.fn(),
  },
}));

// ---------- Mock notify ----------

vi.mock('@/lib/notify', () => ({
  notify: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
}));

// ---------- Mock 子组件（隔离测试，避免子组件自身 API 调用）----------

vi.mock('@/features/modeltest/components/ParamForm', () => ({
  ParamForm: ({
    onSubmit,
    loading,
  }: {
    onSubmit: (p: unknown) => void;
    loading: boolean;
  }) => (
    <div>
      <div data-testid="param-form">ParamForm</div>
      {loading && <span data-testid="param-loading">creating</span>}
      <button
        type="button"
        data-testid="param-submit"
        onClick={() =>
          onSubmit({
            provider_type: 'openai-compatible',
            base_url: 'https://api.test/v1',
            api_key: 'sk-test',
            model: 'gpt-4',
            label: '',
          })
        }
      >
        创建测试会话
      </button>
    </div>
  ),
}));

vi.mock('@/features/modeltest/components/StepLLMTab', () => ({
  StepLLMTab: ({ stepNo }: { stepNo: number }) => (
    <div data-testid={`step-llm-tab-${stepNo}`}>StepLLMTab step{stepNo}</div>
  ),
}));

vi.mock('@/features/modeltest/components/StepCcTestTab', () => ({
  StepCcTestTab: () => <div data-testid="step-cc-tab">StepCcTestTab</div>,
}));

vi.mock('@/features/modeltest/components/FinalForm', () => ({
  FinalForm: ({ onFinalized }: { onFinalized?: (r: string) => void }) => (
    <div>
      <div data-testid="final-form">FinalForm</div>
      <button
        type="button"
        data-testid="finalize-btn"
        onClick={() => onFinalized?.('pass')}
      >
        完成
      </button>
    </div>
  ),
}));

// ---------- 延迟 import（必须在 vi.mock 之后）----------

import { modeltestApi } from '@/features/modeltest/api';
import { ModelTestPage } from '@/routes/_app/modeltest/index';

// ---------- Fixtures ----------

const mockBank = {
  step1_identity: [{ id: 's1q1', prompt: '你是谁？' }],
  step2_intelligence: [{ id: 's2q1', category: 'math', prompt: '1+1?' }],
  step3_output_control: [],
};

const mockSession = {
  id: 42,
  provider_type: 'openai-compatible' as const,
  base_url: 'https://api.test/v1',
  api_key_masked: 'sk-te***',
  model: 'gpt-4',
  label: '测试渠道',
  step1_result: 'pending' as const,
  step2_result: 'pending' as const,
  step3_result: 'pending' as const,
  final_result: 'pending' as const,
  created_by_name: 'tester',
};

const mockDetail = { session: mockSession, steps: [] };

type MockedApi = {
  getQuestions: ReturnType<typeof vi.fn>;
  createSession: ReturnType<typeof vi.fn>;
  getSession: ReturnType<typeof vi.fn>;
};

// ---------- 测试 ----------

describe('ModelTestPage', () => {
  const api = modeltestApi as unknown as MockedApi;

  beforeEach(() => {
    vi.clearAllMocks();
    // 默认：题库加载成功
    api.getQuestions.mockResolvedValue({ data: mockBank });
  });

  it('初始渲染显示 ParamForm', () => {
    render(<ModelTestPage />);
    expect(screen.getByTestId('param-form')).toBeInTheDocument();
    // Tab 视图尚未出现
    expect(screen.queryByRole('tablist')).not.toBeInTheDocument();
  });

  it('创建会话成功后切换到 Tab 视图，显示 step1', async () => {
    api.createSession.mockResolvedValue({ data: { session_id: 42 } });
    api.getSession.mockResolvedValue({ data: mockDetail });

    render(<ModelTestPage />);

    // 点击 ParamForm 的提交按钮
    await userEvent.click(screen.getByTestId('param-submit'));

    // 等待 Tab 视图出现
    await waitFor(() => {
      expect(screen.getByRole('tablist')).toBeInTheDocument();
    });

    // 默认激活 Tab1（身份认知）
    expect(screen.getByTestId('step-llm-tab-1')).toBeInTheDocument();
    // FinalForm 也存在（在 Tabs 下方）
    expect(screen.getByTestId('final-form')).toBeInTheDocument();
  });

  it('Tab 切换：点击「智能测试」显示 StepLLMTab step2', async () => {
    api.createSession.mockResolvedValue({ data: { session_id: 42 } });
    api.getSession.mockResolvedValue({ data: mockDetail });

    render(<ModelTestPage />);
    await userEvent.click(screen.getByTestId('param-submit'));

    await waitFor(() => expect(screen.getByRole('tablist')).toBeInTheDocument());

    // 点击 Tab2
    await userEvent.click(screen.getByRole('tab', { name: '智能测试' }));
    expect(screen.getByTestId('step-llm-tab-2')).toBeInTheDocument();
    expect(screen.queryByTestId('step-llm-tab-1')).not.toBeInTheDocument();
  });

  it('Tab 切换：点击「输出控制」显示 StepCcTestTab', async () => {
    api.createSession.mockResolvedValue({ data: { session_id: 42 } });
    api.getSession.mockResolvedValue({ data: mockDetail });

    render(<ModelTestPage />);
    await userEvent.click(screen.getByTestId('param-submit'));

    await waitFor(() => expect(screen.getByRole('tablist')).toBeInTheDocument());

    await userEvent.click(screen.getByRole('tab', { name: '输出控制' }));
    expect(screen.getByTestId('step-cc-tab')).toBeInTheDocument();
  });

  it('创建失败时显示 notify.error，ParamForm 保持可见', async () => {
    const { notify } = await import('@/lib/notify');
    api.createSession.mockRejectedValue(new Error('网络错误'));

    render(<ModelTestPage />);
    await userEvent.click(screen.getByTestId('param-submit'));

    await waitFor(() => {
      expect((notify as { error: ReturnType<typeof vi.fn> }).error).toHaveBeenCalled();
    });

    // 仍在 ParamForm 状态
    expect(screen.getByTestId('param-form')).toBeInTheDocument();
  });

  it('FinalForm onFinalized 后跳转到 /modeltest/history', async () => {
    api.createSession.mockResolvedValue({ data: { session_id: 42 } });
    api.getSession.mockResolvedValue({ data: mockDetail });

    render(<ModelTestPage />);
    await userEvent.click(screen.getByTestId('param-submit'));

    await waitFor(() => expect(screen.getByRole('tablist')).toBeInTheDocument());

    await userEvent.click(screen.getByTestId('finalize-btn'));

    expect(mockNav).toHaveBeenCalledWith({ to: '/modeltest/history' });
  });
});
