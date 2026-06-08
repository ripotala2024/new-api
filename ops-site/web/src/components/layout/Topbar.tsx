import { LogOut } from 'lucide-react';

interface TopbarProps { onLogout: () => void; }

export function Topbar({ onLogout }: TopbarProps) {
  return (
    <header className="flex h-14 items-center justify-between border-b border-slate-200 bg-white px-6">
      <span className="text-sm text-slate-600">ops-site V1 开发环境</span>
      <button
        type="button"
        onClick={onLogout}
        className="flex items-center gap-1.5 text-sm text-slate-500 transition-colors hover:text-red-600"
      >
        <LogOut className="h-4 w-4" /><span>退出</span>
      </button>
    </header>
  );
}
