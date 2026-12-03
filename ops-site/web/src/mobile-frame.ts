export function watchMobileFrame(frame: HTMLIFrameElement, body: HTMLElement, bottomNav: HTMLElement | null) {
  if (typeof ResizeObserver === 'undefined') return undefined

  const media = window.matchMedia('(max-width: 768px)')
  const viewport = window.visualViewport
  let request: number | undefined
  let needsMeasure = true
  const observer = new ResizeObserver(() => {
    needsMeasure = true
    scheduleLayout()
  })
  const modalObserver = new MutationObserver(syncScrollLock)

  function syncScrollLock() {
    // 滚动所有权在外层，沿用旧页对弹窗与筛选抽屉的开启状态。
    const locked = body.classList.contains('ops-modal-open') || body.classList.contains('ub-filter-open')
    frame.toggleAttribute('data-ops-overlay-open', locked)
  }

  function scheduleLayout() {
    if (request === undefined) request = requestAnimationFrame(layout)
  }

  function layout() {
    request = undefined
    if (needsMeasure) {
      needsMeasure = false
      // 正文不依赖 iframe 视口高度；只观察正文，避免把写入的高度当成新内容。
      const height = `${Math.max(body.offsetHeight, body.scrollHeight)}px`
      if (frame.style.height !== height) frame.style.height = height
    }

    // fixed 元素仍在 iframe 内；把定位范围限制在外层当前可见的部分。
    const bounds = frame.getBoundingClientRect()
    const nav = bottomNav?.getBoundingClientRect()
    const viewportTop = viewport?.offsetTop ?? 0
    const viewportBottom = viewportTop + (viewport?.height ?? window.innerHeight)
    const visibleBottom = nav?.height ? Math.min(viewportBottom, nav.top) : viewportBottom
    const top = `${Math.max(0, viewportTop - bounds.top)}px`
    const height = `${Math.max(0, Math.min(bounds.bottom, visibleBottom) - Math.max(bounds.top, viewportTop))}px`
    if (body.style.getPropertyValue('--ops-frame-visible-top') !== top) {
      body.style.setProperty('--ops-frame-visible-top', top)
    }
    if (body.style.getPropertyValue('--ops-frame-visible-height') !== height) {
      body.style.setProperty('--ops-frame-visible-height', height)
    }
  }

  function stopSizing() {
    observer.disconnect()
    modalObserver.disconnect()
    if (request !== undefined) cancelAnimationFrame(request)
    request = undefined
    window.removeEventListener('scroll', scheduleLayout)
    window.removeEventListener('resize', scheduleLayout)
    viewport?.removeEventListener('scroll', scheduleLayout)
    viewport?.removeEventListener('resize', scheduleLayout)
    body.classList.remove('ops-auto-size')
    body.style.removeProperty('--ops-frame-visible-top')
    body.style.removeProperty('--ops-frame-visible-height')
    frame.removeAttribute('data-ops-overlay-open')
    frame.style.height = ''
  }

  function syncMode() {
    if (!media.matches) {
      stopSizing()
      return
    }
    body.classList.add('ops-auto-size')
    needsMeasure = true
    observer.observe(body)
    modalObserver.observe(body, { attributes: true, attributeFilter: ['class'] })
    syncScrollLock()
    window.addEventListener('scroll', scheduleLayout, { passive: true })
    window.addEventListener('resize', scheduleLayout)
    viewport?.addEventListener('scroll', scheduleLayout, { passive: true })
    viewport?.addEventListener('resize', scheduleLayout)
    scheduleLayout()
  }

  syncMode()
  media.addEventListener('change', syncMode)
  return () => {
    stopSizing()
    media.removeEventListener('change', syncMode)
  }
}
