import { useSyncExternalStore } from 'react'

export function useMediaQuery(query: string) {
  return useSyncExternalStore(
    (onChange) => {
      const media = window.matchMedia(query)
      media.addEventListener('change', onChange)
      return () => media.removeEventListener('change', onChange)
    },
    () => window.matchMedia(query).matches,
    () => false,
  )
}

// 与 Tailwind md 断点一致：小于 768px 视为窄屏（表格改卡片、显示底部入口）。
export function useNarrow() {
  return useMediaQuery('(max-width: 767.98px)')
}
