import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import type { AxiosError } from 'axios';
import type { routerRef as RouterRefType } from '@/lib/router';

// notify 仅在 5xx 触发，需 mock 屏蔽副作用
vi.mock('@/lib/notify', () => ({
  notify: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
}));

describe('http response interceptor', () => {
  let interceptor: (err: AxiosError) => Promise<unknown>;
  let navigateMock: ReturnType<typeof vi.fn>;
  let routerRef: typeof RouterRefType;

  beforeEach(async () => {
    // resetModules 让 http.ts 内部的单飞锁状态在每个测试间清零
    vi.resetModules();
    navigateMock = vi.fn().mockResolvedValue(undefined);

    // 必须在 resetModules 之后动态 import：保证测试拿到的 routerRef
    // 与 http.ts dynamic-import 时看到的是同一个模块实例
    const routerModule = await import('@/lib/router');
    routerRef = routerModule.routerRef;
    routerRef.current = { navigate: navigateMock } as unknown as NonNullable<
      typeof routerRef.current
    >;

    // 动态 import 让 axios.create 重新执行，拦截器才挂得到我们的 mock
    const httpModule = await import('@/lib/http');
    // 取出最近一次 use 的 fulfilled/rejected 回调
    // axios 在 v1 暴露 interceptors.response.handlers
    const handlers = (httpModule.http.interceptors.response as unknown as {
      handlers: { rejected: typeof interceptor }[];
    }).handlers;
    interceptor = handlers[handlers.length - 1].rejected;
  });

  afterEach(() => {
    routerRef.current = null;
    vi.clearAllMocks();
  });

  it('401 触发 router.navigate 到 /auth/login，带 redirect+reason=expired', async () => {
    const err = {
      response: { status: 401 },
      config: {},
      isAxiosError: true,
    } as AxiosError;
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: { pathname: '/dashboard', search: '?from=test' },
    });

    await interceptor(err).catch(() => undefined);

    expect(navigateMock).toHaveBeenCalledTimes(1);
    const arg = navigateMock.mock.calls[0][0];
    expect(arg.to).toBe('/auth/login');
    expect(arg.search.redirect).toBe('/dashboard?from=test');
    expect(arg.search.reason).toBe('expired');
  });

  it('连续两次 401 只触发一次 navigate（单飞锁）', async () => {
    const err = { response: { status: 401 }, config: {}, isAxiosError: true } as AxiosError;
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: { pathname: '/balance', search: '' },
    });

    await Promise.all([interceptor(err), interceptor(err)]).catch(() => undefined);

    expect(navigateMock).toHaveBeenCalledTimes(1);
  });

  it('403 触发 router.navigate 到 /auth/forbidden（无 search）', async () => {
    const err = { response: { status: 403 }, config: {}, isAxiosError: true } as AxiosError;
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: { pathname: '/dashboard', search: '' },
    });

    await interceptor(err).catch(() => undefined);

    expect(navigateMock).toHaveBeenCalledWith({ to: '/auth/forbidden' });
  });

  it('5xx 触发 notify.error 显示服务端消息（保留旧行为）', async () => {
    const { notify } = await import('@/lib/notify');
    const err = {
      response: { status: 500, data: { message: 'boom' } },
      config: {},
      isAxiosError: true,
    } as AxiosError;
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: { pathname: '/dashboard', search: '' },
    });

    await interceptor(err).catch(() => undefined);

    expect(notify.error).toHaveBeenCalledWith(expect.stringContaining('boom'));
    expect(navigateMock).not.toHaveBeenCalled();
  });
});
