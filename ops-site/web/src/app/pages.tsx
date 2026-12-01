import type { ReactNode } from 'react'
import { BalanceMonitoringPage, ErrorMonitoringPage } from '../features/monitor/MergedMonitoringPages'
import { ProbeMonitorPage } from '../features/probe/ProbeMonitorPage'
import type { Route } from './route'

// 已迁移为原生 React 的功能页。命中的路由在内容区直接渲染组件；
// 其余导航项继续由 LegacyFrame 以 iframe 承载旧页面。
export type NativePage = {
  // 归属的导航项 id，决定侧栏高亮与权限级别。
  navId: string
  matches: (path: string) => boolean
  render: (route: Route) => ReactNode
  // 面包屑在导航标题之后追加的层级，例如事件详情。
  crumbs?: (route: Route) => string[]
}

export const nativePages: NativePage[] = [
  {
    navId: 'error-monitor',
    matches: (path) => path === '/f/errmon/' || path === '/f/errmon/detail' || path === '/f/latmon/' || path === '/f/billingalert/',
    render: (route) => <ErrorMonitoringPage route={route} />,
    crumbs: (route) => (route.path === '/f/errmon/detail' ? ['事件详情'] : []),
  },
  { navId: 'balance-monitor', matches: (path) => path === '/f/userbalance/' || path === '/f/datasource/monitor', render: (route) => <BalanceMonitoringPage route={route} /> },
  { navId: 'probe-intelligence', matches: (path) => path === '/f/mhome/monitor', render: (route) => <ProbeMonitorPage route={route} /> },
  { navId: 'probe-availability', matches: (path) => path === '/f/mhome/monitor', render: (route) => <ProbeMonitorPage route={route} /> },
]

export function findNativePage(path: string, navId?: string) {
  return nativePages.find((page) => page.matches(path) && (!navId || page.navId === navId))
}
