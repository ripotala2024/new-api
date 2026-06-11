import type { ComponentType, ReactNode } from 'react';
import { cn } from '@/lib/utils';

type Tone = 'neutral' | 'success' | 'warning' | 'danger';

interface StatCardProps {
  label: string;
  value: ReactNode;
  sub?: ReactNode;
  // 可选图标徽章 + 语义色调（success/warning/danger 用于状态卡片）
  icon?: ComponentType<{ className?: string }>;
  tone?: Tone;
  active?: boolean;
  onClick?: () => void;
}

const toneCls: Record<Tone, string> = {
  neutral: 'text-slate-700 bg-slate-50',
  success: 'text-green-700 bg-green-50',
  warning: 'text-amber-700 bg-amber-50',
  danger: 'text-red-700 bg-red-50',
};

export function StatCard({ label, value, sub, icon: Icon, tone = 'neutral', active, onClick }: StatCardProps) {
  const clickable = typeof onClick === 'function';
  return (
    <div
      role={clickable ? 'button' : undefined}
      tabIndex={clickable ? 0 : undefined}
      aria-pressed={clickable ? !!active : undefined}
      onClick={onClick}
      onKeyDown={(e) => {
        if (clickable && (e.key === 'Enter' || e.key === ' ')) {
          e.preventDefault();
          onClick!();
        }
      }}
      className={cn(
        'rounded-xl border border-slate-200 bg-white px-5 py-[18px] transition-all',
        clickable && 'cursor-pointer select-none hover:-translate-y-px hover:border-blue-500 hover:shadow-md',
        active && 'border-blue-600 shadow-[0_0_0_3px_rgba(37,99,235,0.12)]',
      )}
    >
      <div className="mb-2 flex items-center gap-2">
        {Icon && (
          <span className={cn('rounded p-1.5', toneCls[tone])}>
            <Icon className="h-4 w-4" />
          </span>
        )}
        <span className="text-xs font-medium text-slate-600">{label}</span>
      </div>
      <div className="text-[26px] font-bold leading-none text-slate-900">{value}</div>
      {sub && <div className="mt-1.5 text-xs text-slate-600">{sub}</div>}
    </div>
  );
}

export function StatCardGroup({ children }: { children: ReactNode }) {
  return <div className="grid grid-cols-2 gap-4 md:grid-cols-4">{children}</div>;
}
