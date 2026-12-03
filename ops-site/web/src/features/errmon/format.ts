// 报错监控的时间口径（旧页 app.js / detail.js / log-drawer.js）：Unix 秒按浏览器本地时区格式化，
// 值为 0 时显示 '-'（公共 lib/format 用 '—'，这里保留旧页的符号）。

function pad(value: number) {
  return String(value).padStart(2, '0')
}

// MM-DD HH:mm:ss，不含年份。
export function fmtShort(seconds: number | null | undefined) {
  if (!seconds) return '-'
  const date = new Date(seconds * 1000)
  return `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`
}

// YYYY-MM-DD HH:mm:ss。
export function fmtTime(seconds: number | null | undefined) {
  if (!seconds) return '-'
  const date = new Date(seconds * 1000)
  return `${date.getFullYear()}-${fmtShort(seconds)}`
}

// 秒差 → HH:mm:ss，小时不折算成天。
export function fmtDur(seconds: number) {
  const value = !seconds || seconds < 0 ? 0 : seconds
  return `${pad(Math.floor(value / 3600))}:${pad(Math.floor((value % 3600) / 60))}:${pad(value % 60)}`
}

// datetime-local 的值（无时区）按本地时区解析成秒；空值或非法输入返回 0。
export function dtToSec(value: string) {
  if (!value) return 0
  const ms = new Date(value).getTime()
  return Number.isNaN(ms) ? 0 : Math.floor(ms / 1000)
}
