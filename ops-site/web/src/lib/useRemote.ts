import { useCallback, useEffect, useRef, useState } from 'react'
import { useApp } from '../app/context'
import { describeError } from './api'

type RemoteOptions = {
  enabled?: boolean
  // 数据所属的范围（通常是站点）。范围变了且新请求失败时清掉旧数据，避免错误横幅下仍显示
  // 别的站点的数据（Feature Spec R-1）；同一范围内翻页、改筛选、刷新失败仍保留旧数据。
  scope?: string
  // 轮询间隔；页面不可见时跳过，重新可见时补拉一次。
  pollMs?: number
}

export type ReloadResult = { ok: true } | { ok: false; error: string }

export type Remote<T> = {
  data: T | undefined
  error: string
  // 首次加载且没有数据（显示骨架）。
  loading: boolean
  // 已有数据时的后台刷新（保留旧数据，显示轻量状态）。
  refreshing: boolean
  // 立即重新请求。被更新的请求取代时 ok=false 且 error 为空串。
  reload: () => Promise<ReloadResult>
  setData: (update: T | undefined | ((current: T | undefined) => T | undefined)) => void
}

// 页面数据加载（Feature Spec S-2 / E-1 / E-7）：
// - key 变化或顶栏「刷新」时重新请求，已有数据保留到新结果返回；
// - 只采用最后一次请求的结果，旧请求被中止或丢弃；
// - 失败时保留已有数据并给出错误文案；传了 scope 且范围已变（例如换了站点）时失败则清掉旧数据；
// - 会话失效不提示（请求层已跳转登录）。
export function useRemote<T>(key: string, load: (signal: AbortSignal) => Promise<T>, options: RemoteOptions = {}): Remote<T> {
  const { enabled = true, pollMs, scope } = options
  const { refreshToken } = useApp()
  const [data, setData] = useState<T | undefined>(undefined)
  const [error, setError] = useState('')
  const [pending, setPending] = useState(false)
  const loadRef = useRef(load)
  loadRef.current = load
  const scopeRef = useRef(scope)
  scopeRef.current = scope
  // 当前 data 所属的范围；与正在请求的范围不同说明换了站点等上层条件。
  const dataScopeRef = useRef<string | undefined>(undefined)
  const seq = useRef(0)
  const controller = useRef<AbortController | null>(null)

  const run = useCallback(async (): Promise<ReloadResult> => {
    controller.current?.abort()
    const current = new AbortController()
    controller.current = current
    seq.current += 1
    const id = seq.current
    const requestScope = scopeRef.current
    setPending(true)
    try {
      const result = await loadRef.current(current.signal)
      if (id !== seq.current) return { ok: false, error: '' }
      dataScopeRef.current = requestScope
      setData(result)
      setError('')
      return { ok: true }
    } catch (err) {
      if (id !== seq.current) return { ok: false, error: '' }
      const message = describeError(err)
      if (message) {
        setError(message)
        if (requestScope !== undefined && dataScopeRef.current !== requestScope) {
          dataScopeRef.current = undefined
          setData(undefined)
        }
      }
      return { ok: false, error: message }
    } finally {
      if (id === seq.current) setPending(false)
    }
  }, [])

  useEffect(() => {
    if (!enabled) return
    void run()
  }, [enabled, key, refreshToken, run])

  useEffect(() => () => controller.current?.abort(), [])

  useEffect(() => {
    if (!enabled || !pollMs) return
    let missed = false
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'hidden') {
        missed = true
        return
      }
      void run()
    }, pollMs)
    const onVisible = () => {
      if (document.visibilityState === 'visible' && missed) {
        missed = false
        void run()
      }
    }
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [enabled, pollMs, key, run])

  return {
    data,
    error,
    loading: pending && data === undefined,
    refreshing: pending && data !== undefined,
    reload: run,
    setData,
  }
}

// 写操作的提交状态：进行中禁止重复提交（E-7）。
export function useSubmitting() {
  const [busy, setBusy] = useState(false)
  const busyRef = useRef(false)
  const run = useCallback(async <R,>(action: () => Promise<R>): Promise<R | undefined> => {
    if (busyRef.current) return undefined
    busyRef.current = true
    setBusy(true)
    try {
      return await action()
    } finally {
      busyRef.current = false
      setBusy(false)
    }
  }, [])
  return { busy, run }
}
