import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { Topbar } from '@/components/layout/Topbar';
import { notify } from '@/lib/notify';

describe('Topbar', () => {
  beforeEach(() => {
    localStorage.clear();
    vi.restoreAllMocks();
  });

  it('显示 UID + 令牌登录徽章（access_token 存在）', () => {
    localStorage.setItem('access_token', 'abc');
    localStorage.setItem('uid', '1');
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText(/UID 1/)).toBeInTheDocument();
    expect(screen.getByText(/令牌登录/)).toBeInTheDocument();
  });

  it('显示 UID + cookie 会话徽章（无 access_token）', () => {
    localStorage.setItem('uid', '2');
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText(/UID 2/)).toBeInTheDocument();
    expect(screen.getByText(/cookie 会话/)).toBeInTheDocument();
  });

  it('uid 缺失时显示"未登录"', () => {
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText(/未登录/)).toBeInTheDocument();
  });

  it('DEV 模式显示开发环境徽章', () => {
    // import.meta.env.DEV 在 vitest 默认为 true
    render(<Topbar onLogout={() => {}} />);
    expect(screen.getByText(/开发环境/)).toBeInTheDocument();
  });

  it('cookie 模式点退出会 toast 提示主站会话仍有效', () => {
    const infoSpy = vi.spyOn(notify, 'info').mockImplementation(() => {});
    localStorage.setItem('uid', '1');
    const onLogout = vi.fn();
    render(<Topbar onLogout={onLogout} />);
    fireEvent.click(screen.getByRole('button', { name: /退出/ }));
    expect(infoSpy).toHaveBeenCalledWith(expect.stringContaining('主站会话仍有效'));
    expect(onLogout).toHaveBeenCalled();
  });

  it('token 模式点退出不出现主站会话提示', () => {
    const infoSpy = vi.spyOn(notify, 'info').mockImplementation(() => {});
    localStorage.setItem('access_token', 'abc');
    localStorage.setItem('uid', '1');
    const onLogout = vi.fn();
    render(<Topbar onLogout={onLogout} />);
    fireEvent.click(screen.getByRole('button', { name: /退出/ }));
    expect(infoSpy).not.toHaveBeenCalled();
    expect(onLogout).toHaveBeenCalled();
  });
});
