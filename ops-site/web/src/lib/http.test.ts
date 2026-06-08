import { describe, it, expect, vi } from 'vitest'

vi.mock('./notify', () => ({ notify: { error: vi.fn(), success: vi.fn() } }))

// 直接测试 interceptor 逻辑，绕过网络层
// (msw/node 无法在 jsdom 下拦截 axios XHR)

const locationMock = { href: '', pathname: '/ops/dashboard', search: '' }
Object.defineProperty(window, 'location', { value: locationMock, writable: true })

async function runInterceptor(status: number, data?: unknown) {
  const { notify } = await import('./notify')
  vi.mocked(notify.error).mockClear()
  locationMock.href = ''
  vi.useFakeTimers()

  const axiosError = {
    response: { status, data: data ?? {} },
    isAxiosError: true,
  }

  const { http } = await import('./http')
  // 直接调用 response interceptor 的 onRejected handler
  const interceptors = (http.interceptors.response as unknown as { handlers: { rejected?: (e: unknown) => Promise<unknown> }[] }).handlers
  const handler = interceptors[interceptors.length - 1]
  await handler.rejected?.(axiosError).catch(() => {})
  vi.runAllTimers()
  vi.useRealTimers()
}

describe('http interceptors', () => {
  it('401 calls notify.error', async () => {
    const { notify } = await import('./notify')
    await runInterceptor(401)
    expect(notify.error).toHaveBeenCalledWith(expect.stringContaining('登录已失效'))
  })

  it('401 redirects to ops-site own login page', async () => {
    await runInterceptor(401)
    expect(locationMock.href).toContain('/ops/auth/login')
  })

  it('403 sets window.location.href to /ops/auth/forbidden', async () => {
    await runInterceptor(403)
    expect(locationMock.href).toBe('/ops/auth/forbidden')
  })

  it('500 calls notify.error with server error', async () => {
    const { notify } = await import('./notify')
    await runInterceptor(500, { message: 'boom' })
    expect(notify.error).toHaveBeenCalledWith(expect.stringContaining('服务器错误'))
  })
})


