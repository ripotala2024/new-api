import { ApiError, describeError } from '../../lib/api'

export const API = '/f/datasource/api'
export const NAV_ID = 'datasource-monitor'
export const READONLY_TITLE = '只读权限，无法操作'

// 金额口径沿用旧页：一律 '$' + 两位小数，不加千分位，null 显示 —（对等清单第 10 节第 3 条，保留）。
export function money(value: number | null | undefined) {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—'
  return `$${value.toFixed(2)}`
}

// 测余额失败时行内与提示的原因：接口错误（含 403、503 纯文本）给出服务端原因，
// 网络异常沿用旧页的「网络错误」；会话失效返回空串，页面正在跳转登录，不再提示。
export function failureReason(error: unknown) {
  if (error instanceof ApiError) return error.message
  return describeError(error) ? '网络错误' : ''
}
