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

export const linkedViewPath = '/f/datasource/view'

// 移动端底部入口优先取这几个高频页面（与迁移前外壳一致）。
export const preferredMobileIds = ['dashboard', 'errmon', 'datasource-monitor', 'userbalance']

// datasource 可见时注入「关联系统」「运维系统」两个承载页入口（迁移前外壳的同名逻辑）。
export function normalizeGroups(data: NavGroup[]) {
  const nextGroups = Array.isArray(data)
    ? data.map((group) => ({ ...group, items: [...(group.items || [])] }))
    : []
  const hasDatasource = nextGroups.some((group) => group.items.some((item) => item.id === 'datasource'))
  if (!hasDatasource) return nextGroups

  const portalItems: NavItem[] = [
    { id: 'linked-sites', title: '关联系统', path: linkedViewPath },
    { id: 'ops-sites', title: '运维系统', path: '/f/datasource/#ops-linked' },
  ]
  let opsGroup = nextGroups.find((group) => group.group === '运维')
  if (!opsGroup) {
    opsGroup = { group: '运维', order: 5, items: [] }
    nextGroups.push(opsGroup)
  }
  for (const item of portalItems) {
    const index = opsGroup.items.findIndex((existing) => existing.id === item.id)
    if (index < 0) {
      opsGroup.items.push(item)
    } else if (item.id === 'linked-sites') {
      opsGroup.items[index] = { ...opsGroup.items[index], path: linkedViewPath }
    }
  }
  return nextGroups
}

export function isSuperAdmin(groups: NavGroup[]) {
  return groups.some((group) => group.items.some((item) => item.id === 'admin'))
}
