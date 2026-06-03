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
