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
 * 其余模式是金额，按 digits 位小数并带货币符号。
 *
 * digits 与主站口径一致：余额/消耗这类汇总额度用 2 位（主站 formatQuota），
 * 单条日志扣费金额极小，用 6 位避免四舍五入成 0（主站 formatLogQuota）。
 */
export function formatQuota(
  value: number | undefined,
  symbol: string,
  isTokens: boolean,
  digits = 2,
): string {
  if (value === undefined || value === null) return '—';
  if (isTokens) return Math.round(value).toLocaleString('zh-CN');
  const fixed = value.toFixed(digits);
  // 非零金额被舍入成 0 时抬到最小可显示值，否则用户会误以为这笔没扣费。
  if (parseFloat(fixed) === 0 && value > 0) {
    return `${symbol}${Math.pow(10, -digits).toFixed(digits)}`;
  }
  return `${symbol}${fixed}`;
}

export function formatSeconds(sec: number | undefined): string {
  if (sec === undefined || sec === null) return '—';
  return `${sec.toFixed(2)}s`;
}

/**
 * 请求成功率。高成功率多保留小数，才能区分 99.9% 与 99.999%。
 * total<=0 时无意义，返回 —。
 */
export function formatSuccessRate(
  success: number | undefined,
  total: number | undefined,
): string {
  if (success === undefined || total === undefined || total <= 0) return '—';
  const rate = (success / total) * 100;
  if (rate >= 100) return '100%';
  if (rate >= 99) return `${rate.toFixed(3)}%`;
  if (rate >= 90) return `${rate.toFixed(2)}%`;
  return `${rate.toFixed(1)}%`;
}

/** 首字延迟由主站以毫秒返回，超过 1 秒改用秒更易读。 */
export function formatMillis(ms: number | undefined): string {
  if (ms === undefined || ms === null) return '—';
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)}s`;
  return `${Math.round(ms)}ms`;
}
