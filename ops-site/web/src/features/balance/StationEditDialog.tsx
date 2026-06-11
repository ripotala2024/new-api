import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import {
  balanceApi,
  type StationType,
  type UpstreamStation,
} from '../../api/balanceApi';
import { notify } from '@/lib/notify';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';

interface StationEditDialogProps {
  // null = 新建
  station: UpstreamStation | null;
  onClose: () => void;
}

const TYPE_OPTIONS: { value: StationType; label: string }[] = [
  { value: 'new-api', label: 'new-api' },
  { value: 'sub2api', label: 'sub2api' },
  { value: 'custom', label: 'custom' },
];

const inputCls =
  'w-full rounded-md border border-slate-300 px-3 py-2 text-sm outline-none focus:border-blue-500 focus:ring-2 focus:ring-blue-500/20';

// 上游站点新建/编辑。token 明文只在提交时发往后端入 secret_store，
// 前端不回显已存 token（编辑时留空 = 不更换）。
export function StationEditDialog({ station, onClose }: StationEditDialogProps) {
  const isCreate = station === null;
  const [name, setName] = useState(station?.name ?? '');
  const [type, setType] = useState<StationType>((station?.type as StationType) ?? 'new-api');
  const [baseUrl, setBaseUrl] = useState(station?.base_url ?? '');
  const [token, setToken] = useState('');
  const [enabled, setEnabled] = useState(station?.enabled ?? true);
  const [error, setError] = useState('');

  const qc = useQueryClient();

  const mutation = useMutation({
    mutationFn: async () => {
      if (isCreate) {
        return balanceApi.createStation({
          name: name.trim(),
          type,
          base_url: baseUrl.trim(),
          token: token.trim(),
          enabled,
        });
      }
      return balanceApi.updateStation(station.id, {
        name: name.trim(),
        type,
        base_url: baseUrl.trim(),
        token: token.trim() || undefined,
        enabled,
      });
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['balance-stations'] });
      notify.success(isCreate ? '站点已创建，可点「查询」立即验证 token' : '站点已更新');
      onClose();
    },
    onError: (e: Error) => setError(e.message || '保存失败'),
  });

  const handleSubmit = (e: React.SyntheticEvent) => {
    e.preventDefault();
    setError('');
    if (!name.trim() || !baseUrl.trim()) {
      setError('名称与 Base URL 不能为空');
      return;
    }
    if (isCreate && !token.trim()) {
      setError('新建站点必须填写访问 token');
      return;
    }
    mutation.mutate();
  };

  return (
    <Dialog open onOpenChange={(o) => { if (!o) onClose() }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{isCreate ? '新增上游站点' : `编辑站点 - ${station.name}`}</DialogTitle>
        </DialogHeader>

        <form onSubmit={handleSubmit} className="space-y-4">
          <div>
            <label className="mb-1 block text-sm font-medium text-slate-700">
              名称 <span className="text-red-500">*</span>
            </label>
            <input value={name} onChange={(e) => setName(e.target.value)} className={inputCls} placeholder="如：华东节点" />
          </div>

          <div className="grid grid-cols-2 gap-4">
            <div>
              <label className="mb-1 block text-sm font-medium text-slate-700">类型</label>
              <select value={type} onChange={(e) => setType(e.target.value as StationType)} className={inputCls}>
                {TYPE_OPTIONS.map((o) => (
                  <option key={o.value} value={o.value}>{o.label}</option>
                ))}
              </select>
            </div>
            <div className="flex items-end pb-2">
              <label className="flex items-center gap-2 text-sm font-medium text-slate-700">
                <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} className="rounded border-slate-300" />
                启用（纳入每小时轮询）
              </label>
            </div>
          </div>

          <div>
            <label className="mb-1 block text-sm font-medium text-slate-700">
              Base URL <span className="text-red-500">*</span>
            </label>
            <input value={baseUrl} onChange={(e) => setBaseUrl(e.target.value)} className={inputCls} placeholder="https://api-east.example.com" />
          </div>

          <div>
            <label className="mb-1 block text-sm font-medium text-slate-700">
              访问 Token {isCreate ? <span className="text-red-500">*</span> : <span className="font-normal text-slate-400">（留空不更换）</span>}
            </label>
            <input
              type="password"
              value={token}
              onChange={(e) => setToken(e.target.value)}
              autoComplete="off"
              className={inputCls}
              placeholder={isCreate ? '上游站点的用户 token' : '••••••（已加密存储于 secret-store）'}
            />
            <p className="mt-1 text-xs text-slate-500">明文仅在提交时传输并加密入 secret-store，此后不再回显。</p>
          </div>

          {error && (
            <div className="rounded-md border border-red-200 bg-red-50 p-3 text-sm text-red-600">{error}</div>
          )}

          <div className="flex justify-end gap-2 pt-2">
            <Button type="button" variant="secondary" onClick={onClose}>取消</Button>
            <Button type="submit" disabled={mutation.isPending}>
              {mutation.isPending ? '保存中...' : '保存'}
            </Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
