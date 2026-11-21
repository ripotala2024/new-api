import { useCallback, useEffect, useMemo, useState } from 'react'
import { createRoot } from 'react-dom/client'
import './styles.css'
import './legacy.css'

type NavItem = {
  id: string
  title: string
  path: string
  level?: 'read' | 'write' | string
}

type NavGroup = {
  group: string
  order: number
  items: NavItem[]
}

const preferredMobileIds = ['dashboard', 'errmon', 'datasource-monitor', 'userbalance']

function decodeRoute() {
  const value = window.location.hash.replace(/^#/, '')
  if (!value) return ''
  try {
    return decodeURIComponent(value)
  } catch {
    return value
  }
}

function routeHash(path: string) {
  return `#${encodeURIComponent(path)}`
}

function normalizeGroups(data: NavGroup[]) {
  const nextGroups = Array.isArray(data)
    ? data.map((group) => ({ ...group, items: [...(group.items || [])] }))
    : []
  const hasDatasource = nextGroups.some((group) => group.items.some((item) => item.id === 'datasource'))
  if (!hasDatasource) return nextGroups

  const portalItems: NavItem[] = [
    { id: 'linked-sites', title: '关联系统', path: '/f/datasource/#linked' },
    { id: 'ops-sites', title: '运维系统', path: '/f/datasource/#ops-linked' },
  ]
  let opsGroup = nextGroups.find((group) => group.group === '运维')
  if (!opsGroup) {
    opsGroup = { group: '运维', order: 5, items: [] }
    nextGroups.push(opsGroup)
  }
  for (const item of portalItems) {
    if (!opsGroup.items.some((existing) => existing.id === item.id)) {
      opsGroup.items.push(item)
    }
  }
  return nextGroups
}

function App() {
  const [groups, setGroups] = useState<NavGroup[]>([])
  const [activePath, setActivePath] = useState(() => decodeRoute())
  const [navLoading, setNavLoading] = useState(true)
  const [navError, setNavError] = useState('')
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [frameLoading, setFrameLoading] = useState(true)

  const items = useMemo(() => groups.flatMap((group) => group.items || []), [groups])
  const activeItem = items.find((item) => item.path === activePath) || items[0]

  const navigate = useCallback((path: string) => {
    const changed = window.location.hash !== routeHash(path)
    if (changed) {
      window.history.pushState({}, '', routeHash(path))
      setFrameLoading(true)
    }
    setActivePath(path)
    setDrawerOpen(false)
  }, [])

  const loadNavigation = useCallback(async () => {
    setNavLoading(true)
    setNavError('')
    try {
      const response = await fetch('/api/nav', { credentials: 'same-origin' })
      if (response.status === 401 || response.redirected) {
        window.location.assign('/login')
        return
      }
      if (!response.ok) throw new Error(`接口返回 ${response.status}`)
      const data = (await response.json()) as NavGroup[]
      const nextGroups = normalizeGroups(data)
      setGroups(nextGroups)
      const nextItems = nextGroups.flatMap((group) => group.items || [])
      const requested = decodeRoute()
      if (requested && nextItems.some((item) => item.path === requested)) {
        setActivePath(requested)
      } else if (nextItems[0]) {
        navigate(nextItems[0].path)
      }
    } catch (error) {
      setNavError(error instanceof Error ? error.message : '导航加载失败')
    } finally {
      setNavLoading(false)
    }
  }, [navigate])

  useEffect(() => {
    void loadNavigation()
    const onHashChange = () => {
      const nextPath = decodeRoute()
      if (nextPath) {
        setActivePath(nextPath)
        setFrameLoading(true)
      }
    }
    window.addEventListener('hashchange', onHashChange)
    window.addEventListener('popstate', onHashChange)
    return () => {
      window.removeEventListener('hashchange', onHashChange)
      window.removeEventListener('popstate', onHashChange)
    }
  }, [loadNavigation])

  const mobileItems = useMemo(() => {
    const preferred = preferredMobileIds
      .map((id) => items.find((item) => item.id === id))
      .filter((item): item is NavItem => Boolean(item))
    return preferred.length >= 2 ? preferred.slice(0, 4) : items.slice(0, 4)
  }, [items])

  const handleFrameLoad = useCallback((frame: HTMLIFrameElement) => {
    setFrameLoading(false)
    try {
      if (frame.contentWindow?.location.pathname === '/login') {
        window.location.assign('/login')
      }
    } catch {
      // External linked-site frames are intentionally opaque.
    }
  }, [])

  if (navLoading && groups.length === 0) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-ops-bg text-sm text-ops-muted">
        正在加载运管平台…
      </div>
    )
  }

  if (navError && groups.length === 0) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-ops-bg p-6">
        <div className="w-full max-w-md rounded-2xl border border-ops-border bg-ops-surface p-6 text-center shadow-sm">
          <div className="text-base font-semibold text-ops-strong">运管平台加载失败</div>
          <div className="mt-2 text-sm text-ops-muted">{navError}</div>
          <button
            type="button"
            className="mt-5 rounded-lg bg-ops-accent px-4 py-2 text-sm font-medium text-white hover:bg-ops-accent-hover"
            onClick={() => void loadNavigation()}
          >
            重试
          </button>
        </div>
      </div>
    )
  }

  return (
    <div className="flex min-h-screen bg-ops-bg text-slate-800">
      {drawerOpen && (
        <button
          type="button"
          aria-label="关闭导航"
          className="fixed inset-0 z-30 bg-slate-950/40 md:hidden"
          onClick={() => setDrawerOpen(false)}
        />
      )}

      <aside
        className={`fixed inset-y-0 left-0 z-40 flex w-60 -translate-x-full flex-col border-r border-ops-border bg-ops-surface transition-transform md:relative md:translate-x-0 ${drawerOpen ? 'translate-x-0' : ''}`}
      >
        <div className="flex items-center gap-3 border-b border-ops-border px-5 py-4">
          <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-gradient-to-br from-blue-600 to-blue-700 text-sm font-bold text-white">
            运
          </div>
          <div>
            <div className="text-sm font-semibold text-ops-strong">运管平台</div>
            <div className="mt-0.5 text-[11px] text-ops-muted">ops-site</div>
          </div>
        </div>

        <nav className="min-h-0 flex-1 overflow-y-auto px-2 py-3">
          {groups.map((group) => (
            <div key={group.group} className="mb-4">
              <div className="px-3 pb-1 pt-2 text-[11px] font-semibold tracking-wide text-slate-400">
                {group.group}
              </div>
              <div className="space-y-1">
                {(group.items || []).map((item) => (
                  <button
                    key={item.id}
                    type="button"
                    className={`flex w-full items-center gap-2 rounded-lg px-3 py-2.5 text-left text-sm transition ${activeItem?.id === item.id ? 'bg-blue-50 font-medium text-blue-600' : 'text-slate-600 hover:bg-slate-50 hover:text-slate-900'}`}
                    onClick={() => navigate(item.path)}
                  >
                    <span className="w-5 text-center text-sm">{iconFor(item.id)}</span>
                    <span className="truncate">{item.title}</span>
                  </button>
                ))}
              </div>
            </div>
          ))}
        </nav>

        <div className="border-t border-ops-border p-3">
          <button
            type="button"
            className="w-full rounded-lg px-3 py-2 text-sm text-slate-500 hover:bg-red-50 hover:text-red-600"
            onClick={() => {
              fetch('/logout', { method: 'POST', credentials: 'same-origin' }).finally(() => window.location.assign('/login'))
            }}
          >
            退出登录
          </button>
        </div>
      </aside>

      <main className="flex min-h-screen min-w-0 flex-1 flex-col">
        <header className="flex h-14 shrink-0 items-center gap-3 border-b border-ops-border bg-ops-surface px-3 md:h-16 md:px-6">
          <button
            type="button"
            aria-label="打开导航"
            className="flex h-10 w-10 items-center justify-center rounded-lg text-xl text-slate-600 hover:bg-slate-100 md:hidden"
            onClick={() => setDrawerOpen(true)}
          >
            ☰
          </button>
          <div className="min-w-0 flex-1 truncate text-base font-semibold text-ops-strong">
            {activeItem?.title || '运管平台'}
          </div>
          <div className="hidden text-xs text-ops-muted sm:block">{navError || '运行正常'}</div>
          <div className="flex h-8 w-8 items-center justify-center rounded-full bg-gradient-to-br from-blue-600 to-violet-600 text-xs font-semibold text-white">
            OP
          </div>
        </header>

        <section className="ops-frame relative min-h-0 flex-1 p-2 pb-16 md:p-4 md:pb-4">
          {frameLoading && (
            <div className="pointer-events-none absolute inset-2 z-10 overflow-hidden rounded-xl border border-ops-border bg-ops-surface md:inset-4">
              <div className="h-12 animate-pulse border-b border-slate-100 bg-slate-50" />
              <div className="space-y-3 p-5">
                <div className="h-5 w-1/3 animate-pulse rounded bg-slate-100" />
                <div className="h-4 w-2/3 animate-pulse rounded bg-slate-100" />
                <div className="h-32 animate-pulse rounded-xl bg-slate-100" />
              </div>
            </div>
          )}
          {activeItem ? (
            <iframe
              key={activeItem.path}
              title={activeItem.title}
              src={activeItem.path}
              onLoad={(event) => handleFrameLoad(event.currentTarget)}
              className="h-full min-h-[calc(100vh-7rem)] w-full rounded-xl border border-ops-border bg-ops-bg md:min-h-[calc(100vh-6rem)]"
            />
          ) : (
            <div className="flex h-full min-h-[calc(100vh-7rem)] items-center justify-center rounded-xl border border-ops-border bg-ops-surface text-sm text-ops-muted">
              当前账号没有可访问的功能
            </div>
          )}
        </section>

        <nav className="fixed inset-x-0 bottom-0 z-20 grid h-14 grid-cols-4 border-t border-ops-border bg-ops-surface md:hidden">
          {mobileItems.map((item) => (
            <button
              type="button"
              key={item.id}
              className={`flex flex-col items-center justify-center gap-0.5 text-[10px] ${activeItem?.id === item.id ? 'text-blue-600' : 'text-slate-400'}`}
              onClick={() => navigate(item.path)}
            >
              <span className="text-lg leading-none">{iconFor(item.id)}</span>
              <span>{item.title}</span>
            </button>
          ))}
        </nav>
      </main>
    </div>
  )
}

function iconFor(id: string) {
  const icons: Record<string, string> = {
    dashboard: '📊',
    channel: '🔌',
    logaggr: '📥',
    userbalance: '💰',
    errmon: '⚠️',
    latmon: '⏱',
    datasource: '🗄️',
    'datasource-monitor': '💳',
    modeltest: '🧪',
    alert: '🔔',
    benchmark: '⚡',
    admin: '🛡️',
  }
  return icons[id] || '•'
}

createRoot(document.getElementById('root')!).render(<App />)
