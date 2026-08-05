import dayjs from 'dayjs';

/** 主站用 -1 表示永不过期、0 表示从未发生，两者都不该当时间戳渲染。 */
export function formatTime(sec: number | undefined): string {
  if (!sec || sec <= 0) return '—';
  return dayjs.unix(sec).format('YYYY-MM-DD HH:mm:ss');
}

export function formatNumber(n: number | undefined): string {
  if (n === undefined || n === null) return '—';
  return n.toLocaleString('zh-CN');
}

/**
 * 额度展示。TOKENS 模式下额度是 token 计数，取整展示；
 * 其余模式是金额，保留 4 位小数并带货币符号。
 */
export function formatQuota(
  value: number | undefined,
  symbol: string,
  isTokens: boolean,
): string {
  if (value === undefined || value === null) return '—';
  if (isTokens) return Math.round(value).toLocaleString('zh-CN');
  return `${symbol}${value.toFixed(4)}`;
}

export function formatSeconds(sec: number | undefined): string {
  if (sec === undefined || sec === null) return '—';
  return `${sec.toFixed(2)}s`;
}

/** 首字延迟由主站以毫秒返回，超过 1 秒改用秒更易读。 */
export function formatMillis(ms: number | undefined): string {
  if (ms === undefined || ms === null) return '—';
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)}s`;
  return `${Math.round(ms)}ms`;
}
