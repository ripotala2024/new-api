import { cx } from '../../components/ui'

// 区块内的轻量错误：一行红字加「重试」，用于过滤栏辅助数据（站点、用户列表）与余额卡。
// 整页级的失败（KPI、排行）用 ErrorBanner。
export function InlineError({ message, onRetry, disabled = false, className }: { message?: string; onRetry: () => void; disabled?: boolean; className?: string }) {
  if (!message) return null
  return (
    <p role="alert" className={cx('flex flex-wrap items-start gap-x-3 gap-y-1 text-xs text-rose-600', className)}>
      <span className="min-w-0 break-words">{message}</span>
      <button type="button" className="shrink-0 font-medium text-accent hover:underline" disabled={disabled} onClick={onRetry}>
        重试
      </button>
    </p>
  )
}
