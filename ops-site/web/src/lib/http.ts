import axios, { type AxiosError } from 'axios'
import { notify } from './notify'

const MAIN_STATION_URL = import.meta.env.VITE_MAIN_STATION_URL || 'http://localhost:3000'

export const http = axios.create({
  baseURL: '/api/v1',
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
    const uid = localStorage.getItem('uid')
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
      // 延迟 1.5s 跳转，给 notify 留时间显示
      notify.error('登录已失效，正在跳转主站登录...')
      setTimeout(() => {
        const redirect = encodeURIComponent(window.location.href)
        window.location.href = `${MAIN_STATION_URL}/login?redirect=${redirect}`
      }, 1500)
    } else if (status === 403) {
      window.location.href = '/auth/forbidden'
    } else if (status && status >= 500) {
      const msg = (error.response?.data as { message?: string })?.message || '服务器错误'
      notify.error(`服务器错误: ${msg}`)
    }

    return Promise.reject(error)
  },
)
