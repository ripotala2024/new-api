/**
 * 格式化 token 数量，自动选择合适的单位
 * @param {number} count - token 数量
 * @returns {string} 格式化后的字符串
 */
export const formatTokenCount = (count) => {
  if (count === null || count === undefined || isNaN(count)) return '0';
  const num = Number(count);
  if (num < 1000) return num.toLocaleString();
  if (num < 1_000_000) return Math.round(num / 1000).toLocaleString() + 'K';
  const millions = num / 1_000_000;
  return millions < 100
    ? millions.toFixed(2) + 'M'
    : millions.toFixed(1) + 'M';
};
