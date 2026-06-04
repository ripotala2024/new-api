import React from 'react';
import { UpstreamStation } from '../../api/balanceApi';
import './balance.css';

interface StationCardProps {
  station: UpstreamStation;
  onConfigureThreshold: (station: UpstreamStation) => void;
}

const STATUS_CONFIG = {
  insufficient: { color: 'red', icon: '🔴', label: '不足' },
  warning: { color: 'yellow', icon: '🟡', label: '预警' },
  sufficient: { color: 'green', icon: '🟢', label: '充足' },
  unknown: { color: 'gray', icon: '⚪', label: '未知' },
} as const;

export function StationCard({ station, onConfigureThreshold }: StationCardProps) {
  const status = station.latest_balance?.status || 'unknown';
  const config = STATUS_CONFIG[status];
  const latestBalance = station.latest_balance;
  const balance = latestBalance?.balance;
  const quota = latestBalance?.quota;
  const usedQuota = latestBalance?.used_quota;

  const formatRelativeTime = (ts: string) => {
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
  };

  return (
    <div className={`station-card status-${status}`}>
      <div className="card-header">
        <span className="status-icon">{config.icon}</span>
        <h3>{station.name}</h3>
        <span className={`badge badge-${config.color}`}>{config.label}</span>
      </div>

      <div className="card-body">
        {latestBalance?.error_msg ? (
          <div className="error-message">
            查询失败: {latestBalance.error_msg}
          </div>
        ) : latestBalance ? (
          <>
            <div className="balance-value">
              余额: {balance != null ? `$${balance.toFixed(2)}` : '-'}
            </div>
            <div className="quota-detail">
              配额: {quota != null ? `$${quota.toFixed(2)}` : '-'} /
              已用: {usedQuota != null ? `$${usedQuota.toFixed(2)}` : '-'}
            </div>
            <div className="threshold-info">
              {station.threshold ? (
                <>
                  阈值: 预警 ${station.threshold.warning_min} /
                        充足 ${station.threshold.sufficient_min}
                </>
              ) : (
                <span className="text-muted">未配置阈值</span>
              )}
            </div>
            <div className="timestamp">
              上次更新: {formatRelativeTime(latestBalance.ts)}
            </div>
          </>
        ) : (
          <div className="no-data">暂无余额数据</div>
        )}
      </div>

      <div className="card-actions">
        <button
          className="btn btn-sm btn-secondary"
          onClick={() => onConfigureThreshold(station)}
        >
          配置阈值
        </button>
      </div>
    </div>
  );
}
