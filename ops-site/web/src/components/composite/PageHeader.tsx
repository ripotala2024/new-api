import type { ReactNode } from 'react';
import { Link } from '@tanstack/react-router';
import { ArrowLeft } from 'lucide-react';
import { cn } from '@/lib/utils';

type BackProp =
  | { to: string; onClick?: never }
  | { to?: never; onClick: () => void };

interface PageHeaderProps {
  title: ReactNode;
  subtitle?: ReactNode;
  back?: BackProp;
  actions?: ReactNode;
}

const BACK_BTN_CLASS =
  'mt-0.5 inline-flex h-8 w-8 items-center justify-center rounded-md border border-slate-200 text-slate-500 transition-colors hover:border-slate-300 hover:text-slate-900';

/**
 * 页头规范组件。统一标题/副标题/返回/右侧操作位四要素。
 *
 * back 二选一：
 * - { to: '/channel' } → router Link（适合"返回列表"语义）
 * - { onClick: () => router.history.back() } → button（适合"返回上一页"语义）
 */
export function PageHeader({ title, subtitle, back, actions }: PageHeaderProps) {
  return (
    <div className="mb-6 flex items-start justify-between gap-4">
      <div className="flex items-start gap-3">
        {back &&
          (back.to !== undefined ? (
            <Link to={back.to} aria-label="返回" className={cn(BACK_BTN_CLASS)}>
              <ArrowLeft className="h-4 w-4" aria-hidden="true" />
            </Link>
          ) : (
            <button
              type="button"
              aria-label="返回"
              onClick={back.onClick}
              className={cn(BACK_BTN_CLASS)}
            >
              <ArrowLeft className="h-4 w-4" aria-hidden="true" />
            </button>
          ))}
        <div>
          <h1 className="text-2xl font-bold text-slate-900">{title}</h1>
          {subtitle && <p className="mt-1 text-sm text-slate-500">{subtitle}</p>}
        </div>
      </div>
      {actions && <div className="flex items-center gap-2">{actions}</div>}
    </div>
  );
}
