import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { StepLLMTab } from '../StepLLMTab';
import type { QuestionItem, StepRow } from '../../types';

// ---------- Mock API ----------

vi.mock('../../api', () => ({
  modeltestApi: {
    runLLM: vi.fn(),
    updateJudgement: vi.fn(),
    updateStepResult: vi.fn(),
  },
}));

// Also mock notify so we can verify error/success calls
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

// ---------- Fixtures ----------

const QUESTIONS: QuestionItem[] = [
  { id: 'q1', prompt: '1+1等于几？', category: 'math' },
  { id: 'q2', prompt: '鸡兔同笼问题', category: 'logic' },
];

const SESSION_ID = 42;

function makeExistingStep(overrides: Partial<StepRow> = {}): StepRow {
  return {
    id: 100,
    session_id: SESSION_ID,
    step_no: 1,
    seq: 1,
    question_id: 'q1',
    prompt: '1+1等于几？',
    response: '2',
    status_code: 200,
    latency_ms: 150,
    judgement: 'pass',
    judge_note: '',
    created_at: '2026-06-01T00:00:00Z',
    ...overrides,
  };
}

// ---------- Tests ----------

describe('StepLLMTab', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  // ---- Render ----

  it('renders question list with prompts', () => {
    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={1}
        questions={QUESTIONS}
        allowCustom={false}
      />,
    );
    expect(screen.getByText('1+1等于几？')).toBeInTheDocument();
    expect(screen.getByText('鸡兔同笼问题')).toBeInTheDocument();
  });

  it('renders step header with correct step label', () => {
    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={2}
        questions={QUESTIONS}
        allowCustom={false}
      />,
    );
    expect(screen.getByText(/Step 2 智力测验/)).toBeInTheDocument();
  });

  it('pre-fills response from existingSteps', () => {
    const existing = makeExistingStep({ response: '已有响应内容', status_code: 200 });
    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={1}
        questions={QUESTIONS}
        allowCustom={false}
        existingSteps={[existing]}
      />,
    );
    expect(screen.getByText('已有响应内容')).toBeInTheDocument();
  });

  it('shows "添加自定义 Prompt" button when allowCustom=true', () => {
    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={1}
        questions={QUESTIONS}
        allowCustom={true}
      />,
    );
    expect(screen.getByText(/添加自定义 Prompt/)).toBeInTheDocument();
  });

  it('hides "添加自定义 Prompt" button when allowCustom=false', () => {
    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={2}
        questions={QUESTIONS}
        allowCustom={false}
      />,
    );
    expect(screen.queryByText(/添加自定义 Prompt/)).not.toBeInTheDocument();
  });

  // ---- Run LLM ----

  it('calls modeltestApi.runLLM with correct payload on send', async () => {
    const user = userEvent.setup();
    vi.mocked(modeltestApi.runLLM).mockResolvedValue({
      data: {
        step_id: 10,
        status_code: 200,
        latency_ms: 120,
        response: '回答内容',
        error_message: undefined,
      },
    } as never);

    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={1}
        questions={QUESTIONS}
        allowCustom={false}
      />,
    );

    const sendButtons = screen.getAllByRole('button', { name: /发送/ });
    await user.click(sendButtons[0]);

    await waitFor(() => {
      expect(modeltestApi.runLLM).toHaveBeenCalledWith(SESSION_ID, {
        step_no: 1,
        seq: 1,
        question_id: 'q1',
        prompt: '1+1等于几？',
      });
    });
  });

  it('shows response text after successful runLLM', async () => {
    const user = userEvent.setup();
    vi.mocked(modeltestApi.runLLM).mockResolvedValue({
      data: {
        step_id: 10,
        status_code: 200,
        latency_ms: 120,
        response: '正确答案是2',
        error_message: undefined,
      },
    } as never);

    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={1}
        questions={QUESTIONS}
        allowCustom={false}
      />,
    );

    await user.click(screen.getAllByRole('button', { name: /发送/ })[0]);

    await waitFor(() => {
      expect(screen.getByText('正确答案是2')).toBeInTheDocument();
    });
  });

  it('shows error response in red box on API error', async () => {
    const user = userEvent.setup();
    vi.mocked(modeltestApi.runLLM).mockResolvedValue({
      data: {
        step_id: 11,
        status_code: 500,
        latency_ms: 50,
        response: undefined,
        error_message: '上游服务不可用',
      },
    } as never);

    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={1}
        questions={QUESTIONS}
        allowCustom={false}
      />,
    );

    await user.click(screen.getAllByRole('button', { name: /发送/ })[0]);

    await waitFor(() => {
      expect(screen.getByText(/错误: 上游服务不可用/)).toBeInTheDocument();
    });
  });

  it('calls notify.error on 429 with waiting message', async () => {
    const user = userEvent.setup();
    const err = Object.assign(new Error('Too Many Requests'), {
      response: { status: 429 },
    });
    vi.mocked(modeltestApi.runLLM).mockRejectedValue(err);

    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={1}
        questions={QUESTIONS}
        allowCustom={false}
      />,
    );

    await user.click(screen.getAllByRole('button', { name: /发送/ })[0]);

    await waitFor(() => {
      expect(notify.error).toHaveBeenCalledWith('并发限制 (429)，请稍候再试');
    });
  });

  // ---- Judgement ----

  it('calls modeltestApi.updateJudgement with correct payload', async () => {
    const user = userEvent.setup();

    // Trigger runLLM first so judgement controls become visible
    vi.mocked(modeltestApi.runLLM).mockResolvedValue({
      data: { step_id: 99, status_code: 200, latency_ms: 80, response: '答案', error_message: undefined },
    } as never);
    vi.mocked(modeltestApi.updateJudgement).mockResolvedValue({ data: {} } as never);

    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={1}
        questions={[QUESTIONS[0]]}
        allowCustom={false}
      />,
    );

    // Send to reveal judgement controls
    await user.click(screen.getByRole('button', { name: /发送第 1 条/ }));
    await waitFor(() => screen.getByText('答案'));

    // Select 'fail' in the judgement radio group (name="judgement-0") and save
    // Use getAllByRole and filter by name attribute to avoid matching step-result radios
    const failRadios = screen.getAllByRole('radio', { name: /失败/ });
    // First radio is in the question row judgement group (rendered before step-result footer)
    await user.click(failRadios[0]);
    await user.click(screen.getByRole('button', { name: /保存第 1 条判定/ }));

    await waitFor(() => {
      expect(modeltestApi.updateJudgement).toHaveBeenCalledWith(99, {
        judgement: 'fail',
        judge_note: undefined,
      });
    });
  });

  it('calls notify.success after judgement saved', async () => {
    const user = userEvent.setup();

    vi.mocked(modeltestApi.runLLM).mockResolvedValue({
      data: { step_id: 99, status_code: 200, latency_ms: 80, response: '回答', error_message: undefined },
    } as never);
    vi.mocked(modeltestApi.updateJudgement).mockResolvedValue({ data: {} } as never);

    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={1}
        questions={[QUESTIONS[0]]}
        allowCustom={false}
      />,
    );

    await user.click(screen.getByRole('button', { name: /发送第 1 条/ }));
    await waitFor(() => screen.getByText('回答'));

    await user.click(screen.getByRole('button', { name: /保存第 1 条判定/ }));

    await waitFor(() => {
      expect(notify.success).toHaveBeenCalledWith('判定已保存');
    });
  });

  // ---- Step result ----

  it('calls modeltestApi.updateStepResult on save step result', async () => {
    const user = userEvent.setup();
    vi.mocked(modeltestApi.updateStepResult).mockResolvedValue({ data: {} } as never);

    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={1}
        questions={QUESTIONS}
        allowCustom={false}
      />,
    );

    // Default is 'pass', click save
    await user.click(screen.getByRole('button', { name: /保存本步/ }));

    await waitFor(() => {
      expect(modeltestApi.updateStepResult).toHaveBeenCalledWith(SESSION_ID, {
        step_no: 1,
        result: 'pass',
      });
    });
  });

  it('calls onResultUpdate callback after saving step result', async () => {
    const user = userEvent.setup();
    const onSaved = vi.fn();
    vi.mocked(modeltestApi.updateStepResult).mockResolvedValue({ data: {} } as never);

    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={1}
        questions={QUESTIONS}
        allowCustom={false}
        onResultUpdate={onSaved}
      />,
    );

    await user.click(screen.getByRole('button', { name: /保存本步/ }));

    await waitFor(() => {
      expect(onSaved).toHaveBeenCalledTimes(1);
    });
  });

  it('shows error via notify.error when updateStepResult fails', async () => {
    const user = userEvent.setup();
    vi.mocked(modeltestApi.updateStepResult).mockRejectedValue(
      new Error('保存失败'),
    );

    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={1}
        questions={QUESTIONS}
        allowCustom={false}
      />,
    );

    await user.click(screen.getByRole('button', { name: /保存本步/ }));

    await waitFor(() => {
      expect(notify.error).toHaveBeenCalledWith('保存失败');
    });
  });

  // ---- Custom row ----

  it('adds a textarea row when "添加自定义 Prompt" is clicked', async () => {
    const user = userEvent.setup();

    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={1}
        questions={QUESTIONS}
        allowCustom={true}
      />,
    );

    await user.click(screen.getByText(/添加自定义 Prompt/));

    expect(screen.getByPlaceholderText(/输入自定义 prompt/)).toBeInTheDocument();
  });

  it('send button disabled on empty custom row', async () => {
    const user = userEvent.setup();

    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={1}
        questions={[]}
        allowCustom={true}
      />,
    );

    await user.click(screen.getByText(/添加自定义 Prompt/));

    const sendBtn = screen.getByRole('button', { name: /发送/ });
    expect(sendBtn).toBeDisabled();
  });

  // ---- Initial result ----

  it('initializes step result radio from initialResult prop', () => {
    render(
      <StepLLMTab
        sessionId={SESSION_ID}
        stepNo={1}
        questions={QUESTIONS}
        allowCustom={false}
        initialResult="fail"
      />,
    );

    const failRadio = screen.getByRole('radio', { name: /失败/ });
    expect(failRadio).toBeChecked();
  });
});
