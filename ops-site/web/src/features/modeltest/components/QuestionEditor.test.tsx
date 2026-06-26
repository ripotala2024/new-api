// ops-site/web/src/features/modeltest/components/QuestionEditor.test.tsx
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, fireEvent } from '@testing-library/react';
import { QuestionEditor } from './QuestionEditor';
import * as modeltestApiModule from '../api';
import * as notifyModule from '@/lib/notify';
import * as confirmModule from '@/lib/confirm';
import type { QuestionBank } from '../types';

// mock modeltestApi
vi.mock('../api', () => ({
  modeltestApi: {
    getQuestions: vi.fn(),
    putQuestions: vi.fn(),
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

const defaultBank: QuestionBank = {
  step1_identity: [{ id: 'q1', prompt: '你是谁？' }],
  step2_intelligence: [{ id: 'q2', category: 'math', prompt: '1+1=?' }],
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

  it('renders both groups after load', async () => {
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue({ data: defaultBank } as any);

    render(<QuestionEditor />);

    await waitFor(() => expect(screen.getByText('Step 1: 身份认知')).toBeInTheDocument());
    expect(screen.getByText('Step 2: 智力测试')).toBeInTheDocument();
    expect(screen.getByDisplayValue('你是谁？')).toBeInTheDocument();
    expect(screen.getByDisplayValue('1+1=?')).toBeInTheDocument();
  });

  it('save button is disabled when no changes', async () => {
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue({ data: defaultBank } as any);

    render(<QuestionEditor />);
    await waitFor(() => screen.getByText('Step 1: 身份认知'));

    const saveBtn = screen.getByRole('button', { name: '保存修改' });
    expect(saveBtn).toBeDisabled();
  });

  it('save button enables after editing a prompt', async () => {
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue({ data: defaultBank } as any);

    render(<QuestionEditor />);
    await waitFor(() => screen.getByText('Step 1: 身份认知'));

    const textarea = screen.getByDisplayValue('你是谁？');
    fireEvent.change(textarea, { target: { value: '你是哪位？' } });

    const saveBtn = screen.getByRole('button', { name: '保存修改' });
    expect(saveBtn).not.toBeDisabled();
  });

  it('calls putQuestions and shows success on save', async () => {
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue({ data: defaultBank } as any);
    vi.mocked(modeltestApi.putQuestions).mockResolvedValue({} as any);

    render(<QuestionEditor />);
    await waitFor(() => screen.getByText('Step 1: 身份认知'));

    const textarea = screen.getByDisplayValue('你是谁？');
    fireEvent.change(textarea, { target: { value: '请自我介绍' } });

    fireEvent.click(screen.getByRole('button', { name: '保存修改' }));

    await waitFor(() => expect(modeltestApi.putQuestions).toHaveBeenCalledOnce());
    expect(vi.mocked(notify.success)).toHaveBeenCalledWith('题库已保存');
  });

  it('validate rejects empty id before save', async () => {
    const bankWithEmptyId: QuestionBank = {
      step1_identity: [{ id: 'x', prompt: '初始' }],
      step2_intelligence: [],
    };
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue({ data: bankWithEmptyId } as any);

    render(<QuestionEditor />);
    await waitFor(() => screen.getByText('Step 1: 身份认知'));

    // Edit prompt to make dirty, then clear id to trigger validation error
    const textarea = screen.getByDisplayValue('初始');
    fireEvent.change(textarea, { target: { value: '已改' } });

    const idInput = screen.getByPlaceholderText('id');
    fireEvent.change(idInput, { target: { value: '' } });

    fireEvent.click(screen.getByRole('button', { name: '保存修改' }));

    await waitFor(() =>
      expect(vi.mocked(notify.error)).toHaveBeenCalledWith(expect.stringContaining('step1')),
    );
    expect(modeltestApi.putQuestions).not.toHaveBeenCalled();
  });

  it('adds a new question when clicking + 新增', async () => {
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue({ data: defaultBank } as any);

    render(<QuestionEditor />);
    await waitFor(() => screen.getByText('Step 1: 身份认知'));

    const addBtns = screen.getAllByRole('button', { name: '+ 新增' });
    fireEvent.click(addBtns[0]); // step1 add

    const idInputs = screen.getAllByPlaceholderText('id');
    // should now have 2 id inputs for step1 (one original + one new)
    expect(idInputs.length).toBeGreaterThan(1);
  });

  it('deletes a question when clicking 删除', async () => {
    vi.mocked(modeltestApi.getQuestions).mockResolvedValue({ data: defaultBank } as any);

    render(<QuestionEditor />);
    await waitFor(() => screen.getByText('Step 1: 身份认知'));

    expect(screen.getByDisplayValue('你是谁？')).toBeInTheDocument();

    const deleteBtns = screen.getAllByRole('button', { name: '删除' });
    fireEvent.click(deleteBtns[0]); // delete step1 q1

    expect(screen.queryByDisplayValue('你是谁？')).not.toBeInTheDocument();
  });
});
