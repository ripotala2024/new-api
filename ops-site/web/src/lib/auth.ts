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

export type AuthSource = 'token' | 'cookie';

/**
 * 判定当前登录来源。
 *
 * - 'token'：通过 ops-site 自有登录页粘贴主站令牌登录（localStorage['access_token'] 有值）
 * - 'cookie'：直接复用主站同域 cookie 会话（无 access_token，由主站 web 写的 'user' 镜像）
 *
 * Topbar 用此判定显示身份徽章颜色与退出文案。
 */
export function resolveAuthSource(): AuthSource {
  const token = localStorage.getItem(TOKEN_KEY);
  return token ? 'token' : 'cookie';
}

export interface AuthState {
  uid: string | null;
  source: AuthSource | null;
}

/**
 * 一次性解析"谁登录 + 怎么登录"。
 *
 * - 已登录令牌：{ uid: 'X', source: 'token' }
 * - 已登录 cookie 会话：{ uid: 'X', source: 'cookie' }
 * - 未登录（uid 与 token 都没）：{ uid: null, source: null }
 *
 * 与单独的 resolveAuthSource() 区别：未登录时显式返回 source=null，
 * 而非 cookie 兜底。供 _app guard 与 router context 使用。
 */
export function resolveAuthState(): AuthState {
  const uid = resolveUid();
  if (!uid) return { uid: null, source: null };
  return { uid, source: resolveAuthSource() };
}
