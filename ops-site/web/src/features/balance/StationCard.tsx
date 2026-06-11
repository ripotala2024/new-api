import { type UpstreamStation } from '../../api/balanceApi';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

interface StationCardProps {
  station: UpstreamStation;
  onConfigureThreshold: (station: UpstreamStation) => void;
}

const STATUS_CONFIG = {
  insufficient: { label: '不足', border: 'border-l-red-500', tint: 'bg-red-50/50', dot: 'bg-red-500', badge: 'bg-red-100 text-red-700' },
  warning: { label: '预警', border: 'border-l-amber-500', tint: 'bg-amber-50/50', dot: 'bg-amber-500', badge: 'bg-amber-100 text-amber-700' },
  sufficient: { label: '充足', border: 'border-l-green-500', tint: 'bg-green-50/40', dot: 'bg-green-500', badge: 'bg-green-100 text-green-700' },
  unknown: { label: '未知', border: 'border-l-slate-400', tint: 'bg-slate-50', dot: 'bg-slate-400', badge: 'bg-slate-100 text-slate-600' },
} as const;

function formatRelativeTime(ts: string) {
  const date = new Date(ts);
  const now = new Date();
  const diffMs = now.getTime() - date.getTime();
  const diffMins = Math.floor(diffMs / 60000);

  if (diffMins < 1) return '刚刚';
  if (diffMins < 60) return `${diffMins} 分钟前`;
  const diffHours = Math.floor(diffMins / 60);
  if (diffHours < 24) return `${diffHours} 小时前`;
  const diffDays = Math.floor(diffHours / 24);
  return `${diffDays} 天前`;
}

export function StationCard({ station, onConfigureThreshold }: StationCardProps) {
  const status = station.latest_balance?.status || 'unknown';
  const config = STATUS_CONFIG[status];
  const latestBalance = station.latest_balance;
  const balance = latestBalance?.balance;
  const quota = latestBalance?.quota;
  const usedQuota = latestBalance?.used_quota;

  return (
    <div className={cn('rounded-xl border border-slate-200 border-l-4 p-4', config.border, config.tint)}>
      <div className="mb-4 flex items-center gap-3">
        <span className={cn('h-2.5 w-2.5 rounded-full', config.dot)} />
        <h3 className="flex-1 text-lg font-semibold text-slate-900">{station.name}</h3>
        <span className={cn('rounded-full px-3 py-1 text-xs font-medium', config.badge)}>{config.label}</span>
      </div>

      <div className="mb-4">
        {latestBalance?.error_msg ? (
          <div className="rounded bg-red-50 p-2 text-sm text-red-600">
            查询失败: {latestBalance.error_msg}
          </div>
        ) : latestBalance ? (
          <>
            <div className="mb-2 text-2xl font-semibold text-slate-900">
              余额: {balance != null ? `$${balance.toFixed(2)}` : '-'}
            </div>
            <div className="mb-1 text-sm text-slate-500">
              配额: {quota != null ? `$${quota.toFixed(2)}` : '-'} /
              已用: {usedQuota != null ? `$${usedQuota.toFixed(2)}` : '-'}
            </div>
            <div className="mb-1 text-sm text-slate-500">
              {station.threshold ? (
                <>
                  阈值: 预警 ${station.threshold.warning_min} /
                        充足 ${station.threshold.sufficient_min}
                </>
              ) : (
                <span className="text-slate-400">未配置阈值</span>
              )}
            </div>
            <div className="mt-2 text-xs text-slate-400">
              上次更新: {formatRelativeTime(latestBalance.ts)}
            </div>
          </>
        ) : (
          <div className="text-sm text-slate-400">暂无余额数据</div>
        )}
      </div>

      <div className="flex gap-2">
        <Button variant="secondary" size="sm" onClick={() => onConfigureThreshold(station)}>
          配置阈值
        </Button>
      </div>
    </div>
  );
}
