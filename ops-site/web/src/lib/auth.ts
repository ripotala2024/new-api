// ops-site 鉴权凭据在 localStorage 的 key。集中定义，登录页 / 退出 / http client 共用。
export const TOKEN_KEY = 'access_token'
export const UID_KEY = 'uid'
export const MAIN_STATION_URL_KEY = 'main_station_url'

// 从主站 localStorage 解析当前用户 ID，供 New-Api-User 头使用。
//
// 两类来源：
//   - ops-site 自有登录页：localStorage['uid'] = "1"（用户手填，见 login.tsx）
//   - 主站 cookie 回退场景：主站 web 写的 localStorage['user'] = {"id":1,...}
//     （classic 主题不写 uid，只写 user 对象，故需兼容回退）
// 缺它 New-Api-User 头为空，ops-site 所有透传主站的请求 401。
export function resolveUid(): string | null {
  const direct = localStorage.getItem(UID_KEY)
  if (direct) return direct

  const raw = localStorage.getItem('user')
  if (raw) {
    try {
      const id = (JSON.parse(raw) as { id?: number | string })?.id
      if (id != null) return String(id)
    } catch {
      /* user 不是合法 JSON 时忽略 */
    }
  }
  return null
}

// 保存令牌登录凭据。mainStationURL 留空则不写（走同域反代）。
export function saveCredentials(token: string, uid: string, mainStationURL?: string): void {
  localStorage.setItem(TOKEN_KEY, token)
  localStorage.setItem(UID_KEY, uid)
  if (mainStationURL) {
    localStorage.setItem(MAIN_STATION_URL_KEY, mainStationURL)
  } else {
    localStorage.removeItem(MAIN_STATION_URL_KEY)
  }
}

// 清除 ops-site 自有登录凭据（退出 / 登录校验失败回滚）。
// 不动主站 web 写的 'user'，那是主站 cookie 会话的镜像，由主站管理。
export function clearCredentials(): void {
  localStorage.removeItem(TOKEN_KEY)
  localStorage.removeItem(UID_KEY)
  localStorage.removeItem(MAIN_STATION_URL_KEY)
}

// 是否存在任何凭据痕迹：自存令牌，或主站 web 写入的 user 镜像（cookie 会话场景）。
// 仅供路由级预检判断「要不要先去登录页」，真实有效性由后端逐请求校验。
export function hasAnyCredentialHint(): boolean {
  return (
    !!localStorage.getItem(TOKEN_KEY) ||
    !!localStorage.getItem(UID_KEY) ||
    !!localStorage.getItem('user')
  )
}
