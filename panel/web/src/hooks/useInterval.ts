import { useEffect, useRef } from 'react'

/**
 * 定时执行回调的 hook，支持动态调整间隔。
 * interval 为 null 时暂停轮询。
 */
export function useInterval(callback: () => void, interval: number | null) {
  const savedCallback = useRef(callback)

  useEffect(() => {
    savedCallback.current = callback
  }, [callback])

  useEffect(() => {
    if (interval === null) return
    const id = setInterval(() => savedCallback.current(), interval)
    return () => clearInterval(id)
  }, [interval])
}
