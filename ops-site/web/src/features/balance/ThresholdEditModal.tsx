import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { type UpstreamStation, balanceApi } from '../../api/balanceApi';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Button } from '@/components/ui/button';

interface ThresholdEditModalProps {
  station: UpstreamStation;
  onClose: () => void;
}

// 基于 ui/Dialog（Radix）：ESC 关闭、遮罩点击、焦点圈定/还原由 Dialog 托管。
export function ThresholdEditModal({ station, onClose }: ThresholdEditModalProps) {
  const [sufficientMin, setSufficientMin] = useState(
    station.threshold?.sufficient_min || 100
  );
  const [warningMin, setWarningMin] = useState(
    station.threshold?.warning_min || 50
  );
  const [error, setError] = useState('');

  const queryClient = useQueryClient();
  const currentBalance = station.latest_balance?.balance;

  const mutation = useMutation({
    mutationFn: () => balanceApi.updateThreshold(station.id, {
      sufficient_min: sufficientMin,
      warning_min: warningMin,
    }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['balance-stations'] });
      onClose();
    },
    onError: (err: Error) => {
      setError(err.message || '更新失败');
    },
  });

  const handleSubmit = (e: React.SyntheticEvent) => {
    e.preventDefault();
    setError('');

    if (warningMin >= sufficientMin) {
      setError('预警阈值必须小于充足阈值');
      return;
    }

    mutation.mutate();
  };

  const previewStatus = (balance: number) => {
    if (balance >= sufficientMin) return '充足';
    if (balance >= warningMin) return '预警';
    return '不足';
  };

  return (
    <Dialog open onOpenChange={(o) => { if (!o) onClose() }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>配置阈值 - {station.name}</DialogTitle>
        </DialogHeader>

        <form onSubmit={handleSubmit} className="space-y-4">
          <div>
            <label className="mb-1 block text-sm font-medium text-slate-700">充足阈值 (USD)</label>
            <input
              type="number"
              step="0.01"
              value={sufficientMin}
              onChange={(e) => setSufficientMin(parseFloat(e.target.value))}
              required
              className="w-full rounded-md border border-slate-300 px-3 py-2 text-sm outline-none focus:border-blue-500 focus:ring-2 focus:ring-blue-500/20"
            />
            <p className="mt-1 text-xs text-slate-500">余额 ≥ 此值时显示为“充足”</p>
          </div>

          <div>
            <label className="mb-1 block text-sm font-medium text-slate-700">预警阈值 (USD)</label>
            <input
              type="number"
              step="0.01"
              value={warningMin}
              onChange={(e) => setWarningMin(parseFloat(e.target.value))}
              required
              className="w-full rounded-md border border-slate-300 px-3 py-2 text-sm outline-none focus:border-blue-500 focus:ring-2 focus:ring-blue-500/20"
            />
            <p className="mt-1 text-xs text-slate-500">余额 ≥ 此值且 &lt; 充足阈值时显示为“预警”</p>
          </div>

          {currentBalance != null && (
            <div className="rounded-md border border-blue-200 bg-blue-50 p-3 text-sm text-slate-700">
              <strong>当前余额:</strong> ${currentBalance.toFixed(2)}
              <br />
              <strong>新状态预览:</strong>{' '}
              {previewStatus(currentBalance)}
            </div>
          )}

          {error && (
            <div className="rounded-md border border-red-200 bg-red-50 p-3 text-sm text-red-600">{error}</div>
          )}

          <div className="flex justify-end gap-2 pt-2">
            <Button type="button" variant="secondary" onClick={onClose}>
              取消
            </Button>
            <Button type="submit" disabled={mutation.isPending}>
              {mutation.isPending ? '保存中...' : '保存'}
            </Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
