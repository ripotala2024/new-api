import type { RefObject } from 'react'
import { Icon, navIcon } from '../components/Icon'
import { Btn, cx } from '../components/ui'
import { miniappActiveTab, miniappMoreGroups, miniappTabs } from './miniapp-nav'
import { linkedViewPath, type LinkedSite, type MeInfo, type NavGroup, type NavItem } from './nav'

export function MiniappTabbar({ items, errmonLevel, activeId, navRef, navigate }: {
  items: NavItem[]
  errmonLevel?: string
  activeId?: string
  navRef: RefObject<HTMLElement | null>
  navigate: (path: string) => void
}) {
  const active = miniappActiveTab(activeId)
  return (
    <nav ref={navRef} aria-label="钉钉工作台导航" data-testid="ding-miniapp-tabbar" className="ding-miniapp-tabbar">
      {miniappTabs(items, errmonLevel).map(tab => (
        <button key={tab.id} type="button"
          disabled={!tab.path}
          title={tab.path ? tab.title : tab.unavailable}
          aria-label={tab.path ? tab.title : tab.label + '：' + tab.unavailable}
          aria-current={tab.id === active ? 'page' : undefined}
          className={cx('ding-miniapp-tab', tab.id === active && 'is-active')}
          onClick={() => { if (tab.path) navigate(tab.path) }}>
          <Icon name={tab.icon} size={22} />
          <span>{tab.label}</span>
          {!tab.path && <span className="ding-miniapp-unavailable">{tab.unavailable}</span>}
        </button>
      ))}
    </nav>
  )
}

export function MiniappMore({ me, groups, linkedSites, navigate, reauthenticate }: {
  me: MeInfo
  groups: NavGroup[]
  linkedSites: LinkedSite[]
  navigate: (path: string) => void
  reauthenticate: () => void
}) {
  const visibleGroups = miniappMoreGroups(groups)
  return (
    <div data-testid="ding-miniapp-more" className="space-y-4">
      <section className="overflow-hidden rounded-xl border border-line bg-white">
        <div className="flex items-center gap-3 border-b border-line p-4">
          <div className="flex size-12 shrink-0 items-center justify-center rounded-xl bg-[#e6f4f1] text-accent"><Icon name="person" size={26} /></div>
          <div className="min-w-0 flex-1">
            <h1 className="truncate text-lg font-semibold text-ink">{me.real_name || me.username}</h1>
            <p className="mt-1 text-xs text-muted">钉钉免登 · 已绑定运管账号</p>
          </div>
          <Icon name="shield" size={20} className="shrink-0 text-accent" />
        </div>
        <dl className="grid grid-cols-[5rem_minmax(0,1fr)] gap-x-3 gap-y-3 px-4 py-4 text-sm">
          <dt className="text-muted">真实姓名</dt><dd className="break-words font-medium">{me.real_name || '未设置'}</dd>
          <dt className="text-muted">运管账号</dt><dd className="break-all font-medium">{me.username}</dd>
          <dt className="text-muted">当前角色</dt><dd className="break-words">{me.role_name || (me.is_super_admin ? '超级管理员' : '运维账号')}</dd>
        </dl>
      </section>
      {visibleGroups.map(group => (
        <section key={group.group} className="overflow-hidden rounded-xl border border-line bg-white">
          <h2 className="border-b border-line px-4 py-3 text-xs font-semibold text-muted">{group.group}</h2>
          <div className="divide-y divide-line">
            {group.items.map(item => (
              <button key={item.id} type="button" className="flex min-h-12 w-full items-center gap-3 px-4 py-3 text-left hover:bg-slate-50" onClick={() => navigate(item.path)}>
                <Icon name={navIcon(item.id)} size={19} className="shrink-0 text-accent" />
                <span className="min-w-0 flex-1 break-words font-medium">{item.title}</span>
                <span className="shrink-0 text-xs text-muted">{item.level === 'write' ? '可操作' : '可查看'}</span>
                <Icon name="chevron" className="shrink-0 text-muted" size={16} />
              </button>
            ))}
          </div>
        </section>
      ))}
      {linkedSites.length > 0 && (
        <section className="overflow-hidden rounded-xl border border-line bg-white">
          <h2 className="border-b border-line px-4 py-3 text-xs font-semibold text-muted">关联系统</h2>
          <div className="divide-y divide-line">
            {linkedSites.map(site => (
              <button key={site.id} type="button" className="flex min-h-12 w-full items-center gap-3 px-4 py-3 text-left hover:bg-slate-50" onClick={() => navigate(linkedViewPath + '?id=' + encodeURIComponent(site.id))}>
                <Icon name="link" size={19} className="shrink-0 text-accent" />
                <span className="min-w-0 flex-1 break-words font-medium">{site.name}</span>
                <Icon name="chevron" className="shrink-0 text-muted" size={16} />
              </button>
            ))}
          </div>
        </section>
      )}
      <div className="pb-2"><Btn className="w-full" icon="refresh" onClick={reauthenticate}>重新免登</Btn></div>
    </div>
  )
}
