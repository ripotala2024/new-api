import type { ReactNode } from 'react';
import { cn } from '@/lib/utils';

interface Opt { label: string; value: string; }
interface TabGroup { options: Opt[]; value: string; onChange: (v: string) => void; }
interface SelectGroup { options: Opt[]; value: string; onChange: (v: string) => void; placeholder?: string; }

interface FilterBarProps {
  search?: { value: string; onChange: (v: string) => void; placeholder?: string };
  tabs?: TabGroup[];
  selects?: SelectGroup[];
  children?: ReactNode;
}

export function FilterBar({ search, tabs, selects, children }: FilterBarProps) {
  return (
    <div className="flex flex-wrap items-center gap-3 rounded-xl border border-slate-200 bg-white px-5 py-3.5">
      {search && (
        <input
          value={search.value}
          onChange={(e) => search.onChange(e.target.value)}
          placeholder={search.placeholder}
          className="w-[220px] rounded-lg border border-slate-200 bg-slate-50 px-3 py-1.5 text-sm outline-none focus:border-blue-500"
        />
      )}
      {tabs?.map((g, gi) => (
        <div key={gi} className="flex gap-1">
          {g.options.map((o) => (
            <button
              key={o.value}
              onClick={() => g.onChange(o.value)}
              className={cn(
                'rounded-md border px-3 py-1 text-sm transition-colors',
                g.value === o.value
                  ? 'border-blue-600 bg-blue-600 text-white'
                  : 'border-slate-200 text-slate-600 hover:border-blue-500 hover:text-slate-900',
              )}
            >
              {o.label}
            </button>
          ))}
        </div>
      ))}
      {selects?.map((s, si) => (
        <select
          key={si}
          value={s.value}
          onChange={(e) => s.onChange(e.target.value)}
          className="rounded-lg border border-slate-200 bg-white px-3 py-1.5 text-sm text-slate-700 outline-none"
        >
          {s.placeholder && <option value="">{s.placeholder}</option>}
          {s.options.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
        </select>
      ))}
      {children}
    </div>
  );
}
