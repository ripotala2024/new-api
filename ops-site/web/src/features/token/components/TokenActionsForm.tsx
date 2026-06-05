// ops-site/web/src/features/token/components/TokenActionsForm.tsx
import { useState } from 'react';
import { confirm } from '@/lib/confirm';
import { notify } from '@/lib/notify';
import { useDisableToken, useEnableToken, useUpdateQuota } from '../api';
import { TokenStatus } from '../constants';
import type { TokenDTO } from '../types';

interface Props {
  token: TokenDTO;
  onDone: () => void;
}

export function TokenActionsForm({ token, onDone }: Props) {
  const [quota, setQuota] = useState<string>(String(token.quota));
  const disable = useDisableToken();
  const enable = useEnableToken();
  const update = useUpdateQuota();

  const handleDisable = async () => {
    const ok = await confirm({
      title: '禁用令牌',
      message: `确定禁用令牌 ${token.key}？操作将走主站 admin API 并留审计。`,
      confirmText: '禁用',
    });
    if (!ok) return;
    try {
      await disable.mutateAsync(token.id);
      notify.success('令牌已禁用');
      onDone();
    } catch (e) {
      notify.error(`禁用失败：${(e as Error).message}`);
    }
  };

  const handleEnable = async () => {
    const ok = await confirm({
      title: '启用令牌',
      message: `确定启用令牌 ${token.key}？`,
      confirmText: '启用',
    });
    if (!ok) return;
    try {
      await enable.mutateAsync(token.id);
      notify.success('令牌已启用');
      onDone();
    } catch (e) {
      notify.error(`启用失败：${(e as Error).message}`);
    }
  };

  const handleUpdateQuota = async () => {
    const newQuota = Number(quota);
    if (!Number.isInteger(newQuota) || newQuota < 0) {
      notify.error('额度必须是非负整数');
      return;
    }
    if (newQuota === token.quota) {
      notify.info('额度未变化');
      return;
    }
    const ok = await confirm({
      title: '修改额度',
      message: `将额度从 ${token.quota.toLocaleString()} 修改为 ${newQuota.toLocaleString()}？`,
      confirmText: '保存',
    });
    if (!ok) return;
    try {
      await update.mutateAsync({ id: token.id, quota: newQuota });
      notify.success('额度已更新');
      onDone();
    } catch (e) {
      notify.error(`更新失败：${(e as Error).message}`);
    }
  };

  return (
    <div className="flex flex-col gap-3">
      <div className="flex gap-2">
        {token.status === TokenStatus.Enabled ? (
          <button
            className="rounded bg-red-600 px-4 py-2 text-white"
            onClick={handleDisable}
            disabled={disable.isPending}
          >
            {disable.isPending ? '禁用中...' : '禁用令牌'}
          </button>
        ) : (
          <button
            className="rounded bg-green-600 px-4 py-2 text-white"
            onClick={handleEnable}
            disabled={enable.isPending}
          >
            {enable.isPending ? '启用中...' : '启用令牌'}
          </button>
        )}
      </div>
      <div className="rounded border border-gray-200 p-3">
        <label className="mb-2 block text-sm text-gray-600">修改额度</label>
        <div className="flex gap-2">
          <input
            type="number"
            className="flex-1 rounded border px-2 py-1"
            value={quota}
            onChange={(e) => setQuota(e.target.value)}
          />
          <button
            className="rounded bg-blue-600 px-4 py-1 text-white"
            onClick={handleUpdateQuota}
            disabled={update.isPending}
          >
            保存
          </button>
        </div>
      </div>
    </div>
  );
}
