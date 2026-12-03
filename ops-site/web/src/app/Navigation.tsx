import { Fragment, type RefObject } from 'react'
import { Icon, navIcon } from '../components/Icon'
import { cx } from '../components/ui'
import type { MeInfo, NavGroup, NavItem } from './nav'

// 侧栏：分析站的深色侧栏样式（bg-shell、teal 选中态与右侧竖条、分组小标题）。
export function Sidebar({
  groups,
  activeId,
  open,
  superAdmin,
  me,
  onNavigate,
  onLogout,
}: {
  groups: NavGroup[]
  activeId?: string
  open: boolean
  superAdmin: boolean
  me: MeInfo | null
  onNavigate: (item: NavItem) => void
  onLogout: () => void
}) {
  const displayName = superAdmin
    ? me?.real_name || '超级管理员'
    : me?.real_name || me?.username || '运维账号'
  const subLabel = superAdmin
    ? me?.username
      ? `超管 · ${me.username}`
      : '超级管理员'
    : [me?.role_name || '运维账号', me?.real_name && me?.username ? me.username : ''].filter(Boolean).join(' · ')
  return (
    <aside
      aria-label="主导航"
      className={cx(
        'fixed top-0 z-40 h-screen w-[236px] shrink-0 flex-col bg-shell text-slate-300 transition-transform lg:sticky lg:flex lg:translate-x-0',
        open ? 'flex translate-x-0' : 'hidden -translate-x-full',
      )}
    >
      <div className="flex items-center gap-3 px-5 py-6">
        <div className="rounded-lg bg-teal-600 p-2 text-white">
          <Icon name="overview" size={24} />
        </div>
        <div>
          <div className="text-[17px] font-semibold text-white">运管平台</div>
          <div className="text-[10px] tracking-widest text-slate-400">NEW API OPS</div>
        </div>
      </div>

      <nav className="scrollbar min-h-0 flex-1 space-y-1 overflow-y-auto px-3 pb-4">
        {groups.map((group, index) => (
          <Fragment key={group.group}>
            <div className={cx('px-3 pb-2 text-[10px] font-medium tracking-widest text-slate-500 uppercase', index > 0 && 'pt-5')}>
              {group.group}
            </div>
            {(group.items || []).map((item) => {
              const active = item.id === activeId
              return (
                <button
                  key={item.id}
                  type="button"
                  aria-current={active ? 'page' : undefined}
                  onClick={() => onNavigate(item)}
                  className={cx(
                    'flex w-full items-center gap-3 rounded-lg px-3 py-2.5 text-left',
                    active ? 'bg-shell-active font-medium text-teal-200' : 'hover:bg-slate-800',
                  )}
                >
                  <Icon name={navIcon(item.id)} />
                  <span className="truncate">{item.title}</span>
                  {active && <span className="ml-auto h-5 w-0.5 shrink-0 rounded bg-teal-400" />}
                </button>
              )
            })}
          </Fragment>
        ))}
      </nav>

      <div className="border-t border-slate-800 px-5 py-5">
        <div className="mb-3 flex items-start gap-2.5 text-xs text-slate-400">
          <Icon name="shield" size={16} className="mt-0.5 shrink-0 text-teal-400" />
          <div className="min-w-0">
            <div className="truncate font-medium text-slate-100">{displayName}</div>
            {subLabel && <div className="mt-0.5 truncate text-[11px] text-slate-400">{subLabel}</div>}
          </div>
        </div>
        <button type="button" onClick={onLogout} className="flex items-center gap-2 text-sm hover:text-white">
          <Icon name="logout" size={17} /> 退出登录
        </button>
      </div>
    </aside>
  )
}

// 窄屏底部入口（<768px），最多 4 项。
export function MobileTabbar({
  items,
  activeId,
  navRef,
  onNavigate,
}: {
  items: NavItem[]
  activeId?: string
  navRef: RefObject<HTMLElement | null>
  onNavigate: (item: NavItem) => void
}) {
  if (!items.length) return null
  return (
    <nav
      ref={navRef}
      aria-label="常用入口"
      className="fixed inset-x-0 bottom-0 z-20 grid h-14 border-t border-line bg-white md:hidden"
      style={{ gridTemplateColumns: `repeat(${items.length}, minmax(0, 1fr))` }}
    >
      {items.map((item) => (
        <button
          key={item.id}
          type="button"
          aria-current={item.id === activeId ? 'page' : undefined}
          className={cx('flex flex-col items-center justify-center gap-0.5 text-[10px]', item.id === activeId ? 'text-accent' : 'text-slate-400')}
          onClick={() => onNavigate(item)}
        >
          <Icon name={navIcon(item.id)} size={20} />
          <span className="max-w-full truncate px-1">{item.title}</span>
        </button>
      ))}
    </nav>
  )
}
