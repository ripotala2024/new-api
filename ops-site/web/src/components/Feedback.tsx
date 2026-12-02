import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Icon } from './Icon'
import { ConfirmDialog } from './Overlay'
import { cx } from './ui'

// 原生页面的提示与二次确认入口，参数与默认值沿用旧页 window.OpsUI（shell-nav.js）：
// - toast(text, {type: 'ok' | 'err' | '', duration = 2200})，同一时刻只显示一条；
// - confirm 默认按危险操作处理（danger 未显式传 false 时为 true），返回 Promise<boolean>；
// - alert 为单按钮告知，标题默认「提示」，按钮「知道了」。
// 与旧实现的差别：确认框的 ESC 不再等同于取消，按铁律 11 只能点按钮关闭。

type ToastType = 'ok' | 'err' | ''

export type ConfirmOptions = {
  title?: string
  message?: ReactNode
  confirmText?: string
  cancelText?: string | null | false
  danger?: boolean
}

export type AlertOptions = {
  title?: string
  message?: ReactNode
  confirmText?: string
}

type Feedback = {
  toast: (text: string, options?: { type?: ToastType; duration?: number }) => void
  confirm: (options: string | ConfirmOptions) => Promise<boolean>
  alert: (options: string | AlertOptions) => Promise<void>
}

type PendingConfirm = {
  id: number
  title: string
  message: ReactNode
  confirmText: string
  cancelText: string | null
  danger: boolean
  resolve: (ok: boolean) => void
}

const FeedbackContext = createContext<Feedback | null>(null)

export function useFeedback() {
  const value = useContext(FeedbackContext)
  if (!value) throw new Error('useFeedback must be used inside <FeedbackProvider>')
  return value
}

export function FeedbackProvider({ children }: { children: ReactNode }) {
  const [toastState, setToastState] = useState<{ id: number; text: string; type: ToastType } | null>(null)
  const [queue, setQueue] = useState<PendingConfirm[]>([])
  const toastTimer = useRef<number | undefined>(undefined)
  const seq = useRef(0)

  const toast = useCallback<Feedback['toast']>((text, options) => {
    seq.current += 1
    setToastState({ id: seq.current, text, type: options?.type ?? '' })
    window.clearTimeout(toastTimer.current)
    toastTimer.current = window.setTimeout(() => setToastState(null), options?.duration ?? 2200)
  }, [])

  useEffect(() => () => window.clearTimeout(toastTimer.current), [])

  const confirm = useCallback<Feedback['confirm']>((options) => {
    const cfg: ConfirmOptions = typeof options === 'string' ? { message: options } : options
    return new Promise<boolean>((resolve) => {
      seq.current += 1
      setQueue((current) => [
        ...current,
        {
          id: seq.current,
          title: cfg.title || '请确认',
          message: cfg.message ?? '',
          confirmText: cfg.confirmText || '确认',
          cancelText: cfg.cancelText === null || cfg.cancelText === false ? null : cfg.cancelText || '取消',
          danger: cfg.danger !== false,
          resolve,
        },
      ])
    })
  }, [])

  const alert = useCallback<Feedback['alert']>(
    (options) => {
      const cfg: AlertOptions = typeof options === 'string' ? { message: options } : options
      return confirm({
        title: cfg.title || '提示',
        message: cfg.message ?? '',
        confirmText: cfg.confirmText || '知道了',
        cancelText: null,
        danger: false,
      }).then(() => undefined)
    },
    [confirm],
  )

  const value = useMemo(() => ({ toast, confirm, alert }), [toast, confirm, alert])
  const current = queue[0]

  return (
    <FeedbackContext.Provider value={value}>
      {children}
      {current && (
        <ConfirmDialog
          key={current.id}
          title={current.title}
          message={current.message}
          confirmText={current.confirmText}
          cancelText={current.cancelText}
          danger={current.danger}
          onResult={(ok) => {
            current.resolve(ok)
            setQueue((items) => items.slice(1))
          }}
        />
      )}
      {toastState && (
        <div
          key={toastState.id}
          role="status"
          className={cx(
            'fixed right-4 bottom-20 z-[70] flex max-w-[calc(100vw-32px)] items-center gap-2 rounded-xl border px-4 py-3 text-sm shadow-lg md:bottom-5',
            toastState.type === 'err'
              ? 'border-rose-200 bg-rose-50 text-rose-800'
              : toastState.type === 'ok'
                ? 'border-emerald-200 bg-emerald-50 text-emerald-800'
                : 'border-line bg-white text-ink',
          )}
        >
          <Icon name={toastState.type === 'err' ? 'alert' : toastState.type === 'ok' ? 'check' : 'dot'} />
          <span className="break-words">{toastState.text}</span>
        </div>
      )}
    </FeedbackContext.Provider>
  )
}
