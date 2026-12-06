// 原生页面的请求层：同源携带会话 cookie；会话失效统一跳登录页；错误统一成 ApiError。
//
// 未登录请求会被外壳 302 到 /login（auth.Manager.Require），fetch 跟随后拿到登录页 HTML，
// 所以除 401 外还要识别「被重定向到 /login」。

export class ApiError extends Error {
  readonly status: number

  constructor(status: number, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
  }
}

// 会话失效时抛出，调用方不需要提示用户（页面即将跳转）。
export class SessionExpiredError extends Error {
  constructor() {
    super('会话已失效，正在跳转登录页')
    this.name = 'SessionExpiredError'
  }
}

export function currentReturnPath() {
  return `${window.location.pathname}${window.location.search}${window.location.hash}`
}

let redirecting = false
let verifiedDingTalkWorkspace = false

export function setDingTalkWorkspace(value: boolean) {
  verifiedDingTalkWorkspace = value
}

export function isDingTalkWorkspace() {
  return verifiedDingTalkWorkspace || new URLSearchParams(window.location.search).get('client') === 'dingtalk'
}

export function redirectToLogin() {
  if (redirecting) return
  redirecting = true
  if (isDingTalkWorkspace()) {
    window.location.assign('/api/dingtalk/miniapp/reauth')
    return
  }
  window.location.assign(`/login?expired=1&return=${encodeURIComponent(currentReturnPath())}`)
}

function landedOnLogin(response: Response) {
  if (!response.redirected) return false
  try {
    return new URL(response.url).pathname === '/login'
  } catch {
    return false
  }
}

async function errorMessage(response: Response) {
  const text = await response.text().catch(() => '')
  let message = ''
  if (text) {
    try {
      const data = JSON.parse(text) as { error?: unknown; message?: unknown; msg?: unknown }
      const value = data.error ?? data.message ?? data.msg
      if (typeof value === 'string') message = value
      else if (value && typeof value === 'object' && 'message' in value && typeof value.message === 'string') message = value.message
    } catch {
      message = text.trim().slice(0, 300)
    }
  }
  if (response.status === 403 && (!message || message.toLowerCase() === 'forbidden')) {
    return '当前账号没有执行该操作的权限（403）'
  }
  return message || `请求失败（HTTP ${response.status}）`
}

async function request<T>(url: string, init: RequestInit): Promise<T> {
  const response = await fetch(url, { credentials: 'same-origin', ...init })
  if (response.status === 401 || landedOnLogin(response)) {
    redirectToLogin()
    throw new SessionExpiredError()
  }
  if (!response.ok) throw new ApiError(response.status, await errorMessage(response))
  if (response.status === 204) return undefined as T
  const text = await response.text()
  if (!text) return undefined as T
  try {
    return JSON.parse(text) as T
  } catch {
    throw new ApiError(response.status, '响应不是有效的 JSON')
  }
}

export function getJSON<T>(url: string, options: { signal?: AbortSignal; cache?: RequestCache } = {}) {
  return request<T>(url, { method: 'GET', signal: options.signal, cache: options.cache })
}

export function sendJSON<T>(method: 'POST' | 'PUT' | 'PATCH' | 'DELETE', url: string, body?: unknown) {
  return request<T>(url, {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
}

// 把查询对象拼进 URL：跳过 undefined / null / 空串，与旧页按条件拼参数的口径一致。
export function withQuery(path: string, params: Record<string, string | number | boolean | null | undefined>) {
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === '') continue
    query.set(key, String(value))
  }
  const text = query.toString()
  return text ? `${path}${path.includes('?') ? '&' : '?'}${text}` : path
}

export function isAbort(error: unknown) {
  return error instanceof DOMException && error.name === 'AbortError'
}

// 页面上展示的错误文案；会话失效与主动取消不展示。
export function describeError(error: unknown) {
  if (error instanceof SessionExpiredError || isAbort(error)) return ''
  if (error instanceof Error) return error.message
  return String(error)
}
