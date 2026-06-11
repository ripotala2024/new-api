import type { ReactNode } from 'react';
import { cn } from '@/lib/utils';

export interface TabItem<T extends string = string> {
  id: T;
  label: string;
}

interface TabsProps<T extends string> {
  items: readonly TabItem<T>[];
  active: T;
  onChange: (id: T) => void;
  // 面板内容由调用方渲染（保留 aria 约定：面板用 id=`tabpanel-${id}` + aria-labelledby=`tab-${id}`）
  children?: ReactNode;
}

// 下划线式页签（原 modeltest SimpleTabs 抽象而来），无外部 UI 库依赖。
export function Tabs<T extends string>({ items, active, onChange, children }: TabsProps<T>) {
  return (
    <div>
      <div className="flex gap-1 border-b border-slate-200" role="tablist">
        {items.map(({ id, label }) => (
          <button
            key={id}
            type="button"
            role="tab"
            aria-selected={active === id}
            aria-controls={`tabpanel-${id}`}
            id={`tab-${id}`}
            className={cn(
              'px-4 py-2 text-sm font-medium transition-colors',
              active === id
                ? 'border-b-2 border-blue-600 text-blue-600'
                : 'text-slate-500 hover:text-slate-700',
            )}
            onClick={() => onChange(id)}
          >
            {label}
          </button>
        ))}
      </div>
      <div className="pt-4">{children}</div>
    </div>
  );
}
