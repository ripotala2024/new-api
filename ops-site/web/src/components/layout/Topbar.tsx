import { LogOut, User } from 'lucide-react';
import { useRouteContext } from '@tanstack/react-router';
import { cn } from '@/lib/utils';
import { notify } from '@/lib/notify';

interface TopbarProps { onLogout: () => void; }

export function Topbar({ onLogout }: TopbarProps) {
  const { auth } = useRouteContext({ from: '/_app' });
  const uid = auth.uid;
  const source = auth.source;

  const handleLogout = () => {
    if (source === 'cookie') {
      notify.info('已退出 ops-site，主站会话仍有效（如需完全登出请到主站操作）');
    }
    onLogout();
  };

  return (
    <header className="flex h-14 items-center justify-between border-b border-slate-200 bg-white px-6">
      <div className="flex items-center gap-3">
        {uid != null && source != null ? (
          <span
            className={cn(
              'inline-flex items-center gap-1.5 rounded-md px-2 py-0.5 text-xs font-medium',
              source === 'token' ? 'bg-blue-50 text-blue-700' : 'bg-amber-50 text-amber-700',
            )}
          >
            <User className="h-3.5 w-3.5" aria-hidden="true" />
            UID {uid} · {source === 'token' ? '令牌登录' : 'cookie 会话'}
          </span>
        ) : (
          <span className="text-xs text-slate-500">未登录</span>
        )}
        {import.meta.env.DEV && (
          <span className="inline-flex items-center rounded-md bg-slate-100 px-2 py-0.5 text-xs text-slate-600">
            开发环境
          </span>
        )}
      </div>
      <button
        type="button"
        onClick={handleLogout}
        className="flex items-center gap-1.5 text-sm text-slate-500 transition-colors hover:text-red-600"
      >
        <LogOut className="h-4 w-4" aria-hidden="true" />
        <span>{source === 'cookie' ? '退出 ops-site' : '退出'}</span>
      </button>
    </header>
  );
}
