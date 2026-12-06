import type { ReactNode } from 'react'
import { Icon, type IconName } from './Icon'

// 基础组件与分析站 main.tsx 中的 Btn/Panel/Badge/Input/Select/Empty/ErrorBanner/Loading/Metric
// 保持相同的类名组合，视觉上两站一致。

function cx(...parts: Array<string | false | null | undefined>) {
  return parts.filter(Boolean).join(' ')
}

type BtnVariant = 'default' | 'primary' | 'danger' | 'ghost'

const btnVariants: Record<BtnVariant, string> = {
  default: 'border border-line bg-white text-ink hover:bg-slate-50',
  primary: 'bg-accent text-white hover:bg-accent-hover',
  danger: 'border border-red-200 bg-red-50 text-red-700 hover:bg-red-100',
  ghost: 'text-muted hover:bg-slate-100 hover:text-ink',
}

export function Btn({
  children,
  onClick,
  variant = 'default',
  icon,
  type = 'button',
  disabled = false,
  size = 'md',
  title,
  className,
  ariaLabel,
}: {
  children?: ReactNode
  onClick?: () => void
  variant?: BtnVariant
  icon?: IconName
  type?: 'button' | 'submit'
  disabled?: boolean
  size?: 'md' | 'sm'
  title?: string
  className?: string
  ariaLabel?: string
}) {
  return (
    <button
      type={type}
      disabled={disabled}
      onClick={onClick}
      title={title}
      aria-label={ariaLabel}
      className={cx(
        'inline-flex shrink-0 items-center justify-center gap-2 rounded-lg font-medium whitespace-nowrap transition',
        size === 'sm' ? 'px-2.5 py-1.5 text-xs' : 'px-3.5 py-2 text-sm',
        btnVariants[variant],
        className,
      )}
    >
      {icon && <Icon name={icon} size={size === 'sm' ? 14 : 16} />}
      {children}
    </button>
  )
}

export function Panel({
  children,
  title,
  extra,
  className,
  bodyClassName,
}: {
  children?: ReactNode
  title?: ReactNode
  extra?: ReactNode
  className?: string
  bodyClassName?: string
}) {
  return (
    <section className={cx('rounded-xl border border-line bg-white shadow-[0_2px_7px_#132a4610]', className)}>
      {(title || extra) && (
        <header className="flex flex-wrap items-center justify-between gap-3 border-b border-line px-5 py-4">
          <h3 className="text-[15px] font-semibold">{title}</h3>
          {extra}
        </header>
      )}
      <div className={bodyClassName}>{children}</div>
    </section>
  )
}

export function PageHeader({
  title,
  description,
  eyebrow = 'Ops workspace',
  badge,
  extra,
}: {
  title: ReactNode
  description?: ReactNode
  eyebrow?: string
  badge?: ReactNode
  extra?: ReactNode
}) {
  return (
    <header className="flex flex-wrap items-start justify-between gap-3">
      <div className="min-w-0">
        <div className="mb-1 flex items-center gap-2">
          <span className="text-[10px] font-semibold tracking-widest text-accent uppercase">{eyebrow}</span>
          {badge}
        </div>
        <h1 className="text-[22px] font-semibold tracking-tight md:text-[27px]">{title}</h1>
        {description && <p className="mt-1.5 text-sm text-muted">{description}</p>}
      </div>
      {extra && <div className="flex flex-wrap items-center gap-2">{extra}</div>}
    </header>
  )
}

export type Tone = 'good' | 'warn' | 'bad' | 'info' | 'neutral'

const badgeTones: Record<Tone, string> = {
  good: 'bg-emerald-50 text-emerald-700',
  warn: 'bg-amber-50 text-amber-700',
  bad: 'bg-rose-50 text-rose-700',
  info: 'bg-sky-50 text-sky-700',
  neutral: 'bg-slate-100 text-slate-600',
}

export function Badge({ children, tone = 'neutral', className }: { children: ReactNode; tone?: Tone; className?: string }) {
  return (
    <span
      className={cx(
        'inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-xs font-medium whitespace-nowrap',
        badgeTones[tone],
        className,
      )}
    >
      {children}
    </span>
  )
}

export function Empty({ text = '暂无数据', icon = 'database' }: { text?: ReactNode; icon?: IconName }) {
  return (
    <div className="px-5 py-14 text-center text-muted">
      <div className="mx-auto mb-3 flex size-11 items-center justify-center rounded-xl bg-slate-100">
        <Icon name={icon} size={22} />
      </div>
      {text}
    </div>
  )
}

export function ErrorBanner({
  message,
  onRetry,
  onClose,
}: {
  message?: ReactNode
  onRetry?: () => void
  onClose?: () => void
}) {
  if (!message) return null
  return (
    <div role="alert" className="flex items-start gap-3 rounded-lg border border-rose-200 bg-rose-50 p-3 text-sm text-rose-800">
      <Icon name="alert" />
      <span className="min-w-0 flex-1 break-words">{message}</span>
      {onRetry && (
        <button type="button" className="shrink-0 font-medium text-rose-700 hover:underline" onClick={onRetry}>
          重试
        </button>
      )}
      {onClose && (
        <button type="button" aria-label="关闭错误" onClick={onClose}>
          <Icon name="close" />
        </button>
      )}
    </div>
  )
}

export function Loading({ text = '正在加载…' }: { text?: string }) {
  return (
    <div role="status" className="flex items-center justify-center gap-2 py-8 text-muted">
      <span className="size-4 animate-spin rounded-full border-2 border-slate-300 border-t-accent" />
      {text}
    </div>
  )
}

// 首次加载的骨架占位；刷新时页面保留旧数据，不再显示骨架。
export function Skeleton({ rows = 3, className }: { rows?: number; className?: string }) {
  return (
    <div className={cx('space-y-3 p-5', className)} aria-hidden="true">
      <div className="h-5 w-1/3 animate-pulse rounded bg-slate-100" />
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="h-4 animate-pulse rounded bg-slate-100" style={{ width: `${90 - i * 12}%` }} />
      ))}
    </div>
  )
}

export function Metric({
  label,
  value,
  unit,
  small,
  tone,
  onClick,
}: {
  label: ReactNode
  value: ReactNode
  unit?: ReactNode
  small?: ReactNode
  tone?: 'accent' | 'bad' | 'warn' | 'good'
  onClick?: () => void
}) {
  const valueColor =
    tone === 'accent' ? 'text-accent' : tone === 'bad' ? 'text-rose-600' : tone === 'warn' ? 'text-amber-600' : tone === 'good' ? 'text-emerald-600' : 'text-ink'
  const body = (
    <>
      <div className="text-xs font-medium text-muted">{label}</div>
      <div className={cx('num mt-3 text-2xl font-semibold tracking-tight', valueColor)}>
        {value}
        {unit && <span className="ml-1 text-xs font-normal text-muted">{unit}</span>}
      </div>
      {small && <div className="mt-2 text-xs text-muted">{small}</div>}
    </>
  )
  const base = 'kpi rounded-xl border border-line bg-white p-4 text-left shadow-[0_2px_6px_#132a4609]'
  if (onClick) {
    return (
      <button type="button" onClick={onClick} className={cx(base, 'w-full transition hover:border-accent/40')}>
        {body}
      </button>
    )
  }
  return <div className={base}>{body}</div>
}

// 分段切换（分析站日志分类条的样式），用于页内视图切换与移动端二级分段。
export function Segmented<T extends string>({
  value,
  options,
  onChange,
  className,
  ariaLabel,
}: {
  value: T
  options: ReadonlyArray<readonly [T, ReactNode]>
  onChange: (value: T) => void
  className?: string
  ariaLabel?: string
}) {
  return (
    <div role="tablist" aria-label={ariaLabel} className={cx('ops-segmented flex flex-wrap gap-1 rounded-lg border border-line bg-white p-1', className)}>
      {options.map(([key, label]) => (
        <button
          key={key}
          type="button"
          role="tab"
          aria-selected={value === key}
          onClick={() => onChange(key)}
          className={cx(
            'rounded-md px-4 py-2 text-sm font-medium transition',
            value === key ? 'bg-accent text-white' : 'text-muted hover:bg-slate-50',
          )}
        >
          {label}
        </button>
      ))}
    </div>
  )
}

const controlClass = 'w-full rounded-lg border border-line bg-white px-3 py-2.5 text-sm disabled:bg-slate-50 disabled:text-muted'

export function Field({ label, hint, error, children, className }: { label?: ReactNode; hint?: ReactNode; error?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <label className={cx('flex min-w-0 flex-col gap-1.5', className)}>
      {label && <span className="text-xs font-medium text-muted">{label}</span>}
      {children}
      {error ? <span className="text-xs text-rose-600">{error}</span> : hint ? <span className="text-xs text-muted">{hint}</span> : null}
    </label>
  )
}

export function Input({
  label,
  value,
  onChange,
  type = 'text',
  placeholder,
  min,
  max,
  step,
  disabled = false,
  hint,
  error,
  className,
  onEnter,
  inputMode,
  list,
}: {
  label?: ReactNode
  value: string | number | null | undefined
  onChange: (value: string) => void
  type?: string
  placeholder?: string
  min?: number | string
  max?: number | string
  step?: number | string
  disabled?: boolean
  hint?: ReactNode
  error?: ReactNode
  className?: string
  onEnter?: () => void
  inputMode?: 'text' | 'numeric' | 'decimal' | 'search'
  list?: string
}) {
  return (
    <Field label={label} hint={hint} error={error} className={className}>
      <input
        className={controlClass}
        type={type}
        value={value ?? ''}
        onChange={(event) => onChange(event.target.value)}
        onKeyDown={onEnter ? (event) => { if (event.key === 'Enter') onEnter() } : undefined}
        placeholder={placeholder}
        min={min}
        max={max}
        step={step}
        disabled={disabled}
        inputMode={inputMode}
        list={list}
        aria-invalid={error ? true : undefined}
      />
    </Field>
  )
}

export function Textarea({
  label,
  value,
  onChange,
  placeholder,
  rows = 3,
  disabled = false,
  hint,
  error,
  className,
}: {
  label?: ReactNode
  value: string
  onChange: (value: string) => void
  placeholder?: string
  rows?: number
  disabled?: boolean
  hint?: ReactNode
  error?: ReactNode
  className?: string
}) {
  return (
    <Field label={label} hint={hint} error={error} className={className}>
      <textarea
        className={cx(controlClass, 'resize-y')}
        value={value}
        rows={rows}
        onChange={(event) => onChange(event.target.value)}
        placeholder={placeholder}
        disabled={disabled}
      />
    </Field>
  )
}

export type SelectOption = readonly [value: string, label: ReactNode]

export function Select({
  label,
  value,
  onChange,
  options,
  disabled = false,
  className,
  ariaLabel,
}: {
  label?: ReactNode
  value: string
  onChange: (value: string) => void
  options: ReadonlyArray<SelectOption>
  disabled?: boolean
  className?: string
  ariaLabel?: string
}) {
  return (
    <Field label={label} className={className}>
      <select
        className={controlClass}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        disabled={disabled}
        aria-label={ariaLabel}
      >
        {options.map(([key, text]) => (
          <option key={key} value={key}>
            {text}
          </option>
        ))}
      </select>
    </Field>
  )
}

export function Switch({
  checked,
  onChange,
  disabled = false,
  label,
}: {
  checked: boolean
  onChange: (checked: boolean) => void
  disabled?: boolean
  label?: ReactNode
}) {
  return (
    <label className={cx('inline-flex min-h-10 items-center gap-2 text-sm', disabled ? 'cursor-not-allowed opacity-60' : 'cursor-pointer')}>
      <span className="relative inline-flex">
        <input
          type="checkbox"
          role="switch"
          className="peer sr-only"
          checked={checked}
          disabled={disabled}
          onChange={(event) => onChange(event.target.checked)}
        />
        <span className="h-5 w-9 rounded-full bg-slate-300 transition peer-checked:bg-accent peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-teal-600" />
        <span className="absolute top-0.5 left-0.5 size-4 rounded-full bg-white shadow transition peer-checked:translate-x-4" />
      </span>
      {label}
    </label>
  )
}

// 上一页 / 下一页分页。total 未知时只按 hasMore 判断下一页。
export function Pager({
  page,
  pageSize,
  total,
  hasMore,
  onChange,
  disabled = false,
  unit = '条',
}: {
  page: number
  pageSize: number
  total?: number
  hasMore?: boolean
  onChange: (page: number) => void
  disabled?: boolean
  unit?: string
}) {
  const pages = total === undefined ? undefined : Math.max(1, Math.ceil(total / pageSize))
  const canNext = pages === undefined ? Boolean(hasMore) : page < pages
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 px-5 py-3 text-xs text-muted">
      <span>
        {total !== undefined ? `共 ${total} ${unit} · ` : ''}第 {page}
        {pages !== undefined ? ` / ${pages}` : ''} 页
      </span>
      <div className="flex gap-2">
        <Btn size="sm" icon="back" disabled={disabled || page <= 1} onClick={() => onChange(page - 1)}>
          上一页
        </Btn>
        <Btn size="sm" disabled={disabled || !canNext} onClick={() => onChange(page + 1)}>
          下一页
          <Icon name="arrow" size={14} />
        </Btn>
      </div>
    </div>
  )
}

// 页面顶部的筛选条容器：PC 横排，窄屏自动换行。
export function FilterBar({ children, actions }: { children: ReactNode; actions?: ReactNode }) {
  return (
    <div className="rounded-xl border border-line bg-white p-4 shadow-[0_2px_7px_#132a4610]">
      <div className="grid grid-cols-1 items-end gap-3 sm:grid-cols-2 lg:grid-cols-4 xl:grid-cols-6">
        {children}
        {actions && <div className="flex flex-wrap items-end gap-2 sm:col-span-2 lg:col-span-1">{actions}</div>}
      </div>
    </div>
  )
}

export { cx }
