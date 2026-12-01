// 展示格式化，口径与旧页一致：千分位用 en-US，时间按浏览器本地时区。

export function thousands(value: number | null | undefined, digits?: number) {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—'
  return digits === undefined
    ? value.toLocaleString('en-US')
    : value.toLocaleString('en-US', { minimumFractionDigits: digits, maximumFractionDigits: digits })
}

function pad(value: number) {
  return String(value).padStart(2, '0')
}

// Unix 秒 → YYYY-MM-DD HH:mm；非正数返回 '—'。
export function formatDateTime(seconds: number | null | undefined) {
  if (!seconds || seconds <= 0) return '—'
  const date = new Date(seconds * 1000)
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

// Unix 秒 → YYYY-MM-DD HH:mm:ss。
export function formatDateTimeSeconds(seconds: number | null | undefined) {
  if (!seconds || seconds <= 0) return '—'
  const date = new Date(seconds * 1000)
  return `${formatDateTime(seconds)}:${pad(date.getSeconds())}`
}

// 「刚刚 / N秒前 / N分钟前」，用于「上次刷新」提示。
export function ago(fromMs: number, nowMs = Date.now()) {
  const seconds = Math.max(0, Math.floor((nowMs - fromMs) / 1000))
  if (seconds < 5) return '刚刚'
  if (seconds < 60) return `${seconds}秒前`
  return `${Math.floor(seconds / 60)}分钟前`
}
