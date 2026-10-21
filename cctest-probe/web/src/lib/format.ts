import dayjs from 'dayjs';

/** Unix 秒 → 可读时间 */
export const formatTime = (sec?: number): string =>
  sec ? dayjs.unix(sec).format('MM-DD HH:mm') : '—';

export const formatFullTime = (sec?: number): string =>
  sec ? dayjs.unix(sec).format('YYYY-MM-DD HH:mm:ss') : '—';

/** 相对时间，让"多久前测的"一眼可见 */
export function formatAgo(sec?: number): string {
  if (!sec) return '—';
  const diff = dayjs().diff(dayjs.unix(sec), 'minute');
  if (diff < 1) return '刚刚';
  if (diff < 60) return `${diff} 分钟前`;
  const hours = Math.floor(diff / 60);
  if (hours < 24) return `${hours} 小时前`;
  return `${Math.floor(hours / 24)} 天前`;
}

export const formatLatency = (ms?: number): string =>
  ms === undefined ? '—' : ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${ms}ms`;

export const formatScore = (score?: number): string =>
  score === undefined ? '—' : String(score);

export const formatRatio = (ratio?: number): string =>
  ratio === undefined ? '—' : `${ratio.toFixed(2)}×`;

export const formatPercent = (value?: number): string =>
  value === undefined ? '—' : `${Math.round(value)}%`;

export const formatCost = (cost?: number): string =>
  cost === undefined ? '—' : `$${cost.toFixed(2)}`;
