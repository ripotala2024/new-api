// 导航数据：来自 /api/nav（server.go handleNav），按分组与权限过滤后的结果。

export type NavLevel = 'read' | 'write'

export type NavItem = {
  id: string
  title: string
  path: string
  level?: NavLevel | string
}

export type NavGroup = {
  group: string
  order: number
  items: NavItem[]
}

export type LinkedSite = { id: number; name: string; icon?: string; enabled?: boolean }

export type MeInfo = {
  username: string
  real_name: string
  role_name: string
  is_super_admin: boolean
  is_dingtalk_webview?: boolean
  perms: Record<string, string>
  has_linked_sites: boolean
  has_ops_sites: boolean
}

export const linkedViewPath = '/f/datasource/view'

// 移动端底部入口优先取这几个高频页面（与迁移前外壳一致）。
export const preferredMobileIds = ['analytics-overview', 'error-monitor', 'balance-monitor', 'analytics-logs', 'probe-intelligence']

// 旧入口仍保留路由和权限，便于历史链接与钉钉告警继续打开；顶层菜单统一收敛到
// analytics/native 的新入口，数据源设置内部仍保留关联系统、运维系统、监控站点 tab。
// 通知管理是统一入口，alert 不应再被客户端二次过滤。
const hiddenShellIds = new Set([
  'dashboard',
  'chquality',
  'logaggr',
  'errmon',
  'billingalert',
  'latmon',
  'tokenaggr',
  'userbalance',
  'datasource-monitor',
  'logdegrade',
])

export function normalizeGroups(data: NavGroup[]) {
  if (!Array.isArray(data)) return []
  const byGroup = new Map<string, NavGroup>()
  for (const group of data) {
    const items = (group.items || []).filter((item) => !hiddenShellIds.has(item.id))
    if (!items.length) continue
    const existing = byGroup.get(group.group)
    if (existing) {
      existing.items.push(...items)
      existing.order = Math.min(existing.order, group.order)
    } else {
      byGroup.set(group.group, { ...group, items: [...items] })
    }
  }
  return [...byGroup.values()].sort((left, right) => left.order - right.order)
}

export function isSuperAdmin(groups: NavGroup[]) {
  return groups.some((group) => group.items.some((item) => item.id === 'admin'))
}
