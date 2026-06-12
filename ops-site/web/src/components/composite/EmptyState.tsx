import { Inbox, AlertTriangle } from 'lucide-react';

interface EmptyStateProps {
  variant?: 'empty' | 'error';
  message: string;
  onRetry?: () => void;
  // 空态行动指引：告诉用户「下一步去哪做什么」（如 去添加入口 / 新建规则）
  action?: { label: string; onClick: () => void };
}

export function EmptyState({ variant = 'empty', message, onRetry, action }: EmptyStateProps) {
  const Icon = variant === 'error' ? AlertTriangle : Inbox;
  return (
    <div className="flex flex-col items-center justify-center gap-3 py-16 text-slate-400">
      <Icon className="h-10 w-10" />
      <p className="max-w-md text-center text-sm">{message}</p>
      {onRetry && (
        <button
          onClick={onRetry}
          className="rounded-md border border-slate-200 px-3 py-1.5 text-sm text-blue-600 hover:bg-slate-50"
        >
          重试
        </button>
      )}
      {action && (
        <button
          onClick={action.onClick}
          className="rounded-md bg-blue-600 px-3 py-1.5 text-sm text-white hover:bg-blue-700"
        >
          {action.label}
        </button>
      )}
    </div>
  );
}
