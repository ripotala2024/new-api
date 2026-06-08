import { useEffect, useState } from 'react';
import { registerConfirmListener, type ConfirmOptions } from '@/lib/confirm';
import { cn } from '@/lib/utils';

interface Pending {
  options: ConfirmOptions;
  resolve: (ok: boolean) => void;
}

export function ConfirmHost() {
  const [pending, setPending] = useState<Pending | null>(null);

  useEffect(() => {
    registerConfirmListener((options, resolve) => setPending({ options, resolve }));
    return () => registerConfirmListener(null);
  }, []);

  if (!pending) return null;
  const { options, resolve } = pending;
  const danger = options.variant === 'danger';

  const close = (ok: boolean) => {
    resolve(ok);
    setPending(null);
  };

  return (
    <div
      className="fixed inset-0 z-[1000] flex items-center justify-center bg-black/45"
      onClick={() => close(false)}
    >
      <div
        className="w-[360px] rounded-xl bg-white p-7 shadow-2xl"
        onClick={(e) => e.stopPropagation()}
      >
        <h3 className="mb-2 text-center text-base font-semibold text-slate-900">{options.title}</h3>
        <p className="mb-6 text-center text-sm leading-relaxed text-slate-600">{options.message}</p>
        <div className="flex justify-center gap-2.5">
          <button
            onClick={() => close(false)}
            className="rounded-md border border-slate-200 bg-white px-6 py-2 text-sm font-medium text-slate-600 hover:bg-slate-50"
          >
            {options.cancelText ?? '取消'}
          </button>
          <button
            onClick={() => close(true)}
            className={cn(
              'rounded-md px-6 py-2 text-sm font-medium text-white',
              danger ? 'bg-red-500 hover:bg-red-600' : 'bg-blue-600 hover:bg-blue-700',
            )}
          >
            {options.confirmText ?? '确定'}
          </button>
        </div>
      </div>
    </div>
  );
}
