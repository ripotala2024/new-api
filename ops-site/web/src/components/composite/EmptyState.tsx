import { Inbox, AlertTriangle } from 'lucide-react';

interface EmptyStateProps {
  variant?: 'empty' | 'error';
  message: string;
  onRetry?: () => void;
}

export function EmptyState({ variant = 'empty', message, onRetry }: EmptyStateProps) {
  const Icon = variant === 'error' ? AlertTriangle : Inbox;
  return (
    <div className="flex flex-col items-center justify-center gap-3 py-16 text-slate-400">
      <Icon className="h-10 w-10" />
      <p className="text-sm">{message}</p>
      {onRetry && (
        <button
          onClick={onRetry}
          className="rounded-md border border-slate-200 px-3 py-1.5 text-sm text-blue-600 hover:bg-slate-50"
        >
          重试
        </button>
      )}
    </div>
  );
}
