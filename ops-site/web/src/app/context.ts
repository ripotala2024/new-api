import { createContext, useContext } from 'react'
import type { Route } from './route'

export type AppContextValue = {
  route: Route
  // 切换到外壳内的另一个功能页路径（与导航项 path 同格式，可带查询串）。
  navigate: (path: string) => void
  // 当前账号对导航项的权限级别：'write' | 'read'；不可见的功能返回 ''。
  levelOf: (navId: string) => string
  // 顶栏「刷新」每点一次加一，原生页面据此重新拉取数据。
  refreshToken: number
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
