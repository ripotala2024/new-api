import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { FinalForm } from '../FinalForm';

// ---------- Mock API ----------

vi.mock('../../api', () => ({
  modeltestApi: {
    finalize: vi.fn(),
  },
}));

vi.mock('@/lib/notify', () => ({
  notify: {
    success: vi.fn(),
    error: vi.fn(),
    warning: vi.fn(),
    info: vi.fn(),
  },
}));

import { modeltestApi } from '../../api';
import { notify } from '@/lib/notify';
import type { SessionRow } from '../../types';

const SESSION_ID = 42;

function makeSession(overrides: Partial<SessionRow> = {}): SessionRow {
  return {
    id: SESSION_ID,
    provider_type: 'openai',
    base_url: 'https://api.openai.com/v1',
    api_key_masked: 'sk-****1234',
    model: 'gpt-4o',
    label: '测试会话',
    step1_result: 'pass',
    step2_result: 'pass',
    step3_result: 'pass',
    final_result: 'pending',
    final_mode: undefined,
    final_note: undefined,
    finalized_at: undefined,
    created_by_name: 'testuser',
    created_at: '2026-06-05T00:00:00Z',
    ...overrides,
  };
}

function renderForm(
  sessionOverrides: Partial<SessionRow> = {},
  onFinalized?: (r: string) => void,
) {
  const session = makeSession(sessionOverrides);
  return render(<FinalForm session={session} onFinalized={onFinalized as never} />);
}

describe('FinalForm', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('renders section title', () => {
    renderForm();
    expect(screen.getByText('综合结论')).toBeInTheDocument();
  });

  it('renders step result summary labels', () => {
    renderForm({ step1_result: 'pass', step2_result: 'fail', step3_result: 'skip' });
    expect(screen.getByText('Step 1:')).toBeInTheDocument();
    expect(screen.getByText('Step 2:')).toBeInTheDocument();
    expect(screen.getByText('Step 3:')).toBeInTheDocument();
  });

  it('renders auto/manual mode radios', () => {
    renderForm();
    expect(screen.getByRole('radio', { name: '自动汇总' })).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: '手动覆盖' })).toBeInTheDocument();
  });

  it('defaults to auto mode', () => {
    renderForm();
    expect(screen.getByRole('radio', { name: '自动汇总' })).toBeChecked();
    expect(screen.getByRole('radio', { name: '手动覆盖' })).not.toBeChecked();
  });

  it('renders note textarea', () => {
    renderForm();
    expect(screen.getByRole('textbox')).toBeInTheDocument();
  });

  it('renders 完成会话 button', () => {
    renderForm();
    expect(screen.getByRole('button', { name: '完成会话' })).toBeInTheDocument();
  });

  it('disables button when step1 is pending', () => {
    renderForm({ step1_result: 'pending' });
    expect(screen.getByRole('button', { name: '完成会话' })).toBeDisabled();
  });

  it('disables button when step2 is pending', () => {
    renderForm({ step2_result: 'pending' });
    expect(screen.getByRole('button', { name: '完成会话' })).toBeDisabled();
  });

  it('disables button when step3 is pending', () => {
    renderForm({ step3_result: 'pending' });
    expect(screen.getByRole('button', { name: '完成会话' })).toBeDisabled();
  });

  it('shows warning when not all steps are done', () => {
    renderForm({ step3_result: 'pending' });
    expect(screen.getByText(/请先完成所有步骤/)).toBeInTheDocument();
  });

  it('enables button when all steps are done', () => {
    renderForm({ step1_result: 'pass', step2_result: 'fail', step3_result: 'skip' });
    expect(screen.getByRole('button', { name: '完成会话' })).not.toBeDisabled();
  });

  it('hides manual result radios when mode is auto', () => {
    renderForm();
    expect(screen.queryByRole('radio', { name: '通过' })).not.toBeInTheDocument();
    expect(screen.queryByRole('radio', { name: '失败' })).not.toBeInTheDocument();
  });

  it('shows manual result radios when switching to manual mode', async () => {
    const user = userEvent.setup();
    renderForm();
    await user.click(screen.getByRole('radio', { name: '手动覆盖' }));
    expect(screen.getByRole('radio', { name: '通过' })).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: '失败' })).toBeInTheDocument();
  });

  it('defaults manual result to pass', async () => {
    const user = userEvent.setup();
    renderForm();
    await user.click(screen.getByRole('radio', { name: '手动覆盖' }));
    expect(screen.getByRole('radio', { name: '通过' })).toBeChecked();
  });

  it('initializes mode from session.final_mode', () => {
    renderForm({ final_mode: 'manual', final_result: 'fail' });
    expect(screen.getByRole('radio', { name: '手动覆盖' })).toBeChecked();
  });

  it('initializes note from session.final_note', () => {
    renderForm({ final_note: '已验证通过' });
    expect(screen.getByRole('textbox')).toHaveValue('已验证通过');
  });

  it('calls finalize with auto mode payload', async () => {
    const user = userEvent.setup();
    vi.mocked(modeltestApi.finalize).mockResolvedValue({
      data: makeSession({ final_result: 'pass' }),
    } as never);
    const onFinalized = vi.fn();
    renderForm({}, onFinalized);
    await user.click(screen.getByRole('button', { name: '完成会话' }));
    await waitFor(() => {
      expect(modeltestApi.finalize).toHaveBeenCalledWith(SESSION_ID, {
        final_mode: 'auto',
        final_result: undefined,
        final_note: undefined,
      });
    });
    await waitFor(() => {
      expect(notify.success).toHaveBeenCalledWith('已提交综合结论');
    });
    expect(onFinalized).toHaveBeenCalledWith('pass');
  });

  it('sends note when textarea has content', async () => {
    const user = userEvent.setup();
    vi.mocked(modeltestApi.finalize).mockResolvedValue({
      data: makeSession({ final_result: 'pass' }),
    } as never);
    renderForm();
    await user.type(screen.getByRole('textbox'), '测试备注内容');
    await user.click(screen.getByRole('button', { name: '完成会话' }));
    await waitFor(() => {
      expect(modeltestApi.finalize).toHaveBeenCalledWith(SESSION_ID, expect.objectContaining({
        final_note: '测试备注内容',
      }));
    });
  });

  it('calls finalize with manual mode and fail result', async () => {
    const user = userEvent.setup();
    vi.mocked(modeltestApi.finalize).mockResolvedValue({
      data: makeSession({ final_result: 'fail' }),
    } as never);
    const onFinalized = vi.fn();
    renderForm({}, onFinalized);
    await user.click(screen.getByRole('radio', { name: '手动覆盖' }));
    await user.click(screen.getByRole('radio', { name: '失败' }));
    await user.click(screen.getByRole('button', { name: '完成会话' }));
    await waitFor(() => {
      expect(modeltestApi.finalize).toHaveBeenCalledWith(SESSION_ID, {
        final_mode: 'manual',
        final_result: 'fail',
        final_note: undefined,
      });
    });
    expect(onFinalized).toHaveBeenCalledWith('fail');
  });

  it('shows error when finalize fails', async () => {
    const user = userEvent.setup();
    vi.mocked(modeltestApi.finalize).mockRejectedValue(new Error('服务器错误'));
    renderForm();
    await user.click(screen.getByRole('button', { name: '完成会话' }));
    await waitFor(() => {
      expect(notify.error).toHaveBeenCalledWith('服务器错误');
    });
  });

  it('disables button while submitting', async () => {
    const user = userEvent.setup();
    let resolveCall!: (v: unknown) => void;
    vi.mocked(modeltestApi.finalize).mockReturnValue(
      new Promise((r) => { resolveCall = r; }) as never,
    );
    renderForm();
    await user.click(screen.getByRole('button', { name: '完成会话' }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: '提交中…' })).toBeDisabled();
    });
    resolveCall({ data: makeSession({ final_result: 'pass' }) });
  });

  it('allows selecting skip in manual mode and submits with final_result=skip', async () => {
    const user = userEvent.setup();
    vi.mocked(modeltestApi.finalize).mockResolvedValue({
      data: makeSession({ final_result: 'skip' }),
    } as never);
    const onFinalized = vi.fn();
    renderForm({}, onFinalized);
    await user.click(screen.getByRole('radio', { name: '手动覆盖' }));
    await user.click(screen.getByRole('radio', { name: '跳过' }));
    expect(screen.getByRole('radio', { name: '跳过' })).toBeChecked();
    await user.click(screen.getByRole('button', { name: '完成会话' }));
    await waitFor(() => {
      expect(modeltestApi.finalize).toHaveBeenCalledWith(SESSION_ID, {
        final_mode: 'manual',
        final_result: 'skip',
        final_note: undefined,
      });
    });
    expect(onFinalized).toHaveBeenCalledWith('skip');
  });
});
