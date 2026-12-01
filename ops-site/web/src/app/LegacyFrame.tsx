import { useCallback, useEffect, useRef, useState, type RefObject, type SyntheticEvent } from 'react'
import { watchMobileFrame } from '../mobile-frame'
import { currentReturnPath } from '../lib/api'
import { linkedViewPath, type NavItem } from './nav'

export type LinkedFrame = Window & {
  OPS_SELECT_LINKED_SITE?: (id: string) => void
  OPS_REFRESH_ACTIVE?: () => boolean
}

// 外部页面与自带内层 iframe 的功能保持视口模式；普通同源页由外层滚动（mobile-frame.ts）。
function isViewportFrame(item: NavItem) {
  return (
    item.id === 'linked-sites' ||
    item.id === 'datasource' ||
    item.id === 'ops-sites' ||
    item.id === 'benchmark' ||
    item.id.startsWith('analytics-') ||
    item.path === '/f/mhome/monitor'
  )
}

// 迁移期兼容承载：未迁移的旧 Feature 页面在 iframe 中打开，行为与迁移前外壳的 FeatureFrame 相同。
export function LegacyFrame({
  item,
  siteId,
  frameRef,
  bottomNavRef,
}: {
  item: NavItem
  siteId: string
  frameRef: RefObject<HTMLIFrameElement | null>
  bottomNavRef: RefObject<HTMLElement | null>
}) {
  const isLinkedView = item.id === 'linked-sites'
  const viewport = isViewportFrame(item)
  // 站点切换只改变承载页内的 iframe 显隐，不重载整个承载页。
  const [source] = useState(() => (isLinkedView && siteId ? `${linkedViewPath}?id=${encodeURIComponent(siteId)}` : item.path))
  const [loading, setLoading] = useState(!isLinkedView)
  const cleanupFrameRef = useRef<(() => void) | undefined>(undefined)

  const syncSite = useCallback(() => {
    const view = frameRef.current?.contentWindow as LinkedFrame | null
    if (isLinkedView && view?.location.pathname === linkedViewPath) view.OPS_SELECT_LINKED_SITE?.(siteId)
  }, [frameRef, isLinkedView, siteId])

  useEffect(() => () => cleanupFrameRef.current?.(), [])

  const handleLoad = useCallback(
    (event: SyntheticEvent<HTMLIFrameElement>) => {
      setLoading(false)
      cleanupFrameRef.current?.()
      cleanupFrameRef.current = undefined
      const frame = event.currentTarget
      const doc = frame.contentDocument
      const framePath = doc?.location.pathname ?? ''
      if (framePath === '/login') {
        window.location.assign(`/login?expired=1&return=${encodeURIComponent(currentReturnPath())}`)
        return
      }
      // 旧页跳到已迁移页面时，服务端会重定向到 /app/，外壳被套进 iframe；改由顶层打开该地址。
      if (doc && framePath.startsWith('/app')) {
        // 目标与顶层地址相同（仅 hash 一致）时 assign 不会触发导航，改为重载外壳。
        if (doc.location.href === window.location.href) window.location.reload()
        else window.location.assign(doc.location.href)
        return
      }
      if (!viewport && doc?.compatMode === 'CSS1Compat' && doc.body?.classList.contains('ops-embed')) {
        cleanupFrameRef.current = watchMobileFrame(frame, doc.body, bottomNavRef.current)
      }
      if (doc) syncSite()
    },
    [bottomNavRef, syncSite, viewport],
  )

  useEffect(syncSite, [syncSite])

  return (
    <>
      {loading && (
        <div className="pointer-events-none absolute inset-2 z-10 overflow-hidden rounded-xl border border-line bg-white md:inset-4">
          <div className="h-12 animate-pulse border-b border-slate-100 bg-slate-50" />
          <div className="space-y-3 p-5">
            <div className="h-5 w-1/3 animate-pulse rounded bg-slate-100" />
            <div className="h-4 w-2/3 animate-pulse rounded bg-slate-100" />
            <div className="h-32 animate-pulse rounded-xl bg-slate-100" />
          </div>
        </div>
      )}
      <iframe
        ref={frameRef}
        title={item.title}
        src={source}
        onLoad={handleLoad}
        className="h-full min-h-[calc(100vh-7rem)] w-full rounded-xl border border-line bg-[#f3f6fa] md:min-h-[calc(100vh-6rem)]"
      />
    </>
  )
}
