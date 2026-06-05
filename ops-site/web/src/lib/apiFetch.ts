import { notify } from './notify'

const MAIN_STATION_URL = import.meta.env.VITE_MAIN_STATION_URL || 'http://localhost:3000'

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
  const headers = new Headers(init.headers)

  const token = localStorage.getItem('access_token')
  if (token && !headers.has('Authorization')) {
    headers.set('Authorization', `Bearer ${token}`)
  }
  const uid = localStorage.getItem('uid')
  if (uid && !headers.has('New-Api-User')) {
    headers.set('New-Api-User', uid)
  }

  const res = await fetch(input, {
    credentials: 'include',
    ...init,
    headers,
  })

  if (res.status === 401) {
    notify.error('登录已失效，正在跳转主站登录...')
    setTimeout(() => {
      const redirect = encodeURIComponent(window.location.href)
      window.location.href = `${MAIN_STATION_URL}/login?redirect=${redirect}`
    }, 1500)
  } else if (res.status === 403) {
    window.location.href = '/auth/forbidden'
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
