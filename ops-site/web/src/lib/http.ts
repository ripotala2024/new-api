import axios, { type AxiosError } from 'axios'
import { notify } from './notify'
import { BASE_PATH } from './env'
import { resolveUid } from './auth'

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

http.interceptors.response.use(
  (response) => response,
  (error: AxiosError) => {
    const status = error.response?.status

    // 已在登录页时不自动跳转：登录页自己处理探活请求的 401/403（避免整页重载丢 notify）。
    const onLoginPage = window.location.pathname.startsWith(`${BASE_PATH}/auth/login`)

    if (status === 401) {
      if (onLoginPage) return Promise.reject(error)
      // 延迟 1.5s 跳转，给 notify 留时间显示
      notify.error('登录已失效，正在跳转登录页...')
      setTimeout(() => {
        // 跳 ops-site 自有登录页（粘贴令牌）。登录页也支持 cookie 回退，
        // 故已登主站的用户仍可一键进入。
        const redirect = encodeURIComponent(
          window.location.pathname + window.location.search,
        )
        window.location.href = `${BASE_PATH}/auth/login?redirect=${redirect}`
      }, 1500)
    } else if (status === 403) {
      if (onLoginPage) return Promise.reject(error)
      window.location.href = `${BASE_PATH}/auth/forbidden`
    } else if (status && status >= 500) {
      const msg = (error.response?.data as { message?: string })?.message || '服务器错误'
      notify.error(`服务器错误: ${msg}`)
    }

    return Promise.reject(error)
  },
)
