import type { ReactNode } from 'react';
import { cn } from '@/lib/utils';

interface StatCardProps {
  label: string;
  value: ReactNode;
  sub?: ReactNode;
  active?: boolean;
  onClick?: () => void;
}

export function StatCard({ label, value, sub, active, onClick }: StatCardProps) {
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
      <div className="mb-2 text-xs font-medium text-slate-600">{label}</div>
      <div className="text-[26px] font-bold leading-none text-slate-900">{value}</div>
      {sub && <div className="mt-1.5 text-xs text-slate-600">{sub}</div>}
    </div>
  );
}

export function StatCardGroup({ children }: { children: ReactNode }) {
  return <div className="grid grid-cols-2 gap-4 md:grid-cols-4">{children}</div>;
}
