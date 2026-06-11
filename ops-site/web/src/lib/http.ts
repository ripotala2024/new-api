import axios, { type AxiosError } from 'axios'
import { notify } from './notify'
import { BASE_PATH } from './env'
import { resolveUid } from './auth'
import { routerRef } from './router'

export const http = axios.create({
  baseURL: `${BASE_PATH}/api/v1`,
  withCredentials: true,
  timeout: 10000,
})

http.interceptors.request.use(
  (config) => {
    const token = localStorage.getItem('access_token')
    if (token) {
      config.headers.Authorization = `Bearer ${token}`
    }
    // 主站 /api/user/self 强制要求 New-Api-User 头识别身份（K6 鉴权链路）。
    // 缺它即使带 Bearer 也会 401，所有透传到主站的请求都失败。
    const uid = resolveUid()
    if (uid) {
      config.headers['New-Api-User'] = uid
    }
    return config
  },
  (error) => Promise.reject(error),
)

// 单飞锁：连续多个 401/403 只触发一次跳转，避免 router 被刷屏。
// 401/403 分两个变量：互不污染（403 forbidden 重定向不应被 401 锁住）。
let navigatingFor401 = false
let navigatingFor403 = false

http.interceptors.response.use(
  (response) => response,
  (error: AxiosError) => {
    const status = error.response?.status

    // 已在登录页时不自动跳转：登录页自己处理探活请求的 401/403（避免整页重载丢 notify）。
    const onLoginPage = window.location.pathname.startsWith(`${BASE_PATH}/auth/login`)

    if (status === 401) {
      if (onLoginPage) return Promise.reject(error)
      if (!navigatingFor401) {
        navigatingFor401 = true
        // SPA 内导航（router.navigate）无白屏，登录页用 reason=expired 自渲染横幅。
        // 删除 notify.error + setTimeout 1.5s：跳转后无空窗期，无需缓冲提示。
        const redirect = window.location.pathname + window.location.search
        routerRef.current
          ?.navigate({
            to: '/auth/login',
            search: { redirect, reason: 'expired' as const },
          } as never)
          .finally(() => {
            navigatingFor401 = false
          })
      }
    } else if (status === 403) {
      if (onLoginPage) return Promise.reject(error)
      if (!navigatingFor403) {
        navigatingFor403 = true
        routerRef.current
          ?.navigate({ to: '/auth/forbidden' })
          .finally(() => {
            navigatingFor403 = false
          })
      }
    } else if (status && status >= 500) {
      const msg = (error.response?.data as { message?: string })?.message || '服务器错误'
      notify.error(`服务器错误: ${msg}`)
    }

    return Promise.reject(error)
  },
)
