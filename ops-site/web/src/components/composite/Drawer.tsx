import type { ReactNode } from 'react';
import { X } from 'lucide-react';

interface DrawerProps {
  open: boolean;
  title: string;
  onClose: () => void;
  children: ReactNode;
  width?: number;
}

export function Drawer({ open, title, onClose, children, width = 460 }: DrawerProps) {
  if (!open) return null;
  return (
    <>
      <div className="fixed inset-0 z-[1000] bg-black/30" onClick={onClose} />
      <div
        className="fixed right-0 top-0 z-[1001] flex h-screen flex-col bg-white shadow-2xl transition-transform"
        style={{ width }}
      >
        <div className="flex items-center justify-between border-b border-slate-200 px-6 py-5">
          <h2 className="text-base font-semibold text-slate-900">{title}</h2>
          <button onClick={onClose} aria-label="关闭" className="text-slate-400 hover:text-slate-600">
            <X className="h-5 w-5" />
          </button>
        </div>
        <div className="flex-1 overflow-auto p-6">{children}</div>
      </div>
    </>
  );
}
