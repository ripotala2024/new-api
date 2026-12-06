import type { ReactNode } from 'react'
import { AdminPage } from '../features/admin/AdminPage'
import { DingTalkAdminPage } from '../features/admin/DingTalkAdminPage'
import { AlertPage } from '../features/alert/AlertPage'
import { AnalyticsEmbedPage } from '../features/analytics/AnalyticsEmbedPage'
import { BenchmarkPage } from '../features/benchmark/BenchmarkPage'
import { ChannelPage } from '../features/channel/ChannelPage'
import { DatasourcePage, resolveDatasourceTab } from '../features/datasource/DatasourcePage'
import { LogSyncPage } from '../features/logsync/LogSyncPage'
import { ModelTestPage } from '../features/modeltest/ModelTestPage'
import { BalanceMonitoringPage, ErrorMonitoringPage } from '../features/monitor/MergedMonitoringPages'
import { ProbeMonitorPage } from '../features/probe/ProbeMonitorPage'
import { SqlTplPage } from '../features/sqltpl/SqlTplPage'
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

const datasourcePaths = new Set([
  '/f/datasource/',
  '/f/datasource/#operate',
  '/f/datasource/#upstream',
  '/f/datasource/#linked',
  '/f/datasource/#ops-linked',
  '/f/datasource/#monitor-sites',
  '/f/datasource/operate',
  '/f/datasource/upstream',
  '/f/datasource/linked',
  '/f/datasource/ops-linked',
  '/f/datasource/monitor-sites',
])

const datasourceTabTitles: Record<string, string> = {
  operate: '运营站点',
  upstream: '上游站点',
  linked: '关联系统',
  'ops-linked': '运维系统',
  'monitor-sites': '监控站点',
}

export const nativePages: NativePage[] = [
  { navId: 'error-monitor', matches: (path) => path === '/analytics/embed', render: (route) => <AnalyticsEmbedPage route={route} /> },
  { navId: 'analytics-overview', matches: (path) => path === '/analytics/embed', render: (route) => <AnalyticsEmbedPage route={route} /> },
  { navId: 'analytics-rank', matches: (path) => path === '/analytics/embed', render: (route) => <AnalyticsEmbedPage route={route} /> },
  { navId: 'analytics-bills', matches: (path) => path === '/analytics/embed', render: (route) => <AnalyticsEmbedPage route={route} /> },
  { navId: 'analytics-logs', matches: (path) => path === '/analytics/embed', render: (route) => <AnalyticsEmbedPage route={route} /> },
  { navId: 'analytics-error-governance', matches: (path) => path === '/analytics/embed', render: (route) => <AnalyticsEmbedPage route={route} /> },
  {
    navId: 'error-monitor',
    matches: (path) => path === '/f/errmon/' || path === '/f/errmon/detail' || path === '/f/latmon/' || path === '/f/billingalert/',
    render: (route) => <ErrorMonitoringPage route={route} />,
    crumbs: (route) => (route.path === '/f/errmon/detail' ? ['事件详情'] : []),
  },
  { navId: 'balance-monitor', matches: (path) => path === '/f/userbalance/' || path === '/f/datasource/monitor', render: (route) => <BalanceMonitoringPage route={route} /> },
  { navId: 'probe-intelligence', matches: (path) => path === '/f/mhome/monitor', render: (route) => <ProbeMonitorPage route={route} /> },
  { navId: 'probe-availability', matches: (path) => path === '/f/mhome/monitor', render: (route) => <ProbeMonitorPage route={route} /> },
  {
    navId: 'datasource',
    matches: (path) => datasourcePaths.has(path),
    render: (route) => <DatasourcePage route={route} />,
    crumbs: (route) => [datasourceTabTitles[resolveDatasourceTab(route.path)] || '运营站点'],
  },
  { navId: 'channel', matches: (path) => path === '/f/channel/', render: () => <ChannelPage /> },
  { navId: 'modeltest', matches: (path) => path === '/f/modeltest/', render: () => <ModelTestPage /> },
  { navId: 'benchmark', matches: (path) => path === '/f/benchmark/', render: () => <BenchmarkPage /> },
  { navId: 'logsync', matches: (path) => path === '/f/logsync/', render: () => <LogSyncPage /> },
  { navId: 'sqltpl', matches: (path) => path === '/f/sqltpl/', render: () => <SqlTplPage /> },
  { navId: 'alert', matches: (path) => path === '/f/alert/', render: () => <AlertPage /> },
  { navId: 'admin', matches: (path) => path === '/admin/', render: () => <AdminPage /> },
  { navId: 'dingtalk-admin', matches: (path) => path === '/admin/dingtalk', render: () => <DingTalkAdminPage /> },
]

export function findNativePage(path: string, navId?: string) {
  return nativePages.find((page) => page.matches(path) && (!navId || page.navId === navId))
}
