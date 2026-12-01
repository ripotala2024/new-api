import type { ReactNode } from 'react'
import { ChannelBalancePage } from '../features/channel-balance/ChannelBalancePage'
import { DashboardPage } from '../features/dashboard/DashboardPage'
import { ErrmonPage } from '../features/errmon/ErrmonPage'
import { LatmonPage } from '../features/latmon/LatmonPage'
import { UserBalancePage } from '../features/userbalance/UserBalancePage'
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
  { navId: 'dashboard', matches: (path) => path === '/f/dashboard/', render: () => <DashboardPage /> },
  {
    navId: 'errmon',
    // 列表与事件详情（钉钉告警链接 /f/errmon/detail?event=<id>）由同一组件渲染，返回列表时保留筛选。
    matches: (path) => path === '/f/errmon/' || path === '/f/errmon/detail',
    render: (route) => <ErrmonPage route={route} />,
    crumbs: (route) => (route.path === '/f/errmon/detail' ? ['事件详情'] : []),
  },
  // 延迟预警的钉钉告警链接带 ?event=<id>，打开对应事件的样本。
  { navId: 'latmon', matches: (path) => path === '/f/latmon/', render: (route) => <LatmonPage route={route} /> },
  { navId: 'userbalance', matches: (path) => path === '/f/userbalance/', render: () => <UserBalancePage /> },
  { navId: 'datasource-monitor', matches: (path) => path === '/f/datasource/monitor', render: () => <ChannelBalancePage /> },
]

export function findNativePage(path: string) {
  return nativePages.find((page) => page.matches(path))
}
