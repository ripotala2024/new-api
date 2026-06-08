// ops-site/web/src/features/token/components/TokenActionsForm.test.tsx
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { TokenActionsForm } from './TokenActionsForm';
import * as tokenApiModule from '../api';
import * as notifyModule from '@/lib/notify';
import * as confirmModule from '@/lib/confirm';
import { TokenStatus } from '../constants';
import type { TokenDTO } from '../types';

// mock token api hooks
vi.mock('../api', () => ({
  useDisableToken: vi.fn(),
  useEnableToken: vi.fn(),
  useUpdateQuota: vi.fn(),
}));

vi.mock('@/lib/confirm', () => ({
  confirm: vi.fn(),
}));

vi.mock('@/lib/notify', () => ({
  notify: {
    success: vi.fn(),
    error: vi.fn(),
    info: vi.fn(),
  },
}));

const { useDisableToken, useEnableToken, useUpdateQuota } = tokenApiModule;
const { notify } = notifyModule;
const { confirm } = confirmModule;

const enabledToken: TokenDTO = {
  id: 123,
  key: 'sk-abcd***xyz9',
  user_id: 1,
  username: 'alice',
  status: TokenStatus.Enabled,
  quota: 100000,
  used_quota: 5000,
  created_time: 1717488000,
};

const disabledToken: TokenDTO = { ...enabledToken, status: TokenStatus.Disabled };

describe('TokenActionsForm', () => {
  let mockDisable: { mutateAsync: ReturnType<typeof vi.fn>; isPending: boolean };
  let mockEnable: { mutateAsync: ReturnType<typeof vi.fn>; isPending: boolean };
  let mockUpdate: { mutateAsync: ReturnType<typeof vi.fn>; isPending: boolean };
  let mockOnDone: ReturnType<typeof vi.fn<() => void>>;

  beforeEach(() => {
    vi.clearAllMocks();

    mockDisable = { mutateAsync: vi.fn().mockResolvedValue({}), isPending: false };
    mockEnable = { mutateAsync: vi.fn().mockResolvedValue({}), isPending: false };
    mockUpdate = { mutateAsync: vi.fn().mockResolvedValue({}), isPending: false };
    mockOnDone = vi.fn<() => void>();

    vi.mocked(useDisableToken).mockReturnValue(mockDisable as unknown as ReturnType<typeof useDisableToken>);
    vi.mocked(useEnableToken).mockReturnValue(mockEnable as unknown as ReturnType<typeof useEnableToken>);
    vi.mocked(useUpdateQuota).mockReturnValue(mockUpdate as unknown as ReturnType<typeof useUpdateQuota>);
  });

  it('1. 正常状态禁用 — 确认后调用 disable + toast + onDone', async () => {
    vi.mocked(confirm).mockResolvedValue(true);

    render(<TokenActionsForm token={enabledToken} onDone={mockOnDone} />);

    const disableBtn = screen.getByRole('button', { name: /禁用令牌/ });
    fireEvent.click(disableBtn);

    await waitFor(() => expect(confirm).toHaveBeenCalledWith(expect.objectContaining({ title: '禁用令牌' })));
    await waitFor(() => expect(mockDisable.mutateAsync).toHaveBeenCalledWith(123));
    expect(notify.success).toHaveBeenCalledWith('令牌已禁用');
    expect(mockOnDone).toHaveBeenCalled();
  });

  it('2. 禁用状态启用 — 确认后调用 enable + toast + onDone', async () => {
    vi.mocked(confirm).mockResolvedValue(true);

    render(<TokenActionsForm token={disabledToken} onDone={mockOnDone} />);

    const enableBtn = screen.getByRole('button', { name: /启用令牌/ });
    fireEvent.click(enableBtn);

    await waitFor(() => expect(confirm).toHaveBeenCalledWith(expect.objectContaining({ title: '启用令牌' })));
    await waitFor(() => expect(mockEnable.mutateAsync).toHaveBeenCalledWith(123));
    expect(notify.success).toHaveBeenCalledWith('令牌已启用');
    expect(mockOnDone).toHaveBeenCalled();
  });

  it('3. 修改额度成功 — 输入新值 + 确认后调用 update + toast + onDone', async () => {
    vi.mocked(confirm).mockResolvedValue(true);

    render(<TokenActionsForm token={enabledToken} onDone={mockOnDone} />);

    const input = screen.getByRole('spinbutton') as HTMLInputElement;
    const saveBtn = screen.getByRole('button', { name: /保存/ });

    fireEvent.change(input, { target: { value: '200000' } });
    expect(input.value).toBe('200000');

    fireEvent.click(saveBtn);

    await waitFor(() => expect(confirm).toHaveBeenCalledWith(expect.objectContaining({ title: '修改额度' })));
    await waitFor(() => expect(mockUpdate.mutateAsync).toHaveBeenCalledWith({ id: 123, quota: 200000 }));
    expect(notify.success).toHaveBeenCalledWith('额度已更新');
    expect(mockOnDone).toHaveBeenCalled();
  });

  it('4. 额度校验：负数 — 显示错误 toast，不调用 mutation', async () => {
    render(<TokenActionsForm token={enabledToken} onDone={mockOnDone} />);

    const input = screen.getByRole('spinbutton');
    const saveBtn = screen.getByRole('button', { name: /保存/ });

    fireEvent.change(input, { target: { value: '-100' } });
    fireEvent.click(saveBtn);

    await waitFor(() => expect(notify.error).toHaveBeenCalledWith('额度必须是非负整数'));
    expect(mockUpdate.mutateAsync).not.toHaveBeenCalled();
  });

  it('5. 额度校验：非整数 — 显示错误 toast，不调用 mutation', async () => {
    render(<TokenActionsForm token={enabledToken} onDone={mockOnDone} />);

    const input = screen.getByRole('spinbutton');
    const saveBtn = screen.getByRole('button', { name: /保存/ });

    fireEvent.change(input, { target: { value: '12.5' } });
    fireEvent.click(saveBtn);

    await waitFor(() => expect(notify.error).toHaveBeenCalledWith('额度必须是非负整数'));
    expect(mockUpdate.mutateAsync).not.toHaveBeenCalled();
  });

  it('6. 额度未变化 — 显示 info toast，不调用 mutation', async () => {
    render(<TokenActionsForm token={enabledToken} onDone={mockOnDone} />);

    const saveBtn = screen.getByRole('button', { name: /保存/ });
    fireEvent.click(saveBtn);

    await waitFor(() => expect(notify.info).toHaveBeenCalledWith('额度未变化'));
    expect(mockUpdate.mutateAsync).not.toHaveBeenCalled();
  });

  it('7. 禁用时用户取消 — 不调用 mutation', async () => {
    vi.mocked(confirm).mockResolvedValue(false);

    render(<TokenActionsForm token={enabledToken} onDone={mockOnDone} />);

    const disableBtn = screen.getByRole('button', { name: /禁用令牌/ });
    fireEvent.click(disableBtn);

    await waitFor(() => expect(confirm).toHaveBeenCalled());
    expect(mockDisable.mutateAsync).not.toHaveBeenCalled();
    expect(mockOnDone).not.toHaveBeenCalled();
  });
});
