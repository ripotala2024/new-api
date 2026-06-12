import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import type { ReactNode } from 'react';

const mockNav = vi.fn();
const mockHistoryBack = vi.fn();
const mockSearch = { attempted: undefined as string | undefined };

vi.mock('@tanstack/react-router', () => ({
  createFileRoute: () => (opts: { component: unknown }) => ({
    ...opts,
    useSearch: () => mockSearch,
  }),
  Link: ({ to, children, className }: { to: string; children: ReactNode; className?: string }) => (
    <a href={to} className={className}>{children}</a>
  ),
  useNavigate: () => mockNav,
  useRouter: () => ({ history: { back: mockHistoryBack } }),
}));

import { ForbiddenPage } from '@/routes/auth/forbidden';

describe('ForbiddenPage', () => {
  beforeEach(() => {
    mockSearch.attempted = undefined;
    mockNav.mockReset();
    mockHistoryBack.mockReset();
    localStorage.clear();
  });

  it('显示当前 uid 与登录方式', () => {
    localStorage.setItem('access_token', 'tk-test');
    localStorage.setItem('uid', '7');
    mockSearch.attempted = '/portal';
    render(<ForbiddenPage />);
    expect(screen.getByText(/UID 7/)).toBeInTheDocument();
    expect(screen.getByText(/令牌登录/)).toBeInTheDocument();
    expect(screen.getByText(/\/portal/)).toBeInTheDocument();
  });

  it('未登录时不显示身份段，仅显示通用文案', () => {
    render(<ForbiddenPage />);
    expect(screen.queryByText(/UID/)).not.toBeInTheDocument();
  });

  it('点击"返回上一页"调用 router.history.back', () => {
    render(<ForbiddenPage />);
    fireEvent.click(screen.getByRole('button', { name: /返回上一页/ }));
    expect(mockHistoryBack).toHaveBeenCalledTimes(1);
  });

  it('点击"切换账号"清凭据并跳 login', () => {
    localStorage.setItem('access_token', 'tk');
    localStorage.setItem('uid', '1');
    render(<ForbiddenPage />);
    fireEvent.click(screen.getByRole('button', { name: /切换账号/ }));
    expect(localStorage.getItem('access_token')).toBeNull();
    expect(mockNav).toHaveBeenCalledWith({ to: '/auth/login' });
  });

  it('"回到首页"渲染为 router Link 指向 /', () => {
    render(<ForbiddenPage />);
    const link = screen.getByRole('link', { name: /回到首页/ });
    expect(link).toHaveAttribute('href', '/');
  });
});
