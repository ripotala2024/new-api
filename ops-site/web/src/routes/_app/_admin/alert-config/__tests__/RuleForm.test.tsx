import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';

// 路由层依赖 mock（RuleForm 自身不依赖 router，但模块顶层 createFileRoute 需要打桩）
vi.mock('@tanstack/react-router', () => ({
  createFileRoute: () => (opts: { component: unknown }) => opts,
  useNavigate: () => vi.fn(),
}));
vi.mock('@/lib/notify', () => ({
  notify: { success: vi.fn(), error: vi.fn() },
}));
vi.mock('@/lib/confirm', () => ({
  confirm: vi.fn(),
}));
vi.mock('@/features/alert/api', () => ({
  alertApi: { list: vi.fn(), create: vi.fn(), update: vi.fn(), delete: vi.fn() },
}));

import { RuleForm } from '../index';

describe('RuleForm', () => {
  const onSave = vi.fn();
  const onClose = vi.fn();

  beforeEach(() => {
    vi.clearAllMocks();
  });

  function fillBase() {
    fireEvent.change(screen.getByPlaceholderText(/error_trend/), { target: { value: 'balance' } });
    const nameInput = document.querySelector('input[name="name"]')!;
    fireEvent.change(nameInput, { target: { value: '余额告警' } });
  }

  it('params 非法 JSON 时拦截提交并提示', async () => {
    const { container } = render(<RuleForm rule={null} onSave={onSave} onClose={onClose} />);
    fillBase();
    const params = container.querySelector('textarea[name="params"]')!;
    fireEvent.change(params, { target: { value: '{bad json' } });
    fireEvent.click(screen.getByRole('button', { name: '保存' }));

    await waitFor(() => expect(screen.getByText('参数不是合法的 JSON')).toBeInTheDocument());
    expect(onSave).not.toHaveBeenCalled();
  });

  it('合法 JSON 提交成功', async () => {
    const { container } = render(<RuleForm rule={null} onSave={onSave} onClose={onClose} />);
    fillBase();
    const params = container.querySelector('textarea[name="params"]')!;
    fireEvent.change(params, { target: { value: '{"threshold": 0.3}' } });
    fireEvent.click(screen.getByRole('button', { name: '保存' }));

    await waitFor(() => expect(onSave).toHaveBeenCalled());
    expect(onSave.mock.calls[0][0]).toMatchObject({ name: '余额告警', kind: 'balance' });
  });

  it('kind 留空时拦截提交', async () => {
    const { container } = render(<RuleForm rule={null} onSave={onSave} onClose={onClose} />);
    const nameInput = container.querySelector('input[name="name"]')!;
    fireEvent.change(nameInput, { target: { value: 'x' } });
    fireEvent.click(screen.getByRole('button', { name: '保存' }));

    await waitFor(() => expect(screen.getByText('类型必填')).toBeInTheDocument());
    expect(onSave).not.toHaveBeenCalled();
  });

  it('提供 kind 建议 datalist', () => {
    render(<RuleForm rule={null} onSave={onSave} onClose={onClose} />);
    const datalist = document.getElementById('alert-kind-suggestions');
    expect(datalist).not.toBeNull();
    expect(datalist!.querySelectorAll('option').length).toBeGreaterThanOrEqual(4);
  });
});
