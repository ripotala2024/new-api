/**
 * ProbeStatusBadge - 探活状态徽章组件
 *
 * 显示不同类型的探活结果状态（成功/认证失败/限流/额度不足/上游错误/网络错误）
 */

export type ProbeStatus =
  | 'success'
  | 'auth_failed'
  | 'rate_limited'
  | 'quota_exceeded'
  | 'upstream_error'
  | 'network_error';

interface StatusConfig {
  label: string;
  className: string;
}

const statusConfig: Record<ProbeStatus, StatusConfig> = {
  success: {
    label: '正常',
    className: 'bg-green-100 text-green-800',
  },
  auth_failed: {
    label: '认证失败',
    className: 'bg-red-100 text-red-800',
  },
  rate_limited: {
    label: '限流',
    className: 'bg-yellow-100 text-yellow-800',
  },
  quota_exceeded: {
    label: '额度不足',
    className: 'bg-orange-100 text-orange-800',
  },
  upstream_error: {
    label: '上游错误',
    className: 'bg-red-100 text-red-800',
  },
  network_error: {
    label: '网络错误',
    className: 'bg-gray-100 text-gray-800',
  },
};

interface ProbeStatusBadgeProps {
  status: ProbeStatus;
  className?: string;
}

export function ProbeStatusBadge({ status, className = '' }: ProbeStatusBadgeProps) {
  const config = statusConfig[status] || statusConfig.network_error;

  return (
    <span
      className={`inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium ${config.className} ${className}`}
    >
      {config.label}
    </span>
  );
}
