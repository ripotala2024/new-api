import { LogOut, UserRound } from 'lucide-react';
import { TOKEN_KEY, resolveUid } from '@/lib/auth';

interface TopbarProps { onLogout: () => void; }

// 当前操作者身份常驻展示：ops-site 所有写操作都按 actor 进 audit_log，
// 操作者必须随时能确认「我现在是谁、以什么方式登录」。
export function Topbar({ onLogout }: TopbarProps) {
  const uid = resolveUid();
  const viaToken = !!localStorage.getItem(TOKEN_KEY);

  return (
    <header className="flex h-14 items-center justify-end gap-5 border-b border-slate-200 bg-white px-6">
      {uid ? (
        <span className="flex items-center gap-1.5 text-sm text-slate-600">
          <UserRound className="h-4 w-4 text-slate-400" />
          <span>UID {uid}</span>
          <span className="rounded-full bg-slate-100 px-2 py-0.5 text-xs text-slate-500">
            {viaToken ? '令牌登录' : '主站会话'}
          </span>
        </span>
      ) : (
        <span className="text-sm text-slate-400">未登录</span>
      )}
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
