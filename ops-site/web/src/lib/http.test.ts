import { describe, it, expect, vi, beforeEach } from 'vitest'

vi.mock('./notify', () => ({ notify: { error: vi.fn(), success: vi.fn() } }))
vi.mock('./session', () => ({
  redirectToLogin: vi.fn(),
  redirectToForbidden: vi.fn(),
}))

// 直接测试 interceptor 逻辑，绕过网络层
// (msw/node 无法在 jsdom 下拦截 axios XHR)

async function runInterceptor(status: number, data?: unknown) {
  const axiosError = {
    response: { status, data: data ?? {} },
    isAxiosError: true,
  }

  const { http } = await import('./http')
  // 直接调用 response interceptor 的 onRejected handler
  const interceptors = (http.interceptors.response as unknown as { handlers: { rejected?: (e: unknown) => Promise<unknown> }[] }).handlers
  const handler = interceptors[interceptors.length - 1]
  await handler.rejected?.(axiosError).catch(() => {})
}

describe('http interceptors', () => {
  beforeEach(async () => {
    const { redirectToLogin, redirectToForbidden } = await import('./session')
    const { notify } = await import('./notify')
    vi.mocked(redirectToLogin).mockClear()
    vi.mocked(redirectToForbidden).mockClear()
    vi.mocked(notify.error).mockClear()
  })

  it('401 触发统一登录跳转（reason=expired）', async () => {
    const { redirectToLogin } = await import('./session')
    await runInterceptor(401)
    expect(redirectToLogin).toHaveBeenCalledWith('expired')
  })

  it('403 触发 forbidden 跳转', async () => {
    const { redirectToForbidden } = await import('./session')
    await runInterceptor(403)
    expect(redirectToForbidden).toHaveBeenCalled()
  })

  it('500 calls notify.error with server error', async () => {
    const { notify } = await import('./notify')
    await runInterceptor(500, { message: 'boom' })
    expect(notify.error).toHaveBeenCalledWith(expect.stringContaining('服务器错误'))
  })

  it('401/403 不再走 notify + 整页跳转', async () => {
    const { notify } = await import('./notify')
    await runInterceptor(401)
    await runInterceptor(403)
    expect(notify.error).not.toHaveBeenCalled()
  })
})
