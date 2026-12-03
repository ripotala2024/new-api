// SPA 路由：地址 hash 存放功能页路径，格式沿用迁移前外壳 `#` + encodeURIComponent(path)。
// Go 侧 shell.RedirectToApp 按同一格式把旧地址转进来；未编码的 `#/f/x/` 也能解析。

export type Route = {
  raw: string
  path: string
  query: URLSearchParams
}

export function decodeRoute(hash = window.location.hash): string {
  const value = hash.replace(/^#/, '')
  if (!value) return ''
  try {
    return decodeURIComponent(value)
  } catch {
    return value
  }
}

export function routeHash(path: string) {
  return `#${encodeURIComponent(path)}`
}

// 只按第一个 ? 拆查询串；导航路径里可能带 #（如 /f/datasource/#ops-linked），保留在 path 中。
export function parseRoute(raw: string): Route {
  const index = raw.indexOf('?')
  if (index < 0) return { raw, path: raw, query: new URLSearchParams() }
  return { raw, path: raw.slice(0, index), query: new URLSearchParams(raw.slice(index + 1)) }
}

export function buildRoute(path: string, params: Record<string, string | number | null | undefined> = {}) {
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === '') continue
    query.set(key, String(value))
  }
  const text = query.toString()
  return text ? `${path}?${text}` : path
}
