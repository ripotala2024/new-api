import { notify } from './notify'
import { BASE_PATH } from './env'
import { resolveUid } from './auth'

// apiFetch 是带主站凭据透传的 fetch 包装。签名与原生 fetch 一致，
// 替换裸 fetch 调用即可。统一注入 Authorization + New-Api-User，
// 并复用 http.ts 的 401/403/5xx 行为，保证两套 client 反馈一致。
//
// 主站 /api/user/self 强制要求 New-Api-User 头识别身份（K6 鉴权链路）。
// 缺它即使带 Bearer 也会 401，所有透传到主站的请求都失败。
export async function apiFetch(
  input: RequestInfo | URL,
  init: RequestInit = {},
): Promise<Response> {
  // 同域反代：调用方传相对 /api/v1/...，统一补 BASE_PATH 前缀，
  // 避免漏到主站。axios(http.ts) 已通过 baseURL 处理，这里只管 fetch。
  if (typeof input === 'string' && input.startsWith('/api/v1')) {
    input = `${BASE_PATH}${input}`
  }

  const headers = new Headers(init.headers)

  const token = localStorage.getItem('access_token')
  if (token && !headers.has('Authorization')) {
    headers.set('Authorization', `Bearer ${token}`)
  }
  const uid = resolveUid()
  if (uid && !headers.has('New-Api-User')) {
    headers.set('New-Api-User', uid)
  }

  const res = await fetch(input, {
    credentials: 'include',
    ...init,
    headers,
  })

  // 已在登录页时不自动跳转：登录页自己处理探活请求的 401/403。
  const onLoginPage = window.location.pathname.startsWith(`${BASE_PATH}/auth/login`)

  if (res.status === 401) {
    if (onLoginPage) return res
    notify.error('登录已失效，正在跳转登录页...')
    setTimeout(() => {
      // 跳 ops-site 自有登录页（粘贴令牌）。登录页也支持 cookie 回退。
      const redirect = encodeURIComponent(
        window.location.pathname + window.location.search,
      )
      window.location.href = `${BASE_PATH}/auth/login?redirect=${redirect}`
    }, 1500)
  } else if (res.status === 403) {
    if (onLoginPage) return res
    window.location.href = `${BASE_PATH}/auth/forbidden`
  } else if (res.status >= 500) {
    let msg = '服务器错误'
    try {
      const body = await res.clone().json()
      if (body?.message) msg = body.message
    } catch {
      /* response 不一定是 JSON */
    }
    notify.error(`服务器错误: ${msg}`)
  }

  return res
}
