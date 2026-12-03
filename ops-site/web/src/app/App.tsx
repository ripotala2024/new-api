import { AnalyticsEmbedPage } from '../features/analytics/AnalyticsEmbedPage'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { FeedbackProvider } from '../components/Feedback'
import { Icon } from '../components/Icon'
import { Btn, cx } from '../components/ui'
import { redirectToLogin } from '../lib/api'
import { AppContext, type AppContextValue } from './context'
import { LegacyFrame, type LinkedFrame } from './LegacyFrame'
import { MobileTabbar, Sidebar } from './Navigation'
import { isSuperAdmin, linkedViewPath, normalizeGroups, preferredMobileIds, type LinkedSite, type MeInfo, type NavGroup, type NavItem } from './nav'
import { findNativePage } from './pages'
import { decodeRoute, parseRoute, routeHash, type Route } from './route'

const keepaliveIntervalMs = 5 * 60 * 1000

function matchNavItem(items: NavItem[], route: Route, hasLinkedSites: boolean, hasOpsSites: boolean) {
  if (route.path === linkedViewPath) {
    const existing = items.find((item) => item.id === 'linked-sites')
    if (existing) return existing
    if (hasLinkedSites) return { id: 'linked-sites', title: '关联系统', path: linkedViewPath, level: 'read' }
  }
  if (route.path === '/f/datasource/ops-view') {
    const existing = items.find((item) => item.id === 'ops-sites')
    if (existing) return existing
    if (hasOpsSites) return { id: 'ops-sites', title: '运维系统', path: '/f/datasource/ops-view', level: 'read' }
  }
  let nativeId: string | undefined
  if (route.path === '/f/mhome/monitor') {
    nativeId = route.query.get('kind') === 'availability' ? 'probe-availability' : 'probe-intelligence'
  } else if (route.path === '/analytics/embed') {
    const page = route.query.get('page')
    nativeId =
      page === 'rank'
        ? 'analytics-rank'
        : page === 'bills'
          ? 'analytics-bills'
          : page === 'logs'
            ? 'analytics-logs'
            : 'analytics-overview'
  }
  const native = findNativePage(route.path, nativeId)
  if (native) return items.find((item) => item.id === native.navId)
  return items.find((item) => item.path === route.raw)
}

// 会话保活：每 5 分钟及页面重新可见时调用；失效时带回跳地址进入登录页。
function useSessionKeepalive() {
  useEffect(() => {
    let checking = false
    const keepalive = () => {
      if (checking || document.visibilityState === 'hidden') return
      checking = true
      void fetch('/api/session/keepalive', { credentials: 'same-origin', cache: 'no-store' })
        .then((response) => {
          if (response.status === 401) redirectToLogin()
        })
        .catch(() => undefined)
        .finally(() => {
          checking = false
        })
    }
    keepalive()
    const timer = window.setInterval(keepalive, keepaliveIntervalMs)
    const onVisibilityChange = () => {
      if (document.visibilityState === 'visible') keepalive()
    }
    document.addEventListener('visibilitychange', onVisibilityChange)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', onVisibilityChange)
    }
  }, [])
}

export function App() {
  const [groups, setGroups] = useState<NavGroup[]>([])
  const [me, setMe] = useState<MeInfo | null>(null)
  const [rawRoute, setRawRoute] = useState(() => decodeRoute())
  const [navLoading, setNavLoading] = useState(true)
  const [navError, setNavError] = useState('')
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [loggingOut, setLoggingOut] = useState(false)
  const [linkedSites, setLinkedSites] = useState<LinkedSite[]>([])
  const [refreshToken, setRefreshToken] = useState(0)
  const [frameReload, setFrameReload] = useState(0)
  const frameRef = useRef<HTMLIFrameElement>(null)
  const bottomNavRef = useRef<HTMLElement>(null)

  useSessionKeepalive()

  const items = useMemo(() => groups.flatMap((group) => group.items || []), [groups])
  const hasLinkedSites = Boolean(me?.has_linked_sites)
  const hasOpsSites = Boolean(me?.has_ops_sites) || items.some((item) => item.id === 'ops-sites')
  const requestedRoute = useMemo(() => parseRoute(rawRoute), [rawRoute])
  const matchedItem = matchNavItem(items, requestedRoute, hasLinkedSites, hasOpsSites)
  // hash 为空或不可访问时落到第一个可访问的导航项；若仅分配了关联系统则直接进入关联系统视图。
  const fallbackLinkedItem = useMemo<NavItem | undefined>(
    () => (hasLinkedSites ? { id: 'linked-sites', title: '关联系统', path: linkedViewPath, level: 'read' } : undefined),
    [hasLinkedSites],
  )
  const activeItem = matchedItem || items[0] || fallbackLinkedItem
  const route = matchedItem || !activeItem ? requestedRoute : parseRoute(activeItem.path)
  const nativeCandidate = activeItem ? findNativePage(route.path, activeItem.id) : undefined
  const nativePage = nativeCandidate && nativeCandidate.navId === activeItem?.id ? nativeCandidate : undefined
  const analyticsActive = !!nativePage && route.path === '/analytics/embed'
  const hasAnalytics = items.some(item => ['analytics-overview','analytics-rank','analytics-logs','analytics-bills'].includes(item.id))

  const isLinkedView = activeItem?.id === 'linked-sites'
  const showLinkedTabs = hasLinkedSites && activeItem?.id !== 'ops-sites' && linkedSites.length > 0
  const requestedSite = isLinkedView ? route.query.get('id') ?? '' : ''
  const selectedSite = isLinkedView ? requestedSite || String(linkedSites[0]?.id ?? '') : ''
  const superAdmin = me ? me.is_super_admin : isSuperAdmin(groups)

  const navigate = useCallback((path: string) => {
    const hash = routeHash(path)
    if (window.location.hash !== hash) window.history.pushState({}, '', hash)
    setRawRoute(path)
    setDrawerOpen(false)
  }, [])

  // 无效 hash 被替换为实际打开的页面，后退键不会回到无效地址。
  useEffect(() => {
    if (!matchedItem && activeItem) {
      window.history.replaceState({}, '', routeHash(activeItem.path))
      setRawRoute(activeItem.path)
    }
  }, [matchedItem, activeItem])

  useEffect(() => {
    document.title = activeItem ? `${activeItem.title} · 运管平台` : '运管平台'
  }, [activeItem])

  const loadLinkedSites = useCallback(
    async (signal?: AbortSignal) => {
      if (!hasLinkedSites) {
        setLinkedSites([])
        return
      }
      try {
        const res = await fetch('/f/datasource/api/linked/sites?category=linked', { credentials: 'same-origin', signal })
        const data = res.ok && !res.redirected ? ((await res.json()) as { sites?: LinkedSite[] }) : {}
        if (!signal?.aborted) {
          setLinkedSites(Array.isArray(data.sites) ? data.sites.filter((site) => site.enabled !== false) : [])
        }
      } catch {
        if (!signal?.aborted) setLinkedSites([])
      }
    },
    [hasLinkedSites],
  )

  useEffect(() => {
    const controller = new AbortController()
    void loadLinkedSites(controller.signal)
    return () => controller.abort()
  }, [loadLinkedSites, activeItem?.id])

  const loadNavigation = useCallback(async () => {
    setNavLoading(true)
    setNavError('')
    try {
      const [navResp, meResp] = await Promise.all([
        fetch('/api/nav', { credentials: 'same-origin' }),
        fetch('/api/me', { credentials: 'same-origin' }),
      ])
      if (navResp.status === 401 || navResp.redirected || meResp.status === 401 || meResp.redirected) {
        redirectToLogin()
        return
      }
      if (!navResp.ok) throw new Error(`导航接口返回 ${navResp.status}`)
      const navData = (await navResp.json()) as NavGroup[]
      const meData = meResp.ok ? ((await meResp.json()) as MeInfo) : null
      setGroups(normalizeGroups(navData))
      setMe(meData)
    } catch (error) {
      setNavError(error instanceof Error ? error.message : '导航加载失败')
    } finally {
      setNavLoading(false)
    }
  }, [])

  useEffect(() => {
    void loadNavigation()
    const onRouteChange = () => setRawRoute(decodeRoute())
    window.addEventListener('hashchange', onRouteChange)
    window.addEventListener('popstate', onRouteChange)
    return () => {
      window.removeEventListener('hashchange', onRouteChange)
      window.removeEventListener('popstate', onRouteChange)
    }
  }, [loadNavigation])

  const mobileItems = useMemo(() => {
    const preferred = preferredMobileIds
      .map((id) => items.find((item) => item.id === id))
      .filter((item): item is NavItem => Boolean(item))
    return preferred.length >= 2 ? preferred.slice(0, 4) : items.slice(0, 4)
  }, [items])

  const levelOf = useCallback(
    (permId: string) => {
      const fromMe = me?.perms?.[permId]
      if (fromMe) return fromMe
      return items.find((item) => item.id === permId)?.level ?? ''
    },
    [me, items],
  )

  const contextValue = useMemo<AppContextValue>(
    () => ({ route, navigate, levelOf, me, refreshToken }),
    [route, navigate, levelOf, me, refreshToken],
  )

  function refreshContent() {
    if (nativePage) {
      setRefreshToken((value) => value + 1)
      return
    }
    if (isLinkedView) {
      const view = frameRef.current?.contentWindow as LinkedFrame | null
      if (view?.location.pathname === linkedViewPath) view.OPS_REFRESH_ACTIVE?.()
      void loadLinkedSites()
      return
    }
    setFrameReload((value) => value + 1)
  }

  function logout() {
    setLoggingOut(true)
    try {
      window.localStorage.removeItem('ops-portal-sites:linked')
      window.localStorage.removeItem('ops-portal-sites:ops')
    } catch {
      // 隐私模式下忽略存储清理异常
    }
    fetch('/logout', { method: 'POST', credentials: 'same-origin' }).finally(() => window.location.assign('/login'))
  }

  if (navLoading && groups.length === 0 && !me) {
    return (
      <div className="flex min-h-screen items-center justify-center gap-2 bg-[#f3f6fa] text-sm text-muted">
        <span className="size-4 animate-spin rounded-full border-2 border-slate-300 border-t-accent" />
        正在加载运管平台…
      </div>
    )
  }

  if (navError && groups.length === 0) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-[#f3f6fa] p-6">
        <div className="w-full max-w-md rounded-xl border border-line bg-white p-6 text-center shadow-[0_2px_7px_#132a4610]">
          <div className="mx-auto mb-3 flex size-11 items-center justify-center rounded-xl bg-rose-50 text-rose-600">
            <Icon name="alert" size={22} />
          </div>
          <div className="text-base font-semibold">运管平台加载失败</div>
          <div className="mt-2 text-sm text-muted">{navError}</div>
          <Btn variant="primary" className="mt-5" onClick={() => void loadNavigation()}>
            重试
          </Btn>
        </div>
      </div>
    )
  }

  const crumbs = nativePage?.crumbs?.(route) ?? []

  return (
    <AppContext.Provider value={contextValue}>
      <FeedbackProvider>
        <div className="min-h-screen lg:flex">
          <Sidebar
            groups={groups}
            activeId={activeItem?.id}
            open={drawerOpen}
            superAdmin={superAdmin}
            me={me}
            onNavigate={(item) => navigate(item.path)}
            onLogout={logout}
          />
          {drawerOpen && (
            <button
              type="button"
              aria-label="关闭导航"
              className="fixed inset-0 z-30 bg-slate-900/40 lg:hidden"
              onClick={() => setDrawerOpen(false)}
            />
          )}

          <main className="flex min-h-screen min-w-0 flex-1 flex-col">
            <div className="sticky top-0 z-20 flex h-14 shrink-0 items-center gap-3 border-b border-line bg-white/95 px-3 backdrop-blur md:h-16 md:px-6">
              <button
                type="button"
                className="flex size-10 shrink-0 items-center justify-center rounded-lg text-slate-600 hover:bg-slate-100 lg:hidden"
                onClick={() => setDrawerOpen(true)}
                aria-label="打开导航"
              >
                <Icon name="menu" />
              </button>
              {(!isLinkedView || !showLinkedTabs) && (
                <nav aria-label="面包屑" className={cx('flex min-w-0 items-center gap-1 text-sm', showLinkedTabs ? 'max-w-[40%]' : 'flex-1')}>
                  <span className="hidden shrink-0 text-muted sm:inline">运管平台</span>
                  <span className="hidden px-1 text-muted sm:inline">/</span>
                  {crumbs.length ? (
                    <>
                      <button type="button" className="truncate text-muted hover:text-ink" onClick={() => activeItem && navigate(activeItem.path)}>
                        {activeItem?.title}
                      </button>
                      {crumbs.map((crumb) => (
                        <span key={crumb} className="flex min-w-0 items-center gap-1">
                          <span className="px-1 text-muted">/</span>
                          <span className="truncate font-medium">{crumb}</span>
                        </span>
                      ))}
                    </>
                  ) : (
                    <span className="truncate font-medium">{activeItem?.title || '运管平台'}</span>
                  )}
                </nav>
              )}
              {showLinkedTabs && (
                <nav className="scrollbar flex min-w-0 flex-1 gap-1.5 overflow-x-auto py-1" aria-label="关联系统">
                  {linkedSites.map((site) => {
                    const pressed = selectedSite === String(site.id)
                    return (
                      <button
                        key={site.id}
                        type="button"
                        aria-pressed={pressed}
                        onClick={() => navigate(`${linkedViewPath}?id=${encodeURIComponent(site.id)}`)}
                        className={cx(
                          'shrink-0 rounded-md border px-2.5 py-1.5 text-[13px] font-semibold whitespace-nowrap',
                          pressed ? 'border-accent bg-accent text-white' : 'border-line bg-white text-slate-600 hover:border-accent hover:text-accent',
                        )}
                      >
                        {site.icon && <span aria-hidden="true">{site.icon} </span>}
                        {site.name}
                      </button>
                    )
                  })}
                </nav>
              )}
              <div className="ml-auto flex shrink-0 items-center gap-2">
                <Btn icon="refresh" size="sm" onClick={refreshContent} title={isLinkedView ? '刷新当前站点' : '刷新当前页面'}>
                  <span className="hidden sm:inline">刷新</span>
                </Btn>
              </div>
            </div>

            {me && hasAnalytics && !loggingOut && (
              <div hidden={!analyticsActive} className="mx-auto w-full max-w-[1680px] min-w-0 flex-1 space-y-5 p-4 pb-20 md:p-6" key={me.username+':'+me.role_name+':'+me.is_super_admin}>
                <AnalyticsEmbedPage route={route} active={analyticsActive} />
              </div>
            )}
            {analyticsActive ? null : nativePage ? (
              <div className="mx-auto w-full max-w-[1680px] min-w-0 flex-1 space-y-5 p-4 pb-20 md:p-6">
                {nativePage.render(route)}
              </div>
            ) : activeItem ? (
              <section className="ops-frame relative min-h-0 flex-1 p-2 pb-16 md:p-4 md:pb-4">
                <LegacyFrame
                  key={`${activeItem.path}:${frameReload}`}
                  item={activeItem}
                  siteId={requestedSite}
                  frameRef={frameRef}
                  bottomNavRef={bottomNavRef}
                />
              </section>
            ) : (
              <div className="m-4 flex min-h-[calc(100vh-7rem)] items-center justify-center rounded-xl border border-line bg-white text-sm text-muted md:m-6">
                当前账号没有可访问的功能
              </div>
            )}

            <MobileTabbar items={mobileItems} activeId={activeItem?.id} navRef={bottomNavRef} onNavigate={(item) => navigate(item.path)} />
          </main>
        </div>
      </FeedbackProvider>
    </AppContext.Provider>
  )
}
