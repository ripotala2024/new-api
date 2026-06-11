import axios, { type AxiosError } from 'axios'
import { notify } from './notify'
import { BASE_PATH } from './env'
import { resolveUid } from './auth'
import { redirectToLogin, redirectToForbidden } from './session'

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

    if (status === 401) {
      // SPA 内跳登录页（带回跳地址 + reason=expired），登录页渲染常驻
      // 「登录已失效」横幅；并发 401 由 session 模块去重，只跳一次。
      // 登录页自身的探活请求 401/403 不跳转（session 内已判断）。
      redirectToLogin('expired')
    } else if (status === 403) {
      redirectToForbidden()
    } else if (status && status >= 500) {
      const msg = (error.response?.data as { message?: string })?.message || '服务器错误'
      notify.error(`服务器错误: ${msg}`)
    }

    return Promise.reject(error)
  },
)
