// ops-site/web/src/features/modeltest/components/__tests__/QuestionEditor.test.tsx
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, fireEvent } from '@testing-library/react';
import { QuestionEditor } from '../QuestionEditor';
import * as modeltestApiModule from '../../api';
import * as notifyModule from '@/lib/notify';
import type { QuestionBankResponse } from '../../types';

vi.mock('../../api', () => ({
  modeltestApi: {
    getQuestions: vi.fn(),
    updateQuestions: vi.fn(),
  },
}));

vi.mock('@/lib/confirm', () => ({
  confirm: vi.fn().mockResolvedValue(true),
}));

vi.mock('@/lib/notify', () => ({
  notify: {
    success: vi.fn(),
    error: vi.fn(),
    warning: vi.fn(),
    info: vi.fn(),
  },
}));

const { modeltestApi } = modeltestApiModule;
const { notify } = notifyModule;

// axios 响应壳：测试只关心 data，其余字段补默认值避免 any 断言
const axiosOk = <T,>(data: T) => ({ data, status: 200, statusText: 'OK', headers: {}, config: {} }) as unknown as Awaited<ReturnType<typeof modeltestApi.getQuestions>>;

const defaultBank: QuestionBankResponse = {
  step1_identity: [{ id: 'q1', prompt: '你是谁？' }],
  step2_intelligence: [{ id: 'q2', category: 'math', prompt: '1+1=?' }],
  step3_output_control: [{ id: 'q3', prompt: '请用中文回答' }],
};

describe('QuestionEditor', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('shows 加载中 before data arrives', () => {
    vi.mocked(modeltestApi.getQuestions).mockReturnValue(new Promise(() => {}));
    render(<QuestionEditor />);
    expect(screen.getByText('加载中…')).toBeInTheDocument();
  });

  it('renders all three groups after load', async () => {
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue(axiosOk(defaultBank));
    render(<QuestionEditor />);
    await waitFor(() => expect(screen.getByText('Step 1: 身份认知')).toBeInTheDocument());
    expect(screen.getByText('Step 2: 智力测试')).toBeInTheDocument();
    expect(screen.getByText('Step 3: 输出控制')).toBeInTheDocument();
    expect(screen.getByDisplayValue('你是谁？')).toBeInTheDocument();
    expect(screen.getByDisplayValue('1+1=?')).toBeInTheDocument();
    expect(screen.getByDisplayValue('请用中文回答')).toBeInTheDocument();
  });

  it('save button is disabled when no changes', async () => {
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue(axiosOk(defaultBank));
    render(<QuestionEditor />);
    await waitFor(() => screen.getByText('Step 1: 身份认知'));
    expect(screen.getByRole('button', { name: '保存修改' })).toBeDisabled();
  });

  it('save button enables after editing a prompt', async () => {
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue(axiosOk(defaultBank));
    render(<QuestionEditor />);
    await waitFor(() => screen.getByText('Step 1: 身份认知'));
    fireEvent.change(screen.getByDisplayValue('你是谁？'), { target: { value: '你是哪位？' } });
    expect(screen.getByRole('button', { name: '保存修改' })).not.toBeDisabled();
  });

  it('calls updateQuestions and shows success on save', async () => {
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue(axiosOk(defaultBank));
    vi.mocked(modeltestApi.updateQuestions).mockResolvedValue(axiosOk(undefined));
    render(<QuestionEditor />);
    await waitFor(() => screen.getByText('Step 1: 身份认知'));
    fireEvent.change(screen.getByDisplayValue('你是谁？'), { target: { value: '请自我介绍' } });
    fireEvent.click(screen.getByRole('button', { name: '保存修改' }));
    await waitFor(() => expect(modeltestApi.updateQuestions).toHaveBeenCalledOnce());
    expect(vi.mocked(notify.success)).toHaveBeenCalledWith('题库已保存');
  });

  it('validate rejects empty id before save', async () => {
    const bankWithId: QuestionBankResponse = {
      step1_identity: [{ id: 'x', prompt: '初始' }],
      step2_intelligence: [],
      step3_output_control: [],
    };
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue(axiosOk(bankWithId));
    render(<QuestionEditor />);
    await waitFor(() => screen.getByText('Step 1: 身份认知'));
    fireEvent.change(screen.getByDisplayValue('初始'), { target: { value: '已改' } });
    fireEvent.change(screen.getByPlaceholderText('id'), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: '保存修改' }));
    await waitFor(() =>
      expect(vi.mocked(notify.error)).toHaveBeenCalledWith(expect.stringContaining('step1')),
    );
    expect(modeltestApi.updateQuestions).not.toHaveBeenCalled();
  });

  it('adds a new question when clicking + 新增', async () => {
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue(axiosOk(defaultBank));
    render(<QuestionEditor />);
    await waitFor(() => screen.getByText('Step 1: 身份认知'));
    const addBtns = screen.getAllByRole('button', { name: '+ 新增' });
    const beforeCount = screen.getAllByPlaceholderText('id').length;
    fireEvent.click(addBtns[0]);
    expect(screen.getAllByPlaceholderText('id').length).toBe(beforeCount + 1);
  });

  it('deletes a question when clicking 删除', async () => {
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue(axiosOk(defaultBank));
    render(<QuestionEditor />);
    await waitFor(() => screen.getByText('Step 1: 身份认知'));
    expect(screen.getByDisplayValue('你是谁？')).toBeInTheDocument();
    const deleteBtns = screen.getAllByRole('button', { name: '删除' });
    fireEvent.click(deleteBtns[0]);
    expect(screen.queryByDisplayValue('你是谁？')).not.toBeInTheDocument();
  });

  it('preserves remaining order and content when deleting a middle row in step1', async () => {
    const bank: QuestionBankResponse = {
      step1_identity: [
        { id: 'a', prompt: '问题A' },
        { id: 'b', prompt: '问题B' },
        { id: 'c', prompt: '问题C' },
      ],
      step2_intelligence: [],
      step3_output_control: [],
    };
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue(axiosOk(bank));
    vi.mocked(modeltestApi.updateQuestions).mockResolvedValue(axiosOk(undefined));

    render(<QuestionEditor />);
    await waitFor(() => screen.getByDisplayValue('问题A'));

    // Sanity check: edit row B's prompt, then delete row B.
    // With key={idx}, deleting B would cause C's input to inherit B's
    // local state. With stable _key, A and C are untouched.
    fireEvent.change(screen.getByDisplayValue('问题B'), { target: { value: '问题B-edited' } });

    // Now delete the middle row (the one currently displaying 问题B-edited)
    const deleteBtns = screen.getAllByRole('button', { name: '删除' });
    fireEvent.click(deleteBtns[1]);

    // Remaining rows must be A and C, in that order, with original prompts
    const idInputs = screen.getAllByPlaceholderText('id') as HTMLInputElement[];
    expect(idInputs).toHaveLength(2);
    expect(idInputs[0].value).toBe('a');
    expect(idInputs[1].value).toBe('c');
    expect(screen.getByDisplayValue('问题A')).toBeInTheDocument();
    expect(screen.getByDisplayValue('问题C')).toBeInTheDocument();
    expect(screen.queryByDisplayValue('问题B-edited')).not.toBeInTheDocument();
  });

  it('save payload after adding a step2 question contains a defined category', async () => {
    // Use a bank where step3 is empty so the last textarea after adding a
    // step2 row deterministically belongs to that new step2 row.
    const bank: QuestionBankResponse = {
      step1_identity: [{ id: 'q1', prompt: '你是谁？' }],
      step2_intelligence: [{ id: 'q2', category: 'math', prompt: '1+1=?' }],
      step3_output_control: [],
    };
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue(axiosOk(bank));
    vi.mocked(modeltestApi.updateQuestions).mockResolvedValue(axiosOk(undefined));

    render(<QuestionEditor />);
    await waitFor(() => screen.getByText('Step 2: 智力测试'));

    // step1 / step2 / step3 each have a + 新增 button in render order.
    const addBtns = screen.getAllByRole('button', { name: '+ 新增' });
    fireEvent.click(addBtns[1]); // step2 add

    // Newly added row is the last in step2; with step3 empty it is also the
    // last id input and last textarea in the document.
    const idInputs = screen.getAllByPlaceholderText('id') as HTMLInputElement[];
    fireEvent.change(idInputs[idInputs.length - 1], { target: { value: 'new-q' } });

    const textareas = screen.getAllByRole('textbox').filter(
      (el) => el.tagName === 'TEXTAREA',
    ) as HTMLTextAreaElement[];
    fireEvent.change(textareas[textareas.length - 1], { target: { value: 'new prompt' } });

    fireEvent.click(screen.getByRole('button', { name: '保存修改' }));

    await waitFor(() => expect(modeltestApi.updateQuestions).toHaveBeenCalledOnce());

    const payload = vi.mocked(modeltestApi.updateQuestions).mock.calls[0][0];
    // every step2 item must have a defined, valid category
    expect(payload.step2_intelligence.length).toBe(2);
    for (const q of payload.step2_intelligence) {
      expect(q.category).toBeDefined();
      expect(['math', 'logic', 'code', 'chinese', 'general']).toContain(q.category);
    }
    // _key must NOT leak into the payload
    for (const q of payload.step2_intelligence) {
      expect(q).not.toHaveProperty('_key');
    }
    for (const q of payload.step1_identity) {
      expect(q).not.toHaveProperty('_key');
    }
  });
});
