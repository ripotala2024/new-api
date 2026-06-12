import type { ReactNode } from 'react';
import { cn } from '@/lib/utils';

interface Opt { label: string; value: string; }
interface TabGroup { options: Opt[]; value: string; onChange: (v: string) => void; }
interface SelectGroup { options: Opt[]; value: string; onChange: (v: string) => void; placeholder?: string; }

// 区间值（from/to 任一可为空串 = 不限）
export interface RangeValue { from: string; to: string }
interface RangeGroup {
  label?: string;
  value: RangeValue;
  onChange: (v: RangeValue) => void;
  // 仅 numberRanges 用：min/max 输入框占位符
  placeholders?: [string, string];
}

interface FilterBarProps {
  search?: { value: string; onChange: (v: string) => void; placeholder?: string };
  tabs?: TabGroup[];
  selects?: SelectGroup[];
  // 数值区间（如额度上下限）与日期区间（如创建时间），TokenFilterBar 等复杂筛选用
  numberRanges?: RangeGroup[];
  dateRanges?: RangeGroup[];
  children?: ReactNode;
}

const rangeInputCls =
  'w-28 rounded-lg border border-slate-200 bg-slate-50 px-2 py-1.5 text-sm outline-none focus:border-blue-500';

export function FilterBar({ search, tabs, selects, numberRanges, dateRanges, children }: FilterBarProps) {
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
      {numberRanges?.map((r, ri) => (
        <div key={ri} className="flex items-center gap-1.5">
          {r.label && <span className="text-sm text-slate-500">{r.label}</span>}
          <input
            type="number"
            value={r.value.from}
            onChange={(e) => r.onChange({ ...r.value, from: e.target.value })}
            placeholder={r.placeholders?.[0] ?? '最小'}
            className={rangeInputCls}
          />
          <span className="text-slate-400">–</span>
          <input
            type="number"
            value={r.value.to}
            onChange={(e) => r.onChange({ ...r.value, to: e.target.value })}
            placeholder={r.placeholders?.[1] ?? '最大'}
            className={rangeInputCls}
          />
        </div>
      ))}
      {dateRanges?.map((r, ri) => (
        <div key={ri} className="flex items-center gap-1.5">
          {r.label && <span className="text-sm text-slate-500">{r.label}</span>}
          <input
            type="date"
            value={r.value.from}
            onChange={(e) => r.onChange({ ...r.value, from: e.target.value })}
            className={cn(rangeInputCls, 'w-36')}
          />
          <span className="text-slate-400">–</span>
          <input
            type="date"
            value={r.value.to}
            onChange={(e) => r.onChange({ ...r.value, to: e.target.value })}
            className={cn(rangeInputCls, 'w-36')}
          />
        </div>
      ))}
      {children}
    </div>
  );
}
