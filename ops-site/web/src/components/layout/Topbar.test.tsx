import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';

const mockAuth: { uid: string | null; source: 'token' | 'cookie' | null } = {
  uid: null,
  source: null,
};

vi.mock('@tanstack/react-router', () => ({
  useRouteContext: () => ({ auth: mockAuth }),
}));

import { Topbar } from '@/components/layout/Topbar';
import { notify } from '@/lib/notify';

describe('Topbar', () => {
  beforeEach(() => {
    mockAuth.uid = null;
    mockAuth.source = null;
    vi.restoreAllMocks();
  });

  it('显示 UID + 令牌登录徽章（source=token）', () => {
    mockAuth.uid = '1';
    mockAuth.source = 'token';
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText(/UID 1/)).toBeInTheDocument();
    expect(screen.getByText(/令牌登录/)).toBeInTheDocument();
  });

  it('显示 UID + cookie 会话徽章（source=cookie）', () => {
    mockAuth.uid = '2';
    mockAuth.source = 'cookie';
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText(/UID 2/)).toBeInTheDocument();
    expect(screen.getByText(/cookie 会话/)).toBeInTheDocument();
  });

  it('uid/source 任一缺失时显示"未登录"（兜底，实际由 _app guard 拦截）', () => {
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText(/未登录/)).toBeInTheDocument();
  });

  it('DEV 模式显示开发环境徽章', () => {
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText(/开发环境/)).toBeInTheDocument();
  });

  it('cookie 模式点退出会 toast 提示主站会话仍有效', () => {
    const infoSpy = vi.spyOn(notify, 'info').mockImplementation(() => {});
    mockAuth.uid = '2';
    mockAuth.source = 'cookie';
    const onLogout = vi.fn();
    render(<Topbar onLogout={onLogout} />);
    fireEvent.click(screen.getByRole('button', { name: /退出/ }));
    expect(infoSpy).toHaveBeenCalledWith(expect.stringContaining('主站会话仍有效'));
    expect(onLogout).toHaveBeenCalled();
  });

  it('token 模式点退出不出现主站会话提示', () => {
    const infoSpy = vi.spyOn(notify, 'info').mockImplementation(() => {});
    mockAuth.uid = '1';
    mockAuth.source = 'token';
    const onLogout = vi.fn();
    render(<Topbar onLogout={onLogout} />);
    fireEvent.click(screen.getByRole('button', { name: /退出/ }));
    expect(infoSpy).not.toHaveBeenCalled();
    expect(onLogout).toHaveBeenCalled();
  });
});
