import { describe, it, expect, vi, beforeEach } from 'vitest';
import { Route as AppRoute } from '@/routes/_app';

vi.mock('@tanstack/react-router', async () => {
  const actual = await vi.importActual<typeof import('@tanstack/react-router')>(
    '@tanstack/react-router',
  );
  return {
    ...actual,
    createFileRoute: () => (opts: unknown) => opts,
  };
});

describe('_app route guard', () => {
  beforeEach(() => {
    localStorage.clear();
    document.cookie = '';
  });

  it('未登录访问任意页面 → 抛 redirect 到 /auth/login，search 含 redirect+reason', () => {
    const opts = AppRoute as unknown as {
      beforeLoad: (ctx: { location: { href: string } }) => void;
    };
    expect(() =>
      opts.beforeLoad({ location: { href: '/dashboard' } }),
    ).toThrow();
    try {
      opts.beforeLoad({ location: { href: '/dashboard' } });
    } catch (err) {
      // tanstack-router v1.97: redirect() 抛出 Response 子类，参数在 .options
      const e = err as {
        options?: { to?: string; search?: { redirect?: string; reason?: string } };
      };
      expect(e.options?.to).toBe('/auth/login');
      expect(e.options?.search?.redirect).toBe('/dashboard');
      expect(e.options?.search?.reason).toBe('unauthenticated');
    }
  });

  it('localStorage 有 access_token + uid → 不跳转', () => {
    localStorage.setItem('access_token', 'tk-test');
    localStorage.setItem('uid', '1');
    const opts = AppRoute as unknown as {
      beforeLoad: (ctx: { location: { href: string } }) => void | { auth: unknown };
    };
    expect(() =>
      opts.beforeLoad({ location: { href: '/dashboard' } }),
    ).not.toThrow();
  });

  it('document.cookie 含 session= → 不跳转', () => {
    document.cookie = 'session=abc';
    const opts = AppRoute as unknown as {
      beforeLoad: (ctx: { location: { href: string } }) => void;
    };
    expect(() =>
      opts.beforeLoad({ location: { href: '/dashboard' } }),
    ).not.toThrow();
  });
});
