import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest';
import { StepCcTestTab } from '../StepCcTestTab';

// ---------- Mock API ----------

vi.mock('../../api', () => ({
  modeltestApi: {
    revealKey: vi.fn(),
    updateStepResult: vi.fn(),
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

// ---------- Fixtures ----------

const SESSION_ID = 7;
const BASE_URL = 'https://api.example.com/v1';
const API_KEY_MASKED = 'sk-****abcd';
const MODEL = 'claude-3-5-sonnet';

function renderTab(overrides: Partial<Parameters<typeof StepCcTestTab>[0]> = {}) {
  return render(
    <StepCcTestTab
      sessionId={SESSION_ID}
      baseUrl={BASE_URL}
      apiKeyMasked={API_KEY_MASKED}
      model={MODEL}
      {...overrides}
    />,
  );
}

// ---------- Clipboard mock ----------

const clipboardWriteText = vi.fn().mockResolvedValue(undefined);

// ---------- Tests ----------

describe('StepCcTestTab', () => {
  beforeAll(() => {
    Object.defineProperty(globalThis.navigator, 'clipboard', {
      configurable: true,
      value: { writeText: clipboardWriteText },
    });
  });

  beforeEach(() => {
    vi.clearAllMocks();
    clipboardWriteText.mockResolvedValue(undefined);
  });

  // ---- Render ----

  it('renders param rows with base url, api key, model', () => {
    renderTab();
    expect(screen.getByText(BASE_URL)).toBeInTheDocument();
    expect(screen.getByText(API_KEY_MASKED)).toBeInTheDocument();
    expect(screen.getByText(MODEL)).toBeInTheDocument();
  });

  it('renders cctest.ai iframe with correct src', () => {
    renderTab();
    const iframe = document.querySelector('iframe');
    expect(iframe).not.toBeNull();
    expect(iframe?.getAttribute('src')).toBe('https://cctest.ai/zh');
    expect(iframe?.getAttribute('title')).toBe('cctest.ai');
  });

  it('renders step3 result form with pass/fail/skip radios', () => {
    renderTab();
    expect(screen.getByPlaceholderText(/至少 10 字/)).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: /通过/ })).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: /失败/ })).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: /跳过/ })).toBeInTheDocument();
  });

  it('initializes with pass selected by default when no initialResult', () => {
    renderTab();
    expect(screen.getByRole('radio', { name: /通过/ })).toBeChecked();
  });

  it('initializes with initialResult when provided', () => {
    renderTab({ initialResult: 'fail' });
    expect(screen.getByRole('radio', { name: /失败/ })).toBeChecked();
  });

  it('initializes with pending falling back to pass', () => {
    renderTab({ initialResult: 'pending' });
    expect(screen.getByRole('radio', { name: /通过/ })).toBeChecked();
  });

  it('initializes note with initialNote when provided', () => {
    renderTab({ initialNote: '已有备注内容' });
    expect(screen.getByRole('textbox')).toHaveValue('已有备注内容');
  });

  // ---- Copy base url ----

  it('copies base url on click', async () => {
    renderTab();
    fireEvent.click(screen.getByRole('button', { name: '复制 Base URL' }));
    await waitFor(() => {
      expect(clipboardWriteText).toHaveBeenCalledWith(BASE_URL);
      expect(notify.success).toHaveBeenCalledWith('Base URL 已复制');
    });
  });

  it('copies model on click', async () => {
    renderTab();
    fireEvent.click(screen.getByRole('button', { name: '复制 Model' }));
    await waitFor(() => {
      expect(clipboardWriteText).toHaveBeenCalledWith(MODEL);
      expect(notify.success).toHaveBeenCalledWith('Model 已复制');
    });
  });

  // ---- Copy API Key (reveal) ----

  it('calls revealKey and copies api_key when clicking API Key copy button', async () => {
    const user = userEvent.setup();
    vi.mocked(modeltestApi.revealKey).mockImplementation(async () => ({
      data: {
        api_key: 'sk-plaintext-key',
        valid_until: '2026-06-05T01:00:00Z',
      },
    }) as never);
    renderTab();
    fireEvent.click(screen.getByRole('button', { name: '复制 API Key' }));
    await waitFor(() => {
      expect(modeltestApi.revealKey).toHaveBeenCalledWith(SESSION_ID);
    });
    await waitFor(() => {
      expect(notify.success).toHaveBeenCalledWith('API Key 已复制（5 分钟内有效）');
    });
  });

  it('shows error when revealKey fails', async () => {
    const user = userEvent.setup();
    vi.mocked(modeltestApi.revealKey).mockRejectedValue(new Error('权限不足'));
    renderTab();
    fireEvent.click(screen.getByRole('button', { name: '复制 API Key' }));
    await waitFor(() => {
      expect(notify.error).toHaveBeenCalledWith('权限不足');
    });
  });

  // ---- Step 3 note validation ----

  it('rejects save when note is shorter than 10 chars', async () => {
    const user = userEvent.setup();
    vi.mocked(modeltestApi.updateStepResult).mockResolvedValue(undefined as never);
    renderTab();
    const textarea = screen.getByRole('textbox');
    await user.clear(textarea);
    await user.type(textarea, '太短了');
    await user.click(screen.getByRole('button', { name: '保存第3步结果' }));
    expect(notify.error).toHaveBeenCalledWith('备注至少需要 10 个字符');
    expect(modeltestApi.updateStepResult).not.toHaveBeenCalled();
  });

  it('submits step3 result when note is valid (>= 10 chars)', async () => {
    const user = userEvent.setup();
    const mockUpdate = vi.mocked(modeltestApi.updateStepResult).mockResolvedValue(undefined as never);
    const onResultUpdate = vi.fn();
    renderTab({ onResultUpdate });
    const textarea = screen.getByRole('textbox');
    await user.clear(textarea);
    await user.type(textarea, '深度测试 5 题全 pass，无异常');
    await user.click(screen.getByRole('button', { name: '保存第3步结果' }));
    await waitFor(() => {
      expect(mockUpdate).toHaveBeenCalledWith(SESSION_ID, {
        step_no: 3,
        result: 'pass',
        note: '深度测试 5 题全 pass，无异常',
      });
      expect(notify.success).toHaveBeenCalledWith('Step 3 已保存');
      expect(onResultUpdate).toHaveBeenCalled();
    });
  });

  it('shows error when updateStepResult fails', async () => {
    const user = userEvent.setup();
    vi.mocked(modeltestApi.updateStepResult).mockRejectedValue(new Error('服务器错误'));
    renderTab();
    const textarea = screen.getByRole('textbox');
    await user.clear(textarea);
    await user.type(textarea, '深度测试 5 题全 pass 无异常');
    await user.click(screen.getByRole('button', { name: '保存第3步结果' }));
    await waitFor(() => {
      expect(notify.error).toHaveBeenCalledWith('服务器错误');
    });
  });

  it('disables save button while saving', async () => {
    const user = userEvent.setup();
    let resolve!: () => void;
    vi.mocked(modeltestApi.updateStepResult).mockReturnValue(
      new Promise((r) => { resolve = r as () => void; }) as never,
    );
    renderTab();
    const textarea = screen.getByRole('textbox');
    await user.clear(textarea);
    await user.type(textarea, '深度测试 5 题全 pass');
    const saveBtn = screen.getByRole('button', { name: '保存第3步结果' });
    await user.click(saveBtn);
    await waitFor(() => {
      expect(screen.getByRole('button', { name: '保存第3步结果' })).toBeDisabled();
    });
    resolve();
  });

  // ---- Result radio selection ----

  it('allows changing result to fail', async () => {
    const user = userEvent.setup();
    renderTab();
    await user.click(screen.getByRole('radio', { name: /失败/ }));
    expect(screen.getByRole('radio', { name: /失败/ })).toBeChecked();
  });
});
