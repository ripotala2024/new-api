import { createContext, useContext } from 'react'
import type { MeInfo } from './nav'
import type { Route } from './route'

export type AppContextValue = {
  route: Route
  // 切换到外壳内的另一个功能页路径（与导航项 path 同格式，可带查询串）。
  navigate: (path: string) => void
  // 当前账号对任意细粒度权限 ID（或导航项 ID）的权限级别：'write' | 'read'；不可见返回 ''。
  levelOf: (permId: string) => string
  // 当前登录账号信息（含真实姓名、角色、细粒度权限表与站点可见性）。
  me: MeInfo | null
  // 顶栏「刷新」每点一次加一，原生页面据此重新拉取数据。
  refreshToken: number
  // Presentation only: determined by the server-verified DingTalk WebView session.
  miniapp?: boolean
}

export const AppContext = createContext<AppContextValue | null>(null)

export function useApp() {
  const value = useContext(AppContext)
  if (!value) throw new Error('useApp must be used inside the ops-site shell')
  return value
}

export function useCanWrite(navId: string) {
  return useApp().levelOf(navId) === 'write'
}
