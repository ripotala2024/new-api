import { TokenStatus } from '../constants';
import type { TokenDTO } from '../types';
import { TokenActionsForm } from './TokenActionsForm';

interface Props {
  token: TokenDTO | null;
  onClose: () => void;
  onActionDone: () => void;
}

export function TokenDrawer({ token, onClose, onActionDone }: Props) {
  if (!token) return null;
  const remaining = Math.max(0, token.quota - token.used_quota);
  const usedPct = token.quota === 0 ? 0 : Math.min(100, (token.used_quota / token.quota) * 100);
  return (
    <div className="fixed inset-0 z-40">
      <div className="absolute inset-0 bg-black/30" onClick={onClose} />
      <aside className="absolute right-0 top-0 h-full w-[600px] overflow-y-auto bg-white shadow-xl">
        <div className="flex items-center justify-between border-b px-4 py-3">
          <h2 className="text-lg font-semibold">令牌详情</h2>
          <button className="text-gray-500 hover:text-gray-800" onClick={onClose}>×</button>
        </div>
        <div className="flex flex-col gap-4 p-4">
          <section>
            <h3 className="mb-2 text-sm font-medium text-gray-700">基本信息</h3>
            <dl className="grid grid-cols-[120px_1fr] gap-y-1 text-sm">
              <dt className="text-gray-500">ID</dt><dd>{token.id}</dd>
              <dt className="text-gray-500">Token</dt><dd className="font-mono">{token.key}</dd>
              <dt className="text-gray-500">用户</dt><dd>{token.username} (#{token.user_id})</dd>
              <dt className="text-gray-500">状态</dt>
              <dd>{token.status === TokenStatus.Enabled ? '启用' : '禁用'}</dd>
              <dt className="text-gray-500">创建时间</dt>
              <dd>{new Date(token.created_time * 1000).toLocaleString('zh-CN')}</dd>
              <dt className="text-gray-500">过期时间</dt>
              <dd>{token.expired_time ? new Date(token.expired_time * 1000).toLocaleString('zh-CN') : '永久'}</dd>
            </dl>
          </section>
          <section>
            <h3 className="mb-2 text-sm font-medium text-gray-700">额度</h3>
            <div className="text-sm">已用 {token.used_quota.toLocaleString()} / 总 {token.quota.toLocaleString()}（剩余 {remaining.toLocaleString()}）</div>
            <div className="mt-1 h-2 w-full rounded bg-gray-200">
              <div className={`h-full rounded ${usedPct > 80 ? 'bg-red-500' : 'bg-blue-500'}`} style={{ width: `${usedPct}%` }} />
            </div>
          </section>
          <section>
            <h3 className="mb-2 text-sm font-medium text-gray-700">操作</h3>
            <TokenActionsForm token={token} onDone={onActionDone} />
          </section>
        </div>
      </aside>
    </div>
  );
}
