import { useEffect, useRef, type MouseEvent, type ReactNode, type RefObject } from 'react'
import { createPortal } from 'react-dom'
import { Icon } from './Icon'
import { cx } from './ui'

// 弹层关闭策略（ops-site 铁律 11/12）：
// - display：纯展示的弹窗与抽屉，ESC 与点遮罩可关闭；
// - form：承载用户输入的表单弹窗，只能点「取消」或右上角关闭键；
// - confirm：确认框，ESC 与点遮罩都无效，只能点按钮。
export type DismissMode = 'display' | 'form' | 'confirm'

// 打开中的弹层栈：键盘事件只交给最上层，嵌套弹窗（表单里再弹确认框）互不干扰。
const overlayStack: symbol[] = []

const focusableSelector =
  'button:not([disabled]),a[href],input:not([disabled]),select:not([disabled]),textarea:not([disabled]),summary,[tabindex="0"]'

function useOverlayBehavior(panel: RefObject<HTMLElement | null>, mode: DismissMode, onDismiss: () => void, initialFocus?: RefObject<HTMLElement | null>) {
  const dismissRef = useRef(onDismiss)
  dismissRef.current = onDismiss

  useEffect(() => {
    const id = Symbol('overlay')
    overlayStack.push(id)
    const previous = document.activeElement as HTMLElement | null
    const overflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    const target = initialFocus?.current ?? panel.current?.querySelector<HTMLElement>(focusableSelector)
    target?.focus({ preventScroll: true })

    function onKeyDown(event: KeyboardEvent) {
      if (overlayStack[overlayStack.length - 1] !== id) return
      if (event.key === 'Escape') {
        event.preventDefault()
        if (mode === 'display') dismissRef.current()
        return
      }
      if (event.key !== 'Tab' || !panel.current) return
      const focusable = Array.from(panel.current.querySelectorAll<HTMLElement>(focusableSelector)).filter(
        (el) => el.getClientRects().length > 0,
      )
      if (!focusable.length) return
      const first = focusable[0]
      const last = focusable[focusable.length - 1]
      const inside = panel.current.contains(document.activeElement)
      if (event.shiftKey && (document.activeElement === first || !inside)) {
        event.preventDefault()
        last.focus()
      } else if (!event.shiftKey && (document.activeElement === last || !inside)) {
        event.preventDefault()
        first.focus()
      }
    }

    document.addEventListener('keydown', onKeyDown)
    return () => {
      document.removeEventListener('keydown', onKeyDown)
      overlayStack.splice(overlayStack.indexOf(id), 1)
      if (!overlayStack.length) document.body.style.overflow = overflow
      previous?.focus?.({ preventScroll: true })
    }
    // 打开期间关闭策略不变，只在挂载时绑定一次；回调经 dismissRef 取最新值。
  }, [])
}

function onBackdrop(mode: DismissMode, onDismiss: () => void) {
  return (event: MouseEvent) => {
    if (event.target !== event.currentTarget) return
    if (mode === 'display') onDismiss()
  }
}

export function Modal({
  title,
  children,
  footer,
  onClose,
  mode = 'form',
  size = 'md',
}: {
  title: ReactNode
  children: ReactNode
  footer?: ReactNode
  onClose: () => void
  mode?: Exclude<DismissMode, 'confirm'>
  size?: 'sm' | 'md' | 'lg' | 'xl'
}) {
  const panel = useRef<HTMLElement | null>(null)
  useOverlayBehavior(panel, mode, onClose)
  const width = size === 'sm' ? 'max-w-md' : size === 'lg' ? 'max-w-4xl' : size === 'xl' ? 'max-w-[min(96vw,1200px)]' : 'max-w-2xl'
  return createPortal(
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/50 p-2 sm:p-4" onMouseDown={onBackdrop(mode, onClose)}>
      <section
        ref={panel}
        role="dialog"
        aria-modal="true"
        aria-label={typeof title === 'string' ? title : undefined}
        className={cx('ops-viewport-modal flex max-h-[calc(100dvh-16px)] w-full flex-col overflow-hidden rounded-xl bg-white shadow-2xl sm:max-h-[90dvh]', width)}
      >
        <header className="flex shrink-0 items-center justify-between border-b border-line px-4 py-3 sm:px-6">
          <h3 className="min-w-0 break-words text-lg font-semibold">{title}</h3>
          <button type="button" aria-label="关闭" onClick={onClose} className="shrink-0 rounded p-2 hover:bg-slate-100">
            <Icon name="close" />
          </button>
        </header>
        <div className="ops-overlay-body min-h-0 flex-1 overflow-auto overscroll-contain p-4 sm:p-6">{children}</div>
        {footer && <footer className="flex shrink-0 flex-wrap justify-end gap-2 border-t border-line px-4 py-3 sm:px-6">{footer}</footer>}
      </section>
    </div>,
    document.body,
  )
}

export function Drawer({
  title,
  subtitle,
  children,
  onClose,
  width = 'max-w-3xl',
}: {
  title: ReactNode
  subtitle?: ReactNode
  children: ReactNode
  onClose: () => void
  width?: string
}) {
  const panel = useRef<HTMLElement | null>(null)
  useOverlayBehavior(panel, 'display', onClose)
  return createPortal(
    <div className="fixed inset-0 z-50 flex justify-end bg-slate-950/40" onMouseDown={onBackdrop('display', onClose)}>
      <section
        ref={panel}
        role="dialog"
        aria-modal="true"
        aria-label={typeof title === 'string' ? title : undefined}
        className={cx('flex h-full w-full flex-col bg-white shadow-2xl', width)}
      >
        <header className="flex shrink-0 items-start justify-between gap-3 border-b border-line px-4 py-3 sm:px-6">
          <div className="min-w-0">
            <h3 className="truncate text-lg font-semibold">{title}</h3>
            {subtitle && <div className="mt-0.5 truncate text-xs text-muted">{subtitle}</div>}
          </div>
          <button type="button" aria-label="关闭" onClick={onClose} className="shrink-0 rounded p-2 hover:bg-slate-100">
            <Icon name="close" />
          </button>
        </header>
        <div className="ops-overlay-body min-h-0 flex-1 overflow-auto overscroll-contain p-4 sm:p-6">{children}</div>
      </section>
    </div>,
    document.body,
  )
}

// 确认框外观：遮罩点击与 ESC 都被吞掉（铁律 11）。由 Feedback 提供 Promise 接口。
export function ConfirmDialog({
  title,
  message,
  confirmText,
  cancelText,
  danger,
  onResult,
}: {
  title: string
  message: ReactNode
  confirmText: string
  cancelText: string | null
  danger: boolean
  onResult: (ok: boolean) => void
}) {
  const panel = useRef<HTMLElement | null>(null)
  const okRef = useRef<HTMLButtonElement | null>(null)
  useOverlayBehavior(panel, 'confirm', () => undefined, okRef)
  return createPortal(
    <div className="fixed inset-0 z-[60] flex items-center justify-center bg-slate-950/50 p-4" onMouseDown={onBackdrop('confirm', () => undefined)}>
      <section ref={panel} role="alertdialog" aria-modal="true" aria-label={title} className="ops-viewport-confirm flex w-full max-w-md flex-col rounded-xl bg-white shadow-2xl">
        <div className="min-h-0 overflow-auto flex gap-3 px-5 pt-5">
          <div className={cx('flex size-9 shrink-0 items-center justify-center rounded-full', danger ? 'bg-rose-50 text-rose-600' : 'bg-teal-50 text-accent')}>
            <Icon name={danger ? 'alert' : 'check'} />
          </div>
          <div className="min-w-0 pt-1">
            <h3 className="font-semibold">{title}</h3>
            {message && <div className="mt-2 text-sm leading-relaxed break-words whitespace-pre-line text-muted">{message}</div>}
          </div>
        </div>
        <footer className="mt-5 flex shrink-0 flex-wrap justify-end gap-2 border-t border-line px-5 py-3">
          {cancelText !== null && (
            <button type="button" className="rounded-lg border border-line bg-white px-3.5 py-2 text-sm font-medium hover:bg-slate-50" onClick={() => onResult(false)}>
              {cancelText}
            </button>
          )}
          <button
            ref={okRef}
            type="button"
            className={cx(
              'rounded-lg px-3.5 py-2 text-sm font-medium text-white',
              danger ? 'bg-rose-600 hover:bg-rose-700' : 'bg-accent hover:bg-accent-hover',
            )}
            onClick={() => onResult(true)}
          >
            {confirmText}
          </button>
        </footer>
      </section>
    </div>,
    document.body,
  )
}
