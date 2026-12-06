import type { NavGroup, NavItem } from './nav'

export const MINIAPP_MORE_PATH = '/miniapp/more'
export const MINIAPP_REAUTH_PATH = '/api/dingtalk/miniapp/reauth'

// Fixed product navigation, not a second permission system. All business paths
// come from the server's already permission-filtered navigation.
export const MINIAPP_PRIMARY = [
  { id: 'analytics-overview', label: '首页', title: '经营总览', icon: 'overview' },
  { id: 'error-monitor', label: '监控', title: '错误监控', icon: 'activity' },
  { id: 'balance-monitor', label: '余额', title: '余额监控', icon: 'wallet' },
  { id: 'analytics-logs', label: '分析', title: '分析', icon: 'rank' },
] as const

// The mobile analysis group is presentation only. Use only server-authorized paths.
export function mobileAnalysisItems(items: NavItem[]) {
  return ['analytics-logs', 'analytics-rank'].flatMap(id => {
    const item = items.find(item => item.id === id)
    return item ? [item] : []
  })
}

export function mobileAnalysisNavItem(items: NavItem[]): NavItem | undefined {
  const item = mobileAnalysisItems(items)[0]
  return item ? { ...item, id: 'analytics-logs', title: '分析' } : undefined
}

export function mobileAnalysisActiveId(activeId?: string) {
  return activeId === 'analytics-rank' ? 'analytics-logs' : activeId
}

export function miniappDefaultPath(items: NavItem[]) {
  return items.find(item => item.id === 'analytics-overview')?.path || MINIAPP_MORE_PATH
}

export function miniappTabs(items: NavItem[]) {
  return [
    ...MINIAPP_PRIMARY.map(tab => ({
      ...tab,
      path: tab.id === 'analytics-logs' ? mobileAnalysisNavItem(items)?.path || '' : items.find(item => item.id === tab.id)?.path || '',
      unavailable: '未授权',
    })),
    { id: 'assistant', label: '助手', title: '助手暂未开放', icon: 'assistant', path: '', unavailable: '暂未开放' } as const,
    { id: 'more', label: '更多', title: '更多', icon: 'more', path: MINIAPP_MORE_PATH, unavailable: '' } as const,
  ]
}

export function miniappActiveTab(activeId?: string) {
  const normalized = mobileAnalysisActiveId(activeId)
  return MINIAPP_PRIMARY.some(tab => tab.id === normalized) ? normalized : 'more'
}

export function miniappMoreGroups(groups: NavGroup[]) {
  const pinned = new Set<string>([...MINIAPP_PRIMARY.map(tab => tab.id), 'analytics-rank'])
  return groups.map(group => ({ ...group, items: group.items.filter(item => !pinned.has(item.id)) }))
    .filter(group => group.items.length > 0)
}
