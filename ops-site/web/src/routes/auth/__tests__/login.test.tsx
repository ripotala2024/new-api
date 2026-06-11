import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

const mockNav = vi.fn();
const mockSearch = {
  redirect: undefined as string | undefined,
  reason: undefined as string | undefined,
};

vi.mock('@tanstack/react-router', async () => {
  const actual = await vi.importActual<typeof import('@tanstack/react-router')>(
    '@tanstack/react-router',
  );
  return {
    ...actual,
    createFileRoute: () => (opts: { component: unknown }) => ({
      ...opts,
      useSearch: () => mockSearch,
    }),
    useNavigate: () => mockNav,
  };
});

const httpGet = vi.fn();
vi.mock('@/lib/http', () => ({
  http: {
    get: (...args: unknown[]) => httpGet(...args),
  },
}));

vi.mock('@/lib/notify', () => ({
  notify: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
}));

import { LoginPage } from '@/routes/auth/login';

describe('LoginPage', () => {
  beforeEach(() => {
    mockSearch.redirect = undefined;
    mockSearch.reason = undefined;
    httpGet.mockReset();
    mockNav.mockReset();
    localStorage.clear();
    httpGet.mockRejectedValue(new Error('no'));
  });

  it('reason=expired 时顶部显示"会话已过期"横幅', async () => {
    mockSearch.reason = 'expired';
    render(<LoginPage />);
    expect(await screen.findByText(/会话已过期/)).toBeInTheDocument();
  });

  it('reason=unauthenticated 时显示"未登录"横幅', async () => {
    mockSearch.reason = 'unauthenticated';
    render(<LoginPage />);
    expect(await screen.findByText(/未登录/)).toBeInTheDocument();
  });

  it('cookie 探活成功 → 显示"一键进入"按钮，点击 navigate 到 redirect', async () => {
    mockSearch.redirect = '/portal';
    httpGet.mockImplementation((url: string) => {
      if (url === '/user/self') return Promise.resolve({ data: { data: { id: 1 } } });
      return Promise.reject(new Error('no'));
    });
    render(<LoginPage />);
    const btn = await screen.findByRole('button', { name: /检测到主站会话.*一键进入/ });
    await userEvent.click(btn);
    expect(mockNav).toHaveBeenCalledWith({ to: '/portal' });
  });

  it('cookie 探活失败 → 不显示一键进入', async () => {
    render(<LoginPage />);
    await new Promise((r) => setTimeout(r, 0));
    expect(screen.queryByRole('button', { name: /一键进入/ })).not.toBeInTheDocument();
  });
});
