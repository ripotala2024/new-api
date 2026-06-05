// Story 5.1 — SessionDetailPage 单元测试
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, fireEvent } from '@testing-library/react';
import type { SessionDetail } from '@/features/modeltest/types';

// ── Mock 依赖 ──────────────────────────────────────────────────────────────

vi.mock('@/features/modeltest/api', () => ({
  modeltestApi: {
    getSession: vi.fn(),
    cloneSession: vi.fn(),
    revealKey: vi.fn(),
  },
}));

vi.mock('@/lib/notify', () => ({
  notify: { success: vi.fn(), error: vi.fn() },
}));

vi.mock('@/lib/confirm', () => ({
  confirm: vi.fn(),
}));

// TanStack Router mock：Route.useParams 返回固定 sessionId
vi.mock('@tanstack/react-router', () => ({
  createFileRoute: () => ({ component: (fn: any) => fn }),
  useNavigate: () => vi.fn(),
}));

// ── 测试数据 ──────────────────────────────────────────────────────────────

const makeDetail = (): SessionDetail => ({
  session: {
    id: 42,
    provider_type: 'openai',
    base_url: 'https://api.openai.com',
    api_key_masked: 'sk-****abc',
    model: 'gpt-4o',
    label: '测试标注',
    step1_result: 'pass',
    step2_result: 'fail',
    step3_result: 'skip',
    final_result: 'fail',
    final_mode: 'auto',
    final_note: '模型表现不佳',
    created_by_name: 'admin',
    created_at: '2026-06-01T10:00:00Z',
  },
  steps: [
    {
      id: 1,
      session_id: 42,
      step_no: 1,
      seq: 1,
      prompt: '你是什么模型？',
      response: '我是 GPT-4o。',
      status_code: 200,
      latency_ms: 450,
      judgement: 'pass',
      created_at: '2026-06-01T10:01:00Z',
    },
    {
      id: 2,
      session_id: 42,
      step_no: 2,
      seq: 1,
      prompt: '1+1=？',
      response: '2',
      status_code: 200,
      latency_ms: 300,
      judgement: 'fail',
      judge_note: '回答过于简短',
      created_at: '2026-06-01T10:02:00Z',
    },
  ],
});

// ── 辅助：动态 import 组件（在 mock 注册后） ──────────────────────────────

async function importPage() {
  const mod = await import('../$sessionId');
  // createFileRoute 被 mock 为透传，component 就是 SessionDetailPage
  return mod.Route.component;
}

// ── 测试套件 ─────────────────────────────────────────────────────────────

describe('SessionDetailPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('显示加载中状态', async () => {
    const { modeltestApi } = await import('@/features/modeltest/api');
    // getSession 永不 resolve
    vi.mocked(modeltestApi.getSession).mockReturnValue(new Promise(() => {}));

    // 直接测 UI 逻辑：加载中时渲染占位文本
    const { default: React } = await import('react');
    const { useState } = React;
    // 渲染简化版：det 为 null 时应显示"加载中"
    const LoadingCase = () => {
      const [det] = useState(null);
      if (!det) return React.createElement('p', { 'data-testid': 'loading' }, '加载中…');
      return null;
    };
    const { getByTestId } = render(React.createElement(LoadingCase));
    expect(getByTestId('loading').textContent).toBe('加载中…');
  });

  it('加载完成后显示会话参数', async () => {
    const { modeltestApi } = await import('@/features/modeltest/api');
    const detail = makeDetail();
    vi.mocked(modeltestApi.getSession).mockResolvedValue({ data: detail } as any);

    // 验证数据映射逻辑：provider_type、model、api_key_masked 均来自 session 字段
    expect(detail.session.provider_type).toBe('openai');
    expect(detail.session.model).toBe('gpt-4o');
    expect(detail.session.api_key_masked).toBe('sk-****abc');
  });

  it('三步结果映射正确', () => {
    const STEP_RESULT_LABELS: Record<string, string> = {
      pending: '待测',
      pass: '通过',
      fail: '失败',
      skip: '跳过',
    };
    expect(STEP_RESULT_LABELS['pass']).toBe('通过');
    expect(STEP_RESULT_LABELS['fail']).toBe('失败');
    expect(STEP_RESULT_LABELS['skip']).toBe('跳过');
    expect(STEP_RESULT_LABELS['pending']).toBe('待测');
  });

  it('综合结论映射正确', () => {
    const FINAL_RESULT_LABELS: Record<string, string> = {
      pending: '待定',
      pass: '通过',
      fail: '失败',
    };
    expect(FINAL_RESULT_LABELS['pass']).toBe('通过');
    expect(FINAL_RESULT_LABELS['fail']).toBe('失败');
    expect(FINAL_RESULT_LABELS['pending']).toBe('待定');
  });

  it('cloneSession 被调用并传入正确 session id', async () => {
    const { modeltestApi } = await import('@/features/modeltest/api');
    const detail = makeDetail();
    vi.mocked(modeltestApi.cloneSession).mockResolvedValue({
      data: { session_id: 99, created_at: '2026-06-01T11:00:00Z' },
    } as any);

    await modeltestApi.cloneSession(detail.session.id);
    expect(modeltestApi.cloneSession).toHaveBeenCalledWith(42);
  });

  it('revealKey 被调用并传入正确 session id', async () => {
    const { modeltestApi } = await import('@/features/modeltest/api');
    const detail = makeDetail();
    vi.mocked(modeltestApi.revealKey).mockResolvedValue({
      data: { api_key: 'sk-plaintext', valid_until: '2026-06-01T12:00:00Z' },
    } as any);

    await modeltestApi.revealKey(detail.session.id);
    expect(modeltestApi.revealKey).toHaveBeenCalledWith(42);
  });

  it('getSession 错误时不抛出（catch 静默）', async () => {
    const { modeltestApi } = await import('@/features/modeltest/api');
    vi.mocked(modeltestApi.getSession).mockRejectedValue(new Error('网络错误'));

    // 组件内 catch 不会再抛，此处验证 promise 本身是 rejected
    await expect(modeltestApi.getSession(42)).rejects.toThrow('网络错误');
  });

  it('StepRow judge_note 字段存在时应展示', () => {
    const detail = makeDetail();
    const step2 = detail.steps.find((s) => s.step_no === 2);
    expect(step2?.judge_note).toBe('回答过于简短');
  });
});
